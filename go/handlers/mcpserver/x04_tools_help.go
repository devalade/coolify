package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"app/internal/mcp"
)

// x04Recipe is a step-by-step workflow an agent may follow.
type x04Recipe struct {
	Description string
	Steps       []x04RecipeStep
}

// x04RecipeStep names one tool call of a recipe.
type x04RecipeStep struct {
	Tool   string
	Action string
	Note   string
}

// x04Recipes are the workflows coolify_help returns.
var x04Recipes = map[string]x04Recipe{
	"deploy_app_from_git": {
		Description: "Create and deploy an application from a Git repository",
		Steps: []x04RecipeStep{
			{Tool: "list_projects", Note: "Find the project."},
			{Tool: "get_project", Note: "Pick the environment (name or UUID)."},
			{Tool: "list_servers", Note: "Pick a reachable server_uuid."},
			{Tool: "list_destinations", Note: "Needed only when the server has more than one destination."},
			{Tool: "create_application", Action: "github_app", Note: "Set git_repository, git_branch, build_pack, ports_exposes."},
			{Tool: "manage_env", Action: "bulk_update", Note: "Set environment variables."},
			{Tool: "deploy", Note: "Queue the first deployment."},
			{Tool: "get_deployment", Note: "Follow the status; include_log_summary=true on failure."},
		},
	},
	"add_database_to_app": {
		Description: "Create a database and connect an application to it",
		Steps: []x04RecipeStep{
			{Tool: "get_application", Note: "Note the project, environment, and server of the app."},
			{Tool: "create_database", Action: "postgresql", Note: "Use the same environment and server_uuid as the app."},
			{Tool: "control", Note: "Start the database (resource=database, action=start)."},
			{Tool: "get_env_values", Note: "Read the internal connection URL (needs read:sensitive)."},
			{Tool: "manage_env", Action: "create", Note: "Add DATABASE_URL to the application."},
			{Tool: "deploy", Note: "Redeploy the app so it gets the new variable."},
		},
	},
	"debug_failed_deploy": {
		Description: "Find why a deployment failed",
		Steps: []x04RecipeStep{
			{Tool: "list_deployments", Note: "Filter with application_uuid."},
			{Tool: "get_deployment", Note: "include_log_summary=true (needs read:sensitive)."},
			{Tool: "list_env_keys", Note: "Check for missing variables (names only)."},
			{Tool: "get_logs", Note: "Only if the container runs (needs read:sensitive)."},
			{Tool: "deploy", Note: "Redeploy after the fix; force=true to rebuild."},
		},
	},
	"add_server": {
		Description: "Connect a new server over SSH",
		Steps: []x04RecipeStep{
			{Tool: "manage_private_key", Action: "create", Note: "Add the SSH private key (never returned again)."},
			{Tool: "manage_server", Action: "create", Note: "Set name, ip, port, user, private_key_uuid."},
			{Tool: "manage_server", Action: "validate", Note: "Check the connection and install Docker if needed."},
			{Tool: "get_server", Note: "Check that the server is reachable and usable."},
		},
	},
	"backup_database": {
		Description: "Back up a database to an S3, SFTP, FTPS, or WebDAV storage",
		Steps: []x04RecipeStep{
			{Tool: "manage_s3_storage", Action: "create", Note: "Add the storage with its type. The secret is never returned."},
			{Tool: "manage_s3_storage", Action: "validate", Note: "Check the credentials."},
			{Tool: "manage_backup", Action: "create", Note: "Set frequency, s3_storage_uuid, save_s3=true; backup_now=true runs it at once."},
			{Tool: "list_backup_executions", Note: "Check the result."},
		},
	},
	"configure_dns": {
		Description: "Point the domains of a resource to its server with Cloudflare DNS",
		Steps: []x04RecipeStep{
			{Tool: "manage_integration_tokens", Action: "create", Note: "Add a Cloudflare token once (provider=cloudflare, capabilities=[dns])."},
			{Tool: "manage_dns", Action: "status", Note: "Check the providers and records of each domain."},
			{Tool: "manage_dns", Action: "create", Note: "Create the record for one hostname. Ask before replace on a conflict."},
		},
	},
}

// x04HelpStartHere are the tools an agent reads first.
var x04HelpStartHere = []string{"get_infrastructure_overview", "search_resources"}

// x04CoolifyHelp answers coolify_help: the tools the token can use, and the
// recipes for multi-step tasks.
func x04CoolifyHelp(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	if _, err := x04TeamID(ctx); err != nil {
		return nil, err
	}

	topic, hasTopic, topicOK := args.String("topic")
	if !hasTopic && !topicOK {
		return nil, fmt.Errorf("topic must be a non-empty string when provided.")
	}
	if hasTopic {
		recipe, ok := x04Recipes[topic]
		if !ok {
			names := make([]string, 0, len(x04Recipes))
			for name := range x04Recipes {
				names = append(names, name)
			}
			sort.Strings(names)

			return nil, fmt.Errorf("Unknown topic. Use: %s.", strings.Join(names, ", "))
		}

		return &mcp.Result{Data: map[string]any{
			"topic":       topic,
			"description": recipe.Description,
			"steps":       x04HelpSteps(ctx, recipe),
			"notes": []string{
				"Steps with available=false need more token abilities or a later tool.",
				"Ask the user before every action that needs confirm=true.",
			},
		}}, nil
	}

	search, hasSearch, searchOK := args.String("search")
	if hasSearch && !searchOK {
		return nil, fmt.Errorf("search must be a non-empty string when provided.")
	}

	tools := x04VisibleTools(ctx)
	if hasSearch {
		needle := strings.ToLower(search)
		for name := range tools {
			summary := strings.ToLower(tools[name].Description)
			if !strings.Contains(name, needle) && !strings.Contains(summary, needle) {
				delete(tools, name)
			}
		}
	}

	readTools := map[string]string{}
	changeTools := map[string]string{}
	for name, tool := range tools {
		summary := x04FirstSentence(tool.Description)
		if tool.ReadOnly {
			readTools[name] = summary
		} else {
			changeTools[name] = summary
		}
	}

	startHere := []string{}
	for _, name := range x04HelpStartHere {
		if _, ok := tools[name]; ok {
			startHere = append(startHere, name)
		}
	}

	recipeDescriptions := map[string]string{}
	for name, recipe := range x04Recipes {
		recipeDescriptions[name] = recipe.Description
	}

	return &mcp.Result{Data: map[string]any{
		"start_here":   startHere,
		"read_tools":   readTools,
		"change_tools": changeTools,
		"recipes":      recipeDescriptions,
		"workflow": []string{
			"Resolve a UUID with search_resources or list_*, then get_* for details.",
			"Debug with list_deployments / get_deployment before get_logs.",
			"Change tools use the same validation and permissions as the REST API.",
			"Ask the user before every action that needs confirm=true.",
			"Call coolify_help with topic=<recipe> for step-by-step guides.",
		},
	}}, nil
}

// x04HelpSteps reports whether each step is available to the token.
func x04HelpSteps(ctx context.Context, recipe x04Recipe) []map[string]any {
	tools := x04VisibleTools(ctx)

	steps := make([]map[string]any, 0, len(recipe.Steps))
	for _, step := range recipe.Steps {
		entry := map[string]any{"tool": step.Tool, "note": step.Note}
		if step.Action != "" {
			entry["action"] = step.Action
		}
		_, available := tools[step.Tool]
		entry["available"] = available
		steps = append(steps, entry)
	}

	return steps
}

// x04VisibleTools lists the tools of the request token, by name.
func x04VisibleTools(ctx context.Context) map[string]mcp.Tool {
	actor, _ := mcp.ActorFrom(ctx)
	tools := map[string]mcp.Tool{}
	for _, tool := range x04Server().VisibleTools(actor) {
		tools[tool.Name] = tool
	}

	return tools
}

// x04FirstSentence shortens a description the way coolify_help does.
func x04FirstSentence(description string) string {
	shortened := description
	if index := strings.Index(description, ". "); index >= 0 {
		shortened = description[:index+1]
	}
	if len(shortened) > 140 {
		shortened = shortened[:140]
	}

	return shortened
}
