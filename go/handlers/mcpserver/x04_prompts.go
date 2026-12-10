package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"app/internal/mcp"
)

// x04Prompts are the prompts the server offers.
func x04Prompts() []mcp.Prompt {
	return []mcp.Prompt{
		{
			Name:        "troubleshoot_application",
			Description: "DB-first guided workflow to diagnose an application. Live logs are optional and only when the container is running.",
			Arguments: []mcp.PromptArgument{
				{Name: "uuid", Description: "Application UUID to troubleshoot.", Required: true},
			},
			Render: x04TroubleshootPrompt,
		},
		{
			Name:        "explain_failed_deploy",
			Description: "Guided workflow to explain a failed Coolify deployment using list/get deployment tools and optional log summary.",
			Arguments: []mcp.PromptArgument{
				{Name: "deployment_uuid", Description: "Optional deployment UUID. Prefer this when known.", Required: false},
				{Name: "application_uuid", Description: "Optional application UUID when deployment UUID is unknown.", Required: false},
			},
			Render: x04ExplainDeployPrompt,
		},
	}
}

func x04TroubleshootPrompt(arguments map[string]string) string {
	uuid := strings.TrimSpace(arguments["uuid"])
	if uuid == "" {
		uuid = "{application_uuid}"
	}

	return fmt.Sprintf(`You are troubleshooting a Coolify application (UUID: %s) for the authenticated team.

Use Coolify MCP tools over HTTP only (no shell/DB). Do not invent UUIDs. Team scope is enforced by the API token.

## Phase A - always available (Coolify DB / API metadata)
1. get_application uuid=%s - name, status, fqdn, git, build pack.
2. list_deployments application_uuid=%s - recent deploy statuses.
3. For any failed/cancelled/in_progress deploy: get_deployment with that deployment_uuid and include_log_summary=true.
4. list_env_keys resource=application uuid=%s - key names only (never values).

## Phase B - optional live host tools (only if status starts with running)
5. get_logs resource=application uuid=%s lines=100-200.
   - If the response has ok=false, use reason and next_tools; do not retry logs blindly.

## Phase C - lifecycle (only if the user asked to fix and the token has deploy ability)
6. control or deploy as appropriate; then poll get_deployment.

## Summary format
- Current status and whether the server is reachable
- Last successful vs last failed deploy (or none)
- Evidence from the log summary if any
- Missing env key names if any
- Recommended next operator actions

Never request secrets, private keys, or unbounded build logs.`, uuid, uuid, uuid, uuid, uuid)
}

func x04ExplainDeployPrompt(arguments map[string]string) string {
	deploymentUUID := strings.TrimSpace(arguments["deployment_uuid"])
	applicationUUID := strings.TrimSpace(arguments["application_uuid"])

	steps := []string{}
	if deploymentUUID != "" {
		steps = append(steps,
			fmt.Sprintf("Call get_deployment with uuid=%s and include_log_summary=true, log_lines=60.", deploymentUUID),
			"Note status, commit, finished_at, and the log summary text (already redacted and truncated).",
			"If application_uuid is present on the result, call get_application for context (branch, build pack, fqdn).",
			"Optionally list_deployments with that application_uuid to compare with the previous successful deploy.",
		)
	} else if applicationUUID != "" {
		steps = append(steps,
			fmt.Sprintf("Call list_deployments with application_uuid=%s and review the most recent failed or cancelled items.", applicationUUID),
			"Pick the failed deployment_uuid and call get_deployment with include_log_summary=true.",
			fmt.Sprintf("Call get_application with uuid=%s for build and git context.", applicationUUID),
			"If useful, list_env_keys (names only) and get_logs for runtime errors after a partial deploy.",
		)
	} else {
		steps = append(steps,
			"Call list_deployments (no application filter) to list currently in_progress/queued deployments, or ask the user for application_uuid / deployment_uuid.",
			"Once you have a deployment_uuid, call get_deployment with include_log_summary=true.",
		)
	}

	steps = append(steps,
		"Explain the failure in plain language: root cause hypothesis, evidence from the log summary, and safe next steps for the human operator.",
		"Never request or display secret env values, private keys, or full unbounded build logs.",
	)

	numbered := make([]string, 0, len(steps))
	for index, step := range steps {
		numbered = append(numbered, fmt.Sprintf("%d. %s", index+1, step))
	}

	return "You are explaining a failed Coolify deployment for the authenticated team.\n\n" + strings.Join(numbered, "\n")
}

// x04Resources are the resources the server offers: the team overview and one
// application by UUID.
func x04Resources() []mcp.Resource {
	return []mcp.Resource{
		{
			URI:         "coolify://overview",
			Name:        "coolify-overview",
			Description: "Team infrastructure overview JSON for the authenticated Coolify token.",
			MIMEType:    "application/json",
			Read:        x04ReadOverview,
		},
		{
			Template:    "coolify://application/{uuid}",
			Name:        "coolify-application",
			Description: "Application summary JSON for a team-owned application UUID.",
			MIMEType:    "application/json",
			Read:        x04ReadApplication,
		},
	}
}

func x04ReadOverview(ctx context.Context, _ string) (string, error) {
	result, err := x04GetInfrastructureOverview(ctx, mcp.Args{})
	if err != nil {
		return "", err
	}

	return x04PrettyJSON(result.Data)
}

func x04ReadApplication(ctx context.Context, uri string) (string, error) {
	resource := mcp.Resource{Template: "coolify://application/{uuid}"}
	uuid := mcp.TemplateArgument(resource, uri)
	if uuid == "" {
		return "", fmt.Errorf("uuid is required in resource URI.")
	}

	teamID, err := x04TeamID(ctx)
	if err != nil {
		return "", err
	}

	application, err := x04ApplicationSummary(ctx, teamID, uuid)
	if err != nil {
		return "", err
	}

	return x04PrettyJSON(application)
}

func x04PrettyJSON(value any) (string, error) {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode the resource: %w", err)
	}

	return string(encoded), nil
}
