package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serverchecks"
	"app/internal/ssh"
	"app/models"
	"app/notifications"
)

// ServerStorageCheck is the scheduled disk usage check of a server. It is the
// Go port of ServerStorageCheckJob.
type ServerStorageCheck struct {
	Server models.Server `queue:"model"`
	// Percentage skips the remote read when the caller already has a reading.
	Percentage *int
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serverchecks.Executor `json:"-"`
}

func (ServerStorageCheck) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 60 * time.Second}
}

func (j ServerStorageCheck) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "Settings"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if server.Settings == nil {
		return fmt.Errorf("server %d has no settings row", server.ID)
	}
	if !server.IsFunctional() {
		return nil
	}

	percentage := j.Percentage
	if percentage == nil {
		exec := j.Exec
		if exec == nil {
			keyPath, err := e15EnsureKeyFile(server)
			if err != nil {
				return fmt.Errorf("read the key of server %d: %w", server.ID, err)
			}
			exec = e15SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: e15SSHTarget(server, keyPath)}
		}
		decision, err := serverchecks.ReadStorage(ctx, exec, server.Settings.ServerDiskUsageNotificationThreshold)
		if err != nil {
			return fmt.Errorf("read the disk usage of server %d: %w", server.ID, err)
		}
		percentage = decision.Percentage
	}

	if percentage == nil {
		return nil
	}

	return e16ApplyStorage(ctx, server, serverchecks.DecideStorage(
		strconv.Itoa(*percentage), server.Settings.ServerDiskUsageNotificationThreshold))
}

// e16ApplyStorage sends the spike alert or lets the next spike alert again
// after the usage recovered.
func e16ApplyStorage(ctx context.Context, server *models.Server, decision serverchecks.StorageDecision) error {
	if decision.Percentage == nil {
		return nil
	}
	if decision.Notify {
		team, err := model.Find[models.Team](ctx, server.TeamID)
		if err != nil {
			return fmt.Errorf("load the team of server %d: %w", server.ID, err)
		}
		notification := notifications.NewHighDiskUsage(
			server,
			*decision.Percentage,
			int(server.Settings.ServerDiskUsageNotificationThreshold),
			laravelconfig.From(ctx).App.URL,
		)
		if err := notifications.Queue(ctx, &team, notification); err != nil {
			return fmt.Errorf("send the disk usage notification of server %d: %w", server.ID, err)
		}

		return nil
	}
	if decision.ReleaseThrottle {
		if _, err := models.ReleaseNotification(ctx, e16ServerMorphClass, server.ID, "App\\Notifications\\Server\\HighDiskUsage"); err != nil {
			return fmt.Errorf("release the disk usage notification of server %d: %w", server.ID, err)
		}
		slog.DebugContext(ctx, "disk usage recovered", "server_id", server.ID)
	}

	return nil
}
