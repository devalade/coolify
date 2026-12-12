package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	"app/internal/serveractions"
	"app/internal/versions"
	"app/models"
)

// CheckAndStartSentinel is the Go port of CheckAndStartSentinelJob: it
// restarts Sentinel when the container is missing, unhealthy, outdated, or
// stalled.
type CheckAndStartSentinel struct {
	Server models.Server `queue:"model"`
	// LatestVersion is get_latest_sentinel_version(). A scheduler fills it; an
	// empty value reads the upstream pin.
	LatestVersion string
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serveractions.Executor `json:"-"`
}

// JobOptions matches the PHP job: one try, 120 seconds.
func (CheckAndStartSentinel) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 120 * time.Second}
}

// Handle checks the server once.
func (j CheckAndStartSentinel) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if !server.IsSentinelEnabled() || !server.IsFunctional() {
		return nil
	}

	exec := j.Exec
	if exec == nil {
		runner, err := e17ExecutorFor(server)
		if err != nil {
			return err
		}
		exec = runner
	}

	latest := j.LatestVersion
	if latest == "" {
		latest = e17LatestSentinelVersion()
	}

	var pushInterval *int32
	if server.Settings != nil {
		pushInterval = e17Int32(server.Settings.SentinelPushIntervalSeconds)
	}
	options := serveractions.SentinelCheckOptions{
		Start:               e17SentinelOptions(ctx, server, latest),
		LatestVersion:       latest,
		WaitingSince:        server.SentinelWaitingSince,
		UpdatedAt:           server.SentinelUpdatedAt,
		PushIntervalSeconds: pushInterval,
		Now:                 time.Now(),
		AllowStallRestart: func() bool {
			added, err := cache.Add(ctx, "sentinel:stall-restart:"+e17Itoa(server.ID), true, serveractions.SentinelStallRestartIntervalSeconds*time.Second)

			return err == nil && added
		},
		RememberPushProblem: func(problem string) { e17RememberSentinelPushProblem(ctx, server, problem) },
	}

	outcome, err := serveractions.CheckAndStartSentinel(ctx, exec, server, options)
	if err != nil {
		return err
	}
	if outcome != nil && outcome.Started {
		version := outcome.RestartedVersion
		e17Dispatch(ctx, events.SentinelRestarted{TeamID: &server.TeamID, ServerUUID: server.UUID, Version: &version})
	}

	return nil
}

// e17SentinelOptions maps the server settings to the Sentinel start.
func e17SentinelOptions(ctx context.Context, server *models.Server, latest string) serveractions.SentinelOptions {
	settings := server.Settings
	token := ""
	if settings != nil && settings.SentinelToken != nil {
		token = settings.SentinelToken.Value
	}
	endpoint := ""
	if settings != nil && settings.SentinelCustomURL != nil {
		endpoint = *settings.SentinelCustomURL
	}
	license := (*string)(nil)
	if settings != nil && settings.GeoipMaxmindLicenseKey != nil {
		value := settings.GeoipMaxmindLicenseKey.Value
		license = &value
	}

	options := serveractions.SentinelOptions{
		Version:        latest,
		Token:          token,
		Endpoint:       endpoint,
		IsDev:          false,
		RegistryURL:    e17RegistryURL(ctx),
		BaseConfigPath: "/data/coolify",
		Traffic: serveractions.SentinelTrafficOptions{
			CollectsTraffic:        server.IsTrafficAnalyticsEnabled() && server.HasTrafficAnalyticsProxy(),
			LogDirectory:           serveractions.TrafficLogDirectory(server, "/data/coolify", "", ""),
			GeoIPMaxmindLicenseKey: license,
		},
	}
	if settings != nil {
		options.Debug = settings.IsSentinelDebugEnabled
		options.MetricsEnabled = server.IsMetricsEnabled()
		options.MetricsRefreshRateSeconds = e17Int32(settings.SentinelMetricsRefreshRateSeconds)
		options.MetricsHistoryDays = e17Int32(settings.SentinelMetricsHistoryDays)
		options.PushIntervalSeconds = e17Int32(settings.SentinelPushIntervalSeconds)
		options.Traffic.TopN = e17Int32(settings.TrafficTopn)
		options.Traffic.SampleThreshold = e17Int32(settings.TrafficSampleThreshold)
		options.Traffic.Retention1hDays = e17Int32(settings.TrafficRetention1hDays)
		options.Traffic.Retention1dDays = e17Int32(settings.TrafficRetention1dDays)
		options.Traffic.GeoIPEnabled = settings.IsGeoipEnabled
		options.Traffic.GeoIPRefreshDays = e17Int32(settings.GeoipRefreshDays)
		options.Traffic.TrafficIPMode = settings.TrafficIPMode
	}

	return options
}

func e17Int32(value int32) *int32 {
	return &value
}

func e17Itoa(value int64) string {
	return strconv.FormatInt(value, 10)
}

// e17RememberSentinelPushProblem stores or clears the push problem that the
// server page shows, as Server::rememberSentinelPushProblem() does.
func e17RememberSentinelPushProblem(ctx context.Context, server *models.Server, problem string) {
	key := "sentinel:push-problem:" + e17Itoa(server.ID)
	if problem == "" {
		_ = cache.Forget(ctx, key)

		return
	}
	if len(problem) > 500 {
		problem = problem[:500]
	}
	if err := cache.Put(ctx, key, problem, 24*time.Hour); err != nil {
		slog.WarnContext(ctx, "could not remember the Sentinel push problem", "server_id", server.ID, "error", err)
	}
}

// e17LatestSentinelVersion is get_latest_sentinel_version(): the upstream pin,
// because the fetched channel data is not part of this job.
func e17LatestSentinelVersion() string {
	path := e17FindUpstream()
	if path == "" {
		return "0.0.0"
	}
	upstream, err := versions.ReadUpstream(path)
	if err != nil {
		return "0.0.0"
	}
	snapshot := versions.Config{}.Resolve(nil, versions.Settings{}, upstream)
	if snapshot.Sentinel == nil || snapshot.Sentinel.Version == "" {
		return "0.0.0"
	}

	return snapshot.Sentinel.Version
}

// e17FindUpstream finds upstream.json above the working directory.
func e17FindUpstream() string {
	if path := os.Getenv("UPSTREAM_PATH"); path != "" {
		return path
	}
	directory, err := os.Getwd()
	if err != nil {
		return ""
	}
	for depth := 0; depth < 5; depth++ {
		candidate := filepath.Join(directory, "upstream.json")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			break
		}
		directory = parent
	}

	return ""
}
