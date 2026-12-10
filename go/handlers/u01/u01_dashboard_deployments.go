package u01

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
)

// u01DashboardDeployments is the active and recent list of the dashboard.
func u01DashboardDeployments(ctx context.Context, teamID int64) (U01Deployments, error) {
	result := U01Deployments{Active: []U01Deployment{}, Recent: []U01Deployment{}}

	applicationIDs, err := models.ApplicationIDsOwnedByTeam(ctx, teamID)
	if err != nil {
		return result, err
	}
	if len(applicationIDs) == 0 {
		return result, nil
	}

	active, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("application_id", applicationIDs).
		WhereIn("status", []models.ApplicationDeploymentStatus{models.DeploymentInProgress, models.DeploymentQueued}).
		OrderBy("status").
		OrderBy("id").
		Limit(5).
		Get(ctx)
	if err != nil {
		return result, fmt.Errorf("list the active deployments of team %d: %w", teamID, err)
	}

	recent, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("application_id", applicationIDs).
		WhereNotIn("status", []models.ApplicationDeploymentStatus{models.DeploymentInProgress, models.DeploymentQueued}).
		OrderByDesc("id").
		Limit(5).
		Get(ctx)
	if err != nil {
		return result, fmt.Errorf("list the recent deployments of team %d: %w", teamID, err)
	}

	all := make([]models.ApplicationDeploymentQueue, 0, len(active)+len(recent))
	all = append(all, active...)
	all = append(all, recent...)
	paths, err := u01DeploymentPaths(ctx, all)
	if err != nil {
		return result, err
	}

	for index := range active {
		result.Active = append(result.Active, u01DeploymentOf(ctx, &active[index], paths))
	}
	for index := range recent {
		result.Recent = append(result.Recent, u01DeploymentOf(ctx, &recent[index], paths))
	}

	return result, nil
}

// u01DeploymentPaths maps an application id to "Project / environment".
func u01DeploymentPaths(ctx context.Context, deployments []models.ApplicationDeploymentQueue) (map[string]string, error) {
	paths := map[string]string{}
	applicationIDs := make([]int64, 0, len(deployments))
	for _, deployment := range deployments {
		if id, err := strconv.ParseInt(deployment.ApplicationID, 10, 64); err == nil {
			applicationIDs = append(applicationIDs, id)
		}
	}
	if len(applicationIDs) == 0 {
		return paths, nil
	}
	applications, err := model.Query[models.Application]().WhereIn("id", applicationIDs).With("environment.project").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the applications of the deployments: %w", err)
	}
	for _, application := range applications {
		if application.Environment == nil {
			continue
		}
		path := application.Environment.Name
		if application.Environment.Project != nil {
			path = application.Environment.Project.Name + " / " + application.Environment.Name
		}
		paths[strconv.FormatInt(application.ID, 10)] = path
	}

	return paths, nil
}

// u01DeploymentOf renders one deployment row.
func u01DeploymentOf(ctx context.Context, deployment *models.ApplicationDeploymentQueue, paths map[string]string) U01Deployment {
	label, kind := u01DeploymentStatusMeta(deployment)
	row := U01Deployment{
		ID:                 deployment.ID,
		ApplicationName:    u01String(deployment.ApplicationName),
		DeploymentUUID:     deployment.DeploymentUUID,
		DeploymentURL:      u01String(deployment.DeploymentURL),
		PullRequestID:      deployment.PullRequestID,
		ServerName:         u01String(deployment.ServerName),
		Status:             string(deployment.Status),
		StatusLabel:        label,
		StatusType:         kind,
		Spinning:           deployment.Status == models.DeploymentInProgress,
		Environment:        paths[deployment.ApplicationID],
		BlockedByImageScan: deployment.IsImageScanBlocked(),
	}
	if deployment.CreatedAt != nil {
		formatted := deployment.CreatedAt.Format(time.RFC3339)
		row.StartedAt = &formatted
		row.StartedForHumans = date.ForHumans(ctx, *deployment.CreatedAt)
	}
	if deployment.FinishedAt != nil {
		formatted := deployment.FinishedAt.Format(time.RFC3339)
		row.FinishedAt = &formatted
		row.FinishedForHumans = date.ForHumans(ctx, *deployment.FinishedAt)
	}

	return row
}

// u01DeploymentStatusMeta is the label and badge type of a deployment status.
func u01DeploymentStatusMeta(deployment *models.ApplicationDeploymentQueue) (string, string) {
	if deployment.IsImageScanBlocked() {
		return "Blocked", "error"
	}
	switch deployment.Status {
	case models.DeploymentFinished:
		return "Success", "success"
	case models.DeploymentInProgress:
		return "In progress", "warning"
	case models.DeploymentCancelledByUser:
		return "Cancelled", "neutral"
	case models.DeploymentQueued:
		return "Queued", "warning"
	case models.DeploymentFailed:
		return "Failed", "error"
	default:
		value := string(deployment.Status)
		if value == "" {
			return "Unknown", "neutral"
		}

		return strings.ToUpper(value[:1]) + value[1:], "neutral"
	}
}

// U01DeploymentsRefresh answers GET /dashboard/deployments, the poll of the
// active and recent deployment lists.
func U01DeploymentsRefresh(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return web.JSON(U01Deployments{Active: []U01Deployment{}, Recent: []U01Deployment{}})
	}
	wide, err := u01CoversWholeTeam(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !wide {
		return web.JSON(U01Deployments{Active: []U01Deployment{}, Recent: []U01Deployment{}})
	}
	deployments, err := u01DashboardDeployments(r.Context(), teamID)
	if err != nil {
		if u01ErrMissingTable(err) {
			return web.JSON(U01Deployments{Active: []U01Deployment{}, Recent: []U01Deployment{}})
		}
		return web.Fail(err)
	}

	return web.JSON(deployments)
}
