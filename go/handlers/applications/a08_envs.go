package applications

import (
	"fmt"
	"net/http"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
	"app/policies"
)

// a08EnvFields are the body keys the environment variable endpoints accept.
var a08EnvFields = map[string]bool{
	"key": true, "value": true, "is_preview": true, "is_literal": true,
	"is_multiline": true, "is_shown_once": true, "is_runtime": true,
	"is_buildtime": true, "comment": true,
}

// Envs answers GET /api/v1/applications/{uuid}/envs with the preview and the
// runtime variables of the application.
func Envs(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewApplication(application)); err != nil {
		return web.Fail(err)
	}

	variables, err := a08ApplicationVariables(r, application.ID)
	if err != nil {
		return web.Fail(err)
	}

	payload := make([]map[string]any, 0, len(variables))
	for index := range variables {
		payload = append(payload, a08EnvironmentVariablePayload(r, &variables[index]))
	}

	return web.JSON(payload)
}

// CreateEnv answers POST /api/v1/applications/{uuid}/envs with the uuid of the
// new variable.
func CreateEnv(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	body := a08EnvBody(r)

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ManageApplicationEnvironment(application)); err != nil {
		return web.Fail(err)
	}

	if failure := a08ValidateEnvInput(body, true); failure != nil {
		return failure
	}

	isPreview := a07Bool(body, "is_preview", false)
	key := models.NormalizeEnvironmentVariableKey(a07String(body, "key"))
	exists, err := a08VariableExists(r, application.ID, key, isPreview)
	if err != nil {
		return web.Fail(err)
	}
	if exists {
		return a08EnvironmentVariableExists()
	}

	value := crypt.NewEncrypted(a07String(body, "value"))
	variable := models.EnvironmentVariable{
		Key:              a07String(body, "key"),
		Value:            &value,
		IsPreview:        isPreview,
		IsLiteral:        a07Bool(body, "is_literal", false),
		IsMultiline:      a07Bool(body, "is_multiline", false),
		IsShownOnce:      a07Bool(body, "is_shown_once", false),
		IsRuntime:        a07Bool(body, "is_runtime", true),
		IsBuildtime:      a07Bool(body, "is_buildtime", true),
		Comment:          a07OptionalString(body, "comment"),
		ResourceableType: a08StringPointer(a07ApplicationMorph),
		ResourceableID:   a08Int64Pointer(application.ID),
	}
	if err := model.Create(r, &variable); err != nil {
		if db.IsUniqueViolation(err) {
			return a08EnvironmentVariableExists()
		}

		return web.Fail(fmt.Errorf("create the variable %s of application %s: %w", key, application.UUID, err))
	}

	audit.LogRequest(r, "api.application.env_created", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"env_uuid":         variable.UUID,
		"env_key":          variable.Key,
		"is_preview":       isPreview,
	}, "")

	return web.JSON(map[string]any{"uuid": variable.UUID}).WithStatus(http.StatusCreated)
}

// UpdateEnv answers PATCH /api/v1/applications/{uuid}/envs with the updated
// variable.
func UpdateEnv(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	body, failure := a07Body(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ManageApplicationEnvironment(application)); err != nil {
		return web.Fail(err)
	}

	if failure := a08ValidateEnvInput(body, true); failure != nil {
		return failure
	}

	isPreview := a07Bool(body, "is_preview", false)
	key := models.NormalizeEnvironmentVariableKey(a07String(body, "key"))
	variable, err := a08FindVariableByKey(r, application.ID, key, isPreview)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Environment variable not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(err)
	}

	values := db.Values{}
	if a07Present(body, "value") {
		values["value"] = crypt.NewEncrypted(a07String(body, "value"))
	}
	for _, field := range []string{"is_literal", "is_multiline", "is_shown_once", "is_runtime", "is_buildtime"} {
		if a07Present(body, field) {
			values[field] = a07Bool(body, field, false)
		}
	}
	if a07Present(body, "comment") {
		values["comment"] = a07OptionalString(body, "comment")
	}
	if len(values) > 0 {
		if err := model.Update(r.Context(), variable, values); err != nil {
			return web.Fail(fmt.Errorf("update the variable %s of application %s: %w", variable.UUID, application.UUID, err))
		}
	}

	changed := a08Keys(values)
	if len(changed) > 0 {
		audit.LogRequest(r, "api.application.env_updated", map[string]any{
			"team_id":          teamID,
			"application_uuid": application.UUID,
			"env_uuid":         variable.UUID,
			"env_key":          variable.Key,
			"is_preview":       isPreview,
			"changed_fields":   changed,
		}, "")
	}

	return web.JSON(a08EnvironmentVariablePayload(r, variable)).WithStatus(http.StatusCreated)
}

// BulkEnvs answers PATCH /api/v1/applications/{uuid}/envs/bulk. The PHP
// controller reads its items with $request->get('data'), which only finds route
// attributes, so a JSON body never holds them and the endpoint always answers
// 400. This port keeps that answer until the controller changes.
func BulkEnvs(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	if _, failure := a07Body(r); failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ManageApplicationEnvironment(application)); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"message": "Bulk data is required."}).WithStatus(http.StatusBadRequest)
}

// DeleteEnv answers DELETE /api/v1/applications/{uuid}/envs/{env_uuid}.
func DeleteEnv(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ManageApplicationEnvironment(application)); err != nil {
		return web.Fail(err)
	}

	variable, err := model.Query[models.EnvironmentVariable]().
		WhereEq("uuid", r.PathValue("env_uuid")).
		WhereEq("resourceable_type", a07ApplicationMorph).
		WhereEq("resourceable_id", application.ID).
		First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Environment variable not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find the variable %s of application %s: %w", r.PathValue("env_uuid"), application.UUID, err))
	}

	uuid := variable.UUID
	key := variable.Key
	if err := model.Delete(r, &variable); err != nil {
		return web.Fail(fmt.Errorf("delete the variable %s of application %s: %w", uuid, application.UUID, err))
	}

	audit.LogRequest(r, "api.application.env_deleted", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"env_uuid":         uuid,
		"env_key":          key,
	}, "")

	return web.JSON(map[string]any{"message": "Environment variable deleted."})
}

// a08ApplicationVariables lists the runtime variables followed by the preview
// variables, each ordered by id.
func a08ApplicationVariables(r *web.Request, applicationID int64) ([]models.EnvironmentVariable, error) {
	runtime, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", a07ApplicationMorph).
		WhereEq("resourceable_id", applicationID).
		WhereEq("is_preview", false).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the variables of application %d: %w", applicationID, err)
	}
	preview, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", a07ApplicationMorph).
		WhereEq("resourceable_id", applicationID).
		WhereEq("is_preview", true).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the preview variables of application %d: %w", applicationID, err)
	}

	return append(runtime, preview...), nil
}

func a08FindVariableByKey(r *web.Request, applicationID int64, key string, isPreview bool) (*models.EnvironmentVariable, error) {
	variable, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", a07ApplicationMorph).
		WhereEq("resourceable_id", applicationID).
		WhereEq("is_preview", isPreview).
		WhereEq("key", key).
		First(r)
	if err != nil {
		return nil, err
	}

	return &variable, nil
}

func a08VariableExists(r *web.Request, applicationID int64, key string, isPreview bool) (bool, error) {
	_, err := a08FindVariableByKey(r, applicationID, key, isPreview)
	if db.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return true, nil
}

func a08EnvironmentVariableExists() *web.Response {
	return web.JSON(map[string]any{
		"message": "Environment variable already exists. Use PATCH request to update it.",
	}).WithStatus(http.StatusConflict)
}

// a08EnvBody reads a create body. CreateEnv does not call
// validateIncomingRequest(), so a body that is not a JSON object leaves the
// fields empty and the validation answers 422, as the PHP controller does.
func a08EnvBody(r *web.Request) map[string]any {
	body, failure := a07Body(r)
	if failure != nil {
		return map[string]any{}
	}

	return body
}

// a08ValidateEnvInput runs the validators of the create and update endpoints.
func a08ValidateEnvInput(body map[string]any, keyRequired bool) *web.Response {
	errors := a07Errors{}

	for field := range body {
		if a08EnvFields[field] {
			continue
		}
		errors.add(field, "This field is not allowed.")
	}

	keyValue, keyPresent := body["key"]
	if keyRequired && (!keyPresent || keyValue == nil) {
		errors.add("key", "This field is required.")
	} else if keyPresent && keyValue != nil {
		key, ok := keyValue.(string)
		switch {
		case !ok:
			errors.add("key", "The key field must be a string.")
		default:
			normalized := models.NormalizeEnvironmentVariableKey(key)
			if utf8.RuneCountInString(normalized) > 255 {
				errors.add("key", "The key may not be greater than 255 characters.")
			}
			if !models.IsValidEnvironmentVariableKey(normalized) {
				errors.add("key", "The key field format is invalid.")
			}
		}
	}

	if value, present := body["value"]; present && value != nil {
		if _, ok := value.(string); !ok {
			errors.add("value", "The value field must be a string.")
		}
	}
	for _, field := range []string{"is_preview", "is_literal", "is_multiline", "is_shown_once", "is_runtime", "is_buildtime"} {
		if value, present := body[field]; present && value != nil {
			if !a08IsBoolean(value) {
				errors.add(field, "The "+a07Label(field)+" field must be true or false.")
			}
		}
	}
	if value, present := body["comment"]; present && value != nil {
		comment, ok := value.(string)
		if !ok {
			errors.add("comment", "The comment field must be a string.")
		} else if utf8.RuneCountInString(comment) > 256 {
			errors.add("comment", "The comment may not be greater than 256 characters.")
		}
	}

	if len(errors) > 0 {
		return errors.response()
	}

	return nil
}

func a08StringPointer(value string) *string {
	return &value
}

func a08Int64Pointer(value int64) *int64 {
	return &value
}
