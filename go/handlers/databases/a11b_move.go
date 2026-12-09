package databases

// A-11b: POST /api/v1/databases/{uuid}/move and /migrate.

import (
	"fmt"
	"net/http"
	"os"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// a11bMoveFields is the body of a move request.
var a11bMoveFields = []string{"environment_uuid"}

// A11bMove answers POST /api/v1/databases/{uuid}/move: the database changes
// environment, and the project follows the environment.
func A11bMove(r *web.Request) *web.Response {
	input, problem := a11bRelaxedInput(r)
	if problem != nil {
		return problem
	}

	return a11bOf(r, func(database a11bDatabase, teamID int64) *web.Response {
		errors := map[string]any{}
		environmentUUID, ok := input["environment_uuid"].(string)
		if !ok || environmentUUID == "" {
			errors["environment_uuid"] = []string{"The environment uuid field is required."}
		}
		for field := range input {
			if !a11ContainsString(a11bMoveFields, field) {
				errors[field] = "This field is not allowed."
			}
		}
		if len(errors) > 0 {
			return a11Validation(errors)
		}

		target, err := model.Query[models.Environment]().
			WhereEq("uuid", environmentUUID).
			WhereIn("project_id", model.Query[models.Project]().WhereEq("team_id", teamID).Select("id")).
			With("project").
			First(r)
		if db.IsNotFound(err) {
			return a11Message(http.StatusNotFound, "Target environment not found or not owned by your team.")
		}
		if err != nil {
			return web.Fail(fmt.Errorf("load environment %s: %w", environmentUUID, err))
		}

		if database.Row.EnvironmentID != nil && *database.Row.EnvironmentID == target.ID {
			return a11Message(http.StatusBadRequest, "Database is already in this environment.")
		}

		var oldEnvironment *models.Environment
		if database.Row.EnvironmentID != nil {
			environment, err := a11bEnvironment(r.Context(), database)
			if err != nil {
				return web.Fail(err)
			}
			oldEnvironment = environment
		}

		if _, err := db.Table(database.Table).WhereEq("id", database.ID).Update(r.Context(), db.Values{
			"environment_id": target.ID,
		}); err != nil {
			return web.Fail(fmt.Errorf("move database %s: %w", database.Row.UUID, err))
		}

		attributes := map[string]any{
			"team_id":               teamID,
			"resource_uuid":         database.Row.UUID,
			"resource_type":         "database",
			"from_project_uuid":     nil,
			"from_environment_uuid": nil,
			"to_project_uuid":       nil,
		}
		if oldEnvironment != nil {
			attributes["from_environment_uuid"] = oldEnvironment.UUID
			if oldEnvironment.Project != nil {
				attributes["from_project_uuid"] = oldEnvironment.Project.UUID
			}
		}
		if target.Project != nil {
			attributes["to_project_uuid"] = target.Project.UUID
		}
		audit.LogRequest(r, "api.database.moved", attributes, "info")

		return web.JSON(map[string]any{
			"message":          "Database moved successfully.",
			"uuid":             database.Row.UUID,
			"project_uuid":     a11bProjectUUID(target.Project),
			"environment_uuid": target.UUID,
		})
	})
}

// a11bProjectUUID is the uuid of the loaded project, or nil.
func a11bProjectUUID(project *models.Project) any {
	if project == nil {
		return nil
	}

	return project.UUID
}

// A11bMigrate answers POST /api/v1/databases/{uuid}/migrate. The PHP endpoint
// exists only on a local instance (isDev); a deployed instance answers 404.
// Moving a database between servers needs MigrateResourceToDestination, which
// is not ported yet, so a local instance answers that the action is not
// available.
func A11bMigrate(r *web.Request) *web.Response {
	if os.Getenv("APP_ENV") != "local" {
		return a11Message(http.StatusNotFound, "Not Found")
	}

	return a11bOf(r, func(database a11bDatabase, _ int64) *web.Response {
		input, problem := a10Input(r)
		if problem != nil {
			return problem
		}

		errors := map[string]any{}
		destinationUUID, ok := input["destination_uuid"].(string)
		if !ok || destinationUUID == "" {
			errors["destination_uuid"] = []string{"The destination uuid field is required."}
		}
		for field := range input {
			if field != "destination_uuid" && field != "migrate_volumes" {
				errors[field] = []string{"This field is not allowed."}
			}
		}
		if value, present := input["migrate_volumes"]; present && !a11IsBool(value) {
			errors["migrate_volumes"] = []string{"The migrate volumes field must be true or false."}
		}
		if len(errors) > 0 {
			return a11Validation(errors)
		}

		return a11Message(http.StatusNotImplemented, "Migrating a database between servers is not available on this instance yet.")
	})
}
