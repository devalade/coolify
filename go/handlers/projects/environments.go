package projects

import (
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// EnvironmentShow answers GET /api/v1/projects/{uuid}/{environment_name_or_uuid}
// with the environment and the resources it holds.
func EnvironmentShow(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return a02Message(422, "UUID is required.")
	}
	nameOrUUID := r.PathValue("environment_name_or_uuid")
	if nameOrUUID == "" {
		return a02Message(422, "Environment name or UUID is required.")
	}

	project, err := a02ProjectByUUID(r, teamID, uuid)
	if db.IsNotFound(err) {
		return a02Message(404, "Project not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a02CanOpenProject(r, &project)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a02Unauthorized()
	}

	environment, err := a02EnvironmentOfProject(r, project.ID, nameOrUUID)
	if db.IsNotFound(err) {
		return a02Message(404, "Environment not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	details := a02EnvironmentDetails{Environment: environment}
	if details.Applications, err = model.Query[models.Application]().WhereEq("environment_id", environment.ID).Get(r); err != nil {
		return web.Fail(fmt.Errorf("list the applications of environment %d: %w", environment.ID, err))
	}
	if details.Postgresqls, err = model.Query[models.StandalonePostgresql]().WhereEq("environment_id", environment.ID).Get(r); err != nil {
		return web.Fail(fmt.Errorf("list the postgresql databases of environment %d: %w", environment.ID, err))
	}
	if details.Redis, err = model.Query[models.StandaloneRedis]().WhereEq("environment_id", environment.ID).Get(r); err != nil {
		return web.Fail(fmt.Errorf("list the redis databases of environment %d: %w", environment.ID, err))
	}
	if details.Mongodbs, err = model.Query[models.StandaloneMongodb]().WhereEq("environment_id", environment.ID).Get(r); err != nil {
		return web.Fail(fmt.Errorf("list the mongodb databases of environment %d: %w", environment.ID, err))
	}
	if details.Mysqls, err = model.Query[models.StandaloneMysql]().WhereEq("environment_id", environment.ID).Get(r); err != nil {
		return web.Fail(fmt.Errorf("list the mysql databases of environment %d: %w", environment.ID, err))
	}
	if details.Mariadbs, err = model.Query[models.StandaloneMariadb]().WhereEq("environment_id", environment.ID).Get(r); err != nil {
		return web.Fail(fmt.Errorf("list the mariadb databases of environment %d: %w", environment.ID, err))
	}
	if details.Services, err = model.Query[models.Service]().WhereEq("environment_id", environment.ID).Get(r); err != nil {
		return web.Fail(fmt.Errorf("list the services of environment %d: %w", environment.ID, err))
	}

	return web.JSON(details)
}

// EnvironmentsIndex answers GET /api/v1/projects/{uuid}/environments.
func EnvironmentsIndex(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return a02Message(422, "Project UUID is required.")
	}

	project, err := a02ProjectByUUID(r, teamID, uuid)
	if db.IsNotFound(err) {
		return a02Message(404, "Project not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	environments, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		Select("id", "name", "uuid").
		Get[models.Environment](r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the environments of project %d: %w", project.ID, err))
	}

	list := make([]a02EnvironmentSummary, 0, len(environments))
	for _, environment := range environments {
		list = append(list, a02EnvironmentSummary{
			ID:   environment.ID,
			UUID: environment.UUID,
			Name: environment.Name,
		})
	}

	return web.JSON(list)
}

// EnvironmentStore answers POST /api/v1/projects/{uuid}/environments.
func EnvironmentStore(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	input, response := a02JSONBody(r)
	if response != nil {
		return response
	}
	if errors := a02Validate(input, a02NameFields(true)); errors != nil {
		return a02ValidationFailed(errors)
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return a02Message(422, "Project UUID is required.")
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

	name := a02String(input, "name")
	exists, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("name", name).
		Exists(r)
	if err != nil {
		return web.Fail(fmt.Errorf("look up environment %q of project %d: %w", name, project.ID, err))
	}
	if exists {
		return a02Message(409, "Environment with this name already exists.")
	}

	environment := models.Environment{ProjectID: project.ID, Name: name}
	if err := model.Create(r, &environment); err != nil {
		return web.Fail(fmt.Errorf("create environment %q of project %d: %w", name, project.ID, err))
	}

	a02AuditEnvironment(r, a02EnvironmentCreated, teamID, project, environment, nil)

	return web.Created(map[string]any{"uuid": environment.UUID})
}

// EnvironmentUpdate answers PATCH /api/v1/projects/{uuid}/environments/{environment_name_or_uuid}.
func EnvironmentUpdate(r *web.Request) *web.Response {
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
		return a02Message(422, "Project UUID is required.")
	}
	nameOrUUID := r.PathValue("environment_name_or_uuid")
	if nameOrUUID == "" {
		return a02Message(422, "Environment name or UUID is required.")
	}

	project, err := a02ProjectByUUID(r, teamID, uuid)
	if db.IsNotFound(err) {
		return a02Message(404, "Project not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	environment, err := a02EnvironmentOfProject(r, project.ID, nameOrUUID)
	if db.IsNotFound(err) {
		return a02Message(404, "Environment not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a02CanAccessEnvironment(r, &project, &environment, a02LevelWrite)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a02Unauthorized()
	}

	name, present := input["name"]
	if present && name != nil && name != environment.Name {
		exists, err := model.Query[models.Environment]().
			WhereEq("project_id", project.ID).
			WhereEq("name", a02String(input, "name")).
			WhereNe("id", environment.ID).
			Exists(r)
		if err != nil {
			return web.Fail(fmt.Errorf("look up environment %q of project %d: %w", a02String(input, "name"), project.ID, err))
		}
		if exists {
			return a02Message(409, "Environment with this name already exists.")
		}
	}

	values := db.Values{}
	changed := make([]string, 0, 2)
	if present {
		values["name"] = a02String(input, "name")
		changed = append(changed, "name")
	}
	if _, present := input["description"]; present {
		values["description"] = a02OptionalString(input, "description")
		changed = append(changed, "description")
	}
	if err := model.Update(r, &environment, values); err != nil {
		return web.Fail(fmt.Errorf("update environment %q: %w", nameOrUUID, err))
	}

	a02AuditEnvironment(r, a02EnvironmentUpdated, teamID, project, environment, map[string]any{
		"changed_fields": changed,
	})

	return web.JSON(map[string]any{
		"uuid":        environment.UUID,
		"name":        environment.Name,
		"description": environment.Description,
	})
}

// EnvironmentDestroy answers DELETE /api/v1/projects/{uuid}/environments/{environment_name_or_uuid}.
func EnvironmentDestroy(r *web.Request) *web.Response {
	teamID, ok := a02TeamID(r)
	if !ok {
		return a02InvalidToken()
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return a02Message(422, "Project UUID is required.")
	}
	nameOrUUID := r.PathValue("environment_name_or_uuid")
	if nameOrUUID == "" {
		return a02Message(422, "Environment name or UUID is required.")
	}

	project, err := a02ProjectByUUID(r, teamID, uuid)
	if db.IsNotFound(err) {
		return a02Message(404, "Project not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	environment, err := a02EnvironmentOfProject(r, project.ID, nameOrUUID)
	if db.IsNotFound(err) {
		return a02Message(404, "Environment not found.")
	}
	if err != nil {
		return web.Fail(err)
	}

	allowed, err := a02CanAccessEnvironment(r, &project, &environment, a02LevelDelete)
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return a02Unauthorized()
	}

	empty, err := a02EnvironmentIsEmpty(r, environment.ID)
	if err != nil {
		return web.Fail(err)
	}
	if !empty {
		return a02Message(400, "Environment has resources, so it cannot be deleted.")
	}

	if err := model.Delete(r, &environment); err != nil {
		return web.Fail(fmt.Errorf("delete environment %q: %w", nameOrUUID, err))
	}

	a02AuditEnvironment(r, a02EnvironmentDeleted, teamID, project, environment, nil)

	return web.JSON(map[string]any{"message": "Environment deleted."})
}

// a02EnvironmentDetails is the environment-details shape: the environment
// columns, then the resource lists the PHP controller loads.
type a02EnvironmentDetails struct {
	models.Environment

	Applications []models.Application          `json:"applications"`
	Postgresqls  []models.StandalonePostgresql `json:"postgresqls"`
	Redis        []models.StandaloneRedis      `json:"redis"`
	Mongodbs     []models.StandaloneMongodb    `json:"mongodbs"`
	Mysqls       []models.StandaloneMysql      `json:"mysqls"`
	Mariadbs     []models.StandaloneMariadb    `json:"mariadbs"`
	Services     []models.Service              `json:"services"`
}

// a02EnvironmentSummary is the environments-list shape.
type a02EnvironmentSummary struct {
	ID   int64  `json:"id"`
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// a02EnvironmentOfProject finds an environment by name, then by uuid, as the
// PHP controller does.
func a02EnvironmentOfProject(r *web.Request, projectID int64, nameOrUUID string) (models.Environment, error) {
	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", projectID).
		WhereEq("name", nameOrUUID).
		First(r)
	if err == nil {
		return environment, nil
	}
	if !db.IsNotFound(err) {
		return environment, err
	}

	return model.Query[models.Environment]().
		WhereEq("project_id", projectID).
		WhereEq("uuid", nameOrUUID).
		First(r)
}

// a02EnvironmentIsEmpty reports whether the environment holds no resource.
func a02EnvironmentIsEmpty(r *web.Request, environmentID int64) (bool, error) {
	for _, table := range []string{
		"applications", "services", "standalone_postgresqls", "standalone_mysqls",
		"standalone_mariadbs", "standalone_mongodbs", "standalone_redis",
		"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses",
		"standalone_sqlites",
	} {
		exists, err := db.Table(table).WhereEq("environment_id", environmentID).Exists(r)
		if err != nil {
			return false, fmt.Errorf("check %s of environment %d: %w", table, environmentID, err)
		}
		if exists {
			return false, nil
		}
	}

	return true, nil
}
