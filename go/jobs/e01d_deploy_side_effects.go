package jobs

// E-01d: the side effects of a finished deployment: the configuration snapshot
// it deployed, the deployments of the additional destinations, and the success
// or failure notification (one combined message for a multi-server deployment).

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/internal/deploy"
	"app/models"
	"app/notifications"
)

const e01dMultiServerQueuedTTL = 24 * time.Hour

// e01dAfterDeployment runs the side effects after the engine returned. A
// failure here is logged and never changes the recorded status.
func e01dAfterDeployment(ctx context.Context, view *e01bDeploymentView) {
	row := view.Queue.row
	status := view.Queue.Status()
	loaded, err := model.Query[models.Application]().
		With("settings", "environment.project", "additional_networks").
		Find(ctx, e01dApplicationID(row))
	if err != nil {
		slog.WarnContext(ctx, "could not load the application of a deployment for its side effects", "deployment_uuid", row.DeploymentUUID, "error", err)

		return
	}
	application := &loaded

	switch status {
	case deploy.StatusFinished:
		if err := e01dMarkConfigurationApplied(ctx, application, row); err != nil {
			slog.WarnContext(ctx, "could not store the deployment configuration", "deployment_uuid", row.DeploymentUUID, "error", err)
		}
		if row.ParentDeploymentUUID != nil && *row.ParentDeploymentUUID != "" {
			e01dSendMultiServerNotification(ctx, application, *row.ParentDeploymentUUID)

			return
		}
		queued := 0
		if !row.OnlyThisServer {
			queued, err = e01dDeployToAdditionalDestinations(ctx, view.Queue, application)
			if err != nil {
				slog.WarnContext(ctx, "could not queue the additional deployments", "deployment_uuid", row.DeploymentUUID, "error", err)
			}
		}
		if queued > 0 {
			if err := cache.Put(ctx, e01dMultiServerQueuedKey(row.DeploymentUUID), true, e01dMultiServerQueuedTTL); err != nil {
				slog.WarnContext(ctx, "could not mark the multi-server deployment", "deployment_uuid", row.DeploymentUUID, "error", err)
			}
			e01dSendMultiServerNotification(ctx, application, row.DeploymentUUID)

			return
		}
		e01dSendDeploymentNotification(ctx, application, row, row.DeploymentUUID, true)
	case deploy.StatusFailed:
		if row.ParentDeploymentUUID != nil && *row.ParentDeploymentUUID != "" {
			e01dSendMultiServerNotification(ctx, application, *row.ParentDeploymentUUID)

			return
		}
		e01dSendDeploymentNotification(ctx, application, row, row.DeploymentUUID, false)
	case deploy.StatusCancelled:
		if row.ParentDeploymentUUID != nil && *row.ParentDeploymentUUID != "" {
			e01dSendMultiServerNotification(ctx, application, *row.ParentDeploymentUUID)
		}
	}
}

func e01dApplicationID(row *models.ApplicationDeploymentQueue) int64 {
	var id int64
	_, _ = fmt.Sscan(row.ApplicationID, &id)

	return id
}

// e01dMarkConfigurationApplied is markDeploymentConfigurationApplied(): the
// snapshot, hash and diff of what the deployment deployed.
func e01dMarkConfigurationApplied(ctx context.Context, application *models.Application, row *models.ApplicationDeploymentQueue) error {
	appKey := e01dAppKey(ctx)
	snapshot, err := deploy.E01DConfigurationSnapshot(ctx, application, appKey)
	if err != nil {
		return err
	}
	hash := deploy.E01DSnapshotHash(snapshot)

	previous, err := e01dPreviousConfigurationSnapshot(ctx, application.ID, row.ID, row.PullRequestID)
	if err != nil {
		return err
	}
	var diff any
	if previous != nil {
		diff = deploy.E01DDiffSnapshots(deploy.E01DWithoutPreviewVolumes(previous, application.UUID), snapshot).ToArray()
	}

	values := db.Values{
		"configuration_hash":     hash,
		"configuration_snapshot": snapshot,
		"configuration_diff":     diff,
		"updated_at":             time.Now().UTC(),
	}
	if err := model.Update(ctx, row, values); err != nil {
		return fmt.Errorf("store the configuration of deployment %s: %w", row.DeploymentUUID, err)
	}
	if _, err := db.Table("applications").
		WhereEq("id", application.ID).
		Update(ctx, db.Values{"config_hash": hash, "updated_at": time.Now().UTC()}); err != nil {
		return fmt.Errorf("store the configuration hash of application %d: %w", application.ID, err)
	}
	application.ConfigHash = &hash

	return nil
}

// e01dPreviousConfigurationSnapshot is the snapshot of the deployment before
// this one, of the same pull request.
func e01dPreviousConfigurationSnapshot(ctx context.Context, applicationID, exceptID int64, pullRequestID int32) (map[string]any, error) {
	rows, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(applicationID)).
		WhereEq("status", string(models.DeploymentFinished)).
		WhereEq("pull_request_id", pullRequestID).
		WhereNe("id", exceptID).
		WhereNotNull("configuration_snapshot").
		OrderByDesc("created_at").
		OrderByDesc("id").
		Limit(1).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the previous configuration snapshot of application %d: %w", applicationID, err)
	}
	if len(rows) == 0 || rows[0].ConfigurationSnapshot == nil {
		return nil, nil
	}
	snapshot, ok := rows[0].ConfigurationSnapshot.Value.(map[string]any)
	if !ok {
		return nil, nil
	}

	return snapshot, nil
}

// e01dDeployToAdditionalDestinations is deploy_to_additional_destinations(): one
// deployment for each additional destination, on the same commit and image tag,
// linked to the parent deployment.
func e01dDeployToAdditionalDestinations(ctx context.Context, queueView *e01bDeploymentQueue, application *models.Application) (int, error) {
	row := queueView.row
	if row.PullRequestID != 0 {
		return 0, nil
	}
	if len(application.AdditionalNetworks) == 0 {
		return 0, nil
	}

	currentServer := e01dBoundServer(ctx, row)
	if currentServer != nil && currentServer.IsSwarm() {
		_ = queueView.AppendLog(deploy.LogEntry{Output: "Additional destinations are not supported in swarm mode.", Type: "stdout"})

		return 0, nil
	}

	currentDestination := int64(0)
	if row.DestinationID != nil && *row.DestinationID != "" {
		_, _ = fmt.Sscan(*row.DestinationID, &currentDestination)
	}
	mainServer := e01dMainServer(ctx, application)
	mainTeamID := int64(0)
	if mainServer != nil {
		mainTeamID = mainServer.TeamID
	} else if currentServer != nil {
		mainTeamID = currentServer.TeamID
	}
	environment := application.Environment
	projectUUID, environmentUUID := "", ""
	if environment != nil {
		environmentUUID = environment.UUID
		if environment.Project != nil {
			projectUUID = environment.Project.UUID
		}
	}
	deploymentPath := "/project/" + projectUUID + "/environment/" + environmentUUID +
		"/application/" + application.UUID + "/deployment/"

	queued := 0
	for index := range application.AdditionalNetworks {
		destination := &application.AdditionalNetworks[index]
		if destination.ID == currentDestination {
			return 0, nil
		}
		server, err := model.Find[models.Server](ctx, destination.ServerID)
		if err != nil {
			return queued, fmt.Errorf("load server %d of an additional destination: %w", destination.ServerID, err)
		}
		if server.TeamID != mainTeamID {
			_ = queueView.AppendLog(deploy.LogEntry{Output: "Skipping deployment to " + server.Name + ". Not in the same team?!", Type: "stdout"})

			continue
		}

		deploymentUUID := strings.ToLower(str.Random(24))
		serverID := int32(server.ID)
		destinationID := fmt.Sprint(destination.ID)
		child := models.ApplicationDeploymentQueue{
			ApplicationID:          row.ApplicationID,
			DeploymentUUID:         deploymentUUID,
			PullRequestID:          0,
			Commit:                 row.Commit,
			Status:                 models.DeploymentInProgress,
			IsWebhook:              row.IsWebhook,
			IsAPI:                  row.IsAPI,
			IsMcp:                  row.IsMcp,
			Rollback:               row.Rollback,
			ServerID:               &serverID,
			ApplicationName:        e01dStringPointer(application.Name),
			ServerName:             e01dStringPointer(server.Name),
			DockerRegistryImageTag: row.DockerRegistryImageTag,
			ParentDeploymentUUID:   e01dStringPointer(row.DeploymentUUID),
			OnlyThisServer:         false,
		}
		if application.DestinationID != nil {
			child.DestinationID = &destinationID
		}
		path := deploymentPath + deploymentUUID
		child.DeploymentURL = &path
		if err := model.Create(ctx, &child); err != nil {
			_ = queueView.AppendLog(deploy.LogEntry{Output: "Deployment to " + server.Name + " could not be started: " + err.Error(), Type: "stderr"})

			continue
		}
		if err := E01BQueueDeploymentJob(ctx, child.ID); err != nil {
			_ = queueView.AppendLog(deploy.LogEntry{Output: "Deployment to " + server.Name + " could not be started: " + err.Error(), Type: "stderr"})
			queued++

			continue
		}
		queued++
		_ = queueView.AppendLog(deploy.LogEntry{Output: "Deployment to " + server.Name + ". Logs: " + path, Type: "stdout"})
	}

	return queued, nil
}

func e01dBoundServer(ctx context.Context, row *models.ApplicationDeploymentQueue) *models.Server {
	if row.ServerID == nil {
		return nil
	}
	server, err := model.Find[models.Server](ctx, int64(*row.ServerID))
	if err != nil {
		return nil
	}

	return &server
}

// e01dSendDeploymentNotification sends the notification of one deployment to
// the channels the team enabled.
func e01dSendDeploymentNotification(ctx context.Context, application *models.Application, row *models.ApplicationDeploymentQueue, deploymentUUID string, success bool) {
	team := e01dTeam(ctx, application)
	if team == nil {
		return
	}
	preview := e01dDeploymentPreview(ctx, application.ID, row.PullRequestID)
	var teamNotification notifications.TeamNotification
	var err error
	if success {
		var notification notifications.DeploymentSuccess
		notification, err = notifications.NewDeploymentSuccess(ctx, application, deploymentUUID, preview, row)
		teamNotification = notification
	} else {
		var notification notifications.DeploymentFailed
		notification, err = notifications.NewDeploymentFailed(ctx, application, deploymentUUID, preview, row)
		teamNotification = notification
	}
	if err != nil {
		slog.WarnContext(ctx, "could not build the deployment notification", "deployment_uuid", deploymentUUID, "error", err)

		return
	}
	if err := notifications.Queue(ctx, team, teamNotification); err != nil {
		slog.WarnContext(ctx, "could not queue the deployment notification", "deployment_uuid", deploymentUUID, "error", err)
	}
}

// e01dSendMultiServerNotification is sendMultiServerDeploymentNotification():
// one message when the last deployment of a multi-server deployment ended.
func e01dSendMultiServerNotification(ctx context.Context, application *models.Application, parentUUID string) {
	queued, err := cache.Has(ctx, e01dMultiServerQueuedKey(parentUUID))
	if err != nil || !queued {
		return
	}
	children, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("parent_deployment_uuid", parentUUID).
		Get(ctx)
	if err != nil {
		slog.WarnContext(ctx, "could not list the deployments of a multi-server deployment", "parent_deployment_uuid", parentUUID, "error", err)

		return
	}
	var unsuccessful *models.ApplicationDeploymentQueue
	target, success, done := e01dMultiServerTarget(parentUUID, children)
	if !done {
		return
	}
	if !success {
		for index := range children {
			if children[index].DeploymentUUID == target {
				unsuccessful = &children[index]

				break
			}
		}
	}
	added, err := cache.Add(ctx, e01dMultiServerNotifiedKey(parentUUID), true, e01dMultiServerQueuedTTL)
	if err != nil || !added {
		return
	}

	parent, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("deployment_uuid", parentUUID).
		First(ctx)
	if err != nil {
		return
	}

	if unsuccessful != nil {
		e01dSendDeploymentNotification(ctx, application, &parent, unsuccessful.DeploymentUUID, false)
	} else {
		e01dSendDeploymentNotification(ctx, application, &parent, parentUUID, true)
	}
}

// e01dMultiServerTarget reads the combined notification of a multi-server
// deployment: the deployment UUID it names, whether all servers succeeded, and
// whether the deployment ended. done is false while a child still runs.
func e01dMultiServerTarget(parentUUID string, children []models.ApplicationDeploymentQueue) (deploymentUUID string, success bool, done bool) {
	deploymentUUID = parentUUID
	success = true
	for index := range children {
		if !children[index].Status.IsFinal() {
			return "", false, false
		}
		if success && children[index].Status != models.DeploymentFinished {
			deploymentUUID = children[index].DeploymentUUID
			success = false
		}
	}

	return deploymentUUID, success, true
}

func e01dTeam(ctx context.Context, application *models.Application) *models.Team {
	if application.Environment == nil || application.Environment.Project == nil {
		return nil
	}
	team, err := model.Find[models.Team](ctx, application.Environment.Project.TeamID)
	if err != nil {
		return nil
	}

	return &team
}

func e01dDeploymentPreview(ctx context.Context, applicationID int64, pullRequestID int32) *models.ApplicationPreview {
	if pullRequestID == 0 {
		return nil
	}
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", applicationID).
		WhereEq("pull_request_id", pullRequestID).
		WhereNull("deleted_at").
		First(ctx)
	if err != nil {
		return nil
	}

	return &preview
}

func e01dMultiServerQueuedKey(parentUUID string) string {
	return "multi-server-deployment-queued:" + parentUUID
}

func e01dMultiServerNotifiedKey(parentUUID string) string {
	return "multi-server-deployment-notified:" + parentUUID
}

func e01dStringPointer(value string) *string {
	return &value
}
