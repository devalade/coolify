package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/numeric"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/events"
	"app/internal/scheduledjobs"
	"app/internal/ssh"
	"app/models"
	"app/notifications"
)

// ScheduledTask is the Go port of ScheduledTaskJob: one run of a user cron
// task. A task runs inside its application or service container, records an
// execution row, and tells the team how it went.
type ScheduledTask struct {
	TaskID int64
	// TaskTimeout is the timeout of the run in seconds, carried in the payload
	// because JobOptions cannot read the task.
	TaskTimeout int32
	// OccurrenceUUID is the scheduled_job_deliveries row of this run, empty
	// when the task runs from the UI or a manual dispatch.
	OccurrenceUUID string
	// ExecutionUUID is the scheduled_task_executions row of this run. It is
	// part of the payload so Failed finds it after a worker timeout.
	ExecutionUUID string
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec scheduledjobs.Transport `json:"-"`
}

// NewScheduledTask builds the job of one task run.
func NewScheduledTask(task *models.ScheduledTask, occurrenceUUID string) ScheduledTask {
	timeout := task.Timeout
	if timeout <= 0 {
		timeout = int32(scheduledjobs.DefaultTaskTimeout / time.Second)
	}

	return ScheduledTask{
		TaskID:         task.ID,
		TaskTimeout:    timeout,
		OccurrenceUUID: occurrenceUUID,
		ExecutionUUID:  j02PublicID(),
	}
}

// JobOptions matches the PHP job: three attempts and one unhandled exception,
// so a first error fails it and a second attempt only happens when a killed
// worker's job is handed out again.
func (j ScheduledTask) JobOptions() queue.Options {
	timeout := time.Duration(j.j02Timeout()) * time.Second
	if timeout <= 0 {
		timeout = scheduledjobs.DefaultTaskTimeout
	}

	return queue.Options{
		Queue:     "go-high",
		Tries:     3,
		MaxErrors: 1,
		Backoff:   []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second},
		Timeout:   timeout + scheduledjobs.WorkerTimeoutMargin,
	}
}

// Handle runs the task while it holds the task's overlap lock. When another run
// holds the lock, the occurrence is skipped and the task does not run.
func (j ScheduledTask) Handle(ctx context.Context) error {
	service := j02DeliveryService()
	ttl := time.Duration(j.j02Timeout())*time.Second + 300*time.Second

	ran, err := service.WithoutOverlapping(ctx, "scheduled-task-"+strconv.FormatInt(j.TaskID, 10), j.OccurrenceUUID, ttl, j.run)
	if !ran && err == nil {
		return nil
	}

	return err
}

func (j ScheduledTask) run(ctx context.Context) (err error) {
	attempts := j02AttemptNumber(ctx)
	service := j02DeliveryService()

	// maxExceptions = 1 fails the job on its first error, so a second attempt
	// only happens when Redis hands the job out again after its worker was
	// killed. The command may have run already, so it is not run again late.
	if attempts > 1 {
		return errors.New("The worker stopped while this task was running. The task is not run again late.")
	}

	claimToken := j02ClaimToken(ctx, j.OccurrenceUUID)
	if j.OccurrenceUUID != "" {
		claimed, claimErr := service.Claim(ctx, j.OccurrenceUUID, claimToken)
		if claimErr != nil {
			return claimErr
		}
		if !claimed {
			return nil
		}
	}

	startTime := date.Now(ctx)
	failed := false
	var (
		task      *models.ScheduledTask
		team      *models.Team
		secrets   scheduledjobs.Secrets
		execution *models.ScheduledTaskExecution
	)

	defer func() {
		if err == nil && !failed && j.OccurrenceUUID != "" {
			if completeErr := service.Complete(ctx, j.OccurrenceUUID, claimToken); completeErr != nil {
				slog.ErrorContext(ctx, "complete the scheduled task occurrence",
					"occurrence_uuid", j.OccurrenceUUID,
					"error", completeErr)
			}
		}

		if team != nil {
			teamID := team.ID
			if dispatchErr := event.Dispatch(ctx, events.ScheduledTaskDone{TeamID: &teamID}); dispatchErr != nil {
				slog.WarnContext(ctx, "broadcast the scheduled task result", "team_id", teamID, "error", dispatchErr)
			}
		}

		if execution != nil {
			finishedAt := date.Now(ctx)
			values := db.Values{"finished_at": finishedAt}
			if duration, parseErr := numeric.Parse(fmt.Sprintf("%.2f", finishedAt.Sub(startTime).Seconds())); parseErr == nil {
				values["duration"] = duration
			} else {
				slog.WarnContext(ctx, "read the duration of a scheduled task run",
					"execution_id", execution.ID,
					"error", parseErr)
			}
			if _, updateErr := db.Table("scheduled_task_executions").
				WhereEq("id", execution.ID).
				Update(ctx, values); updateErr != nil {
				slog.ErrorContext(ctx, "record the end of scheduled task execution",
					"execution_id", execution.ID,
					"error", updateErr)
			}
		}
	}()

	taskValue, loadErr := j02LoadTask(ctx, j.TaskID)
	if loadErr != nil {
		return loadErr
	}
	task = taskValue

	teamValue, loadErr := model.Find[models.Team](ctx, task.TeamID)
	if loadErr != nil {
		return fmt.Errorf("load the team of scheduled task %d: %w", task.ID, loadErr)
	}
	team = &teamValue

	resource, server, buildErr := j02TaskResource(ctx, task)
	if buildErr != nil {
		return buildErr
	}

	executionUUID := j.ExecutionUUID
	if executionUUID == "" {
		executionUUID = j02PublicID()
	} else {
		exists, existsErr := model.Query[models.ScheduledTaskExecution]().WhereEq("uuid", executionUUID).Exists(ctx)
		if existsErr != nil {
			return fmt.Errorf("read the execution of scheduled task %d: %w", task.ID, existsErr)
		}
		if exists {
			executionUUID = j02PublicID()
		}
	}
	executionValue := models.ScheduledTaskExecution{
		UUID:            executionUUID,
		Status:          models.ScheduledTaskExecutionRunning,
		ScheduledTaskID: task.ID,
		StartedAt:       &startTime,
		RetryCount:      int32(attempts - 1),
	}
	if createErr := model.Create(ctx, &executionValue); createErr != nil {
		return fmt.Errorf("create the execution of scheduled task %d: %w", task.ID, createErr)
	}
	execution = &executionValue

	secrets = j02TaskSecrets(ctx, task)

	command, commandErr := task.ContainerCommand()
	if commandErr != nil {
		message := commandErr.Error()
		j02UpdateExecution(ctx, execution.ID, models.ScheduledTaskExecutionFailed, &message)

		return errors.New(message)
	}

	transport := j.Exec
	if transport == nil {
		transport, err = j02SSHTransportFor(server)
		if err != nil {
			message := secrets.Redact(err.Error())
			j02UpdateExecution(ctx, execution.ID, models.ScheduledTaskExecutionFailed, &message)

			return errors.New(message)
		}
	}

	result, runErr := scheduledjobs.Run(ctx, transport, scheduledjobs.Spec{
		Server: scheduledjobs.Server{User: server.User},
		Resource: scheduledjobs.Resource{
			Kind:       resource.kind,
			UUID:       resource.uuid,
			BuildPack:  resource.buildPack,
			Containers: resource.containers,
		},
		Task: scheduledjobs.Task{
			Command:   command,
			Container: j02StringValue(task.Container),
			Timeout:   time.Duration(j.j02Timeout()) * time.Second,
		},
		Secrets: secrets,
	})
	if runErr != nil {
		failed = true
		message := secrets.Redact(runErr.Error())
		j02UpdateExecution(ctx, execution.ID, models.ScheduledTaskExecutionFailed, &message)
		slog.ErrorContext(ctx, "ScheduledTask execution failed",
			"task_uuid", task.UUID,
			"task_name", task.Name,
			"server", server.Name,
			"attempt", attempts,
			"error", message)

		return errors.New(message)
	}

	if result.Skipped {
		message := "Skipped: the resource has no running container."
		j02UpdateExecution(ctx, execution.ID, models.ScheduledTaskExecutionSkipped, &message)

		return nil
	}

	output := result.Output
	j02UpdateExecution(ctx, execution.ID, models.ScheduledTaskExecutionSuccess, &output)
	if queueErr := notifications.Queue(ctx, team, notifications.ScheduledTaskSucceeded{
		Task:   j02TaskInfo(ctx, task),
		Output: output,
	}); queueErr != nil {
		slog.ErrorContext(ctx, "send the scheduled task success", "task_id", task.ID, "error", queueErr)
	}

	recovered, recordErr := task.RecordSuccess(ctx)
	if recordErr != nil {
		slog.ErrorContext(ctx, "record the scheduled task success", "task_id", task.ID, "error", recordErr)
	}
	if recovered {
		if queueErr := notifications.Queue(ctx, team, notifications.ScheduledJobRecovered{
			FailureEvent: "scheduled_task_failure",
			Title:        "Scheduled task (" + task.Name + ") works again.",
			WebhookEvent: "task_recovered",
			URL:          j02TaskURL(ctx, task),
			WebhookData:  map[string]any{"task_name": task.Name, "task_uuid": task.UUID},
		}); queueErr != nil {
			slog.ErrorContext(ctx, "send the scheduled task recovery", "task_id", task.ID, "error", queueErr)
		}
	}

	return nil
}

// Failed records the permanent failure of the task: the occurrence, the
// execution row of a run whose worker was killed, the failure streak, and the
// team notification.
func (j ScheduledTask) Failed(ctx context.Context, jobErr error) error {
	service := j02DeliveryService()
	claimToken := j02ClaimToken(ctx, j.OccurrenceUUID)
	if j.OccurrenceUUID != "" {
		if failErr := service.Fail(ctx, j.OccurrenceUUID, claimToken); failErr != nil {
			slog.ErrorContext(ctx, "fail the scheduled task occurrence",
				"occurrence_uuid", j.OccurrenceUUID,
				"error", failErr)
		}
	}

	attempts := j02AttemptNumber(ctx)
	task, loadErr := j02LoadTask(ctx, j.TaskID)
	if loadErr != nil {
		return loadErr
	}

	var team *models.Team
	if teamValue, err := model.Find[models.Team](ctx, task.TeamID); err == nil {
		team = &teamValue
	}
	secrets := j02TaskSecrets(ctx, task)

	message := "Unknown error"
	if jobErr != nil {
		message = jobErr.Error()
	}
	safeMessage := secrets.Redact(message)
	safeTrace := secrets.Redact(j02StackTrace(jobErr))
	slog.ErrorContext(ctx, "ScheduledTask permanently failed",
		"task_uuid", task.UUID,
		"task_name", task.Name,
		"total_attempts", attempts,
		"error", safeMessage,
		"trace", safeTrace)

	execution, executionErr := model.Query[models.ScheduledTaskExecution]().
		WhereEq("uuid", j.ExecutionUUID).
		WhereNull("finished_at").
		First(ctx)
	if executionErr == nil {
		failureMessage := fmt.Sprintf("Job permanently failed after %d attempts: %s", attempts, safeMessage)
		finishedAt := date.Now(ctx)
		j02UpdateExecution(ctx, execution.ID, models.ScheduledTaskExecutionFailed, &failureMessage)
		if _, err := db.Table("scheduled_task_executions").
			WhereEq("id", execution.ID).
			Update(ctx, db.Values{
				"error_details": safeTrace,
				"finished_at":   finishedAt,
			}); err != nil {
			slog.ErrorContext(ctx, "record the failed scheduled task execution", "execution_id", execution.ID, "error", err)
		}
	}

	disabled, recordErr := task.RecordFailure(ctx)
	if recordErr != nil {
		slog.WarnContext(ctx, "Could not record the scheduled task failure", "task_id", task.UUID, "error", recordErr)
		disabled = false
	}

	if team != nil {
		if queueErr := notifications.Queue(ctx, team, notifications.ScheduledTaskFailed{
			Task:     j02TaskInfo(ctx, task),
			Output:   safeMessage,
			Disabled: disabled,
		}); queueErr != nil {
			slog.ErrorContext(ctx, "send the scheduled task failure", "task_id", task.ID, "error", queueErr)
		}
	}

	return nil
}

// j02TaskResource is the application or service of a task with the server that
// runs it.
func j02TaskResource(ctx context.Context, task *models.ScheduledTask) (j02Resource, *models.Server, error) {
	if task.Application != nil {
		server, err := task.Application.DestinationServer(ctx)
		if err != nil {
			return j02Resource{}, nil, fmt.Errorf("load the server of application %d: %w", task.Application.ID, err)
		}
		if server == nil {
			return j02Resource{}, nil, fmt.Errorf("ScheduledTaskJob failed: No resource found.")
		}
		if err := model.LoadMissing(ctx, server, "private_key"); err != nil {
			return j02Resource{}, nil, fmt.Errorf("load the key of server %d: %w", server.ID, err)
		}

		return j02Resource{
			kind:      scheduledjobs.ResourceApplication,
			uuid:      task.Application.UUID,
			buildPack: string(task.Application.BuildPack),
		}, server, nil
	}

	if task.Service != nil {
		server, err := j02ServiceServer(ctx, task.Service)
		if err != nil {
			return j02Resource{}, nil, err
		}
		if server == nil {
			return j02Resource{}, nil, fmt.Errorf("ScheduledTaskJob failed: No resource found.")
		}

		containers, err := j02ServiceContainers(ctx, task.Service)
		if err != nil {
			return j02Resource{}, nil, err
		}

		return j02Resource{
			kind:       scheduledjobs.ResourceService,
			uuid:       task.Service.UUID,
			containers: containers,
		}, server, nil
	}

	return j02Resource{}, nil, fmt.Errorf("ScheduledTaskJob failed: No resource found.")
}

// j02Resource is the part of the resource that a run needs.
type j02Resource struct {
	kind       string
	uuid       string
	buildPack  string
	containers []string
}

// j02init registers the task job without editing the shared job list that
// parallel tasks also own.
func init() {
	All = append(All, ScheduledTask{})
}

// j02ServiceServer resolves the server of a service, from its own column or
// from its destination network.
func j02ServiceServer(ctx context.Context, service *models.Service) (*models.Server, error) {
	var serverID *int64
	if service.ServerID != nil && *service.ServerID != 0 {
		serverID = service.ServerID
	} else if service.DestinationID != nil && service.DestinationType != nil {
		switch *service.DestinationType {
		case models.StandaloneDockerMorphName:
			destination, err := model.Find[models.StandaloneDocker](ctx, *service.DestinationID)
			if err != nil {
				return nil, fmt.Errorf("load the destination of service %d: %w", service.ID, err)
			}
			serverID = &destination.ServerID
		case models.SwarmDockerMorphName:
			destination, err := model.Find[models.SwarmDocker](ctx, *service.DestinationID)
			if err != nil {
				return nil, fmt.Errorf("load the swarm destination of service %d: %w", service.ID, err)
			}
			serverID = &destination.ServerID
		}
	}
	if serverID == nil {
		return nil, nil
	}

	server, err := model.Query[models.Server]().
		WhereEq("id", *serverID).
		With("settings", "private_key").
		First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the server of service %d: %w", service.ID, err)
	}

	return &server, nil
}

// j02ServiceContainers is the running containers of a service stack: one name
// per running application and database, as `<name>-<service uuid>`.
func j02ServiceContainers(ctx context.Context, service *models.Service) ([]string, error) {
	containers := []string{}
	applications, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", service.ID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of service %d: %w", service.ID, err)
	}
	for _, application := range applications {
		if strings.Contains(application.Status, "running") {
			containers = append(containers, application.Name+"-"+service.UUID)
		}
	}

	databases, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the databases of service %d: %w", service.ID, err)
	}
	for _, database := range databases {
		if strings.Contains(database.Status, "running") {
			containers = append(containers, database.Name+"-"+service.UUID)
		}
	}

	return containers, nil
}

// j02LoadTask loads a task with the resource and the pages that its URL needs.
func j02LoadTask(ctx context.Context, id int64) (*models.ScheduledTask, error) {
	task, err := model.Query[models.ScheduledTask]().
		WhereEq("id", id).
		With(
			"application.environment.project",
			"service.environment.project",
		).
		First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load scheduled task %d: %w", id, err)
	}

	return &task, nil
}

// j02TaskSecrets collects the values that a task's output must hide: every
// unlocked environment value when the resource redacts them, and the values
// that are always hidden.
func j02TaskSecrets(ctx context.Context, task *models.ScheduledTask) scheduledjobs.Secrets {
	kind := j02ResourceKind(task)
	morph := ""
	resourceID := int64(0)

	switch kind {
	case scheduledjobs.ResourceApplication:
		if task.Application == nil {
			return scheduledjobs.Secrets{}
		}
		morph = models.ApplicationMorphName
		resourceID = task.Application.ID
	case scheduledjobs.ResourceService:
		if task.Service == nil {
			return scheduledjobs.Secrets{}
		}
		morph = models.ServiceMorphName
		resourceID = task.Service.ID
	default:
		return scheduledjobs.Secrets{}
	}

	secrets := scheduledjobs.Secrets{}
	redactAll := j02RedactsAllEnvValues(ctx, task, kind)
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", morph).
		WhereEq("resourceable_id", resourceID).
		WhereEq("is_preview", false).
		Get(ctx)
	if err != nil {
		return secrets
	}
	for _, variable := range variables {
		if variable.Value == nil || variable.Value.Value == "" {
			continue
		}
		if variable.IsShownOnce {
			secrets.Locked = append(secrets.Locked, variable.Value.Value)
		}
		if redactAll {
			secrets.Known = append(secrets.Known, variable.Value.Value)
		}
	}

	if kind == scheduledjobs.ResourceApplication && task.Application != nil &&
		task.Application.GitHTTPSPassword != nil && task.Application.GitHTTPSPassword.Value != "" {
		secrets.Locked = append(secrets.Locked, task.Application.GitHTTPSPassword.Value)
	}

	return secrets
}

// j02RedactsAllEnvValues is redactsAllEnvValuesInLogs(): an application setting
// that defaults to true, and a service column.
func j02RedactsAllEnvValues(ctx context.Context, task *models.ScheduledTask, kind string) bool {
	if kind == scheduledjobs.ResourceService {
		return task.Service == nil || task.Service.RedactAllEnvValuesInLogs
	}
	if task.Application == nil {
		return true
	}
	settings, err := model.Query[models.ApplicationSetting]().
		WhereEq("application_id", task.Application.ID).
		First(ctx)
	if err != nil {
		return true
	}

	return settings.RedactAllEnvValuesInLogs
}

func j02ResourceKind(task *models.ScheduledTask) string {
	if task.Application != nil {
		return scheduledjobs.ResourceApplication
	}
	if task.Service != nil {
		return scheduledjobs.ResourceService
	}

	return ""
}

// j02TaskInfo is what a task notification shows.
func j02TaskInfo(ctx context.Context, task *models.ScheduledTask) notifications.ScheduledTaskInfo {
	info := notifications.ScheduledTaskInfo{
		ID:                  task.ID,
		Name:                task.Name,
		UUID:                task.UUID,
		ConsecutiveFailures: int(task.ConsecutiveFailures),
		FailingSince:        task.FailingSince,
		URL:                 j02TaskURL(ctx, task),
	}
	if task.DisabledReason != nil {
		info.DisabledReason = *task.DisabledReason
	}
	if task.Application != nil {
		info.ApplicationUUID = task.Application.UUID
	}
	if task.Service != nil {
		info.ServiceUUID = task.Service.UUID
	}

	return info
}

// j02TaskURL is ScheduledTask::url() for the app URL of the instance.
func j02TaskURL(ctx context.Context, task *models.ScheduledTask) string {
	base := strings.TrimSuffix(notifications.E19ResourceURL(ctx, "/"), "/")
	link := task.URL(base)
	if link == nil {
		return ""
	}

	return *link
}

// j02DeliveryService wires the occurrence bookkeeping to the scheduled task
// publisher and missed reporter.
func j02DeliveryService() *scheduledjobs.Service {
	return scheduledjobs.New(j02PublishOccurrence, j02ReportMissedOccurrence)
}

// j02PublishOccurrence dispatches the job of a pending occurrence.
func j02PublishOccurrence(ctx context.Context, occurrence models.ScheduledJobDelivery) error {
	if occurrence.JobType != scheduledjobs.JobTypeScheduledTask {
		return fmt.Errorf("scheduledjobs: publishing a %s occurrence waits for its engine task", occurrence.JobType)
	}

	task, err := j02LoadTask(ctx, occurrence.ResourceID)
	if err != nil {
		if j02MissingRow(err) {
			return scheduledjobs.ErrSkipOccurrence
		}

		return err
	}
	_, err = queue.Dispatch(ctx, NewScheduledTask(task, occurrence.UUID))

	return err
}

// j02ReportMissedOccurrence records a task occurrence whose queued job never
// started and tells the team, at most once an hour for the schedule.
func j02ReportMissedOccurrence(ctx context.Context, occurrence models.ScheduledJobDelivery) error {
	if occurrence.JobType != scheduledjobs.JobTypeScheduledTask {
		slog.WarnContext(ctx, "Scheduled occurrence missed without a reporter",
			"occurrence_uuid", occurrence.UUID,
			"job_type", occurrence.JobType)

		return nil
	}

	task, err := j02LoadTask(ctx, occurrence.ResourceID)
	if err != nil {
		if j02MissingRow(err) {
			return nil
		}

		return err
	}

	message := fmt.Sprintf("Skipped: the queued job did not start within %d minutes.", int(scheduledjobs.EnqueuedStaleAfter/time.Minute))
	finishedAt := date.Now(ctx)
	execution := models.ScheduledTaskExecution{
		Status:          models.ScheduledTaskExecutionFailed,
		Message:         &message,
		ScheduledTaskID: task.ID,
		RetryCount:      0,
		FinishedAt:      &finishedAt,
	}
	if err := model.Create(ctx, &execution); err != nil {
		return fmt.Errorf("record the missed execution of task %d: %w", task.ID, err)
	}
	teamID := task.TeamID
	if err := event.Dispatch(ctx, events.ScheduledTaskDone{TeamID: &teamID}); err != nil {
		slog.WarnContext(ctx, "broadcast the missed scheduled task", "team_id", teamID, "error", err)
	}

	team, err := model.Find[models.Team](ctx, teamID)
	if err != nil {
		return nil
	}

	notification := notifications.ScheduledTaskFailed{
		Task:   j02TaskInfo(ctx, task),
		Output: message,
	}
	settings, err := models.LoadTeamNotificationSettings(ctx, teamID)
	if err != nil {
		return err
	}
	if len(settings.EnabledChannels(notification.Event())) == 0 {
		return nil
	}

	cutoff := date.Now(ctx).Add(-scheduledjobs.MissedOccurrenceNotificationInterval)
	_, err = models.SendNotificationOnce(
		ctx,
		models.ScheduledTaskMorph,
		task.ID,
		scheduledjobs.MissedOccurrenceNotification,
		&cutoff,
		func() error {
			return notifications.Queue(ctx, &team, notification)
		},
	)

	return err
}

// j02SSHTransportFor opens the SSH transport of a task's server.
func j02SSHTransportFor(server *models.Server) (scheduledjobs.Transport, error) {
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return j02SSHTransport{
		runner: ssh.NewRunner(ssh.DefaultOptions()),
		target: e15SSHTarget(server, keyPath),
	}, nil
}

// j02SSHTransport runs the command batches of a task over SSH.
type j02SSHTransport struct {
	runner *ssh.Runner
	target ssh.Target
}

func (t j02SSHTransport) Run(ctx context.Context, lines []string, options scheduledjobs.ExecOptions) (string, error) {
	result, err := t.runner.Run(ctx, t.target, lines, ssh.RunOptions{
		Timeout:             options.Timeout,
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
	})

	return e19Result(result, err)
}

// j02UpdateExecution stores the outcome of a run.
func j02UpdateExecution(ctx context.Context, id int64, status models.ScheduledTaskExecutionStatus, message *string) {
	if _, err := db.Table("scheduled_task_executions").
		WhereEq("id", id).
		Update(ctx, db.Values{
			"status":  string(status),
			"message": message,
		}); err != nil {
		slog.ErrorContext(ctx, "record the scheduled task execution", "execution_id", id, "error", err)
	}
}

// j02ClaimToken identifies this run's claim, as PHP's job uuid does.
func j02ClaimToken(ctx context.Context, occurrenceUUID string) string {
	if token := j02JobID(ctx); token != "" {
		return token
	}

	return occurrenceUUID
}

// j02AttemptNumber is attempts(): 1 when the task runs outside a queued job,
// as a manual dispatch does in PHP.
func j02AttemptNumber(ctx context.Context) (number int) {
	defer func() {
		if recovered := recover(); recovered != nil {
			number = 1
		}
	}()

	return queue.AttemptOf(ctx).Number()
}

// j02JobID is the uuid of the queued job, empty outside a job.
func j02JobID(ctx context.Context) (id string) {
	defer func() {
		if recovered := recover(); recovered != nil {
			id = ""
		}
	}()

	return string(queue.AttemptOf(ctx).ID())
}

func (j ScheduledTask) j02Timeout() int64 {
	if j.TaskTimeout <= 0 {
		return int64(scheduledjobs.DefaultTaskTimeout / time.Second)
	}

	return int64(j.TaskTimeout)
}

func j02StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func j02StackTrace(err error) string {
	if err == nil {
		return ""
	}
	if wrapped, ok := err.(interface{ StackTrace() string }); ok {
		return wrapped.StackTrace()
	}

	return err.Error()
}

func j02MissingRow(err error) bool {
	var missing *db.NotFoundError

	return errors.As(err, &missing)
}

func j02PublicID() string {
	return strings.ToLower(str.Random(24))
}
