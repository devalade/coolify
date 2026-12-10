package deploy

import (
	"context"

	"go.laravel.com/model"

	"app/models"
)

// E01DDefaultConcurrentBuilds is the build slots of a server without settings.
const E01DDefaultConcurrentBuilds = 2

// E01DIsNextQueuable is next_queuable(): a deployment can start when no
// deployment of the same application and pull request runs, and the server has
// a free build slot. Both admission paths (the GitHub webhook and the deploy
// API) share this check.
func E01DIsNextQueuable(ctx context.Context, deployment *models.ApplicationDeploymentQueue, server *models.Server) bool {
	running, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", deployment.ApplicationID).
		WhereEq("pull_request_id", deployment.PullRequestID).
		WhereEq("status", string(models.DeploymentInProgress)).
		Count(ctx)
	if err != nil || running > 0 {
		return false
	}

	active, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("server_id", server.ID).
		WhereEq("status", string(models.DeploymentInProgress)).
		Count(ctx)
	if err != nil {
		return false
	}

	return active < E01DConcurrentBuilds(server)
}

// E01DConcurrentBuilds is the build slots of a server.
func E01DConcurrentBuilds(server *models.Server) int {
	if server != nil && server.Settings != nil && server.Settings.ConcurrentBuilds > 0 {
		return int(server.Settings.ConcurrentBuilds)
	}

	return E01DDefaultConcurrentBuilds
}
