package applications

// U-05: the deployment logs page and its actions of
// App\Livewire\Project\Application\Deployment\Show and DeploymentNavbar.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/jobs"
	"app/models"
	"app/policies"
)

// u05DeploymentView is what the logs page receives besides the screen.
type u05DeploymentView struct {
	UUID               string            `json:"uuid"`
	Status             string            `json:"status"`
	StatusLabel        string            `json:"statusLabel"`
	StatusType         string            `json:"statusType"`
	IsImageScanBlocked bool              `json:"isImageScanBlocked"`
	SourceLabel        string            `json:"sourceLabel"`
	Commit             string            `json:"commit"`
	CommitShort        string            `json:"commitShort"`
	CommitMessage      string            `json:"commitMessage"`
	CommitURL          *string           `json:"commitUrl"`
	ServerName         string            `json:"serverName"`
	CreatedAt          *time.Time        `json:"createdAt"`
	FinishedAt         *time.Time        `json:"finishedAt"`
	Duration           string            `json:"duration"`
	PullRequestID      int32             `json:"pullRequestId"`
	IsDone             bool              `json:"isDone"`
	IsQueued           bool              `json:"isQueued"`
	Lines              []u05LogLine      `json:"lines"`
	ImageScanGate      *u05ImageScanGate `json:"imageScanGate"`
	CanCancel          bool              `json:"canCancel"`
	CanForceStart      bool              `json:"canForceStart"`
	CanDeployAnyway    bool              `json:"canDeployAnyway"`
	CanDownloadAllLogs bool              `json:"canDownloadAllLogs"`
	DebugEnabled       bool              `json:"debugEnabled"`
	CanToggleDebug     bool              `json:"canToggleDebug"`
}

// u05ImageScanGate is the gate result of a deployment that the image scan
// blocked or skipped.
type u05ImageScanGate struct {
	Result  map[string]any `json:"result"`
	Blocked bool           `json:"blocked"`
	Action  *string        `json:"action"`
}

// U05DeploymentShow answers GET .../deployment/{deployment_uuid} with the logs
// of one deployment.
func U05DeploymentShow(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	deployment, failure := u05DeploymentOf(r, page)
	if failure != nil {
		return failure
	}

	canUpdate, err := u05Allows(r, page, "update")
	if err != nil {
		return web.Fail(err)
	}
	canDeploy, err := u05Allows(r, page, "deploy")
	if err != nil {
		return web.Fail(err)
	}
	debugEnabled := canUpdate && page.Application.Settings != nil && page.Application.Settings.IsDebugEnabled
	lines, err := u05DecodeLogs(r.Context(), page.Application, deployment, debugEnabled)
	if err != nil {
		return web.Fail(err)
	}
	lines, err = u05RedactLogs(r.Context(), page.Application, deployment, lines)
	if err != nil {
		return web.Fail(err)
	}

	view := u05DeploymentViewOf(page.Application, deployment)
	if view.ServerName == "" && page.Server != nil {
		view.ServerName = page.Server.Name
	}
	view.Lines = lines
	view.IsDone = u05IsDone(deployment)
	view.IsQueued = deployment.Status == models.DeploymentQueued
	view.DebugEnabled = debugEnabled
	view.CanToggleDebug = canUpdate
	view.CanDownloadAllLogs = canUpdate
	running := deployment.Status == models.DeploymentQueued || deployment.Status == models.DeploymentInProgress
	view.CanCancel = canDeploy && running
	view.CanForceStart = canDeploy && deployment.Status == models.DeploymentQueued
	view.CanDeployAnyway = canUpdate && deployment.IsImageScanBlocked()
	if deployment.IsImageScanBlocked() || deployment.IsImageScanSkipped() {
		gate := &u05ImageScanGate{Blocked: deployment.IsImageScanBlocked()}
		if deployment.ScanGateResult != nil {
			gate.Result = deployment.ScanGateResult.V
		}
		view.ImageScanGate = gate
	}

	return inertia.Render("Project/Application/Deployment", inertia.Props{
		"screen":     page.Screen,
		"deployment": view,
	})
}

// u05DeploymentViewOf is the header and the toolbar values of one deployment.
func u05DeploymentViewOf(application *models.Application, deployment *models.ApplicationDeploymentQueue) u05DeploymentView {
	row := u05DeploymentRowOf(application, deployment)
	serverName := row.ServerName

	return u05DeploymentView{
		UUID:               row.UUID,
		Status:             row.Status,
		StatusLabel:        row.StatusLabel,
		StatusType:         row.StatusType,
		IsImageScanBlocked: row.IsImageScanBlocked,
		SourceLabel:        row.SourceLabel,
		Commit:             row.Commit,
		CommitShort:        row.CommitShort,
		CommitMessage:      row.CommitMessage,
		CommitURL:          row.CommitURL,
		ServerName:         serverName,
		CreatedAt:          row.CreatedAt,
		FinishedAt:         row.FinishedAt,
		Duration:           row.Duration,
		PullRequestID:      row.PullRequestID,
	}
}

// U05DeploymentCancel answers POST .../deployment/{deployment_uuid}/cancel.
func U05DeploymentCancel(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireDeploy(r, page); failure != nil {
		return failure
	}
	deployment, failure := u05DeploymentOf(r, page)
	if failure != nil {
		return failure
	}

	if err := model.Update(r, deployment, db.Values{"status": string(models.DeploymentCancelledByUser)}); err != nil {
		return web.Fail(fmt.Errorf("cancel deployment %s: %w", deployment.DeploymentUUID, err))
	}
	deployment.Status = models.DeploymentCancelledByUser
	if err := u05AppendLog(r, deployment, "Deployment cancelled by user.", "stderr"); err != nil {
		return web.Fail(err)
	}
	teamID := page.Project.TeamID
	if err := jobs.E01BCleanupCancelledDeployment(r.Context(), deployment, teamID); err != nil {
		u04FlashToast(r, "error", "The deployment is cancelled, but its helper container could not be removed.")
	}
	serverID := int64(0)
	if deployment.ServerID != nil {
		serverID = int64(*deployment.ServerID)
	}
	if err := jobs.E01BStartQueuedDeployments(r.Context(), page.Application.ID, serverID); err != nil {
		u04FlashToast(r, "error", "The deployment is cancelled, but the next queued deployment did not start.")
	}
	u04FlashToast(r, "success", "Deployment cancelled.")

	return web.Back()
}

// U05DeploymentForceStart answers POST .../deployment/{deployment_uuid}/force-start:
// start a queued deployment even when the queue would wait.
func U05DeploymentForceStart(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireDeploy(r, page); failure != nil {
		return failure
	}
	deployment, failure := u05DeploymentOf(r, page)
	if failure != nil {
		return failure
	}

	started, err := u05ForceStart(r, deployment)
	if err != nil {
		return web.Fail(err)
	}
	if !started {
		u04FlashToast(r, "info", "This deployment is no longer queued, so it was not started again.")
	} else {
		u04FlashToast(r, "success", "Deployment started.")
	}

	return web.Back()
}

// u05ForceStart moves a queued deployment to in progress and queues its job.
func u05ForceStart(r *web.Request, deployment *models.ApplicationDeploymentQueue) (bool, error) {
	updated, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("id", deployment.ID).
		WhereEq("status", string(models.DeploymentQueued)).
		Update(r.Context(), db.Values{"status": string(models.DeploymentInProgress)})
	if err != nil {
		return false, fmt.Errorf("force start deployment %s: %w", deployment.DeploymentUUID, err)
	}
	if updated != 1 {
		return false, nil
	}
	deployment.Status = models.DeploymentInProgress
	if err := jobs.E01BQueueDeploymentJob(r.Context(), deployment.ID); err != nil {
		return false, err
	}

	return true, nil
}

// U05DeploymentToggleDebug answers POST .../deployment/{deployment_uuid}/debug:
// show or hide the debug lines of the logs. The setting is the one of the
// application, as the PHP component toggles it.
func U05DeploymentToggleDebug(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	if page.Application.Settings == nil {
		return web.Fail(fmt.Errorf("application %d has no settings row", page.Application.ID))
	}
	enabled := !page.Application.Settings.IsDebugEnabled
	if err := model.Update(r, page.Application.Settings, db.Values{"is_debug_enabled": enabled}); err != nil {
		return web.Fail(fmt.Errorf("toggle the debug logs of application %d: %w", page.Application.ID, err))
	}
	page.Application.Settings.IsDebugEnabled = enabled

	return web.Back()
}

// U05DeploymentDeployAnyway answers POST .../deployment/{deployment_uuid}/deploy-anyway:
// queue the blocked commit again with the image scan gate bypassed.
func U05DeploymentDeployAnyway(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	deployment, failure := u05DeploymentOf(r, page)
	if failure != nil {
		return failure
	}
	if !deployment.IsImageScanBlocked() {
		u04FlashToast(r, "error", "This deployment was not blocked.")

		return web.Back()
	}

	var latest int64
	latestQuery := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(page.Application.ID)).
		WhereEq("pull_request_id", deployment.PullRequestID).
		WhereNe("status", string(models.DeploymentSkipped))
	latest, err := latestQuery.Max[int64](r.Context(), "id")
	if err != nil {
		return web.Fail(fmt.Errorf("read the newest deployment of application %d: %w", page.Application.ID, err))
	}
	if latest != deployment.ID {
		u04FlashToast(r, "error", "A newer deployment exists.")

		return web.Back()
	}

	var pinned *string
	if page.Application.BuildPack == models.BuildPackDockerImage && deployment.ScanGateResult != nil {
		if digest, ok := deployment.ScanGateResult.V["repo_digest"].(string); ok && digest != "" {
			pinned = &digest
		}
	}
	deploymentUUID, err := u05NewID()
	if err != nil {
		return web.Fail(err)
	}
	userID := page.User.ID
	result, err := u05QueueDeployment(r.Context(), page.Application, u05QueueOptions{
		DeploymentUUID:      deploymentUUID,
		PullRequestID:       deployment.PullRequestID,
		Commit:              deployment.Commit,
		GitType:             deployment.GitType,
		DockerRegistryTag:   deployment.DockerRegistryImageTag,
		ScanGateBypassedBy:  &userID,
		ScanGatePinnedImage: pinned,
	})
	if err != nil {
		return web.Fail(err)
	}
	if result != "queued" {
		u04FlashToast(r, "error", "Deploy did not start.")

		return web.Back()
	}
	u04FlashToast(r, "success", "Deploy started.")

	return web.Redirect(page.DeploymentHref(deploymentUUID))
}

// U05DeploymentDownloadLogs answers GET .../deployment/{deployment_uuid}/logs:
// every line, the debug ones included, with the secrets hidden.
func U05DeploymentDownloadLogs(r *web.Request) *web.Response {
	page, failure := u05Load(r)
	if failure != nil {
		return failure
	}
	if failure := u05RequireUpdate(r, page); failure != nil {
		return failure
	}
	deployment, failure := u05DeploymentOf(r, page)
	if failure != nil {
		return failure
	}
	lines, err := u05DecodeLogs(r.Context(), page.Application, deployment, true)
	if err != nil {
		return web.Fail(err)
	}
	lines, err = u05RedactLogs(r.Context(), page.Application, deployment, lines)
	if err != nil {
		return web.Fail(err)
	}

	return web.Text(u05AllLogsText(lines)).WithHeader(
		"Content-Disposition",
		`attachment; filename="deployment-`+deployment.DeploymentUUID+`-all-logs.txt"`,
	)
}

// u05AppendLog appends one entry to the deployment logs, as addLogEntry() does.
func u05AppendLog(r *web.Request, deployment *models.ApplicationDeploymentQueue, output, kind string) error {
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

// u05Allows checks one ability of the application.
func u05Allows(r *web.Request, page *u05Page, ability string) (bool, error) {
	switch strings.ToLower(ability) {
	case "update":
		return auth.Allows(r.Context(), page.User, policies.UpdateApplication(page.Application))
	case "deploy":
		return auth.Allows(r.Context(), page.User, policies.DeployApplication(page.Application))
	case "delete":
		return auth.Allows(r.Context(), page.User, policies.DeleteApplication(page.Application))
	}

	return false, fmt.Errorf("unknown application ability %q", ability)
}
