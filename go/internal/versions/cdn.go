package versions

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Latest is one fetch of versions.json: every channel and the block of the
// newest channel this instance takes.
type Latest struct {
	Channels         map[string]Channel
	Channel          string
	Versions         Channel
	UpgradeScriptURL string
}

// CDNClient fetches versions.json from the Coolify CDN. It retries transient
// failures only and never fails on an error response.
type CDNClient struct {
	Client *http.Client
	Tries  int
	// Jitter returns a random number between 0 and max. Tests inject a fixed one.
	Jitter func(max int) int
	// Delay returns the wait before a retry. Tests set it to zero.
	Delay func(attempt, retryAfterSeconds int) time.Duration
}

// NewCDNClient builds a client with the CDN timeouts of the PHP helper.
func NewCDNClient() *CDNClient {
	transport := &http.Transport{
		DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
	}

	return &CDNClient{
		Client: &http.Client{Timeout: 10 * time.Second, Transport: transport},
		Tries:  3,
	}
}

// FetchLatest downloads versions.json and selects the block of the newest
// channel this instance takes. It returns nil when the CDN fails or answers
// with something that is not a channel map.
func (c *CDNClient) FetchLatest(ctx context.Context, config Config, settings Settings) (*Latest, error) {
	tries := c.Tries
	if tries <= 0 {
		tries = 3
	}

	for attempt := 1; attempt <= tries; attempt++ {
		channels, retryable, retryAfter, err := c.get(ctx, config.VersionsURL)
		if err != nil {
			if attempt == tries {
				return nil, err
			}
			if err := wait(ctx, c.delay()(attempt, 0)); err != nil {
				return nil, err
			}
			continue
		}
		if retryable {
			if attempt == tries {
				return nil, nil
			}
			if err := wait(ctx, c.delay()(attempt, retryAfter)); err != nil {
				return nil, err
			}
			continue
		}
		if channels == nil {
			return nil, nil
		}

		channel := NewestChannel(channels, config.CurrentVersion, settings)
		versions, ok := channels[channel]
		if !ok {
			return nil, fmt.Errorf("channel %q is missing from versions.json", channel)
		}

		return &Latest{
			Channels:         channels,
			Channel:          channel,
			Versions:         versions,
			UpgradeScriptURL: UpgradeScriptURL(config.VersionsURL, channel, config.StableUpgradeScriptURL),
		}, nil
	}

	return nil, nil
}

func (c *CDNClient) get(ctx context.Context, url string) (map[string]Channel, bool, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, 0, fmt.Errorf("build CDN request: %w", err)
	}

	response, err := c.client().Do(request)
	if err != nil {
		return nil, true, 0, fmt.Errorf("fetch %s: %w", url, err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return nil, true, 0, fmt.Errorf("read %s: %w", url, err)
	}

	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		retryAfter, _ := strconv.Atoi(response.Header.Get("Retry-After"))
		return nil, true, retryAfter, nil
	}
	if response.StatusCode >= 400 {
		return nil, false, 0, nil
	}

	channels, err := DecodeChannels(body)
	if err != nil {
		return nil, false, 0, nil
	}

	return channels, false, 0, nil
}

func (c *CDNClient) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}

	return http.DefaultClient
}

func (c *CDNClient) jitter() func(max int) int {
	if c.Jitter != nil {
		return c.Jitter
	}

	return func(max int) int {
		if max <= 0 {
			return 0
		}
		return rand.IntN(max + 1)
	}
}

func (c *CDNClient) delay() func(attempt, retryAfterSeconds int) time.Duration {
	if c.Delay != nil {
		return c.Delay
	}

	return func(attempt, retryAfterSeconds int) time.Duration {
		return RetryDelay(attempt, retryAfterSeconds, c.jitter())
	}
}

// RetryDelay is the wait before a retry: as long as Retry-After says, or
// 2^attempt seconds, plus a random part of the same length so instances that
// failed in the same burst do not retry in the same second.
func RetryDelay(attempt, retryAfterSeconds int, jitter func(max int) int) time.Duration {
	seconds := 1 << attempt
	if retryAfterSeconds > 0 {
		seconds = min(retryAfterSeconds, 60)
	}

	extra := 0
	if jitter != nil {
		extra = jitter(seconds)
	}

	return time.Duration(seconds+extra) * time.Second
}

func wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// SettingsStore reads the instance settings a refresh needs and stores the
// helper version it finds.
type SettingsStore interface {
	Settings(ctx context.Context) (Settings, error)
	SetHelperVersion(ctx context.Context, version string) error
}

// Refresher downloads versions.json, stores it as the local copy and resolves
// the snapshot. The copy stays when the CDN serves an older Coolify version
// than the copy has, or when the CDN fails.
type Refresher struct {
	CDN          *CDNClient
	Config       Config
	VersionsPath string
	UpstreamPath string
	Settings     SettingsStore
}

// Refresh fetches and stores versions.json. It returns nil when the CDN fetch
// failed and the local copy must stay authoritative.
func (r Refresher) Refresh(ctx context.Context) (*Snapshot, error) {
	settings, err := r.Settings.Settings(ctx)
	if err != nil {
		return nil, fmt.Errorf("load instance settings: %w", err)
	}

	upstream, err := ReadUpstream(r.UpstreamPath)
	if err != nil {
		return nil, err
	}

	client := r.CDN
	if client == nil {
		client = NewCDNClient()
	}

	latest, err := client.FetchLatest(ctx, r.Config, settings)
	if err != nil {
		return nil, err
	}
	if latest == nil {
		return nil, nil
	}

	existing, err := ReadChannels(r.VersionsPath)
	if err != nil {
		return nil, err
	}

	if len(existing) > 0 {
		cachedVersion := existing[NewestChannel(existing, r.Config.CurrentVersion, settings)].Coolify.Version
		if cachedVersion != "" && Higher(cachedVersion, latest.Versions.Coolify.Version) {
			snapshot := r.Config.Resolve(existing, settings, upstream)
			return &snapshot, nil
		}
	}

	if err := writeChannels(r.VersionsPath, latest.Channels); err != nil {
		return nil, err
	}

	snapshot := r.Config.Resolve(latest.Channels, settings, upstream)
	if version, ok := HelperUpgrade(snapshot, settings.HelperVersion); ok {
		if err := r.Settings.SetHelperVersion(ctx, version); err != nil {
			return nil, fmt.Errorf("store helper version %s: %w", version, err)
		}
	}

	return &snapshot, nil
}

func writeChannels(path string, channels map[string]Channel) error {
	content, err := json.MarshalIndent(channels, "", "    ")
	if err != nil {
		return fmt.Errorf("encode versions: %w", err)
	}

	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create versions directory %s: %w", directory, err)
	}

	temporary, err := os.CreateTemp(directory, ".versions-*.json")
	if err != nil {
		return fmt.Errorf("create temporary versions file: %w", err)
	}
	temporaryPath := temporary.Name()

	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
		return fmt.Errorf("write temporary versions file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		_ = os.Remove(temporaryPath)
		return fmt.Errorf("close temporary versions file: %w", err)
	}
	if err := os.Chmod(temporaryPath, 0o644); err != nil {
		_ = os.Remove(temporaryPath)
		return fmt.Errorf("set versions file mode: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		_ = os.Remove(temporaryPath)
		return fmt.Errorf("replace versions file %s: %w", path, err)
	}

	return nil
}
