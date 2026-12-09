package commands

// J-06: CleanupApplicationDeploymentQueue is the Go port of
// cleanup:deployment-queue. It fails the deployments that a stopped worker
// left in progress and removes their helper containers.

import (
	"context"
	"flag"
	"fmt"
	"log/slog"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/docker"
	"app/internal/ssh"
	"app/models"
)

// CleanupApplicationDeploymentQueue fails the queued and running deployments of
// a team and removes their containers.
type CleanupApplicationDeploymentQueue struct {
	TeamID string
	// RemoveContainer removes one deployment's container. Nil uses SSH.
	RemoveContainer func(ctx context.Context, server *models.Server, deploymentUUID string) error
}

func (*CleanupApplicationDeploymentQueue) Name() string {
	return "cleanup:deployment-queue"
}

func (*CleanupApplicationDeploymentQueue) Description() string {
	return "Cleanup application deployment queue."
}

func (c *CleanupApplicationDeploymentQueue) Flags(flags *flag.FlagSet) {
	flags.StringVar(&c.TeamID, "team-id", "", "Only clean the servers of this team")
}

func (c *CleanupApplicationDeploymentQueue) Run(ctx context.Context, con *console.Console) error {
	servers, err := model.Query[models.Server]().When(c.TeamID != "", func(query *model.Builder[models.Server]) *model.Builder[models.Server] {
		return query.WhereEq("team_id", c.TeamID)
	}).When(c.TeamID == "", func(query *model.Builder[models.Server]) *model.Builder[models.Server] {
		// PHP's where('team_id', null) matches no server with a team, and
		// every server has one.
		return query.WhereNull("team_id")
	}).Get(ctx)
	if err != nil {
		return fmt.Errorf("list the servers of the team: %w", err)
	}

	for index := range servers {
		server := &servers[index]

		deployments, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereIn("status", []string{string(models.DeploymentInProgress), string(models.DeploymentQueued)}).
			WhereEq("server_id", server.ID).
			Get(ctx)
		if err != nil {
			return fmt.Errorf("list the deployments of server %d: %w", server.ID, err)
		}

		for deploymentIndex := range deployments {
			deployment := &deployments[deploymentIndex]

			if _, err := model.Query[models.ApplicationDeploymentQueue]().
				WhereEq("id", deployment.ID).
				Update(ctx, db.Values{"status": string(models.DeploymentFailed)}); err != nil {
				return fmt.Errorf("fail deployment %s: %w", deployment.DeploymentUUID, err)
			}

			con.Linef("Failed deployment %s on server %s.", deployment.DeploymentUUID, server.Name)

			// The PHP helper ignores the error of the removal, so a server that
			// is gone does not stop the cleanup.
			if err := c.removeContainer(ctx, server, deployment.DeploymentUUID); err != nil {
				slog.WarnContext(ctx, "could not remove the container of a failed deployment",
					"deployment_uuid", deployment.DeploymentUUID, "server_id", server.ID, "error", err)
			}
		}
	}

	return nil
}

// removeContainer is the removal the command was built with, or SSH.
func (c *CleanupApplicationDeploymentQueue) removeContainer(ctx context.Context, server *models.Server, deploymentUUID string) error {
	if c.RemoveContainer != nil {
		return c.RemoveContainer(ctx, server, deploymentUUID)
	}

	return j06RemoveDeploymentContainer(ctx, server, deploymentUUID)
}

// j06RemoveDeploymentContainer removes the helper container of a deployment.
var j06RemoveDeploymentContainer = func(ctx context.Context, server *models.Server, deploymentUUID string) error {
	target, err := j06ServerTarget(ctx, server)
	if err != nil {
		return err
	}

	_, err = ssh.NewRunner(ssh.DefaultOptions()).Run(ctx, target, []string{"docker rm -f " + docker.EscapeShellValue(deploymentUUID)}, ssh.RunOptions{})

	return err
}
