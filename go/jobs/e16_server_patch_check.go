package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/cache"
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

// ServerPatchCheck is the scheduled package update check of a server. It is
// the Go port of ServerPatchCheckJob.
type ServerPatchCheck struct {
	Server models.Server `queue:"model"`
	// Manual marks a check that a user started from the patches page: it saves
	// the result also for a server that is not functional, and it sends no
	// "updates available" message.
	Manual bool
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serverchecks.Executor `json:"-"`
}

func (ServerPatchCheck) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 10 * time.Minute}
}

// E16ServerPatchCheckRunningKey is the cache key that shows a manual check in
// progress on the patches page.
func E16ServerPatchCheckRunningKey(serverUUID string) string {
	return "server-patch-check-running:" + serverUUID
}

// E16DispatchServerPatchCheck queues a check that a user started.
func E16DispatchServerPatchCheck(ctx context.Context, server models.Server) error {
	key := E16ServerPatchCheckRunningKey(server.UUID)
	if err := cache.Put(ctx, key, true, 15*time.Minute); err != nil {
		return fmt.Errorf("mark the patch check of server %d as running: %w", server.ID, err)
	}
	if _, err := queue.Dispatch(ctx, ServerPatchCheck{Server: server, Manual: true}); err != nil {
		return fmt.Errorf("queue the patch check of server %d: %w", server.ID, err)
	}

	return nil
}

func (j ServerPatchCheck) Handle(ctx context.Context) error {
	server := &j.Server
	defer func() {
		_ = cache.Forget(ctx, E16ServerPatchCheckRunningKey(server.UUID))
		if err := event.Dispatch(ctx, events.ServerPatchCheckFinished{TeamID: &server.TeamID, ServerUUID: &server.UUID}); err != nil {
			slog.WarnContext(ctx, "patch check finished event failed", "server_id", server.ID, "error", err)
		}
	}()

	if err := model.LoadMissing(ctx, server, "Settings", "Team"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if server.Settings == nil || server.Team == nil || server.IsTransferredAway() {
		return nil
	}
	if !server.IsFunctional() {
		if j.Manual {
			return e16SavePatchError(ctx, server, "Server is not reachable or not ready.")
		}

		return nil
	}

	previousError := server.Settings.PatchCheckError

	exec := j.Exec
	if exec == nil {
		keyPath, err := e15EnsureKeyFile(server)
		if err != nil {
			return fmt.Errorf("read the key of server %d: %w", server.ID, err)
		}
		exec = e15SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: e15SSHTarget(server, keyPath)}
	}

	result, err := serverchecks.CheckPatches(ctx, exec, serverchecks.PatchOptions{CheckConnection: true})
	if err != nil {
		return fmt.Errorf("check the patches of server %d: %w", server.ID, err)
	}

	if err := e16SavePatchResult(ctx, server, result); err != nil {
		return err
	}
	if result.Error != nil {
		// Notify only when the state changes from ok to error, not on every
		// check of a broken server.
		if previousError == nil || *previousError == "" {
			e16NotifyPatchCheck(ctx, server, result)
		}

		return nil
	}

	// ConfigureAutomaticSecurityUpdates::ensureConfigured belongs to the server
	// actions task (E-17); the check itself is complete without it.

	if !j.Manual && result.TotalUpdates > 0 {
		e16NotifyPatchCheck(ctx, server, result)
	}

	return nil
}

// e16SavePatchResult stores the full result, as saveResult does.
func e16SavePatchResult(ctx context.Context, server *models.Server, result serverchecks.PatchResult) error {
	values := db.Values{
		"patch_check_result": db.NewJSON(result.ToArray()),
		"patch_check_error":  nil,
		"patch_checked_at":   time.Now(),
	}
	if result.Error != nil {
		partial := map[string]any{
			"osId":            result.OSID,
			"package_manager": nil,
		}
		if result.PackageManager != nil {
			partial["package_manager"] = string(*result.PackageManager)
		}
		values["patch_check_result"] = db.NewJSON(partial)
		values["patch_check_error"] = *result.Error
	}
	if err := models.F14Update(ctx, server.Settings, values); err != nil {
		return fmt.Errorf("store the patch check of server %d: %w", server.ID, err)
	}

	server.Settings.PatchCheckError = result.Error
	server.Settings.PatchCheckedAt = e16PtrTime(time.Now())

	return nil
}

// e16SavePatchError stores a check that could not run.
func e16SavePatchError(ctx context.Context, server *models.Server, message string) error {
	if err := models.F14Update(ctx, server.Settings, db.Values{
		"patch_check_result": db.NewJSON(map[string]any{}),
		"patch_check_error":  message,
		"patch_checked_at":   time.Now(),
	}); err != nil {
		return fmt.Errorf("store the patch check error of server %d: %w", server.ID, err)
	}
	server.Settings.PatchCheckError = &message

	return nil
}

// e16NotifyPatchCheck sends ServerPatchCheck to the team.
func e16NotifyPatchCheck(ctx context.Context, server *models.Server, result serverchecks.PatchResult) {
	team, err := model.Find[models.Team](ctx, server.TeamID)
	if err != nil {
		slog.WarnContext(ctx, "load the team of the server failed", "server_id", server.ID, "error", err)

		return
	}
	data := notifications.PatchData{
		TotalUpdates:    result.TotalUpdates,
		SecurityUpdates: result.SecurityUpdates,
		Updates:         e16PatchUpdateMaps(result),
		RebootRequired:  result.RebootRequired,
		OSID:            result.OSID,
	}
	if result.Error != nil {
		data.Error = *result.Error
	}
	if result.PackageManager != nil {
		data.PackageManager = string(*result.PackageManager)
	}
	if err := notifications.Queue(ctx, &team, notifications.NewServerPatchCheck(server, data, laravelconfig.From(ctx).App.URL)); err != nil {
		slog.WarnContext(ctx, "send the patch notification failed", "server_id", server.ID, "error", err)
	}
}

func e16PatchUpdateMaps(result serverchecks.PatchResult) []map[string]any {
	stored, _ := result.ToArray()["updates"].([]any)
	updates := make([]map[string]any, 0, len(stored))
	for _, update := range stored {
		if values, ok := update.(map[string]any); ok {
			updates = append(updates, values)
		}
	}

	return updates
}

func e16PtrTime(value time.Time) *time.Time {
	return &value
}
