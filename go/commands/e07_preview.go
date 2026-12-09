package commands

import (
	"context"

	"go.laravel.com/queue"

	"app/jobs"
)

// E-07 adds the daily orphaned preview container cleanup to the schedule table
// that J-01 built.
func init() {
	j01Runners[`App\Jobs\CleanupOrphanedPreviewContainersJob`] = func(ctx context.Context) error {
		_, err := queue.Dispatch(ctx, jobs.CleanupOrphanedPreviewContainers{})

		return err
	}
}
