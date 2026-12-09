// Package projects serves the projects of the REST API and the environments
// inside them, as App\Http\Controllers\Api\ProjectController does. Each handler
// keeps the PHP order of checks: the token team, the ability middleware, the
// JSON body, the validation body, and the policy of the loaded record.
package projects

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/middleware"
	"app/models"
)

// Index answers GET /api/v1/projects with the projects of the token's team.
func Index(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	projects, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		Select("id", "uuid", "description", "name").
		Get[models.Project](r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the projects of team %d: %w", teamID, err))
	}

	list := make([]a02ProjectSummary, 0, len(projects))
	for _, project := range projects {
		list = append(list, a02ProjectSummary{
			ID:          project.ID,
			UUID:        project.UUID,
			Name:        project.Name,
			Description: project.Description,
		})
	}

	return web.JSON(list)
}

// Show answers GET /api/v1/projects/{uuid} with the project and its environments.
func Show(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("uuid")).
		With("environments").
		First(r)
	if db.IsNotFound(err) {
		return a02Message(404, "Project not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load project %q: %w", r.PathValue("uuid"), err))
	}

	allowed, err := a02CanOpenProject(r, &project)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a02Unauthorized()
	}

	return web.JSON(project)
}

// Store answers POST /api/v1/projects with the uuid of the new project, after
// creating the settings row and the production environment the model event
// creates in PHP.
func Store(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	allowed, err := a02CanCreateProject(r, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a02Unauthorized()
	}

	input, response := a02JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a02Validate(input, a02NameFields(true), a02DescriptionField()); errors != nil {
		return a02ValidationFailed(errors)
	}

	var project models.Project
	err = db.Transaction(r, func(ctx context.Context) error {
		project = models.Project{
			TeamID:      teamID,
			Name:        a02String(input, "name"),
			Description: a02OptionalString(input, "description"),
		}
		if err := model.Create(ctx, &project); err != nil {
			return err
		}

		settings := models.ProjectSetting{ProjectID: project.ID}
		if err := model.Create(ctx, &settings); err != nil {
			return err
		}

		environment := models.Environment{ProjectID: project.ID, Name: "production"}
		return model.Create(ctx, &environment)
	})
	if err != nil {
		return web.Fail(fmt.Errorf("create project for team %d: %w", teamID, err))
	}

	return web.Created(map[string]any{"uuid": project.UUID})
}

// Update answers PATCH /api/v1/projects/{uuid} with 201, as the PHP endpoint does.
func Update(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	input, response := a02JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a02Validate(input, a02NameFields(false), a02DescriptionField()); errors != nil {
		return a02ValidationFailed(errors)
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return a02Message(422, "UUID is required.")
	}

	project, err := a02ProjectByUUID(r, teamID, uuid)
	if db.IsNotFound(err) {
		return a02Message(404, "Project not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a02CanAccessProject(r, &project, a02LevelWrite)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a02Unauthorized()
	}

	values := db.Values{}
	if _, present := input["name"]; present {
		values["name"] = a02String(input, "name")
	}
	if _, present := input["description"]; present {
		values["description"] = a02OptionalString(input, "description")
	}
	if err := model.Update(r, &project, values); err != nil {
		return web.Fail(fmt.Errorf("update project %q: %w", uuid, err))
	}

	return web.JSON(map[string]any{
		"uuid":        project.UUID,
		"name":        project.Name,
		"description": project.Description,
	}).WithStatus(201)
}

// Destroy answers DELETE /api/v1/projects/{uuid} when the project holds no resource.
func Destroy(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return a02Message(422, "UUID is required.")
	}

	project, err := a02ProjectByUUID(r, teamID, uuid)
	if db.IsNotFound(err) {
		return a02Message(404, "Project not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a02CanAccessProject(r, &project, a02LevelDelete)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a02Unauthorized()
	}

	empty, err := a02ProjectIsEmpty(r, project.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !empty {
		return a02Message(400, "Project has resources, so it cannot be deleted.")
	}

	err = db.Transaction(r, func(ctx context.Context) error {
		if _, err := model.Query[models.Environment]().WhereEq("project_id", project.ID).Delete(ctx); err != nil {
			return err
		}
		if _, err := model.Query[models.ProjectSetting]().WhereEq("project_id", project.ID).Delete(ctx); err != nil {
			return err
		}
		if _, err := model.Query[models.SharedEnvironmentVariable]().
			WhereEq("project_id", project.ID).
			WhereEq("type", "project").
			Delete(ctx); err != nil {
			return err
		}

		return model.Delete(ctx, &project)
	})
	if err != nil {
		return web.Fail(fmt.Errorf("delete project %q: %w", uuid, err))
	}

	return web.JSON(map[string]any{"message": "Project deleted."})
}

// a02ProjectSummary is the list shape: ProjectController::projects selects
// only these columns.
type a02ProjectSummary struct {
	ID          int64   `json:"id"`
	UUID        string  `json:"uuid"`
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

// a02TeamID returns the team of the request's personal access token. The
// middleware already rejected a token without a team of its owner.
func a02TeamID(r *web.Request) (int64, bool) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0, false
	}

	id, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)

	return id, err == nil
}

func a02ProjectByUUID(ctx context.Context, teamID int64, uuid string) (models.Project, error) {
	return model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(ctx)
}

// a02ProjectIsEmpty reports whether the project holds no resource in any of
// its environments, as Project::isEmpty does.
func a02ProjectIsEmpty(ctx context.Context, projectID int64) (bool, error) {
	environments, err := db.Table("environments").WhereEq("project_id", projectID).Pluck[int64](ctx, "id")
	if err != nil {
		return false, fmt.Errorf("list the environments of project %d: %w", projectID, err)
	}
	if len(environments) == 0 {
		return true, nil
	}

	var count int
	for _, table := range []string{
		"applications", "services", "standalone_postgresqls", "standalone_mysqls",
		"standalone_mariadbs", "standalone_mongodbs", "standalone_redis",
		"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses",
		"standalone_sqlites",
	} {
		count, err = db.Table(table).WhereIn("environment_id", environments).Count(ctx)
		if err != nil {
			return false, fmt.Errorf("count %s of project %d: %w", table, projectID, err)
		}
		if count > 0 {
			return false, nil
		}
	}

	return true, nil
}

// a02EnvironmentCreated and the other event names mirror the PHP audit calls.
const (
	a02EnvironmentCreated = "api.project.environment_created"
	a02EnvironmentUpdated = "api.project.environment_updated"
	a02EnvironmentDeleted = "api.project.environment_deleted"
)

// a02AuditEnvironment records the audit event of an environment change, with
// the actor of the request.
func a02AuditEnvironment(r *web.Request, event string, teamID int64, project models.Project, environment models.Environment, attrs map[string]any) {
	context := map[string]any{
		"team_id":          teamID,
		"project_uuid":     project.UUID,
		"environment_uuid": environment.UUID,
		"environment_name": environment.Name,
	}
	for key, value := range attrs {
		context[key] = value
	}

	audit.LogRequest(r, event, context, "info")
}
