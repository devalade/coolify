// Package scheduledtasks serves the scheduled task and storage backup
// endpoints of the REST API: ScheduledTasksController and
// VolumeBackupsController of task A-14.
package scheduledtasks

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	databases "app/handlers/databases"
	"app/internal/serverchecks"
	"app/middleware"
	"app/models"
	"app/policies"
)

// a14Resource is the application, service, or database an endpoint works on.
type a14Resource struct {
	resource models.Resource
	app      *models.Application
	service  *models.Service
}

// a14TeamID returns the team of the request token, or the invalid token
// response of getTeamIdFromToken().
func a14TeamID(r *web.Request) (int64, *web.Response) {
	teamID, ok := middleware.A16TeamID(r.Context())
	if !ok {
		return 0, a14InvalidToken()
	}

	return teamID, nil
}

func a14InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(http.StatusBadRequest)
}

func a14Message(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// a14ValidationFailed answers the body that a failed customApiValidator()
// produces.
func a14ValidationFailed(errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  errors,
	}).WithStatus(http.StatusUnprocessableEntity)
}

func a14Unauthorized() *web.Response {
	return a14Message(http.StatusForbidden, "This action is unauthorized.")
}

// a14FindResource loads the resource of a route, or answers the 404 body of the
// controller that owns the endpoint. A resource of another team is not found.
func a14FindResource(r *web.Request, kind string, teamID int64, notFoundMessage string) (*a14Resource, *web.Response) {
	uuid := r.PathValue("uuid")
	notFound := map[string]string{
		"application": "Application not found.",
		"service":     "Service not found.",
		"database":    "Database not found.",
	}
	if notFoundMessage != "" {
		notFound = map[string]string{"application": notFoundMessage, "service": notFoundMessage, "database": notFoundMessage}
	}

	switch kind {
	case "application":
		application, err := model.Query[models.Application]().
			WhereRelationEq("environment.project.team", "id", teamID).
			WhereEq("uuid", uuid).
			WhereNull("deleted_at").
			First(r)
		if db.IsNotFound(err) {
			return nil, a14Message(http.StatusNotFound, notFound[kind])
		}
		if err != nil {
			return nil, web.Fail(fmt.Errorf("load application %s: %w", uuid, err))
		}

		return &a14Resource{resource: &application, app: &application}, nil
	case "service":
		service, err := model.Query[models.Service]().
			WhereRelationEq("environment.project.team", "id", teamID).
			WhereEq("uuid", uuid).
			WhereNull("deleted_at").
			First(r)
		if db.IsNotFound(err) {
			return nil, a14Message(http.StatusNotFound, notFound[kind])
		}
		if err != nil {
			return nil, web.Fail(fmt.Errorf("load service %s: %w", uuid, err))
		}

		return &a14Resource{resource: &service, service: &service}, nil
	case "database":
		database, found, err := databases.A14FindDatabase(r.Context(), uuid, teamID)
		if err != nil {
			return nil, web.Fail(fmt.Errorf("load database %s: %w", uuid, err))
		}
		if !found {
			return nil, a14Message(http.StatusNotFound, notFound[kind])
		}

		return &a14Resource{resource: database}, nil
	}

	return nil, a14Message(http.StatusNotFound, "Resource not found.")
}

// a14Allows reports whether the user of the request holds level on the
// resource, as the view, update, and delete policies of PHP do.
func a14Allows(r *web.Request, resource models.Resource, level policies.AccessLevel) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return policies.NewResolver(r.Context()).AllowsResource(r.Context(), user, level, resource)
}

// a14Authorize answers the 403 body of a policy denial.
func a14Authorize(r *web.Request, resource models.Resource, level policies.AccessLevel, denied string) *web.Response {
	allowed, err := a14Allows(r, resource, level)
	if err != nil {
		return web.Fail(err)
	}
	if allowed {
		return nil
	}
	if denied != "" {
		return a14Message(http.StatusForbidden, denied)
	}

	return a14Unauthorized()
}

// a14CanReadSensitive reports whether the request may read the command of a
// task or the message of an execution, as canReadResourceSecretsFromApi() does.
func a14CanReadSensitive(r *web.Request, resource models.Resource) (bool, error) {
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	if flags.CanReadSensitive {
		return true, nil
	}
	if !flags.HasReadSensitiveAbility || resource == nil {
		return false, nil
	}

	return a14Allows(r, resource, policies.LevelReadSensitive)
}

// a14HasDeployAbility reports whether the token holds the deploy ability, or
// root, as RequiresDeployAbility does.
func a14HasDeployAbility(r *web.Request) bool {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return false
	}

	return token.Can("deploy") || token.Can("root")
}

// a14DeployForbidden answers the refusal of a change that runs on a server
// without a deployment.
func a14DeployForbidden(reason string) *web.Response {
	return a14Message(http.StatusForbidden, "Missing required permissions: deploy. "+reason)
}

// a14AllowsTeamWideWrite reports whether the user may use team credentials,
// such as an S3 storage, as ResourceCreatePolicy::useTeamCredentials asks.
func a14AllowsTeamWideWrite(r *web.Request, teamID int64) (bool, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false, nil
	}

	return policies.NewResolver(r.Context()).AllowsTeamWide(r.Context(), user, policies.LevelWrite, teamID)
}

// a14CronValid reports whether a frequency is a cron expression or one of the
// named frequencies that Coolify stores, as validate_cron_expression() checks.
func a14CronValid(frequency string) bool {
	if strings.TrimSpace(frequency) == "" {
		return false
	}
	if _, ok := a14CronNames[frequency]; ok {
		return true
	}

	_, err := serverchecks.ParseCron(frequency)

	return err == nil
}

// a14CronNames are the frequency names of VALID_CRON_STRINGS.
var a14CronNames = map[string]bool{
	"every_minute": true,
	"hourly":       true,
	"daily":        true,
	"weekly":       true,
	"monthly":      true,
	"yearly":       true,
	"@hourly":      true,
	"@daily":       true,
	"@weekly":      true,
	"@monthly":     true,
	"@yearly":      true,
}

// a14Boolean reads a request value the way $request->boolean() does.
func a14Boolean(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "on", "yes":
			return true
		}
	}

	return false
}

// a14Integer reads a request value the way $request->integer() casts it.
func a14Integer(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0
		}

		return int64(parsed)
	case int64:
		return typed
	}

	return 0
}

// a14Float reads a request value the way $request->float() casts it.
func a14Float(value any) float64 {
	switch typed := value.(type) {
	case float64:
		return typed
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0
		}

		return parsed
	}

	return 0
}

// a14IsInteger reports whether a JSON value passes the integer validation rule.
func a14IsInteger(value any) bool {
	switch typed := value.(type) {
	case float64:
		return typed == math.Trunc(typed)
	case string:
		text := strings.TrimSpace(typed)
		if text == "" {
			return false
		}
		if text[0] == '-' || text[0] == '+' {
			text = text[1:]
		}

		return text != "" && a14AllDigits(text)
	}

	return false
}

// a14IsNumeric reports whether a JSON value passes the numeric rule.
func a14IsNumeric(value any) bool {
	switch typed := value.(type) {
	case float64:
		return true
	case string:
		_, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)

		return err == nil
	}

	return false
}

func a14AllDigits(text string) bool {
	for _, char := range text {
		if char < '0' || char > '9' {
			return false
		}
	}

	return true
}

// a14FieldName is the display name that a validation message uses.
func a14FieldName(field string) string {
	return strings.ReplaceAll(field, "_", " ")
}

// a14AddError appends one message to the errors of a field.
func a14AddError(errors map[string][]string, field, message string) {
	errors[field] = append(errors[field], message)
}

// a14ValidationMessage creates the default message of a failed rule.
func a14ValidationMessage(field, rule string) string {
	name := a14FieldName(field)
	switch rule {
	case "required":
		return "This field is required."
	case "string":
		return "The " + name + " field must be a string."
	case "array":
		return "The " + name + " field must be an array."
	case "integer":
		return "The " + name + " field must be an integer."
	case "numeric":
		return "The " + name + " field must be a number."
	case "boolean":
		return "The " + name + " field must be true or false."
	case "max.string":
		return "The " + name + " field must not be greater than 255 characters."
	}

	return "The " + name + " field is invalid."
}

// a14UnknownFields appends the message of every body key that an endpoint does
// not accept.
func a14UnknownFields(body map[string]any, allowed []string) map[string][]string {
	errors := map[string][]string{}
	known := make(map[string]bool, len(allowed))
	for _, field := range allowed {
		known[field] = true
	}
	for field := range body {
		if !known[field] {
			a14AddError(errors, field, "This field is not allowed.")
		}
	}

	return errors
}

// a14MergeErrors copies the messages of source into target.
func a14MergeErrors(target, source map[string][]string) {
	for field, messages := range source {
		target[field] = append(target[field], messages...)
	}
}

// a14ValidateTask reads the fields of a scheduled task body. create reports
// whether the required fields of a new task are checked.
func a14ValidateTask(body map[string]any, create bool) map[string][]string {
	errors := map[string][]string{}
	a14ValidateString(errors, body, "name", create, false, 255)
	a14ValidateString(errors, body, "command", create, false, 0)
	a14ValidateString(errors, body, "frequency", create, false, 255)
	a14ValidateString(errors, body, "container", false, true, 0)
	a14ValidateInteger(errors, body, "timeout", 1, 36000)
	a14ValidateBoolean(errors, body, "use_shell")
	a14ValidateBoolean(errors, body, "enabled")

	return errors
}

// a14ValidateString validates a string field. required reports whether the
// field must be present and non-empty; nullable reports whether a null value is
// accepted.
func a14ValidateString(errors map[string][]string, body map[string]any, field string, required, nullable bool, max int) {
	value, present := body[field]
	if !present {
		if required {
			a14AddError(errors, field, a14ValidationMessage(field, "required"))
		}

		return
	}
	if value == nil {
		switch {
		case required:
			a14AddError(errors, field, a14ValidationMessage(field, "required"))
		case !nullable:
			a14AddError(errors, field, a14ValidationMessage(field, "string"))
		}

		return
	}
	text, ok := value.(string)
	if !ok {
		a14AddError(errors, field, a14ValidationMessage(field, "string"))

		return
	}
	if required && strings.TrimSpace(text) == "" {
		a14AddError(errors, field, a14ValidationMessage(field, "required"))

		return
	}
	if max > 0 && len([]rune(text)) > max {
		a14AddError(errors, field, a14ValidationMessage(field, "max.string"))
	}
}

// a14ValidateInteger validates an optional integer field with its bounds.
func a14ValidateInteger(errors map[string][]string, body map[string]any, field string, minimum, maximum int64) {
	value, present := body[field]
	if !present {
		return
	}
	if value == nil || !a14IsInteger(value) {
		a14AddError(errors, field, a14ValidationMessage(field, "integer"))

		return
	}
	number := a14Integer(value)
	if number < minimum {
		a14AddError(errors, field, fmt.Sprintf("The %s field must be at least %d.", a14FieldName(field), minimum))
	}
	if maximum > 0 && number > maximum {
		a14AddError(errors, field, fmt.Sprintf("The %s field must not be greater than %d.", a14FieldName(field), maximum))
	}
}

// a14ValidateNumeric validates an optional numeric field with its bounds.
func a14ValidateNumeric(errors map[string][]string, body map[string]any, field string, minimum, maximum float64) {
	value, present := body[field]
	if !present {
		return
	}
	if value == nil || !a14IsNumeric(value) {
		a14AddError(errors, field, a14ValidationMessage(field, "numeric"))

		return
	}
	number := a14Float(value)
	if number < minimum {
		a14AddError(errors, field, fmt.Sprintf("The %s field must be at least %s.", a14FieldName(field), a14FormatNumber(minimum)))
	}
	if maximum > 0 && number > maximum {
		a14AddError(errors, field, fmt.Sprintf("The %s field must not be greater than %s.", a14FieldName(field), a14FormatNumber(maximum)))
	}
}

// a14ValidateBoolean validates an optional boolean field.
func a14ValidateBoolean(errors map[string][]string, body map[string]any, field string) {
	value, present := body[field]
	if !present {
		return
	}
	if value == nil {
		a14AddError(errors, field, a14ValidationMessage(field, "boolean"))

		return
	}
	switch typed := value.(type) {
	case bool:
	case float64:
		if typed != 0 && typed != 1 {
			a14AddError(errors, field, a14ValidationMessage(field, "boolean"))
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "0", "1", "true", "false":
		default:
			a14AddError(errors, field, a14ValidationMessage(field, "boolean"))
		}
	default:
		a14AddError(errors, field, a14ValidationMessage(field, "boolean"))
	}
}

// a14FormatNumber prints a bound the way PHP prints it in a validation
// message: 0 rather than 0.0000000.
func a14FormatNumber(value float64) string {
	if value == math.Trunc(value) {
		return strconv.FormatInt(int64(value), 10)
	}

	return strconv.FormatFloat(value, 'f', -1, 64)
}
