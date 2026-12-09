package databases

// A-11b: the environment variable endpoints of a standalone database.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// a11bEnvFields are the body keys of an environment variable write.
var a11bEnvFields = []string{"key", "value", "is_literal", "is_multiline", "is_shown_once", "comment"}

// A11bEnvIndex answers GET /api/v1/databases/{uuid}/envs.
func A11bEnvIndex(r *web.Request) *web.Response {
	return a11bOf(r, func(database a11bDatabase, _ int64) *web.Response {
		variables, err := a11bEnvironmentVariables(r.Context(), database)
		if err != nil {
			return web.Fail(err)
		}
		secrets := a11CanReadSecrets(r.Context())
		body := make([]any, 0, len(variables))
		for index := range variables {
			body = append(body, a11bEnvArray(&variables[index], secrets))
		}

		return web.JSON(body)
	})
}

// A11bEnvCreate answers POST /api/v1/databases/{uuid}/envs.
func A11bEnvCreate(r *web.Request) *web.Response {
	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}
	if key, ok := a11bEnvKey(input["key"]); ok {
		input["key"] = strings.TrimSpace(key)
	}
	if errors := a11bEnvInputErrors(input, true); len(errors) > 0 {
		return a11Validation(errors)
	}

	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		key := a11bStoredEnvKey(input)
		existing, err := a11bEnvByKey(r.Context(), database, key)
		if err != nil {
			return web.Fail(err)
		}
		if existing != nil {
			return a11bEnvExists()
		}

		variable, err := a11bCreateEnv(r.Context(), database, input, key)
		if err != nil {
			if isUniqueViolation(err) {
				return a11bEnvExists()
			}

			return web.Fail(err)
		}

		audit.LogRequest(r, "api.database.env_created", map[string]any{
			"team_id":       teamID,
			"database_uuid": database.Row.UUID,
			"env_uuid":      variable.UUID,
			"env_key":       variable.Key,
		}, "info")

		return web.JSON(a11bCreatedEnvArray(variable, a11CanReadSecrets(r.Context()))).WithStatus(http.StatusCreated)
	})
}

// A11bEnvBulk answers PATCH /api/v1/databases/{uuid}/envs/bulk. The PHP
// controller reads the list with $request->get('data'), which does not see a
// JSON body, so a JSON request answers "Bulk data is required." as PHP does.
func A11bEnvBulk(r *web.Request) *web.Response {
	raw := r.URL.Query().Get("data")
	if raw == "" {
		return a11Message(http.StatusBadRequest, "Bulk data is required.")
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(raw), &items); err != nil || len(items) == 0 {
		return a11Message(http.StatusBadRequest, "Bulk data is required.")
	}

	cleaned := make([]map[string]any, 0, len(items))
	for _, entry := range items {
		filtered := map[string]any{}
		for _, field := range a11bEnvFields {
			if value, present := entry[field]; present {
				filtered[field] = value
			}
		}
		if key, ok := a11bEnvKey(filtered["key"]); ok {
			filtered["key"] = strings.TrimSpace(key)
		}
		if errors := a11bEnvInputErrors(filtered, true); len(errors) > 0 {
			return a11Validation(errors)
		}
		cleaned = append(cleaned, filtered)
	}

	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		body := make([]any, 0, len(cleaned))
		secrets := a11CanReadSecrets(r.Context())
		for _, item := range cleaned {
			key := a11bStoredEnvKey(item)
			variable, err := a11bUpsertEnv(r.Context(), database, item, key)
			if err != nil {
				return web.Fail(err)
			}
			body = append(body, a11bCreatedEnvArray(variable, secrets))
		}

		audit.LogRequest(r, "api.database.env_bulk_upserted", map[string]any{
			"team_id":       teamID,
			"database_uuid": database.Row.UUID,
			"env_count":     len(body),
		}, "info")

		return web.JSON(body).WithStatus(http.StatusCreated)
	})
}

// A11bEnvUpdate answers PATCH /api/v1/databases/{uuid}/envs.
func A11bEnvUpdate(r *web.Request) *web.Response {
	input, problem := a10Input(r)
	if problem != nil {
		return problem
	}
	if key, ok := a11bEnvKey(input["key"]); ok {
		input["key"] = strings.TrimSpace(key)
	}
	if errors := a11bEnvInputErrors(input, true); len(errors) > 0 {
		return a11Validation(errors)
	}

	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		key := a11bStoredEnvKey(input)
		variable, err := a11bEnvByKey(r.Context(), database, key)
		if err != nil {
			return web.Fail(err)
		}
		if variable == nil {
			return a11Message(http.StatusNotFound, "Environment variable not found.")
		}

		values := a11bEnvValues(input)
		if len(values) > 0 {
			if err := model.Update(r.Context(), variable, values); err != nil {
				return web.Fail(fmt.Errorf("update environment variable %s: %w", variable.UUID, err))
			}
			refreshed, err := model.Find[models.EnvironmentVariable](r.Context(), variable.ID)
			if err != nil {
				return web.Fail(fmt.Errorf("reload environment variable %s: %w", variable.UUID, err))
			}
			variable = &refreshed
		}

		if changed := a11bEnvChangedFields(input); len(changed) > 0 {
			audit.LogRequest(r, "api.database.env_updated", map[string]any{
				"team_id":        teamID,
				"database_uuid":  database.Row.UUID,
				"env_uuid":       variable.UUID,
				"env_key":        variable.Key,
				"changed_fields": changed,
			}, "info")
		}

		return web.JSON(a11bEnvArray(variable, a11CanReadSecrets(r.Context()))).WithStatus(http.StatusCreated)
	})
}

// A11bEnvDestroy answers DELETE /api/v1/databases/{uuid}/envs/{env_uuid}.
func A11bEnvDestroy(r *web.Request) *web.Response {
	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		variable, err := model.Query[models.EnvironmentVariable]().
			WhereEq("uuid", r.PathValue("env_uuid")).
			WhereEq("resourceable_type", database.Morph).
			WhereEq("resourceable_id", database.ID).
			First(r)
		if db.IsNotFound(err) {
			return a11Message(http.StatusNotFound, "Environment variable not found.")
		}
		if err != nil {
			return web.Fail(fmt.Errorf("load environment variable %s: %w", r.PathValue("env_uuid"), err))
		}

		if _, err := db.Table("environment_variables").WhereEq("id", variable.ID).Delete(r.Context()); err != nil {
			return web.Fail(fmt.Errorf("delete environment variable %s: %w", variable.UUID, err))
		}

		audit.LogRequest(r, "api.database.env_deleted", map[string]any{
			"team_id":       teamID,
			"database_uuid": database.Row.UUID,
			"env_uuid":      variable.UUID,
			"env_key":       variable.Key,
		}, "info")

		return web.JSON(map[string]any{"message": "Environment variable deleted."})
	})
}

// a11bStoredEnvKey is the key the PHP controller stores: trimmed, with spaces
// replaced by underscores.
func a11bStoredEnvKey(input map[string]any) string {
	key, _ := a11bEnvKey(input["key"])

	return strings.ReplaceAll(strings.TrimSpace(key), " ", "_")
}

// a11bEnvByKey finds a variable of the database by key.
func a11bEnvByKey(ctx context.Context, database a11bDatabase, key string) (*models.EnvironmentVariable, error) {
	variable, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", database.Morph).
		WhereEq("resourceable_id", database.ID).
		WhereEq("key", key).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the variable %s of database %s: %w", key, database.Row.UUID, err)
	}

	return &variable, nil
}

// a11bEnvAttributes builds the columns of a new variable from the request.
func a11bEnvAttributes(database a11bDatabase, input map[string]any, key string) *models.EnvironmentVariable {
	morph := database.Morph
	id := database.ID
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
	if flag, ok := a11BoolValue(input, "is_literal"); ok {
		variable.IsLiteral = flag
	}
	if flag, ok := a11BoolValue(input, "is_multiline"); ok {
		variable.IsMultiline = flag
	}
	if flag, ok := a11BoolValue(input, "is_shown_once"); ok {
		variable.IsShownOnce = flag
	}
	if value, present := input["comment"]; present {
		if text, ok := value.(string); ok {
			variable.Comment = &text
		}
	}

	return variable
}

// a11bCreateEnv stores a new variable.
func a11bCreateEnv(ctx context.Context, database a11bDatabase, input map[string]any, key string) (*models.EnvironmentVariable, error) {
	variable := a11bEnvAttributes(database, input, key)
	if err := model.Create(ctx, variable); err != nil {
		return nil, fmt.Errorf("create the variable %s of database %s: %w", key, database.Row.UUID, err)
	}

	return variable, nil
}

// a11bUpsertEnv updates the variable of the key, or creates it.
func a11bUpsertEnv(ctx context.Context, database a11bDatabase, input map[string]any, key string) (*models.EnvironmentVariable, error) {
	existing, err := a11bEnvByKey(ctx, database, key)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return a11bCreateEnv(ctx, database, input, key)
	}

	values := a11bEnvValues(input)
	if len(values) > 0 {
		if err := model.Update(ctx, existing, values); err != nil {
			return nil, fmt.Errorf("update the variable %s of database %s: %w", key, database.Row.UUID, err)
		}
		refreshed, err := model.Find[models.EnvironmentVariable](ctx, existing.ID)
		if err != nil {
			return nil, fmt.Errorf("reload the variable %s of database %s: %w", key, database.Row.UUID, err)
		}

		return &refreshed, nil
	}

	return existing, nil
}

// a11bEnvChangedFields are the request fields that an update wrote.
func a11bEnvChangedFields(input map[string]any) []string {
	changed := make([]string, 0, len(input))
	for _, field := range []string{"value", "is_literal", "is_multiline", "is_shown_once", "comment"} {
		if _, present := input[field]; present {
			changed = append(changed, field)
		}
	}

	return changed
}

// a11bEnvExists answers the PHP 409 of a key that is already stored.
func a11bEnvExists() *web.Response {
	return a11Message(http.StatusConflict, "Environment variable already exists. Use PATCH request to update it.")
}

// isUniqueViolation reports a Postgres unique constraint error, which a
// concurrent create of the same key produces.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "23505")
}
