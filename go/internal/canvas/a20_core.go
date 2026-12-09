// Package canvas builds the payloads of the deploy canvases: the resources of
// an environment, project, server, tag list, or shared variables scope, with
// the saved card positions and the visual links between cards. It is the Go
// port of App\Services\*Canvas as the canvas API of /canvas/api returns them.
package canvas

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// DatabaseRelations lists the environment relations that hold standalone
// databases, in the order PHP loads them.
var DatabaseRelations = []string{
	"postgresqls",
	"redis",
	"mongodbs",
	"mysqls",
	"mariadbs",
	"keydbs",
	"dragonflies",
	"clickhouses",
	"sqlites",
}

// MaxCoordinate is the largest card coordinate the API accepts.
const MaxCoordinate = 100000

// EmptyZone is the zone id of the placeholder cards of environments without
// resources.
const EmptyZone = "empty"

var (
	a20DatabaseEngineNames = map[string]string{
		"postgresql": "PostgreSQL",
		"redis":      "Redis / Valkey",
		"mongodb":    "MongoDB",
		"mysql":      "MySQL",
		"mariadb":    "MariaDB",
		"keydb":      "KeyDB",
		"dragonfly":  "Dragonfly",
		"clickhouse": "ClickHouse",
		"sqlite":     "SQLite",
	}
	a20BuildPackNames = map[string]string{
		"nixpacks":      "Nixpacks",
		"railpack":      "Railpack",
		"static":        "Static",
		"dockerfile":    "Dockerfile",
		"dockercompose": "Docker Compose",
		"dockerimage":   "Docker Image",
	}
	a20LogoDirectories = regexp.MustCompile(`\?v=[0-9]+$`)
)

// Resource is one top-level card source: an application, a service, or a
// standalone database, with the environment and project it belongs to.
type Resource struct {
	Kind         string
	DatabaseType string
	ID           int64
	UUID         string
	Name         string
	Status       string
	Zone         string
	ExtraZones   []string
	Node         map[string]any

	ServerID        int64
	EnvironmentID   int64
	ProjectID       int64
	ProjectUUID     string
	ProjectName     string
	EnvironmentUUID string
	EnvironmentName string

	TagIDs []int64
}

// Server is one zone of a canvas, with its settings.
type Server struct {
	Server   models.Server
	Settings *models.ServerSetting
}

// a20DestinationRow is one standalone_dockers or swarm_dockers row.
type a20DestinationRow struct {
	ID       int64 `db:"id"`
	ServerID int64 `db:"server_id"`
}

// a20StandaloneRow is one standalone database row of the canvas.
type a20StandaloneRow struct {
	ID              int64   `db:"id"`
	UUID            string  `db:"uuid"`
	Name            string  `db:"name"`
	Status          string  `db:"status"`
	Image           *string `db:"image"`
	EnvironmentID   int64   `db:"environment_id"`
	DestinationID   *int64  `db:"destination_id"`
	DestinationType *string `db:"destination_type"`
}

// a20AdditionalDestinationRow is one additional_destinations row.
type a20AdditionalDestinationRow struct {
	ApplicationID int64 `db:"application_id"`
	ServerID      int64 `db:"server_id"`
}

// A20Services is what the payload builders need from the request.
type A20Services struct {
	Context context.Context
	BaseURL string
}

// A20New returns the payload services for a request context.
func A20New(ctx context.Context) A20Services {
	return A20Services{Context: ctx, BaseURL: config.From(ctx).App.URL}
}

// A20URL joins the base URL and a path, as the PHP route() helper does.
func A20URL(baseURL, path string) string {
	return strings.TrimRight(baseURL, "/") + path
}

// ProjectLink is route('project.show').
func (s A20Services) ProjectLink(uuid string) string {
	return A20URL(s.BaseURL, "/project/"+url.PathEscape(uuid))
}

// ProjectResourceLink is route('project.resource.index').
func (s A20Services) ProjectResourceLink(projectUUID, environmentUUID string) string {
	return A20URL(s.BaseURL, "/project/"+url.PathEscape(projectUUID)+"/environment/"+url.PathEscape(environmentUUID))
}

// ApplicationLink is Application::link().
func (s A20Services) ApplicationLink(projectUUID, environmentUUID, uuid string) string {
	return A20URL(s.BaseURL, "/project/"+url.PathEscape(projectUUID)+"/environment/"+url.PathEscape(environmentUUID)+"/application/"+url.PathEscape(uuid))
}

// DatabaseLink is Standalone*::link().
func (s A20Services) DatabaseLink(projectUUID, environmentUUID, uuid string) string {
	return A20URL(s.BaseURL, "/project/"+url.PathEscape(projectUUID)+"/environment/"+url.PathEscape(environmentUUID)+"/database/"+url.PathEscape(uuid))
}

// ServiceLink is Service::link().
func (s A20Services) ServiceLink(projectUUID, environmentUUID, uuid string) string {
	return A20URL(s.BaseURL, "/project/"+url.PathEscape(projectUUID)+"/environment/"+url.PathEscape(environmentUUID)+"/service/"+url.PathEscape(uuid))
}

// ServerLink is route('server.show').
func (s A20Services) ServerLink(uuid string) string {
	return A20URL(s.BaseURL, "/server/"+url.PathEscape(uuid))
}

// ServerResourcesLink is route('server.resources').
func (s A20Services) ServerResourcesLink(uuid string) string {
	return s.ServerLink(uuid) + "/resources"
}

// DeployCanvasLink is route('deploy-canvas').
func (s A20Services) DeployCanvasLink(projectUUID, environmentUUID string) string {
	return A20URL(s.BaseURL, "/canvas?project="+url.QueryEscape(projectUUID)+"&environment="+url.QueryEscape(environmentUUID))
}

// A20LoadResources loads the top-level resources of the given environments in
// the PHP order (applications, services, standalone databases), with the
// environment, project, destination server, and service children the canvas
// reads.
func A20LoadResources(ctx context.Context, environmentIDs []int64, services A20Services) ([]Resource, error) {
	if len(environmentIDs) == 0 {
		return nil, nil
	}

	environments, err := model.Query[models.Environment]().WhereIn("id", environmentIDs).OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load environments: %w", err)
	}
	projects, err := a20ProjectsOf(ctx, environments)
	if err != nil {
		return nil, err
	}
	servers, err := a20ServersForResources(ctx, environmentIDs)
	if err != nil {
		return nil, err
	}

	environmentByID := make(map[int64]models.Environment, len(environments))
	for _, environment := range environments {
		environmentByID[environment.ID] = environment
	}

	resources := make([]Resource, 0, 8)

	applications, err := models.ApplicationsNotDeleted(model.Query[models.Application]()).
		WhereIn("environment_id", environmentIDs).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load applications: %w", err)
	}
	for _, application := range applications {
		resource, err := a20ApplicationResource(ctx, application, environmentByID, projects, servers, services)
		if err != nil {
			return nil, err
		}
		resources = append(resources, resource)
	}

	serviceRows, err := models.ServicesNotDeleted(model.Query[models.Service]()).
		WhereIn("environment_id", environmentIDs).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load services: %w", err)
	}
	for _, service := range serviceRows {
		resource, err := a20ServiceResource(ctx, service, environmentByID, projects, servers, services)
		if err != nil {
			return nil, err
		}
		resources = append(resources, resource)
	}

	databases, err := a20StandaloneDatabases(ctx, environmentIDs, services)
	if err != nil {
		return nil, err
	}
	resources = append(resources, databases...)

	return resources, nil
}

func a20ProjectsOf(ctx context.Context, environments []models.Environment) (map[int64]models.Project, error) {
	ids := make([]int64, 0, len(environments))
	seen := map[int64]bool{}
	for _, environment := range environments {
		if !seen[environment.ProjectID] {
			seen[environment.ProjectID] = true
			ids = append(ids, environment.ProjectID)
		}
	}
	projects := map[int64]models.Project{}
	if len(ids) == 0 {
		return projects, nil
	}

	rows, err := model.Query[models.Project]().WhereIn("id", ids).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load projects: %w", err)
	}
	for _, project := range rows {
		projects[project.ID] = project
	}

	return projects, nil
}

// a20ServersForResources loads every server a resource of the environments can
// run on: the destination of an application, service, or database, and the
// additional servers of applications.
func a20ServersForResources(ctx context.Context, environmentIDs []int64) (map[int64]Server, error) {
	destinationServer := map[int64]int64{}
	for _, table := range []string{"standalone_dockers", "swarm_dockers"} {
		rows, err := db.Table(table).WhereIn("id", a20DestinationIDs(ctx, environmentIDs)).Get[a20DestinationRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("load %s: %w", table, err)
		}
		for _, row := range rows {
			destinationServer[row.ID] = row.ServerID
		}
	}

	additional, err := db.Table("additional_destinations").
		WhereIn("application_id", a20ApplicationIDs(ctx, environmentIDs)).
		Get[a20AdditionalDestinationRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("load additional destinations: %w", err)
	}

	serverIDs := make([]int64, 0, 4)
	seen := map[int64]bool{}
	add := func(id int64) {
		if id == 0 || seen[id] {
			return
		}
		seen[id] = true
		serverIDs = append(serverIDs, id)
	}
	for _, id := range destinationServer {
		add(id)
	}
	for _, row := range additional {
		add(row.ServerID)
	}

	servers := map[int64]Server{}
	if len(serverIDs) == 0 {
		return servers, nil
	}

	rows, err := models.ServersNotDeleted(model.Query[models.Server]()).WhereIn("id", serverIDs).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load servers: %w", err)
	}
	settings, err := model.Query[models.ServerSetting]().WhereIn("server_id", serverIDs).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load server settings: %w", err)
	}
	settingsByServer := make(map[int64]*models.ServerSetting, len(settings))
	for index := range settings {
		settingsByServer[settings[index].ServerID] = &settings[index]
	}
	for _, server := range rows {
		servers[server.ID] = Server{Server: server, Settings: settingsByServer[server.ID]}
	}

	return servers, nil
}

func a20DestinationIDs(ctx context.Context, environmentIDs []int64) []int64 {
	ids := make([]int64, 0, 4)
	seen := map[int64]bool{}
	add := func(id *int64) {
		if id == nil || *id == 0 || seen[*id] {
			return
		}
		seen[*id] = true
		ids = append(ids, *id)
	}
	for _, table := range []string{"applications", "services"} {
		rows, _ := db.Table(table).
			WhereIn("environment_id", environmentIDs).
			WhereNull("deleted_at").
			Get[a20StandaloneRow](ctx)
		for _, row := range rows {
			add(row.DestinationID)
		}
	}
	for _, table := range a20DatabaseTables() {
		rows, _ := db.Table(table).
			WhereIn("environment_id", environmentIDs).
			WhereNull("deleted_at").
			Get[a20StandaloneRow](ctx)
		for _, row := range rows {
			add(row.DestinationID)
		}
	}

	return ids
}

func a20ApplicationIDs(ctx context.Context, environmentIDs []int64) []int64 {
	ids, err := models.ApplicationsNotDeleted(model.Query[models.Application]()).
		WhereIn("environment_id", environmentIDs).
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil
	}

	return ids
}

func a20StandaloneDatabases(ctx context.Context, environmentIDs []int64, services A20Services) ([]Resource, error) {
	resources := make([]Resource, 0, 8)

	for _, table := range a20DatabaseTables() {
		rows, err := db.Table(table).
			WhereIn("environment_id", environmentIDs).
			WhereNull("deleted_at").
			OrderBy("id").
			Get[a20StandaloneRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("load %s: %w", table, err)
		}
		for _, row := range rows {
			resource, err := a20DatabaseResource(ctx, table, row, services)
			if err != nil {
				return nil, err
			}
			resources = append(resources, resource)
		}
	}

	return resources, nil
}

func a20DatabaseTables() []string {
	return []string{
		"standalone_postgresqls", "standalone_redis", "standalone_mongodbs",
		"standalone_mysqls", "standalone_mariadbs", "standalone_keydbs",
		"standalone_dragonflies", "standalone_clickhouses", "standalone_sqlites",
	}
}

func a20DatabaseResource(ctx context.Context, table string, row a20StandaloneRow, services A20Services) (Resource, error) {
	resource := Resource{
		Kind:          "database",
		DatabaseType:  a20DatabaseType(table),
		ID:            row.ID,
		UUID:          row.UUID,
		Name:          row.Name,
		Status:        row.Status,
		EnvironmentID: row.EnvironmentID,
	}

	environmentID := row.EnvironmentID

	environment, err := model.Query[models.Environment]().WhereEq("id", environmentID).First(ctx)
	if err != nil {
		return resource, fmt.Errorf("load the environment of %s %d: %w", table, row.ID, err)
	}
	resource.EnvironmentUUID, resource.EnvironmentName = environment.UUID, environment.Name
	resource.ProjectID = environment.ProjectID
	project, err := model.Query[models.Project]().WhereEq("id", environment.ProjectID).First(ctx)
	if err != nil {
		return resource, fmt.Errorf("load the project of %s %d: %w", table, row.ID, err)
	}
	resource.ProjectUUID, resource.ProjectName = project.UUID, project.Name

	serverID, err := a20DestinationServerIDFor(ctx, a20Int64Value(row.DestinationID), row.DestinationType)
	if err != nil {
		return resource, err
	}
	server, err := a20Server(ctx, serverID)
	if err != nil {
		return resource, err
	}
	resource.ServerID = serverID
	if server != nil {
		resource.Zone = server.Server.UUID
	}

	engine := strings.TrimPrefix(resource.DatabaseType, "standalone-")
	resource.Node = map[string]any{
		"id":          resource.UUID,
		"type":        "database",
		"name":        resource.Name,
		"status":      resource.Status,
		"zone":        a20NullableString(resource.Zone),
		"extra_zones": []string{},
		"urls":        []string{},
		"kind":        engine,
		"subtitle":    a20Subtitle([]string{a20DatabaseEngineName(engine), a20StringPointer(row.Image)}),
		"children":    []map[string]any{},
		"link":        a20StringPointerOrNil(services.DatabaseLink(resource.ProjectUUID, resource.EnvironmentUUID, resource.UUID)),
		"logo":        a20DatabaseLogo(engine, services.BaseURL),
	}

	return resource, nil
}

func a20DatabaseEngineName(engine string) string {
	if name, ok := a20DatabaseEngineNames[engine]; ok {
		return name
	}

	return a20Headline(engine)
}

func a20ApplicationResource(ctx context.Context, application models.Application, environments map[int64]models.Environment, projects map[int64]models.Project, servers map[int64]Server, services A20Services) (Resource, error) {
	resource := Resource{
		Kind:            "application",
		ID:              application.ID,
		UUID:            application.UUID,
		Name:            application.Name,
		Status:          application.Status,
		EnvironmentID:   application.EnvironmentID,
		EnvironmentName: environments[application.EnvironmentID].Name,
		EnvironmentUUID: environments[application.EnvironmentID].UUID,
		ProjectID:       environments[application.EnvironmentID].ProjectID,
	}
	if project, ok := projects[resource.ProjectID]; ok {
		resource.ProjectUUID, resource.ProjectName = project.UUID, project.Name
	}

	serverID := int64(0)
	if application.DestinationID != nil {
		serverID, _ = a20DestinationServerIDFor(ctx, *application.DestinationID, application.DestinationType)
	}
	resource.ServerID = serverID
	if server, ok := servers[serverID]; ok {
		resource.Zone = server.Server.UUID
	}

	extraServers, err := a20AdditionalServers(ctx)
	if err != nil {
		return resource, err
	}
	for _, id := range extraServers[application.ID] {
		if server, ok := servers[id]; ok && server.Server.UUID != resource.Zone {
			if !a20Contains(resource.ExtraZones, server.Server.UUID) {
				resource.ExtraZones = append(resource.ExtraZones, server.Server.UUID)
			}
		}
	}

	buildPack := string(application.BuildPack)
	detail := application.GitBranch
	if buildPack == "dockerimage" {
		parts := make([]string, 0, 2)
		if application.DockerRegistryImageName != nil && *application.DockerRegistryImageName != "" {
			parts = append(parts, *application.DockerRegistryImageName)
		}
		if application.DockerRegistryImageTag != nil && *application.DockerRegistryImageTag != "" {
			parts = append(parts, *application.DockerRegistryImageTag)
		}
		detail = strings.Join(parts, ":")
	}

	resource.Node = map[string]any{
		"id":          resource.UUID,
		"type":        "application",
		"name":        resource.Name,
		"status":      resource.Status,
		"zone":        a20NullableString(resource.Zone),
		"extra_zones": resource.ExtraZones,
		"urls":        a20SplitURLs(application.FQDN),
		"kind":        buildPack,
		"subtitle":    a20Subtitle([]string{a20BuildPackName(buildPack), detail}),
		"children":    []map[string]any{},
		"link":        services.ApplicationLink(resource.ProjectUUID, resource.EnvironmentUUID, resource.UUID),
		"logo":        a20ApplicationLogo(application, services.BaseURL),
	}
	if resource.ExtraZones == nil {
		resource.Node["extra_zones"] = []string{}
	}

	return resource, nil
}

func a20ServiceResource(ctx context.Context, service models.Service, environments map[int64]models.Environment, projects map[int64]models.Project, servers map[int64]Server, services A20Services) (Resource, error) {
	resource := Resource{
		Kind:            "service",
		ID:              service.ID,
		UUID:            service.UUID,
		Name:            service.Name,
		EnvironmentID:   service.EnvironmentID,
		EnvironmentName: environments[service.EnvironmentID].Name,
		EnvironmentUUID: environments[service.EnvironmentID].UUID,
		ProjectID:       environments[service.EnvironmentID].ProjectID,
	}
	if project, ok := projects[resource.ProjectID]; ok {
		resource.ProjectUUID, resource.ProjectName = project.UUID, project.Name
	}

	serverID := int64(0)
	if service.ServerID != nil {
		serverID = *service.ServerID
	} else if service.DestinationID != nil {
		serverID, _ = a20DestinationServerIDFor(ctx, *service.DestinationID, service.DestinationType)
	}
	resource.ServerID = serverID
	if server, ok := servers[serverID]; ok {
		resource.Zone = server.Server.UUID
	}

	children, urls, excluded, err := a20ServiceChildren(ctx, service.ID)
	if err != nil {
		return resource, err
	}
	resource.Status = a20AggregateStatuses(excluded)

	resource.Node = map[string]any{
		"id":          resource.UUID,
		"type":        "service",
		"name":        resource.Name,
		"status":      resource.Status,
		"zone":        a20NullableString(resource.Zone),
		"extra_zones": []string{},
		"urls":        urls,
		"kind":        nil,
		"subtitle":    a20Subtitle([]string{"Service", a20ContainerCount(len(children))}),
		"children":    children,
		"link":        services.ServiceLink(resource.ProjectUUID, resource.EnvironmentUUID, resource.UUID),
		"logo":        nil,
	}

	return resource, nil
}

// a20ServiceChildren loads the containers of a service in the PHP order
// (applications, then databases) with the status string the service aggregates.
func a20ServiceChildren(ctx context.Context, serviceID int64) ([]map[string]any, []string, []string, error) {
	applications, err := models.ServiceApplicationsNotDeleted(model.Query[models.ServiceApplication]()).
		WhereEq("service_id", serviceID).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load the applications of service %d: %w", serviceID, err)
	}
	databases, err := models.ServiceDatabasesNotDeleted(model.Query[models.ServiceDatabase]()).
		WhereEq("service_id", serviceID).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load the databases of service %d: %w", serviceID, err)
	}

	children := make([]map[string]any, 0, len(applications)+len(databases))
	urls := make([]string, 0, len(applications))
	statuses := make([]string, 0, len(applications)+len(databases))
	for _, application := range applications {
		children = append(children, map[string]any{"name": application.Name, "type": "application", "status": application.Status})
		for _, fqdn := range a20SplitURLs(application.FQDN) {
			if !a20Contains(urls, fqdn) {
				urls = append(urls, fqdn)
			}
		}
		statuses = append(statuses, a20ServiceStatus(application.Status, application.ExcludeFromStatus, application.IsRemovedFromCompose))
	}
	for _, database := range databases {
		children = append(children, map[string]any{"name": database.Name, "type": "database", "status": database.Status})
		statuses = append(statuses, a20ServiceStatus(database.Status, database.ExcludeFromStatus, database.IsRemovedFromCompose))
	}

	return children, urls, statuses, nil
}

// a20ServiceStatus turns a child status into the string the service aggregates:
// a removed part does not count, and an excluded one keeps its marker.
func a20ServiceStatus(status string, excluded bool, removed bool) string {
	if removed {
		return ""
	}
	if excluded || strings.Contains(status, ":excluded") {
		if excluded && !strings.Contains(status, ":excluded") {
			return status + ":excluded"
		}
	}

	return status
}

func a20ContainerCount(count int) string {
	if count == 1 {
		return "1 container"
	}

	return strconv.Itoa(count) + " containers"
}

// a20AggregateStatuses is the status state machine of the PHP
// ContainerStatusAggregator for the status strings of one service. P-14 ports
// the aggregator for every resource; this keeps the canvas faithful until then.
func a20AggregateStatuses(statuses []string) string {
	relevant := make([]string, 0, len(statuses))
	for _, status := range statuses {
		if status == "" {
			continue
		}
		relevant = append(relevant, status)
	}
	if len(relevant) == 0 {
		return "exited"
	}

	var hasRunning, hasRestarting, hasUnhealthy, hasUnknown, hasHealthStarting bool
	var hasExited, hasStarting, hasPaused, hasDead, hasDegraded bool
	for _, status := range relevant {
		switch {
		case strings.Contains(status, "degraded"):
			hasDegraded = true
			if strings.Contains(status, "unhealthy") {
				hasUnhealthy = true
			}
		case strings.Contains(status, "restarting"):
			hasRestarting = true
		case strings.Contains(status, "running"):
			hasRunning = true
			hasUnhealthy = hasUnhealthy || strings.Contains(status, "unhealthy")
			hasUnknown = hasUnknown || strings.Contains(status, "unknown")
			hasHealthStarting = hasHealthStarting || strings.Contains(status, "starting")
		case strings.Contains(status, "exited"):
			hasExited = true
		case strings.Contains(status, "created") || strings.Contains(status, "starting"):
			hasStarting = true
		case strings.Contains(status, "paused"):
			hasPaused = true
		case strings.Contains(status, "dead") || strings.Contains(status, "removing"):
			hasDead = true
		}
	}

	switch {
	case hasDegraded, hasRestarting:
		return "degraded:unhealthy"
	case hasRunning && hasExited:
		return "degraded:unhealthy"
	case hasRunning && hasStarting:
		return "starting:unknown"
	case hasRunning && hasUnhealthy:
		return "running:unhealthy"
	case hasRunning && hasHealthStarting:
		return "running:starting"
	case hasRunning && hasUnknown:
		return "running:unknown"
	case hasRunning:
		return "running:healthy"
	case hasDead:
		return "degraded:unhealthy"
	case hasPaused:
		return "paused:unknown"
	case hasStarting:
		return "starting:unknown"
	}

	return "exited"
}

func a20AdditionalServers(ctx context.Context) (map[int64][]int64, error) {
	rows, err := db.Table("additional_destinations").OrderBy("application_id").Get[a20AdditionalDestinationRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("load additional destinations: %w", err)
	}
	servers := map[int64][]int64{}
	for _, row := range rows {
		if row.ApplicationID == 0 || row.ServerID == 0 {
			continue
		}
		servers[row.ApplicationID] = append(servers[row.ApplicationID], row.ServerID)
	}

	return servers, nil
}

func a20DestinationServerID(ctx context.Context, destinationID *int64, destinationType any) (int64, error) {
	if destinationID == nil {
		return 0, nil
	}
	value, _ := destinationType.(string)

	return a20DestinationServerIDFor(ctx, *destinationID, &value)
}

func a20DestinationServerIDFor(ctx context.Context, destinationID int64, destinationType *string) (int64, error) {
	table := "standalone_dockers"
	if destinationType != nil && strings.HasSuffix(*destinationType, `SwarmDocker`) {
		table = "swarm_dockers"
	}

	serverID, err := db.Table(table).WhereEq("id", destinationID).Value[int64](ctx, "server_id")
	if db.IsNotFound(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("load the server of destination %d: %w", destinationID, err)
	}

	return serverID, nil
}

func a20Server(ctx context.Context, serverID int64) (*Server, error) {
	if serverID == 0 {
		return nil, nil
	}
	server, err := model.Query[models.Server]().WhereEq("id", serverID).First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", serverID, err)
	}
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", serverID).First(ctx)
	if db.IsNotFound(err) {
		return &Server{Server: server}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the settings of server %d: %w", serverID, err)
	}

	return &Server{Server: server, Settings: &settings}, nil
}

// A20Graph is the zones, cards, and links of a set of resources.
type A20Graph struct {
	Zones []map[string]any
	Nodes []map[string]any
	Links []map[string]any
}

// A20BuildGraph builds the card graph of the resources, as
// EnvironmentCanvas::graph does: zones in the order their first card names
// them, links whose two ends are resources of the set, and the saved position
// each card has on its environment canvas.
func (s A20Services) A20BuildGraph(ctx context.Context, resources []Resource, links []models.ResourceLink, positions map[int64]map[string]map[string]any, canReadSensitive bool) (A20Graph, error) {
	graph := A20Graph{
		Zones: []map[string]any{},
		Nodes: make([]map[string]any, 0, len(resources)),
		Links: []map[string]any{},
	}

	serverOrder := make([]int64, 0, 4)
	serverByUUID := map[string]Server{}
	for _, resource := range resources {
		uuids := append([]string{resource.Zone}, resource.ExtraZones...)
		for _, uuid := range uuids {
			if uuid == "" {
				continue
			}
			if _, seen := serverByUUID[uuid]; seen {
				continue
			}
			server, err := a20ServerByUUID(ctx, uuid)
			if err != nil {
				return graph, err
			}
			if server == nil {
				continue
			}
			serverByUUID[uuid] = *server
			serverOrder = append(serverOrder, server.Server.ID)
		}
	}

	byUUID := make(map[string]Resource, len(resources))
	for _, resource := range resources {
		byUUID[resource.UUID] = resource

		node := make(map[string]any, len(resource.Node)+2)
		for key, value := range resource.Node {
			node[key] = value
		}
		node["security"] = nil
		environmentPositions := positions[resource.EnvironmentID]
		if saved, ok := a20PositionOf(environmentPositions, resource.UUID); ok {
			node["saved"] = saved
		} else {
			node["saved"] = nil
		}
		graph.Nodes = append(graph.Nodes, node)
	}

	for _, uuid := range a20ServerOrderUUIDs(serverByUUID, serverOrder) {
		server := serverByUUID[uuid]
		graph.Zones = append(graph.Zones, s.a20Zone(server, canReadSensitive))
	}

	uuidByMorph := make(map[string]string, len(resources))
	for _, resource := range resources {
		uuidByMorph[a20MorphKey(A20MorphTypeOf(resource), resource.ID)] = resource.UUID
	}
	for _, link := range links {
		source, okSource := uuidByMorph[a20MorphKey(link.SourceType, link.SourceID)]
		target, okTarget := uuidByMorph[a20MorphKey(link.TargetType, link.TargetID)]
		if !okSource || !okTarget {
			continue
		}
		graph.Links = append(graph.Links, a20LinkPayload(link, source, target))
	}

	return graph, nil
}

func a20ServerOrderUUIDs(servers map[string]Server, order []int64) []string {
	byID := map[int64]string{}
	for uuid, server := range servers {
		byID[server.Server.ID] = uuid
	}
	uuids := make([]string, 0, len(order))
	for _, id := range order {
		if uuid, ok := byID[id]; ok {
			uuids = append(uuids, uuid)
		}
	}

	return uuids
}

func a20ServerByUUID(ctx context.Context, uuid string) (*Server, error) {
	server, err := model.Query[models.Server]().WhereEq("uuid", uuid).First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %q: %w", uuid, err)
	}

	return a20Server(ctx, server.ID)
}

// a20Zone is EnvironmentCanvas::zone.
func (s A20Services) a20Zone(server Server, canReadSensitive bool) map[string]any {
	var ip any
	if canReadSensitive {
		ip = server.Server.IP
	}

	reachable, usable := false, false
	if server.Settings != nil {
		reachable = server.Settings.IsReachable
		usable = server.Settings.IsUsable
	}

	return map[string]any{
		"id":           server.Server.UUID,
		"name":         server.Server.Name,
		"ip":           ip,
		"is_reachable": reachable,
		"is_usable":    usable,
		"link":         s.ServerLink(server.Server.UUID),
	}
}

// EmptyZonePayload is EnvironmentCanvas::emptyZone.
func EmptyZonePayload() map[string]any {
	return map[string]any{"id": EmptyZone, "name": "Empty environments", "icon": "service"}
}

// A20ZonePosition is EnvironmentCanvas::zonePosition.
func A20ZonePosition(saved any) any {
	switch typed := saved.(type) {
	case map[string]any:
		x, okX := a20Numeric(typed["x"])
		y, okY := a20Numeric(typed["y"])
		if okX && okY {
			return map[string]any{"x": int(x), "y": int(y)}
		}
	}

	return nil
}

// A20FilterPositions keeps only the positions of the given cards, as integer
// coordinates, in the card order.
func A20FilterPositions(positions map[string]map[string]any, uuids []string) map[string]any {
	filtered := map[string]any{}
	for _, uuid := range uuids {
		if position, ok := a20PositionOf(positions, uuid); ok {
			filtered[uuid] = position
		}
	}

	return filtered
}

func a20PositionOf(positions map[string]map[string]any, uuid string) (map[string]any, bool) {
	if positions == nil {
		return nil, false
	}
	position, ok := positions[uuid]
	if !ok {
		return nil, false
	}
	x, okX := a20Numeric(position["x"])
	y, okY := a20Numeric(position["y"])
	if !okX || !okY {
		return nil, false
	}

	return map[string]any{"x": int(x), "y": int(y)}, true
}

// A20PositionsOf turns the canvas_positions column of an environment into the
// map the graph reads.
func A20PositionsOf(environment models.Environment) map[string]map[string]any {
	positions := map[string]map[string]any{}
	if environment.CanvasPositions == nil {
		return positions
	}
	raw, ok := any(environment.CanvasPositions.V).(map[string]any)
	if !ok {
		return positions
	}
	for uuid, value := range raw {
		if position, ok := value.(map[string]any); ok {
			positions[uuid] = position
		}
	}

	return positions
}

// A20UIText keeps a subtitle of the PHP form: the non-empty parts joined by a
// middle dot.
func a20Subtitle(parts []string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			kept = append(kept, part)
		}
	}

	return strings.Join(kept, " · ")
}

func a20SplitURLs(fqdn *string) []string {
	if fqdn == nil {
		return []string{}
	}
	urls := make([]string, 0, 2)
	for _, part := range strings.Split(*fqdn, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !a20Contains(urls, part) {
			urls = append(urls, part)
		}
	}

	return urls
}

func a20LinkPayload(link models.ResourceLink, source, target string) map[string]any {
	var label any
	if link.Label != nil {
		label = *link.Label
	}

	return map[string]any{"id": link.UUID, "source": source, "target": target, "label": label}
}

func a20MorphKey(morphType string, id int64) string {
	return morphType + "|" + strconv.FormatInt(id, 10)
}

// A20MorphTypeOf returns the PHP class name of a canvas resource.
func A20MorphTypeOf(resource Resource) string {
	switch resource.Kind {
	case "application":
		return `App\Models\Application`
	case "service":
		return `App\Models\Service`
	}

	return a20DatabaseMorphTypes[resource.DatabaseType]
}

// a20DatabaseType maps a standalone table to the PHP class suffix of its model.
func a20DatabaseType(table string) string {
	types := map[string]string{
		"standalone_postgresqls": "standalone-postgresql",
		"standalone_mysqls":      "standalone-mysql",
		"standalone_mariadbs":    "standalone-mariadb",
		"standalone_mongodbs":    "standalone-mongodb",
		"standalone_redis":       "standalone-redis",
		"standalone_keydbs":      "standalone-keydb",
		"standalone_dragonflies": "standalone-dragonfly",
		"standalone_clickhouses": "standalone-clickhouse",
		"standalone_sqlites":     "standalone-sqlite",
	}

	return types[table]
}

// a20DatabaseMorphTypes maps the resource kind to the PHP class name of a
// standalone database. The kind is set by the loader from the table.
var a20DatabaseMorphTypes = map[string]string{
	"standalone-postgresql": `App\Models\StandalonePostgresql`,
	"standalone-mysql":      `App\Models\StandaloneMysql`,
	"standalone-mariadb":    `App\Models\StandaloneMariadb`,
	"standalone-mongodb":    `App\Models\StandaloneMongodb`,
	"standalone-redis":      `App\Models\StandaloneRedis`,
	"standalone-keydb":      `App\Models\StandaloneKeydb`,
	"standalone-dragonfly":  `App\Models\StandaloneDragonfly`,
	"standalone-clickhouse": `App\Models\StandaloneClickhouse`,
	"standalone-sqlite":     `App\Models\StandaloneSqlite`,
}

// A20Logo is resource_logo(): the image of the resource card.
type A20Logo struct {
	Src      string
	Dark     *string
	Fallback *string
	Padded   bool
	Favicon  *string
}

func (logo A20Logo) Payload() map[string]any {
	var dark, fallback, favicon any
	if logo.Dark != nil {
		dark = *logo.Dark
	}
	if logo.Fallback != nil {
		fallback = *logo.Fallback
	}
	if logo.Favicon != nil {
		favicon = *logo.Favicon
	}

	return map[string]any{
		"src":      logo.Src,
		"dark":     dark,
		"fallback": fallback,
		"padded":   logo.Padded,
		"favicon":  favicon,
	}
}

func a20ApplicationLogo(application models.Application, baseURL string) map[string]any {
	logo := A20Logo{Src: a20ResourceLogoURL(baseURL, "public-repo")}
	switch {
	case string(application.BuildPack) == "dockerimage":
		logo.Src = a20ResourceLogoURL(baseURL, "docker-image")
	case string(application.BuildPack) == "dockerfile":
		logo.Src = a20ResourceLogoURL(baseURL, "dockerfile")
	case string(application.BuildPack) == "dockercompose":
		logo.Src = a20ResourceLogoURL(baseURL, "docker-compose")
	case application.SourceType != nil && strings.HasSuffix(*application.SourceType, `GithubApp`):
		logo.Src = a20ResourceLogoURL(baseURL, "github-app")
		dark := a20ResourceLogoURL(baseURL, "github-app-dark")
		logo.Dark = &dark
	case application.SourceType != nil && strings.HasSuffix(*application.SourceType, `GitlabApp`):
		logo.Src = a20ResourceLogoURL(baseURL, "gitlab-app")
	}
	if !application.IsHTTPBasicAuthEnabled {
		logo.Favicon = a20FaviconURL(application.FQDN)
	}

	return logo.Payload()
}

func a20DatabaseLogo(engine string, baseURL string) any {
	names := map[string]string{
		"postgresql": "postgres",
		"mysql":      "mysql",
		"mariadb":    "mariadb",
		"mongodb":    "mongodb",
		"redis":      "redis",
		"keydb":      "keydb",
		"dragonfly":  "dragonfly",
		"clickhouse": "clickhouse",
		"sqlite":     "sqlite",
	}
	name, ok := names[engine]
	if !ok {
		return nil
	}
	logo := A20Logo{Src: a20ResourceLogoURL(baseURL, name)}
	if engine == "keydb" || engine == "dragonfly" {
		dark := a20ResourceLogoURL(baseURL, name+"-dark")
		logo.Dark = &dark
	}

	return logo.Payload()
}

func a20ResourceLogoURL(baseURL, name string) string {
	path := filepath.Join("public", "svgs", "resources", name+".svg")
	asset := "/svgs/resources/" + name + ".svg"
	if info, err := os.Stat(path); err == nil {
		return A20URL(baseURL, asset) + "?v=" + strconv.FormatInt(info.ModTime().Unix(), 10)
	}

	return A20URL(baseURL, asset)
}

func a20FaviconURL(fqdn *string) *string {
	if fqdn == nil {
		return nil
	}
	for _, candidate := range strings.Split(*fqdn, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		parsed, err := url.Parse(candidate)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.Contains(parsed.Host, "*") {
			return nil
		}
		port := ""
		if parsed.Port() != "" {
			port = ":" + parsed.Port()
		}
		favicon := parsed.Scheme + "://" + parsed.Hostname() + port + "/favicon.ico"

		return &favicon
	}

	return nil
}

// a20HeadlineTitle is Str::headline for a lowercase word such as a scope name.
func a20Headline(value string) string {
	words := strings.FieldsFunc(value, func(r rune) bool { return r == '_' || r == '-' })
	for index, word := range words {
		if word == "" {
			continue
		}
		words[index] = strings.ToUpper(word[:1]) + word[1:]
	}

	return strings.Join(words, " ")
}

func a20Contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}

func a20NullableString(value string) any {
	if value == "" {
		return nil
	}

	return value
}

func a20StringPointerOrNil(value string) any {
	if value == "" {
		return nil
	}

	return value
}

func a20String(value any) string {
	if text, ok := value.(string); ok {
		return text
	}

	return ""
}

func a20StringPointer(value any) string {
	switch typed := value.(type) {
	case *string:
		if typed != nil {
			return *typed
		}
	case string:
		return typed
	}

	return ""
}

func a20Int64(value any) (int64, bool) {
	switch typed := value.(type) {
	case int64:
		return typed, true
	case int32:
		return int64(typed), true
	case int:
		return int64(typed), true
	case float64:
		return int64(typed), true
	case []byte:
		parsed, err := strconv.ParseInt(string(typed), 10, 64)

		return parsed, err == nil
	}

	return 0, false
}

func a20Int64Value(value *int64) int64 {
	if value == nil {
		return 0
	}

	return *value
}

func a20Numeric(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)

		return parsed, err == nil
	}

	return 0, false
}

// A20SortResourcesByName sorts resources the way the PHP canvases do:
// case-insensitive by name.
func A20SortResourcesByName(resources []Resource) {
	sort.SliceStable(resources, func(i, j int) bool {
		return strings.ToLower(resources[i].Name) < strings.ToLower(resources[j].Name)
	})
}
