package deploy

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/jobs"
	"app/models"
)

const (
	a09DefaultDeploymentQueueLimit = 25
	a09DefaultConcurrentBuilds     = 2
)

// a09GitRef is the shape validateGitRef() accepts: an alphanumeric first
// character, then alphanumerics, dots, hyphens, underscores, and slashes.
var a09GitRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]*$`)

// A09QueueOptions are the arguments of queue_application_deployment() that the
// deploy controller passes.
type A09QueueOptions struct {
	DeploymentUUID    string
	PullRequestID     int32
	Commit            string
	ForceRebuild      bool
	IsAPI             bool
	GitType           *string
	DockerRegistryTag *string
	CancelPrevious    string
	NoQuestionsAsked  bool
	RestartOnly       bool
}

// A09QueueResult is the admission answer of queue_application_deployment():
// queued, skipped, or queue_full.
type A09QueueResult struct {
	Status         string
	Message        string
	DeploymentUUID string
}

// A09QueueApplication admits one deployment. The PHP helper also dispatches
// ApplicationDeploymentJob; this port marks the row in progress for the Go
// deployment worker and leaves the remote work to it.
func A09QueueApplication(ctx context.Context, application *models.Application, options A09QueueOptions) (A09QueueResult, error) {
	commit := strings.TrimSpace(options.Commit)
	if commit == "" {
		commit = strings.TrimSpace(application.GitCommitSha)
	}
	if commit == "" {
		commit = "HEAD"
	}
	if err := a09ValidateGitRef(commit); err != nil {
		return A09QueueResult{}, err
	}

	server, err := application.DestinationServer(ctx)
	if err != nil {
		return A09QueueResult{}, err
	}
	if server == nil {
		return A09QueueResult{}, fmt.Errorf("application %s has no destination server", application.UUID)
	}

	if application.Environment == nil || application.Environment.Project == nil {
		loaded, err := model.Query[models.Application]().
			With("environment.project").
			WhereEq("id", application.ID).
			First(ctx)
		if err != nil {
			return A09QueueResult{}, fmt.Errorf("load the place of application %d: %w", application.ID, err)
		}
		application = &loaded
	}

	deploymentURL := ""
	if application.Environment != nil && application.Environment.Project != nil {
		deploymentURL = "/project/" + application.Environment.Project.UUID +
			"/environment/" + application.Environment.UUID +
			"/application/" + application.UUID +
			"/deployment/" + options.DeploymentUUID
	}

	applicationID := fmt.Sprint(application.ID)
	result := A09QueueResult{}
	started := false
	startedQueueID := int64(0)

	err = db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := model.Query[models.Application]().WhereEq("id", application.ID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock application %d: %w", application.ID, err)
		}
		if _, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}

		limit := a09DefaultDeploymentQueueLimit
		if server.Settings != nil && server.Settings.DeploymentQueueLimit > 0 {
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
			result = A09QueueResult{
				Status:  "queue_full",
				Message: "Deployment queue is full. Please wait for existing deployments to complete.",
			}

			return nil
		}

		existingQuery := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("application_id", applicationID).
			WhereEq("commit", commit).
			WhereEq("pull_request_id", options.PullRequestID).
			WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)})
		if options.DockerRegistryTag == nil {
			existingQuery = existingQuery.WhereNull("docker_registry_image_tag")
		} else {
			existingQuery = existingQuery.WhereEq("docker_registry_image_tag", *options.DockerRegistryTag)
		}
		existing, err := existingQuery.First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("look for a queued deployment of application %d: %w", application.ID, err)
		}
		if err == nil && !options.ForceRebuild && !options.NoQuestionsAsked {
			result = A09QueueResult{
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
			ApplicationID:          applicationID,
			DeploymentUUID:         options.DeploymentUUID,
			PullRequestID:          options.PullRequestID,
			Commit:                 commit,
			Status:                 models.DeploymentQueued,
			IsAPI:                  options.IsAPI,
			IsWebhook:              false,
			ForceRebuild:           options.ForceRebuild,
			RestartOnly:            options.RestartOnly,
			ServerID:               &serverID,
			ApplicationName:        a09StringPointer(application.Name),
			ServerName:             a09StringPointer(server.Name),
			GitType:                options.GitType,
			DockerRegistryImageTag: options.DockerRegistryTag,
			OnlyThisServer:         false,
		}
		if deploymentURL != "" {
			row.DeploymentURL = &deploymentURL
		}
		if destinationID != "" {
			row.DestinationID = &destinationID
		}
		if err := model.Create(ctx, &row); err != nil {
			return fmt.Errorf("queue the deployment of application %d: %w", application.ID, err)
		}

		cancelledBuilding, err := a09CancelSuperseded(ctx, &row, options.CancelPrevious)
		if err != nil {
			return err
		}

		started = cancelledBuilding == 0 && a09IsNextQueuable(ctx, &row, server)
		if started {
			if _, err := model.Query[models.ApplicationDeploymentQueue]().
				WhereEq("id", row.ID).
				WhereEq("status", string(models.DeploymentQueued)).
				Update(ctx, db.Values{"status": string(models.DeploymentInProgress)}); err != nil {
				return fmt.Errorf("start deployment %s: %w", row.DeploymentUUID, err)
			}
			row.Status = models.DeploymentInProgress
			startedQueueID = row.ID
		}

		result = A09QueueResult{
			Status:         "queued",
			Message:        "Deployment queued.",
			DeploymentUUID: options.DeploymentUUID,
		}

		return nil
	})
	if err != nil {
		return A09QueueResult{}, err
	}

	if started {
		if err := jobs.E01BQueueDeploymentJob(ctx, startedQueueID); err != nil {
			return A09QueueResult{}, err
		}
	}

	return result, nil
}

// a09CancelSuperseded is cancel_superseded_deployments() for an API deployment:
// it cancels the older webhook, API, and MCP deployments of the same
// application, pull request, and server that the caller asked to replace. It
// returns how many builds it cancelled.
func a09CancelSuperseded(ctx context.Context, current *models.ApplicationDeploymentQueue, mode string) (int, error) {
	if mode == "" || mode == "none" {
		return 0, nil
	}
	cancelBuilding := mode == "building"

	serverID := int32(0)
	if current.ServerID != nil {
		serverID = *current.ServerID
	}

	query := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", current.ApplicationID).
		WhereEq("pull_request_id", current.PullRequestID).
		WhereEq("server_id", serverID).
		WhereEq("rollback", false).
		WhereEq("restart_only", false).
		WhereNe("id", current.ID).
		WhereGroup(func(q *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
			return q.WhereEq("is_webhook", true).OrWhereEq("is_api", true).OrWhereEq("is_mcp", true)
		})
	if cancelBuilding {
		query = query.WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)})
	} else {
		query = query.WhereEq("status", string(models.DeploymentQueued))
	}

	candidates, err := query.Get(ctx)
	if err != nil {
		return 0, fmt.Errorf("list the superseded deployments of application %s: %w", current.ApplicationID, err)
	}

	building := 0
	for i := range candidates {
		wasBuilding := candidates[i].Status == models.DeploymentInProgress
		updated, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("id", candidates[i].ID).
			WhereEq("status", string(candidates[i].Status)).
			WhereNull("deploy_started_at").
			Update(ctx, db.Values{"status": string(models.DeploymentCancelledByUser), "finished_at": time.Now().UTC()})
		if err != nil {
			return building, fmt.Errorf("cancel superseded deployment %d: %w", candidates[i].ID, err)
		}
		if updated == 1 && wasBuilding {
			building++
		}
	}

	return building, nil
}

// a09IsNextQueuable is next_queuable() for the server concurrency it can
// observe without the build-server selection: a deployment of the same
// application and pull request already runs, or the server has no build slot
// left.
func a09IsNextQueuable(ctx context.Context, deployment *models.ApplicationDeploymentQueue, server *models.Server) bool {
	running, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", deployment.ApplicationID).
		WhereEq("pull_request_id", deployment.PullRequestID).
		WhereEq("status", string(models.DeploymentInProgress)).
		Count(ctx)
	if err != nil {
		return false
	}
	if running > 0 {
		return false
	}

	concurrent := a09DefaultConcurrentBuilds
	if server.Settings != nil && server.Settings.ConcurrentBuilds > 0 {
		concurrent = int(server.Settings.ConcurrentBuilds)
	}
	active, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("server_id", server.ID).
		WhereEq("status", string(models.DeploymentInProgress)).
		Count(ctx)
	if err != nil {
		return false
	}

	return active < concurrent
}

// a09ValidateGitRef is validateGitRef(): the reference must not read as a git
// flag and may only hold the characters a branch or commit uses.
func a09ValidateGitRef(reference string) error {
	if reference == "" || reference == "HEAD" {
		return nil
	}
	if strings.HasPrefix(reference, "-") {
		return fmt.Errorf("invalid deployment commit: must not start with a hyphen")
	}
	if !a09GitRef.MatchString(reference) {
		return fmt.Errorf("invalid deployment commit: contains disallowed characters. Only alphanumeric characters, dots, hyphens, underscores, and slashes are allowed")
	}

	return nil
}

func a09StringPointer(value string) *string {
	return &value
}
