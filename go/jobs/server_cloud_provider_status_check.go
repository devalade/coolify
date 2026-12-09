package jobs

import (
	"context"
	"log/slog"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/queue"

	"app/models"
)

// x01StatusCheckLockTTL is expireAfter() of the PHP middleware: longer than the
// job timeout, so a crashed attempt does not block the next check.
const x01StatusCheckLockTTL = 130 * time.Second

// ServerCloudProviderStatusCheck refreshes the status of a server that was
// created at a cloud provider. A provider outage only logs, because the next
// scheduled check tries again. A check of the same server never runs twice at
// the same time, as the PHP job refuses the overlapping run.
type ServerCloudProviderStatusCheck struct {
	Server models.Server `queue:"model"`
}

func (ServerCloudProviderStatusCheck) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 120 * time.Second}
}

func (j ServerCloudProviderStatusCheck) Handle(ctx context.Context) error {
	lock := cache.Lock("server-cloud-provider-status-"+j.Server.UUID, x01StatusCheckLockTTL)

	_, err := lock.Run(ctx, func(ctx context.Context) error {
		if _, err := j.Server.RefreshCloudProviderState(ctx); err != nil {
			slog.DebugContext(ctx, "cloud provider status check failed",
				"server_id", j.Server.ID,
				"error", err)
		}

		return nil
	})

	return err
}
