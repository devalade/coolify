package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/mcp"
	"app/models"
)

// x04ListApplications answers list_applications: the applications of the team,
// with the project and environment of each one.
func x04ListApplications(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	tag, hasTag, tagOK := args.String("tag")
	if hasTag && !tagOK {
		return nil, fmt.Errorf("tag argument must be a non-empty string.")
	}
	projectUUID, hasProject, projectOK := args.String("project_uuid")
	if hasProject && !projectOK {
		return nil, fmt.Errorf("project_uuid must be a non-empty string.")
	}
	environmentUUID, hasEnvironment, environmentOK := args.String("environment_uuid")
	if hasEnvironment && !environmentOK {
		return nil, fmt.Errorf("environment_uuid must be a non-empty string.")
	}
	serverUUID, hasServer, serverOK := args.String("server_uuid")
	if hasServer && !serverOK {
		return nil, fmt.Errorf("server_uuid must be a non-empty string.")
	}
	status, hasStatus, statusOK := args.String("status")
	if hasStatus && !statusOK {
		return nil, fmt.Errorf("status must be a non-empty string.")
	}
	name, hasName, nameOK := args.String("name")
	if hasName && !nameOK {
		return nil, fmt.Errorf("name argument must be a non-empty string.")
	}

	query := models.ApplicationsOwnedByTeam(teamID).With("environment.project")
	empty := false

	if hasTag {
		applicationIDs, err := x04ApplicationIDsWithTag(ctx, tag)
		if err != nil {
			return nil, err
		}
		if len(applicationIDs) == 0 {
			empty = true
		}
		query = query.WhereIn("id", applicationIDs)
	}
	if hasProject && !empty {
		project, err := model.Query[models.Project]().WhereEq("team_id", teamID).WhereEq("uuid", projectUUID).First(ctx)
		if db.IsNotFound(err) {
			empty = true
		} else if err != nil {
			return nil, fmt.Errorf("load project %q: %w", projectUUID, err)
		} else {
			environments, err := models.EnvironmentsOfProject(project.ID).Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("list the environments of project %q: %w", projectUUID, err)
			}
			query = query.WhereIn("environment_id", x04EnvironmentIDs(environments))
		}
	}
	if hasEnvironment && !empty {
		environment, err := model.Query[models.Environment]().
			WhereRelationEq("project.team", "id", teamID).
			WhereEq("uuid", environmentUUID).
			First(ctx)
		if db.IsNotFound(err) {
			empty = true
		} else if err != nil {
			return nil, fmt.Errorf("load environment %q: %w", environmentUUID, err)
		} else {
			query = query.WhereEq("environment_id", environment.ID)
		}
	}
	if hasServer && !empty {
		destinations, found, err := x04ServerDestinations(ctx, teamID, serverUUID)
		if err != nil {
			return nil, err
		}
		if !found || (len(destinations.standalone) == 0 && len(destinations.swarm) == 0) {
			empty = true
		} else {
			query = query.WhereGroup(func(applications *model.Builder[models.Application]) *model.Builder[models.Application] {
				return applications.WhereGroup(func(inner *model.Builder[models.Application]) *model.Builder[models.Application] {
					return inner.WhereEq("destination_type", models.StandaloneDockerMorphName).WhereIn("destination_id", destinations.standalone)
				}).OrWhereGroup(func(inner *model.Builder[models.Application]) *model.Builder[models.Application] {
					return inner.WhereEq("destination_type", models.SwarmDockerMorphName).WhereIn("destination_id", destinations.swarm)
				})
			})
		}
	}
	if hasStatus && !empty {
		query = query.WhereLike("status", "%"+strings.ToLower(status)+"%", false)
	}
	if hasName && !empty {
		query = query.WhereLike("name", "%"+strings.ToLower(name)+"%", false)
	}

	if empty {
		return &mcp.Result{
			Data:       []any{},
			Pagination: paged.Meta("list_applications", 0, mcp.Filter(map[string]any{})),
		}, nil
	}

	applications, err := query.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}

	total := len(applications)
	summaries := make([]map[string]any, 0, paged.PerPage)
	for _, application := range applications[x04PageStart(paged, total):x04PageEnd(paged, total)] {
		summary := map[string]any{
			"uuid":           application.UUID,
			"name":           application.Name,
			"status":         application.Status,
			"fqdn":           application.FQDN,
			"git_repository": application.GitRepository,
		}
		if application.Environment != nil {
			summary["environment_name"] = application.Environment.Name
			summary["environment_uuid"] = application.Environment.UUID
			if application.Environment.Project != nil {
				summary["project_uuid"] = application.Environment.Project.UUID
				summary["project_name"] = application.Environment.Project.Name
			}
		}
		summaries = append(summaries, summary)
	}

	extra := mcp.Filter(map[string]any{
		"tag":              tag,
		"project_uuid":     projectUUID,
		"environment_uuid": environmentUUID,
		"server_uuid":      serverUUID,
		"status":           status,
		"name":             name,
	})

	return &mcp.Result{
		Data:       summaries,
		Pagination: paged.Meta("list_applications", total, extra),
	}, nil
}

// x04GetApplication answers get_application: one application, scrubbed of the
// answers and commands that only a read:sensitive token may see.
func x04GetApplication(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	query, cancel := x04SensitiveQuery(ctx, args)
	defer cancel()

	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	uuid, ok, _ := args.String("uuid")
	if !ok {
		return nil, fmt.Errorf("uuid argument is required.")
	}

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

	data, err := mcp.StructMap(application)
	if err != nil {
		return nil, fmt.Errorf("encode application %q: %w", uuid, err)
	}

	if query.sensitive {
		x04AddApplicationCommands(data, application)
	}

	return &mcp.Result{
		Data:    query.Scrub(data),
		Actions: x04ActionsForApplication(uuid, application.Status),
	}, nil
}

// x04AddApplicationCommands adds the fields that a read:sensitive token may
// see and that the model hides from a JSON response.
func x04AddApplicationCommands(data map[string]any, application models.Application) {
	commands := map[string]*string{
		"install_command":            application.InstallCommand,
		"build_command":              application.BuildCommand,
		"start_command":              application.StartCommand,
		"health_check_command":       application.HealthCheckCommand,
		"health_check_response_text": application.HealthCheckResponseText,
		"custom_docker_run_options":  application.CustomDockerRunOptions,
		"pre_deployment_command":     application.PreDeploymentCommand,
		"post_deployment_command":    application.PostDeploymentCommand,
		"custom_labels":              application.CustomLabels,
		"dockerfile":                 application.Dockerfile,
	}
	for name, value := range commands {
		if value != nil {
			data[name] = *value
		}
	}
}

// x04ApplicationSummary is the resource payload of one application.
func x04ApplicationSummary(ctx context.Context, teamID int64, uuid string) (map[string]any, error) {
	application, err := model.Query[models.Application]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		With("environment.project").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Application [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load application %q: %w", uuid, err)
	}

	summary := map[string]any{
		"uuid":           application.UUID,
		"name":           application.Name,
		"status":         application.Status,
		"fqdn":           application.FQDN,
		"git_repository": application.GitRepository,
		"git_branch":     application.GitBranch,
		"build_pack":     application.BuildPack,
	}
	if application.Environment != nil {
		summary["environment_uuid"] = application.Environment.UUID
		summary["environment_name"] = application.Environment.Name
		if application.Environment.Project != nil {
			summary["project_uuid"] = application.Environment.Project.UUID
			summary["project_name"] = application.Environment.Project.Name
		}
	}

	scrubbed, _ := mcp.ScrubSensitive(summary).(map[string]any)
	if scrubbed == nil {
		return map[string]any{}, nil
	}

	return scrubbed, nil
}

// x04ListDatabases answers list_databases: every standalone database of the
// team, with the project of each one.
func x04ListDatabases(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	projectUUID, hasProject, projectOK := args.String("project_uuid")
	if hasProject && !projectOK {
		return nil, fmt.Errorf("project_uuid must be a non-empty string.")
	}
	environmentUUID, hasEnvironment, environmentOK := args.String("environment_uuid")
	if hasEnvironment && !environmentOK {
		return nil, fmt.Errorf("environment_uuid must be a non-empty string.")
	}
	serverUUID, hasServer, serverOK := args.String("server_uuid")
	if hasServer && !serverOK {
		return nil, fmt.Errorf("server_uuid must be a non-empty string.")
	}
	status, hasStatus, statusOK := args.String("status")
	if hasStatus && !statusOK {
		return nil, fmt.Errorf("status must be a non-empty string.")
	}
	name, hasName, nameOK := args.String("name")
	if hasName && !nameOK {
		return nil, fmt.Errorf("name argument must be a non-empty string.")
	}

	rows, err := x04DatabaseRows(ctx, teamID)
	if err != nil {
		return nil, err
	}

	var destinations *x04DestinationSet
	destinationsFound := true
	if hasServer {
		destinations, destinationsFound, err = x04ServerDestinations(ctx, teamID, serverUUID)
		if err != nil {
			return nil, err
		}
		if !destinationsFound {
			return x04EmptyList("list_databases", paged), nil
		}
	}

	summaries := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if hasProject && (row.Project == nil || row.Project.UUID != projectUUID) {
			continue
		}
		if hasEnvironment && (row.Environment == nil || row.Environment.UUID != environmentUUID) {
			continue
		}
		if hasServer && !destinations.contains(row.DestinationType, row.DestinationID) {
			continue
		}
		if hasStatus && !strings.Contains(strings.ToLower(row.Resource.ResourceStatus()), strings.ToLower(status)) {
			continue
		}
		if hasName && !strings.Contains(strings.ToLower(row.Resource.ResourceName()), strings.ToLower(name)) {
			continue
		}

		summary := map[string]any{
			"uuid":   row.Resource.ResourceUUID(),
			"name":   row.Resource.ResourceName(),
			"status": row.Resource.ResourceStatus(),
			"type":   row.Type,
		}
		if row.Project != nil {
			summary["project_uuid"] = row.Project.UUID
			summary["project_name"] = row.Project.Name
		}
		if row.Environment != nil {
			summary["environment_uuid"] = row.Environment.UUID
			summary["environment_name"] = row.Environment.Name
		}
		summaries = append(summaries, summary)
	}

	sort.SliceStable(summaries, func(i, j int) bool {
		first, second := fmt.Sprint(summaries[i]["name"]), fmt.Sprint(summaries[j]["name"])
		if first != second {
			return first < second
		}

		return fmt.Sprint(summaries[i]["uuid"]) < fmt.Sprint(summaries[j]["uuid"])
	})

	total := len(summaries)
	extra := mcp.Filter(map[string]any{
		"project_uuid":     projectUUID,
		"environment_uuid": environmentUUID,
		"server_uuid":      serverUUID,
		"status":           status,
		"name":             name,
	})

	return &mcp.Result{
		Data:       summaries[x04PageStart(paged, total):x04PageEnd(paged, total)],
		Pagination: paged.Meta("list_databases", total, extra),
	}, nil
}

// x04GetDatabase answers get_database: one standalone database of any engine.
func x04GetDatabase(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	query, cancel := x04SensitiveQuery(ctx, args)
	defer cancel()

	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	uuid, ok, _ := args.String("uuid")
	if !ok {
		return nil, fmt.Errorf("uuid argument is required.")
	}

	database, found, err := x04DatabaseByUUID(ctx, uuid, teamID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("Database [%s] not found.", uuid)
	}

	data, err := mcp.StructMap(database)
	if err != nil {
		return nil, fmt.Errorf("encode database %q: %w", uuid, err)
	}

	return &mcp.Result{
		Data:    query.Scrub(data),
		Actions: x04ActionsForDatabase(uuid, database.ResourceStatus()),
	}, nil
}

// x04ListServices answers list_services: the services of the team, with their
// counts of service applications and databases.
func x04ListServices(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	projectUUID, hasProject, projectOK := args.String("project_uuid")
	if hasProject && !projectOK {
		return nil, fmt.Errorf("project_uuid must be a non-empty string.")
	}
	environmentUUID, hasEnvironment, environmentOK := args.String("environment_uuid")
	if hasEnvironment && !environmentOK {
		return nil, fmt.Errorf("environment_uuid must be a non-empty string.")
	}
	serverUUID, hasServer, serverOK := args.String("server_uuid")
	if hasServer && !serverOK {
		return nil, fmt.Errorf("server_uuid must be a non-empty string.")
	}
	status, hasStatus, statusOK := args.String("status")
	if hasStatus && !statusOK {
		return nil, fmt.Errorf("status must be a non-empty string.")
	}
	name, hasName, nameOK := args.String("name")
	if hasName && !nameOK {
		return nil, fmt.Errorf("name argument must be a non-empty string.")
	}

	query := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereNull("deleted_at").
		With("environment.project", "applications", "databases")

	if hasProject {
		project, err := model.Query[models.Project]().WhereEq("team_id", teamID).WhereEq("uuid", projectUUID).First(ctx)
		if db.IsNotFound(err) {
			return x04EmptyList("list_services", paged), nil
		}
		if err != nil {
			return nil, fmt.Errorf("load project %q: %w", projectUUID, err)
		}
		environments, err := models.EnvironmentsOfProject(project.ID).Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the environments of project %q: %w", projectUUID, err)
		}
		query = query.WhereIn("environment_id", x04EnvironmentIDs(environments))
	}
	if hasEnvironment {
		environment, err := model.Query[models.Environment]().
			WhereRelationEq("project.team", "id", teamID).
			WhereEq("uuid", environmentUUID).
			First(ctx)
		if db.IsNotFound(err) {
			return x04EmptyList("list_services", paged), nil
		}
		if err != nil {
			return nil, fmt.Errorf("load environment %q: %w", environmentUUID, err)
		}
		query = query.WhereEq("environment_id", environment.ID)
	}
	if hasServer {
		server, err := model.Query[models.Server]().WhereEq("team_id", teamID).WhereEq("uuid", serverUUID).First(ctx)
		if db.IsNotFound(err) {
			return x04EmptyList("list_services", paged), nil
		}
		if err != nil {
			return nil, fmt.Errorf("load server %q: %w", serverUUID, err)
		}
		query = query.WhereEq("server_id", server.ID)
	}
	if hasName {
		query = query.WhereLike("name", "%"+strings.ToLower(name)+"%", false)
	}

	services, err := query.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of team %d: %w", teamID, err)
	}

	summaries := make([]map[string]any, 0, len(services))
	for _, service := range services {
		if hasStatus && !strings.Contains(strings.ToLower(service.ResourceStatus()), strings.ToLower(status)) {
			continue
		}

		summary := map[string]any{
			"uuid":               service.UUID,
			"name":               service.Name,
			"status":             service.ResourceStatus(),
			"service_type":       service.ServiceType,
			"applications_count": len(service.Applications),
			"databases_count":    len(service.Databases),
		}
		if service.Environment != nil {
			summary["environment_name"] = service.Environment.Name
			summary["environment_uuid"] = service.Environment.UUID
			if service.Environment.Project != nil {
				summary["project_uuid"] = service.Environment.Project.UUID
				summary["project_name"] = service.Environment.Project.Name
			}
		}
		summaries = append(summaries, summary)
	}

	total := len(summaries)
	extra := mcp.Filter(map[string]any{
		"project_uuid":     projectUUID,
		"environment_uuid": environmentUUID,
		"server_uuid":      serverUUID,
		"status":           status,
		"name":             name,
	})

	return &mcp.Result{
		Data:       summaries[x04PageStart(paged, total):x04PageEnd(paged, total)],
		Pagination: paged.Meta("list_services", total, extra),
	}, nil
}

// x04GetService answers get_service: one service, with its compose files only
// for a read:sensitive token.
func x04GetService(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	query, cancel := x04SensitiveQuery(ctx, args)
	defer cancel()

	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	uuid, ok, _ := args.String("uuid")
	if !ok {
		return nil, fmt.Errorf("uuid argument is required.")
	}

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

	data, err := mcp.StructMap(service)
	if err != nil {
		return nil, fmt.Errorf("encode service %q: %w", uuid, err)
	}

	return &mcp.Result{
		Data:    query.Scrub(data),
		Actions: x04ActionsForService(uuid, ""),
	}, nil
}

// x04ListEnvKeys answers list_env_keys: the key names of the environment
// variables of a resource, and never a value.
func x04ListEnvKeys(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	resourceType, ok, _ := args.String("resource")
	if !ok || (resourceType != "application" && resourceType != "database" && resourceType != "service") {
		return nil, fmt.Errorf("resource must be one of: application, database, service.")
	}
	uuid, ok, _ := args.String("uuid")
	if !ok {
		return nil, fmt.Errorf("uuid argument is required.")
	}

	resource, err := x04TeamResource(ctx, teamID, resourceType, uuid)
	if err != nil {
		return nil, err
	}

	keys, err := x04EnvironmentVariableKeys(ctx, resource)
	if err != nil {
		return nil, err
	}

	return &mcp.Result{Data: map[string]any{
		"resource": resourceType,
		"uuid":     uuid,
		"keys":     keys,
	}}, nil
}

// x04ListSharedEnvKeys answers list_shared_env_keys: the key names of the
// shared variables of a project or environment.
func x04ListSharedEnvKeys(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	scope, ok, _ := args.String("scope")
	if !ok || (scope != "project" && scope != "environment") {
		return nil, fmt.Errorf("scope must be project or environment.")
	}
	uuid, ok, _ := args.String("uuid")
	if !ok {
		return nil, fmt.Errorf("uuid argument is required.")
	}

	query := model.Query[models.SharedEnvironmentVariable]().WhereEq("team_id", teamID)
	if scope == "project" {
		project, err := model.Query[models.Project]().WhereEq("team_id", teamID).WhereEq("uuid", uuid).First(ctx)
		if db.IsNotFound(err) {
			return nil, fmt.Errorf("Project [%s] not found.", uuid)
		}
		if err != nil {
			return nil, fmt.Errorf("load project %q: %w", uuid, err)
		}
		query = query.WhereEq("project_id", project.ID).WhereEq("type", "project")
	} else {
		environment, err := model.Query[models.Environment]().
			WhereRelationEq("project.team", "id", teamID).
			WhereEq("uuid", uuid).
			First(ctx)
		if db.IsNotFound(err) {
			// The PHP tool also finds an environment by name under the
			// project_uuid argument.
			if projectUUID, hasProject, _ := args.String("project_uuid"); hasProject {
				project, projectErr := model.Query[models.Project]().
					WhereEq("team_id", teamID).
					WhereEq("uuid", projectUUID).
					First(ctx)
				if projectErr == nil {
					environment, err = model.Query[models.Environment]().
						WhereEq("project_id", project.ID).
						WhereGroup(func(builder *model.Builder[models.Environment]) *model.Builder[models.Environment] {
							return builder.WhereEq("uuid", uuid).OrWhereEq("name", uuid)
						}).
						First(ctx)
					if err == nil {
						uuid = environment.UUID
					}
				}
			}
		}
		if db.IsNotFound(err) {
			return nil, fmt.Errorf("Environment [%s] not found.", uuid)
		}
		if err != nil {
			return nil, fmt.Errorf("load environment %q: %w", uuid, err)
		}
		query = query.WhereEq("environment_id", environment.ID).WhereEq("type", "environment")
	}

	variables, err := query.OrderBy("key").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the shared variables of %s %q: %w", scope, uuid, err)
	}

	keys := make([]map[string]any, 0, len(variables))
	for _, variable := range variables {
		keys = append(keys, map[string]any{
			"key":           variable.Key,
			"type":          variable.Type,
			"is_multiline":  variable.IsMultiline,
			"is_literal":    variable.IsLiteral,
			"is_shown_once": variable.IsShownOnce,
			"comment":       variable.Comment,
		})
	}

	return &mcp.Result{Data: map[string]any{
		"scope": scope,
		"uuid":  uuid,
		"keys":  keys,
	}}, nil
}

func x04EmptyList(tool string, paged mcp.Paged) *mcp.Result {
	return &mcp.Result{Data: []any{}, Pagination: paged.Meta(tool, 0, nil)}
}

func x04EnvironmentIDs(environments []models.Environment) []int64 {
	ids := make([]int64, 0, len(environments))
	for _, environment := range environments {
		ids = append(ids, environment.ID)
	}

	return ids
}

// x04ApplicationIDsWithTag returns the applications a tag labels.
func x04ApplicationIDsWithTag(ctx context.Context, name string) ([]int64, error) {
	tagIDs, err := db.Table("tags").WhereEq("name", name).Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("find the tags named %s: %w", name, err)
	}
	if len(tagIDs) == 0 {
		return nil, nil
	}

	ids, err := db.Table("taggables").
		WhereEq("taggable_type", models.ApplicationMorphName).
		WhereIn("tag_id", tagIDs).
		Pluck[int64](ctx, "taggable_id")
	if err != nil {
		return nil, fmt.Errorf("find the applications tagged %s: %w", name, err)
	}

	return ids, nil
}

// x04DestinationSet is the destinations of one server, split by type, so an
// overlapping auto-increment id cannot cross-match.
type x04DestinationSet struct {
	standalone []int64
	swarm      []int64
}

func (d *x04DestinationSet) contains(destinationType string, destinationID int64) bool {
	if d == nil {
		return true
	}

	if destinationType == models.StandaloneDockerMorphName {
		return x04Contains(d.standalone, destinationID)
	}
	if destinationType == models.SwarmDockerMorphName {
		return x04Contains(d.swarm, destinationID)
	}

	return false
}

func x04Contains(ids []int64, id int64) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}

	return false
}

func x04ServerDestinations(ctx context.Context, teamID int64, serverUUID string) (*x04DestinationSet, bool, error) {
	server, err := model.Query[models.Server]().WhereEq("team_id", teamID).WhereEq("uuid", serverUUID).First(ctx)
	if db.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("load server %q: %w", serverUUID, err)
	}

	standalone, err := model.Query[models.StandaloneDocker]().WhereEq("server_id", server.ID).Get(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("list the destinations of server %q: %w", serverUUID, err)
	}
	swarm, err := model.Query[models.SwarmDocker]().WhereEq("server_id", server.ID).Get(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("list the swarm destinations of server %q: %w", serverUUID, err)
	}

	set := &x04DestinationSet{}
	for _, destination := range standalone {
		set.standalone = append(set.standalone, destination.ID)
	}
	for _, destination := range swarm {
		set.swarm = append(set.swarm, destination.ID)
	}

	return set, true, nil
}
