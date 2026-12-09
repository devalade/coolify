// Package resources serves GET /api/v1/resources: every application, service,
// and standalone database of the token team, as
// App\Http\Controllers\Api\ResourcesController does.
package resources

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/middleware"
	"app/models"
)

// Index answers GET /api/v1/resources with the resources of the token team.
func Index(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return a13InvalidToken()
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())

	rows, err := a13Rows(r, teamID, flags)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(rows)
}

// a13Rows builds the payload of every resource, in the PHP order: all
// applications, then all services, then the databases of each engine.
func a13Rows(r *web.Request, teamID int64, flags middleware.SensitiveFlags) ([]map[string]any, error) {
	projects, err := model.Query[models.Project]().WhereEq("team_id", teamID).OrderBy("id").Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the projects of team %d: %w", teamID, err)
	}

	projectIDs := make([]int64, 0, len(projects))
	for _, project := range projects {
		projectIDs = append(projectIDs, project.ID)
	}
	projectRows, err := a13ProjectEnvironments(r, projectIDs)
	if err != nil {
		return nil, err
	}

	rows := make([]map[string]any, 0, 8)
	for _, project := range projectRows {
		if len(project.EnvironmentIDs) == 0 {
			continue
		}
		applications, err := model.Query[models.Application]().
			WhereIn("environment_id", project.EnvironmentIDs).
			OrderBy("id").
			Get(r)
		if err != nil {
			return nil, fmt.Errorf("list the applications of project %d: %w", project.ID, err)
		}
		for index := range applications {
			row, err := a13ApplicationPayload(r, &applications[index], project.ID, flags)
			if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
	}
	for _, project := range projectRows {
		if len(project.EnvironmentIDs) == 0 {
			continue
		}
		services, err := model.Query[models.Service]().
			WhereIn("environment_id", project.EnvironmentIDs).
			OrderBy("id").
			Get(r)
		if err != nil {
			return nil, fmt.Errorf("list the services of project %d: %w", project.ID, err)
		}
		for index := range services {
			row, err := a13ServicePayload(r, &services[index], project.ID, flags)
			if err != nil {
				return nil, err
			}
			rows = append(rows, row)
		}
	}

	for _, engine := range a13DatabaseEngines {
		engineRows, err := engine(r, projectRows, flags)
		if err != nil {
			return nil, err
		}
		rows = append(rows, engineRows...)
	}

	return rows, nil
}

// a13ProjectRow is one project with the ids of its environments, in project
// order.
type a13ProjectRow struct {
	ID             int64
	EnvironmentIDs []int64
}

// a13DatabaseEngines lists the database kinds in the order DATABASE_TYPES names
// them.
var a13DatabaseEngines = []func(*web.Request, []a13ProjectRow, middleware.SensitiveFlags) ([]map[string]any, error){
	a13PostgresqlRows,
	a13RedisRows,
	a13MongodbRows,
	a13MysqlRows,
	a13MariadbRows,
	a13KeydbRows,
	a13DragonflyRows,
	a13ClickhouseRows,
	a13SqliteRows,
}

// a13ProjectEnvironments maps each project id to the ids of its environments.
func a13ProjectEnvironments(r *web.Request, projectIDs []int64) ([]a13ProjectRow, error) {
	projects := make([]a13ProjectRow, 0, len(projectIDs))
	for _, projectID := range projectIDs {
		projects = append(projects, a13ProjectRow{ID: projectID})
	}
	if len(projectIDs) == 0 {
		return projects, nil
	}

	rows, err := db.Table("environments").
		WhereIn("project_id", projectIDs).
		OrderBy("id").
		Get[a13EnvironmentRow](r)
	if err != nil {
		return nil, fmt.Errorf("list the environments of the projects: %w", err)
	}
	for _, row := range rows {
		for index := range projects {
			if projects[index].ID == row.ProjectID {
				projects[index].EnvironmentIDs = append(projects[index].EnvironmentIDs, row.ID)
			}
		}
	}

	return projects, nil
}

type a13EnvironmentRow struct {
	ID        int64 `db:"id"`
	ProjectID int64 `db:"project_id"`
}

// a13ApplicationPayload is the array form of one application, with the
// relations its appended attributes load.
func a13ApplicationPayload(r *web.Request, application *models.Application, projectID int64, flags middleware.SensitiveFlags) (map[string]any, error) {
	body := apiresponse.A16Columns(application, flags.CanReadSensitive)
	delete(body, "settings")
	delete(body, "environment")
	delete(body, "private_key")
	delete(body, "previews")
	delete(body, "additional_servers")
	delete(body, "additional_networks")

	body["noindex_domains"] = a13JSONValue(application.NoindexDomains)
	body["docker_compose_image_overrides"] = a13JSONValue(application.DockerComposeImageOverrides)
	if flags.CanReadSensitive {
		a13RevealHidden(body, application)
		body["custom_nginx_configuration"] = application.NginxConfiguration()
	}

	destination, _, err := a13Destination(r, application.DestinationType, application.DestinationID, flags.CanReadServerSensitive)
	if err != nil {
		return nil, err
	}
	body["destination"] = destination

	serverStatus, err := application.ServerStatus(r)
	if err != nil {
		return nil, fmt.Errorf("read the server status of application %s: %w", application.UUID, err)
	}
	body["server_status"] = serverStatus

	additional, statuses, err := a13AdditionalServers(r, application.ID, flags.CanReadServerSensitive)
	if err != nil {
		return nil, err
	}
	body["additional_servers"] = additional

	serverCount, networkCount, err := a13AdditionalCounts(r, application.ID)
	if err != nil {
		return nil, err
	}
	body["additional_servers_count"] = serverCount
	body["additional_networks_count"] = networkCount

	body["laravel_through_key"] = projectID
	body["status"] = application.NormalizedStatusWith(statuses)
	body["type"] = "application"

	return body, nil
}

// a13ServicePayload is the array form of one service with its containers and
// the server it runs on.
func a13ServicePayload(r *web.Request, service *models.Service, projectID int64, flags middleware.SensitiveFlags) (map[string]any, error) {
	body := apiresponse.A16Columns(service, flags.CanReadSensitive)
	delete(body, "environment")
	delete(body, "server")
	delete(body, "applications")
	delete(body, "databases")
	if flags.CanReadSensitive {
		a13RevealHidden(body, service)
	}

	var server *models.Server
	if service.ServerID != nil {
		loaded, err := model.Find[models.Server](r, *service.ServerID)
		if err != nil && !db.IsNotFound(err) {
			return nil, fmt.Errorf("load the server of service %s: %w", service.UUID, err)
		}
		if err == nil {
			server = &loaded
			payload, err := a13ServerPayload(r, server, flags.CanReadServerSensitive)
			if err != nil {
				return nil, err
			}
			body["server"] = payload
		}
	}
	body["server_status"] = server != nil && server.IsFunctional()

	applications, databases, statuses, err := a13ServiceContainers(r, service.ID)
	if err != nil {
		return nil, err
	}
	body["applications"] = applications
	body["databases"] = databases
	body["status"] = a13ServiceStatus(statuses)
	body["laravel_through_key"] = projectID
	body["type"] = "service"

	return body, nil
}

// a13ServiceContainers serializes the applications and databases of a service,
// in the PHP order, with the status strings the service aggregates.
func a13ServiceContainers(r *web.Request, serviceID int64) ([]map[string]any, []map[string]any, []string, error) {
	applications, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", serviceID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list the applications of service %d: %w", serviceID, err)
	}
	databases, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", serviceID).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("list the databases of service %d: %w", serviceID, err)
	}

	applicationRows := make([]map[string]any, 0, len(applications))
	statuses := make([]string, 0, len(applications)+len(databases))
	for index := range applications {
		application := &applications[index]
		row := apiresponse.A16Columns(application, false)
		delete(row, "service")
		delete(row, "domain_dns_statuses")
		delete(row, "domain_port_overrides")
		row["url"] = application.URL()
		applicationRows = append(applicationRows, row)
		statuses = append(statuses, a13ContainerStatus(application.Status, application.ExcludeFromStatus, application.IsRemovedFromCompose))
	}

	databaseRows := make([]map[string]any, 0, len(databases))
	for index := range databases {
		database := &databases[index]
		row := apiresponse.A16Columns(database, false)
		delete(row, "service")
		databaseRows = append(databaseRows, row)
		statuses = append(statuses, a13ContainerStatus(database.Status, database.ExcludeFromStatus, database.IsRemovedFromCompose))
	}

	return applicationRows, databaseRows, statuses, nil
}

// a13ContainerStatus is the status string of one container as the service
// accessor reads it: a removed part does not count, and an excluded one keeps
// its marker.
func a13ContainerStatus(status string, excluded bool, removed bool) string {
	if removed {
		return ""
	}
	if excluded && !strings.Contains(status, ":excluded") {
		return status + ":excluded"
	}

	return status
}

// a13ServiceStatus is the aggregate status of a service, as Service::status
// and ContainerStatusAggregator build it.
func a13ServiceStatus(statuses []string) string {
	included := make([]string, 0, len(statuses))
	excluded := make([]string, 0, len(statuses))
	for _, status := range statuses {
		if status == "" {
			continue
		}
		if strings.Contains(status, ":excluded") {
			excluded = append(excluded, strings.TrimSuffix(status, ":excluded"))
			continue
		}
		included = append(included, status)
	}

	if len(included) == 0 {
		if len(excluded) == 0 {
			return "unknown:unknown:excluded"
		}
		status, health := a13Aggregate(excluded)
		if status == "" || health == "" {
			return "exited"
		}

		return status + ":" + health + ":excluded"
	}

	status, health := a13Aggregate(included)
	if health == "" {
		return status
	}

	return status + ":" + health
}

// a13Aggregate is the status state machine of ContainerStatusAggregator for the
// status strings of one service. P-14 ports the aggregator for every resource.
func a13Aggregate(statuses []string) (string, string) {
	var hasRunning, hasRestarting, hasUnhealthy, hasUnknown, hasHealthStarting bool
	var hasExited, hasStarting, hasPaused, hasDead, hasDegraded bool
	for _, status := range statuses {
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
		return "degraded", "unhealthy"
	case hasRunning && hasExited:
		return "degraded", "unhealthy"
	case hasRunning && hasStarting:
		return "starting", "unknown"
	case hasRunning && hasUnhealthy:
		return "running", "unhealthy"
	case hasRunning && hasHealthStarting:
		return "running", "starting"
	case hasRunning && hasUnknown:
		return "running", "unknown"
	case hasRunning:
		return "running", "healthy"
	case hasDead:
		return "degraded", "unhealthy"
	case hasPaused:
		return "paused", "unknown"
	case hasStarting:
		return "starting", "unknown"
	}

	return "exited", ""
}

// a13ServerPayload is the array form of a server, with the settings row that
// its reachability checks load. A token that cannot read server secrets keeps
// validation_logs and the saved proxy configuration out.
func a13ServerPayload(r *web.Request, server *models.Server, serverSensitive bool) (map[string]any, error) {
	if err := model.Load(r, server, "settings"); err != nil {
		return nil, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
	}

	body := apiresponse.A16Columns(server, false)
	delete(body, "settings")
	body["is_coolify_host"] = server.ID == models.LocalhostServerID
	body["proxy"] = a13Proxy(server.Proxy, serverSensitive)
	if !serverSensitive {
		delete(body, "validation_logs")
	}
	body["settings"] = a13SettingsPayload(server.Settings)

	return body, nil
}

// a13Proxy is the proxy column with the redirect flag that the PHP model adds
// to every server it reads.
func a13Proxy(proxy *db.JSON[map[string]any], serverSensitive bool) map[string]any {
	values := map[string]any{}
	if proxy != nil {
		for key, value := range proxy.V {
			values[key] = value
		}
	}
	if _, present := values["redirect_enabled"]; !present {
		values["redirect_enabled"] = true
	}
	if !serverSensitive {
		delete(values, "last_saved_proxy_configuration")
	}

	return values
}

// a13SettingsPayload is the array form of a server settings row. The nested
// model is never made visible, so its secrets stay hidden even for a sensitive
// token.
func a13SettingsPayload(settings *models.ServerSetting) map[string]any {
	if settings == nil {
		return nil
	}

	body := apiresponse.A16Columns(settings, false)
	for _, key := range []string{
		"is_build_server",
		"sentinel_custom_url",
		"logdrain_newrelic_license_key",
		"logdrain_axiom_api_key",
		"logdrain_custom_config_parser",
		"server",
	} {
		delete(body, key)
	}
	if value, present := body["image_scan_cpus"]; present {
		if decimal, ok := value.(interface{ String() string }); ok {
			body["image_scan_cpus"] = a13Decimal(decimal.String())
		}
	}

	return body
}

// a13Destination is the array form of the destination of a resource: the row
// and, when it exists, its server.
func a13Destination(r *web.Request, destinationType *string, destinationID *int64, serverSensitive bool) (map[string]any, *models.Server, error) {
	if destinationType == nil || destinationID == nil {
		return nil, nil, nil
	}

	destination, server, err := a13DestinationRow(r, *destinationType, *destinationID)
	if err != nil || destination == nil {
		return nil, nil, err
	}
	if server != nil {
		payload, err := a13ServerPayload(r, server, serverSensitive)
		if err != nil {
			return nil, nil, err
		}
		destination["server"] = payload
	}

	return destination, server, nil
}

// a13DestinationRow loads the destination row of either table with its server.
func a13DestinationRow(r *web.Request, destinationType string, destinationID int64) (map[string]any, *models.Server, error) {
	if strings.HasSuffix(destinationType, `SwarmDocker`) {
		swarm, err := model.Find[models.SwarmDocker](r, destinationID)
		if db.IsNotFound(err) {
			return nil, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("load destination %d: %w", destinationID, err)
		}
		body := apiresponse.A16Columns(&swarm, false)
		server, err := a13ServerOf(r, swarm.ServerID)
		if err != nil {
			return nil, nil, err
		}

		return body, server, nil
	}

	standalone, err := model.Find[models.StandaloneDocker](r, destinationID)
	if db.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load destination %d: %w", destinationID, err)
	}
	body := apiresponse.A16Columns(&standalone, false)
	server, err := a13ServerOf(r, standalone.ServerID)
	if err != nil {
		return nil, nil, err
	}

	return body, server, nil
}

// a13ServerOf loads the server of a destination.
func a13ServerOf(r *web.Request, serverID int64) (*models.Server, error) {
	server, err := model.Find[models.Server](r, serverID)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", serverID, err)
	}

	return &server, nil
}

// a13AdditionalServers serializes the second servers of an application, each
// with its additional_destinations row as pivot, and returns their statuses.
func a13AdditionalServers(r *web.Request, applicationID int64, serverSensitive bool) ([]map[string]any, []string, error) {
	rows, err := db.Table("additional_destinations").
		WhereEq("application_id", applicationID).
		WhereNotNull("server_id").
		OrderBy("id").
		Get[a13AdditionalDestinationRow](r)
	if err != nil {
		return nil, nil, fmt.Errorf("list the additional servers of application %d: %w", applicationID, err)
	}

	servers := make([]map[string]any, 0, len(rows))
	statuses := make([]string, 0, len(rows))
	for _, row := range rows {
		server, err := a13ServerOf(r, row.ServerID)
		if err != nil {
			return nil, nil, err
		}
		if server == nil {
			continue
		}
		payload, err := a13ServerPayload(r, server, serverSensitive)
		if err != nil {
			return nil, nil, err
		}
		payload["pivot"] = map[string]any{
			"id":                   row.ID,
			"application_id":       row.ApplicationID,
			"standalone_docker_id": row.StandaloneDockerID,
			"server_id":            row.ServerID,
			"status":               row.Status,
			"created_at":           row.CreatedAt,
			"updated_at":           row.UpdatedAt,
		}
		servers = append(servers, payload)
		statuses = append(statuses, row.Status)
	}

	return servers, statuses, nil
}

type a13AdditionalDestinationRow struct {
	ID                 int64      `db:"id"`
	ApplicationID      int64      `db:"application_id"`
	ServerID           int64      `db:"server_id"`
	StandaloneDockerID int64      `db:"standalone_docker_id"`
	Status             string     `db:"status"`
	CreatedAt          *time.Time `db:"created_at"`
	UpdatedAt          *time.Time `db:"updated_at"`
}

// a13AdditionalCounts gives the two relation counts that the application model
// appends.
func a13AdditionalCounts(r *web.Request, applicationID int64) (int, int, error) {
	servers, err := db.Table("additional_destinations").
		WhereEq("application_id", applicationID).
		WhereNotNull("server_id").
		Count(r)
	if err != nil {
		return 0, 0, fmt.Errorf("count the additional servers of application %d: %w", applicationID, err)
	}
	networks, err := db.Table("additional_destinations").
		WhereEq("application_id", applicationID).
		WhereNotNull("standalone_docker_id").
		Count(r)
	if err != nil {
		return 0, 0, fmt.Errorf("count the additional networks of application %d: %w", applicationID, err)
	}

	return servers, networks, nil
}

// a13RevealHidden adds the fields that the PHP model hides and that are not
// encrypted columns, which apiresponse.A16Columns already reveals. A nested
// model is never made visible, so a caller runs this only for the resource.
func a13RevealHidden(body map[string]any, value any) {
	rv := reflect.ValueOf(value)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return
	}

	rt := rv.Type()
	for index := 0; index < rt.NumField(); index++ {
		field := rt.Field(index)
		if field.PkgPath != "" || field.Tag.Get("model") != "" {
			continue
		}
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name != "-" || strings.Contains(field.Type.String(), "crypt.Encrypted") {
			continue
		}
		column, _, _ := strings.Cut(field.Tag.Get("db"), ",")
		if column == "" {
			column = a13Snake(field.Name)
		}
		body[column] = rv.Field(index).Interface()
	}
}

// a13JSONValue is the array or null that a JSON column serializes to.
func a13JSONValue[T any](value *db.JSON[T]) any {
	if value == nil {
		return nil
	}

	return value.V
}

// a13Decimal turns the "1.00" that a decimal column serializes to into the 1
// that PHP sends.
func a13Decimal(value string) json.Number {
	trimmed := strings.TrimRight(strings.TrimRight(value, "0"), ".")
	if trimmed == "" || trimmed == "-" {
		return json.Number("0")
	}

	return json.Number(trimmed)
}

func a13Snake(name string) string {
	var builder strings.Builder
	for index, char := range name {
		if char >= 'A' && char <= 'Z' {
			if index > 0 {
				builder.WriteByte('_')
			}
			builder.WriteRune(char + ('a' - 'A'))
			continue
		}
		builder.WriteRune(char)
	}

	return builder.String()
}

// a13InvalidToken answers invalidTokenResponse().
func a13InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(http.StatusBadRequest)
}
