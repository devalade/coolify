package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/mcp"
	"app/models"
)

// x04DeploymentLogSummaryLines is the log tail a get_deployment summary
// carries: 40 lines by default, 100 at most.
const (
	x04DeploymentDefaultLogLines = 40
	x04DeploymentMaxLogLines     = 100
)

// x04ListDeployments answers list_deployments. Without an application it lists
// the in-progress and queued deployments of the team; with one, the deployment
// history of that application.
func x04ListDeployments(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}
	paged, err := args.Page()
	if err != nil {
		return nil, err
	}

	applicationUUID, hasApplication, applicationOK := args.String("application_uuid")
	if hasApplication && !applicationOK {
		return nil, fmt.Errorf("application_uuid must be a non-empty string.")
	}

	if hasApplication {
		application, err := model.Query[models.Application]().
			WhereRelationEq("environment.project.team", "id", teamID).
			WhereEq("uuid", applicationUUID).
			WhereNull("deleted_at").
			First(ctx)
		if db.IsNotFound(err) {
			return nil, fmt.Errorf("Application [%s] not found.", applicationUUID)
		}
		if err != nil {
			return nil, fmt.Errorf("load application %q: %w", applicationUUID, err)
		}

		deployments, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("application_id", strconv.FormatInt(application.ID, 10)).
			OrderByDesc("created_at").
			Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("list the deployments of application %q: %w", applicationUUID, err)
		}

		total := len(deployments)
		summaries := make([]map[string]any, 0, paged.PerPage)
		for _, deployment := range deployments[x04PageStart(paged, total):x04PageEnd(paged, total)] {
			summaries = append(summaries, x04DeploymentSummary(deployment, application.UUID))
		}

		return &mcp.Result{
			Data:       summaries,
			Pagination: paged.Meta("list_deployments", total, map[string]any{"application_uuid": applicationUUID}),
		}, nil
	}

	status, hasStatus, statusOK := args.String("status")
	if hasStatus && !statusOK {
		return nil, fmt.Errorf("status must be a non-empty string.")
	}

	applications, err := models.ApplicationsOwnedByTeam(teamID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the applications of team %d: %w", teamID, err)
	}
	applicationIDs := make([]string, 0, len(applications))
	names := make(map[string]string, len(applications))
	for _, application := range applications {
		id := strconv.FormatInt(application.ID, 10)
		applicationIDs = append(applicationIDs, id)
		names[id] = application.UUID
	}

	query := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("application_id", applicationIDs).
		OrderByDesc("id")

	statuses := []string{string(models.DeploymentInProgress), string(models.DeploymentQueued)}
	if status == "all" {
		statuses = nil
	} else if status != "" {
		statuses = []string{status}
	}
	if len(statuses) > 0 {
		query = query.WhereIn("status", statuses)
	}

	deployments, err := query.Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the deployments of team %d: %w", teamID, err)
	}

	total := len(deployments)
	summaries := make([]map[string]any, 0, paged.PerPage)
	for _, deployment := range deployments[x04PageStart(paged, total):x04PageEnd(paged, total)] {
		summaries = append(summaries, x04DeploymentSummary(deployment, names[strings.TrimSpace(deployment.ApplicationID)]))
	}

	return &mcp.Result{
		Data:       summaries,
		Pagination: paged.Meta("list_deployments", total, mcp.Filter(map[string]any{"status": status})),
	}, nil
}

// x04GetDeployment answers get_deployment: one deployment of a team
// application, with a capped and redacted log summary when the token may read
// secrets.
func x04GetDeployment(ctx context.Context, args mcp.Args) (*mcp.Result, error) {
	teamID, err := x04TeamID(ctx)
	if err != nil {
		return nil, err
	}

	includeSummary := args.Bool("include_log_summary")
	if includeSummary {
		actor, _ := mcp.ActorFrom(ctx)
		if !actor.Can("read:sensitive") {
			return nil, fmt.Errorf("Missing required permissions: read:sensitive")
		}
	}

	uuid, ok, _ := args.String("uuid")
	if !ok {
		return nil, fmt.Errorf("uuid argument is required.")
	}

	deployment, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("deployment_uuid", uuid).First(ctx)
	if db.IsNotFound(err) {
		return nil, fmt.Errorf("Deployment [%s] not found.", uuid)
	}
	if err != nil {
		return nil, fmt.Errorf("load deployment %q: %w", uuid, err)
	}

	applicationID, parseErr := strconv.ParseInt(strings.TrimSpace(deployment.ApplicationID), 10, 64)
	if parseErr != nil {
		return nil, fmt.Errorf("Deployment [%s] not found.", uuid)
	}

	// A deployment of an application that was deleted mid-deploy stays
	// inspectable, so the lookup does not filter deleted_at, as the PHP tool
	// reads it with withTrashed().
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

	data := map[string]any{
		"deployment_uuid":           deployment.DeploymentUUID,
		"application_uuid":          application.UUID,
		"application_name":          deployment.ApplicationName,
		"server_name":               deployment.ServerName,
		"status":                    deployment.Status,
		"commit":                    deployment.Commit,
		"commit_message":            deployment.CommitMessage,
		"pull_request_id":           deployment.PullRequestID,
		"force_rebuild":             deployment.ForceRebuild,
		"is_webhook":                deployment.IsWebhook,
		"is_api":                    deployment.IsAPI,
		"is_mcp":                    deployment.IsMcp,
		"restart_only":              deployment.RestartOnly,
		"rollback":                  deployment.Rollback,
		"git_type":                  deployment.GitType,
		"deployment_url":            deployment.DeploymentURL,
		"docker_registry_image_tag": deployment.DockerRegistryImageTag,
		"created_at":                deployment.CreatedAt,
		"updated_at":                deployment.UpdatedAt,
		"finished_at":               deployment.FinishedAt,
	}

	scrubbed, _ := mcp.ScrubSensitive(data).(map[string]any)

	if includeSummary {
		lines, err := args.Int("log_lines", x04DeploymentDefaultLogLines)
		if err != nil {
			return nil, err
		}
		if lines < 1 {
			lines = 1
		}
		if lines > x04DeploymentMaxLogLines {
			lines = x04DeploymentMaxLogLines
		}
		scrubbed["log_summary"] = x04DeploymentLogSummary(deployment.Logs, lines)
	}

	return &mcp.Result{
		Data:    scrubbed,
		Actions: x04ActionsForDeployment(uuid, application.UUID),
	}, nil
}

func x04DeploymentSummary(deployment models.ApplicationDeploymentQueue, applicationUUID string) map[string]any {
	return map[string]any{
		"deployment_uuid":  deployment.DeploymentUUID,
		"application_uuid": applicationUUID,
		"application_name": deployment.ApplicationName,
		"server_name":      deployment.ServerName,
		"status":           deployment.Status,
		"commit":           deployment.Commit,
		"commit_message":   deployment.CommitMessage,
		"pull_request_id":  deployment.PullRequestID,
		"force_rebuild":    deployment.ForceRebuild,
		"is_webhook":       deployment.IsWebhook,
		"is_api":           deployment.IsAPI,
		"is_mcp":           deployment.IsMcp,
		"deployment_url":   deployment.DeploymentURL,
		"created_at":       deployment.CreatedAt,
		"updated_at":       deployment.UpdatedAt,
		"finished_at":      deployment.FinishedAt,
	}
}
