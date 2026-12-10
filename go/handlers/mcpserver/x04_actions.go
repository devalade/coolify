package mcpserver

import (
	"strings"

	"app/internal/mcp"
)

// x04StatusRunning reports whether a stored status names a running container.
// The tools suggest logs and a restart for such a resource, and a start
// otherwise.
func x04StatusRunning(status string) bool {
	switch {
	case strings.HasPrefix(strings.ToLower(status), "running"):
		return true
	}

	return strings.Contains(strings.ToLower(status), "running")
}

func x04ActionsForApplication(uuid, status string) []mcp.Action {
	actions := []mcp.Action{
		{Tool: "get_application", Args: map[string]any{"uuid": uuid}, Hint: "Full details"},
		{Tool: "list_env_keys", Args: map[string]any{"resource": "application", "uuid": uuid}, Hint: "Env key names (no values)"},
		{Tool: "list_deployments", Args: map[string]any{"application_uuid": uuid}, Hint: "Deployment history"},
		{Tool: "get_logs", Args: map[string]any{"resource": "application", "uuid": uuid}, Hint: "Live container logs (requires running)"},
	}

	if !x04StatusRunning(status) {
		actions[3] = mcp.Action{Tool: "deploy", Args: map[string]any{"uuid": uuid}, Hint: "Deploy/start (needs deploy ability)"}
	}

	return actions
}

func x04ActionsForDatabase(uuid, status string) []mcp.Action {
	actions := []mcp.Action{
		{Tool: "get_database", Args: map[string]any{"uuid": uuid}, Hint: "Full details"},
		{Tool: "list_env_keys", Args: map[string]any{"resource": "database", "uuid": uuid}, Hint: "Env key names (no values)"},
	}

	if x04StatusRunning(status) {
		actions = append(actions, mcp.Action{Tool: "control", Args: map[string]any{"resource": "database", "action": "restart", "uuid": uuid}, Hint: "Restart (needs deploy ability)"})
	} else {
		actions = append(actions, mcp.Action{Tool: "control", Args: map[string]any{"resource": "database", "action": "start", "uuid": uuid}, Hint: "Start (needs deploy ability)"})
	}

	return actions
}

func x04ActionsForService(uuid, status string) []mcp.Action {
	actions := []mcp.Action{
		{Tool: "get_service", Args: map[string]any{"uuid": uuid}, Hint: "Full details"},
		{Tool: "list_env_keys", Args: map[string]any{"resource": "service", "uuid": uuid}, Hint: "Env key names (no values)"},
	}

	if x04StatusRunning(status) {
		actions = append(actions, mcp.Action{Tool: "control", Args: map[string]any{"resource": "service", "action": "restart", "uuid": uuid}, Hint: "Restart (needs deploy ability)"})
	} else {
		actions = append(actions, mcp.Action{Tool: "control", Args: map[string]any{"resource": "service", "action": "start", "uuid": uuid}, Hint: "Start (needs deploy ability)"})
	}

	return actions
}

func x04ActionsForServer(uuid string) []mcp.Action {
	return []mcp.Action{
		{Tool: "get_server", Args: map[string]any{"uuid": uuid}, Hint: "Full details"},
		{Tool: "list_destinations", Args: map[string]any{"server_uuid": uuid}, Hint: "Docker destinations"},
	}
}

func x04ActionsForProject(uuid string) []mcp.Action {
	return []mcp.Action{
		{Tool: "get_project", Args: map[string]any{"uuid": uuid}, Hint: "Project details"},
		{Tool: "list_applications", Args: map[string]any{"project_uuid": uuid}, Hint: "Applications in project"},
		{Tool: "list_services", Args: map[string]any{"project_uuid": uuid}, Hint: "Services in project"},
		{Tool: "list_databases", Args: map[string]any{"project_uuid": uuid}, Hint: "Databases in project"},
	}
}

func x04ActionsForDeployment(deploymentUUID, applicationUUID string) []mcp.Action {
	actions := []mcp.Action{
		{Tool: "get_deployment", Args: map[string]any{"uuid": deploymentUUID}, Hint: "Deployment details"},
	}
	if applicationUUID != "" {
		actions = append(actions,
			mcp.Action{Tool: "get_application", Args: map[string]any{"uuid": applicationUUID}, Hint: "Parent application"},
			mcp.Action{Tool: "get_logs", Args: map[string]any{"resource": "application", "uuid": applicationUUID}, Hint: "Application logs"},
		)
	}

	return actions
}
