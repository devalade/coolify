package shared

import (
	"encoding/json"
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/web"
)

// A21bMigrationEnabled reports whether the instance is a development
// instance. migrateResourceToDestination() aborts with a 404 on any other, so
// the migrate routes of applications and services answer "not found" there,
// after they have found the resource and checked the policy.
func A21bMigrationEnabled(r *web.Request) bool {
	return config.From(r).App.Env == "local"
}

// A21bMigrationDisabled is the answer of abort(404): an empty message.
func A21bMigrationDisabled() *web.Response {
	return A01Message(http.StatusNotFound, "")
}

// A21bMigrate answers a migrate request on a development instance. It checks
// the body as migrateResourceToDestination() does. MigrateResourceToDestination
// itself is not ported, so a valid request is answered with 501.
func A21bMigrate(r *web.Request) *web.Response {
	input := map[string]any{}
	if raw, err := r.PeekBody(1 << 20); err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &input); err != nil || input == nil {
			input = map[string]any{}
		}
	}

	errors := map[string]any{}
	if destination, ok := input["destination_uuid"].(string); !ok || destination == "" {
		message := "The destination uuid field is required."
		if present, ok := input["destination_uuid"]; ok && present != nil {
			message = "The destination uuid field must be a string."
		}
		errors["destination_uuid"] = []string{message}
	}
	if value, present := input["migrate_volumes"]; present && !a21bBoolean(value) {
		errors["migrate_volumes"] = []string{"The migrate volumes field must be true or false."}
	}
	if len(errors) > 0 {
		return web.JSON(map[string]any{"message": "Validation failed.", "errors": errors}).
			WithStatus(http.StatusUnprocessableEntity)
	}

	extra := map[string]any{}
	for field := range input {
		if field != "destination_uuid" && field != "migrate_volumes" {
			extra[field] = "This field is not allowed."
		}
	}
	if len(extra) > 0 {
		return web.JSON(map[string]any{"message": "Validation failed.", "errors": extra}).
			WithStatus(http.StatusUnprocessableEntity)
	}

	return A01Message(http.StatusNotImplemented, "Migrating a resource between servers is not available on this instance yet.")
}

// a21bBoolean is Laravel's boolean rule: true, false, 1, 0, "1", and "0".
func a21bBoolean(value any) bool {
	switch typed := value.(type) {
	case bool:
		return true
	case string:
		return typed == "1" || typed == "0"
	case float64:
		return typed == 1 || typed == 0
	}

	return false
}
