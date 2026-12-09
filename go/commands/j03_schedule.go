package commands

// J-03 wires the cleanup jobs into the J-01 schedule. The two job entries run
// the jobs; the two command entries dispatch the same jobs until J-06 adds
// their CLI commands.

import (
	"context"

	"go.laravel.com/queue"

	"app/jobs"
)

func init() {
	j01Runners[`App\Jobs\RevalidateUnusableS3StoragesJob`] = func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.RevalidateUnusableS3Storages{})

		return err
	}
	j01Runners[`App\Jobs\CleanupInstanceStuffsJob`] = func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.CleanupInstanceStuffs{})

		return err
	}
	// The PHP schedule calls these two jobs inline, so their runners do too.
	j01Runners["cleanup:ssh-keys"] = func(ctx context.Context) error {
		return jobs.CleanupUnusedSshKeys{}.Handle(ctx)
	}
	j01Runners["cleanup:ssh-mux"] = func(ctx context.Context) error {
		return jobs.CleanupStaleMultiplexedConnections{}.Handle(ctx)
	}
}
