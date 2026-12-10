package projectui

import (
	"context"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

// U03Resource is one resource card of an environment page.
type U03Resource struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	TypeLabel   string `json:"typeLabel"`
	Status      string `json:"status"`
	Description string `json:"description"`
	FQDN        string `json:"fqdn"`
	Server      string `json:"server"`
	Href        string `json:"href"`
}

// U03Resources answers GET /project/{project_uuid}/environment/{uuid}, the
// resources of one environment, as App\Livewire\Project\Resource\Index does.
func U03Resources(r *web.Request) *web.Response {
	project, environment, failure := u03EnvironmentFromRoute(r)
	if failure != nil {
		return failure
	}

	resources, err := u03EnvironmentResources(r, project, environment)
	if err != nil {
		return web.Fail(err)
	}

	canCreate, err := u03CanCreateResourceIn(r, project, environment)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/Resources", inertia.Props{
		"project":     u03ProjectDetail(project),
		"environment": u03EnvironmentDetail(environment),
		"resources":   resources,
		"canCreate":   canCreate,
	})
}

// u03EnvironmentResources lists the applications, services, and databases of
// the environment, with the server of each destination.
func u03EnvironmentResources(r *web.Request, project *models.Project, environment *models.Environment) ([]U03Resource, error) {
	servers, err := u03DestinationServers(r, project.TeamID)
	if err != nil {
		return nil, err
	}

	resources := []U03Resource{}
	environmentID := environment.ID

	applications, err := model.Query[models.Application]().
		WhereEq("environment_id", environmentID).
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the applications of environment %d: %w", environmentID, err)
	}
	for i := range applications {
		application := &applications[i]
		if application.Trashed() {
			continue
		}
		destinationID := int64(0)
		if application.DestinationID != nil {
			destinationID = *application.DestinationID
		}
		resources = append(resources, U03Resource{
			UUID:        application.UUID,
			Name:        application.Name,
			Type:        "application",
			TypeLabel:   "Application",
			Status:      application.Status,
			Description: u03String(application.Description),
			FQDN:        u03ApplicationDomain(application),
			Server:      servers[destinationID],
			Href:        u03ApplicationHref(project.UUID, environment.UUID, application.UUID),
		})
	}

	services, err := model.Query[models.Service]().
		WhereEq("environment_id", environmentID).
		OrderByRaw("lower(name)").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the services of environment %d: %w", environmentID, err)
	}
	for i := range services {
		service := &services[i]
		if service.Trashed() {
			continue
		}
		destinationID := int64(0)
		if service.DestinationID != nil {
			destinationID = *service.DestinationID
		}
		resources = append(resources, U03Resource{
			UUID:        service.UUID,
			Name:        service.Name,
			Type:        "service",
			TypeLabel:   "Service",
			Description: u03String(service.Description),
			Server:      servers[destinationID],
			Href:        u03ServiceHref(project.UUID, environment.UUID, service.UUID),
		})
	}

	databases, err := u03EnvironmentDatabases(r, environmentID)
	if err != nil {
		return nil, err
	}
	for _, database := range databases {
		destinationID := database.destinationID
		resources = append(resources, U03Resource{
			UUID:        database.uuid,
			Name:        database.name,
			Type:        "database",
			TypeLabel:   "Database",
			Status:      database.status,
			Description: database.description,
			Server:      servers[destinationID],
			Href:        u03DatabaseHref(project.UUID, environment.UUID, database.uuid),
		})
	}

	return resources, nil
}

// u03Database is the shared shape of the standalone database models.
type u03Database struct {
	uuid          string
	name          string
	status        string
	description   string
	destinationID int64
}

func u03EnvironmentDatabases(ctx context.Context, environmentID int64) ([]u03Database, error) {
	databases := []u03Database{}

	postgresqls, err := model.Query[models.StandalonePostgresql]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the PostgreSQL databases of environment %d: %w", environmentID, err)
	}
	for i := range postgresqls {
		if postgresqls[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: postgresqls[i].UUID, name: postgresqls[i].Name, status: postgresqls[i].Status,
			description: u03String(postgresqls[i].Description), destinationID: postgresqls[i].DestinationID,
		})
	}

	mysqls, err := model.Query[models.StandaloneMysql]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MySQL databases of environment %d: %w", environmentID, err)
	}
	for i := range mysqls {
		if mysqls[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: mysqls[i].UUID, name: mysqls[i].Name, status: mysqls[i].Status,
			description: u03String(mysqls[i].Description), destinationID: mysqls[i].DestinationID,
		})
	}

	mariadbs, err := model.Query[models.StandaloneMariadb]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MariaDB databases of environment %d: %w", environmentID, err)
	}
	for i := range mariadbs {
		if mariadbs[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: mariadbs[i].UUID, name: mariadbs[i].Name, status: mariadbs[i].Status,
			description: u03String(mariadbs[i].Description), destinationID: mariadbs[i].DestinationID,
		})
	}

	mongodbs, err := model.Query[models.StandaloneMongodb]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MongoDB databases of environment %d: %w", environmentID, err)
	}
	for i := range mongodbs {
		if mongodbs[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: mongodbs[i].UUID, name: mongodbs[i].Name, status: mongodbs[i].Status,
			description: u03String(mongodbs[i].Description), destinationID: mongodbs[i].DestinationID,
		})
	}

	redis, err := model.Query[models.StandaloneRedis]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Redis databases of environment %d: %w", environmentID, err)
	}
	for i := range redis {
		if redis[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: redis[i].UUID, name: redis[i].Name, status: redis[i].Status,
			description: u03String(redis[i].Description), destinationID: redis[i].DestinationID,
		})
	}

	keydbs, err := model.Query[models.StandaloneKeydb]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the KeyDB databases of environment %d: %w", environmentID, err)
	}
	for i := range keydbs {
		if keydbs[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: keydbs[i].UUID, name: keydbs[i].Name, status: keydbs[i].Status,
			description: u03String(keydbs[i].Description), destinationID: keydbs[i].DestinationID,
		})
	}

	dragonflies, err := model.Query[models.StandaloneDragonfly]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Dragonfly databases of environment %d: %w", environmentID, err)
	}
	for i := range dragonflies {
		if dragonflies[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: dragonflies[i].UUID, name: dragonflies[i].Name, status: dragonflies[i].Status,
			description: u03String(dragonflies[i].Description), destinationID: dragonflies[i].DestinationID,
		})
	}

	clickhouses, err := model.Query[models.StandaloneClickhouse]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the ClickHouse databases of environment %d: %w", environmentID, err)
	}
	for i := range clickhouses {
		if clickhouses[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: clickhouses[i].UUID, name: clickhouses[i].Name, status: clickhouses[i].Status,
			description: u03String(clickhouses[i].Description), destinationID: clickhouses[i].DestinationID,
		})
	}

	sqlites, err := model.Query[models.StandaloneSqlite]().WhereEq("environment_id", environmentID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the SQLite databases of environment %d: %w", environmentID, err)
	}
	for i := range sqlites {
		if sqlites[i].Trashed() {
			continue
		}
		databases = append(databases, u03Database{
			uuid: sqlites[i].UUID, name: sqlites[i].Name, status: sqlites[i].Status,
			description: u03String(sqlites[i].Description), destinationID: sqlites[i].DestinationID,
		})
	}

	return databases, nil
}

// u03DestinationServers maps a destination id to the name of its server.
func u03DestinationServers(r *web.Request, teamID int64) (map[int64]string, error) {
	names := map[int64]string{}

	standalone, err := model.Query[models.StandaloneDocker]().
		WhereRelationEq("server", "team_id", teamID).
		With("server").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the destinations of team %d: %w", teamID, err)
	}
	for _, destination := range standalone {
		if destination.Server != nil {
			names[destination.ID] = destination.Server.Name
		}
	}

	swarm, err := model.Query[models.SwarmDocker]().
		WhereRelationEq("server", "team_id", teamID).
		With("server").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the swarm destinations of team %d: %w", teamID, err)
	}
	for _, destination := range swarm {
		if destination.Server != nil {
			names[destination.ID] = destination.Server.Name
		}
	}

	return names, nil
}

func u03CanCreateResourceIn(r *web.Request, project *models.Project, environment *models.Environment) (bool, error) {
	if environment.ProjectID != project.ID {
		return false, nil
	}

	return auth.Allows(r.Context(), u03User(r), policies.CreateResourceIn(environment))
}

func u03ApplicationDomain(application *models.Application) string {
	domains := application.FQDNs()
	if len(domains) > 0 {
		return domains[0]
	}

	return ""
}

func u03ApplicationHref(projectUUID, environmentUUID, applicationUUID string) string {
	return u03EnvironmentHref(projectUUID, environmentUUID) + "/application/" + applicationUUID
}

func u03ServiceHref(projectUUID, environmentUUID, serviceUUID string) string {
	return u03EnvironmentHref(projectUUID, environmentUUID) + "/service/" + serviceUUID
}

func u03DatabaseHref(projectUUID, environmentUUID, databaseUUID string) string {
	return u03EnvironmentHref(projectUUID, environmentUUID) + "/database/" + databaseUUID
}
