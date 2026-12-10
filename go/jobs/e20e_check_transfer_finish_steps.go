package jobs

import (
	"context"
	"time"

	"go.laravel.com/queue"

	"app/internal/servertransfer"
	"app/models"
)

// CheckTransferFinishSteps checks the open steps of the "Finish the transfer"
// list in the background, so the page stays fast while the checks call SSH,
// GitHub, Cloudflare, DNS, and S3. One run per server at a time.
type CheckTransferFinishSteps struct {
	Server models.Server `queue:"model"`
}

// JobOptions matches the PHP job: one try, 120 seconds. The PHP job is also
// unique per server for 120 seconds; the queue of this port has no unique
// window, so the caller dispatches one run at a time.
func (CheckTransferFinishSteps) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 120 * time.Second}
}

// Handle checks every open step that Coolify can check.
func (j CheckTransferFinishSteps) Handle(ctx context.Context) error {
	checklist := servertransfer.E20eChecklistFactory(ctx)

	return checklist.CheckAll(ctx, &j.Server)
}
