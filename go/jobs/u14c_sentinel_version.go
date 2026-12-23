package jobs

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"

	"app/internal/versions"
	"app/models"
)

// noSentinelVersion is what get_latest_sentinel_version() returns when no
// versions data names a Sentinel release.
const noSentinelVersion = "0.0.0"

// LatestSentinelVersion is get_latest_sentinel_version(): the Sentinel version
// of the channel that the instance follows in the local versions.json, never
// below the pin in upstream.json. It is empty when neither file names one.
func LatestSentinelVersion(ctx context.Context) string {
	settings := versions.Settings{}
	if row, err := models.InstanceSettingsFor(ctx); err == nil && row != nil {
		settings = j04SettingsOf(row)
	}

	return sentinelVersionFrom(ctx, j04VersionsConfig(ctx), j04VersionsPath(ctx), u14cUpstreamPath(ctx), settings)
}

func sentinelVersionFrom(ctx context.Context, config versions.Config, versionsPath, upstreamPath string, settings versions.Settings) string {
	var upstream versions.Upstream
	if upstreamPath != "" {
		read, err := versions.ReadUpstream(upstreamPath)
		if err != nil {
			slog.WarnContext(ctx, "could not read upstream.json", "path", upstreamPath, "error", err)
		}
		upstream = read
	}

	snapshot, err := config.Load(versionsPath, settings, upstream)
	if err != nil {
		slog.WarnContext(ctx, "could not read the local versions.json, using the upstream pins", "path", versionsPath, "error", err)
		snapshot = config.Resolve(nil, settings, upstream)
	}
	if snapshot.Sentinel == nil {
		return ""
	}

	return snapshot.Sentinel.Version
}

// u14cUpstreamPath is base_path('upstream.json'). A development checkout keeps
// it above the working directory, and UPSTREAM_PATH names it explicitly.
func u14cUpstreamPath(ctx context.Context) string {
	if path := os.Getenv("UPSTREAM_PATH"); path != "" {
		return path
	}
	if path := j04UpstreamPath(ctx); fileExists(path) {
		return path
	}
	directory, err := os.Getwd()
	if err != nil {
		return ""
	}
	for depth := 0; depth < 5; depth++ {
		candidate := filepath.Join(directory, "upstream.json")
		if fileExists(candidate) {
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

func fileExists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}
