package versions_test

import (
	"os"
	"path/filepath"
	"testing"

	"app/internal/versions"
)

func loadChannels(t *testing.T) map[string]versions.Channel {
	t.Helper()

	channels, err := versions.ReadChannels(filepath.Join("testdata", "versions.json"))
	if err != nil {
		t.Fatalf("read channels: %v", err)
	}

	return channels
}

func loadUpstream(t *testing.T) versions.Upstream {
	t.Helper()

	upstream, err := versions.ReadUpstream(filepath.Join("testdata", "upstream.json"))
	if err != nil {
		t.Fatalf("read upstream: %v", err)
	}

	return upstream
}

func TestNewestChannel(t *testing.T) {
	channel := func(version string) versions.Channel {
		return versions.Channel{Coolify: versions.Versioned{Version: version}}
	}

	channels := map[string]versions.Channel{
		"stable":  channel("4.5.1"),
		"preview": channel("4.6.0-beta.1"),
		"nightly": channel("4.7.0-nightly.20261207"),
	}

	nightlyOfTheRelease := map[string]versions.Channel{
		"stable":  channel("4.5.1"),
		"preview": channel("4.6.0-beta.1"),
		"nightly": channel("4.6.0-rc.1"),
	}

	tests := []struct {
		name     string
		channels map[string]versions.Channel
		current  string
		settings versions.Settings
		want     string
	}{
		{name: "stable", channels: channels, current: "4.5.0", settings: versions.Settings{UpdateChannel: "stable"}, want: "stable"},
		{name: "preview", channels: channels, current: "4.5.0", settings: versions.Settings{UpdateChannel: "preview"}, want: "preview"},
		{name: "nightly", channels: channels, current: "4.5.0", settings: versions.Settings{UpdateChannel: "nightly"}, want: "nightly"},
		{name: "unknown channel follows stable", channels: channels, current: "4.5.0", settings: versions.Settings{UpdateChannel: ""}, want: "stable"},
		{name: "equal versions keep stable", channels: map[string]versions.Channel{
			"stable": channel("4.6.0"), "preview": channel("4.6.0"), "nightly": channel("4.6.0"),
		}, current: "4.5.0", settings: versions.Settings{UpdateChannel: "nightly"}, want: "stable"},
		{
			name:     "previous nightly is kept below the current release",
			channels: nightlyOfTheRelease,
			current:  "4.6.0",
			settings: versions.Settings{UpdateChannel: "stable", PreviousUpdateChannel: "nightly"},
			want:     "nightly",
		},
		{
			name:     "previous nightly above the current release is dropped",
			channels: channels,
			current:  "4.6.0",
			settings: versions.Settings{UpdateChannel: "stable", PreviousUpdateChannel: "nightly"},
			want:     "preview",
		},
		{
			name:     "previous channel does not exceed the followed channel",
			channels: channels,
			current:  "4.6.0",
			settings: versions.Settings{UpdateChannel: "preview", PreviousUpdateChannel: "stable"},
			want:     "preview",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := versions.NewestChannel(test.channels, test.current, test.settings); got != test.want {
				t.Fatalf("NewestChannel = %q, want %q", got, test.want)
			}
		})
	}
}

func TestResolveAppliesUpstreamPins(t *testing.T) {
	channels := loadChannels(t)
	upstream := loadUpstream(t)

	config := versions.Config{
		CurrentVersion:         "4.5.0",
		VersionsURL:            "https://cdn.test/coolify/versions.json",
		StableUpgradeScriptURL: "https://cdn.test/coolify/upgrade.sh",
	}

	snapshot := config.Resolve(channels, versions.Settings{UpdateChannel: "stable"}, upstream)

	if snapshot.Channel != "stable" {
		t.Fatalf("channel = %q, want stable", snapshot.Channel)
	}
	if snapshot.Coolify.Version != "4.5.1" {
		t.Fatalf("coolify = %q, want the CDN version 4.5.1", snapshot.Coolify.Version)
	}
	if snapshot.Helper == nil || snapshot.Helper.Version != "1.0.19" {
		t.Fatalf("helper = %+v, want the pinned 1.0.19", snapshot.Helper)
	}
	if snapshot.Sentinel == nil || snapshot.Sentinel.Version != "1.1.5" {
		t.Fatalf("sentinel = %+v, want the pinned 1.1.5", snapshot.Sentinel)
	}
	if snapshot.SentinelHost == nil || snapshot.SentinelHost.Digest == "" {
		t.Fatalf("sentinel-host = %+v, want the pinned digest", snapshot.SentinelHost)
	}
	if got := snapshot.Traefik["v3.8"]; got != "3.8.1" {
		t.Fatalf("traefik v3.8 = %q, want the newer CDN version 3.8.1", got)
	}
	if got := snapshot.Traefik["v3.7"]; got != "3.7.20" {
		t.Fatalf("traefik v3.7 = %q, want the pinned 3.7.20", got)
	}
	if got := snapshot.Traefik["v3.6"]; got != "3.6.25" {
		t.Fatalf("traefik v3.6 = %q, want the missing line pinned to 3.6.25", got)
	}
	if snapshot.UpgradeScriptURL != "https://cdn.test/coolify/upgrade.sh" {
		t.Fatalf("upgrade script = %q, want the stable script", snapshot.UpgradeScriptURL)
	}
	if got := versions.TraefikVersions(snapshot); got["v3.8"] != "3.8.1" {
		t.Fatalf("traefik versions = %+v, want the resolved lines", got)
	}
	if got := versions.TraefikVersions(versions.Snapshot{}); got != nil {
		t.Fatalf("traefik versions = %+v, want nil without data", got)
	}
}

func TestResolveWithoutVersionsFileKeepsTheRunningVersion(t *testing.T) {
	upstream := loadUpstream(t)

	config := versions.Config{
		CurrentVersion:         "4.6.0",
		VersionsURL:            "https://cdn.test/coolify/versions.json",
		StableUpgradeScriptURL: "https://cdn.test/coolify/upgrade.sh",
	}

	snapshot := config.Resolve(nil, versions.Settings{UpdateChannel: "nightly"}, upstream)

	if snapshot.Channel != "" {
		t.Fatalf("channel = %q, want none", snapshot.Channel)
	}
	if snapshot.Coolify.Version != "4.6.0" {
		t.Fatalf("coolify = %q, want the running version", snapshot.Coolify.Version)
	}
	if snapshot.Helper == nil || snapshot.Helper.Version != "1.0.19" {
		t.Fatalf("helper = %+v, want the pinned 1.0.19", snapshot.Helper)
	}
	if snapshot.UpgradeScriptURL != "" {
		t.Fatalf("upgrade script = %q, want none without versions data", snapshot.UpgradeScriptURL)
	}
}

func TestResolveNeverGoesBelowTheRunningVersion(t *testing.T) {
	channels := loadChannels(t)

	config := versions.Config{CurrentVersion: "4.7.0", VersionsURL: "https://cdn.test/coolify/versions.json"}

	snapshot := config.Resolve(channels, versions.Settings{UpdateChannel: "stable"}, nil)

	if snapshot.Coolify.Version != "4.7.0" {
		t.Fatalf("coolify = %q, want the running 4.7.0", snapshot.Coolify.Version)
	}
}

func TestUpgradeScriptURL(t *testing.T) {
	tests := []struct {
		versionsURL string
		channel     string
		want        string
	}{
		{versionsURL: "https://cdn.test/coolify/versions.json", channel: "stable", want: "https://cdn.test/coolify/upgrade.sh"},
		{versionsURL: "https://cdn.test/coolify/versions.json", channel: "preview", want: "https://cdn.test/coolify/preview/upgrade.sh"},
		{versionsURL: "https://cdn.test/coolify/versions.json", channel: "nightly", want: "https://cdn.test/coolify/nightly/upgrade.sh"},
	}

	for _, test := range tests {
		if got := versions.UpgradeScriptURL(test.versionsURL, test.channel, "https://cdn.test/coolify/upgrade.sh"); got != test.want {
			t.Errorf("UpgradeScriptURL(%q) = %q, want %q", test.channel, got, test.want)
		}
	}
}

func TestHelperUpgrade(t *testing.T) {
	snapshot := versions.Snapshot{Helper: &versions.Versioned{Version: "1.0.19"}}

	if version, ok := versions.HelperUpgrade(snapshot, "1.0.18"); !ok || version != "1.0.19" {
		t.Fatalf("HelperUpgrade from 1.0.18 = %q, %v", version, ok)
	}
	if _, ok := versions.HelperUpgrade(snapshot, "1.0.19"); ok {
		t.Fatal("HelperUpgrade must not report the same version")
	}
	if _, ok := versions.HelperUpgrade(versions.Snapshot{}, "0"); ok {
		t.Fatal("HelperUpgrade must not report a missing helper")
	}
}

func TestReadChannelsMissingFile(t *testing.T) {
	channels, err := versions.ReadChannels(filepath.Join(t.TempDir(), "versions.json"))
	if err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if channels != nil {
		t.Fatalf("channels = %+v, want nil", channels)
	}
}

func TestReadChannelsInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "versions.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := versions.ReadChannels(path); err == nil {
		t.Fatal("invalid JSON must return an error")
	}
}
