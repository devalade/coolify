package versions_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"app/internal/versions"
)

const cdnChannels = `{
	"stable": {
		"coolify": {"version": "4.6.0"},
		"helper": {"version": "1.0.20"},
		"traefik": {"v3.8": "3.8.1"}
	},
	"preview": {
		"coolify": {"version": "4.6.1-beta.1"},
		"helper": {"version": "1.0.20"}
	},
	"nightly": {
		"coolify": {"version": "4.7.0-nightly.1"}
	}
}`

func testClient(tries int) *versions.CDNClient {
	return &versions.CDNClient{
		Client: &http.Client{},
		Tries:  tries,
		Delay:  func(attempt, retryAfter int) time.Duration { return 0 },
	}
}

func testConfig(serverURL string) versions.Config {
	return versions.Config{
		CurrentVersion:         "4.5.0",
		VersionsURL:            serverURL + "/coolify/versions.json",
		StableUpgradeScriptURL: serverURL + "/coolify/upgrade.sh",
	}
}

func TestFetchLatest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(cdnChannels))
	}))
	defer server.Close()

	latest, err := testClient(3).FetchLatest(context.Background(), testConfig(server.URL), versions.Settings{UpdateChannel: "stable"})
	if err != nil {
		t.Fatalf("fetch latest: %v", err)
	}
	if latest == nil {
		t.Fatal("latest is nil")
	}

	if latest.Channel != "stable" || latest.Versions.Coolify.Version != "4.6.0" {
		t.Fatalf("channel = %q version = %q", latest.Channel, latest.Versions.Coolify.Version)
	}
	if latest.UpgradeScriptURL != server.URL+"/coolify/upgrade.sh" {
		t.Fatalf("upgrade script = %q", latest.UpgradeScriptURL)
	}

	preview, err := testClient(3).FetchLatest(context.Background(), testConfig(server.URL), versions.Settings{UpdateChannel: "preview"})
	if err != nil {
		t.Fatalf("fetch preview: %v", err)
	}
	if preview.Channel != "preview" {
		t.Fatalf("channel = %q, want preview", preview.Channel)
	}
	if preview.UpgradeScriptURL != server.URL+"/coolify/preview/upgrade.sh" {
		t.Fatalf("upgrade script = %q", preview.UpgradeScriptURL)
	}
}

func TestFetchLatestRetriesServerErrors(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(cdnChannels))
	}))
	defer server.Close()

	latest, err := testClient(2).FetchLatest(context.Background(), testConfig(server.URL), versions.Settings{UpdateChannel: "stable"})
	if err != nil {
		t.Fatalf("fetch latest: %v", err)
	}
	if latest == nil || requests != 2 {
		t.Fatalf("latest = %+v after %d requests, want a result after a retry", latest, requests)
	}
}

func TestFetchLatestRetriesTooManyRequests(t *testing.T) {
	requests := 0
	var retryAfter int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			w.Header().Set("Retry-After", "42")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(cdnChannels))
	}))
	defer server.Close()

	client := testClient(2)
	client.Delay = func(attempt, seconds int) time.Duration {
		retryAfter = seconds
		return 0
	}

	latest, err := client.FetchLatest(context.Background(), testConfig(server.URL), versions.Settings{UpdateChannel: "stable"})
	if err != nil {
		t.Fatalf("fetch latest: %v", err)
	}
	if latest == nil || requests != 2 {
		t.Fatalf("latest = %+v after %d requests", latest, requests)
	}
	if retryAfter != 42 {
		t.Fatalf("retry after = %d, want the Retry-After header", retryAfter)
	}
}

func TestFetchLatestRejectsFailures(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		requests    int
		expectError bool
	}{
		{name: "client error", status: http.StatusNotFound, body: "not found", requests: 1},
		{name: "invalid json", status: http.StatusOK, body: "{", requests: 1},
		{name: "missing channel", status: http.StatusOK, body: `{}`, requests: 1, expectError: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()

			latest, err := testClient(3).FetchLatest(context.Background(), testConfig(server.URL), versions.Settings{UpdateChannel: "stable"})
			if test.expectError {
				if err == nil {
					t.Fatalf("fetch latest succeeded with %+v, want an error", latest)
				}
			} else {
				if err != nil {
					t.Fatalf("fetch latest: %v", err)
				}
				if latest != nil {
					t.Fatalf("latest = %+v, want nil", latest)
				}
			}
			if requests != test.requests {
				t.Fatalf("requests = %d, want %d", requests, test.requests)
			}
		})
	}
}

func TestRetryDelay(t *testing.T) {
	noJitter := func(int) int { return 0 }
	fullJitter := func(max int) int { return max }

	tests := []struct {
		name       string
		attempt    int
		retryAfter int
		jitter     func(int) int
		want       time.Duration
	}{
		{name: "exponential first retry", attempt: 1, retryAfter: 0, jitter: noJitter, want: 2 * time.Second},
		{name: "exponential later retry", attempt: 3, retryAfter: 0, jitter: noJitter, want: 8 * time.Second},
		{name: "retry after header", attempt: 1, retryAfter: 5, jitter: noJitter, want: 5 * time.Second},
		{name: "retry after is capped", attempt: 1, retryAfter: 600, jitter: noJitter, want: 60 * time.Second},
		{name: "jitter is added", attempt: 1, retryAfter: 0, jitter: fullJitter, want: 4 * time.Second},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := versions.RetryDelay(test.attempt, test.retryAfter, test.jitter); got != test.want {
				t.Fatalf("RetryDelay = %v, want %v", got, test.want)
			}
		})
	}
}

type fakeSettingsStore struct {
	settings versions.Settings
	stored   []string
}

func (f *fakeSettingsStore) Settings(context.Context) (versions.Settings, error) {
	return f.settings, nil
}

func (f *fakeSettingsStore) SetHelperVersion(_ context.Context, version string) error {
	f.stored = append(f.stored, version)
	f.settings.HelperVersion = version

	return nil
}

func TestRefreshWritesTheNewVersionsFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(cdnChannels))
	}))
	defer server.Close()

	versionsPath := filepath.Join(t.TempDir(), "versions.json")
	writeFile(t, versionsPath, `{"stable": {"coolify": {"version": "4.5.1"}}}`)

	store := &fakeSettingsStore{settings: versions.Settings{UpdateChannel: "stable", HelperVersion: "1.0.19"}}

	refresher := versions.Refresher{
		CDN:          testClient(3),
		Config:       versions.Config{CurrentVersion: "4.5.1", VersionsURL: server.URL + "/coolify/versions.json", StableUpgradeScriptURL: server.URL + "/coolify/upgrade.sh"},
		VersionsPath: versionsPath,
		UpstreamPath: filepath.Join("testdata", "upstream.json"),
		Settings:     store,
	}

	snapshot, err := refresher.Refresh(context.Background())
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if snapshot == nil {
		t.Fatal("snapshot is nil")
	}
	if snapshot.Coolify.Version != "4.6.0" {
		t.Fatalf("coolify = %q, want 4.6.0", snapshot.Coolify.Version)
	}
	if snapshot.Helper == nil || snapshot.Helper.Version != "1.0.20" {
		t.Fatalf("helper = %+v, want 1.0.20", snapshot.Helper)
	}
	if len(store.stored) != 1 || store.stored[0] != "1.0.20" {
		t.Fatalf("stored helper versions = %v, want [1.0.20]", store.stored)
	}

	written, err := versions.ReadChannels(versionsPath)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if written["stable"].Coolify.Version != "4.6.0" {
		t.Fatalf("written coolify = %q, want 4.6.0", written["stable"].Coolify.Version)
	}
}

func TestRefreshKeepsANewerCachedVersion(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"stable": {"coolify": {"version": "4.5.1"}}}`))
	}))
	defer server.Close()

	versionsPath := filepath.Join(t.TempDir(), "versions.json")
	cached := `{"stable": {"coolify": {"version": "4.6.0"}}}`
	writeFile(t, versionsPath, cached)

	refresher := versions.Refresher{
		CDN:          testClient(3),
		Config:       versions.Config{CurrentVersion: "4.5.1", VersionsURL: server.URL + "/coolify/versions.json"},
		VersionsPath: versionsPath,
		UpstreamPath: filepath.Join("testdata", "upstream.json"),
		Settings:     &fakeSettingsStore{settings: versions.Settings{UpdateChannel: "stable"}},
	}

	snapshot, err := refresher.Refresh(context.Background())
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if snapshot == nil || snapshot.Coolify.Version != "4.6.0" {
		t.Fatalf("snapshot = %+v, want the cached 4.6.0", snapshot)
	}

	content, err := os.ReadFile(versionsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != cached {
		t.Fatalf("versions file changed to %q", content)
	}
}

func TestRefreshKeepsTheFileWhenTheCDNFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	versionsPath := filepath.Join(t.TempDir(), "versions.json")
	cached := `{"stable": {"coolify": {"version": "4.5.1"}}}`
	writeFile(t, versionsPath, cached)

	refresher := versions.Refresher{
		CDN:          testClient(1),
		Config:       versions.Config{CurrentVersion: "4.5.1", VersionsURL: server.URL + "/coolify/versions.json"},
		VersionsPath: versionsPath,
		UpstreamPath: filepath.Join("testdata", "upstream.json"),
		Settings:     &fakeSettingsStore{settings: versions.Settings{UpdateChannel: "stable"}},
	}

	snapshot, err := refresher.Refresh(context.Background())
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if snapshot != nil {
		t.Fatalf("snapshot = %+v, want nil on a CDN failure", snapshot)
	}

	content, err := os.ReadFile(versionsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != cached {
		t.Fatalf("versions file changed to %q", content)
	}
}
