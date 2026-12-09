package commands

// J-07: traefik:check-version is App\Console\Commands\CheckTraefikVersionCommand.
// It queues the check of every server with a Traefik proxy.

import (
	"context"

	"go.laravel.com/console"
	"go.laravel.com/queue"

	"app/jobs"
)

// CheckTraefikVersion queues the Traefik version check.
type CheckTraefikVersion struct{}

func (*CheckTraefikVersion) Name() string { return "traefik:check-version" }

func (*CheckTraefikVersion) Description() string {
	return "Check Traefik proxy versions on all servers and send notifications for outdated versions"
}

func (c *CheckTraefikVersion) Run(ctx context.Context, con *console.Console) error {
	con.Info("Checking Traefik versions on all servers...")

	if _, err := queue.Dispatch(ctx, jobs.J07CheckTraefikVersion{}); err != nil {
		con.Errorf("Failed to dispatch Traefik version check job: %v", err)

		return console.Exit(1)
	}

	con.Info("Traefik version check job dispatched successfully.")
	con.Info("Notifications will be sent to teams with outdated Traefik versions.")

	return nil
}
