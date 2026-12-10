package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"go.laravel.com/model"

	"os"

	"app/internal/mcp"
	"app/models"
)

// x04SearchLimit is the most results search_resources returns: 25 by default,
// 50 at most.
const (
	x04SearchDefaultLimit = 25
	x04SearchMaxLimit     = 50
)

// x04SearchResources answers search_resources: fuzzy search across the
// resources of the team by name, UUID, or domain.
func x04SearchResources(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	query, ok, _ := args.String("query")
	if !ok || strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("query argument is required.")
	}
	needle := strings.TrimSpace(query)

	limit, err := args.Int("limit", x04SearchDefaultLimit)
	if err != nil {
		return nil, err
	}
	if limit < 1 {
		limit = 1
	}
	if limit > x04SearchMaxLimit {
		limit = x04SearchMaxLimit
	}

	types, err := x04SearchTypes(args)
	if err != nil {
		return nil, err
	}

	results := []map[string]any{}
	actor, _ := mcp.ActorFrom(ctx)

	for _, resourceType := range types {
		switch resourceType {
		case "project":
			projects, err := models.ProjectsOfTeam(teamID).Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("list the projects of team %d: %w", teamID, err)
			}
			for _, project := range projects {
				if !x04Matches(needle, project.Name, project.UUID, x04StringValue(project.Description)) {
					continue
				}
				results = append(results, map[string]any{
					"type": "project", "uuid": project.UUID, "name": project.Name, "match": "name_or_uuid",
				})
			}
		case "server":
			if !actor.WholeTeam {
				continue
			}
			servers, err := models.ServersNotDeleted(models.ServersOwnedByTeam(teamID)(model.Query[models.Server]())).Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("list the servers of team %d: %w", teamID, err)
			}
			for _, server := range servers {
				if !x04Matches(needle, server.Name, server.UUID, server.IP) {
					continue
				}
				results = append(results, map[string]any{
					"type": "server", "uuid": server.UUID, "name": server.Name, "ip": server.IP, "match": "name_ip_or_uuid",
				})
			}
		case "application":
			applications, err := models.ApplicationsOwnedByTeam(teamID).With("environment.project").Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
			}
			for _, application := range applications {
				if !x04Matches(needle, application.Name, application.UUID, x04StringValue(application.FQDN), application.GitRepository) {
					continue
				}
				entry := map[string]any{
					"type": "application", "uuid": application.UUID, "name": application.Name,
					"status": application.Status, "fqdn": application.FQDN, "match": "name_domain_repo_or_uuid",
				}
				if application.Environment != nil {
					entry["environment_name"] = application.Environment.Name
					if application.Environment.Project != nil {
						entry["project_uuid"] = application.Environment.Project.UUID
						entry["project_name"] = application.Environment.Project.Name
					}
				}
				results = append(results, entry)
			}
		case "service":
			services, err := model.Query[models.Service]().
				WhereRelationEq("environment.project.team", "id", teamID).
				WhereNull("deleted_at").
				With("environment.project").
				Get(ctx)
			if err != nil {
				return nil, fmt.Errorf("list the services of team %d: %w", teamID, err)
			}
			for _, service := range services {
				if !x04Matches(needle, service.Name, service.UUID) {
					continue
				}
				entry := map[string]any{
					"type": "service", "uuid": service.UUID, "name": service.Name, "match": "name_or_uuid",
				}
				if service.Environment != nil {
					entry["environment_name"] = service.Environment.Name
					if service.Environment.Project != nil {
						entry["project_uuid"] = service.Environment.Project.UUID
						entry["project_name"] = service.Environment.Project.Name
					}
				}
				results = append(results, entry)
			}
		case "database":
			databases, err := x04DatabaseRows(ctx, teamID)
			if err != nil {
				return nil, err
			}
			for _, database := range databases {
				if !x04Matches(needle, database.Resource.ResourceName(), database.Resource.ResourceUUID()) {
					continue
				}
				entry := map[string]any{
					"type": database.Type, "resource_kind": "database",
					"uuid": database.Resource.ResourceUUID(), "name": database.Resource.ResourceName(),
					"status": database.Resource.ResourceStatus(), "match": "name_or_uuid",
				}
				if database.Project != nil {
					entry["project_uuid"] = database.Project.UUID
					entry["project_name"] = database.Project.Name
				}
				results = append(results, entry)
			}
		}
	}

	// An exact name or UUID match ranks first, as the PHP collection sort does.
	sort.SliceStable(results, func(i, j int) bool {
		return x04ExactRank(results[i], needle) < x04ExactRank(results[j], needle)
	})

	if len(results) > limit {
		results = results[:limit]
	}

	return &mcp.Result{Data: map[string]any{
		"query":   needle,
		"results": results,
		"count":   len(results),
	}}, nil
}

// x04SearchTypes reads the types argument: a comma-separated string or an
// array of the resource types to search.
func x04SearchTypes(args mcp.Args) ([]string, error) {
	allowed := []string{"application", "service", "database", "server", "project"}

	value, present := args.Lookup("types")
	if !present || value == nil {
		return allowed, nil
	}

	requested := []string{}
	switch typed := value.(type) {
	case string:
		for _, item := range strings.Split(typed, ",") {
			if item = strings.TrimSpace(item); item != "" {
				requested = append(requested, item)
			}
		}
	case []any:
		for _, item := range typed {
			text, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("types must be a comma-separated string or omitted.")
			}
			requested = append(requested, text)
		}
	default:
		return nil, fmt.Errorf("types must be a comma-separated string or omitted.")
	}

	kept := []string{}
	for _, item := range requested {
		for _, candidate := range allowed {
			if item == candidate {
				kept = append(kept, item)
			}
		}
	}
	if len(kept) == 0 {
		return nil, fmt.Errorf("types must include application, service, database, server, and/or project.")
	}

	return kept, nil
}

func x04Matches(needle string, values ...string) bool {
	lowered := strings.ToLower(needle)
	for _, value := range values {
		if value == "" {
			continue
		}
		if value == needle || strings.Contains(strings.ToLower(value), lowered) {
			return true
		}
	}

	return false
}

func x04ExactRank(result map[string]any, needle string) int {
	for _, key := range []string{"uuid", "name"} {
		if value, _ := result[key].(string); strings.EqualFold(value, needle) {
			return 0
		}
	}

	return 1
}

func x04StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// x04GetInfrastructureOverview answers get_infrastructure_overview: counts and
// health hints for the team, the first tool an agent reads.
func x04GetInfrastructureOverview(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	actor, _ := mcp.ActorFrom(ctx)

	servers := []map[string]any{}
	if actor.WholeTeam {
		rows, err := models.ServersNotDeleted(models.ServersOwnedByTeam(teamID)(model.Query[models.Server]())).With("settings").Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the servers of team %d: %w", teamID, err)
		}
		for _, server := range rows {
			entry := map[string]any{"uuid": server.UUID, "name": server.Name, "ip": server.IP}
			if server.Settings != nil {
				entry["is_reachable"] = server.Settings.IsReachable
				entry["is_usable"] = server.Settings.IsUsable
			}
			servers = append(servers, entry)
		}
	}

	projects, err := models.ProjectsOfTeam(teamID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the projects of team %d: %w", teamID, err)
	}

	projectList := make([]map[string]any, 0, len(projects))
	for _, project := range projects {
		environments, err := models.EnvironmentsOfProject(project.ID).Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the environments of project %q: %w", project.UUID, err)
		}
		environmentIDs := x04EnvironmentIDs(environments)

		applications, err := x04CountRows[models.Application](ctx, environmentIDs)
		if err != nil {
			return nil, err
		}
		services, err := x04CountRows[models.Service](ctx, environmentIDs)
		if err != nil {
			return nil, err
		}
		databases, err := x04CountStandaloneDatabases(ctx, environmentIDs)
		if err != nil {
			return nil, err
		}

		projectList = append(projectList, map[string]any{
			"uuid": project.UUID,
			"name": project.Name,
			"counts": map[string]any{
				"applications": applications,
				"services":     services,
				"databases":    databases,
			},
		})
	}

	unreachable := 0
	for _, server := range servers {
		if reachable, ok := server["is_reachable"].(bool); ok && !reachable {
			unreachable++
		}
	}

	hints := []string{}
	if unreachable > 0 {
		hints = append(hints, fmt.Sprintf("%d server(s) are not reachable; resources on them cannot start or fetch logs.", unreachable))
	}

	return &mcp.Result{Data: map[string]any{
		"coolify_version": os.Getenv("COOLIFY_VERSION"),
		"servers":         servers,
		"projects":        projectList,
		"counts": map[string]any{
			"servers":  len(servers),
			"projects": len(projectList),
		},
		"health_hints": hints,
	}}, nil
}

// x04CountRows counts the rows of one resource table in the environments.
func x04CountRows[T any](ctx context.Context, environmentIDs []int64) (int, error) {
	if len(environmentIDs) == 0 {
		return 0, nil
	}

	return model.Query[T]().WhereIn("environment_id", environmentIDs).WhereNull("deleted_at").Count(ctx)
}

// x04CountStandaloneDatabases counts every standalone database engine.
func x04CountStandaloneDatabases(ctx context.Context, environmentIDs []int64) (int, error) {
	if len(environmentIDs) == 0 {
		return 0, nil
	}

	total := 0
	for _, count := range []func(context.Context) (int, error){
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandalonePostgresql](ctx, environmentIDs)
		},
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandaloneMysql](ctx, environmentIDs)
		},
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandaloneMariadb](ctx, environmentIDs)
		},
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandaloneMongodb](ctx, environmentIDs)
		},
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandaloneRedis](ctx, environmentIDs)
		},
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandaloneKeydb](ctx, environmentIDs)
		},
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandaloneDragonfly](ctx, environmentIDs)
		},
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandaloneClickhouse](ctx, environmentIDs)
		},
		func(ctx context.Context) (int, error) {
			return x04CountRows[models.StandaloneSqlite](ctx, environmentIDs)
		},
	} {
		count, err := count(ctx)
		if err != nil {
			return 0, err
		}
		total += count
	}

	return total, nil
}
