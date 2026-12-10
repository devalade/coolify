package resourceui

// U-12: the scheduled tasks screen of an application and a service, ported
// from App\Livewire\Project\Shared\ScheduledTask\{All,Add,Show,Executions}.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/validation"
	"go.laravel.com/web"
	"go.yaml.in/yaml/v3"

	"app/internal/serverchecks"
	"app/jobs"
	"app/models"
	"app/policies"
)

const (
	u12TaskHidden   = "Hidden (only admins can view)"
	u12LogsPerPage  = 100
	u12ExecutionMax = 20
)

var u12CronNames = map[string]bool{
	"every_minute": true, "hourly": true, "daily": true, "weekly": true, "monthly": true, "yearly": true,
	"@hourly": true, "@daily": true, "@weekly": true, "@monthly": true, "@yearly": true,
}

// u12CronValid is validate_cron_expression().
func u12CronValid(frequency string) bool {
	frequency = strings.TrimSpace(frequency)
	if frequency == "" {
		return false
	}
	if u12CronNames[frequency] {
		return true
	}
	_, err := serverchecks.ParseCron(frequency)

	return err == nil
}

type u12Task struct {
	UUID                string `json:"uuid"`
	Name                string `json:"name"`
	Command             string `json:"command"`
	Frequency           string `json:"frequency"`
	Container           string `json:"container"`
	Timeout             int32  `json:"timeout"`
	UseShell            bool   `json:"useShell"`
	Enabled             bool   `json:"enabled"`
	ConsecutiveFailures int32  `json:"consecutiveFailures"`
	DisabledReason      string `json:"disabledReason"`
	LastStatus          string `json:"lastStatus"`
	LastRunAt           string `json:"lastRunAt"`
}

type u12Execution struct {
	UUID       string   `json:"uuid"`
	Status     string   `json:"status"`
	StartedAt  string   `json:"startedAt"`
	FinishedAt string   `json:"finishedAt"`
	Duration   *float64 `json:"duration"`
	Error      string   `json:"errorDetails"`
}

type u12ExecutionLog struct {
	UUID    string   `json:"uuid"`
	Lines   []string `json:"lines"`
	HasMore bool     `json:"hasMore"`
	Page    int      `json:"page"`
	Hidden  bool     `json:"hidden"`
}

type u12TasksProps struct {
	Tasks          []u12Task        `json:"tasks"`
	ContainerNames []string         `json:"containerNames"`
	ServerTimezone string           `json:"serverTimezone"`
	CanUpdate      bool             `json:"canUpdate"`
	CanDelete      bool             `json:"canDelete"`
	Selected       *u12Task         `json:"selected"`
	Executions     []u12Execution   `json:"executions"`
	Log            *u12ExecutionLog `json:"log"`
}

func u12Time(value *time.Time) string {
	if value == nil {
		return ""
	}

	return value.UTC().Format(time.RFC3339)
}

func u12TaskQuery(page *u12Page) *model.Builder[models.ScheduledTask] {
	query := model.Query[models.ScheduledTask]()
	if page.Resource.Kind == kindApplication {
		return query.WhereEq("application_id", page.Resource.ID)
	}

	return query.WhereEq("service_id", page.Resource.ID)
}

// u12ContainerNames are the containers a task can run in: the parts of a
// service, or the services of a Docker Compose application.
func u12ContainerNames(r *web.Request, page *u12Page) ([]string, error) {
	names := []string{}
	switch page.Resource.Kind {
	case kindService:
		applications, err := db.Table("service_applications").WhereEq("service_id", page.Resource.ID).WhereNull("deleted_at").Pluck[string](r.Context(), "name")
		if err != nil {
			return nil, fmt.Errorf("list the applications of service %s: %w", page.Resource.UUID, err)
		}
		databases, err := db.Table("service_databases").WhereEq("service_id", page.Resource.ID).WhereNull("deleted_at").Pluck[string](r.Context(), "name")
		if err != nil {
			return nil, fmt.Errorf("list the databases of service %s: %w", page.Resource.UUID, err)
		}
		names = append(applications, databases...)
	case kindApplication:
		app := page.Resource.Application
		if app.BuildPack == models.BuildPackDockerCompose && app.DockerComposeRaw != nil {
			var compose struct {
				Services map[string]any `yaml:"services"`
			}
			if err := yaml.Unmarshal([]byte(*app.DockerComposeRaw), &compose); err == nil {
				for name := range compose.Services {
					names = append(names, name)
				}
				sort.Strings(names)
			}
		}
	}

	return names, nil
}

func u12ServerTimezone(r *web.Request, page *u12Page) (string, error) {
	server, _, err := u12ServerOf(r.Context(), page.Resource)
	if err != nil {
		return "", err
	}
	if server == nil || server.Settings == nil || server.Settings.ServerTimezone == "" {
		return "UTC", nil
	}

	return server.Settings.ServerTimezone, nil
}

func u12TaskView(r *web.Request, task *models.ScheduledTask, canRead bool) (u12Task, error) {
	view := u12Task{
		UUID:                task.UUID,
		Name:                task.Name,
		Command:             u12TaskHidden,
		Frequency:           task.Frequency,
		Container:           u12String(task.Container),
		Timeout:             task.Timeout,
		UseShell:            task.UseShell,
		Enabled:             task.Enabled,
		ConsecutiveFailures: task.ConsecutiveFailures,
		DisabledReason:      u12String(task.DisabledReason),
	}
	if canRead {
		view.Command = task.Command
	}
	latest, err := model.Query[models.ScheduledTaskExecution]().
		WhereEq("scheduled_task_id", task.ID).
		OrderByDesc("created_at").
		First(r)
	if err != nil && !db.IsNotFound(err) {
		return view, fmt.Errorf("load the last run of task %s: %w", task.UUID, err)
	}
	if err == nil {
		view.LastStatus = string(latest.Status)
		view.LastRunAt = u12Time(latest.CreatedAt)
	}

	return view, nil
}

// U12Tasks answers GET of the scheduled tasks screen. The query picks the
// open task (task_uuid), its run (execution), and the page of its output.
func U12Tasks(r *web.Request) *web.Response {
	return u12Show(r, u12ApplicationOrService, func(r *web.Request, page *u12Page) (string, inertia.Props, *web.Response) {
		canUpdate, err := u12CanUpdate(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		canDelete, err := auth.Allows(r.Context(), page.User, page.Resource.canDelete)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		tasks, err := u12TaskQuery(page).OrderBy("name").Get(r)
		if err != nil {
			return "", nil, web.Fail(fmt.Errorf("list the tasks of %s %s: %w", page.Resource.Type, page.Resource.UUID, err))
		}
		containers, err := u12ContainerNames(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}
		timezone, err := u12ServerTimezone(r, page)
		if err != nil {
			return "", nil, web.Fail(err)
		}

		props := u12TasksProps{
			Tasks:          []u12Task{},
			ContainerNames: containers,
			ServerTimezone: timezone,
			CanUpdate:      canUpdate,
			CanDelete:      canDelete,
			Executions:     []u12Execution{},
		}
		var selected *models.ScheduledTask
		openUUID := r.URL.Query().Get("task_uuid")
		for index := range tasks {
			view, err := u12TaskView(r, &tasks[index], canUpdate)
			if err != nil {
				return "", nil, web.Fail(err)
			}
			props.Tasks = append(props.Tasks, view)
			if openUUID != "" && tasks[index].UUID == openUUID {
				selected = &tasks[index]
				copied := view
				props.Selected = &copied
			}
		}
		if openUUID != "" && selected == nil {
			return "", nil, web.Abort(404)
		}
		if selected != nil {
			if failure := u12LoadExecutions(r, selected, canUpdate, &props); failure != nil {
				return "", nil, failure
			}
		}

		return "Project/Shared/Resource/ScheduledTasks", inertia.Props{"tasks": props}, nil
	})
}

func u12LoadExecutions(r *web.Request, task *models.ScheduledTask, canRead bool, props *u12TasksProps) *web.Response {
	executions, err := model.Query[models.ScheduledTaskExecution]().
		WhereEq("scheduled_task_id", task.ID).
		OrderByDesc("created_at").
		Limit(u12ExecutionMax).
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the runs of task %s: %w", task.UUID, err))
	}
	openUUID := r.URL.Query().Get("execution")
	for index := range executions {
		execution := &executions[index]
		view := u12Execution{
			UUID:       execution.UUID,
			Status:     string(execution.Status),
			StartedAt:  u12Time(execution.StartedAt),
			FinishedAt: u12Time(execution.FinishedAt),
			Error:      "",
		}
		if canRead {
			view.Error = u12String(execution.ErrorDetails)
		}
		if execution.Duration != nil {
			duration := execution.Duration.Float64()
			view.Duration = &duration
		}
		props.Executions = append(props.Executions, view)

		if openUUID != "" && execution.UUID == openUUID {
			props.Log = u12Log(r, execution, canRead)
		}
	}

	return nil
}

func u12Log(r *web.Request, execution *models.ScheduledTaskExecution, canRead bool) *u12ExecutionLog {
	logPage, err := strconv.Atoi(r.URL.Query().Get("log_page"))
	if err != nil || logPage < 1 {
		logPage = 1
	}
	log := &u12ExecutionLog{UUID: execution.UUID, Page: logPage, Lines: []string{}}
	switch {
	case !canRead:
		log.Hidden = true
		log.Lines = []string{u12TaskHidden}
	case execution.Message == nil || *execution.Message == "":
		log.Lines = []string{"Waiting for task output..."}
	default:
		lines := strings.Split(*execution.Message, "\n")
		limit := logPage * u12LogsPerPage
		if len(lines) > limit {
			log.HasMore = true
			lines = lines[:limit]
		}
		log.Lines = lines
	}

	return log
}

type u12TaskForm struct {
	Name      string `json:"name"`
	Command   string `json:"command"`
	Frequency string `json:"frequency"`
	Container string `json:"container"`
	Timeout   string `json:"timeout"`
	UseShell  bool   `json:"use_shell"`
	Enabled   bool   `json:"enabled"`
}

func u12ValidateTask(form u12TaskForm) (int32, validation.Errors) {
	var invalid validation.Errors
	if strings.TrimSpace(form.Name) == "" {
		invalid.Add("name", "The name field is required.")
	}
	if strings.TrimSpace(form.Command) == "" {
		invalid.Add("command", "The command field is required.")
	}
	switch {
	case strings.TrimSpace(form.Frequency) == "":
		invalid.Add("frequency", "The frequency field is required.")
	case !u12CronValid(form.Frequency):
		invalid.Add("frequency", "Invalid Cron / Human expression.")
	}
	timeout, err := strconv.Atoi(u12Default(form.Timeout, "300"))
	if err != nil || timeout < 60 || timeout > 36000 {
		invalid.Add("timeout", "The timeout must be between 60 and 36000.")
	}

	return int32(timeout), invalid
}

func u12TasksHref(page *u12Page, task string) string {
	href := u12Base(page) + "/scheduled-tasks"
	if task != "" {
		href += "?task_uuid=" + task
	}

	return href
}

// U12TaskCreate answers the add form.
func U12TaskCreate(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12ApplicationOrService)
	if failure != nil {
		return failure
	}
	var form u12TaskForm
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	timeout, invalid := u12ValidateTask(form)
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	task := models.ScheduledTask{
		Name:      strings.TrimSpace(form.Name),
		Command:   strings.TrimSpace(form.Command),
		Frequency: strings.TrimSpace(form.Frequency),
		Container: u12Pointer(strings.TrimSpace(form.Container)),
		Timeout:   timeout,
		UseShell:  form.UseShell,
		Enabled:   true,
		TeamID:    page.TeamID,
	}
	id := page.Resource.ID
	if page.Resource.Kind == kindApplication {
		task.ApplicationID = &id
	} else {
		task.ServiceID = &id
	}
	if err := model.Create(r.Context(), &task); err != nil {
		return web.Fail(fmt.Errorf("create scheduled task %q: %w", task.Name, err))
	}
	if !form.UseShell {
		// A false value of a column with a database default is left out of the insert.
		if err := model.Refresh(r.Context(), &task); err != nil {
			return web.Fail(fmt.Errorf("reload scheduled task %s: %w", task.UUID, err))
		}
		if err := model.Update(r.Context(), &task, db.Values{"use_shell": false}); err != nil {
			return web.Fail(fmt.Errorf("store the shell switch of task %s: %w", task.UUID, err))
		}
	}
	u12Audit(r, page, "ui.scheduled_task.created", map[string]any{"scheduled_task_uuid": task.UUID, "scheduled_task_name": task.Name})
	u12Toast(r, "success", "Scheduled task added.")

	return web.Redirect(u12TasksHref(page, ""))
}

func u12Pointer(value string) *string {
	return &value
}

func u12FindTask(r *web.Request, page *u12Page) (*models.ScheduledTask, *web.Response) {
	task, err := u12TaskQuery(page).WhereEq("uuid", r.PathValue("task_uuid")).First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load scheduled task %q: %w", r.PathValue("task_uuid"), err))
	}

	return &task, nil
}

// U12TaskUpdate answers the edit form and the enable switch of one task.
func U12TaskUpdate(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12ApplicationOrService)
	if failure != nil {
		return failure
	}
	task, failure := u12FindTask(r, page)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateScheduledTask(task)); err != nil {
		return web.Fail(err)
	}
	var form u12TaskForm
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	timeout, invalid := u12ValidateTask(form)
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	values := db.Values{
		"name":      strings.TrimSpace(form.Name),
		"command":   strings.TrimSpace(form.Command),
		"frequency": strings.TrimSpace(form.Frequency),
		"container": strings.TrimSpace(form.Container),
		"timeout":   timeout,
		"use_shell": form.UseShell,
		"enabled":   form.Enabled,
	}
	if err := model.Update(r.Context(), task, values); err != nil {
		return web.Fail(fmt.Errorf("update scheduled task %s: %w", task.UUID, err))
	}
	u12Audit(r, page, "ui.scheduled_task.updated", map[string]any{"scheduled_task_uuid": task.UUID, "scheduled_task_name": task.Name})
	u12Toast(r, "success", "Scheduled task updated.")

	return web.Redirect(u12TasksHref(page, task.UUID))
}

// U12TaskToggle answers the enable and disable switch.
func U12TaskToggle(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12ApplicationOrService)
	if failure != nil {
		return failure
	}
	task, failure := u12FindTask(r, page)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateScheduledTask(task)); err != nil {
		return web.Fail(err)
	}
	enabled := !task.Enabled
	if err := model.Update(r.Context(), task, db.Values{"enabled": enabled}); err != nil {
		return web.Fail(fmt.Errorf("toggle scheduled task %s: %w", task.UUID, err))
	}
	u12Audit(r, page, "ui.scheduled_task.updated", map[string]any{"scheduled_task_uuid": task.UUID, "scheduled_task_name": task.Name, "changed_fields": []string{"enabled"}})
	if enabled {
		u12Toast(r, "success", "Scheduled task enabled.")
	} else {
		u12Toast(r, "success", "Scheduled task disabled.")
	}

	return web.Redirect(u12TasksHref(page, task.UUID))
}

// U12TaskDelete answers the delete button.
func U12TaskDelete(r *web.Request) *web.Response {
	page, failure := u12Load(r)
	if failure != nil {
		return failure
	}
	if !u12ApplicationOrService(page.Resource) {
		return web.Abort(404)
	}
	task, failure := u12FindTask(r, page)
	if failure != nil {
		return failure
	}
	if failure := u12Authorize(r, page, page.Resource.canDelete); failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeleteScheduledTask(task)); err != nil {
		return web.Fail(err)
	}
	if err := model.Delete(r.Context(), task); err != nil {
		return web.Fail(fmt.Errorf("delete scheduled task %s: %w", task.UUID, err))
	}
	u12Audit(r, page, "ui.scheduled_task.deleted", map[string]any{"scheduled_task_uuid": task.UUID, "scheduled_task_name": task.Name})
	u12Toast(r, "success", "Scheduled task deleted.")

	return web.Redirect(u12TasksHref(page, ""))
}

// U12TaskExecute answers the run now button.
func U12TaskExecute(r *web.Request) *web.Response {
	page, failure := u12Write(r, u12ApplicationOrService)
	if failure != nil {
		return failure
	}
	task, failure := u12FindTask(r, page)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateScheduledTask(task)); err != nil {
		return web.Fail(err)
	}
	if _, err := queue.Dispatch(r, jobs.NewScheduledTask(task, "")); err != nil {
		return web.Fail(fmt.Errorf("queue scheduled task %s: %w", task.UUID, err))
	}
	u12Audit(r, page, "ui.scheduled_task.executed", map[string]any{"scheduled_task_uuid": task.UUID, "scheduled_task_name": task.Name})
	u12Toast(r, "success", "Scheduled task executed.")

	return web.Redirect(u12TasksHref(page, task.UUID))
}
