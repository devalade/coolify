package models

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/numeric"
)

const (
	// ScheduledTaskAutoDisableAfterFailures is the number of failed runs in a
	// row after which Coolify disables a task.
	ScheduledTaskAutoDisableAfterFailures = 10

	// ScheduledTaskAutoDisableAfterHours is how old the first failure of the
	// streak must be, so a short outage does not disable a task that runs often.
	ScheduledTaskAutoDisableAfterHours = 24

	// ScheduledTaskMorph is the class name that PHP stores as the throttle
	// subject of a scheduled task.
	ScheduledTaskMorph = `App\Models\ScheduledTask`

	// ScheduledTaskFailedNotification is the class name of the notification
	// that a failed run sends, keyed by the throttle row.
	ScheduledTaskFailedNotification = `App\Notifications\ScheduledTask\TaskFailed`
)

var (
	// ErrScheduledTaskEmptyCommand reports a command without arguments that
	// cannot run without a shell.
	ErrScheduledTaskEmptyCommand = errors.New("the command is empty")

	// ErrScheduledTaskUnclosedQuote reports a command with a quote that is not
	// closed, which cannot be split into arguments.
	ErrScheduledTaskUnclosedQuote = errors.New("the command has a quote that is not closed")
)

// ScheduledTask is one user cron job of an application or a service. A task
// that keeps failing is disabled automatically so a broken command does not
// run forever.
type ScheduledTask struct {
	ID                  int64      `json:"id" db:"id"`
	UUID                string     `json:"uuid" db:"uuid"`
	Enabled             bool       `json:"enabled" db:"enabled,default"`
	Name                string     `json:"name" db:"name"`
	Command             string     `json:"command" db:"command"`
	Frequency           string     `json:"frequency" db:"frequency"`
	Container           *string    `json:"container" db:"container"`
	CreatedAt           *time.Time `json:"created_at" db:"created_at"`
	UpdatedAt           *time.Time `json:"updated_at" db:"updated_at"`
	ApplicationID       *int64     `json:"application_id" db:"application_id"`
	ServiceID           *int64     `json:"service_id" db:"service_id"`
	TeamID              int64      `json:"team_id" db:"team_id"`
	Timeout             int32      `json:"timeout" db:"timeout,default"`
	ConsecutiveFailures int32      `json:"consecutive_failures" db:"consecutive_failures,default"`
	FailingSince        *time.Time `json:"failing_since" db:"failing_since"`
	DisabledReason      *string    `json:"disabled_reason" db:"disabled_reason"`
	UseShell            bool       `json:"use_shell" db:"use_shell,default"`

	Application *Application             `json:"application,omitzero" model:"belongs_to"`
	Service     *Service                 `json:"service,omitzero" model:"belongs_to"`
	LatestLog   *ScheduledTaskExecution  `json:"latest_log,omitzero" model:"has_one,of_many=max:created_at"`
	Executions  []ScheduledTaskExecution `json:"executions,omitzero" model:"has_many,scope=ScheduledTaskExecutionsNewestFirst"`
}

// ScheduledTaskExecutionStatus is the result of one run of a task.
type ScheduledTaskExecutionStatus string

const (
	ScheduledTaskExecutionRunning ScheduledTaskExecutionStatus = "running"
	ScheduledTaskExecutionSuccess ScheduledTaskExecutionStatus = "success"
	ScheduledTaskExecutionFailed  ScheduledTaskExecutionStatus = "failed"
	ScheduledTaskExecutionSkipped ScheduledTaskExecutionStatus = "skipped"
)

// ScheduledTaskExecution is one run of a scheduled task. A worker records the
// host it ran on, so a host can count only the runs of its own workers.
type ScheduledTaskExecution struct {
	ID              int64                        `json:"id" db:"id"`
	UUID            string                       `json:"uuid" db:"uuid"`
	Status          ScheduledTaskExecutionStatus `json:"status" db:"status,default"`
	Message         *string                      `json:"message" db:"message"`
	ScheduledTaskID int64                        `json:"scheduled_task_id" db:"scheduled_task_id"`
	CreatedAt       *time.Time                   `json:"created_at" db:"created_at"`
	UpdatedAt       *time.Time                   `json:"updated_at" db:"updated_at"`
	FinishedAt      *time.Time                   `json:"finished_at" db:"finished_at"`
	StartedAt       *time.Time                   `json:"started_at" db:"started_at"`
	RetryCount      int32                        `json:"retry_count" db:"retry_count,default"`
	Duration        *numeric.Decimal             `json:"duration" db:"duration"`
	ErrorDetails    *string                      `json:"error_details" db:"error_details"`
	WorkerHost      *string                      `json:"-" db:"worker_host"`

	ScheduledTask *ScheduledTask `json:"scheduled_task,omitzero" model:"belongs_to"`
}

// Creating gives the task its public id and starts a new failure streak when
// it is created enabled, as the PHP saving hook does.
func (t *ScheduledTask) Creating(_ context.Context) error {
	t.UUID = ensurePublicID(t.UUID)
	if t.Enabled {
		m11ClearScheduledTaskFailures(t)
	}

	return nil
}

// Updating starts a new failure streak when the task is enabled again, and
// releases its failure throttle so the next failure notifies at once.
func (t *ScheduledTask) Updating(ctx context.Context, values db.Values) error {
	enabled, ok := m11EnabledValue(values["enabled"])
	if !ok || !enabled || t.Enabled {
		return nil
	}
	values["consecutive_failures"] = 0
	values["failing_since"] = nil
	values["disabled_reason"] = nil
	m11ClearScheduledTaskFailures(t)

	if _, err := ReleaseNotification(ctx, ScheduledTaskMorph, t.ID, ScheduledTaskFailedNotification); err != nil {
		return fmt.Errorf("release the failure throttle of scheduled task %d: %w", t.ID, err)
	}

	return nil
}

// RecordFailure counts one failed run and disables the task when it failed too
// often for too long. It reports true when this failure disabled the task.
func (t *ScheduledTask) RecordFailure(ctx context.Context) (bool, error) {
	current, err := model.Find[ScheduledTask](ctx, t.ID)
	if err != nil {
		return false, fmt.Errorf("reload scheduled task %d: %w", t.ID, err)
	}
	*t = current
	failures := t.ConsecutiveFailures + 1
	failingSince := t.FailingSince
	now := date.Now(ctx)
	if failingSince == nil {
		failingSince = &now
	}

	disable := t.Enabled &&
		failures >= ScheduledTaskAutoDisableAfterFailures &&
		!failingSince.After(now.Add(-ScheduledTaskAutoDisableAfterHours*time.Hour))

	values := db.Values{
		"consecutive_failures": failures,
		"failing_since":        *failingSince,
	}
	if disable {
		reason := m11ScheduledTaskDisabledReason(failures, *failingSince)
		values["enabled"] = false
		values["disabled_reason"] = *reason
	}
	if err := model.Update(ctx, t, values); err != nil {
		return false, fmt.Errorf("record the failure of scheduled task %d: %w", t.ID, err)
	}

	return disable, nil
}

// RecordSuccess ends the failure streak. It reports whether the team was
// notified about the failure before, so it must be told the task works again.
func (t *ScheduledTask) RecordSuccess(ctx context.Context) (bool, error) {
	if t.ConsecutiveFailures > 0 || t.FailingSince != nil {
		if err := model.Update(ctx, t, db.Values{
			"consecutive_failures": 0,
			"failing_since":        nil,
		}); err != nil {
			return false, fmt.Errorf("clear the failures of scheduled task %d: %w", t.ID, err)
		}
	}

	released, err := ReleaseNotification(ctx, ScheduledTaskMorph, t.ID, ScheduledTaskFailedNotification)
	if err != nil {
		return false, fmt.Errorf("release the failure throttle of scheduled task %d: %w", t.ID, err)
	}

	return released, nil
}

// ContainerCommand is the part of `docker exec <container> ...` that runs the
// command, quoted for the host shell. Without a shell, the command is split
// into words like a POSIX shell does, but nothing is expanded, so it also runs
// in containers that have no sh.
func (t *ScheduledTask) ContainerCommand() (string, error) {
	if t.UseShell {
		return "sh -c " + m11ShellEscape(t.Command), nil
	}

	arguments, err := m11SplitCommandArguments(t.Command)
	if err != nil {
		return "", err
	}
	if len(arguments) == 0 {
		return "", ErrScheduledTaskEmptyCommand
	}
	quoted := make([]string, 0, len(arguments))
	for _, argument := range arguments {
		quoted = append(quoted, m11ShellEscape(argument))
	}

	return strings.Join(quoted, " "), nil
}

// URL is the link of the task in the Coolify UI. The task's application or
// service, its environment and its project must be loaded, because Laravel Go
// does not load a relationship on read; it returns nil until they are.
func (t *ScheduledTask) URL(baseURL string) *string {
	base := strings.TrimSuffix(baseURL, "/")

	if t.Application != nil && t.Application.Environment != nil && t.Application.Environment.Project != nil {
		link := base + "/project/" + t.Application.Environment.Project.UUID +
			"/environment/" + t.Application.Environment.UUID +
			"/application/" + t.Application.UUID + "/tasks/" + t.UUID

		return &link
	}
	if t.Service != nil && t.Service.Environment != nil && t.Service.Environment.Project != nil {
		link := base + "/project/" + t.Service.Environment.Project.UUID +
			"/environment/" + t.Service.Environment.UUID +
			"/service/" + t.Service.UUID + "/tasks/" + t.UUID

		return &link
	}

	return nil
}

// Server is the server that runs the task's application or service, or nil
// when the task has no resource or the resource has no destination.
func (t *ScheduledTask) Server(ctx context.Context) (*Server, error) {
	if t.ApplicationID != nil {
		application := t.Application
		if application == nil {
			loaded, err := model.Find[Application](ctx, *t.ApplicationID)
			if err != nil {
				return nil, fmt.Errorf("load the application %d of scheduled task %d: %w", *t.ApplicationID, t.ID, err)
			}
			application = &loaded
		}

		return application.DestinationServer(ctx)
	}

	if t.ServiceID != nil {
		service := t.Service
		if service == nil {
			loaded, err := model.Find[Service](ctx, *t.ServiceID)
			if err != nil {
				return nil, fmt.Errorf("load the service %d of scheduled task %d: %w", *t.ServiceID, t.ID, err)
			}
			service = &loaded
		}

		return m11ServiceDestinationServer(ctx, service)
	}

	return nil, nil
}

// ScheduledTasksOwnedByTeam lists a team's tasks, newest first, as the PHP
// ownedByCurrentTeamAPI scope does.
func ScheduledTasksOwnedByTeam(teamID int64) *model.Builder[ScheduledTask] {
	return model.Query[ScheduledTask]().
		WhereEq("team_id", teamID).
		OrderByDesc("created_at")
}

// ScheduledTaskExecutionsNewestFirst orders the executions of a task with the
// latest one first, as the PHP executions relationship does.
func (ScheduledTaskExecution) ScheduledTaskExecutionsNewestFirst(q *model.Builder[ScheduledTaskExecution]) *model.Builder[ScheduledTaskExecution] {
	return q.OrderByDesc("created_at")
}

// ScheduledTaskExecutionsOnThisHost keeps the executions that this host wrote,
// and the older rows without a host, as the PHP onThisHost scope does.
func ScheduledTaskExecutionsOnThisHost(q *model.Builder[ScheduledTaskExecution]) *model.Builder[ScheduledTaskExecution] {
	host, err := os.Hostname()
	if err != nil || host == "" {
		return q.WhereNull("worker_host")
	}

	return q.WhereGroup(func(group *model.Builder[ScheduledTaskExecution]) *model.Builder[ScheduledTaskExecution] {
		return group.WhereEq("worker_host", host).OrWhere("worker_host", "=", nil)
	})
}

// Creating gives the execution its public id and records the host that wrote
// it, so a host can count only the runs of its own workers.
func (e *ScheduledTaskExecution) Creating(_ context.Context) error {
	e.UUID = ensurePublicID(e.UUID)
	if e.WorkerHost == nil {
		if host, err := os.Hostname(); err == nil && host != "" {
			e.WorkerHost = &host
		}
	}

	return nil
}

func m11ClearScheduledTaskFailures(task *ScheduledTask) {
	task.ConsecutiveFailures = 0
	task.FailingSince = nil
	task.DisabledReason = nil
}

func m11ScheduledTaskDisabledReason(failures int32, since time.Time) *string {
	reason := fmt.Sprintf(
		"Disabled automatically after %d failed runs in a row since %s UTC.",
		failures,
		since.Format("2006-01-02 15:04:05"),
	)

	return &reason
}

// m11ServiceDestinationServer resolves the server of a service's destination,
// the way the PHP destination morph does.
func m11ServiceDestinationServer(ctx context.Context, service *Service) (*Server, error) {
	if service.DestinationID == nil || service.DestinationType == nil {
		return nil, nil
	}

	var serverID int64
	switch *service.DestinationType {
	case `App\Models\StandaloneDocker`:
		destination, err := model.Find[StandaloneDocker](ctx, *service.DestinationID)
		if err != nil {
			return nil, m11Optional(fmt.Errorf("load the destination %d of service %d: %w", *service.DestinationID, service.ID, err))
		}
		serverID = destination.ServerID
	case `App\Models\SwarmDocker`:
		destination, err := model.Find[SwarmDocker](ctx, *service.DestinationID)
		if err != nil {
			return nil, m11Optional(fmt.Errorf("load the swarm destination %d of service %d: %w", *service.DestinationID, service.ID, err))
		}
		serverID = destination.ServerID
	default:
		return nil, nil
	}

	server, err := model.Find[Server](ctx, serverID)
	if err != nil {
		return nil, fmt.Errorf("load the destination server %d of service %d: %w", serverID, service.ID, err)
	}

	return &server, nil
}

// m11Optional turns a missing row into nil, so an optional destination reads
// cleanly.
func m11Optional(err error) error {
	var missing *db.NotFoundError
	if errors.As(err, &missing) {
		return nil
	}

	return err
}

func m11EnabledValue(value any) (bool, bool) {
	switch value := value.(type) {
	case bool:
		return value, true
	case *bool:
		if value == nil {
			return false, false
		}

		return *value, true
	}

	return false, false
}

// m11SplitCommandArguments splits a command into words like a POSIX shell
// does, without expanding anything.
func m11SplitCommandArguments(command string) ([]string, error) {
	var arguments []string
	var word *strings.Builder
	var quote byte

	for i := 0; i < len(command); i++ {
		char := command[i]
		hasNext := i+1 < len(command)
		var next byte
		if hasNext {
			next = command[i+1]
		}

		switch quote {
		case '\'':
			if char == '\'' {
				quote = 0
			} else {
				word.WriteByte(char)
			}

			continue
		case '"':
			switch {
			case char == '"':
				quote = 0
			case char == '\\' && hasNext && (next == '"' || next == '\\' || next == '$' || next == '`'):
				word.WriteByte(next)
				i++
			default:
				word.WriteByte(char)
			}

			continue
		}

		if char == '\\' && hasNext && next == '\n' {
			i++

			continue
		}

		if m11IsCommandSpace(char) {
			if word != nil {
				arguments = append(arguments, word.String())
				word = nil
			}

			continue
		}

		if word == nil {
			word = &strings.Builder{}
		}
		switch {
		case char == '\'' || char == '"':
			quote = char
		case char == '\\' && hasNext:
			word.WriteByte(next)
			i++
		default:
			word.WriteByte(char)
		}
	}

	if quote != 0 {
		return nil, ErrScheduledTaskUnclosedQuote
	}
	if word != nil {
		arguments = append(arguments, word.String())
	}

	return arguments, nil
}

func m11IsCommandSpace(char byte) bool {
	switch char {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	}

	return false
}

// m11ShellEscape quotes a value the way PHP escapeshellarg does on a POSIX
// shell.
func m11ShellEscape(value string) string {
	cleaned := strings.ReplaceAll(value, "\x00", "")

	return "'" + strings.ReplaceAll(cleaned, "'", `'\''`) + "'"
}
