package scheduledtasks

import (
	"fmt"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/handlers/applications"
	"app/handlers/services"
	"app/internal/apiresponse"
	"app/internal/audit"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/policies"
)

// a14TaskFields are the body keys that create and update a scheduled task.
var a14TaskFields = []string{"name", "command", "frequency", "container", "timeout", "use_shell", "enabled"}

// ApplicationTasksIndex answers GET /applications/{uuid}/scheduled-tasks.
func ApplicationTasksIndex(r *web.Request) *web.Response { return a14TasksIndex(r, "application") }

// ServiceTasksIndex answers GET /services/{uuid}/scheduled-tasks.
func ServiceTasksIndex(r *web.Request) *web.Response { return a14TasksIndex(r, "service") }

// ApplicationTaskCreate answers POST /applications/{uuid}/scheduled-tasks.
func ApplicationTaskCreate(r *web.Request) *web.Response { return a14TaskCreate(r, "application") }

// ServiceTaskCreate answers POST /services/{uuid}/scheduled-tasks.
func ServiceTaskCreate(r *web.Request) *web.Response { return a14TaskCreate(r, "service") }

// ApplicationTaskUpdate answers PATCH
// /applications/{uuid}/scheduled-tasks/{task_uuid}.
func ApplicationTaskUpdate(r *web.Request) *web.Response { return a14TaskUpdate(r, "application") }

// ServiceTaskUpdate answers PATCH /services/{uuid}/scheduled-tasks/{task_uuid}.
func ServiceTaskUpdate(r *web.Request) *web.Response { return a14TaskUpdate(r, "service") }

// ApplicationTaskDelete answers DELETE
// /applications/{uuid}/scheduled-tasks/{task_uuid}.
func ApplicationTaskDelete(r *web.Request) *web.Response { return a14TaskDelete(r, "application") }

// ServiceTaskDelete answers DELETE /services/{uuid}/scheduled-tasks/{task_uuid}.
func ServiceTaskDelete(r *web.Request) *web.Response { return a14TaskDelete(r, "service") }

// ApplicationTaskExecutions answers GET
// /applications/{uuid}/scheduled-tasks/{task_uuid}/executions.
func ApplicationTaskExecutions(r *web.Request) *web.Response {
	return a14TaskExecutions(r, "application")
}

// ServiceTaskExecutions answers GET
// /services/{uuid}/scheduled-tasks/{task_uuid}/executions.
func ServiceTaskExecutions(r *web.Request) *web.Response { return a14TaskExecutions(r, "service") }

// ApplicationTaskExecute answers POST
// /applications/{uuid}/scheduled-tasks/{task_uuid}/execute.
func ApplicationTaskExecute(r *web.Request) *web.Response { return a14TaskExecute(r, "application") }

// ServiceTaskExecute answers POST
// /services/{uuid}/scheduled-tasks/{task_uuid}/execute.
func ServiceTaskExecute(r *web.Request) *web.Response { return a14TaskExecute(r, "service") }

func a14TasksIndex(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	res, failure := a14FindResource(r, kind, teamID, "")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelRead); failure != nil {
		return failure
	}

	tasks, err := a14TasksOf(r, res)
	if err != nil {
		return web.Fail(err)
	}

	bodies := make([]map[string]any, 0, len(tasks))
	for index := range tasks {
		body, err := a14TaskPayload(r, &tasks[index], res.resource, true)
		if err != nil {
			return web.Fail(err)
		}
		bodies = append(bodies, body)
	}

	return web.JSON(bodies)
}

func a14TaskCreate(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	res, failure := a14FindResource(r, kind, teamID, "")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelWrite); failure != nil {
		return failure
	}

	body, invalid := apiresponse.A13Body(r)
	if invalid != nil {
		return invalid
	}

	errors := a14ValidateTask(body, true)
	a14MergeErrors(errors, a14UnknownFields(body, a14TaskFields))
	if frequency, present := body["frequency"]; present && len(errors["frequency"]) == 0 {
		if text, ok := frequency.(string); !ok || !a14CronValid(text) {
			a14AddError(errors, "frequency", "Invalid cron expression or frequency format.")
		}
	}
	if len(errors) > 0 {
		return a14ValidationFailed(errors)
	}

	enabled := true
	if value, present := body["enabled"]; present {
		enabled = a14Boolean(value)
	}
	if enabled && !a14HasDeployAbility(r) {
		return a14DeployForbidden("An enabled scheduled task runs commands in the resource containers, so it needs a token with the deploy permission.")
	}

	timeout := int64(300)
	if value, present := body["timeout"]; present {
		timeout = a14Integer(value)
	}
	useShell := true
	if value, present := body["use_shell"]; present {
		useShell = a14Boolean(value)
	}

	task := models.ScheduledTask{
		Name:      fmt.Sprint(body["name"]),
		Command:   fmt.Sprint(body["command"]),
		Frequency: fmt.Sprint(body["frequency"]),
		Container: a14OptionalString(body, "container"),
		Timeout:   int32(timeout),
		UseShell:  useShell,
		Enabled:   enabled,
		TeamID:    teamID,
	}
	if res.app != nil {
		id := res.app.ID
		task.ApplicationID = &id
	} else {
		id := res.service.ID
		task.ServiceID = &id
	}
	if err := model.Create(r, &task); err != nil {
		return web.Fail(fmt.Errorf("create scheduled task %q: %w", task.Name, err))
	}
	if !enabled || !useShell {
		// A zero value of a column with a database default is left out of the
		// insert, so the row must be told the submitted false explicitly.
		if err := model.Refresh(r, &task); err != nil {
			return web.Fail(fmt.Errorf("reload scheduled task %s: %w", task.UUID, err))
		}
		if err := model.Update(r, &task, db.Values{"enabled": enabled, "use_shell": useShell}); err != nil {
			return web.Fail(fmt.Errorf("store the switches of scheduled task %s: %w", task.UUID, err))
		}
	}

	a14Audit(r, "api.scheduled_task.created", a14TaskAudit(task, res, teamID))
	body, err := a14TaskPayload(r, &task, res.resource, enabled)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(body).WithStatus(http.StatusCreated)
}

func a14TaskUpdate(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	res, failure := a14FindResource(r, kind, teamID, "")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelWrite); failure != nil {
		return failure
	}

	body, invalid := apiresponse.A13Body(r)
	if invalid != nil {
		return invalid
	}
	if len(body) == 0 {
		return a14Message(http.StatusUnprocessableEntity, "At least one field must be provided.")
	}

	errors := a14ValidateTask(body, false)
	a14MergeErrors(errors, a14UnknownFields(body, a14TaskFields))
	if frequency, present := body["frequency"]; present && len(errors["frequency"]) == 0 {
		if text, ok := frequency.(string); !ok || !a14CronValid(text) {
			a14AddError(errors, "frequency", "Invalid cron expression or frequency format.")
		}
	}
	if len(errors) > 0 {
		return a14ValidationFailed(errors)
	}

	task, failure := a14FindTask(r, res, r.PathValue("task_uuid"))
	if failure != nil {
		return failure
	}

	enabled := task.Enabled
	if value, present := body["enabled"]; present {
		enabled = a14Boolean(value)
	}
	if enabled && !a14HasDeployAbility(r) {
		return a14DeployForbidden("An enabled scheduled task runs commands in the resource containers, so it needs a token with the deploy permission.")
	}

	values := db.Values{}
	if value, present := body["name"]; present {
		values["name"] = value
	}
	if value, present := body["command"]; present {
		values["command"] = value
	}
	if value, present := body["frequency"]; present {
		values["frequency"] = value
	}
	if value, present := body["container"]; present {
		values["container"] = value
	}
	if value, present := body["timeout"]; present {
		values["timeout"] = int32(a14Integer(value))
	}
	if value, present := body["use_shell"]; present {
		values["use_shell"] = a14Boolean(value)
	}
	if value, present := body["enabled"]; present {
		values["enabled"] = a14Boolean(value)
	}

	if err := model.Update(r, task, values); err != nil {
		return web.Fail(fmt.Errorf("update scheduled task %s: %w", task.UUID, err))
	}

	a14Audit(r, "api.scheduled_task.updated", a14TaskAudit(*task, res, teamID))
	payload, err := a14TaskPayload(r, task, res.resource, true)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(payload)
}

func a14TaskDelete(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	res, failure := a14FindResource(r, kind, teamID, "")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelDelete); failure != nil {
		return failure
	}

	task, failure := a14FindTask(r, res, r.PathValue("task_uuid"))
	if failure != nil {
		return failure
	}

	attributes := a14TaskAudit(*task, res, teamID)
	if err := model.Delete(r, task); err != nil {
		return web.Fail(fmt.Errorf("delete scheduled task %s: %w", task.UUID, err))
	}

	a14Audit(r, "api.scheduled_task.deleted", attributes)

	return a14Message(http.StatusOK, "Scheduled task deleted.")
}

func a14TaskExecutions(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	res, failure := a14FindResource(r, kind, teamID, "")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelRead); failure != nil {
		return failure
	}

	task, failure := a14FindTask(r, res, r.PathValue("task_uuid"))
	if failure != nil {
		return failure
	}
	sensitive, err := a14CanReadSensitive(r, res.resource)
	if err != nil {
		return web.Fail(err)
	}

	executions, err := model.Query[models.ScheduledTaskExecution]().
		WhereEq("scheduled_task_id", task.ID).
		OrderByDesc("created_at").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the executions of scheduled task %s: %w", task.UUID, err))
	}

	bodies := make([]map[string]any, 0, len(executions))
	for index := range executions {
		bodies = append(bodies, a14ExecutionPayload(&executions[index], sensitive))
	}

	return web.JSON(bodies)
}

// a14TaskExecute queues one run of a task. The queued work belongs to J-02, so
// this endpoint records the audit event and answers the message of PHP.
func a14TaskExecute(r *web.Request, kind string) *web.Response {
	teamID, failure := a14TeamID(r)
	if failure != nil {
		return failure
	}
	res, failure := a14FindResource(r, kind, teamID, "")
	if failure != nil {
		return failure
	}
	if failure := a14AuthorizeUpdate(r, res, policies.LevelWrite); failure != nil {
		return failure
	}

	task, failure := a14FindTask(r, res, r.PathValue("task_uuid"))
	if failure != nil {
		return failure
	}

	if _, err := queue.Dispatch(r, jobs.NewScheduledTask(task, "")); err != nil {
		return web.Fail(fmt.Errorf("queue scheduled task %s: %w", task.UUID, err))
	}

	a14Audit(r, "api.scheduled_task.executed", a14TaskAudit(*task, res, teamID))

	return a14Message(http.StatusOK, "Scheduled task execution queued.")
}

// a14AuthorizeUpdate checks one policy level on the resource of the route.
func a14AuthorizeUpdate(r *web.Request, res *a14Resource, level policies.AccessLevel) *web.Response {
	denied := ""
	if level == policies.LevelWrite && res.app != nil {
		denied = "You need at least admin or owner permissions to update this application."
	}

	return a14Authorize(r, res.resource, level, denied)
}

// a14TasksOf lists the tasks of a resource by name, as the PHP relationship
// orders them.
func a14TasksOf(r *web.Request, res *a14Resource) ([]models.ScheduledTask, error) {
	query := model.Query[models.ScheduledTask]().OrderBy("name")
	if res.app != nil {
		query = query.WhereEq("application_id", res.app.ID)
	} else {
		query = query.WhereEq("service_id", res.service.ID)
	}

	tasks, err := query.Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the scheduled tasks of %s %s: %w", res.resource.Type(), res.resource.ResourceUUID(), err)
	}

	return tasks, nil
}

// a14FindTask loads one task of the resource, or answers 404.
func a14FindTask(r *web.Request, res *a14Resource, uuid string) (*models.ScheduledTask, *web.Response) {
	query := model.Query[models.ScheduledTask]().WhereEq("uuid", uuid)
	if res.app != nil {
		query = query.WhereEq("application_id", res.app.ID)
	} else {
		query = query.WhereEq("service_id", res.service.ID)
	}

	task, err := query.First(r)
	if db.IsNotFound(err) {
		return nil, a14Message(http.StatusNotFound, "Scheduled task not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load scheduled task %s: %w", uuid, err))
	}

	return &task, nil
}

// a14TaskPayload builds the array form of a task: the row without its hidden
// columns, its command only for a token that may read it, and the loaded
// resource. includeFailureState is false for a task that was just created
// disabled, because PHP has not written its failure columns yet.
func a14TaskPayload(r *web.Request, task *models.ScheduledTask, resource models.Resource, includeFailureState bool) (map[string]any, error) {
	sensitive, err := a14CanReadSensitive(r, resource)
	if err != nil {
		return nil, err
	}

	body := map[string]any{
		"uuid":                 task.UUID,
		"enabled":              task.Enabled,
		"name":                 task.Name,
		"frequency":            task.Frequency,
		"container":            task.Container,
		"timeout":              task.Timeout,
		"use_shell":            task.UseShell,
		"created_at":           task.CreatedAt,
		"updated_at":           task.UpdatedAt,
		"consecutive_failures": task.ConsecutiveFailures,
		"failing_since":        task.FailingSince,
		"disabled_reason":      task.DisabledReason,
	}
	if sensitive {
		body["command"] = task.Command
	}
	if !includeFailureState {
		delete(body, "consecutive_failures")
		delete(body, "failing_since")
		delete(body, "disabled_reason")
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	if task.ApplicationID != nil {
		application, err := model.Find[models.Application](r.Context(), *task.ApplicationID)
		if err != nil {
			return nil, fmt.Errorf("load the application %d of scheduled task %s: %w", *task.ApplicationID, task.UUID, err)
		}
		payload, err := applications.A14SerializedApplication(r.Context(), &application, flags)
		if err != nil {
			return nil, err
		}
		body["application"] = payload
	} else {
		body["application"] = nil
		if task.ServiceID != nil {
			service, err := model.Find[models.Service](r.Context(), *task.ServiceID)
			if err != nil {
				return nil, fmt.Errorf("load the service %d of scheduled task %s: %w", *task.ServiceID, task.UUID, err)
			}
			payload, err := services.A14SerializedService(r.Context(), &service, flags)
			if err != nil {
				return nil, err
			}
			body["service"] = payload
		} else {
			body["service"] = nil
		}
	}

	return body, nil
}

// a14ExecutionPayload builds the array form of one execution.
func a14ExecutionPayload(execution *models.ScheduledTaskExecution, sensitive bool) map[string]any {
	body := map[string]any{
		"uuid":          execution.UUID,
		"status":        string(execution.Status),
		"error_details": execution.ErrorDetails,
		"finished_at":   execution.FinishedAt,
		"retry_count":   execution.RetryCount,
		"started_at":    execution.StartedAt,
		"created_at":    execution.CreatedAt,
		"updated_at":    execution.UpdatedAt,
		"duration":      nil,
	}
	if execution.Duration != nil {
		body["duration"] = execution.Duration.Float64()
	}
	if sensitive {
		body["message"] = execution.Message
	}

	return body
}

// a14TaskAudit is the context of the audit events of a task.
func a14TaskAudit(task models.ScheduledTask, res *a14Resource, teamID int64) map[string]any {
	resourceType := "service"
	resourceUUID := ""
	if res.app != nil {
		resourceType = "application"
		resourceUUID = res.app.UUID
	} else if res.service != nil {
		resourceUUID = res.service.UUID
	} else {
		resourceUUID = res.resource.ResourceUUID()
	}

	return map[string]any{
		"team_id":       teamID,
		"task_uuid":     task.UUID,
		"task_name":     task.Name,
		"resource_type": resourceType,
		"resource_uuid": resourceUUID,
	}
}

func a14Audit(r *web.Request, event string, attributes map[string]any) {
	audit.LogRequest(r, event, attributes, "")
}

// a14OptionalString reads a body field that may be absent or null.
func a14OptionalString(body map[string]any, field string) *string {
	value, present := body[field]
	if !present || value == nil {
		return nil
	}
	text := fmt.Sprint(value)

	return &text
}
