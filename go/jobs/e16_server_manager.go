package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serverchecks"
	"app/models"
)

// ServerManager decides what the scheduled checks of every server do on this
// run. It is the Go port of ServerManagerJob.
//
// The checks it dispatches are the connection, container, disk usage and patch
// checks of this task, and the cloud provider status check. The Sentinel
// version check (E-17), the image rescan and the vulnerability digest (E-21c)
// have no Go job yet; the run reports how many it skipped.
type ServerManager struct{}

func (ServerManager) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 5 * time.Minute}
}

func (ServerManager) Handle(ctx context.Context) error {
	now := time.Now()
	instance, err := model.Find[models.InstanceSettings](ctx, 0)
	if err != nil {
		return fmt.Errorf("load the instance settings: %w", err)
	}
	instanceTimezone := instance.InstanceTimezone
	if instanceTimezone == "" {
		instanceTimezone = "UTC"
	}

	servers, err := model.Query[models.Server]().OrderBy("id").Get(ctx)
	if err != nil {
		return fmt.Errorf("list the servers: %w", err)
	}

	views := make([]serverchecks.ServerView, 0, len(servers))
	byID := make(map[int64]*models.Server, len(servers))
	for index := range servers {
		server := &servers[index]
		if err := model.LoadMissing(ctx, server, "Settings"); err != nil {
			return fmt.Errorf("load the settings of server %d: %w", server.ID, err)
		}
		if server.Settings == nil {
			continue
		}
		byID[server.ID] = server
		views = append(views, e16ServerView(ctx, server))
	}

	options := serverchecks.ManagerOptions{
		Now:              now,
		InstanceTimezone: instanceTimezone,
		Cloud:            !e16SelfHosted(),
		Due: func(expression, timezone, dedupKey string) bool {
			return e16ShouldRunCronNow(ctx, expression, timezone, dedupKey, now)
		},
	}
	run := serverchecks.PlanManager(views, options)

	if err := e16Dispatch(ctx, run.CloudProviderStatusChecks, byID, func(server models.Server) any {
		return ServerCloudProviderStatusCheck{Server: server}
	}); err != nil {
		return err
	}
	if err := e16Dispatch(ctx, run.ConnectionChecks, byID, func(server models.Server) any {
		return ServerConnectionCheck{Server: server}
	}); err != nil {
		return err
	}
	if err := e16Dispatch(ctx, run.ServerChecks, byID, func(server models.Server) any {
		return ServerCheck{Server: server}
	}); err != nil {
		return err
	}
	if err := e16Dispatch(ctx, run.StorageChecks, byID, func(server models.Server) any {
		return ServerStorageCheck{Server: server}
	}); err != nil {
		return err
	}
	if err := e16Dispatch(ctx, run.PatchChecks, byID, func(server models.Server) any {
		return ServerPatchCheck{Server: server}
	}); err != nil {
		return err
	}

	if missing := len(run.SentinelVersionChecks) + len(run.ImageRescans) + len(run.ImageScanDigests); missing > 0 {
		slog.DebugContext(ctx, "server manager skipped checks without a Go job",
			"sentinel_version_checks", len(run.SentinelVersionChecks),
			"image_rescans", len(run.ImageRescans),
			"image_scan_digests", len(run.ImageScanDigests))
	}

	return nil
}

// e16ServerView maps the stored server to the flags the manager reads.
func e16ServerView(ctx context.Context, server *models.Server) serverchecks.ServerView {
	settings := server.Settings
	waitSeconds := serverchecks.WaitBeforeDoingSSHCheck(settings.SentinelPushIntervalSeconds)
	view := serverchecks.ServerView{
		ID:                      server.ID,
		TeamID:                  server.TeamID,
		UnreachableCount:        server.UnreachableCount,
		HasPlaceholderIP:        server.HasPlaceholderIP(),
		IsBuildServer:           server.IsBuildServer(),
		IsSwarmWorker:           server.IsSwarmWorker(),
		IsReachable:             settings.IsReachable,
		IsUsable:                settings.IsUsable,
		ForceDisabled:           settings.ForceDisabled,
		IsTransferredAway:       server.IsTransferredAway(),
		SentinelEnabled:         server.IsSentinelEnabled(),
		SentinelLive:            server.SentinelUpdatedAt.After(time.Now().Add(-time.Duration(waitSeconds) * time.Second)),
		SentinelVersionReported: e16SentinelVersionReported(ctx, server.ID),
		SentinelUpdatedAt:       server.SentinelUpdatedAt,
		SentinelPushInterval:    settings.SentinelPushIntervalSeconds,
		ServerTimezone:          settings.ServerTimezone,
		PatchCheckFrequency:     settings.PatchCheckFrequency,
		DiskUsageCheckFrequency: settings.ServerDiskUsageCheckFrequency,
		IsImageScanEnabled:      settings.IsImageScanEnabled,
		HasCloudResource:        e16HasCloudResource(server),
		HasCloudProviderToken:   server.CloudProviderTokenID != nil,
	}

	return view
}

// e16HasCloudResource reports whether the server was created at a provider.
func e16HasCloudResource(server *models.Server) bool {
	return server.HetznerServerID != nil || server.VultrInstanceID != nil ||
		server.DigitaloceanDropletID != nil || server.HostingerVirtualMachineID != nil
}

// e16Dispatch queues one job per server ID.
func e16Dispatch(ctx context.Context, ids []int64, servers map[int64]*models.Server, job func(models.Server) any) error {
	for _, id := range ids {
		server := servers[id]
		if server == nil {
			continue
		}
		if _, err := queue.Dispatch(ctx, job(*server)); err != nil {
			return fmt.Errorf("queue a server check for server %d: %w", id, err)
		}
	}

	return nil
}

// e16ShouldRunCronNow mirrors shouldRunCronNow: the dedup key remembers the
// last window that ran, so a late run catches up a missed minute.
func e16ShouldRunCronNow(ctx context.Context, expression, timezone, dedupKey string, now time.Time) bool {
	location, err := time.LoadLocation(timezone)
	if err != nil {
		location = time.UTC
	}
	at := now.In(location)
	schedule, err := serverchecks.ParseCron(expression)
	if err != nil {
		slog.WarnContext(ctx, "invalid cron expression", "expression", expression, "error", err)

		return false
	}

	previous := schedule.Previous(at)
	last, seen, _ := cache.Get[string](ctx, dedupKey)
	shouldFire := !seen && schedule.Due(at)
	if seen {
		lastTime, err := time.Parse(time.RFC3339, last)
		if err == nil {
			shouldFire = previous.After(lastTime)
		}
	}

	chosen := at
	if !shouldFire && !previous.IsZero() {
		chosen = previous
	}
	if err := cache.Put(ctx, dedupKey, chosen.Format(time.RFC3339), 30*24*time.Hour); err != nil {
		slog.WarnContext(ctx, "store the cron window failed", "key", dedupKey, "error", err)
	}

	return shouldFire
}

// e16SentinelVersionReported reports whether Sentinel already pushed its
// version, in which case the manager does not read it again.
func e16SentinelVersionReported(ctx context.Context, serverID int64) bool {
	reported, seen, _ := cache.Get[any](ctx, "sentinel:reported-version:"+itoa64(serverID))

	return seen && reported != nil
}

func itoa64(value int64) string {
	return strconv.FormatInt(value, 10)
}
