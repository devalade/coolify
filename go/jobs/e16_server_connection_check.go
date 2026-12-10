package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	"app/internal/serverchecks"
	"app/internal/ssh"
	"app/models"
	"app/notifications"
)

// ServerConnectionCheck is the scheduled reachability check of a server. It is
// the Go port of ServerConnectionCheckJob: one check probes SSH twice, and only
// the threshold marks a server unreachable.
type ServerConnectionCheck struct {
	Server models.Server `queue:"model"`
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serverchecks.Executor `json:"-"`
}

func (ServerConnectionCheck) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 60 * time.Second}
}

func (j ServerConnectionCheck) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "Settings"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if server.Settings == nil {
		return fmt.Errorf("server %d has no settings row", server.ID)
	}
	if server.HasPlaceholderIP() {
		return nil
	}

	exec := j.Exec
	if exec == nil {
		keyPath, err := e15EnsureKeyFile(server)
		if err != nil {
			return fmt.Errorf("read the key of server %d: %w", server.ID, err)
		}
		exec = e15SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: e15SSHTarget(server, keyPath)}
	}

	outcome, err := serverchecks.CheckConnection(ctx, exec, serverchecks.ConnectionOptions{
		ForceDisabled:               server.Settings.ForceDisabled,
		HasPlaceholderIP:            server.HasPlaceholderIP(),
		WasReachable:                server.Settings.IsReachable,
		WasUsable:                   server.Settings.IsUsable,
		UnreachableCount:            server.UnreachableCount,
		UnreachableNotificationSent: e16NotificationWasSent(ctx, server, e16UnreachableNotification),
		HostKeyMode:                 e16HostKeyMode(server),
	})
	if err != nil {
		return fmt.Errorf("check the connection of server %d: %w", server.ID, err)
	}

	return e16ApplyConnection(ctx, server, outcome)
}

// e16ApplyConnection stores what the check found.
func e16ApplyConnection(ctx context.Context, server *models.Server, outcome serverchecks.ConnectionOutcome) error {
	settings := server.Settings
	if outcome.IncrementCount {
		if err := model.Increment(ctx, server, "unreachable_count", 1); err != nil {
			return fmt.Errorf("count the failed check of server %d: %w", server.ID, err)
		}
		server.UnreachableCount++
	}
	if outcome.ResetCount {
		if err := models.F14Update(ctx, server, db.Values{"unreachable_count": 0}); err != nil {
			return fmt.Errorf("reset the failed checks of server %d: %w", server.ID, err)
		}
		server.UnreachableCount = 0
	}
	if outcome.SetReachability {
		if err := models.F14Update(ctx, settings, db.Values{
			"is_reachable": outcome.Reachable,
			"is_usable":    outcome.Usable,
		}); err != nil {
			return fmt.Errorf("store the reachability of server %d: %w", server.ID, err)
		}
		settings.IsReachable = outcome.Reachable
		settings.IsUsable = outcome.Usable
	}
	if outcome.DockerVersion != nil || outcome.ComposeVersion != nil {
		values := db.Values{"docker_version_checked_at": time.Now()}
		if outcome.DockerVersion != nil {
			values["docker_version"] = *outcome.DockerVersion
			values["docker_version_checked_at"] = time.Now()
			settings.DockerVersion = outcome.DockerVersion
		}
		if outcome.ComposeVersion != nil {
			values["compose_version"] = *outcome.ComposeVersion
			values["compose_version_checked_at"] = time.Now()
			settings.ComposeVersion = outcome.ComposeVersion
		}
		if err := models.F14Update(ctx, settings, values); err != nil {
			return fmt.Errorf("store the Docker version of server %d: %w", server.ID, err)
		}
	}
	if outcome.DispatchEvent {
		e16NotifyReachability(ctx, server, outcome.Reachable)
		if err := event.Dispatch(ctx, events.ServerReachabilityChanged{Server: server}); err != nil {
			slog.WarnContext(ctx, "reachability event dispatch failed", "server_id", server.ID, "error", err)
		}
	}
	if outcome.Reason != "" {
		slog.DebugContext(ctx, "server check changed the connection state",
			"server_id", server.ID,
			"reachable", outcome.Reachable,
			"usable", outcome.Usable,
			"reason", outcome.Reason)
	}

	return nil
}

// e16HostKeyMode is SshMultiplexingHelper::hostKeyCheckingMode for the stored
// server flags. The instance-wide SSH_HOST_KEY_CHECKING value is not read yet.
func e16HostKeyMode(server *models.Server) serverchecks.HostKeyMode {
	if server.Settings != nil && server.Settings.IsSSHHostKeyCheckDisabled {
		return serverchecks.HostKeyOff
	}
	if server.Settings != nil && server.Settings.IsSSHHostKeyCheckEnforced {
		return serverchecks.HostKeyEnforce
	}

	return serverchecks.HostKeyWarn
}

// Notification classes of the reachability pair, stored in
// notification_throttles like the PHP morph class.
const (
	e16UnreachableNotification = "App\\Notifications\\Server\\Unreachable"
	e16ReachableNotification   = "App\\Notifications\\Server\\Reachable"
	e16ServerMorphClass        = "App\\Models\\Server"
)

// e16NotificationWasSent reports whether the notification is throttled, which
// is the stored unreachable_notification_sent flag of PHP.
func e16NotificationWasSent(ctx context.Context, server *models.Server, notification string) bool {
	sent, err := models.NotificationWasSent(ctx, e16ServerMorphClass, server.ID, notification)
	if err != nil {
		slog.WarnContext(ctx, "read the notification throttle failed", "server_id", server.ID, "error", err)

		return false
	}

	return sent
}

// e16NotifyReachability sends the reachable or unreachable message, once per
// outage, as ServerReachabilityChanged does on PHP.
func e16NotifyReachability(ctx context.Context, server *models.Server, reachable bool) {
	team, err := model.Find[models.Team](ctx, server.TeamID)
	if err != nil {
		slog.WarnContext(ctx, "load the team of the server failed", "server_id", server.ID, "error", err)

		return
	}
	appURL := laravelconfig.From(ctx).App.URL

	if reachable {
		released, releaseErr := models.ReleaseNotification(ctx, e16ServerMorphClass, server.ID, e16UnreachableNotification)
		if releaseErr != nil {
			slog.WarnContext(ctx, "release the unreachable notification failed", "server_id", server.ID, "error", releaseErr)
		}
		if released {
			if err := notifications.Queue(ctx, &team, notifications.NewReachable(server, appURL, false)); err != nil {
				slog.WarnContext(ctx, "send the reachable notification failed", "server_id", server.ID, "error", err)
			}
		}

		return
	}

	if _, err := models.SendNotificationOnce(ctx, e16ServerMorphClass, server.ID, e16UnreachableNotification, nil, func() error {
		return notifications.Queue(ctx, &team, notifications.NewUnreachable(server, appURL, false))
	}); err != nil {
		slog.WarnContext(ctx, "send the unreachable notification failed", "server_id", server.ID, "error", err)
	}
}
