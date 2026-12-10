// Package sharedenv serves the shared environment variable screens of task
// U-09: the environment variable list, its editor, the developer view, and the
// secret manager source of an application, a service, or a standalone
// database. It ports App\Livewire\Project\Shared\EnvironmentVariable\* and
// App\Livewire\Project\Shared\SecretManagerLinks onto one Inertia page.
package sharedenv

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/teamscope"
	"app/models"
	"app/policies"
)

// u09Project and u09Environment are the breadcrumb of the page.
type u09Project struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type u09Environment struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// u09Resource is a resource of the three route types, with the settings the
// environment variable page reads from it.
type u09Resource struct {
	Type                string
	Morph               string
	ID                  int64
	UUID                string
	Name                string
	Status              string
	StatusType          string
	KindLabel           string
	EnvironmentID       int64
	BuildPack           string
	DockerComposeRaw    string
	GitRepository       string
	Dockerfile          string
	IncludeDefaults     bool
	RedactAllInLogs     bool
	HasLogSetting       bool
	SortEnabled         bool
	BuildSecrets        bool
	SupportsPreview     bool
	SupportsHardcoded   bool
	ApplicationSettings *models.ApplicationSetting
	Service             *models.Service
	Database            models.Resource

	canView      auth.Ability[models.User]
	canUpdate    auth.Ability[models.User]
	canSensitive auth.Ability[models.User]
	canManageEnv auth.Ability[models.User]
}

// u09Page is the resolved record of an environment variable route.
type u09Page struct {
	User        *models.User
	TeamID      int64
	Project     *models.Project
	Environment *models.Environment
	Resource    *u09Resource
}

// u09Load resolves the project, the environment, and the resource of the
// route. It reads the session team and answers 404 for a record of another
// team, as the PHP components do.
func u09Load(r *web.Request) (*u09Page, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.RedirectRoute("login")
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return nil, web.Redirect("/team/select")
	}

	project, err := model.Query[models.Project]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("project_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load project %q: %w", r.PathValue("project_uuid"), err))
	}

	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereEq("uuid", r.PathValue("environment_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load environment %q: %w", r.PathValue("environment_uuid"), err))
	}

	resource, failure := u09LoadResource(r, environment.ID)
	if failure != nil {
		return nil, failure
	}

	return &u09Page{
		User:        user,
		TeamID:      teamID,
		Project:     &project,
		Environment: &environment,
		Resource:    resource,
	}, nil
}

func u09LoadResource(r *web.Request, environmentID int64) (*u09Resource, *web.Response) {
	switch {
	case r.PathValue("application_uuid") != "":
		return u09LoadApplication(r, environmentID)
	case r.PathValue("service_uuid") != "":
		return u09LoadService(r, environmentID)
	case r.PathValue("database_uuid") != "":
		return u09LoadDatabase(r, environmentID)
	}

	return nil, web.Abort(404)
}

func u09LoadApplication(r *web.Request, environmentID int64) (*u09Resource, *web.Response) {
	application, err := model.Query[models.Application]().
		WhereEq("environment_id", environmentID).
		WhereEq("uuid", r.PathValue("application_uuid")).
		With("settings").
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load application %q: %w", r.PathValue("application_uuid"), err))
	}
	if application.Trashed() {
		return nil, web.Abort(404)
	}

	resource := &u09Resource{
		Type:                "application",
		Morph:               models.ApplicationMorphName,
		ID:                  application.ID,
		UUID:                application.UUID,
		Name:                application.Name,
		Status:              application.Status,
		StatusType:          u09StatusType(application.Status),
		KindLabel:           "Application",
		EnvironmentID:       environmentID,
		BuildPack:           string(application.BuildPack),
		GitRepository:       application.GitRepository,
		Dockerfile:          u09String(application.Dockerfile),
		HasLogSetting:       true,
		ApplicationSettings: application.Settings,
		canView:             policies.ViewApplication(&application),
		canUpdate:           policies.UpdateApplication(&application),
		canSensitive:        policies.ViewApplicationSensitive(&application),
		canManageEnv:        policies.ManageApplicationEnvironment(&application),
	}
	if application.DockerComposeRaw != nil {
		resource.DockerComposeRaw = *application.DockerComposeRaw
	}
	if application.Settings != nil {
		resource.SortEnabled = application.Settings.IsEnvSortingEnabled
		resource.BuildSecrets = application.Settings.UseBuildSecrets
		resource.IncludeDefaults = application.Settings.IncludeCoolifyDefaultVariables
		resource.RedactAllInLogs = application.Settings.RedactAllEnvValuesInLogs
	}
	resource.SupportsPreview = application.GitRepository != "" && resource.Dockerfile == ""
	resource.SupportsHardcoded = application.BuildPack == models.BuildPackDockerCompose

	return resource, nil
}

func u09LoadService(r *web.Request, environmentID int64) (*u09Resource, *web.Response) {
	service, err := model.Query[models.Service]().
		WhereEq("environment_id", environmentID).
		WhereEq("uuid", r.PathValue("service_uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load service %q: %w", r.PathValue("service_uuid"), err))
	}
	if service.Trashed() {
		return nil, web.Abort(404)
	}

	return &u09Resource{
		Type:              "service",
		Morph:             models.ServiceMorphName,
		ID:                service.ID,
		UUID:              service.UUID,
		Name:              service.Name,
		Status:            "",
		StatusType:        "warning",
		KindLabel:         "Service",
		EnvironmentID:     environmentID,
		DockerComposeRaw:  service.DockerComposeRaw,
		IncludeDefaults:   service.IncludeCoolifyDefaultVariables,
		RedactAllInLogs:   service.RedactAllEnvValuesInLogs,
		HasLogSetting:     true,
		SupportsHardcoded: true,
		Service:           &service,
		canView:           policies.ViewService(&service),
		canUpdate:         policies.UpdateService(&service),
		canSensitive:      policies.ViewServiceSensitive(&service),
		canManageEnv:      policies.ManageServiceEnvironment(&service),
	}, nil
}

// u09DatabaseLoaders resolve the nine standalone database models of a route.
var u09DatabaseLoaders = map[string]func(context.Context, int64, string) (models.Resource, error){
	models.StandalonePostgresqlMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandalonePostgresql]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
	models.StandaloneMysqlMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandaloneMysql]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
	models.StandaloneMariadbMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandaloneMariadb]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
	models.StandaloneMongodbMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandaloneMongodb]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
	models.StandaloneRedisMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandaloneRedis]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
	models.StandaloneKeydbMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandaloneKeydb]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
	models.StandaloneDragonflyMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandaloneDragonfly]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
	models.StandaloneClickhouseMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandaloneClickhouse]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
	models.StandaloneSqliteMorphName: func(ctx context.Context, environmentID int64, uuid string) (models.Resource, error) {
		row, err := model.Query[models.StandaloneSqlite]().WhereEq("environment_id", environmentID).WhereEq("uuid", uuid).First(ctx)
		if err != nil {
			return nil, err
		}

		return &row, nil
	},
}

// u09DatabaseOrder is the order the PHP queryDatabaseByUuidWithinTeam reads the
// standalone tables.
var u09DatabaseOrder = []string{
	models.StandalonePostgresqlMorphName,
	models.StandaloneRedisMorphName,
	models.StandaloneMongodbMorphName,
	models.StandaloneMysqlMorphName,
	models.StandaloneMariadbMorphName,
	models.StandaloneKeydbMorphName,
	models.StandaloneDragonflyMorphName,
	models.StandaloneClickhouseMorphName,
	models.StandaloneSqliteMorphName,
}

func u09LoadDatabase(r *web.Request, environmentID int64) (*u09Resource, *web.Response) {
	uuid := r.PathValue("database_uuid")
	for _, morph := range u09DatabaseOrder {
		load := u09DatabaseLoaders[morph]
		resource, err := load(r, environmentID, uuid)
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, web.Fail(fmt.Errorf("load database %q: %w", uuid, err))
		}
		if resource.Trashed() {
			return nil, web.Abort(404)
		}

		settings, failure := u09DatabaseSettings(r, resource)
		if failure != nil {
			return nil, failure
		}

		return &u09Resource{
			Type:            resource.Type(),
			Morph:           resource.MorphName(),
			ID:              resource.ResourceKey(),
			UUID:            resource.ResourceUUID(),
			Name:            resource.ResourceName(),
			Status:          resource.ResourceStatus(),
			StatusType:      u09StatusType(resource.ResourceStatus()),
			KindLabel:       u09DatabaseLabel(resource.Type()),
			EnvironmentID:   environmentID,
			IncludeDefaults: settings.includeDefaults,
			RedactAllInLogs: settings.redactAll,
			HasLogSetting:   true,
			Database:        resource,
			canView:         policies.ViewDatabase(resource),
			canUpdate:       policies.UpdateDatabase(resource),
			canSensitive:    policies.ViewDatabaseSensitive(resource),
			canManageEnv:    policies.ManageDatabaseEnvironment(resource),
		}, nil
	}

	return nil, web.Abort(404)
}

type u09DatabaseSetting struct {
	includeDefaults bool
	redactAll       bool
}

func u09DatabaseSettings(ctx context.Context, resource models.Resource) (u09DatabaseSetting, *web.Response) {
	table := ""
	switch resource.Type() {
	case "standalone-postgresql":
		table = "standalone_postgresqls"
	case "standalone-mysql":
		table = "standalone_mysqls"
	case "standalone-mariadb":
		table = "standalone_mariadbs"
	case "standalone-mongodb":
		table = "standalone_mongodbs"
	case "standalone-redis":
		table = "standalone_redis"
	case "standalone-keydb":
		table = "standalone_keydbs"
	case "standalone-dragonfly":
		table = "standalone_dragonflies"
	case "standalone-clickhouse":
		table = "standalone_clickhouses"
	case "standalone-sqlite":
		table = "standalone_sqlites"
	default:
		return u09DatabaseSetting{}, web.Abort(404)
	}

	row, err := db.Table(table).WhereEq("id", resource.ResourceKey()).First[struct {
		IncludeDefaults bool `db:"include_coolify_default_variables"`
		RedactAll       bool `db:"redact_all_env_values_in_logs"`
	}](ctx)
	if err != nil {
		return u09DatabaseSetting{}, web.Fail(fmt.Errorf("load the settings of %s %d: %w", resource.Type(), resource.ResourceKey(), err))
	}

	return u09DatabaseSetting{includeDefaults: row.IncludeDefaults, redactAll: row.RedactAll}, nil
}

func u09DatabaseLabel(resourceType string) string {
	labels := map[string]string{
		"standalone-postgresql": "PostgreSQL",
		"standalone-mysql":      "MySQL",
		"standalone-mariadb":    "MariaDB",
		"standalone-mongodb":    "MongoDB",
		"standalone-redis":      "Redis",
		"standalone-keydb":      "KeyDB",
		"standalone-dragonfly":  "DragonFly",
		"standalone-clickhouse": "ClickHouse",
		"standalone-sqlite":     "SQLite",
	}

	if label, ok := labels[resourceType]; ok {
		return label
	}

	return "Database"
}

func u09StatusType(status string) string {
	switch {
	case strings.HasPrefix(status, "running"):
		if strings.Contains(status, "unhealthy") {
			return "warning"
		}

		return "success"
	case strings.Contains(status, "exited"), strings.Contains(status, "error"):
		return "error"
	case status == "":
		return "warning"
	}

	return "warning"
}

func u09String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
