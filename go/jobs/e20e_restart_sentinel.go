package jobs

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serveractions"
	"app/models"
)

// E20eRestartSentinel restarts the Sentinel container of a server after a
// transfer claimed it, which is what Server::restartSentinel() queues in PHP.
type E20eRestartSentinel struct {
	Server models.Server `queue:"model"`
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serveractions.Executor `json:"-"`
	// CustomImage is the Sentinel image of the development override. The page
	// sends it only in development: Server::restartSentinel($customImage) gets
	// `isDev() ? $this->sentinelCustomDockerImage : null`.
	CustomImage string `json:"custom_image"`
}

// JobOptions restarts on the default queue, with the time a start including an
// image pull needs.
func (E20eRestartSentinel) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 300 * time.Second}
}

// Handle starts Sentinel again.
func (j E20eRestartSentinel) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}

	exec := j.Exec
	if exec == nil {
		runner, err := e17ExecutorFor(server)
		if err != nil {
			return err
		}
		exec = runner
	}

	options := e17SentinelOptions(ctx, server, e17LatestSentinelVersion(ctx))
	options.Restart = true
	if j.CustomImage != "" {
		options.IsDev = true
		options.CustomImage = j.CustomImage
	}
	if _, err := serveractions.StartSentinel(ctx, exec, server, options); err != nil {
		return err
	}

	// StartSentinel resets the heartbeat, so a stale push does not count as
	// the new Sentinel reporting in.
	now := date.Now(ctx)

	return models.F14Update(ctx, server, db.Values{
		"sentinel_waiting_since": now,
		"sentinel_updated_at":    now.Add(-6000 * time.Minute),
	})
}
