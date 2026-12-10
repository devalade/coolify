package services

// X-04c: the environment variable endpoints of a service, which the MCP tool
// table calls through manage_env.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/middleware"
	"app/models"
	"app/policies"
)

var x04cEnvKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)

// x04cEnvFields are the body keys of an environment variable write.
var x04cEnvFields = []string{"key", "value", "is_literal", "is_multiline", "is_shown_once", "comment"}

// X04cEnvIndex answers GET /api/v1/services/{uuid}/envs.
func X04cEnvIndex(r *web.Request) *web.Response {
	return x04cServiceOf(r, func(service *models.Service, _ int64) *web.Response {
		variables, err := x04cServiceVariables(r, service)
		if err != nil {
			return web.Fail(err)
		}
		secrets := x04cCanReadSecrets(r)
		body := make([]any, 0, len(variables))
		for index := range variables {
			body = append(body, x04cEnvArray(&variables[index], secrets))
		}

		return web.JSON(body)
	})
}

// X04cEnvCreate answers POST /api/v1/services/{uuid}/envs.
func X04cEnvCreate(r *web.Request) *web.Response {
	input, failure := x04cServiceBody(r)
	if failure != nil {
		return failure
	}
	if key, ok := input["key"].(string); ok {
		input["key"] = strings.TrimSpace(key)
	}
	if errors := x04cEnvErrors(input); len(errors) > 0 {
		return x04cServiceValidation(errors)
	}

	return x04cServiceOf(r, func(service *models.Service, teamID int64) *web.Response {
		key := x04cEnvStoredKey(input)
		existing, err := x04cServiceVariableByKey(r, service, key)
		if err != nil {
			return web.Fail(err)
		}
		if existing != nil {
			return x04cEnvExists()
		}

		variable, err := x04cCreateServiceVariable(r, service, input, key)
		if err != nil {
			if strings.Contains(err.Error(), "23505") {
				return x04cEnvExists()
			}

			return web.Fail(err)
		}

		audit.LogRequest(r, "api.service.env_created", map[string]any{
			"team_id":      teamID,
			"service_uuid": service.UUID,
			"env_uuid":     variable.UUID,
			"env_key":      variable.Key,
		}, "info")

		return web.JSON(x04cEnvArray(variable, x04cCanReadSecrets(r))).WithStatus(http.StatusCreated)
	})
}

// X04cEnvUpdate answers PATCH /api/v1/services/{uuid}/envs.
func X04cEnvUpdate(r *web.Request) *web.Response {
	input, failure := x04cServiceBody(r)
	if failure != nil {
		return failure
	}
	if key, ok := input["key"].(string); ok {
		input["key"] = strings.TrimSpace(key)
	}
	if errors := x04cEnvErrors(input); len(errors) > 0 {
		return x04cServiceValidation(errors)
	}

	return x04cServiceOf(r, func(service *models.Service, teamID int64) *web.Response {
		key := x04cEnvStoredKey(input)
		variable, err := x04cServiceVariableByKey(r, service, key)
		if err != nil {
			return web.Fail(err)
		}
		if variable == nil {
			return x04cServiceMessage(http.StatusNotFound, "Environment variable not found.")
		}

		values := x04cEnvValues(input)
		if len(values) > 0 {
			if err := model.Update(r, variable, values); err != nil {
				return web.Fail(fmt.Errorf("update environment variable %s: %w", variable.UUID, err))
			}
			refreshed, err := model.Find[models.EnvironmentVariable](r.Context(), variable.ID)
			if err != nil {
				return web.Fail(fmt.Errorf("reload environment variable %s: %w", variable.UUID, err))
			}
			variable = &refreshed
		}

		changed := []string{}
		for _, field := range []string{"value", "is_literal", "is_multiline", "is_shown_once", "comment"} {
			if _, present := input[field]; present {
				changed = append(changed, field)
			}
		}
		if len(changed) > 0 {
			audit.LogRequest(r, "api.service.env_updated", map[string]any{
				"team_id":        teamID,
				"service_uuid":   service.UUID,
				"env_uuid":       variable.UUID,
				"env_key":        variable.Key,
				"changed_fields": changed,
			}, "info")
		}

		return web.JSON(x04cEnvArray(variable, x04cCanReadSecrets(r))).WithStatus(http.StatusCreated)
	})
}

// X04cEnvBulk answers PATCH /api/v1/services/{uuid}/envs/bulk.
func X04cEnvBulk(r *web.Request) *web.Response {
	raw := r.URL.Query().Get("data")
	if raw == "" {
		return x04cServiceMessage(http.StatusBadRequest, "Bulk data is required.")
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(raw), &items); err != nil || len(items) == 0 {
		return x04cServiceMessage(http.StatusBadRequest, "Bulk data is required.")
	}

	cleaned := make([]map[string]any, 0, len(items))
	for _, entry := range items {
		filtered := map[string]any{}
		for _, field := range x04cEnvFields {
			if value, present := entry[field]; present {
				filtered[field] = value
			}
		}
		if key, ok := filtered["key"].(string); ok {
			filtered["key"] = strings.TrimSpace(key)
		}
		if errors := x04cEnvErrors(filtered); len(errors) > 0 {
			return x04cServiceValidation(errors)
		}
		cleaned = append(cleaned, filtered)
	}

	return x04cServiceOf(r, func(service *models.Service, teamID int64) *web.Response {
		body := make([]any, 0, len(cleaned))
		secrets := x04cCanReadSecrets(r)
		for _, item := range cleaned {
			key := x04cEnvStoredKey(item)
			variable, err := x04cUpsertServiceVariable(r, service, item, key)
			if err != nil {
				return web.Fail(err)
			}
			body = append(body, x04cEnvArray(variable, secrets))
		}

		audit.LogRequest(r, "api.service.env_bulk_upserted", map[string]any{
			"team_id":      teamID,
			"service_uuid": service.UUID,
			"env_count":    len(body),
		}, "info")

		return web.JSON(body).WithStatus(http.StatusCreated)
	})
}

// X04cEnvDestroy answers DELETE /api/v1/services/{uuid}/envs/{env_uuid}.
func X04cEnvDestroy(r *web.Request) *web.Response {
	return x04cServiceOf(r, func(service *models.Service, teamID int64) *web.Response {
		variable, err := model.Query[models.EnvironmentVariable]().
			WhereEq("uuid", r.PathValue("env_uuid")).
			WhereEq("resourceable_type", models.ServiceMorphName).
			WhereEq("resourceable_id", service.ID).
			First(r)
		if db.IsNotFound(err) {
			return x04cServiceMessage(http.StatusNotFound, "Environment variable not found.")
		}
		if err != nil {
			return web.Fail(fmt.Errorf("load environment variable %s: %w", r.PathValue("env_uuid"), err))
		}
		if _, err := db.Table("environment_variables").WhereEq("id", variable.ID).Delete(r.Context()); err != nil {
			return web.Fail(fmt.Errorf("delete environment variable %s: %w", variable.UUID, err))
		}

		audit.LogRequest(r, "api.service.env_deleted", map[string]any{
			"team_id":      teamID,
			"service_uuid": service.UUID,
			"env_uuid":     variable.UUID,
			"env_key":      variable.Key,
		}, "info")

		return web.JSON(map[string]any{"message": "Environment variable deleted."})
	})
}

// x04cServiceOf loads the service of the path, then runs the handler.
func x04cServiceOf(r *web.Request, handle func(*models.Service, int64) *web.Response) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ManageServiceEnvironment(service)); err != nil {
		return web.Fail(err)
	}

	return handle(service, teamID)
}

// x04cServiceVariables lists the variables of a service in stored order.
func x04cServiceVariables(r *web.Request, service *models.Service) ([]models.EnvironmentVariable, error) {
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", service.ID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the variables of service %s: %w", service.UUID, err)
	}

	return variables, nil
}

// x04cEnvArray is one variable of a service as serializeApiResponse() shows it.
func x04cEnvArray(variable *models.EnvironmentVariable, secrets bool) map[string]any {
	array := map[string]any{
		"key":                   variable.Key,
		"is_preview":            variable.IsPreview,
		"created_at":            variable.CreatedAt,
		"updated_at":            variable.UpdatedAt,
		"is_shown_once":         variable.IsShownOnce,
		"is_multiline":          variable.IsMultiline,
		"version":               variable.Version,
		"is_literal":            variable.IsLiteral,
		"uuid":                  variable.UUID,
		"order":                 variable.Order,
		"is_required":           variable.IsRequired,
		"is_shared":             variable.IsShared,
		"is_runtime":            variable.IsRuntime,
		"is_buildtime":          variable.IsBuildtime,
		"comment":               variable.Comment,
		"preserve_compose_null": variable.PreserveComposeNull,
		"is_really_required":    variable.IsReallyRequired(),
		"is_buildpack_control":  variable.IsBuildpackControl(),
		"is_coolify":            variable.IsCoolify(),
	}
	if !variable.IsShownOnce && secrets {
		value := variable.PlainValue()
		array["value"] = value
		array["real_value"] = value
	}

	return array
}

// x04cCanReadSecrets reports whether the token may read environment values.
func x04cCanReadSecrets(r *web.Request) bool {
	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	if !flags.HasReadSensitiveAbility {
		return false
	}
	if flags.CanReadSensitive {
		return true
	}

	return false
}

// x04cServiceBody reads a JSON object body.
func x04cServiceBody(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(1 << 20)
	if err != nil {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(trimmed), &body); err != nil {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	if len(body) == 0 {
		return nil, x04cServiceMessage(http.StatusUnprocessableEntity, "Empty JSON.")
	}

	return body, nil
}

// x04cEnvStoredKey is the key the controller stores: trimmed, spaces replaced.
func x04cEnvStoredKey(input map[string]any) string {
	key, _ := input["key"].(string)

	return strings.ReplaceAll(strings.TrimSpace(key), " ", "_")
}

// x04cEnvErrors is the validator of the variable writes.
func x04cEnvErrors(input map[string]any) map[string][]string {
	errors := map[string][]string{}
	for field := range input {
		known := false
		for _, candidate := range x04cEnvFields {
			if field == candidate {
				known = true
				break
			}
		}
		if !known {
			errors[field] = []string{"This field is not allowed."}
		}
	}

	key, present := input["key"]
	if !present || key == nil {
		errors["key"] = []string{"The key field is required."}
	} else if text, ok := key.(string); !ok {
		errors["key"] = []string{"The key field must be a string."}
	} else if !x04cEnvKeyPattern.MatchString(strings.TrimSpace(text)) {
		errors["key"] = []string{"The key format is invalid."}
	}
	if value, present := input["value"]; present && value != nil {
		if _, ok := value.(string); !ok {
			errors["value"] = []string{"The value field must be a string."}
		}
	}
	for _, field := range []string{"is_literal", "is_multiline", "is_shown_once"} {
		if value, present := input[field]; present {
			if _, ok := value.(bool); !ok {
				errors[field] = []string{"The " + strings.ReplaceAll(field, "_", " ") + " field must be true or false."}
			}
		}
	}
	if value, present := input["comment"]; present && value != nil {
		text, ok := value.(string)
		if !ok {
			errors["comment"] = []string{"The comment field must be a string."}
		} else if len(text) > 256 {
			errors["comment"] = []string{"The comment field must not be greater than 256 characters."}
		}
	}

	return errors
}

// x04cServiceVariableByKey finds a variable of a service by key.
func x04cServiceVariableByKey(r *web.Request, service *models.Service, key string) (*models.EnvironmentVariable, error) {
	variable, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", service.ID).
		WhereEq("key", key).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load variable %s of service %s: %w", key, service.UUID, err)
	}

	return &variable, nil
}

// x04cVariableAttributes builds the columns of a new service variable.
func x04cVariableAttributes(service *models.Service, input map[string]any, key string) *models.EnvironmentVariable {
	morph := models.ServiceMorphName
	id := service.ID

	variable := &models.EnvironmentVariable{
		Key:              key,
		ResourceableType: &morph,
		ResourceableID:   &id,
	}
	if value, present := input["value"]; present {
		if text, ok := value.(string); ok {
			encrypted := crypt.NewEncrypted(text)
			variable.Value = &encrypted
		}
	}
	if flag, ok := input["is_literal"].(bool); ok {
		variable.IsLiteral = flag
	}
	if flag, ok := input["is_multiline"].(bool); ok {
		variable.IsMultiline = flag
	}
	if flag, ok := input["is_shown_once"].(bool); ok {
		variable.IsShownOnce = flag
	}
	if value, present := input["comment"]; present {
		if text, ok := value.(string); ok {
			variable.Comment = &text
		}
	}

	return variable
}

func x04cCreateServiceVariable(r *web.Request, service *models.Service, input map[string]any, key string) (*models.EnvironmentVariable, error) {
	variable := x04cVariableAttributes(service, input, key)
	if err := model.Create(r, variable); err != nil {
		return nil, fmt.Errorf("create variable %s of service %s: %w", key, service.UUID, err)
	}

	return variable, nil
}

func x04cUpsertServiceVariable(r *web.Request, service *models.Service, input map[string]any, key string) (*models.EnvironmentVariable, error) {
	existing, err := x04cServiceVariableByKey(r, service, key)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return x04cCreateServiceVariable(r, service, input, key)
	}

	values := x04cEnvValues(input)
	if len(values) > 0 {
		if err := model.Update(r, existing, values); err != nil {
			return nil, fmt.Errorf("update variable %s of service %s: %w", key, service.UUID, err)
		}
		refreshed, err := model.Find[models.EnvironmentVariable](r.Context(), existing.ID)
		if err != nil {
			return nil, fmt.Errorf("reload variable %s of service %s: %w", key, service.UUID, err)
		}

		return &refreshed, nil
	}

	return existing, nil
}

// x04cEnvValues are the columns an update writes.
func x04cEnvValues(input map[string]any) db.Values {
	values := db.Values{}
	if value, present := input["value"]; present {
		if text, ok := value.(string); ok {
			values["value"] = text
		} else if value == nil {
			values["value"] = nil
		}
	}
	if flag, ok := input["is_literal"].(bool); ok {
		values["is_literal"] = flag
	}
	if flag, ok := input["is_multiline"].(bool); ok {
		values["is_multiline"] = flag
	}
	if flag, ok := input["is_shown_once"].(bool); ok {
		values["is_shown_once"] = flag
	}
	if value, present := input["comment"]; present {
		if text, ok := value.(string); ok {
			values["comment"] = text
		} else if value == nil {
			values["comment"] = nil
		}
	}

	return values
}

func x04cEnvExists() *web.Response {
	return x04cServiceMessage(http.StatusConflict, "Environment variable already exists. Use PATCH request to update it.")
}
