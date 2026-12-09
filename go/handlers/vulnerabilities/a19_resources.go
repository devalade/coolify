package vulnerabilities

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/imagescan"
	"app/models"
)

func a19TeamResources(r *web.Request, teamID int64) ([]a19Resource, error) {
	resources := []a19Resource{}

	applications, err := models.ApplicationsOwnedByTeam(teamID).
		With("environment.project", "settings").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}
	for index := range applications {
		application := &applications[index]
		server, err := application.DestinationServer(r)
		if err != nil {
			return nil, err
		}
		resources = append(resources, a19Resource{
			Kind:        "application",
			Model:       application,
			ID:          application.ID,
			UUID:        application.UUID,
			Name:        application.Name,
			Project:     a19Project(application.Environment),
			Environment: application.Environment,
			Server:      server,
		})
	}

	services, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereNull("deleted_at").
		OrderBy("name").
		With("environment.project", "server", "applications", "databases").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the services of team %d: %w", teamID, err)
	}
	for index := range services {
		service := &services[index]
		server, err := a19ServiceServer(r, service)
		if err != nil {
			return nil, err
		}
		resources = append(resources, a19Resource{
			Kind:        "service",
			Model:       service,
			ID:          service.ID,
			UUID:        service.UUID,
			Name:        service.Name,
			Project:     a19Project(service.Environment),
			Environment: service.Environment,
			Server:      server,
		})
	}

	for _, database := range a19DatabaseModels() {
		found, err := a19DatabasesOfTeam(r, database, teamID)
		if err != nil {
			return nil, err
		}
		resources = append(resources, found...)
	}

	return resources, nil
}

// a19DatabaseModels lists the standalone database kinds in the order of
// STANDALONE_DATABASE_MODELS.
func a19DatabaseModels() []string {
	return []string{"postgresql", "redis", "mongodb", "mysql", "mariadb", "keydb", "dragonfly", "clickhouse", "sqlite"}
}

func a19DatabasesOfTeam(r *web.Request, kind string, teamID int64) ([]a19Resource, error) {
	resources := []a19Resource{}
	switch kind {
	case "postgresql":
		rows, err := model.Query[models.StandalonePostgresql]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandalonePostgresql", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	case "redis":
		rows, err := model.Query[models.StandaloneRedis]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandaloneRedis", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	case "mongodb":
		rows, err := model.Query[models.StandaloneMongodb]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandaloneMongodb", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	case "mysql":
		rows, err := model.Query[models.StandaloneMysql]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandaloneMysql", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	case "mariadb":
		rows, err := model.Query[models.StandaloneMariadb]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandaloneMariadb", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	case "keydb":
		rows, err := model.Query[models.StandaloneKeydb]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandaloneKeydb", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	case "dragonfly":
		rows, err := model.Query[models.StandaloneDragonfly]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandaloneDragonfly", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	case "clickhouse":
		rows, err := model.Query[models.StandaloneClickhouse]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandaloneClickhouse", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	case "sqlite":
		rows, err := model.Query[models.StandaloneSqlite]().WhereRelationEq("environment.project.team", "id", teamID).WhereNull("deleted_at").With("environment.project").Get(r)
		if err != nil {
			return nil, err
		}
		for index := range rows {
			row := &rows[index]
			server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
			if err != nil {
				return nil, err
			}
			resources = append(resources, a19DatabaseResource("StandaloneSqlite", row.ID, row.UUID, row.Name, row.Environment, server, row))
		}
	}

	return resources, nil
}

func a19DatabaseResource(modelName string, id int64, uuid, name string, environment *models.Environment, server *models.Server, value any) a19Resource {
	return a19Resource{
		Kind:        "database",
		Model:       value,
		ID:          id,
		UUID:        uuid,
		Name:        name,
		Project:     a19Project(environment),
		Environment: environment,
		Server:      server,
	}
}

func a19Project(environment *models.Environment) *models.Project {
	if environment == nil {
		return nil
	}

	return environment.Project
}

func a19UUID(project *models.Project) any {
	if project == nil {
		return nil
	}

	return project.UUID
}

func a19EnvironmentUUID(environment *models.Environment) any {
	if environment == nil {
		return nil
	}

	return environment.UUID
}

func a19ServerUUID(server *models.Server) any {
	if server == nil {
		return nil
	}

	return server.UUID
}

func a19Time(value *time.Time) any {
	if value == nil {
		return nil
	}

	return *value
}

func a19ErrorCode(scan *models.ImageScan) any {
	if scan.ErrorCode == nil {
		return nil
	}

	return string(*scan.ErrorCode)
}

func a19SummaryBool(scan *models.ImageScan, key string) bool {
	if scan.Summary == nil {
		return false
	}
	value, _ := scan.Summary.V[key].(bool)

	return value
}

func a19Find(r *web.Request, teamID int64, kind string) (a19Resource, *web.Response) {
	uuid := r.PathValue("uuid")
	notFound := a19NotFound(kind)

	switch kind {
	case "application":
		application, err := models.ApplicationsOwnedByTeam(teamID).
			WhereEq("uuid", uuid).
			With("environment.project", "settings").
			First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, apiresponse.A19Message(http.StatusNotFound, notFound)
		}
		if err != nil {
			return a19Resource{}, web.Fail(fmt.Errorf("find application %q: %w", uuid, err))
		}
		server, err := application.DestinationServer(r)
		if err != nil {
			return a19Resource{}, web.Fail(err)
		}

		return a19Resource{
			Kind:        "application",
			Model:       &application,
			ID:          application.ID,
			UUID:        application.UUID,
			Name:        application.Name,
			Project:     a19Project(application.Environment),
			Environment: application.Environment,
			Server:      server,
		}, nil
	case "service":
		service, err := model.Query[models.Service]().
			WhereRelationEq("environment.project.team", "id", teamID).
			WhereNull("deleted_at").
			WhereEq("uuid", uuid).
			With("environment.project", "server", "applications", "databases").
			First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, apiresponse.A19Message(http.StatusNotFound, notFound)
		}
		if err != nil {
			return a19Resource{}, web.Fail(fmt.Errorf("find service %q: %w", uuid, err))
		}
		server, err := a19ServiceServer(r, &service)
		if err != nil {
			return a19Resource{}, web.Fail(err)
		}

		return a19Resource{
			Kind:        "service",
			Model:       &service,
			ID:          service.ID,
			UUID:        service.UUID,
			Name:        service.Name,
			Project:     a19Project(service.Environment),
			Environment: service.Environment,
			Server:      server,
		}, nil
	case "database":
		for _, modelName := range a19DatabaseModels() {
			resource, found, err := a19FindDatabase(r, modelName, uuid)
			if err != nil {
				return a19Resource{}, web.Fail(err)
			}
			if !found {
				continue
			}
			if resource.Project == nil || resource.Project.TeamID != teamID {
				return a19Resource{}, apiresponse.A19Message(http.StatusNotFound, notFound)
			}

			return resource, nil
		}
	}

	return a19Resource{}, apiresponse.A19Message(http.StatusNotFound, notFound)
}

func a19NotFound(kind string) string {
	if kind == "" {
		return "Resource not found."
	}

	return strings.ToUpper(kind[:1]) + kind[1:] + " not found."
}

func a19FindDatabase(r *web.Request, kind, uuid string) (a19Resource, bool, error) {
	switch kind {
	case "postgresql":
		row, err := model.Query[models.StandalonePostgresql]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandalonePostgresql", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	case "redis":
		row, err := model.Query[models.StandaloneRedis]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandaloneRedis", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	case "mongodb":
		row, err := model.Query[models.StandaloneMongodb]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandaloneMongodb", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	case "mysql":
		row, err := model.Query[models.StandaloneMysql]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandaloneMysql", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	case "mariadb":
		row, err := model.Query[models.StandaloneMariadb]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandaloneMariadb", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	case "keydb":
		row, err := model.Query[models.StandaloneKeydb]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandaloneKeydb", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	case "dragonfly":
		row, err := model.Query[models.StandaloneDragonfly]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandaloneDragonfly", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	case "clickhouse":
		row, err := model.Query[models.StandaloneClickhouse]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandaloneClickhouse", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	case "sqlite":
		row, err := model.Query[models.StandaloneSqlite]().WhereEq("uuid", uuid).With("environment.project").First(r)
		if db.IsNotFound(err) {
			return a19Resource{}, false, nil
		}
		if err != nil {
			return a19Resource{}, false, err
		}
		server, err := a19DestinationServer(r, row.DestinationType, row.DestinationID)
		if err != nil {
			return a19Resource{}, false, err
		}

		return a19DatabaseResource("StandaloneSqlite", row.ID, row.UUID, row.Name, row.Environment, server, &row), true, nil
	}

	return a19Resource{}, false, nil
}

// a19OffState is ImageScanPolicyResolver::offState: why a resource is not
// scanned now, or nil when it is.
func a19OffState(r *web.Request, resource a19Resource) *string {
	server := resource.Server
	if server == nil {
		value := imagescan.SecurityReasonServer

		return &value
	}
	settings := server.Settings
	if settings == nil {
		loaded, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(r)
		if err == nil {
			settings = &loaded
		}
	}
	if settings == nil || !settings.IsImageScanEnabled {
		value := imagescan.SecurityReasonServer

		return &value
	}
	if application, ok := resource.Model.(*models.Application); ok {
		if application.Settings == nil || !application.Settings.IsImageScanEnabled {
			value := imagescan.SecurityReasonApplication

			return &value
		}
	}

	return nil
}

// a19ServiceServer is the destination server of a service, else its server.
func a19ServiceServer(r *web.Request, service *models.Service) (*models.Server, error) {
	if service.DestinationType != nil && service.DestinationID != nil {
		server, err := a19DestinationServer(r, *service.DestinationType, *service.DestinationID)
		if err != nil {
			return nil, err
		}
		if server != nil {
			return server, nil
		}
	}

	return service.Server, nil
}

func a19DestinationServer(r *web.Request, destinationType string, destinationID int64) (*models.Server, error) {
	var serverID int64
	switch destinationType {
	case `App\Models\StandaloneDocker`:
		destination, err := model.Find[models.StandaloneDocker](r, destinationID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, err
		}
		serverID = destination.ServerID
	case `App\Models\SwarmDocker`:
		destination, err := model.Find[models.SwarmDocker](r, destinationID)
		if err != nil {
			if db.IsNotFound(err) {
				return nil, nil
			}

			return nil, err
		}
		serverID = destination.ServerID
	default:
		return nil, nil
	}

	server, err := model.Query[models.Server]().With("settings").Find(r, serverID)
	if err != nil {
		return nil, err
	}

	return &server, nil
}

// a19Owners are the models that own scan rows: the applications and databases
// of a service, else the resource itself.
func a19Owners(r *web.Request, resource a19Resource) []imagescan.E21dOwner {
	switch resourceModel := resource.Model.(type) {
	case *models.Service:
		owners := make([]imagescan.E21dOwner, 0, len(resourceModel.Applications)+len(resourceModel.Databases))
		for index := range resourceModel.Applications {
			owners = append(owners, a19ServiceApplicationOwner(&resourceModel.Applications[index]))
		}
		for index := range resourceModel.Databases {
			owners = append(owners, a19ServiceDatabaseOwner(&resourceModel.Databases[index]))
		}

		return owners
	case *models.Application:
		return []imagescan.E21dOwner{a19ApplicationOwner(r, resourceModel)}
	case *models.StandalonePostgresql:
		return []imagescan.E21dOwner{a19StandaloneOwner("postgresql", "StandalonePostgresql", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	case *models.StandaloneRedis:
		return []imagescan.E21dOwner{a19StandaloneOwner("redis", "StandaloneRedis", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	case *models.StandaloneMongodb:
		return []imagescan.E21dOwner{a19StandaloneOwner("mongodb", "StandaloneMongodb", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	case *models.StandaloneMysql:
		return []imagescan.E21dOwner{a19StandaloneOwner("mysql", "StandaloneMysql", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	case *models.StandaloneMariadb:
		return []imagescan.E21dOwner{a19StandaloneOwner("mariadb", "StandaloneMariadb", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	case *models.StandaloneKeydb:
		return []imagescan.E21dOwner{a19StandaloneOwner("keydb", "StandaloneKeydb", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	case *models.StandaloneDragonfly:
		return []imagescan.E21dOwner{a19StandaloneOwner("dragonfly", "StandaloneDragonfly", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	case *models.StandaloneClickhouse:
		return []imagescan.E21dOwner{a19StandaloneOwner("clickhouse", "StandaloneClickhouse", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	case *models.StandaloneSqlite:
		return []imagescan.E21dOwner{a19StandaloneOwner("sqlite", "StandaloneSqlite", resourceModel.ID, resourceModel.UUID, resourceModel.Name, resourceModel.Image)}
	}

	return nil
}

func a19ApplicationOwner(r *web.Request, application *models.Application) imagescan.E21dOwner {
	return imagescan.E21dOwner{
		Kind:                    "application",
		Name:                    application.Name,
		MorphType:               `App\Models\Application`,
		ID:                      application.ID,
		UUID:                    application.UUID,
		BuildPack:               string(application.BuildPack),
		ComposeYAML:             a19ComposeYAML(application),
		DockerRegistryImageName: application.DockerRegistryImageName,
		DockerRegistryImageTag:  application.DockerRegistryImageTag,
		Dockerfile:              application.Dockerfile,
		LatestDeploymentCommit:  a19LatestCommit(r, application.ID),
	}
}

// a19LatestCommit is the commit of the latest finished deployment that is not a
// preview, which ResourceScans::latestDeployedCommit reads.
func a19LatestCommit(r *web.Request, applicationID int64) *string {
	commit, err := db.Table("application_deployment_queues").
		WhereEq("application_id", applicationID).
		WhereEq("status", string(models.DeploymentFinished)).
		WhereEq("pull_request_id", 0).
		OrderByDesc("id").
		Limit(1).
		Value[string](r, "commit")
	if err != nil || strings.TrimSpace(commit) == "" {
		return nil
	}

	return &commit
}

func a19ComposeYAML(application *models.Application) string {
	if application.BuildPack != models.BuildPackDockerCompose {
		return ""
	}
	if application.DockerCompose != nil {
		return *application.DockerCompose
	}

	return a19String(application.DockerComposeRaw)
}

func a19ServiceApplicationOwner(application *models.ServiceApplication) imagescan.E21dOwner {
	image := ""
	if application.Image != nil {
		image = *application.Image
	}
	serviceID := application.ServiceID

	return imagescan.E21dOwner{
		Kind:               "service_application",
		Name:               application.Name,
		HumanName:          a19String(application.HumanName),
		MorphType:          `App\Models\ServiceApplication`,
		ID:                 application.ID,
		UUID:               application.UUID,
		Image:              image,
		ExcludedFromStatus: application.ExcludeFromStatus,
		ServiceID:          &serviceID,
	}
}

func a19ServiceDatabaseOwner(database *models.ServiceDatabase) imagescan.E21dOwner {
	image := ""
	if database.Image != nil {
		image = *database.Image
	}
	serviceID := database.ServiceID

	return imagescan.E21dOwner{
		Kind:               "service_database",
		Name:               database.Name,
		HumanName:          a19String(database.HumanName),
		MorphType:          `App\Models\ServiceDatabase`,
		ID:                 database.ID,
		UUID:               database.UUID,
		Image:              image,
		ExcludedFromStatus: database.ExcludeFromStatus,
		ServiceID:          &serviceID,
	}
}

func a19StandaloneOwner(databaseType, modelName string, id int64, uuid, name, image string) imagescan.E21dOwner {
	return imagescan.E21dOwner{
		Kind:         "database",
		DatabaseType: databaseType,
		Name:         name,
		MorphType:    `App\Models\` + modelName,
		ID:           id,
		UUID:         uuid,
		Image:        image,
	}
}

func a19String(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// a19CurrentScansForOwners returns the current scans of every owner.
func a19CurrentScansForOwners(r *web.Request, owners []imagescan.E21dOwner) ([]models.ImageScan, error) {
	scans := []models.ImageScan{}
	for _, owner := range owners {
		ownerScans, err := a19CurrentScans(r, owner)
		if err != nil {
			return nil, err
		}
		scans = append(scans, ownerScans...)
	}

	return scans, nil
}

// a19CurrentScans is ResourceScans::currentFor: the completed scan of the
// latest deployment that is not a preview, else the latest scan without a
// deployment, and the other images that the same deployment scanned.
func a19CurrentScans(r *web.Request, owner imagescan.E21dOwner) ([]models.ImageScan, error) {
	query := func() *model.Builder[models.ImageScan] {
		return model.Query[models.ImageScan]().
			WhereEq("resource_type", owner.MorphType).
			WhereEq("resource_id", a19NumericID(owner.ID)).
			WhereEq("status", string(models.ImageScanCompleted)).
			WhereGroup(func(q *model.Builder[models.ImageScan]) *model.Builder[models.ImageScan] {
				return q.WhereNull("deployment_queue_id").
					OrWhereRaw("exists (select 1 from application_deployment_queues where application_deployment_queues.id = image_scans.deployment_queue_id and application_deployment_queues.pull_request_id = 0)")
			}).
			OrderByRaw("case when image_scans.deployment_queue_id is null then 1 when (select status from application_deployment_queues where application_deployment_queues.id = image_scans.deployment_queue_id) = ? then 0 else 2 end", string(models.DeploymentFinished)).
			OrderByDesc("deployment_queue_id").
			OrderByDesc("scanned_at").
			OrderByDesc("id")
	}

	scans, err := query().Limit(1).Get(r)
	if err != nil {
		return nil, fmt.Errorf("load the current scans of %s %d: %w", owner.MorphType, owner.ID, err)
	}
	if len(scans) == 0 {
		return []models.ImageScan{}, nil
	}
	latest := scans[0]
	if latest.DeploymentQueueID == nil {
		return []models.ImageScan{latest}, nil
	}

	same, err := query().WhereEq("deployment_queue_id", *latest.DeploymentQueueID).Get(r)
	if err != nil {
		return nil, fmt.Errorf("load the scans of deployment %d: %w", *latest.DeploymentQueueID, err)
	}

	return same, nil
}

func a19ScanPointers(scans []models.ImageScan) []*models.ImageScan {
	pointers := make([]*models.ImageScan, 0, len(scans))
	for index := range scans {
		pointers = append(pointers, &scans[index])
	}

	return pointers
}

func scansOfOwner(scans []models.ImageScan, owner imagescan.E21dOwner) []models.ImageScan {
	kept := make([]models.ImageScan, 0, 2)
	for index := range scans {
		if scans[index].ResourceType == owner.MorphType && scans[index].ResourceID == a19NumericID(owner.ID) {
			kept = append(kept, scans[index])
		}
	}

	return kept
}

func a19NumericID(id any) int64 {
	switch value := id.(type) {
	case int64:
		return value
	case int:
		return int64(value)
	case string:
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err == nil {
			return parsed
		}
	}

	return 0
}

// a19OwnerOfScan finds the owner of a scan in the owners of a resource.
func a19OwnerOfScan(owners []imagescan.E21dOwner, scan *models.ImageScan) (imagescan.E21dOwner, bool) {
	for _, owner := range owners {
		if scan.ResourceType == owner.MorphType && scan.ResourceID == a19NumericID(owner.ID) {
			return owner, true
		}
	}

	return imagescan.E21dOwner{}, false
}

// a19RulesFor loads the relevance rules of each owner of a resource.
