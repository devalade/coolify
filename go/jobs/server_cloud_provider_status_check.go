package jobs

import (
	"context"
	"log/slog"
	"time"

	"go.laravel.com/queue"

	"app/models"
)

// ServerCloudProviderStatusCheck refreshes the status of a server that was
// created at a cloud provider. A provider outage only logs, because the next
// scheduled check tries again.
type ServerCloudProviderStatusCheck struct {
	Server models.Server `queue:"model"`
}

func (ServerCloudProviderStatusCheck) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 120 * time.Second}
}

func (j ServerCloudProviderStatusCheck) Handle(ctx context.Context) error {
	if _, err := j.Server.RefreshCloudProviderState(ctx); err != nil {
		slog.DebugContext(ctx, "cloud provider status check failed",
			"server_id", j.Server.ID,
			"error", err)
	}

	return nil
}
