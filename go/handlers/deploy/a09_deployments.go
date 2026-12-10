package deploy

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/jobs"
	"app/models"
	"app/policies"
)

// List answers GET /api/v1/deployments with the running deployments of the
// token team, oldest first.
func List(r *web.Request) *web.Response {
	teamID, failure := a09TeamID(r)
	if failure != nil {
		return failure
	}

	applicationIDs, err := models.ApplicationIDsOwnedByTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if len(applicationIDs) == 0 {
		return web.JSON([]map[string]any{})
	}

	query := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("application_id", applicationIDs).
		WhereIn("status", []string{string(models.DeploymentInProgress), string(models.DeploymentQueued)})

	user := models.CurrentUser(r.Context())
	wholeTeam, err := policies.NewResolver(r.Context()).CoversWholeTeam(r.Context(), user, teamID)
	if err != nil {
		return web.Fail(fmt.Errorf("resolve the access of user %d in team %d: %w", user.ID, teamID, err))
	}
	if !wholeTeam {
		visible, err := models.ApplicationsOwnedByTeam(teamID).Pluck[int64](r.Context(), "id")
		if err != nil {
			return web.Fail(fmt.Errorf("list the visible applications of team %d: %w", teamID, err))
		}
		visibleIDs := make([]string, 0, len(visible))
		for _, id := range visible {
			visibleIDs = append(visibleIDs, strconv.FormatInt(id, 10))
		}
		if len(visibleIDs) == 0 {
			return web.JSON([]map[string]any{})
		}
		query = query.WhereIn("application_id", visibleIDs)
	}

	deployments, err := query.OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the deployments of team %d: %w", teamID, err))
	}

	payload := make([]map[string]any, 0, len(deployments))
	for index := range deployments {
		application, err := a09ApplicationOfDeployment(r, &deployments[index])
		if err != nil {
			return web.Fail(err)
		}
		includeLogs, err := a09RequestCanReadSecrets(r, application)
		if err != nil {
			return web.Fail(err)
		}
		payload = append(payload, a09DeploymentPayload(&deployments[index], includeLogs))
	}

	return web.JSON(payload)
}

// Show answers GET /api/v1/deployments/{uuid} with one deployment of the token
// team.
func Show(r *web.Request) *web.Response {
	teamID, failure := a09TeamID(r)
	if failure != nil {
		return failure
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return web.JSON(map[string]any{"message": "UUID is required."}).WithStatus(http.StatusBadRequest)
	}

	deployment, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("deployment_uuid", uuid).First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Deployment not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find deployment %s: %w", uuid, err))
	}

	applicationID, err := strconv.ParseInt(deployment.ApplicationID, 10, 64)
	if err != nil {
		return web.JSON(map[string]any{"message": "Deployment not found."}).WithStatus(http.StatusNotFound)
	}
	application, notFound, err := a09ApplicationInTeam(r, applicationID, teamID, false)
	if err != nil {
		return web.Fail(err)
	}
	if notFound {
		return web.JSON(map[string]any{"message": "Deployment not found."}).WithStatus(http.StatusNotFound)
	}

	includeLogs, err := a09RequestCanReadSecrets(r, application)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a09DeploymentPayload(&deployment, includeLogs))
}

// Cancel answers POST /api/v1/deployments/{uuid}/cancel.
func Cancel(r *web.Request) *web.Response {
	teamID, failure := a09TeamID(r)
	if failure != nil {
		return failure
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return web.JSON(map[string]any{"message": "UUID is required."}).WithStatus(http.StatusBadRequest)
	}

	deployment, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("deployment_uuid", uuid).First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Deployment not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find deployment %s: %w", uuid, err))
	}

	applicationID, err := strconv.ParseInt(deployment.ApplicationID, 10, 64)
	if err != nil {
		return web.JSON(map[string]any{"message": "Deployment not found."}).WithStatus(http.StatusNotFound)
	}
	// A soft-deleted application stays reachable, so an in-flight deployment of
	// a resource that is being deleted can still be cancelled.
	application, notFound, err := a09ApplicationInTeam(r, applicationID, teamID, true)
	if err != nil {
		return web.Fail(err)
	}
	if notFound {
		return web.JSON(map[string]any{"message": "Deployment not found."}).WithStatus(http.StatusNotFound)
	}

	user := models.CurrentUser(r.Context())
	wholeTeam, err := policies.NewResolver(r.Context()).CoversWholeTeam(r.Context(), user, teamID)
	if err != nil {
		return web.Fail(fmt.Errorf("resolve the access of user %d in team %d: %w", user.ID, teamID, err))
	}
	if !wholeTeam {
		if err := auth.Authorize(r.Context(), policies.DeployApplication(application)); err != nil {
			return web.Fail(err)
		}
	}

	cancellable := []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)}
	if !a09ContainsString(cancellable, string(deployment.Status)) {
		return web.JSON(map[string]any{
			"message": "Deployment cannot be cancelled. Current status: " + string(deployment.Status),
		}).WithStatus(http.StatusBadRequest)
	}

	updated, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("id", deployment.ID).
		WhereIn("status", cancellable).
		Update(r.Context(), db.Values{
			"status":      string(models.DeploymentCancelledByUser),
			"finished_at": time.Now().UTC(),
		})
	if err != nil {
		return web.JSON(map[string]any{
			"message": "Failed to cancel deployment: " + err.Error(),
		}).WithStatus(http.StatusInternalServerError)
	}
	if updated != 1 {
		current, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("id", deployment.ID).First(r)
		if err != nil {
			return web.Fail(fmt.Errorf("reload deployment %d: %w", deployment.ID, err))
		}

		return web.JSON(map[string]any{
			"message": "Deployment cannot be cancelled. Current status: " + string(current.Status),
		}).WithStatus(http.StatusBadRequest)
	}
	deployment.Status = models.DeploymentCancelledByUser

	if err := a09AppendDeploymentLog(r, &deployment, "Deployment cancelled by user via API.", "stderr"); err != nil {
		return web.Fail(err)
	}

	// The query update above fires no model event, so queue the GitHub sync
	// here, as the PHP controller does. A cleanup failure must not undo the
	// cancel.
	if err := jobs.H01DispatchGithubDeploymentSync(r.Context(), &deployment); err != nil {
		slog.WarnContext(r.Context(), "could not queue the GitHub deployment sync of a cancelled deployment", "deployment_uuid", deployment.DeploymentUUID, "error", err)
	}
	if err := jobs.E01BCleanupCancelledDeployment(r.Context(), &deployment, teamID); err != nil {
		slog.WarnContext(r.Context(), "could not clean up the cancelled deployment", "deployment_uuid", deployment.DeploymentUUID, "error", err)
	}
	finishedServerID := int64(0)
	if deployment.ServerID != nil {
		finishedServerID = int64(*deployment.ServerID)
	}
	if err := jobs.E01BStartQueuedDeployments(r.Context(), application.ID, finishedServerID); err != nil {
		slog.WarnContext(r.Context(), "could not start the next queued deployment after a cancel", "application_id", application.ID, "error", err)
	}

	audit.LogRequest(r, "api.deployment.cancelled", map[string]any{
		"team_id":          teamID,
		"deployment_uuid":  deployment.DeploymentUUID,
		"application_id":   deployment.ApplicationID,
		"application_uuid": application.UUID,
		"server_id":        deployment.ServerID,
	}, "")

	return web.JSON(map[string]any{
		"message":         "Deployment cancelled successfully.",
		"deployment_uuid": deployment.DeploymentUUID,
		"status":          string(deployment.Status),
	})
}

// ApplicationDeployments answers GET /api/v1/deployments/applications/{uuid}.
func ApplicationDeployments(r *web.Request) *web.Response {
	skip, take, errors := a09Pagination(r)
	if len(errors) > 0 {
		return a09ValidationFailed(errors)
	}

	teamID, failure := a09TeamID(r)
	if failure != nil {
		return failure
	}

	uuid := r.PathValue("uuid")
	if uuid == "" {
		return web.JSON(map[string]any{"message": "Application uuid is required"}).WithStatus(http.StatusBadRequest)
	}

	application, err := models.ApplicationsOwnedByTeam(teamID).WhereEq("uuid", uuid).First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Application not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find application %s: %w", uuid, err))
	}

	if err := auth.Authorize(r.Context(), policies.ViewApplication(&application)); err != nil {
		return web.Fail(err)
	}

	count, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(application.ID)).
		Count(r)
	if err != nil {
		return web.Fail(fmt.Errorf("count the deployments of application %s: %w", uuid, err))
	}

	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(application.ID)).
		OrderByDesc("created_at").
		OrderByDesc("id").
		Offset(skip).
		Limit(take).
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the deployments of application %s: %w", uuid, err))
	}

	includeLogs, err := a09RequestCanReadSecrets(r, &application)
	if err != nil {
		return web.Fail(err)
	}
	rows := make([]map[string]any, 0, len(deployments))
	for index := range deployments {
		rows = append(rows, a09DeploymentPayload(&deployments[index], includeLogs))
	}

	return web.JSON(map[string]any{
		"count":       count,
		"deployments": rows,
	})
}

// a09ApplicationOfDeployment loads the application of a deployment, or nil
// when the application is gone.
func a09ApplicationOfDeployment(r *web.Request, deployment *models.ApplicationDeploymentQueue) (*models.Application, error) {
	id, err := strconv.ParseInt(deployment.ApplicationID, 10, 64)
	if err != nil {
		return nil, nil
	}
	application, err := model.Query[models.Application]().With("environment.project").WhereEq("id", id).WhereNull("deleted_at").First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load application %d: %w", id, err)
	}

	return &application, nil
}

// a09ApplicationInTeam loads an application of the team. withTrashed keeps a
// soft-deleted row, as the cancel path does.
func a09ApplicationInTeam(r *web.Request, id, teamID int64, withTrashed bool) (*models.Application, bool, error) {
	query := model.Query[models.Application]().
		WhereEq("id", id).
		WhereRelationEq("environment.project.team", "id", teamID)
	if !withTrashed {
		query = query.WhereNull("deleted_at")
	}
	application, err := query.First(r)
	if db.IsNotFound(err) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("find application %d of team %d: %w", id, teamID, err)
	}

	return &application, false, nil
}

// a09AppendDeploymentLog appends one entry to the deployment logs, as
// addLogEntry() does.
func a09AppendDeploymentLog(r *web.Request, deployment *models.ApplicationDeploymentQueue, output, kind string) error {
	entries := []map[string]any{}
	if deployment.Logs != nil && *deployment.Logs != "" {
		if err := json.Unmarshal([]byte(*deployment.Logs), &entries); err != nil {
			return fmt.Errorf("decode the logs of deployment %s: %w", deployment.DeploymentUUID, err)
		}
	}
	entries = append(entries, map[string]any{
		"command":   nil,
		"output":    output,
		"type":      kind,
		"timestamp": time.Now().UTC().Format("2006-01-02T15:04:05.000000Z"),
		"hidden":    false,
		"batch":     1,
		"order":     len(entries) + 1,
	})
	encoded, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("encode the logs of deployment %s: %w", deployment.DeploymentUUID, err)
	}
	logs := string(encoded)
	if _, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("id", deployment.ID).
		Update(r.Context(), db.Values{"logs": logs, "current_process_id": nil}); err != nil {
		return fmt.Errorf("append a log entry to deployment %s: %w", deployment.DeploymentUUID, err)
	}
	deployment.Logs = &logs
	deployment.CurrentProcessID = nil

	return nil
}

func a09ContainsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}
