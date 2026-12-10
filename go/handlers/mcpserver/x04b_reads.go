package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/mcp"
	"app/internal/scheduledjobs"
	"app/models"
)

// x04bDirectTools lists the tools that work on the models directly instead of
// running a REST route.
func x04bDirectTools() []mcp.Tool {
	return []mcp.Tool{
		x04bReadTool("get_destination", "Get a Docker destination by UUID for the authenticated team.", x04Schema(map[string]any{
			"uuid": x04String("Destination UUID."),
		}, "uuid"), x04bGetDestination),
		x04bReadTool("get_environment", "Get an environment by name or UUID within a team-owned project, with capped resource summaries and counts. Use list_applications / list_services / list_databases with environment_uuid for full inventory.", x04Schema(map[string]any{
			"project_uuid":             x04String("Project UUID."),
			"environment_name_or_uuid": x04String("Environment name or UUID."),
			"sample_per_type":          x04Integer("Max resources per type in the sample (default 50, max 100). Use list_* tools for full inventory."),
		}, "project_uuid", "environment_name_or_uuid"), x04bGetEnvironment),
		x04bReadTool("get_server_domains", "List domains hosted on a server owned by the authenticated team.", x04Schema(map[string]any{
			"uuid": x04String("Server UUID."),
		}, "uuid"), x04bGetServerDomains),
		x04bReadTool("get_server_resources", "List resources defined on a server owned by the authenticated team.", x04Schema(map[string]any{
			"uuid": x04String("Server UUID."),
		}, "uuid"), x04bGetServerResources),
		x04bReadTool("get_server_metrics", "Get current and recent Sentinel metrics (CPU %, memory bytes, root disk %, load, network bytes/s) for one server of the authenticated team. Metrics must be enabled on the server. Requires read ability.", x04Schema(map[string]any{
			"server_uuid": x04String("Server UUID."),
			"minutes":     x04Integer("How many minutes of history to return (default 60, max 43200 = 30 days)."),
		}, "server_uuid"), x04bGetServerMetrics),
		x04bReadTool("get_service_application", "Get a service application component by UUID, scoped to the authenticated team.", x04Schema(map[string]any{
			"service_uuid": x04String("Parent service UUID."),
			"uuid":         x04String("Service application UUID."),
		}, "service_uuid", "uuid"), x04bGetServiceApplication),
		x04bReadTool("get_service_database", "Get a service database component by UUID, scoped to the authenticated team.", x04Schema(map[string]any{
			"service_uuid": x04String("Parent service UUID."),
			"uuid":         x04String("Service database UUID."),
		}, "service_uuid", "uuid"), x04bGetServiceDatabase),
		x04bReadTool("list_application_previews", "List pull-request preview deployments for an application owned by the authenticated team.", x04bProperties(map[string]any{
			"uuid": x04String("Application UUID."),
		}, "uuid"), x04bListApplicationPreviews),
		x04bReadTool("list_backup_executions", "List backup executions for a scheduled database backup owned by the authenticated team. Execution messages require read:sensitive and are best-effort redacted.", x04bProperties(map[string]any{
			"database_uuid":         x04String("Database UUID."),
			"scheduled_backup_uuid": x04String("Scheduled backup UUID."),
		}, "database_uuid", "scheduled_backup_uuid"), x04bListBackupExecutions),
		x04bReadTool("list_database_backups", "List backup schedules for a standalone database owned by the authenticated team.", x04Schema(map[string]any{
			"uuid": x04String("Database UUID."),
		}, "uuid"), x04bListDatabaseBackups),
		x04bReadTool("list_github_apps", "List GitHub apps available to the authenticated team (team-owned or system-wide). Secrets are never returned.", x04Schema(x04PaginationProperties()), x04bListGithubApps),
		x04bReadTool("list_github_repositories", "List repositories via a team GitHub app (calls GitHub API). Prefer list_github_apps first.", x04Schema(map[string]any{
			"github_app_uuid": x04String("GitHub app UUID."),
		}, "github_app_uuid"), x04bListGithubRepositories),
		x04bReadTool("list_github_branches", "List branches for a repository via a team GitHub app (calls GitHub API).", x04Schema(map[string]any{
			"github_app_uuid": x04String("GitHub app UUID."),
			"owner":           x04String("Repository owner."),
			"repo":            x04String("Repository name."),
		}, "github_app_uuid", "owner", "repo"), x04bListGithubBranches),
		x04bReadTool("list_resource_tags", "List tags attached to an application, database, or service owned by the authenticated team.", x04Schema(map[string]any{
			"resource": x04String("application | database | service"),
			"uuid":     x04String("Resource UUID."),
		}, "resource", "uuid"), x04bListResourceTags),
		x04bReadTool("list_resources", "List all resources (applications, services, databases) owned by the authenticated team. Optional filters: type, project_uuid, tag.", x04bProperties(map[string]any{
			"type":         x04String("Optional filter: application, service, or database."),
			"project_uuid": x04String("Optional project UUID filter."),
			"tag":          x04String("Optional tag name filter."),
		}), x04bListResources),
		x04bReadTool("list_scheduled_tasks", "List scheduled tasks for an application or service owned by the authenticated team. Task command bodies require read:sensitive; without it only metadata is returned.", x04Schema(map[string]any{
			"resource": x04String("application | service"),
			"uuid":     x04String("Resource UUID."),
		}, "resource", "uuid"), x04bListScheduledTasks),
		x04bReadTool("list_scheduled_task_executions", "List recent executions for a scheduled task on an application or service owned by the authenticated team. Execution messages require read:sensitive and are best-effort redacted.", x04bProperties(map[string]any{
			"resource":  x04String("application | service"),
			"uuid":      x04String("Parent resource UUID."),
			"task_uuid": x04String("Scheduled task UUID."),
		}, "resource", "uuid", "task_uuid"), x04bListScheduledTaskExecutions),
		x04bReadTool("list_service_applications", "List application components of a service stack owned by the authenticated team.", x04Schema(map[string]any{
			"uuid": x04String("Service UUID."),
		}, "uuid"), x04bListServiceApplications),
		x04bReadTool("list_service_databases", "List database components of a service stack owned by the authenticated team.", x04Schema(map[string]any{
			"uuid": x04String("Service UUID."),
		}, "uuid"), x04bListServiceDatabases),
		x04bReadTool("list_service_templates", "List the one-click service templates that create_service accepts as type (name, slogan, category, tags, documentation, port). Never returns the Compose content. Optional search over name, slogan, category and tags. Requires read ability.", x04bProperties(map[string]any{
			"search": x04String("Case-insensitive text to match in the template name, slogan, category, or tags."),
		}), x04bListServiceTemplates),
		x04bReadTool("list_storages", "List persistent and file storage mounts for an application, database, or service owned by the authenticated team. File contents are never returned.", x04Schema(map[string]any{
			"resource": x04String("application | database | service"),
			"uuid":     x04String("Resource UUID."),
		}, "resource", "uuid"), x04bListStorages),
		x04bReadTool("list_unhealthy_resources", "List team resources that look unhealthy or down. Prefer sample_only=true first (cheap sample + counts). Apps/DBs use SQL filters; services need a lightweight status scan. Full mode paginates without hydrating the full unhealthy set. Default per_page 20.", x04bProperties(map[string]any{
			"sample_only":     x04Boolean("If true, return only a small sample per type plus full summary counts (cheaper). Prefer this first."),
			"sample_per_type": x04Integer("Sample size per type when sample_only=true (default 5, max 20)."),
		}), x04bListUnhealthyResources),
	}
}

// x04bReadTool builds a read-only tool with a fixed schema.
func x04bReadTool(name, description string, schema map[string]any, run func(context.Context, mcp.Args) (*mcp.Result, error)) mcp.Tool {
	return mcp.Tool{Name: name, Description: description, Schema: schema, ReadOnly: true, Run: run}
}

// x04bActorCanReadSensitive is the PHP canReadSensitiveData for a direct tool:
// a root or read:sensitive token, whatever the role.
func x04bActorCanReadSensitive(ctx context.Context) bool {
	actor, _ := mcp.ActorFrom(ctx)

	return actor.Can("root") || actor.Can("read:sensitive")
}

func x04bStringArg(args mcp.Args, name string) (string, error) {
	value, ok, valid := args.String(name)
	if !ok {
		return "", fmt.Errorf("%s argument is required.", name)
	}
	if !valid {
		return "", fmt.Errorf("%s must be a non-empty string.", name)
	}

	return value, nil
}

func x04bOptionalString(args mcp.Args, name string) (string, bool, error) {
	value, present, valid := args.String(name)
	if !present {
		return "", false, nil
	}
	if !valid {
		return "", false, fmt.Errorf("%s must be a non-empty string.", name)
	}

	return value, true, nil
}

// x04bGetDestination answers get_destination.
func x04bGetDestination(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}

	standalone, err := model.Query[models.StandaloneDocker]().
		WhereRelationEq("server.team", "id", teamID).
		WhereEq("uuid", uuid).
		With("server").
		First(ctx)
	if err == nil {
		return &mcp.Result{Data: map[string]any{
			"uuid":        standalone.UUID,
			"name":        standalone.Name,
			"network":     standalone.Network,
			"type":        "standalone",
			"server_uuid": x04bServerUUID(standalone.Server),
			"created_at":  standalone.CreatedAt,
			"updated_at":  standalone.UpdatedAt,
		}}, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("load destination %q: %w", uuid, err)
	}

	swarm, err := model.Query[models.SwarmDocker]().
		WhereRelationEq("server.team", "id", teamID).
		WhereEq("uuid", uuid).
		With("server").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Destination [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load destination %q: %w", uuid, err)
	}

	return &mcp.Result{Data: map[string]any{
		"uuid":        swarm.UUID,
		"name":        swarm.Name,
		"network":     swarm.Network,
		"type":        "swarm",
		"server_uuid": x04bServerUUID(swarm.Server),
		"created_at":  swarm.CreatedAt,
		"updated_at":  swarm.UpdatedAt,
	}}, nil
}

func x04bServerUUID(server *models.Server) any {
	if server == nil {
		return nil
	}

	return server.UUID
}

// x04bGetEnvironment answers get_environment.
func x04bGetEnvironment(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	projectUUID, err := x04bStringArg(args, "project_uuid")
	if err != nil {
		return nil, err
	}
	key, err := x04bStringArg(args, "environment_name_or_uuid")
	if err != nil {
		return nil, err
	}

	project, err := model.Query[models.Project]().WhereEq("team_id", teamID).WhereEq("uuid", projectUUID).First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Project [%s] not found.", projectUUID)
	}
	if err != nil {
		return nil, fmt.Errorf("load project %q: %w", projectUUID, err)
	}

	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", project.ID).
		WhereGroup(func(query *model.Builder[models.Environment]) *model.Builder[models.Environment] {
			return query.WhereEq("uuid", key).OrWhereEq("name", key)
		}).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Environment [%s] not found.", key)
	}
	if err != nil {
		return nil, fmt.Errorf("load environment %q: %w", key, err)
	}

	sample, err := args.Int("sample_per_type", x04bDefaultPerPage)
	if err != nil {
		return nil, err
	}
	if sample < 1 {
		sample = 1
	}
	if sample > x04bMaxPerPage {
		sample = x04bMaxPerPage
	}

	applications, err := model.Query[models.Application]().
		WhereEq("environment_id", environment.ID).
		WhereNull("deleted_at").
		OrderBy("name").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of environment %q: %w", key, err)
	}
	services, err := model.Query[models.Service]().
		WhereEq("environment_id", environment.ID).
		WhereNull("deleted_at").
		OrderBy("name").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of environment %q: %w", key, err)
	}
	databases, err := x04bDatabasesOfEnvironment(ctx, environment.ID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(databases, func(i, j int) bool {
		return strings.ToLower(databases[i].ResourceName()) < strings.ToLower(databases[j].ResourceName())
	})

	truncated := map[string]bool{
		"applications": len(applications) > sample,
		"services":     len(services) > sample,
		"databases":    len(databases) > sample,
	}
	nextTools := []mcp.Action{}
	if truncated["applications"] {
		nextTools = append(nextTools, mcp.Action{Tool: "list_applications", Args: map[string]any{"environment_uuid": environment.UUID}, Hint: "Full application list for this environment"})
	}
	if truncated["services"] {
		nextTools = append(nextTools, mcp.Action{Tool: "list_services", Args: map[string]any{"environment_uuid": environment.UUID}, Hint: "Full service list for this environment"})
	}
	if truncated["databases"] {
		nextTools = append(nextTools, mcp.Action{Tool: "list_databases", Args: map[string]any{"environment_uuid": environment.UUID}, Hint: "Full database list for this environment"})
	}

	applicationRows := make([]map[string]any, 0, sample)
	for index, application := range applications {
		if index >= sample {
			break
		}
		applicationRows = append(applicationRows, map[string]any{
			"uuid": application.UUID, "name": application.Name,
			"status": application.Status, "fqdn": application.FQDN,
		})
	}
	serviceRows := make([]map[string]any, 0, sample)
	for index, service := range services {
		if index >= sample {
			break
		}
		serviceRows = append(serviceRows, map[string]any{
			"uuid": service.UUID, "name": service.Name, "status": x04bServiceStatus(ctx, service),
		})
	}
	databaseRows := make([]map[string]any, 0, sample)
	for index, database := range databases {
		if index >= sample {
			break
		}
		databaseRows = append(databaseRows, map[string]any{
			"uuid": database.ResourceUUID(), "name": database.ResourceName(),
			"status": database.ResourceStatus(), "type": database.Type(),
		})
	}

	data := map[string]any{
		"uuid": environment.UUID,
		"name": environment.Name,
		"project": map[string]any{
			"uuid": project.UUID, "name": project.Name,
		},
		"sample_per_type": sample,
		"counts": map[string]any{
			"applications": len(applications),
			"services":     len(services),
			"databases":    len(databases),
		},
		"truncated":    truncated,
		"applications": applicationRows,
		"services":     serviceRows,
		"databases":    databaseRows,
		"next_tools":   nextTools,
	}
	scrubbed, _ := mcp.ScrubSensitive(data).(map[string]any)

	return &mcp.Result{Data: scrubbed}, nil
}

// x04bDatabasesOfEnvironment lists every standalone database of one
// environment, whatever its engine.
func x04bDatabasesOfEnvironment(ctx context.Context, environmentID int64) ([]models.Resource, error) {
	rows, err := x04DatabaseRowsByEnvironment(ctx, environmentID)
	if err != nil {
		return nil, err
	}

	databases := make([]models.Resource, 0, len(rows))
	for _, row := range rows {
		databases = append(databases, row.Resource)
	}

	return databases, nil
}

// x04DatabaseRowsByEnvironment lists the databases of one environment, in the
// STANDALONE_DATABASE_MODELS order.
func x04DatabaseRowsByEnvironment(ctx context.Context, environmentID int64) ([]x04DatabaseRow, error) {
	rows := []x04DatabaseRow{}

	collect := func(resource models.Resource) {
		rows = append(rows, x04DatabaseRow{Resource: resource, Type: resource.Type()})
	}

	postgresqls, err := model.Query[models.StandalonePostgresql]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the PostgreSQL databases of environment %d: %w", environmentID, err)
	}
	for index := range postgresqls {
		collect(&postgresqls[index])
	}

	mysqls, err := model.Query[models.StandaloneMysql]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MySQL databases of environment %d: %w", environmentID, err)
	}
	for index := range mysqls {
		collect(&mysqls[index])
	}

	mariadbs, err := model.Query[models.StandaloneMariadb]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MariaDB databases of environment %d: %w", environmentID, err)
	}
	for index := range mariadbs {
		collect(&mariadbs[index])
	}

	mongodbs, err := model.Query[models.StandaloneMongodb]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the MongoDB databases of environment %d: %w", environmentID, err)
	}
	for index := range mongodbs {
		collect(&mongodbs[index])
	}

	redis, err := model.Query[models.StandaloneRedis]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Redis databases of environment %d: %w", environmentID, err)
	}
	for index := range redis {
		collect(&redis[index])
	}

	keydbs, err := model.Query[models.StandaloneKeydb]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the KeyDB databases of environment %d: %w", environmentID, err)
	}
	for index := range keydbs {
		collect(&keydbs[index])
	}

	dragonflies, err := model.Query[models.StandaloneDragonfly]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the Dragonfly databases of environment %d: %w", environmentID, err)
	}
	for index := range dragonflies {
		collect(&dragonflies[index])
	}

	clickhouses, err := model.Query[models.StandaloneClickhouse]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the ClickHouse databases of environment %d: %w", environmentID, err)
	}
	for index := range clickhouses {
		collect(&clickhouses[index])
	}

	sqlites, err := model.Query[models.StandaloneSqlite]().WhereEq("environment_id", environmentID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the SQLite databases of environment %d: %w", environmentID, err)
	}
	for index := range sqlites {
		collect(&sqlites[index])
	}

	return rows, nil
}

// x04bServiceStatus is the aggregate status of a service, as PHP's
// Service::status returns it from its containers.
func x04bServiceStatus(ctx context.Context, service models.Service) any {
	applications, err := model.Query[models.ServiceApplication]().WhereEq("service_id", service.ID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil
	}
	databases, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", service.ID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil
	}

	statuses := []string{}
	for _, application := range applications {
		if !application.ExcludeFromStatus && application.Status != "" {
			statuses = append(statuses, application.Status)
		}
	}
	for _, database := range databases {
		if !database.ExcludeFromStatus && database.Status != "" {
			statuses = append(statuses, database.Status)
		}
	}
	if len(statuses) == 0 {
		return nil
	}
	sort.Strings(statuses)

	return statuses[0]
}

// x04bGetServerDomains answers get_server_domains.
func x04bGetServerDomains(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}

	server, err := model.Query[models.Server]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Server [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load server %q: %w", uuid, err)
	}

	standaloneIDs, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the destinations of server %q: %w", uuid, err)
	}
	swarmIDs, err := model.Query[models.SwarmDocker]().WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the swarm destinations of server %q: %w", uuid, err)
	}

	applications, err := models.ApplicationsOwnedByTeam(teamID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}

	domains := []map[string]any{}
	for _, application := range applications {
		if !x04bApplicationOnDestinations(application, standaloneIDs, swarmIDs) {
			continue
		}
		if application.FQDN == nil {
			continue
		}
		hosts := []string{}
		for _, raw := range strings.Split(*application.FQDN, ",") {
			host := x04bDomainHost(raw)
			if host != "" {
				hosts = append(hosts, host)
			}
		}
		if len(hosts) == 0 {
			continue
		}
		domains = append(domains, map[string]any{
			"resource_type": "application",
			"resource_uuid": application.UUID,
			"resource_name": application.Name,
			"domains":       hosts,
		})
	}

	return &mcp.Result{Data: map[string]any{"server_uuid": server.UUID, "domains": domains}}, nil
}

func x04bApplicationOnDestinations(application models.Application, standaloneIDs, swarmIDs []int64) bool {
	if application.DestinationType == nil || application.DestinationID == nil {
		return false
	}
	if *application.DestinationType == models.StandaloneDockerMorphName {
		return x04bContainsID(standaloneIDs, *application.DestinationID)
	}
	if *application.DestinationType == models.SwarmDockerMorphName {
		return x04bContainsID(swarmIDs, *application.DestinationID)
	}

	return false
}

func x04bContainsID(ids []int64, id int64) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}

	return false
}

// x04bDomainHost drops the scheme, path, and port of a domain, and keeps the
// brackets of an IPv6 host.
func x04bDomainHost(fqdn string) string {
	authority := strings.TrimSpace(fqdn)
	authority = strings.TrimPrefix(authority, "http://")
	authority = strings.TrimPrefix(authority, "https://")
	if index := strings.Index(authority, "/"); index >= 0 {
		authority = authority[:index]
	}
	if strings.HasPrefix(authority, "[") {
		if index := strings.Index(authority, "]"); index >= 0 {
			return authority[:index+1]
		}

		return authority
	}
	if index := strings.Index(authority, ":"); index >= 0 {
		return authority[:index]
	}

	return authority
}

// x04bGetServerResources answers get_server_resources.
func x04bGetServerResources(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}

	server, err := model.Query[models.Server]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Server [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load server %q: %w", uuid, err)
	}

	resources, err := x04bDefinedResources(ctx, server)
	if err != nil {
		return nil, err
	}

	return &mcp.Result{Data: map[string]any{"server_uuid": server.UUID, "resources": resources}}, nil
}

// x04bDefinedResources lists the resources defined on a server, as
// Server::definedResources() does.
func x04bDefinedResources(ctx context.Context, server models.Server) ([]map[string]any, error) {
	standaloneIDs, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the destinations of server %q: %w", server.UUID, err)
	}
	swarmIDs, err := model.Query[models.SwarmDocker]().WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the swarm destinations of server %q: %w", server.UUID, err)
	}

	applications, err := model.Query[models.Application]().WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of server %q: %w", server.UUID, err)
	}

	resources := []map[string]any{}
	for _, application := range applications {
		if !x04bApplicationOnDestinations(application, standaloneIDs, swarmIDs) {
			continue
		}
		resources = append(resources, x04bResourceRow(&application, application.Status, application.CreatedAt, application.UpdatedAt))
	}

	databases, err := x04bDatabasesOnDestinations(ctx, server.TeamID, models.StandaloneDockerMorphName, standaloneIDs, models.SwarmDockerMorphName, swarmIDs)
	if err != nil {
		return nil, err
	}
	resources = append(resources, databases...)

	services, err := model.Query[models.Service]().WhereEq("server_id", server.ID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of server %q: %w", server.UUID, err)
	}
	for index := range services {
		service := &services[index]
		resources = append(resources, x04bResourceRow(service, x04bStatusText(x04bServiceStatus(ctx, *service)), service.CreatedAt, service.UpdatedAt))
	}

	return resources, nil
}

func x04bResourceRow(resource models.Resource, status string, createdAt, updatedAt *time.Time) map[string]any {
	return map[string]any{
		"uuid": resource.ResourceUUID(), "name": resource.ResourceName(),
		"type": resource.Type(), "status": status,
		"created_at": createdAt, "updated_at": updatedAt,
	}
}

// x04bDatabasesOnDestinations lists standalone databases whose destination is
// one of the given destinations.
func x04bDatabasesOnDestinations(ctx context.Context, teamID int64, standaloneType string, standaloneIDs []int64, swarmType string, swarmIDs []int64) ([]map[string]any, error) {
	rows, err := x04DatabaseRows(ctx, teamID)
	if err != nil {
		return nil, err
	}
	result := []map[string]any{}
	for _, row := range rows {
		if !x04bDestinationMatches(row.DestinationType, row.DestinationID, standaloneType, standaloneIDs, swarmType, swarmIDs) {
			continue
		}
		createdAt, updatedAt := x04bResourceTimes(row.Resource)
		result = append(result, x04bResourceRow(row.Resource, row.Resource.ResourceStatus(), createdAt, updatedAt))
	}

	return result, nil
}

func x04bDestinationMatches(destinationType string, destinationID int64, standaloneType string, standaloneIDs []int64, swarmType string, swarmIDs []int64) bool {
	if destinationType == standaloneType {
		return x04bContainsID(standaloneIDs, destinationID)
	}
	if destinationType == swarmType {
		return x04bContainsID(swarmIDs, destinationID)
	}

	return false
}

// x04bGetServiceApplication answers get_service_application.
func x04bGetServiceApplication(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	serviceUUID, err := x04bStringArg(args, "service_uuid")
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	app, service, err := x04bServiceChildApplication(ctx, teamID, serviceUUID, uuid)
	if err != nil {
		return nil, err
	}

	return &mcp.Result{
		Data: map[string]any{
			"uuid": app.UUID, "service_uuid": service.UUID,
			"name": app.Name, "human_name": app.HumanName, "description": app.Description,
			"status": app.Status, "fqdn": app.FQDN, "ports": app.Ports, "exposes": app.Exposes,
			"image": app.Image, "exclude_from_status": app.ExcludeFromStatus,
			"required_fqdn": app.RequiredFQDN, "is_log_drain_enabled": app.IsLogDrainEnabled,
			"is_include_timestamps": app.IsIncludeTimestamps, "is_gzip_enabled": app.IsGzipEnabled,
			"is_stripprefix_enabled": app.IsStripprefixEnabled,
			"last_online_at":         app.LastOnlineAt, "created_at": app.CreatedAt, "updated_at": app.UpdatedAt,
		},
		Actions: []mcp.Action{{Tool: "get_logs", Args: map[string]any{"resource": "service_application", "uuid": uuid, "parent_uuid": serviceUUID}, Hint: "Container logs"}},
	}, nil
}

func x04bServiceChildApplication(ctx context.Context, teamID int64, serviceUUID, uuid string) (*models.ServiceApplication, *models.Service, error) {
	service, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereEq("uuid", serviceUUID).
		WhereNull("deleted_at").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil, fmt.Errorf("Service application [%s] not found.", uuid)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load service %q: %w", serviceUUID, err)
	}
	app, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", service.ID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil, fmt.Errorf("Service application [%s] not found.", uuid)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load service application %q: %w", uuid, err)
	}

	return &app, &service, nil
}

// x04bGetServiceDatabase answers get_service_database.
func x04bGetServiceDatabase(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	serviceUUID, err := x04bStringArg(args, "service_uuid")
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	database, service, err := x04bServiceChildDatabase(ctx, teamID, serviceUUID, uuid)
	if err != nil {
		return nil, err
	}

	return &mcp.Result{
		Data: map[string]any{
			"uuid": database.UUID, "service_uuid": service.UUID,
			"name": database.Name, "human_name": database.HumanName, "description": database.Description,
			"status": database.Status, "fqdn": nil, "ports": database.Ports, "exposes": database.Exposes,
			"image": database.Image, "exclude_from_status": database.ExcludeFromStatus,
			"public_port": database.PublicPort, "is_public": database.IsPublic,
			"is_log_drain_enabled":  database.IsLogDrainEnabled,
			"is_include_timestamps": database.IsIncludeTimestamps, "is_gzip_enabled": database.IsGzipEnabled,
			"is_stripprefix_enabled": database.IsStripprefixEnabled, "custom_type": database.CustomType,
			"last_online_at": database.LastOnlineAt, "created_at": database.CreatedAt, "updated_at": database.UpdatedAt,
		},
		Actions: []mcp.Action{{Tool: "get_logs", Args: map[string]any{"resource": "service_database", "uuid": uuid, "parent_uuid": serviceUUID}, Hint: "Container logs"}},
	}, nil
}

func x04bServiceChildDatabase(ctx context.Context, teamID int64, serviceUUID, uuid string) (*models.ServiceDatabase, *models.Service, error) {
	service, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereEq("uuid", serviceUUID).
		WhereNull("deleted_at").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil, fmt.Errorf("Service database [%s] not found.", uuid)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load service %q: %w", serviceUUID, err)
	}
	database, err := model.Query[models.ServiceDatabase]().
		WhereEq("service_id", service.ID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil, fmt.Errorf("Service database [%s] not found.", uuid)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load service database %q: %w", uuid, err)
	}

	return &database, &service, nil
}

// x04bListApplicationPreviews answers list_application_previews.
func x04bListApplicationPreviews(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	application, err := x04bTeamApplication(ctx, teamID, uuid)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	previews, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		OrderByDesc("pull_request_id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the previews of application %q: %w", uuid, err)
	}

	total := len(previews)
	rows := make([]map[string]any, 0, paged.PerPage)
	for _, preview := range previews[x04PageStart(paged, total):x04PageEnd(paged, total)] {
		rows = append(rows, map[string]any{
			"uuid": preview.UUID, "pull_request_id": preview.PullRequestID,
			"pull_request_html_url": preview.PullRequestHtmlURL, "fqdn": preview.FQDN,
			"status": preview.Status, "git_type": preview.GitType,
			"docker_registry_image_tag": preview.DockerRegistryImageTag,
			"last_online_at":            preview.LastOnlineAt,
			"created_at":                preview.CreatedAt, "updated_at": preview.UpdatedAt,
		})
	}

	return &mcp.Result{
		Data: map[string]any{"application_uuid": uuid, "previews": rows},
		Actions: []mcp.Action{
			{Tool: "get_application", Args: map[string]any{"uuid": uuid}, Hint: "Parent application"},
			{Tool: "list_deployments", Args: map[string]any{"application_uuid": uuid}, Hint: "Deployments (includes PR deploys)"},
		},
		Pagination: paged.Meta("list_application_previews", total, map[string]any{"uuid": uuid}),
	}, nil
}

// x04bListBackupExecutions answers list_backup_executions.
func x04bListBackupExecutions(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	databaseUUID, err := x04bStringArg(args, "database_uuid")
	if err != nil {
		return nil, err
	}
	backupUUID, err := x04bStringArg(args, "scheduled_backup_uuid")
	if err != nil {
		return nil, err
	}
	database, found, err := x04DatabaseByUUID(ctx, databaseUUID, teamID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("Database [%s] not found.", databaseUUID)
	}
	backup, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", backupUUID).
		WhereEq("database_id", database.ResourceKey()).
		WhereEq("database_type", database.MorphName()).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Backup schedule [%s] not found.", backupUUID)
	}
	if err != nil {
		return nil, fmt.Errorf("load backup schedule %q: %w", backupUUID, err)
	}

	paged, err := args.Page()
	if err != nil {
		return nil, err
	}
	executions, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", backup.ID).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the executions of backup %q: %w", backupUUID, err)
	}

	includeMessage := x04bActorCanReadSensitive(ctx)
	total := len(executions)
	rows := make([]map[string]any, 0, paged.PerPage)
	for _, execution := range executions[x04PageStart(paged, total):x04PageEnd(paged, total)] {
		row := map[string]any{
			"uuid": execution.UUID, "status": execution.Status,
			"message_included": includeMessage, "size": execution.Size,
			"filename": execution.Filename, "created_at": execution.CreatedAt,
			"updated_at": execution.UpdatedAt,
		}
		if includeMessage && execution.Message != nil {
			row["message"] = scheduledjobs.Secrets{}.Redact(*execution.Message)
		}
		rows = append(rows, row)
	}

	return &mcp.Result{
		Data: map[string]any{
			"database_uuid": databaseUUID, "scheduled_backup_uuid": backupUUID,
			"message_included": includeMessage, "executions": rows,
		},
		Pagination: paged.Meta("list_backup_executions", total, map[string]any{
			"database_uuid": databaseUUID, "scheduled_backup_uuid": backupUUID,
		}),
	}, nil
}

// x04bListDatabaseBackups answers list_database_backups.
func x04bListDatabaseBackups(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	database, found, err := x04DatabaseByUUID(ctx, uuid, teamID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("Database [%s] not found.", uuid)
	}

	backups, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("team_id", teamID).
		WhereEq("database_id", database.ResourceKey()).
		WhereEq("database_type", database.MorphName()).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the backups of database %q: %w", uuid, err)
	}

	rows := make([]map[string]any, 0, len(backups))
	for _, backup := range backups {
		s3UUID := any(nil)
		if backup.S3StorageID != nil {
			storage, err := model.Query[models.S3Storage]().WhereEq("id", *backup.S3StorageID).First(ctx)
			if err == nil {
				s3UUID = storage.UUID
			}
		}
		storages, err := db.Table("scheduled_database_backup_s3_storage").
			WhereEq("scheduled_database_backup_id", backup.ID).
			Pluck[int64](ctx, "s3_storage_id")
		if err != nil {
			return nil, fmt.Errorf("list the storages of backup %q: %w", backup.UUID, err)
		}
		s3UUIDs := []string{}
		if len(storages) > 0 {
			s3Storages, err := model.Query[models.S3Storage]().WhereIn("id", storages).Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("load the storages of backup %q: %w", backup.UUID, err)
			}
			for _, storage := range s3Storages {
				s3UUIDs = append(s3UUIDs, storage.UUID)
			}
		}

		rows = append(rows, map[string]any{
			"uuid": backup.UUID, "enabled": backup.Enabled, "frequency": backup.Frequency,
			"database_backup_retention_amount_locally": backup.DatabaseBackupRetentionAmountLocally,
			"save_s3": backup.SaveS3, "s3_storage_uuid": s3UUID,
			"s3_storage_uuids": s3UUIDs,
			"created_at":       backup.CreatedAt, "updated_at": backup.UpdatedAt,
		})
	}

	return &mcp.Result{Data: map[string]any{"database_uuid": uuid, "backups": rows}}, nil
}

// x04bListGithubApps answers list_github_apps.
func x04bListGithubApps(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	apps, err := model.Query[models.GithubApp]().
		WhereGroup(func(query *model.Builder[models.GithubApp]) *model.Builder[models.GithubApp] {
			return query.WhereEq("team_id", teamID).OrWhereEq("is_system_wide", true)
		}).
		OrderBy("name").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the GitHub apps of team %d: %w", teamID, err)
	}

	total := len(apps)
	rows := make([]map[string]any, 0, paged.PerPage)
	for _, app := range apps[x04PageStart(paged, total):x04PageEnd(paged, total)] {
		rows = append(rows, map[string]any{
			"uuid": app.UUID, "name": app.Name, "organization": app.Organization,
			"api_url": app.APIURL, "html_url": app.HTMLURL,
			"is_system_wide": app.IsSystemWide, "is_public": app.IsPublic, "type": "github",
		})
	}

	return &mcp.Result{Data: rows, Pagination: paged.Meta("list_github_apps", total, nil)}, nil
}

// x04bListGithubRepositories answers list_github_repositories.
func x04bListGithubRepositories(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	appUUID, err := x04bStringArg(args, "github_app_uuid")
	if err != nil {
		return nil, err
	}

	app, err := x04bGithubApp(ctx, teamID, appUUID)
	if err != nil {
		return nil, err
	}
	if app.IsPublic || app.AppID == nil || app.InstallationID == nil || app.PrivateKeyID == nil {
		return nil, fmt.Errorf("This GitHub source is public or missing app installation credentials. list_github_repositories requires a configured GitHub App with installation access. Use list_github_apps to pick a non-public app, or list_github_branches with owner/repo for public repositories.")
	}

	repositories, err := x04bGithubRepositories(ctx, app)
	if err != nil {
		return nil, err
	}

	return &mcp.Result{Data: map[string]any{"github_app_uuid": appUUID, "repositories": repositories}}, nil
}

// x04bListGithubBranches answers list_github_branches.
func x04bListGithubBranches(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	appUUID, err := x04bStringArg(args, "github_app_uuid")
	if err != nil {
		return nil, err
	}
	owner, err := x04bStringArg(args, "owner")
	if err != nil {
		return nil, err
	}
	repo, err := x04bStringArg(args, "repo")
	if err != nil {
		return nil, err
	}
	if !x04bGithubSegment(owner) {
		return nil, fmt.Errorf("owner must be a valid GitHub login or organization name.")
	}
	if !x04bGithubSegment(repo) {
		return nil, fmt.Errorf("repo must be a valid GitHub repository name.")
	}

	app, err := x04bGithubApp(ctx, teamID, appUUID)
	if err != nil {
		return nil, err
	}
	if !app.IsPublic && (app.AppID == nil || app.InstallationID == nil || app.PrivateKeyID == nil) {
		return nil, fmt.Errorf("This GitHub app is not public and is missing installation credentials. Configure the app, or use a public GitHub source.")
	}

	branches, err := x04bGithubBranches(ctx, app, owner, repo)
	if err != nil {
		return nil, err
	}

	return &mcp.Result{Data: map[string]any{
		"github_app_uuid": appUUID, "owner": owner, "repo": repo, "branches": branches,
	}}, nil
}

// x04bListResourceTags answers list_resource_tags.
func x04bListResourceTags(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	resourceType, err := x04bResourceTypeArg(args)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	resource, err := x04TeamResource(ctx, teamID, resourceType, uuid)
	if err != nil {
		return nil, err
	}

	tagIDs, err := db.Table("tags").
		Join("taggables", "tags.id", "=", "taggables.tag_id").
		WhereEq("taggables.taggable_id", resource.ResourceKey()).
		WhereEq("taggables.taggable_type", resource.MorphName()).
		WhereEq("tags.team_id", teamID).
		Pluck[int64](ctx, "tags.id")
	if err != nil {
		return nil, fmt.Errorf("list the tags of %s %q: %w", resourceType, uuid, err)
	}
	tags, err := model.Query[models.Tag]().WhereIn("id", tagIDs).OrderBy("name").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the tags of %s %q: %w", resourceType, uuid, err)
	}

	return &mcp.Result{Data: map[string]any{
		"resource": resourceType, "uuid": uuid, "tags": x04bTagRows(tags),
	}}, nil
}

func x04bTagRows(tags []models.Tag) []map[string]any {
	rows := make([]map[string]any, 0, len(tags))
	for _, tag := range tags {
		rows = append(rows, map[string]any{"uuid": tag.UUID, "name": tag.Name})
	}

	return rows
}

func x04bResourceTypeArg(args mcp.Args) (string, error) {
	resourceType, ok, _ := args.String("resource")
	if !ok || (resourceType != "application" && resourceType != "database" && resourceType != "service") {
		return "", fmt.Errorf("resource must be one of: application, database, service.")
	}

	return resourceType, nil
}

// x04bListResources answers list_resources.
func x04bListResources(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	typeFilter, hasType, err := x04bOptionalString(args, "type")
	if err != nil {
		return nil, err
	}
	if hasType && typeFilter != "application" && typeFilter != "service" && typeFilter != "database" {
		return nil, fmt.Errorf("type must be one of: application, service, database.")
	}
	projectUUID, hasProject, err := x04bOptionalString(args, "project_uuid")
	if err != nil {
		return nil, err
	}
	tagName, hasTag, err := x04bOptionalString(args, "tag")
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	rows := []map[string]any{}
	if !hasType || typeFilter == "application" {
		applications, err := models.ApplicationsOwnedByTeam(teamID).With("environment.project").Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
		}
		for _, application := range applications {
			project := x04ProjectOfEnvironment(application.Environment)
			if project == nil || (hasProject && project.UUID != projectUUID) {
				continue
			}
			if hasTag && !x04bHasTag(ctx, models.ApplicationMorphName, application.ID, tagName) {
				continue
			}
			rows = append(rows, map[string]any{
				"uuid": application.UUID, "name": application.Name, "type": "application",
				"status": application.Status, "project_uuid": project.UUID, "project_name": project.Name,
			})
		}
	}
	if !hasType || typeFilter == "service" {
		services, err := models.ServicesOfTeam(teamID)(model.Query[models.Service]()).With("environment.project").Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the services of team %d: %w", teamID, err)
		}
		for index := range services {
			service := &services[index]
			project := x04ProjectOfEnvironment(service.Environment)
			if project == nil || (hasProject && project.UUID != projectUUID) {
				continue
			}
			if hasTag && !x04bHasTag(ctx, models.ServiceMorphName, service.ID, tagName) {
				continue
			}
			rows = append(rows, map[string]any{
				"uuid": service.UUID, "name": service.Name, "type": "service",
				"status": x04bServiceStatus(ctx, *service), "project_uuid": project.UUID, "project_name": project.Name,
			})
		}
	}
	if !hasType || typeFilter == "database" {
		databases, err := x04DatabaseRows(ctx, teamID)
		if err != nil {
			return nil, err
		}
		for _, database := range databases {
			project := database.Project
			if project == nil || (hasProject && project.UUID != projectUUID) {
				continue
			}
			resource := database.Resource
			if hasTag && !x04bHasTag(ctx, resource.MorphName(), resource.ResourceKey(), tagName) {
				continue
			}
			rows = append(rows, map[string]any{
				"uuid": resource.ResourceUUID(), "name": resource.ResourceName(), "type": resource.Type(),
				"status": resource.ResourceStatus(), "project_uuid": project.UUID, "project_name": project.Name,
			})
		}
	}

	sort.SliceStable(rows, func(i, j int) bool {
		return strings.ToLower(rows[i]["name"].(string)) < strings.ToLower(rows[j]["name"].(string))
	})

	total := len(rows)
	page := rows[x04PageStart(paged, total):x04PageEnd(paged, total)]

	return &mcp.Result{
		Data: page,
		Pagination: paged.Meta("list_resources", total, mcp.Filter(map[string]any{
			"type": typeFilter, "project_uuid": projectUUID, "tag": tagName,
		})),
	}, nil
}

// x04bHasTag reports whether a resource has the team tag.
func x04bHasTag(ctx context.Context, morphName string, id int64, name string) bool {
	count, err := db.Table("taggables").
		Join("tags", "tags.id", "=", "taggables.tag_id").
		WhereEq("taggables.taggable_id", id).
		WhereEq("taggables.taggable_type", morphName).
		WhereEq("tags.name", name).
		Count(ctx)

	return err == nil && count > 0
}

// x04bListScheduledTasks answers list_scheduled_tasks.
func x04bListScheduledTasks(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	resourceType, ok, _ := args.String("resource")
	if !ok || (resourceType != "application" && resourceType != "service") {
		return nil, fmt.Errorf("resource must be one of: application, service.")
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	resource, err := x04TeamResource(ctx, teamID, resourceType, uuid)
	if err != nil {
		return nil, err
	}

	includeCommand := x04bActorCanReadSensitive(ctx)
	query := model.Query[models.ScheduledTask]().WhereEq("team_id", teamID)
	if resourceType == "application" {
		query = query.WhereEq("application_id", resource.ResourceKey())
	} else {
		query = query.WhereEq("service_id", resource.ResourceKey())
	}
	tasks, err := query.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the scheduled tasks of %s %q: %w", resourceType, uuid, err)
	}

	rows := make([]map[string]any, 0, len(tasks))
	for _, task := range tasks {
		row := map[string]any{
			"uuid": task.UUID, "name": task.Name, "enabled": task.Enabled,
			"frequency": task.Frequency, "container": task.Container, "timeout": task.Timeout,
			"use_shell": task.UseShell, "command_included": includeCommand,
		}
		if includeCommand {
			row["command"] = task.Command
		}
		scrubbed, _ := mcp.ScrubSensitive(row).(map[string]any)
		rows = append(rows, scrubbed)
	}

	return &mcp.Result{Data: map[string]any{
		"resource": resourceType, "uuid": uuid, "tasks": rows, "command_included": includeCommand,
	}}, nil
}

// x04bListScheduledTaskExecutions answers list_scheduled_task_executions.
func x04bListScheduledTaskExecutions(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	resourceType, ok, _ := args.String("resource")
	if !ok || (resourceType != "application" && resourceType != "service") {
		return nil, fmt.Errorf("resource must be one of: application, service.")
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	taskUUID, err := x04bStringArg(args, "task_uuid")
	if err != nil {
		return nil, err
	}
	resource, err := x04TeamResource(ctx, teamID, resourceType, uuid)
	if err != nil {
		return nil, err
	}

	query := model.Query[models.ScheduledTask]().WhereEq("team_id", teamID).WhereEq("uuid", taskUUID)
	if resourceType == "application" {
		query = query.WhereEq("application_id", resource.ResourceKey())
	} else {
		query = query.WhereEq("service_id", resource.ResourceKey())
	}
	task, err := query.First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Scheduled task [%s] not found.", taskUUID)
	}
	if err != nil {
		return nil, fmt.Errorf("load scheduled task %q: %w", taskUUID, err)
	}

	paged, err := args.Page()
	if err != nil {
		return nil, err
	}
	executions, err := model.Query[models.ScheduledTaskExecution]().
		WhereEq("scheduled_task_id", task.ID).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the executions of task %q: %w", taskUUID, err)
	}

	includeMessage := x04bActorCanReadSensitive(ctx)
	total := len(executions)
	rows := make([]map[string]any, 0, paged.PerPage)
	for _, execution := range executions[x04PageStart(paged, total):x04PageEnd(paged, total)] {
		row := map[string]any{
			"uuid": execution.UUID, "status": execution.Status,
			"message_included": includeMessage,
			"created_at":       execution.CreatedAt, "updated_at": execution.UpdatedAt,
		}
		if includeMessage && execution.Message != nil {
			row["message"] = scheduledjobs.Secrets{}.Redact(*execution.Message)
		}
		scrubbed, _ := mcp.ScrubSensitive(row).(map[string]any)
		rows = append(rows, scrubbed)
	}

	return &mcp.Result{
		Data: map[string]any{
			"resource": resourceType, "uuid": uuid, "task_uuid": taskUUID,
			"message_included": includeMessage, "executions": rows,
		},
		Pagination: paged.Meta("list_scheduled_task_executions", total, map[string]any{
			"resource": resourceType, "uuid": uuid, "task_uuid": taskUUID,
		}),
	}, nil
}

// x04bListServiceApplications answers list_service_applications.
func x04bListServiceApplications(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	service, err := x04bTeamService(ctx, teamID, uuid)
	if err != nil {
		return nil, err
	}

	applications, err := model.Query[models.ServiceApplication]().WhereEq("service_id", service.ID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of service %q: %w", uuid, err)
	}

	rows := make([]map[string]any, 0, len(applications))
	for _, application := range applications {
		rows = append(rows, map[string]any{
			"uuid": application.UUID, "name": application.Name, "human_name": application.HumanName,
			"status": application.Status, "fqdn": application.FQDN, "image": application.Image,
		})
	}

	return &mcp.Result{Data: map[string]any{"service_uuid": uuid, "applications": rows}}, nil
}

// x04bListServiceDatabases answers list_service_databases.
func x04bListServiceDatabases(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	service, err := x04bTeamService(ctx, teamID, uuid)
	if err != nil {
		return nil, err
	}

	databases, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", service.ID).WhereNull("deleted_at").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the databases of service %q: %w", uuid, err)
	}

	rows := make([]map[string]any, 0, len(databases))
	for _, database := range databases {
		rows = append(rows, map[string]any{
			"uuid": database.UUID, "name": database.Name, "human_name": database.HumanName,
			"status": database.Status, "image": database.Image,
		})
	}

	return &mcp.Result{Data: map[string]any{"service_uuid": uuid, "databases": rows}}, nil
}

// x04bListStorages answers list_storages.
func x04bListStorages(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	resourceType, err := x04bResourceTypeArg(args)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	resource, err := x04TeamResource(ctx, teamID, resourceType, uuid)
	if err != nil {
		return nil, err
	}

	persistent, err := x04bPersistentStorages(ctx, resource.MorphName(), resource.ResourceKey())
	if err != nil {
		return nil, err
	}
	files, err := x04bFileStorages(ctx, resource.MorphName(), resource.ResourceKey())
	if err != nil {
		return nil, err
	}

	if resourceType == "service" {
		service, ok := resource.(*models.Service)
		if ok {
			applications, err := model.Query[models.ServiceApplication]().WhereEq("service_id", service.ID).WhereNull("deleted_at").Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("list the applications of service %q: %w", uuid, err)
			}
			for _, application := range applications {
				rows, err := x04bPersistentStorages(ctx, application.MorphName(), application.ID)
				if err != nil {
					return nil, err
				}
				for _, row := range rows {
					row["owner"] = "service_application:" + application.UUID
					persistent = append(persistent, row)
				}
			}
			databases, err := model.Query[models.ServiceDatabase]().WhereEq("service_id", service.ID).WhereNull("deleted_at").Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("list the databases of service %q: %w", uuid, err)
			}
			for _, database := range databases {
				rows, err := x04bPersistentStorages(ctx, database.MorphName(), database.ID)
				if err != nil {
					return nil, err
				}
				for _, row := range rows {
					row["owner"] = "service_database:" + database.UUID
					persistent = append(persistent, row)
				}
			}
		}
	}

	return &mcp.Result{Data: map[string]any{
		"resource": resourceType, "uuid": uuid,
		"persistent_storages": persistent, "file_storages": files,
	}}, nil
}

func x04bPersistentStorages(ctx context.Context, morphName string, id int64) ([]map[string]any, error) {
	volumes, err := model.Query[models.LocalPersistentVolume]().WhereEq("resource_type", morphName).WhereEq("resource_id", id).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the persistent storages of %s %d: %w", morphName, id, err)
	}

	rows := make([]map[string]any, 0, len(volumes))
	for _, volume := range volumes {
		row := map[string]any{
			"uuid": volume.UUID, "name": volume.Name, "mount_path": volume.MountPath,
			"host_path": volume.HostPath, "is_directory": nil,
		}
		scrubbed, _ := mcp.ScrubSensitive(row).(map[string]any)
		rows = append(rows, scrubbed)
	}

	return rows, nil
}

func x04bFileStorages(ctx context.Context, morphName string, id int64) ([]map[string]any, error) {
	volumes, err := model.Query[models.LocalFileVolume]().WhereEq("resource_type", morphName).WhereEq("resource_id", id).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the file storages of %s %d: %w", morphName, id, err)
	}

	rows := make([]map[string]any, 0, len(volumes))
	for _, volume := range volumes {
		row := map[string]any{
			"uuid": volume.UUID, "name": nil, "mount_path": volume.MountPath,
			"is_directory": volume.IsDirectory,
		}
		scrubbed, _ := mcp.ScrubSensitive(row).(map[string]any)
		rows = append(rows, scrubbed)
	}

	return rows, nil
}

// x04bListServiceTemplates answers list_service_templates.
func x04bListServiceTemplates(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	if _, err := x04TeamID(ctx); err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}
	search, _, _ := args.String("search")
	search = strings.ToLower(strings.TrimSpace(search))

	bundle, err := x04bServiceTemplateBundle(ctx)
	if err != nil {
		return nil, err
	}
	types := make([]string, 0, len(bundle))
	for name := range bundle {
		types = append(types, name)
	}
	sort.Strings(types)

	rows := make([]map[string]any, 0, len(types))
	for _, name := range types {
		template := bundle[name]
		row := map[string]any{
			"type": name, "slogan": template.Slogan, "category": template.Category,
			"tags": template.Tags, "documentation": template.Documentation, "port": x04bPortValue(template.Port),
		}
		if search != "" {
			haystack := strings.ToLower(name + " " + x04bStringValue(row["slogan"]) + " " +
				x04bStringValue(row["category"]) + " " + strings.Join(template.Tags, " "))
			if !strings.Contains(haystack, search) {
				continue
			}
		}
		rows = append(rows, row)
	}

	total := len(rows)
	page := rows[x04PageStart(paged, total):x04PageEnd(paged, total)]

	return &mcp.Result{
		Data: page,
		Pagination: paged.Meta("list_service_templates", total, mcp.Filter(map[string]any{
			"search": x04bOptionalSearch(search),
		})),
	}, nil
}

func x04bStringValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case *string:
		if typed == nil {
			return ""
		}

		return *typed
	default:
		return fmt.Sprint(typed)
	}
}

// x04bListUnhealthyResources answers list_unhealthy_resources.
func x04bListUnhealthyResources(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	actor, _ := mcp.ActorFrom(ctx)
	sampleOnly := args.Bool("sample_only")
	samplePerType, err := args.Int("sample_per_type", 5)
	if err != nil {
		return nil, err
	}
	if samplePerType < 1 {
		samplePerType = 1
	}
	if samplePerType > 20 {
		samplePerType = 20
	}
	if _, present := args.Lookup("per_page"); !present {
		args["per_page"] = 20
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	unhealthyServers, err := x04bUnhealthyServers(ctx, teamID, actor.WholeTeam)
	if err != nil {
		return nil, err
	}
	unhealthyApplications, err := x04bUnhealthyApplications(ctx, teamID)
	if err != nil {
		return nil, err
	}
	unhealthyServices, err := x04bUnhealthyServices(ctx, teamID)
	if err != nil {
		return nil, err
	}
	unhealthyDatabases, err := x04bUnhealthyDatabases(ctx, teamID)
	if err != nil {
		return nil, err
	}

	summary := map[string]any{
		"total":        len(unhealthyServers) + len(unhealthyApplications) + len(unhealthyServices) + len(unhealthyDatabases),
		"servers":      len(unhealthyServers),
		"applications": len(unhealthyApplications),
		"services":     len(unhealthyServices),
		"databases":    len(unhealthyDatabases),
	}

	if sampleOnly {
		return &mcp.Result{Data: map[string]any{
			"sample_only": true, "sample_per_type": samplePerType, "summary": summary,
			"samples": map[string]any{
				"servers":      x04bTake(unhealthyServers, samplePerType),
				"applications": x04bTake(unhealthyApplications, samplePerType),
				"services":     x04bTake(unhealthyServices, samplePerType),
				"databases":    x04bTake(unhealthyDatabases, samplePerType),
			},
			"next": map[string]any{
				"tool": "list_unhealthy_resources",
				"args": map[string]any{"sample_only": false, "page": 1, "per_page": 20},
				"hint": "Full paginated unhealthy list",
			},
		}}, nil
	}

	combined := make([]map[string]any, 0)
	combined = append(combined, unhealthyApplications...)
	combined = append(combined, unhealthyServers...)
	combined = append(combined, unhealthyServices...)
	combined = append(combined, unhealthyDatabases...)

	total := len(combined)
	return &mcp.Result{
		Data: map[string]any{
			"unhealthy": combined[x04PageStart(paged, total):x04PageEnd(paged, total)],
			"summary":   summary,
		},
		Pagination: paged.Meta("list_unhealthy_resources", total, map[string]any{"sample_only": false}),
	}, nil
}

func x04bTake(rows []map[string]any, limit int) []map[string]any {
	if len(rows) > limit {
		return rows[:limit]
	}

	return rows
}

func x04bUnhealthyServers(ctx context.Context, teamID int64, wholeTeam bool) ([]map[string]any, error) {
	if !wholeTeam {
		return []map[string]any{}, nil
	}
	servers, err := model.Query[models.Server]().WhereEq("team_id", teamID).With("settings").OrderBy("name").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the servers of team %d: %w", teamID, err)
	}
	rows := []map[string]any{}
	for _, server := range servers {
		reachable := server.Settings != nil && server.Settings.IsReachable
		usable := server.Settings != nil && server.Settings.IsUsable
		if reachable && usable {
			continue
		}
		status := "unreachable"
		reason := "server_unreachable"
		if reachable {
			status = "unreachable_or_unusable"
			reason = "server_not_usable"
		}
		rows = append(rows, map[string]any{
			"type": "server", "uuid": server.UUID, "name": server.Name, "status": status,
			"is_reachable": reachable, "is_usable": usable, "reason": reason,
		})
	}

	return rows, nil
}

func x04bUnhealthyApplications(ctx context.Context, teamID int64) ([]map[string]any, error) {
	applications, err := models.ApplicationsOwnedByTeam(teamID).With("environment.project").OrderBy("name").OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}
	rows := []map[string]any{}
	for _, application := range applications {
		if x04bLooksHealthy(application.Status) {
			continue
		}
		project := x04ProjectOfEnvironment(application.Environment)
		rows = append(rows, map[string]any{
			"type": "application", "uuid": application.UUID, "name": application.Name,
			"status": application.Status, "project_uuid": x04bProjectValue(project, true),
			"project_name": x04bProjectValue(project, false), "reason": "status_not_running",
		})
	}

	return rows, nil
}

func x04bProjectValue(project *models.Project, uuid bool) any {
	if project == nil {
		return nil
	}
	if uuid {
		return project.UUID
	}

	return project.Name
}

func x04bUnhealthyServices(ctx context.Context, teamID int64) ([]map[string]any, error) {
	services, err := models.ServicesOfTeam(teamID)(model.Query[models.Service]()).With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of team %d: %w", teamID, err)
	}
	rows := []map[string]any{}
	for index := range services {
		service := &services[index]
		status := x04bServiceStatus(ctx, *service)
		if text, ok := status.(string); ok && x04bLooksHealthy(text) {
			continue
		}
		project := x04ProjectOfEnvironment(service.Environment)
		rows = append(rows, map[string]any{
			"type": "service", "uuid": service.UUID, "name": service.Name,
			"status": status, "project_uuid": x04bProjectValue(project, true),
			"project_name": x04bProjectValue(project, false), "reason": "status_not_running",
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return strings.ToLower(rows[i]["name"].(string)) < strings.ToLower(rows[j]["name"].(string))
	})

	return rows, nil
}

func x04bUnhealthyDatabases(ctx context.Context, teamID int64) ([]map[string]any, error) {
	databases, err := x04DatabaseRows(ctx, teamID)
	if err != nil {
		return nil, err
	}
	rows := []map[string]any{}
	for _, database := range databases {
		resource := database.Resource
		if x04bLooksHealthy(resource.ResourceStatus()) {
			continue
		}
		project := database.Project
		rows = append(rows, map[string]any{
			"type": resource.Type(), "resource_kind": "database",
			"uuid": resource.ResourceUUID(), "name": resource.ResourceName(),
			"status": resource.ResourceStatus(), "project_uuid": x04bProjectValue(project, true),
			"project_name": x04bProjectValue(project, false), "reason": "status_not_running",
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i]["type"] != rows[j]["type"] {
			return rows[i]["type"].(string) < rows[j]["type"].(string)
		}

		return strings.ToLower(rows[i]["name"].(string)) < strings.ToLower(rows[j]["name"].(string))
	})

	return rows, nil
}

// x04bLooksHealthy is McpStatusFilters::looksHealthy.
func x04bLooksHealthy(status string) bool {
	trimmed := strings.TrimSpace(status)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, marker := range []string{"unhealthy", "degraded", "exited", "restarting"} {
		if strings.Contains(lower, marker) {
			return false
		}
	}

	return strings.HasPrefix(lower, "running")
}

// x04bTeamApplication loads one application of a team.
func x04bTeamApplication(ctx context.Context, teamID int64, uuid string) (*models.Application, error) {
	application, err := model.Query[models.Application]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Application [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load application %q: %w", uuid, err)
	}

	return &application, nil
}

// x04bTeamService loads one service of a team.
func x04bTeamService(ctx context.Context, teamID int64, uuid string) (*models.Service, error) {
	service, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Service [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load service %q: %w", uuid, err)
	}

	return &service, nil
}

// x04bGithubSegment validates an owner or repository name of a GitHub path.
func x04bGithubSegment(value string) bool {
	if value == "" {
		return false
	}
	for index, character := range value {
		valid := (character >= 'a' && character <= 'z') ||
			(character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') ||
			character == '_' || character == '.' || character == '-'
		if !valid || (index == 0 && character == '.') {
			return false
		}
	}

	return true
}

// x04bProperties builds a schema of the pagination properties plus extra, with
// the given required names.
func x04bProperties(extra map[string]any, required ...string) map[string]any {
	properties := x04PaginationProperties()
	for name, value := range extra {
		properties[name] = value
	}

	return x04Schema(properties, required...)
}

// x04bOptionalSearch returns nil for an empty search, so the pagination next
// call keeps only the filters the caller sent.
func x04bOptionalSearch(search string) any {
	if search == "" {
		return nil
	}

	return search
}

// x04bResourceTimes returns the timestamps of a standalone database, which the
// resource interface does not expose.
func x04bResourceTimes(resource models.Resource) (*time.Time, *time.Time) {
	switch database := resource.(type) {
	case *models.StandalonePostgresql:
		return database.CreatedAt, database.UpdatedAt
	case *models.StandaloneMysql:
		return database.CreatedAt, database.UpdatedAt
	case *models.StandaloneMariadb:
		return database.CreatedAt, database.UpdatedAt
	case *models.StandaloneMongodb:
		return database.CreatedAt, database.UpdatedAt
	case *models.StandaloneRedis:
		return database.CreatedAt, database.UpdatedAt
	case *models.StandaloneKeydb:
		return database.CreatedAt, database.UpdatedAt
	case *models.StandaloneDragonfly:
		return database.CreatedAt, database.UpdatedAt
	case *models.StandaloneClickhouse:
		return database.CreatedAt, database.UpdatedAt
	case *models.StandaloneSqlite:
		return database.CreatedAt, database.UpdatedAt
	}

	return nil, nil
}

// x04bStatusText reads a status value as a string.
func x04bStatusText(value any) string {
	text, _ := value.(string)

	return text
}
