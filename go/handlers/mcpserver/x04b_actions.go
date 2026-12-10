package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/handlers/applications"
	"app/handlers/databases"
	"app/handlers/deploy"
	"app/handlers/services"
	"app/internal/audit"
	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/mcp"
	"app/internal/scheduledjobs"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/models"
)

// x04bActionTools lists the write and log tools that do not map to one REST
// route.
func x04bActionTools() []mcp.Tool {
	return []mcp.Tool{
		{
			Name:        "cancel_deployment",
			Description: "Cancel a queued or in-progress deployment by deployment UUID for the authenticated team. Requires deploy ability.",
			ReadOnly:    false, Destructive: true, Ability: "deploy",
			Schema: x04Schema(map[string]any{"uuid": x04String("Deployment UUID.")}, "uuid"),
			Run:    x04bCancelDeployment,
		},
		{
			Name:        "control",
			Description: "Start, stop, or restart an application, database, service, or a single service application or service database (service_uuid + uuid) owned by the authenticated team. Requires deploy ability. Stop requires confirm=true.",
			ReadOnly:    false, Destructive: true, Ability: "deploy",
			Schema: x04Schema(map[string]any{
				"resource":     x04String("application | database | service | service_application | service_database"),
				"action":       x04String("start | stop | restart"),
				"uuid":         x04String("Resource UUID. For service_application / service_database: the UUID of the service application or service database."),
				"service_uuid": x04String("Parent service UUID. Required when resource is service_application or service_database."),
				"confirm":      x04Boolean("Required true when action=stop."),
			}, "resource", "action", "uuid"),
			Run: x04bControl,
		},
		{
			Name:        "deploy",
			Description: "Queue a deployment for a team-owned application by UUID, or deploy every resource of the authenticated team that has a tag (tag + confirm=true). Give exactly one of uuid or tag. Requires deploy ability. Optional force rebuild, pull_request_id for previews (uuid only), and cancel_previous to cancel older queued or building deployments.",
			ReadOnly:    false, Destructive: true, Ability: "deploy",
			Schema: x04Schema(map[string]any{
				"uuid":            x04String("Application UUID. Give either uuid or tag."),
				"tag":             x04String("Tag name: deploys every application and service of the authenticated team with this tag. Needs confirm=true."),
				"force":           x04Boolean("Force rebuild (default false)."),
				"pull_request_id": x04Integer("Optional PR id for preview deploy (uuid only)."),
				"confirm":         x04Boolean("Required true when deploying by tag."),
				"cancel_previous": map[string]any{"type": "string", "enum": []any{"none", "queued", "building"}, "description": "Cancel older webhook, API, and MCP deployments of the same application, pull request, and server: queued ones, or also ones still building. Default none."},
			}),
			Run: x04bDeploy,
		},
		{
			Name:        "get_logs",
			Description: "Fetch recent container logs for an application, database, service, or service child. Requires read:sensitive ability. Output is best-effort redacted (not a guarantee). Multi-container services require resource=service_application|service_database. Requires a running container on a reachable server. On failure returns structured reason + next_tools (DB-only follow-ups). Default 100 lines, max 500.",
			ReadOnly:    true, Ability: "read:sensitive",
			Schema: x04Schema(map[string]any{
				"resource":        x04String("application | database | service | service_application | service_database"),
				"uuid":            x04String("Resource UUID."),
				"parent_uuid":     x04String("Optional parent service UUID for service_application / service_database."),
				"lines":           x04Integer("Number of log lines (default 100, max 500)."),
				"show_timestamps": x04Boolean("Include timestamps in log output."),
			}, "resource", "uuid"),
			Run: x04bGetLogs,
		},
	}
}

// x04bCancelDeployment answers cancel_deployment.
func x04bCancelDeployment(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}

	deployment, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("deployment_uuid", uuid).First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Deployment [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load deployment %q: %w", uuid, err)
	}
	applicationID, err := x04bDeploymentApplicationID(deployment.ApplicationID)
	if err != nil {
		return nil, fmt.Errorf("Deployment [%s] not found.", uuid)
	}
	application, err := model.Query[models.Application]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereEq("id", applicationID).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Deployment [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load the application of deployment %q: %w", uuid, err)
	}

	updated, err := db.Table("application_deployment_queues").
		WhereEq("id", deployment.ID).
		WhereIn("status", []string{"queued", "in_progress"}).
		Update(ctx, db.Values{"status": "cancelled-by-user"})
	if err != nil {
		return nil, fmt.Errorf("cancel deployment %q: %w", uuid, err)
	}
	if updated == 0 {
		return nil, fmt.Errorf("Deployment cannot be cancelled. Current status: %s", deployment.Status)
	}

	audit.Log(ctx, "mcp.deployment.cancelled", map[string]any{
		"team_id": teamID, "deployment_uuid": uuid, "application_id": application.ID,
	}, models.AuditLevelInfo)

	return &mcp.Result{Data: map[string]any{
		"ok": true, "message": "Deployment cancelled successfully.",
		"deployment_uuid": uuid, "status": "cancelled-by-user",
	}}, nil
}

func x04bDeploymentApplicationID(raw string) (int64, error) {
	var id int64
	_, err := fmt.Sscan(strings.TrimSpace(raw), &id)
	if err != nil {
		return 0, err
	}

	return id, nil
}

// x04bDeploy answers deploy.
func x04bDeploy(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	uuid, hasUUID, uuidOK := args.String("uuid")
	if !uuidOK {
		return nil, fmt.Errorf("uuid argument is required.")
	}
	tag, hasTag, tagOK := args.String("tag")
	if !tagOK {
		return nil, fmt.Errorf("tag must be a string.")
	}
	if hasUUID == hasTag {
		return nil, fmt.Errorf("Give exactly one of uuid or tag.")
	}
	cancelPrevious, _, _ := args.String("cancel_previous")
	cancelPrevious = strings.ToLower(strings.TrimSpace(cancelPrevious))
	if cancelPrevious == "" {
		cancelPrevious = "none"
	}
	if cancelPrevious != "none" && cancelPrevious != "queued" && cancelPrevious != "building" {
		return nil, fmt.Errorf("cancel_previous must be one of: none, queued, building.")
	}

	if hasTag {
		if _, present := args.Lookup("pull_request_id"); present {
			return nil, fmt.Errorf("pull_request_id cannot be used with tag.")
		}
		if !args.Bool("confirm") {
			return nil, fmt.Errorf("deploy by tag requires confirm=true.")
		}
		force := args.Bool("force")
		request := mcp.X04BRequestFromContext(ctx)
		if request == nil {
			return nil, fmt.Errorf("Invalid token.")
		}
		status, body, err := x04bCallRest(request, deploy.Deploy, "POST", "deploy", "/deploy", nil, map[string]any{
			"tag": tag, "force": force, "cancel_previous": cancelPrevious,
		})
		if err != nil {
			return nil, err
		}
		decoded, _ := body.(map[string]any)
		if status >= 400 {
			message := "Request failed."
			if text, ok := decoded["message"].(string); ok && text != "" {
				message = text
			}

			return nil, fmt.Errorf("%s", message)
		}

		return &mcp.Result{Data: map[string]any{
			"ok": true, "tag": tag, "force": force,
			"messages": decoded["message"], "deployments": decoded["details"],
		}}, nil
	}

	application, err := x04bTeamApplication(ctx, teamID, uuid)
	if err != nil {
		return nil, err
	}
	force := args.Bool("force")
	pullRequestID, err := args.Int("pull_request_id", 0)
	if err != nil {
		return nil, err
	}
	if pullRequestID < 0 {
		return nil, fmt.Errorf("pull_request_id must be between 0 and 2147483647.")
	}

	deploymentUUID := x04bPublicID()
	result, err := deploy.A09QueueApplication(ctx, application, deploy.A09QueueOptions{
		DeploymentUUID: deploymentUUID,
		PullRequestID:  int32(pullRequestID),
		ForceRebuild:   force,
		IsAPI:          true,
		CancelPrevious: cancelPrevious,
	})
	if err != nil {
		return nil, err
	}
	if result.Status == "skipped" || result.Status == "queue_full" {
		message := result.Message
		if message == "" {
			message = "Deployment not queued."
		}

		return &mcp.Result{Data: map[string]any{
			"ok": false, "message": message, "deployment_uuid": result.DeploymentUUID,
		}}, nil
	}

	return &mcp.Result{Data: map[string]any{
		"ok": true, "message": "Deployment request queued.", "application_uuid": uuid,
		"deployment_uuid": deploymentUUID, "force": force, "pull_request_id": pullRequestID,
		"next_tools": []mcp.Action{{
			Tool: "get_deployment", Args: map[string]any{"uuid": deploymentUUID, "include_log_summary": true},
			Hint: "Poll status / failure summary",
		}},
	}}, nil
}

// x04bPublicID is new_public_id(): an uppercase ULID-like public identifier.
func x04bPublicID() string {
	return deploy.A09PublicID()
}

// x04bControl answers control.
func x04bControl(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	resourceType, ok, _ := args.String("resource")
	validResource := resourceType == "application" || resourceType == "database" || resourceType == "service" ||
		resourceType == "service_application" || resourceType == "service_database"
	if !ok || !validResource {
		return nil, fmt.Errorf("resource must be application, database, service, service_application, or service_database.")
	}
	action, ok, _ := args.String("action")
	if !ok || (action != "start" && action != "stop" && action != "restart") {
		return nil, fmt.Errorf("action must be start, stop, or restart.")
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	if action == "stop" && !args.Bool("confirm") {
		return nil, fmt.Errorf("stop requires confirm=true.")
	}

	if resourceType == "service_application" || resourceType == "service_database" {
		serviceUUID, err := x04bStringArg(args, "service_uuid")
		if err != nil {
			return nil, fmt.Errorf("service_uuid argument is required for %s.", resourceType)
		}
		path := "services/" + serviceUUID + "/applications/" + uuid + "/" + action
		if resourceType == "service_database" {
			path = "services/" + serviceUUID + "/databases/" + uuid + "/" + action
		}
		request := mcp.X04BRequestFromContext(ctx)
		var handler = services.ApplicationsStart
		switch {
		case resourceType == "service_database" && action == "start":
			handler = services.DatabasesStart
		case resourceType == "service_database" && action == "stop":
			handler = services.DatabasesStop
		case resourceType == "service_database" && action == "restart":
			handler = services.DatabasesRestart
		case action == "stop":
			handler = services.ApplicationsStop
		case action == "restart":
			handler = services.ApplicationsRestart
		}
		status, body, err := x04bCallRest(request, handler, "POST", path, "/"+path, map[string]string{
			"service_uuid": serviceUUID, "uuid": uuid,
		}, map[string]any{})
		if err != nil {
			return nil, err
		}
		decoded, _ := body.(map[string]any)
		if status >= 400 {
			message := "Request failed."
			if text, ok := decoded["message"].(string); ok && text != "" {
				message = text
			}

			return nil, fmt.Errorf("%s", message)
		}

		return &mcp.Result{Data: map[string]any{
			"ok": true, "resource": resourceType, "uuid": uuid, "service_uuid": serviceUUID,
			"action": action, "message": decoded["message"],
		}}, nil
	}

	resource, err := x04TeamResource(ctx, teamID, resourceType, uuid)
	if err != nil {
		return nil, err
	}

	message := ""
	switch resourceType {
	case "application":
		application, _ := resource.(*models.Application)
		if action == "stop" {
			request := mcp.X04BRequestFromContext(ctx)
			status, body, err := x04bCallRest(request, applications.Stop, "POST", "applications/{uuid}/stop", "/applications/{uuid}/stop", map[string]string{"uuid": uuid}, map[string]any{})
			if err != nil {
				return nil, err
			}
			if status >= 400 {
				return nil, fmt.Errorf("%s", x04bMessageOf(body))
			}
			message = "Application stopping request queued."
		} else {
			result, err := deploy.A09QueueApplication(ctx, application, deploy.A09QueueOptions{
				DeploymentUUID: x04bPublicID(),
				ForceRebuild:   false,
				IsAPI:          true,
				RestartOnly:    action == "restart",
			})
			if err != nil {
				return nil, err
			}
			if result.Status == "skipped" || result.Status == "queue_full" {
				message = result.Message
			} else if action == "restart" {
				message = "Restart request queued."
			} else {
				message = "Deployment request queued."
			}
		}
	case "database":
		request := mcp.X04BRequestFromContext(ctx)
		var handler = databases.A11bStart
		switch action {
		case "stop":
			handler = databases.A11bStop
		case "restart":
			handler = databases.A11bRestart
		}
		status, body, err := x04bCallRest(request, handler, "POST", "databases/{uuid}/"+action, "/databases/{uuid}/"+action, map[string]string{"uuid": uuid}, map[string]any{})
		if err != nil {
			return nil, err
		}
		if status >= 400 {
			return nil, fmt.Errorf("%s", x04bMessageOf(body))
		}
		switch action {
		case "stop":
			message = "Database stopping request queued."
		case "restart":
			message = "Database restart request queued."
		default:
			message = "Database starting request queued."
		}
	case "service":
		request := mcp.X04BRequestFromContext(ctx)
		var handler = services.Deploy
		switch action {
		case "stop":
			handler = services.Stop
		case "restart":
			handler = services.Restart
		}
		status, body, err := x04bCallRest(request, handler, "POST", "services/{uuid}/"+action, "/services/{uuid}/"+action, map[string]string{"uuid": uuid}, map[string]any{})
		if err != nil {
			return nil, err
		}
		if status >= 400 {
			return nil, fmt.Errorf("%s", x04bMessageOf(body))
		}
		switch action {
		case "stop":
			message = "Service stopping request queued."
		case "restart":
			message = "Service restart request queued."
		default:
			message = "Service starting request queued."
		}
	}

	audit.Log(ctx, "mcp.control", map[string]any{
		"team_id": teamID, "resource": resourceType, "action": action, "resource_uuid": uuid,
	}, models.AuditLevelInfo)

	return &mcp.Result{Data: map[string]any{
		"ok": true, "resource": resourceType, "uuid": uuid, "action": action, "message": message,
	}}, nil
}

func x04bMessageOf(body any) string {
	decoded, _ := body.(map[string]any)
	if decoded == nil {
		return "Request failed."
	}
	if text, ok := decoded["message"].(string); ok && text != "" {
		return text
	}

	return "Request failed."
}

// x04bGetLogs answers get_logs.
func x04bGetLogs(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	resourceType, ok, _ := args.String("resource")
	if !ok {
		return nil, fmt.Errorf("resource must be one of: application, database, service, service_application, service_database.")
	}
	uuid, err := x04bStringArg(args, "uuid")
	if err != nil {
		return nil, err
	}
	lines, err := args.Int("lines", 100)
	if err != nil {
		return nil, err
	}
	if lines < 1 {
		lines = 100
	}
	if lines > 500 {
		lines = 500
	}
	showTimestamps := args.Bool("show_timestamps")

	server, container, status, failure, err := x04bLogTarget(ctx, teamID, resourceType, uuid, args)
	if err != nil {
		return nil, err
	}
	if failure != nil {
		return &mcp.Result{Data: failure}, nil
	}

	executor, err := x04bServerExecutor(ctx, server)
	if err != nil {
		return nil, err
	}
	command := docker.ContainerLogsCommand(server.IsSwarm(), container, lines, showTimestamps)
	output, err := executor.Execute(ctx, []string{command}, serverops.ExecOptions{})
	if err != nil {
		return &mcp.Result{Data: x04bLogFailure(ctx, "log_fetch_failed", "Could not read the container logs.", resourceType, uuid, status, server, nil)}, nil
	}

	return &mcp.Result{Data: map[string]any{
		"ok": true, "resource": resourceType, "uuid": uuid, "lines": lines,
		"logs": scheduledjobs.Secrets{}.Redact(output), "redacted": true,
	}}, nil
}

// x04bLogTarget resolves the server and container of a log resource, or the
// failure payload the tool answers instead.
func x04bLogTarget(ctx context.Context, teamID int64, resourceType, uuid string, args mcp.Args) (*models.Server, string, string, map[string]any, error) {
	switch resourceType {
	case "application", "database", "service":
		resource, err := x04TeamResource(ctx, teamID, resourceType, uuid)
		if err != nil {
			return nil, "", "", nil, err
		}
		server, err := x04bServerOfResource(ctx, resource)
		if err != nil {
			return nil, "", "", nil, err
		}
		status := resource.ResourceStatus()
		if server == nil {
			return nil, "", status, x04bLogFailure(ctx, "no_server", "Resource has no server destination; cannot fetch logs.", resourceType, uuid, status, nil, nil), nil
		}
		if !x04bServerReachable(server) {
			return server, "", status, x04bLogFailure(ctx, "server_unreachable", "Destination server is not reachable from Coolify; cannot fetch live logs.", resourceType, uuid, status, server, nil), nil
		}
		if status != "" && !strings.HasPrefix(strings.ToLower(status), "running") {
			return server, "", status, x04bLogFailure(ctx, "not_running", "Resource is not running; live container logs are unavailable.", resourceType, uuid, status, server, nil), nil
		}

		container, found, err := x04bContainerOf(ctx, server, resourceType, uuid)
		if err != nil {
			return nil, "", "", nil, err
		}
		if !found {
			return server, "", status, x04bLogFailure(ctx, "not_running", "Resource has no running containers.", resourceType, uuid, status, server, nil), nil
		}

		return server, container, status, nil, nil
	case "service_application", "service_database":
		serviceUUID, _, _ := args.String("parent_uuid")
		var app *models.ServiceApplication
		var database *models.ServiceDatabase
		var service *models.Service
		var err error
		if resourceType == "service_application" {
			app, service, err = x04bServiceChildApplication(ctx, teamID, serviceUUID, uuid)
			if app != nil {
				uuid = app.UUID
			}
		} else {
			database, service, err = x04bServiceChildDatabase(ctx, teamID, serviceUUID, uuid)
			if database != nil {
				uuid = database.UUID
			}
		}
		if err != nil {
			return nil, "", "", nil, err
		}
		server := service.Server
		if server == nil {
			loaded, err := model.Query[models.Server]().WhereEq("id", service.ServerID).First(ctx)
			if err == nil {
				server = &loaded
			}
		}
		if server == nil {
			return nil, "", "", x04bLogFailure(ctx, "no_server", "Service child has no server.", resourceType, uuid, "", nil, nil), nil
		}
		name := ""
		status := ""
		if app != nil {
			name, status = app.Name, app.Status
		} else if database != nil {
			name, status = database.Name, database.Status
		}
		container := name + "-" + service.UUID

		return server, container, status, nil, nil
	}

	return nil, "", "", nil, fmt.Errorf("resource must be one of: application, database, service, service_application, service_database.")
}

// x04bServerOfResource returns the server a resource runs on.
func x04bServerOfResource(ctx context.Context, resource models.Resource) (*models.Server, error) {
	switch typed := resource.(type) {
	case *models.Application:
		return typed.DestinationServer(ctx)
	case *models.Service:
		if typed.ServerID == nil {
			return nil, nil
		}
		server, err := model.Query[models.Server]().WhereEq("id", *typed.ServerID).First(ctx)
		if db.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}

		return &server, nil
	}

	destinationType, destinationID, ok := x04bResourceDestination(resource)
	if !ok {
		return nil, nil
	}

	return x04bServerOfDestination(ctx, destinationType, destinationID)
}

// x04bResourceDestination reads the destination columns of a standalone
// database through a type switch.
func x04bResourceDestination(resource models.Resource) (string, int64, bool) {
	switch database := resource.(type) {
	case *models.StandalonePostgresql:
		return database.DestinationType, database.DestinationID, true
	case *models.StandaloneMysql:
		return database.DestinationType, database.DestinationID, true
	case *models.StandaloneMariadb:
		return database.DestinationType, database.DestinationID, true
	case *models.StandaloneMongodb:
		return database.DestinationType, database.DestinationID, true
	case *models.StandaloneRedis:
		return database.DestinationType, database.DestinationID, true
	case *models.StandaloneKeydb:
		return database.DestinationType, database.DestinationID, true
	case *models.StandaloneDragonfly:
		return database.DestinationType, database.DestinationID, true
	case *models.StandaloneClickhouse:
		return database.DestinationType, database.DestinationID, true
	case *models.StandaloneSqlite:
		return database.DestinationType, database.DestinationID, true
	}

	return "", 0, false
}

func x04bServerOfDestination(ctx context.Context, destinationType string, destinationID int64) (*models.Server, error) {
	if destinationType == models.StandaloneDockerMorphName {
		destination, err := model.Query[models.StandaloneDocker]().WhereEq("id", destinationID).First(ctx)
		if err != nil {
			return nil, nil
		}
		server, err := model.Query[models.Server]().WhereEq("id", destination.ServerID).First(ctx)
		if err != nil {
			return nil, nil
		}

		return &server, nil
	}
	destination, err := model.Query[models.SwarmDocker]().WhereEq("id", destinationID).First(ctx)
	if err != nil {
		return nil, nil
	}
	server, err := model.Query[models.Server]().WhereEq("id", destination.ServerID).First(ctx)
	if err != nil {
		return nil, nil
	}

	return &server, nil
}

func x04bServerReachable(server *models.Server) bool {
	return server.Settings == nil || server.Settings.IsReachable
}

// x04bContainerOf returns the running container of an application, database,
// or service.
func x04bContainerOf(ctx context.Context, server *models.Server, resourceType, uuid string) (string, bool, error) {
	target, err := containerfiles.TargetForServer(ctx, server)
	if err != nil {
		return "", false, err
	}
	commands := docker.DockerPsByOwnerCommands(resourceType, uuid, nil, "{{json .}}", true, nil)
	output, err := ssh.NewRunner(ssh.DefaultOptions()).Run(ctx, target, commands, ssh.RunOptions{})
	if err != nil {
		return "", false, fmt.Errorf("list the containers of %s %q: %w", resourceType, uuid, err)
	}
	for _, line := range strings.Split(output.Stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var container struct {
			ID    string `json:"ID"`
			State string `json:"State"`
		}
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			continue
		}
		if container.ID == "" {
			continue
		}
		if container.State != "" && container.State != "running" {
			continue
		}

		return container.ID, true, nil
	}

	return "", false, nil
}

func x04bLogFailure(ctx context.Context, reason, message, resourceType, uuid, status string, server *models.Server, choices []map[string]any) map[string]any {
	next := []mcp.Action{
		{Tool: "list_unhealthy_resources", Args: map[string]any{}, Hint: "See all unhealthy resources"},
		{Tool: "list_deployments", Args: map[string]any{}, Hint: "Check deploy history"},
	}
	if resourceType == "application" {
		next[1].Args = map[string]any{"application_uuid": uuid}
		next = append(next,
			mcp.Action{Tool: "get_application", Args: map[string]any{"uuid": uuid}, Hint: "Refresh application status"},
			mcp.Action{Tool: "get_deployment", Args: map[string]any{"uuid": "{deployment_uuid}", "include_log_summary": true}, Hint: "If a failed deploy exists, use its UUID"},
		)
	} else if resourceType == "database" {
		next = append(next,
			mcp.Action{Tool: "get_database", Args: map[string]any{"uuid": uuid}, Hint: "Refresh database status"},
		)
	} else if resourceType == "service" {
		next = append(next,
			mcp.Action{Tool: "get_service", Args: map[string]any{"uuid": uuid}, Hint: "Refresh service status"},
		)
	}
	actor, _ := mcp.ActorFrom(ctx)
	if actor.Can("deploy") {
		next = append(next, mcp.Action{Tool: "control", Args: map[string]any{"resource": resourceType, "action": "start", "uuid": uuid}, Hint: "Start if token has deploy ability"})
	}

	serverMeta := any(nil)
	if server != nil {
		serverMeta = map[string]any{"uuid": server.UUID, "name": server.Name, "is_reachable": x04bServerReachable(server)}
	}

	payload := map[string]any{
		"ok": false, "reason": reason, "message": message, "resource": resourceType,
		"uuid": uuid, "status": status, "server": serverMeta, "next_tools": next,
	}
	if len(choices) > 0 {
		payload["choices"] = choices
	}

	return payload
}
