package jobs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"app/internal/versions"
)

func u14cWrite(t *testing.T, directory, name, content string) string {
	t.Helper()

	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}

	return path
}

const u14cUpstream = `{"sentinel":{"v1":{"version":"1.1.5"}}}`

func TestU14CSentinelVersionIsTheUpstreamPinWithoutVersionsJSON(t *testing.T) {
	directory := t.TempDir()
	upstream := u14cWrite(t, directory, "upstream.json", u14cUpstream)

	got := sentinelVersionFrom(context.Background(), versions.Config{CurrentVersion: "4.1.0"}, filepath.Join(directory, "versions.json"), upstream, versions.Settings{UpdateChannel: "stable"})

	if got != "1.1.5" {
		t.Fatalf("sentinel version = %q, want the upstream pin 1.1.5", got)
	}
}

func TestU14CSentinelVersionFollowsTheFetchedVersionsJSON(t *testing.T) {
	directory := t.TempDir()
	upstream := u14cWrite(t, directory, "upstream.json", u14cUpstream)
	fetched := u14cWrite(t, directory, "versions.json", `{"stable":{"coolify":{"version":"4.1.0"},"sentinel":{"version":"1.2.0"}}}`)

	got := sentinelVersionFrom(context.Background(), versions.Config{CurrentVersion: "4.1.0"}, fetched, upstream, versions.Settings{UpdateChannel: "stable"})

	if got != "1.2.0" {
		t.Fatalf("sentinel version = %q, want 1.2.0 from versions.json", got)
	}
}

func TestU14CSentinelVersionNeverFallsBelowTheUpstreamPin(t *testing.T) {
	directory := t.TempDir()
	upstream := u14cWrite(t, directory, "upstream.json", u14cUpstream)
	fetched := u14cWrite(t, directory, "versions.json", `{"stable":{"coolify":{"version":"4.1.0"},"sentinel":{"version":"1.0.0"}}}`)

	got := sentinelVersionFrom(context.Background(), versions.Config{CurrentVersion: "4.1.0"}, fetched, upstream, versions.Settings{UpdateChannel: "stable"})

	if got != "1.1.5" {
		t.Fatalf("sentinel version = %q, want the pin 1.1.5", got)
	}
}

func TestU14CSentinelVersionIsEmptyWhenNothingNamesOne(t *testing.T) {
	if got := sentinelVersionFrom(context.Background(), versions.Config{}, "", "", versions.Settings{}); got != "" {
		t.Fatalf("sentinel version = %q, want none", got)
	}
}

func TestU14CSentinelJobReadsTheUpstreamPinOfTheInstance(t *testing.T) {
	ctx, _, _ := e01dDatabase(t)
	t.Setenv("UPSTREAM_PATH", u14cWrite(t, t.TempDir(), "upstream.json", `{"sentinel":{"v1":{"version":"1.9.9"}}}`))

	if got := e17LatestSentinelVersion(ctx); got != "1.9.9" {
		t.Fatalf("the job would start coollabsio/sentinel:%s, want 1.9.9", got)
	}
}
