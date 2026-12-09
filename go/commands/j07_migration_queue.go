package commands

// J-07: start:migration and check:deployment-queue.

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/date"
	"go.laravel.com/model"

	"app/internal/proxy"
	"app/internal/ssh"
	"app/models"
)

// j07Migrate is the migration runner. The Postgres schema belongs to PHP until
// Z-02 moves it to Go, so the Go command reports that there is nothing to
// apply instead of running the scaffold migrations against the Coolify tables.
var j07Migrate = func(ctx context.Context) error {
	slog.WarnContext(ctx, "the Coolify schema belongs to PHP until Z-02, so start:migration applies no Go migration")

	return nil
}

// Migration is App\Console\Commands\Migration.
type Migration struct{}

func (*Migration) Name() string        { return "start:migration" }
func (*Migration) Description() string { return "Start Migration" }

func (c *Migration) Run(ctx context.Context, con *console.Console) error {
	if !j07MigrationEnabled() {
		con.Info("Migration is disabled on this server.")

		return nil
	}

	con.Info("Migration is enabled on this server.")

	if err := j07Migrate(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	return nil
}

// j07MigrationEnabled is constants.migration.is_migration_enabled.
func j07MigrationEnabled() bool {
	switch j07Env("MIGRATION_ENABLED", "true") {
	case "false", "0", "":
		return false
	}

	return true
}

// CheckApplicationDeploymentQueue cancels the deployments that have not
// finished for too long.
type CheckApplicationDeploymentQueue struct {
	force   bool
	seconds int
}

func (*CheckApplicationDeploymentQueue) Name() string { return "check:deployment-queue" }

func (*CheckApplicationDeploymentQueue) Description() string {
	return "Check application deployment queue."
}

func (c *CheckApplicationDeploymentQueue) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.force, "force", false, "Cancel every old deployment without asking")
	flags.IntVar(&c.seconds, "seconds", 3600, "Only deployments older than this many `seconds`")
}

func (c *CheckApplicationDeploymentQueue) Run(ctx context.Context, con *console.Console) error {
	seconds := c.seconds
	if seconds < 0 {
		seconds = 0
	}
	cutoff := date.Now(ctx).Add(-time.Duration(seconds) * time.Second)

	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("status", []string{
			string(models.DeploymentInProgress),
			string(models.DeploymentQueued),
		}).
		WhereLe("created_at", cutoff).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the deployments: %w", err)
	}

	if len(deployments) == 0 {
		con.Infof("No deployments found in the last %d seconds.", seconds)

		return nil
	}

	con.Infof("Found %d deployments created in the last %d seconds.", len(deployments), seconds)

	for index := range deployments {
		deployment := &deployments[index]
		createdAt := ""
		if deployment.CreatedAt != nil {
			createdAt = deployment.CreatedAt.Format("2006-01-02 15:04:05")
		}
		con.Infof("Deployment %d created at %s is older than %d seconds. Setting status to failed.", deployment.ID, createdAt, seconds)

		if !c.force {
			cancel, err := con.Confirm(ctx, "Do you want to cancel this deployment?", true)
			if err != nil {
				return err
			}
			if !cancel {
				continue
			}
		}

		if err := j07CancelDeployment(ctx, deployment); err != nil {
			return err
		}
	}

	return nil
}

// j07CancelDeployment marks the deployment failed and removes its container.
func j07CancelDeployment(ctx context.Context, deployment *models.ApplicationDeploymentQueue) error {
	if err := deployment.SetStatus(ctx, models.DeploymentFailed); err != nil {
		return fmt.Errorf("fail deployment %d: %w", deployment.ID, err)
	}

	server, err := deployment.Server(ctx)
	if err != nil {
		return fmt.Errorf("load the server of deployment %d: %w", deployment.ID, err)
	}
	if server == nil {
		return nil
	}
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if !server.IsFunctional() {
		return nil
	}

	target, err := j06ServerTarget(ctx, server)
	if err != nil {
		return fmt.Errorf("prepare server %d: %w", server.ID, err)
	}

	runner := ssh.NewRunner(ssh.DefaultOptions())
	// The PHP call ignores a failed removal: the deployment is already failed.
	_, _ = runner.Run(ctx, target, []string{"docker rm -f " + proxy.ShellQuote(deployment.DeploymentUUID)}, ssh.RunOptions{})

	return nil
}
