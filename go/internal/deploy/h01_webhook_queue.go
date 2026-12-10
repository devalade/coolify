package deploy

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// H-01: the GitHub webhook and its pull request job both admit a deployment
// through queue_application_deployment(). The GitLab webhook keeps its own copy
// in handlers/webhook; this one is shared by the two GitHub call sites.

// H01DefaultDeploymentQueueLimit is the PHP queue limit of a server without
// settings.
const H01DefaultDeploymentQueueLimit = 25

// H01DeploymentResult is the admission answer of H01QueueDeployment.
type H01DeploymentResult struct {
	Status            string
	Message           string
	DeploymentUUID    string
	DeploymentQueueID int64
	// Started is true when the row was moved to in progress, so the caller
	// queues the deployment job.
	Started bool
}

// H01QueueDeployment admits one webhook deployment. The PHP helper also starts
// the deployment; the caller dispatches ApplicationDeploymentJob when Started
// is true.
func H01QueueDeployment(ctx context.Context, application *models.Application, server *models.Server, deploymentUUID string, pullRequestID int32, commit *string, gitType *string) (H01DeploymentResult, error) {
	reference := ""
	if commit != nil {
		reference = strings.TrimSpace(*commit)
	}
	if reference == "" {
		reference = strings.TrimSpace(application.GitCommitSha)
	}
	if reference == "" {
		reference = "HEAD"
	}
	if err := h01ValidateGitRef(reference); err != nil {
		return H01DeploymentResult{}, err
	}

	applicationID := fmt.Sprint(application.ID)
	deploymentPath := ""
	if application.Environment != nil && application.Environment.Project != nil {
		deploymentPath = "/project/" + application.Environment.Project.UUID +
			"/environment/" + application.Environment.UUID +
			"/application/" + application.UUID +
			"/deployment/" + deploymentUUID
	}

	result := H01DeploymentResult{}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := model.Query[models.Application]().WhereEq("id", application.ID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock application %d: %w", application.ID, err)
		}
		if _, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}

		limit := H01DefaultDeploymentQueueLimit
		if server.Settings != nil {
			limit = int(server.Settings.DeploymentQueueLimit)
		}
		queued, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("server_id", server.ID).
			WhereEq("status", string(models.DeploymentQueued)).
			Count(ctx)
		if err != nil {
			return fmt.Errorf("count the queued deployments of server %d: %w", server.ID, err)
		}
		if queued >= limit {
			result = H01DeploymentResult{
				Status:  "queue_full",
				Message: "Deployment queue is full. Please wait for existing deployments to complete.",
			}

			return nil
		}

		existing, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("application_id", applicationID).
			WhereEq("commit", reference).
			WhereEq("pull_request_id", pullRequestID).
			WhereNull("docker_registry_image_tag").
			WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)}).
			First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("look for a queued deployment of application %d: %w", application.ID, err)
		}
		if err == nil {
			result = H01DeploymentResult{
				Status:         "skipped",
				Message:        "Deployment already queued for this commit.",
				DeploymentUUID: existing.DeploymentUUID,
			}

			return nil
		}

		serverID := int32(server.ID)
		destinationID := ""
		if application.DestinationID != nil {
			destinationID = fmt.Sprint(*application.DestinationID)
		}
		row := models.ApplicationDeploymentQueue{
			ApplicationID:   applicationID,
			DeploymentUUID:  deploymentUUID,
			PullRequestID:   pullRequestID,
			Commit:          reference,
			Status:          models.DeploymentQueued,
			IsWebhook:       true,
			ServerID:        &serverID,
			ApplicationName: h01StringPointer(application.Name),
			ServerName:      h01StringPointer(server.Name),
			GitType:         gitType,
			OnlyThisServer:  false,
		}
		if deploymentPath != "" {
			row.DeploymentURL = &deploymentPath
		}
		if destinationID != "" {
			row.DestinationID = &destinationID
		}
		if err := model.Create(ctx, &row); err != nil {
			return fmt.Errorf("queue the deployment of application %d: %w", application.ID, err)
		}

		cancelledBuilding, err := h01CancelSuperseded(ctx, &row, application)
		if err != nil {
			return err
		}
		started := cancelledBuilding == 0 && h01IsNextQueuable(ctx, &row, server)
		if started {
			if _, err := model.Query[models.ApplicationDeploymentQueue]().
				WhereEq("id", row.ID).
				WhereEq("status", string(models.DeploymentQueued)).
				Update(ctx, db.Values{"status": string(models.DeploymentInProgress)}); err != nil {
				return fmt.Errorf("start deployment %s: %w", deploymentUUID, err)
			}
			row.Status = models.DeploymentInProgress
		}

		result = H01DeploymentResult{
			Status:            "queued",
			Message:           "Deployment queued.",
			DeploymentUUID:    deploymentUUID,
			DeploymentQueueID: row.ID,
			Started:           started,
		}

		return nil
	})
	if err != nil {
		return H01DeploymentResult{}, err
	}

	return result, nil
}

// h01CancelSuperseded cancels older webhook deployments of the same
// application, pull request, and server, when the application settings allow
// it. It returns how many deployments it cancelled while they were building.
func h01CancelSuperseded(ctx context.Context, current *models.ApplicationDeploymentQueue, application *models.Application) (int, error) {
	if application.Settings == nil {
		return 0, nil
	}

	cancelBuilding := false
	switch {
	case application.Settings.IsAutoCancelBuildingDeploymentsEnabled:
		cancelBuilding = true
	case application.Settings.IsAutoCancelQueuedDeploymentsEnabled:
	default:
		return 0, nil
	}

	serverID := int32(0)
	if current.ServerID != nil {
		serverID = *current.ServerID
	}

	query := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", current.ApplicationID).
		WhereEq("pull_request_id", current.PullRequestID).
		WhereEq("server_id", serverID).
		WhereEq("is_webhook", true).
		WhereEq("rollback", false).
		WhereEq("restart_only", false).
		WhereNe("id", current.ID).
		WhereNull("deploy_started_at")
	if cancelBuilding {
		query = query.WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)})
	} else {
		query = query.WhereEq("status", string(models.DeploymentQueued))
	}

	candidates, err := query.Get(ctx)
	if err != nil {
		return 0, fmt.Errorf("list the superseded deployments of application %s: %w", current.ApplicationID, err)
	}

	now := time.Now().UTC()
	building := 0
	for _, candidate := range candidates {
		wasBuilding := candidate.Status == models.DeploymentInProgress
		updated, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("id", candidate.ID).
			WhereEq("status", string(candidate.Status)).
			WhereNull("deploy_started_at").
			Update(ctx, db.Values{"status": models.DeploymentCancelledByUser, "finished_at": now})
		if err != nil {
			return building, fmt.Errorf("cancel superseded deployment %d: %w", candidate.ID, err)
		}
		if updated == 1 && wasBuilding {
			building++
		}
	}

	return building, nil
}

// h01IsNextQueuable is next_queuable() for the server concurrency this helper
// can observe: a deployment of the same application and pull request already
// runs, or the server has no build slot left.
func h01IsNextQueuable(ctx context.Context, deployment *models.ApplicationDeploymentQueue, server *models.Server) bool {
	running, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", deployment.ApplicationID).
		WhereEq("pull_request_id", deployment.PullRequestID).
		WhereEq("status", string(models.DeploymentInProgress)).
		Count(ctx)
	if err != nil || running > 0 {
		return false
	}

	concurrent := 2
	if server.Settings != nil && server.Settings.ConcurrentBuilds > 0 {
		concurrent = int(server.Settings.ConcurrentBuilds)
	}
	active, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("server_id", server.ID).
		WhereEq("status", string(models.DeploymentInProgress)).
		Count(ctx)

	return err == nil && active < concurrent
}

// h01ValidateGitRef rejects a reference that git could read as a flag.
func h01ValidateGitRef(reference string) error {
	if reference == "" || reference == "HEAD" {
		return nil
	}
	if strings.HasPrefix(reference, "-") {
		return fmt.Errorf("invalid deployment commit: must not start with a hyphen")
	}
	for index, character := range reference {
		first := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9')
		allowed := first || character == '.' || character == '_' || character == '-' || character == '/'
		if index == 0 && !first {
			return fmt.Errorf("invalid deployment commit: contains disallowed characters")
		}
		if !allowed {
			return fmt.Errorf("invalid deployment commit: contains disallowed characters")
		}
	}

	return nil
}

// h01StringPointer returns a pointer to value.
func h01StringPointer(value string) *string {
	return &value
}
