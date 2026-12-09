package jobs

// J-04: PullTemplatesFromCDN and CheckHelperImageJob. The first stores the
// one-click service template bundle on disk and in the shared cache; the second
// follows the helper version of the local versions copy.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/queue"

	"app/internal/versions"
	"app/models"
)

// j04BundleCacheTTL stands in for Cache::forever: a year is longer than any
// deployment keeps a cache entry.
const j04BundleCacheTTL = 365 * 24 * time.Hour

var (
	j04StableVersionPattern  = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	j04PreviewVersionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+-(beta|rc)\.\d+$`)
	j04NightlyVersionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+-(alpha\.\d+|(alpha|beta|rc)\.\d+\.\d{8}\.\d+)$`)
)

// PullTemplatesFromCDN downloads the one-click service template bundle and
// stores it so the UI and the compose parser read one copy.
type PullTemplatesFromCDN struct {
	// URL overrides service_templates_cdn_url(): a dev instance has none and
	// keeps the bundle it has.
	URL string `json:"url"`
	// Dev is isDev(); a dev instance never pulls the catalogue.
	Dev bool `json:"dev"`
	// Version is constants.coolify.version, which picks the channel path.
	Version string `json:"version"`
	// Path is the local bundle. Empty is base_path('templates/<file>').
	Path string `json:"path"`
	// CacheKey is constants.services.cache_key.
	CacheKey string `json:"cache_key"`
	// Client is the HTTP client. Nil gets a 60 s client.
	Client *http.Client `json:"-"`
	// Now stamps the cache entry. Nil uses time.Now.
	Now func() time.Time `json:"-"`
}

func (PullTemplatesFromCDN) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 2 * time.Minute}
}

func (j PullTemplatesFromCDN) Handle(ctx context.Context) error {
	version := j.Version
	if version == "" {
		version = j04CoolifyVersion()
	}
	url := j.URL
	if url == "" {
		url = j04ServiceTemplatesCDNURL(j.Dev, version, j04ServiceTemplatesURL())
	}
	if url == "" {
		return nil
	}

	response, err := j04HTTPGet(ctx, j.Client, url, 60*time.Second, 3)
	if err != nil {
		slog.ErrorContext(ctx, "PullTemplatesFromCDN exception", "error", err, "url", url)

		return nil
	}

	limit := len(response.body)
	if limit > 500 {
		limit = 500
	}
	if response.status >= 300 {
		slog.ErrorContext(ctx, "PullTemplatesFromCDN failed", "status", response.status, "body", string(response.body[:limit]))

		return nil
	}

	now := time.Now()
	if j.Now != nil {
		now = j.Now()
	}

	path := j.Path
	if path == "" {
		path = j04BasePath(ctx) + "/templates/" + j04Env("SERVICE_TEMPLATES_FILE", "service-templates-latest.json")
	}
	cacheKey := j.CacheKey
	if cacheKey == "" {
		cacheKey = j04Env("SERVICE_TEMPLATES_CACHE_KEY", "coolify:service-templates-bundle")
	}

	if ok, storeErr := j04StoreServiceTemplatesBundle(ctx, path, cacheKey+":"+url, response.body, now); storeErr != nil || !ok {
		if storeErr != nil {
			slog.ErrorContext(ctx, "PullTemplatesFromCDN could not store the bundle", "error", storeErr)
		} else {
			slog.ErrorContext(ctx, "PullTemplatesFromCDN received an invalid bundle", "body", string(response.body[:limit]))
		}
	}

	return nil
}

// j04ServiceTemplatesCDNURL is service_templates_cdn_url(): a released version
// uses the stable catalogue, a preview or nightly build uses its own channel.
func j04ServiceTemplatesCDNURL(dev bool, version, official string) string {
	switch {
	case dev:
		return ""
	case j04StableVersionPattern.MatchString(version):
		return official
	case j04PreviewVersionPattern.MatchString(version):
		return j04URLDir(official) + "/preview/" + j04URLBase(official)
	case j04NightlyVersionPattern.MatchString(version):
		return j04URLDir(official) + "/nightly/" + j04URLBase(official)
	default:
		return ""
	}
}

// j04URLDir and j04URLBase split a URL path the way PHP's dirname() and
// basename() do. path.Dir would keep the scheme separator of "https://cdn".
func j04URLDir(raw string) string {
	scheme := ""
	if index := strings.Index(raw, "://"); index >= 0 {
		scheme = raw[:index+3]
		raw = raw[index+3:]
	}
	index := strings.LastIndex(raw, "/")
	if index < 0 {
		return scheme + "."
	}

	return scheme + raw[:index]
}

func j04URLBase(raw string) string {
	index := strings.LastIndex(raw, "/")
	if index < 0 {
		return raw
	}

	return raw[index+1:]
}

// j04ValidServiceTemplatesBundle reports whether the body is a non-empty JSON
// object. A 200 response can still be an empty body or an error page.
func j04ValidServiceTemplatesBundle(body []byte) bool {
	var bundle map[string]json.RawMessage
	if err := json.Unmarshal(body, &bundle); err != nil {
		return false
	}

	return len(bundle) > 0
}

// j04StoreServiceTemplatesBundle writes the bundle to disk and to the shared
// cache, so every HTTP node reads the same copy. The file is written even when
// the cache write fails, as the PHP helper does.
func j04StoreServiceTemplatesBundle(ctx context.Context, path, cacheKey string, body []byte, fetchedAt time.Time) (bool, error) {
	if !j04ValidServiceTemplatesBundle(body) {
		return false, nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, fmt.Errorf("create the template directory: %w", err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		// The cache still gets the bundle, but the job reports the failed write.
		_ = cache.Put(ctx, cacheKey, j04BundleCacheEntry(body, fetchedAt), j04BundleCacheTTL)

		return false, fmt.Errorf("write the template bundle %s: %w", path, err)
	}

	if err := cache.Put(ctx, cacheKey, j04BundleCacheEntry(body, fetchedAt), j04BundleCacheTTL); err != nil {
		return true, fmt.Errorf("cache the template bundle: %w", err)
	}

	return true, nil
}

// j04ISO8601String is Carbon::toIso8601String(): seconds, with the offset.
func j04ISO8601String(value time.Time) string {
	return value.Format("2006-01-02T15:04:05-07:00")
}

func j04BundleCacheEntry(body []byte, fetchedAt time.Time) map[string]any {
	return map[string]any{
		"fetched_at": j04ISO8601String(fetchedAt),
		"json":       string(body),
	}
}

// CheckHelperImage follows the helper version of the local versions copy. It
// is App\Jobs\CheckHelperImageJob: CheckForUpdates refreshes the copy hourly.
type CheckHelperImage struct {
	// VersionsPath is storage_path('app/versions.json'). Empty reads it from the
	// application.
	VersionsPath string `json:"versions_path"`
	// UpstreamPath is base_path('upstream.json').
	UpstreamPath string `json:"upstream_path"`
	// CurrentVersion is constants.coolify.version.
	CurrentVersion string `json:"current_version"`
}

func (CheckHelperImage) JobOptions() queue.Options {
	return queue.Options{Queue: "go-default", Tries: 1, Timeout: 60 * time.Second}
}

func (j CheckHelperImage) Handle(ctx context.Context) error {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		return fmt.Errorf("load the instance settings: %w", err)
	}

	versionsPath := j.VersionsPath
	if versionsPath == "" {
		versionsPath = j04VersionsPath(ctx)
	}
	upstreamPath := j.UpstreamPath
	if upstreamPath == "" {
		upstreamPath = j04UpstreamPath(ctx)
	}

	upstream, err := versions.ReadUpstream(upstreamPath)
	if err != nil {
		return err
	}

	config := j04VersionsConfig(ctx)
	if j.CurrentVersion != "" {
		config.CurrentVersion = j.CurrentVersion
	}
	snapshot, err := config.Load(versionsPath, j04SettingsOf(settings), upstream)
	if err != nil {
		return err
	}

	version, ok := versions.HelperUpgrade(snapshot, settings.HelperVersion)
	if !ok {
		return nil
	}

	return settings.Update(ctx, db.Values{"helper_version": version})
}
