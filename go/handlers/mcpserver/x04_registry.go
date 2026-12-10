package mcpserver

import "app/internal/mcp"

// x04Instructions is what initialize tells an MCP client about this server.
// It describes the tools this port serves.
const x04Instructions = `Coolify MCP for the authenticated team token. Every tool enforces team ownership.

Start here (prefer these before deep get_*):
1. coolify_help - the tools this token can use, plus step-by-step recipes.
2. get_infrastructure_overview - counts, servers, and health hints.
3. search_resources - fuzzy name/UUID/domain when the type is unknown.

Then: list_*/get_* for details.
- list_deployments -> get_deployment; a log summary needs read:sensitive.
- list_env_keys / list_shared_env_keys return names only, never values.

Responses: { data, _actions?, _pagination? }. Private keys, storage secrets, tokens,
passwords, and webhook URLs are never returned.`

// x04Tools is the tool catalog, in the order tools/list returns it. A tool is
// hidden when the token lacks its ability, and a team-level tool is hidden from
// a token limited to some projects, environments, or resources.
func x04Tools() []mcp.Tool {
	return append(x04BaseTools(), x04bTools()...)
}

func x04BaseTools() []mcp.Tool {
	return []mcp.Tool{
		{
			Name:        "coolify_help",
			Description: "Start here. Lists the Coolify MCP tools this token can use and step-by-step recipes for multi-step tasks. Optional: topic (recipe name) or search (filter tools).",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"topic":  x04String("Recipe name, such as deploy_app_from_git."),
				"search": x04String("Filter the tool list by a word of the name or description."),
			}),
			Run: x04CoolifyHelp,
		},
		{
			Name:        "get_infrastructure_overview",
			Description: "Team infrastructure overview: servers, projects with resource counts, and health hints. Cheap first call before deep get_* tools.",
			ReadOnly:    true,
			Schema:      x04Schema(map[string]any{}),
			Run:         x04GetInfrastructureOverview,
		},
		{
			Name:        "search_resources",
			Description: "Fuzzy search across team-owned applications, services, databases, servers, and projects by name, UUID, or domain. Use when the resource type is unknown.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"query": x04String("Name, UUID, or domain to search for."),
				"types": x04String("Comma-separated types: application, service, database, server, project. Omit for all."),
				"limit": x04Integer("Most results to return (default 25, max 50)."),
			}, "query"),
			Run: x04SearchResources,
		},
		{
			Name:        "get_current_team",
			Description: "Get the team associated with the authenticated API token.",
			ReadOnly:    true,
			TeamLevel:   true,
			Schema:      x04Schema(map[string]any{}),
			Run:         x04GetCurrentTeam,
		},
		{
			Name:        "list_team_members",
			Description: "List members of the team associated with the authenticated API token.",
			ReadOnly:    true,
			TeamLevel:   true,
			Schema:      x04Schema(x04PaginationProperties()),
			Run:         x04ListTeamMembers,
		},
		{
			Name:        "list_servers",
			Description: "List servers visible to the authenticated team token. Optional reachable filter (true/false).",
			ReadOnly:    true,
			TeamLevel:   true,
			Schema: x04Schema(map[string]any{
				"reachable": x04Boolean("Optional filter: only reachable (true) or unreachable (false) servers."),
				"page":      x04Integer("Page number (default 1)."),
				"per_page":  x04Integer("Items per page (default 50, max 100)."),
			}),
			Run: x04ListServers,
		},
		{
			Name:        "get_server",
			Description: "Get full details for a single server by UUID.",
			ReadOnly:    true,
			TeamLevel:   true,
			Schema: x04Schema(map[string]any{
				"uuid": x04String("Server UUID."),
			}, "uuid"),
			Run: x04GetServer,
		},
		{
			Name:        "list_destinations",
			Description: "List Docker destinations for the authenticated team. Optional server_uuid filter.",
			ReadOnly:    true,
			TeamLevel:   true,
			Schema: x04Schema(map[string]any{
				"server_uuid": x04String("Optional server UUID filter."),
				"page":        x04Integer("Page number (default 1)."),
				"per_page":    x04Integer("Items per page (default 50, max 100)."),
			}),
			Run: x04ListDestinations,
		},
		{
			Name:        "list_projects",
			Description: "List projects owned by the authenticated team. Returns summary (uuid, name, description).",
			ReadOnly:    true,
			Schema:      x04Schema(x04PaginationProperties()),
			Run:         x04ListProjects,
		},
		{
			Name:        "get_project",
			Description: "Get a project by UUID for the authenticated team, including environments and resource counts.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"uuid": x04String("Project UUID."),
			}, "uuid"),
			Run: x04GetProject,
		},
		{
			Name:        "list_applications",
			Description: "List applications owned by the authenticated team. Filters: tag, project_uuid, environment_uuid, server_uuid, status, name.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"tag":              x04String("Optional tag name filter."),
				"project_uuid":     x04String("Optional project UUID filter."),
				"environment_uuid": x04String("Optional environment UUID filter."),
				"server_uuid":      x04String("Optional server UUID filter (via destination)."),
				"status":           x04String("Optional status substring filter (e.g. running, exited)."),
				"name":             x04String("Optional name substring filter."),
				"page":             x04Integer("Page number (default 1)."),
				"per_page":         x04Integer("Items per page (default 50, max 100)."),
			}),
			Run: x04ListApplications,
		},
		{
			Name:        "get_application",
			Description: "Get full details for a single application by UUID. Commands and custom configuration (build, start, deployment, and healthcheck commands, docker run options, nginx configuration) need read:sensitive.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"uuid": x04String("Application UUID."),
			}, "uuid"),
			Run: x04GetApplication,
		},
		{
			Name:        "list_databases",
			Description: "List standalone databases owned by the authenticated team. Filters: project_uuid, environment_uuid, server_uuid, status, name.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"project_uuid":     x04String("Optional project UUID filter."),
				"environment_uuid": x04String("Optional environment UUID filter."),
				"server_uuid":      x04String("Optional server UUID filter."),
				"status":           x04String("Optional status substring filter."),
				"name":             x04String("Optional name substring filter."),
				"page":             x04Integer("Page number (default 1)."),
				"per_page":         x04Integer("Items per page (default 50, max 100)."),
			}),
			Run: x04ListDatabases,
		},
		{
			Name:        "get_database",
			Description: "Get full details for a standalone database by UUID. Detects type across postgresql, mysql, mariadb, mongodb, redis, keydb, dragonfly, clickhouse, sqlite. Custom configuration needs read:sensitive.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"uuid": x04String("Database UUID."),
			}, "uuid"),
			Run: x04GetDatabase,
		},
		{
			Name:        "list_services",
			Description: "List services (multi-container stacks) owned by the authenticated team. Filters: project_uuid, environment_uuid, server_uuid, status, name.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"project_uuid":     x04String("Optional project UUID filter."),
				"environment_uuid": x04String("Optional environment UUID filter."),
				"server_uuid":      x04String("Optional server UUID filter."),
				"status":           x04String("Optional status substring filter."),
				"name":             x04String("Optional name substring filter."),
				"page":             x04Integer("Page number (default 1)."),
				"per_page":         x04Integer("Items per page (default 50, max 100)."),
			}),
			Run: x04ListServices,
		},
		{
			Name:        "get_service",
			Description: "Get full details for a single service (multi-container stack) by UUID. The compose files need read:sensitive.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"uuid": x04String("Service UUID."),
			}, "uuid"),
			Run: x04GetService,
		},
		{
			Name:        "list_deployments",
			Description: "List deployments for the authenticated team. Without application_uuid, returns in_progress/queued deployments. With application_uuid, returns that app's deployment history (paginated). Build logs are never included.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"application_uuid": x04String("Optional application UUID for deployment history."),
				"status":           x04String("Optional status filter when not using application_uuid: in_progress, queued, finished, failed, or all."),
				"page":             x04Integer("Page number (default 1)."),
				"per_page":         x04Integer("Items per page (default 50, max 100)."),
			}),
			Run: x04ListDeployments,
		},
		{
			Name:        "get_deployment",
			Description: "Get deployment details by deployment UUID for the authenticated team. Optional include_log_summary requires read:sensitive and returns a capped, best-effort-redacted tail of build output (default off). Full logs and configuration snapshots are never returned.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"uuid":                x04String("Deployment UUID."),
				"include_log_summary": x04Boolean("If true, include a capped redacted tail of deploy output; requires read:sensitive (default false)."),
				"log_lines":           x04Integer("Log summary lines when include_log_summary is true (default 40, max 100)."),
			}, "uuid"),
			Run: x04GetDeployment,
		},
		{
			Name:        "list_env_keys",
			Description: "List environment variable key names (never values) for an application, database, or service owned by the authenticated team.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"resource": x04String("application | database | service"),
				"uuid":     x04String("Resource UUID."),
			}, "resource", "uuid"),
			Run: x04ListEnvKeys,
		},
		{
			Name:        "list_shared_env_keys",
			Description: "List shared environment variable key names (never values) for a project, environment, or server owned by the authenticated team.",
			ReadOnly:    true,
			Schema: x04Schema(map[string]any{
				"scope":        x04String("project | environment"),
				"uuid":         x04String("Project UUID, or environment UUID (or name with project_uuid)."),
				"project_uuid": x04String("Optional project UUID when resolving environment by name."),
			}, "scope", "uuid"),
			Run: x04ListSharedEnvKeys,
		},
		{
			Name:        "list_tags",
			Description: "List tags owned by the authenticated team.",
			ReadOnly:    true,
			TeamLevel:   true,
			Schema:      x04Schema(x04PaginationProperties()),
			Run:         x04ListTags,
		},
	}
}
