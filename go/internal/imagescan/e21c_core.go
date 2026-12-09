package imagescan

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// E21cPolicy is the resolved scan rules of a resource, as
// ImageScanPolicyResolver::for() returns them.
type E21cPolicy struct {
	GateMode    models.ImageScanGateMode
	OnScanError models.ImageScanOnError
	ScanEnabled bool
	ScanServer  *models.Server
	CountMedium bool
}

// E21cResolvePolicy resolves the gate rules through instance, team, server,
// and application. The given server overrides the scan server (the build
// server for a gated build).
func E21cResolvePolicy(ctx context.Context, resource any, override *models.Server) (E21cPolicy, error) {
	gateMode := models.ImageScanGateOff
	onScanError := models.ImageScanOnErrorDeploy
	countMedium := false
	apply := func(row *models.ImageScanPolicy) {
		if row == nil {
			return
		}
		if row.GateMode != nil {
			gateMode = *row.GateMode
		}
		if row.OnScanError != nil {
			onScanError = *row.OnScanError
		}
		if row.CountMedium != nil {
			countMedium = *row.CountMedium
		}
	}

	if row, err := e21cPolicyRow(ctx, nil, nil); err != nil {
		return E21cPolicy{}, err
	} else {
		apply(row)
	}
	teamID, err := E21cTeamIDOf(ctx, resource)
	if err != nil {
		return E21cPolicy{}, err
	}
	if teamID != 0 {
		if row, err := e21cPolicyRow(ctx, e21bStringPointer(e21bMorphTeam), &teamID); err != nil {
			return E21cPolicy{}, err
		} else {
			apply(row)
		}
	}
	mainServer, err := E21cMainServerOf(ctx, resource)
	if err != nil {
		return E21cPolicy{}, err
	}
	if mainServer != nil {
		if row, err := e21cPolicyRow(ctx, e21bStringPointer(e21bMorphServer), &mainServer.ID); err != nil {
			return E21cPolicy{}, err
		} else {
			apply(row)
		}
	}
	if application, ok := resource.(*models.Application); ok && application != nil {
		if row, err := e21cPolicyRow(ctx, e21bStringPointer(e21bMorphApplication), &application.ID); err != nil {
			return E21cPolicy{}, err
		} else {
			apply(row)
		}
	}

	// Services and databases have no deploy to block.
	if _, ok := resource.(*models.Application); !ok {
		gateMode = models.ImageScanGateOff
	}
	scanServer := override
	if scanServer == nil {
		scanServer = mainServer
	}
	off, err := E21cOffState(ctx, resource, scanServer)
	if err != nil {
		return E21cPolicy{}, err
	}

	return E21cPolicy{
		GateMode:    gateMode,
		OnScanError: onScanError,
		ScanEnabled: off == "",
		ScanServer:  scanServer,
		CountMedium: countMedium,
	}, nil
}

// E21cCountMediumFor is ImageScanPolicyResolver::countMediumFor.
func E21cCountMediumFor(ctx context.Context, resource any) (bool, error) {
	policy, err := E21cResolvePolicy(ctx, resource, nil)
	if err != nil {
		return false, err
	}

	return policy.CountMedium, nil
}

func e21cPolicyRow(ctx context.Context, scopeType *string, scopeID *int64) (*models.ImageScanPolicy, error) {
	query := model.Query[models.ImageScanPolicy]()
	if scopeType == nil {
		query = query.WhereNull("scope_type").OrderBy("id")
	} else {
		query = query.WhereEq("scope_type", *scopeType).WhereEq("scope_id", *scopeID)
	}
	row, err := query.First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the image scan policy: %w", err)
	}

	return &row, nil
}

// E21cOffState is ImageScanPolicyResolver::offState: "server", "application",
// or "" when the resource is scanned now.
func E21cOffState(ctx context.Context, resource any, scanServer *models.Server) (string, error) {
	if scanServer == nil {
		mainServer, err := E21cMainServerOf(ctx, resource)
		if err != nil {
			return "", err
		}
		scanServer = mainServer
	}
	if scanServer == nil || scanServer.Settings == nil || !scanServer.Settings.IsImageScanEnabled {
		return "server", nil
	}
	if application, ok := resource.(*models.Application); ok && application != nil {
		if application.Settings == nil {
			settings, err := model.Query[models.ApplicationSetting]().WhereEq("application_id", application.ID).First(ctx)
			if err != nil {
				if e21bIsNotFound(err) {
					return "application", nil
				}

				return "", fmt.Errorf("load the settings of application %d: %w", application.ID, err)
			}
			application.Settings = &settings
		}
		if !application.Settings.IsImageScanEnabled {
			return "application", nil
		}
	}

	return "", nil
}

// E21cAllowedFor is ImageScanPolicyResolver::isAllowedFor.
func E21cAllowedFor(resource any, loadedSettings *models.ApplicationSetting) bool {
	application, ok := resource.(*models.Application)
	if !ok || application == nil {
		return true
	}
	if application.Settings != nil {
		return application.Settings.IsImageScanEnabled
	}
	if loadedSettings != nil {
		return loadedSettings.IsImageScanEnabled
	}

	return true
}

// E21cIsScanOn is ImageScanPolicyResolver::isScanOn.
func E21cIsScanOn(ctx context.Context, resource any) (bool, error) {
	off, err := E21cOffState(ctx, resource, nil)
	if err != nil {
		return false, err
	}

	return off == "", nil
}

// E21cMainServerOf is ImageScanPolicyResolver::mainServerOf.
func E21cMainServerOf(ctx context.Context, resource any) (*models.Server, error) {
	owner := resource
	switch value := resource.(type) {
	case *models.ServiceApplication:
		if value == nil {
			return nil, nil
		}
		service, err := model.Find[models.Service](ctx, value.ServiceID)
		if err != nil {
			if e21bIsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("load the service of %d: %w", value.ID, err)
		}
		owner = &service
	case *models.ServiceDatabase:
		if value == nil {
			return nil, nil
		}
		service, err := model.Find[models.Service](ctx, value.ServiceID)
		if err != nil {
			if e21bIsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("load the service of %d: %w", value.ID, err)
		}
		owner = &service
	}

	switch value := owner.(type) {
	case *models.Application:
		server, err := value.DestinationServer(ctx)
		if err != nil || server == nil {
			return nil, err
		}
		server.Settings, _ = e21cServerSettings(ctx, server)

		return server, nil
	case *models.Service:
		if value.ServerID != nil {
			if server, err := model.Find[models.Server](ctx, *value.ServerID); err == nil {
				server.Settings, _ = e21cServerSettings(ctx, &server)

				return &server, nil
			}
		}
		destination := e21cServiceDestination(ctx, value)
		if destination == nil {
			return nil, nil
		}

		return e21cServerOfDestinationID(ctx, destination.ServerID)
	case *models.StandalonePostgresql:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	case *models.StandaloneMysql:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	case *models.StandaloneMariadb:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	case *models.StandaloneMongodb:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	case *models.StandaloneRedis:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	case *models.StandaloneKeydb:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	case *models.StandaloneDragonfly:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	case *models.StandaloneClickhouse:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	case *models.StandaloneSqlite:
		return e21cServerOfDestinationID(ctx, value.DestinationID)
	}

	return nil, nil
}

func e21cServerOfDestinationID(ctx context.Context, destinationID int64) (*models.Server, error) {
	if destinationID == 0 {
		return nil, nil
	}
	destination, err := model.Find[models.StandaloneDocker](ctx, destinationID)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load destination %d: %w", destinationID, err)
	}

	return e21cServerOfDestination(ctx, &destination)
}

func e21cServerSettings(ctx context.Context, server *models.Server) (*models.ServerSetting, error) {
	if server.Settings != nil {
		return server.Settings, nil
	}
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	return &settings, nil
}

func e21cServerOfDestination(ctx context.Context, destination *models.StandaloneDocker) (*models.Server, error) {
	if destination == nil {
		return nil, nil
	}
	server, err := model.Find[models.Server](ctx, destination.ServerID)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the server of destination %d: %w", destination.ID, err)
	}
	server.Settings, _ = e21cServerSettings(ctx, &server)

	return &server, nil
}

func e21cServiceDestination(ctx context.Context, service *models.Service) *models.StandaloneDocker {
	if service == nil || service.DestinationID == nil {
		return nil
	}
	destination, err := model.Find[models.StandaloneDocker](ctx, *service.DestinationID)
	if err != nil {
		return nil
	}

	return &destination
}

// E21cTeamIDOf is ScanNotifications::teamId: the team of the resource.
func E21cTeamIDOf(ctx context.Context, resource any) (int64, error) {
	environmentID, err := e21cEnvironmentIDOf(ctx, resource)
	if err != nil {
		return 0, err
	}
	if environmentID == 0 {
		return 0, nil
	}

	return E21cTeamIDOfEnvironment(ctx, environmentID)
}

// E21cTeamIDOfEnvironment reads the team of an environment through its project.
func E21cTeamIDOfEnvironment(ctx context.Context, environmentID int64) (int64, error) {
	environment, err := model.Find[models.Environment](ctx, environmentID)
	if err != nil {
		if e21bIsNotFound(err) {
			return 0, nil
		}

		return 0, fmt.Errorf("load environment %d: %w", environmentID, err)
	}
	project, err := model.Find[models.Project](ctx, environment.ProjectID)
	if err != nil {
		if e21bIsNotFound(err) {
			return 0, nil
		}

		return 0, fmt.Errorf("load project %d: %w", environment.ProjectID, err)
	}

	return project.TeamID, nil
}

func e21cEnvironmentIDOf(ctx context.Context, resource any) (int64, error) {
	switch value := resource.(type) {
	case *models.Application:
		return value.EnvironmentID, nil
	case *models.Service:
		return value.EnvironmentID, nil
	case *models.ServiceApplication:
		if value == nil {
			return 0, nil
		}
		service, err := model.Find[models.Service](ctx, value.ServiceID)
		if err != nil {
			if e21bIsNotFound(err) {
				return 0, nil
			}

			return 0, err
		}

		return service.EnvironmentID, nil
	case *models.ServiceDatabase:
		if value == nil {
			return 0, nil
		}
		service, err := model.Find[models.Service](ctx, value.ServiceID)
		if err != nil {
			if e21bIsNotFound(err) {
				return 0, nil
			}

			return 0, err
		}

		return service.EnvironmentID, nil
	case *models.StandalonePostgresql:
		return e21cInt64Value(value.EnvironmentID), nil
	case *models.StandaloneMysql:
		return e21cInt64Value(value.EnvironmentID), nil
	case *models.StandaloneMariadb:
		return e21cInt64Value(value.EnvironmentID), nil
	case *models.StandaloneMongodb:
		return e21cInt64Value(value.EnvironmentID), nil
	case *models.StandaloneRedis:
		return e21cInt64Value(value.EnvironmentID), nil
	case *models.StandaloneKeydb:
		return e21cInt64Value(value.EnvironmentID), nil
	case *models.StandaloneDragonfly:
		return e21cInt64Value(value.EnvironmentID), nil
	case *models.StandaloneClickhouse:
		return e21cInt64Value(value.EnvironmentID), nil
	case *models.StandaloneSqlite:
		return e21cInt64Value(value.EnvironmentID), nil
	}

	return 0, nil
}

func e21cInt64Value(value *int64) int64 {
	if value == nil {
		return 0
	}

	return *value
}

// E21cOwnerOf builds the E21dOwner of a loaded resource.
func E21cOwnerOf(ctx context.Context, resource any) (E21dOwner, error) {
	switch value := resource.(type) {
	case *models.Application:
		return e21cApplicationOwner(ctx, value)
	case *models.Service:
		return E21dOwner{Kind: "service", Name: value.Name, MorphType: e21bMorphService, ID: value.ID, UUID: value.UUID}, nil
	case *models.ServiceApplication:
		return e21cServiceMemberOwner(ctx, value.ServiceID, "service_application", e21bMorphServiceApplication, value.ID, value.UUID, value.Name, value.HumanName, value.Image, value.ExcludeFromStatus)
	case *models.ServiceDatabase:
		return e21cServiceMemberOwner(ctx, value.ServiceID, "service_database", e21bMorphServiceDatabase, value.ID, value.UUID, value.Name, value.HumanName, value.Image, value.ExcludeFromStatus)
	case *models.StandalonePostgresql:
		return e21cDatabaseOwner(e21bMorphPostgresql, "postgresql", value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneMysql:
		return e21cDatabaseOwner(e21bMorphMysql, "mysql", value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneMariadb:
		return e21cDatabaseOwner(e21bMorphMariadb, "mariadb", value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneMongodb:
		return e21cDatabaseOwner(e21bMorphMongodb, "mongodb", value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneRedis:
		return e21cDatabaseOwner(e21bMorphRedis, "redis", value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneKeydb:
		return e21cDatabaseOwner(e21bMorphKeydb, "keydb", value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneDragonfly:
		return e21cDatabaseOwner(e21bMorphDragonfly, "dragonfly", value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneClickhouse:
		return e21cDatabaseOwner(e21bMorphClickhouse, "clickhouse", value.ID, value.UUID, value.Name, value.Image), nil
	case *models.StandaloneSqlite:
		return e21cDatabaseOwner(e21bMorphSqlite, "sqlite", value.ID, value.UUID, value.Name, value.Image), nil
	default:
		return E21dOwner{}, fmt.Errorf("image scan: %T has no scan owner", resource)
	}
}

// E21cLoadOwner loads the resource of a scan row and builds its owner.
func E21cLoadOwner(ctx context.Context, resourceType string, resourceID int64) (E21dOwner, error) {
	switch resourceType {
	case e21bMorphApplication:
		row, err := model.Find[models.Application](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return e21cApplicationOwner(ctx, &row)
	case e21bMorphService:
		row, err := model.Find[models.Service](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphServiceApplication:
		row, err := model.Find[models.ServiceApplication](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphServiceDatabase:
		row, err := model.Find[models.ServiceDatabase](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphPostgresql:
		row, err := model.Find[models.StandalonePostgresql](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphMysql:
		row, err := model.Find[models.StandaloneMysql](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphMariadb:
		row, err := model.Find[models.StandaloneMariadb](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphMongodb:
		row, err := model.Find[models.StandaloneMongodb](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphRedis:
		row, err := model.Find[models.StandaloneRedis](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphKeydb:
		row, err := model.Find[models.StandaloneKeydb](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphDragonfly:
		row, err := model.Find[models.StandaloneDragonfly](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphClickhouse:
		row, err := model.Find[models.StandaloneClickhouse](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	case e21bMorphSqlite:
		row, err := model.Find[models.StandaloneSqlite](ctx, resourceID)
		if err != nil {
			return E21dOwner{}, err
		}

		return E21cOwnerOf(ctx, &row)
	}

	return E21dOwner{}, fmt.Errorf("image scan: unknown resource type %q", resourceType)
}

func e21cApplicationOwner(ctx context.Context, application *models.Application) (E21dOwner, error) {
	if application == nil {
		return E21dOwner{}, errors.New("image scan: no application")
	}
	if application.Settings == nil {
		if settings, err := model.Query[models.ApplicationSetting]().WhereEq("application_id", application.ID).First(ctx); err == nil {
			application.Settings = &settings
		}
	}
	compose := ""
	if application.DockerCompose != nil {
		compose = *application.DockerCompose
	} else if application.DockerComposeRaw != nil {
		compose = *application.DockerComposeRaw
	}
	rawCompose := false
	if application.Settings != nil {
		rawCompose = application.Settings.IsRawComposeDeploymentEnabled
	}
	latest := e21cLatestStartedDeployment(ctx, application.ID)
	server, _ := e21cServerOfApplication(ctx, application)
	transferred := server != nil && server.IsTransferredAway()

	return E21dOwner{
		Kind:                    "application",
		Name:                    application.Name,
		HumanName:               application.Name,
		MorphType:               e21bMorphApplication,
		ID:                      application.ID,
		UUID:                    application.UUID,
		BuildPack:               string(application.BuildPack),
		Environment:             e21cEnvironmentValues(ctx, e21bMorphApplication, application.ID, false),
		ComposeYAML:             compose,
		ComposeOverrides:        e21cActiveOverrides(application),
		RawComposeDeployment:    rawCompose,
		CustomBuildCommand:      application.DockerComposeCustomBuildCommand,
		CustomStartCommand:      application.DockerComposeCustomStartCommand,
		DockerRegistryImageName: application.DockerRegistryImageName,
		DockerRegistryImageTag:  application.DockerRegistryImageTag,
		Dockerfile:              application.Dockerfile,
		LatestDeploymentCommit:  latest,
		TransferredAway:         transferred,
	}, nil
}

func e21cServiceMemberOwner(ctx context.Context, serviceID int64, kind, morph string, id int64, uuid, name string, humanName, image *string, excluded bool) (E21dOwner, error) {
	service, err := model.Find[models.Service](ctx, serviceID)
	if err != nil {
		return E21dOwner{}, fmt.Errorf("load service %d: %w", serviceID, err)
	}
	human := ""
	if humanName != nil {
		human = *humanName
	}

	return E21dOwner{
		Kind:               kind,
		Name:               name,
		HumanName:          human,
		MorphType:          morph,
		ID:                 id,
		UUID:               uuid,
		Image:              e21bStringValue(image),
		ExcludedFromStatus: excluded,
		ServiceID:          &service.ID,
		Environment:        e21cEnvironmentValues(ctx, e21bMorphService, service.ID, false),
	}, nil
}

func e21cDatabaseOwner(morph, databaseType string, id int64, uuid, name, image string) E21dOwner {
	return E21dOwner{
		Kind:         "database",
		DatabaseType: databaseType,
		Name:         name,
		HumanName:    name,
		MorphType:    morph,
		ID:           id,
		UUID:         uuid,
		Image:        image,
	}
}

// e21cEnvironmentValues reads the non-preview environment variables of a
// resource. Values are read without decrypting: compose images only need the
// variables that name an image, and those are not encrypted in practice.
func e21cEnvironmentValues(ctx context.Context, resourceType string, resourceID int64, preview bool) map[string]string {
	values := map[string]string{}
	rows, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", resourceType).
		WhereEq("resourceable_id", resourceID).
		WhereEq("is_preview", preview).
		Get(ctx)
	if err != nil {
		return values
	}
	for _, row := range rows {
		values[row.Key] = row.PlainValue()
	}

	return values
}

func e21cActiveOverrides(application *models.Application) map[string]E21dComposeOverride {
	overrides := map[string]E21dComposeOverride{}
	if application.DockerComposeImageOverrides == nil {
		return overrides
	}
	services := map[string]map[string]any{}
	if compose, err := e21bParseCompose(e21bStringValue(application.DockerComposeRaw)); err == nil {
		services = e21bComposeServices(compose)
	}
	for name, raw := range application.DockerComposeImageOverrides.V {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		from, fromOK := entry["from"].(string)
		to, toOK := entry["to"].(string)
		if !fromOK || !toOK {
			continue
		}
		image := e21bMapString(services[name], "image")
		if strings.TrimSpace(image) != strings.TrimSpace(from) {
			continue
		}
		overrides[name] = E21dComposeOverride{From: from, To: to}
	}

	return overrides
}

func e21cLatestStartedDeployment(ctx context.Context, applicationID int64) *string {
	commit, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", strconv.FormatInt(applicationID, 10)).
		WhereEq("pull_request_id", 0).
		WhereEq("status", string(models.DeploymentFinished)).
		OrderByDesc("id").
		Value[string](ctx, "commit")
	if err != nil {
		return nil
	}
	commit = strings.TrimSpace(commit)
	if commit == "" || commit == "HEAD" {
		return nil
	}

	return &commit
}

// E21cRulesFor is RelevanceRules::forResource.
func E21cRulesFor(ctx context.Context, owner E21dOwner) (RelevanceRules, error) {
	environmentID, err := e21cOwnerEnvironmentID(ctx, owner)
	if err != nil {
		return RelevanceRules{}, err
	}
	teamID := int64(0)
	if environmentID != 0 {
		teamID, err = E21cTeamIDOfEnvironment(ctx, environmentID)
		if err != nil {
			return RelevanceRules{}, err
		}
	}
	ignores := []Ignore{}
	if teamID != 0 {
		rows, err := model.Query[models.ImageScanIgnore]().
			WhereEq("team_id", teamID).
			WhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
				return q.WhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
					return q.WhereEq("resource_type", owner.MorphType).WhereEq("resource_id", e21cOwnerID(owner))
				}).OrWhereGroup(func(q *model.Builder[models.ImageScanIgnore]) *model.Builder[models.ImageScanIgnore] {
					return q.WhereNull("resource_type")
				})
			}).
			Get(ctx)
		if err != nil {
			return RelevanceRules{}, fmt.Errorf("load the ignores of %s %d: %w", owner.MorphType, e21cOwnerID(owner), err)
		}
		for _, row := range rows {
			ignores = append(ignores, Ignore{
				VulnerabilityID: row.VulnerabilityID,
				Package:         row.Package,
				CreatedAt:       row.CreatedAt,
				ExpiresAt:       row.ExpiresAt,
			})
		}
	}
	countMedium := false
	countMedium, err = e21cOwnerCountMedium(ctx, owner, teamID)
	if err != nil {
		return RelevanceRules{}, err
	}

	return RelevanceRules{Ignores: NewIgnoreMatcher(ignores, date.Now(ctx)), CountMedium: countMedium}, nil
}

func e21cOwnerEnvironmentID(ctx context.Context, owner E21dOwner) (int64, error) {
	switch owner.MorphType {
	case e21bMorphApplication:
		row, err := model.Find[models.Application](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil //nolint:nilerr // a missing resource has no rules
		}

		return row.EnvironmentID, nil
	case e21bMorphService:
		row, err := model.Find[models.Service](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return row.EnvironmentID, nil
	case e21bMorphServiceApplication:
		if owner.ServiceID == nil {
			return 0, nil
		}
		row, err := model.Find[models.Service](ctx, *owner.ServiceID)
		if err != nil {
			return 0, nil
		}

		return row.EnvironmentID, nil
	case e21bMorphServiceDatabase:
		if owner.ServiceID == nil {
			return 0, nil
		}
		row, err := model.Find[models.Service](ctx, *owner.ServiceID)
		if err != nil {
			return 0, nil
		}

		return row.EnvironmentID, nil
	case e21bMorphPostgresql:
		row, err := model.Find[models.StandalonePostgresql](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	case e21bMorphMysql:
		row, err := model.Find[models.StandaloneMysql](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	case e21bMorphMariadb:
		row, err := model.Find[models.StandaloneMariadb](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	case e21bMorphMongodb:
		row, err := model.Find[models.StandaloneMongodb](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	case e21bMorphRedis:
		row, err := model.Find[models.StandaloneRedis](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	case e21bMorphKeydb:
		row, err := model.Find[models.StandaloneKeydb](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	case e21bMorphDragonfly:
		row, err := model.Find[models.StandaloneDragonfly](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	case e21bMorphClickhouse:
		row, err := model.Find[models.StandaloneClickhouse](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	case e21bMorphSqlite:
		row, err := model.Find[models.StandaloneSqlite](ctx, e21cOwnerID(owner))
		if err != nil {
			return 0, nil
		}

		return e21cInt64Value(row.EnvironmentID), nil
	}

	return 0, nil
}

func e21cOwnerCountMedium(ctx context.Context, owner E21dOwner, teamID int64) (bool, error) {
	resolved := false
	apply := func(row *models.ImageScanPolicy) {
		if row != nil && row.CountMedium != nil {
			resolved = *row.CountMedium
		}
	}
	if row, err := e21cPolicyRow(ctx, nil, nil); err != nil {
		return false, err
	} else {
		apply(row)
	}
	if teamID != 0 {
		if row, err := e21cPolicyRow(ctx, e21bStringPointer(e21bMorphTeam), &teamID); err != nil {
			return false, err
		} else {
			apply(row)
		}
	}
	if server, err := e21cOwnerServer(ctx, owner); err != nil {
		return false, err
	} else if server != nil {
		if row, err := e21cPolicyRow(ctx, e21bStringPointer(e21bMorphServer), &server.ID); err != nil {
			return false, err
		} else {
			apply(row)
		}
	}
	if owner.IsApplication() {
		id := e21cOwnerID(owner)
		if row, err := e21cPolicyRow(ctx, e21bStringPointer(e21bMorphApplication), &id); err != nil {
			return false, err
		} else {
			apply(row)
		}
	}

	return resolved, nil
}

func e21cOwnerServer(ctx context.Context, owner E21dOwner) (*models.Server, error) {
	if owner.IsApplication() {
		application, err := model.Find[models.Application](ctx, e21cOwnerID(owner))
		if err != nil {
			return nil, nil //nolint:nilerr // a missing resource has no rules
		}

		return e21cServerOfApplication(ctx, &application)
	}
	resource := e21cOwnerModelRef(owner)
	if resource == nil {
		return nil, nil
	}

	return E21cMainServerOf(ctx, resource)
}

func e21cServerOfApplication(ctx context.Context, application *models.Application) (*models.Server, error) {
	server, err := application.DestinationServer(ctx)
	if err != nil || server == nil {
		return nil, err
	}
	server.Settings, _ = e21cServerSettings(ctx, server)

	return server, nil
}

func e21cOwnerModelRef(owner E21dOwner) any {
	switch owner.MorphType {
	case e21bMorphServiceApplication:
		if owner.ServiceID != nil {
			return &models.ServiceApplication{ID: e21cOwnerID(owner), ServiceID: *owner.ServiceID, UUID: owner.UUID, Name: owner.Name, Image: e21bStringPointer(owner.Image), HumanName: e21bStringPointer(owner.HumanName), ExcludeFromStatus: owner.ExcludedFromStatus}
		}
	case e21bMorphServiceDatabase:
		if owner.ServiceID != nil {
			return &models.ServiceDatabase{ID: e21cOwnerID(owner), ServiceID: *owner.ServiceID, UUID: owner.UUID, Name: owner.Name, Image: e21bStringPointer(owner.Image), HumanName: e21bStringPointer(owner.HumanName), ExcludeFromStatus: owner.ExcludedFromStatus}
		}
	case e21bMorphPostgresql:
		return &models.StandalonePostgresql{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	case e21bMorphMysql:
		return &models.StandaloneMysql{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	case e21bMorphMariadb:
		return &models.StandaloneMariadb{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	case e21bMorphMongodb:
		return &models.StandaloneMongodb{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	case e21bMorphRedis:
		return &models.StandaloneRedis{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	case e21bMorphKeydb:
		return &models.StandaloneKeydb{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	case e21bMorphDragonfly:
		return &models.StandaloneDragonfly{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	case e21bMorphClickhouse:
		return &models.StandaloneClickhouse{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	case e21bMorphSqlite:
		return &models.StandaloneSqlite{ID: e21cOwnerID(owner), UUID: owner.UUID, Name: owner.Name, Image: owner.Image, EnvironmentID: nil}
	}

	return nil
}

func e21cOwnerID(owner E21dOwner) int64 {
	switch value := owner.ID.(type) {
	case int64:
		return value
	case int:
		return int64(value)
	case int32:
		return int64(value)
	case float64:
		return int64(value)
	case string:
		number, _ := strconv.ParseInt(value, 10, 64)

		return number
	default:
		return 0
	}
}

// E21cScanOwner converts an E21dOwner into the owner the scan actions take.
func E21cScanOwner(owner E21dOwner) ScanOwner {
	return ScanOwner{
		Type:               owner.MorphType,
		ID:                 e21cOwnerID(owner),
		UUID:               owner.UUID,
		Name:               owner.DisplayName(),
		BuildPack:          models.BuildPackType(owner.BuildPack),
		Image:              owner.Image,
		DockerCompose:      owner.ComposeYAML,
		ScanSettingEnabled: true,
		HasApplication:     owner.IsApplication(),
	}
}

// E21cNow is the time the scan services read.
func E21cNow(ctx context.Context) time.Time {
	return date.Now(ctx)
}

// e21cJSONList reads a JSON list of strings.
func e21cJSONList(value *db.JSON[[]string]) []string {
	if value == nil {
		return []string{}
	}

	return append([]string{}, value.V...)
}

func e21cStringInList(value string, list []string) bool {
	for _, candidate := range list {
		if candidate == value {
			return true
		}
	}

	return false
}

// e21cUnique appends value when the list does not hold it yet.
func e21cUnique(list []string, value string) []string {
	if e21cStringInList(value, list) {
		return list
	}

	return append(list, value)
}

// e21cAnySlice turns a typed slice into an any slice for WhereIn.
func e21cAnySlice[T any](values []T) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, value)
	}

	return result
}

// E21cExploitSignalIgnoreDays is IgnoreMatcher::EXPLOIT_SIGNAL_IGNORE_DAYS.
const E21cExploitSignalIgnoreDays = 90

// E21cMaxLockTTL is ScanImage::MAX_LOCK_TTL: the longest lock lifetime at the
// highest scanner limits, for job timeouts that do not know the server.
func E21cMaxLockTTL() time.Duration {
	maxScanner := 2*time.Duration(MaxSyftTimeout)*time.Second + e21bStepMargin
	grype := time.Duration(MaxGrypeTimeout)*time.Second + e21bStepMargin

	return e21bLockTTLWithoutScanners() + maxScanner + 4*grype
}
