package servers

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

const (
	a03StandaloneDocker = "App\\Models\\StandaloneDocker"
	a03SwarmDocker      = "App\\Models\\SwarmDocker"
)

// a03Docker is one row of standalone_dockers or swarm_dockers.
type a03Docker struct {
	ID       int64 `db:"id"`
	ServerID int64 `db:"server_id"`
}

// a03Resource is one entry of the resource list of a server.
type a03Resource struct {
	ID        int64
	UUID      string
	Name      string
	Status    string
	Resource  string
	CreatedAt *time.Time
	UpdatedAt *time.Time
}

// a03ApplicationRow is an application of a server.
type a03ApplicationRow struct {
	ID              int64      `db:"id"`
	UUID            string     `db:"uuid"`
	Name            string     `db:"name"`
	Status          string     `db:"status"`
	DestinationType *string    `db:"destination_type"`
	DestinationID   *int64     `db:"destination_id"`
	DeletedAt       *time.Time `db:"deleted_at"`
	CreatedAt       *time.Time `db:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at"`
}

// a03ServiceRow is a service of a server.
type a03ServiceRow struct {
	ID        int64      `db:"id"`
	UUID      string     `db:"uuid"`
	Name      string     `db:"name"`
	ServerID  int64      `db:"server_id"`
	DeletedAt *time.Time `db:"deleted_at"`
	CreatedAt *time.Time `db:"created_at"`
	UpdatedAt *time.Time `db:"updated_at"`
}

// a03DatabaseRow is a standalone database on one of the destinations of a
// server.
type a03DatabaseRow struct {
	ID              int64      `db:"id"`
	UUID            string     `db:"uuid"`
	Name            string     `db:"name"`
	Status          string     `db:"status"`
	DestinationType *string    `db:"destination_type"`
	DestinationID   *int64     `db:"destination_id"`
	DeletedAt       *time.Time `db:"deleted_at"`
	CreatedAt       *time.Time `db:"created_at"`
	UpdatedAt       *time.Time `db:"updated_at"`
}

// a03Application is an application of a team, with where it runs.
type a03Application struct {
	ID              int64   `db:"id"`
	UUID            string  `db:"uuid"`
	Name            string  `db:"name"`
	FQDN            *string `db:"fqdn"`
	DestinationType *string `db:"destination_type"`
	DestinationID   *int64  `db:"destination_id"`
	DeletedAt       *time.Time
}

// a03ServerByUUID returns the server of a team with its settings, or nil when
// another team owns it or it is deleted.
func a03ServerByUUID(ctx context.Context, teamID int64, uuid string) (*models.Server, error) {
	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		With("settings").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %s of team %d: %w", uuid, teamID, err)
	}

	return &server, nil
}

// a03ServersOfTeam returns the servers of a team in the order the API lists
// them, with their settings.
func a03ServersOfTeam(ctx context.Context, teamID int64) ([]models.Server, error) {
	servers, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereNull("deleted_at").
		OrderBy("id").
		With("settings").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the servers of team %d: %w", teamID, err)
	}

	return servers, nil
}

// a03PrivateKeyByUUID returns the private key of a team.
func a03PrivateKeyByUUID(ctx context.Context, teamID int64, uuid string) (*models.PrivateKey, error) {
	key, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", uuid).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load private key %s of team %d: %w", uuid, teamID, err)
	}

	return &key, nil
}

// a03DockerIDs returns the destination ids of the server, per destination type.
func a03DockerIDs(ctx context.Context, server *models.Server) (standalone []int64, swarm []int64, err error) {
	standalone, err = db.Table("standalone_dockers").WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, nil, fmt.Errorf("list the destinations of server %d: %w", server.ID, err)
	}
	swarm, err = db.Table("swarm_dockers").WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, nil, fmt.Errorf("list the Swarm destinations of server %d: %w", server.ID, err)
	}

	return standalone, swarm, nil
}

// a03Applications lists the applications whose primary destination is on the
// server, followed by the ones that use it as an additional destination.
func a03Applications(ctx context.Context, server *models.Server) ([]a03Resource, error) {
	standalone, swarm, err := a03DockerIDs(ctx, server)
	if err != nil {
		return nil, err
	}

	applications := make([]a03Resource, 0, 5)
	seen := map[int64]bool{}

	collect := func(query *db.Query) error {
		rows, err := query.Get[a03ApplicationRow](ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.DeletedAt != nil || seen[row.ID] {
				continue
			}
			seen[row.ID] = true
			applications = append(applications, a03Resource{
				ID:        row.ID,
				UUID:      row.UUID,
				Name:      row.Name,
				Status:    a03StatusWithHealth(row.Status),
				Resource:  "application",
				CreatedAt: row.CreatedAt,
				UpdatedAt: row.UpdatedAt,
			})
		}

		return nil
	}

	var primary *db.Query
	switch {
	case len(standalone) > 0:
		primary = db.Table("applications").
			WhereEq("destination_type", a03StandaloneDocker).
			WhereIn("destination_id", standalone)
	case len(swarm) > 0:
		primary = db.Table("applications").
			WhereEq("destination_type", a03SwarmDocker).
			WhereIn("destination_id", swarm)
	}
	if primary != nil {
		if err := collect(primary); err != nil {
			return nil, fmt.Errorf("list the applications of server %d: %w", server.ID, err)
		}
	}

	additionalIDs, err := db.Table("additional_destinations").WhereEq("server_id", server.ID).Pluck[int64](ctx, "application_id")
	if err != nil {
		return nil, fmt.Errorf("list the additional destinations of server %d: %w", server.ID, err)
	}
	if len(additionalIDs) > 0 {
		if err := collect(db.Table("applications").WhereIn("id", additionalIDs)); err != nil {
			return nil, fmt.Errorf("list the additional applications of server %d: %w", server.ID, err)
		}
	}

	return applications, nil
}

// a03Databases lists the standalone databases that run on the server, in the
// order PHP lists them: PostgreSQL first, then the rest.
func a03Databases(ctx context.Context, server *models.Server) ([]a03Resource, error) {
	standalone, swarm, err := a03DockerIDs(ctx, server)
	if err != nil {
		return nil, err
	}

	type databaseTable struct {
		name     string
		resource string
	}

	tables := []databaseTable{
		{"standalone_postgresqls", "standalone-postgresql"},
		{"standalone_redis", "standalone-redis"},
		{"standalone_mongodbs", "standalone-mongodb"},
		{"standalone_mysqls", "standalone-mysql"},
		{"standalone_mariadbs", "standalone-mariadb"},
		{"standalone_keydbs", "standalone-keydb"},
		{"standalone_dragonflies", "standalone-dragonfly"},
		{"standalone_clickhouses", "standalone-clickhouse"},
		{"standalone_sqlites", "standalone-sqlite"},
	}

	databases := make([]a03Resource, 0, len(tables))
	for _, table := range tables {
		var query *db.Query
		switch {
		case len(standalone) > 0:
			query = db.Table(table.name).
				WhereEq("destination_type", a03StandaloneDocker).
				WhereIn("destination_id", standalone)
		case len(swarm) > 0:
			query = db.Table(table.name).
				WhereEq("destination_type", a03SwarmDocker).
				WhereIn("destination_id", swarm)
		default:
			continue
		}

		rows, err := query.Get[a03DatabaseRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("list %s of server %d: %w", table.name, server.ID, err)
		}
		for _, row := range rows {
			if row.DeletedAt != nil {
				continue
			}
			databases = append(databases, a03Resource{
				ID:        row.ID,
				UUID:      row.UUID,
				Name:      row.Name,
				Status:    a03StatusWithHealth(row.Status),
				Resource:  table.resource,
				CreatedAt: row.CreatedAt,
				UpdatedAt: row.UpdatedAt,
			})
		}
	}

	return databases, nil
}

// a03Services lists the services that run on the server.
func a03Services(ctx context.Context, server *models.Server) ([]a03Resource, error) {
	rows, err := db.Table("services").
		WhereEq("server_id", server.ID).
		WhereNull("deleted_at").
		Get[a03ServiceRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of server %d: %w", server.ID, err)
	}

	services := make([]a03Resource, 0, len(rows))
	for _, row := range rows {
		status, err := a03ServiceStatus(ctx, row.ID)
		if err != nil {
			return nil, err
		}
		services = append(services, a03Resource{
			ID:        row.ID,
			UUID:      row.UUID,
			Name:      row.Name,
			Status:    status,
			Resource:  "service",
			CreatedAt: row.CreatedAt,
			UpdatedAt: row.UpdatedAt,
		})
	}

	return services, nil
}

// a03DefinedResources returns the applications, databases, and services of the
// server, as Server::definedResources does.
func a03DefinedResources(ctx context.Context, server *models.Server) ([]a03Resource, error) {
	applications, err := a03Applications(ctx, server)
	if err != nil {
		return nil, err
	}
	databases, err := a03Databases(ctx, server)
	if err != nil {
		return nil, err
	}
	services, err := a03Services(ctx, server)
	if err != nil {
		return nil, err
	}

	resources := make([]a03Resource, 0, len(applications)+len(databases)+len(services))
	resources = append(resources, applications...)
	resources = append(resources, databases...)
	resources = append(resources, services...)

	return resources, nil
}

// a03ResourcePayloads serializes the resources of a server.
func a03ResourcePayloads(resources []a03Resource) []a03ResourcePayload {
	payloads := make([]a03ResourcePayload, 0, len(resources))
	for _, resource := range resources {
		payloads = append(payloads, a03ResourcePayload{
			ID:        resource.ID,
			UUID:      resource.UUID,
			Name:      resource.Name,
			Type:      resource.Resource,
			CreatedAt: resource.CreatedAt,
			UpdatedAt: resource.UpdatedAt,
			Status:    resource.Status,
		})
	}

	return payloads
}

// a03StatusWithHealth normalizes the stored status of an application or a
// database to "status:health", as the PHP accessors do.
func a03StatusWithHealth(value string) string {
	if strings.Contains(value, "(") {
		status := strings.TrimSpace(strings.SplitN(value, "(", 2)[0])
		health := "unhealthy"
		if rest, found := strings.CutPrefix(value[strings.Index(value, "("):], "("); found {
			if end := strings.Index(rest, ")"); end >= 0 && strings.TrimSpace(rest[:end]) != "" {
				health = strings.TrimSpace(rest[:end])
			}
		}

		return status + ":" + health
	}
	if strings.Contains(value, ":") {
		return value
	}

	return value + ":unhealthy"
}

// a03FQDNs returns the fqdn entries of an application as stored.
func a03FQDNs(fqdn *string) []string {
	if fqdn == nil || *fqdn == "" {
		return []string{}
	}

	return strings.Split(*fqdn, ",")
}

// a03ApplicationDomainHosts splits the fqdn list of an application into hosts
// without their scheme or port.
func a03ApplicationDomainHosts(fqdn *string) []string {
	if fqdn == nil {
		return nil
	}

	hosts := make([]string, 0, 2)
	for _, entry := range strings.Split(*fqdn, ",") {
		host := a03DomainHost(entry)
		if host != "" {
			hosts = append(hosts, host)
		}
	}

	return hosts
}

// a03DomainHost removes the scheme, the path, and the port of a domain:
// "https://example.com:8443/app" becomes "example.com", and
// "http://[2a01:4f8::1]:8080" stays "[2a01:4f8::1]".
func a03DomainHost(fqdn string) string {
	authority := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(fqdn), "http://", ""), "https://", "")
	if slash := strings.Index(authority, "/"); slash >= 0 {
		authority = authority[:slash]
	}
	if strings.HasPrefix(authority, "[") {
		if end := strings.Index(authority, "]"); end >= 0 {
			return authority[:end+1]
		}
	}
	if colon := strings.Index(authority, ":"); colon >= 0 {
		return authority[:colon]
	}

	return authority
}

// a03DomainGroup is one address with the domains that point at it.
type a03DomainGroup struct {
	IP      string   `json:"ip"`
	Domains []string `json:"domains"`
}

// a03Domains returns the domains of the resources that run on the server,
// grouped by the address they point at.
func a03Domains(ctx context.Context, server *models.Server) ([]a03DomainGroup, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return nil, err
	}

	groups := make([]a03DomainGroup, 0, 2)
	index := map[string]int{}
	push := func(hosts []string, ip string) {
		if len(hosts) == 0 {
			return
		}
		if position, found := index[ip]; found {
			groups[position].Domains = append(groups[position].Domains, hosts...)

			return
		}
		index[ip] = len(groups)
		groups = append(groups, a03DomainGroup{IP: ip, Domains: hosts})
	}
	pushFor := func(hosts []string, ip string) {
		if ip == "host.docker.internal" {
			usesPublic := false
			if settings.PublicIpv4 != nil && *settings.PublicIpv4 != "" {
				usesPublic = true
				push(hosts, *settings.PublicIpv4)
			}
			if settings.PublicIpv6 != nil && *settings.PublicIpv6 != "" {
				usesPublic = true
				push(hosts, *settings.PublicIpv6)
			}
			if !usesPublic {
				push(hosts, ip)
			}

			return
		}
		push(hosts, ip)
	}

	applications, err := a03TeamApplications(ctx, server.TeamID)
	if err != nil {
		return nil, err
	}
	serverOf := a03DestinationServers(ctx)
	for _, application := range applications {
		destinationServer, found := a03DestinationServerID(serverOf, application.DestinationType, application.DestinationID)
		if !found || destinationServer != server.ID {
			continue
		}
		pushFor(a03ApplicationDomainHosts(application.FQDN), server.IP)
	}

	serviceIDs, err := db.Table("services").
		WhereEq("server_id", server.ID).
		WhereNull("deleted_at").
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the services of server %d: %w", server.ID, err)
	}
	if len(serviceIDs) > 0 {
		parts, err := db.Table("service_applications").
			WhereIn("service_id", serviceIDs).
			WhereNull("deleted_at").
			Get[a03ServiceApplication](ctx)
		if err != nil {
			return nil, fmt.Errorf("list the applications of the services of server %d: %w", server.ID, err)
		}
		for _, part := range parts {
			pushFor(a03ApplicationDomainHosts(part.FQDN), server.IP)
		}
	}

	return groups, nil
}

// a03ServiceApplication is the fqdn of one container of a service.
type a03ServiceApplication struct {
	FQDN *string `db:"fqdn"`
}

// a03TeamApplications lists the applications of every environment of the
// team's projects.
func a03TeamApplications(ctx context.Context, teamID int64) ([]a03Application, error) {
	projectIDs, err := db.Table("projects").WhereEq("team_id", teamID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the projects of team %d: %w", teamID, err)
	}
	if len(projectIDs) == 0 {
		return nil, nil
	}
	environmentIDs, err := db.Table("environments").WhereIn("project_id", projectIDs).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the environments of team %d: %w", teamID, err)
	}
	if len(environmentIDs) == 0 {
		return nil, nil
	}

	applications, err := db.Table("applications").
		WhereIn("environment_id", environmentIDs).
		WhereNull("deleted_at").
		Get[a03Application](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}

	return applications, nil
}

// a03DestinationServers returns the server of every destination, keyed by
// destination type and id.
func a03DestinationServers(ctx context.Context) map[string]int64 {
	servers := map[string]int64{}
	standalone, err := db.Table("standalone_dockers").Get[a03Docker](ctx)
	if err == nil {
		for _, docker := range standalone {
			servers[fmt.Sprintf("%s|%d", a03StandaloneDocker, docker.ID)] = docker.ServerID
		}
	}
	swarm, err := db.Table("swarm_dockers").Get[a03Docker](ctx)
	if err == nil {
		for _, docker := range swarm {
			servers[fmt.Sprintf("%s|%d", a03SwarmDocker, docker.ID)] = docker.ServerID
		}
	}

	return servers
}

// a03DestinationServerID finds the server of a resource's destination.
func a03DestinationServerID(servers map[string]int64, destinationType *string, destinationID *int64) (int64, bool) {
	if destinationType == nil || destinationID == nil {
		return 0, false
	}
	id, found := servers[fmt.Sprintf("%s|%d", *destinationType, *destinationID)]

	return id, found
}

// a03ApplicationByUUID returns the application of a team, or nil.
func a03ApplicationByUUID(ctx context.Context, teamID int64, uuid string) (*a03Application, error) {
	applications, err := a03TeamApplications(ctx, teamID)
	if err != nil {
		return nil, err
	}
	for index := range applications {
		if applications[index].UUID == uuid {
			return &applications[index], nil
		}
	}

	return nil, nil
}

// a03BuildServersExist reports whether the team has another server that may
// build, which a server set to deployments only needs.
func a03BuildServersExist(ctx context.Context, teamID int64, exceptServerID *int64) (bool, error) {
	query := db.Table("server_settings").
		WhereEq("is_usable", true).
		WhereEq("is_reachable", true).
		WhereEq("is_swarm_worker", false).
		WhereEq("force_disabled", false).
		WhereIn("server_id", db.Table("servers").WhereEq("team_id", teamID).WhereNull("deleted_at").Select("id")).
		WhereGroup(func(q *db.Query) *db.Query {
			return q.WhereEq("server_role", models.ServerRoleBuild).
				OrWhereGroup(func(q *db.Query) *db.Query {
					return q.WhereNull("server_role").WhereEq("is_build_server", true)
				})
		}).
		WhereNotExists(db.Table("github_runner_configs").
			WhereEq("is_enabled", true).
			WhereEq("is_dedicated", true).
			WhereColumn("server_id", "=", "server_settings.server_id"))
	if exceptServerID != nil {
		query = query.Where("server_id", "!=", *exceptServerID)
	}

	return query.Exists(ctx)
}

// a03HasResources reports whether the server has any resource.
func a03HasResources(ctx context.Context, server *models.Server) (bool, error) {
	resources, err := a03DefinedResources(ctx, server)
	if err != nil {
		return false, err
	}

	return len(resources) > 0, nil
}

// a03HasEnabledGithubRunners reports whether GitHub Actions runners of the
// server are turned on.
func a03HasEnabledGithubRunners(ctx context.Context, serverID int64) (bool, error) {
	return db.Table("github_runner_configs").
		WhereEq("server_id", serverID).
		WhereEq("is_enabled", true).
		Exists(ctx)
}

// a03ServiceStatus aggregates the statuses of the containers of a service, as
// ContainerStatusAggregator does for the overall service. The full aggregator
// is task P-14; this keeps the priority order of that state machine.
func a03ServiceStatus(ctx context.Context, serviceID int64) (string, error) {
	applications, err := db.Table("service_applications").WhereEq("service_id", serviceID).WhereNull("deleted_at").Get[a03ServicePart](ctx)
	if err != nil {
		return "", fmt.Errorf("list the applications of service %d: %w", serviceID, err)
	}
	databases, err := db.Table("service_databases").WhereEq("service_id", serviceID).WhereNull("deleted_at").Get[a03ServicePart](ctx)
	if err != nil {
		return "", fmt.Errorf("list the databases of service %d: %w", serviceID, err)
	}

	statuses := make([]string, 0, len(applications)+len(databases))
	excludedStatuses := make([]string, 0, len(applications)+len(databases))
	hasNonExcluded := false
	for _, part := range append(applications, databases...) {
		if part.IsRemovedFromCompose {
			continue
		}
		status := ""
		if part.Status != nil {
			status = *part.Status
		}
		stripped := strings.SplitN(status, ":excluded", 2)[0]
		if part.ExcludeFromStatus || strings.Contains(status, ":excluded") {
			excludedStatuses = append(excludedStatuses, stripped)
			continue
		}
		hasNonExcluded = true
		statuses = append(statuses, stripped)
	}

	if len(statuses) == 0 {
		if !hasNonExcluded && len(excludedStatuses) > 0 {
			aggregated := a03AggregateStatuses(excludedStatuses)
			parts := strings.SplitN(aggregated, ":", 3)
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				return aggregated + ":excluded", nil
			}

			return parts[0], nil
		}

		return "unknown:unknown:excluded", nil
	}

	return a03AggregateStatuses(statuses), nil
}

// a03ServicePart is a container of a service.
type a03ServicePart struct {
	Status               *string `db:"status"`
	ExcludeFromStatus    bool    `db:"exclude_from_status"`
	IsRemovedFromCompose bool    `db:"is_removed_from_compose"`
}

// a03AggregateStatuses keeps the priority order of the PHP status state
// machine. Restarting marks the whole service degraded.
func a03AggregateStatuses(statuses []string) string {
	if len(statuses) == 0 {
		return "exited"
	}

	var hasRunning, hasRestarting, hasUnhealthy, hasUnknown, hasHealthStarting, hasExited, hasStarting, hasPaused, hasDead, hasDegraded bool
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
			if strings.Contains(status, "unhealthy") {
				hasUnhealthy = true
			}
			if strings.Contains(status, "unknown") {
				hasUnknown = true
			}
			if strings.Contains(status, "starting") {
				hasHealthStarting = true
			}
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
	case hasRunning:
		if hasUnhealthy {
			return "running:unhealthy"
		}
		if hasHealthStarting {
			return "running:starting"
		}
		if hasUnknown {
			return "running:unknown"
		}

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
