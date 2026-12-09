package sentinel

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// ResourceScopeAbsenceTTL remembers that a server's Sentinel has no
	// `/api/resource/...` routes. Longer than the data cache: every probe on a
	// Sentinel before 1.0.2 costs one wasted exec.
	ResourceScopeAbsenceTTL = 300 * time.Second

	// scopeApp is the path segment of the per-key routes: `/api/app/{key}/traffic/...`.
	scopeApp = "app"
	// scopeResource is the path segment of the resource routes:
	// `/api/resource/{uuid}/traffic/...`.
	scopeResource = "resource"
)

var (
	// ErrInvalidKey is the PHP InvalidArgumentException for an unsafe app key.
	ErrInvalidKey = errors.New("Invalid traffic analytics app key.")
	// ErrInvalidDimension is the PHP InvalidArgumentException for an unknown
	// breakdown dimension.
	ErrInvalidDimension = errors.New("Invalid traffic analytics dimension.")
)

// allowedDimensions are the breakdown dimensions Sentinel accepts.
var allowedDimensions = []string{
	"status", "method", "country", "city", "referer", "browser", "os", "device",
	"protocol", "scheme", "tls", "cache", "bot", "agent", "ip", "useragent",
}

// Overview is the request overview of a scope.
type Overview struct {
	Requests       int64   `json:"requests"`
	BytesIn        int64   `json:"bytesIn"`
	BytesOut       int64   `json:"bytesOut"`
	S2xx           int64   `json:"s2xx"`
	S3xx           int64   `json:"s3xx"`
	S4xx           int64   `json:"s4xx"`
	S5xx           int64   `json:"s5xx"`
	LatencyP50     float64 `json:"latencyP50"`
	LatencyP95     float64 `json:"latencyP95"`
	LatencyP99     float64 `json:"latencyP99"`
	UniqueVisitors int64   `json:"uniqueVisitors"`
}

// PathRow is one path of the top paths.
type PathRow struct {
	Path     string  `json:"path"`
	Requests int64   `json:"requests"`
	BytesOut int64   `json:"bytesOut"`
	S4xx     int64   `json:"s4xx"`
	S5xx     int64   `json:"s5xx"`
	P50      float64 `json:"p50"`
	P95      float64 `json:"p95"`
	// App is the owning Sentinel key, so the UI can show each row's domain.
	App string `json:"app"`
}

// BreakdownRow is one value of a breakdown dimension.
type BreakdownRow struct {
	Value    string   `json:"value"`
	Requests int64    `json:"requests"`
	BytesOut int64    `json:"bytesOut"`
	Lat      *float64 `json:"lat,omitempty"`
	Lon      *float64 `json:"lon,omitempty"`
}

// SeriesBucket is one bucket of the status-class time series.
type SeriesBucket struct {
	Bucket         int64   `json:"bucket"`
	S2xx           int64   `json:"s2xx"`
	S3xx           int64   `json:"s3xx"`
	S4xx           int64   `json:"s4xx"`
	S5xx           int64   `json:"s5xx"`
	Requests       int64   `json:"requests"`
	BytesIn        int64   `json:"bytesIn"`
	BytesOut       int64   `json:"bytesOut"`
	UniqueVisitors int64   `json:"uniqueVisitors"`
	P95            float64 `json:"p95"`
}

// TrafficClient reads one server's Sentinel traffic API.
type TrafficClient struct {
	Target    Target
	Remote    Executor
	Transport Transport
	Cache     Store
	Now       func() time.Time
}

// NewTrafficClient returns a client that reaches the server over SSH.
func NewTrafficClient(target Target, remote Executor) *TrafficClient {
	return &TrafficClient{
		Target:    target,
		Remote:    remote,
		Transport: TrafficTransport{Remote: remote, Target: target, Cache: DefaultStore},
		Cache:     DefaultStore,
		Now:       time.Now,
	}
}

func (c *TrafficClient) cache() Store {
	if c.Cache != nil {
		return c.Cache
	}

	return DefaultStore
}

func (c *TrafficClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}

	return time.Now()
}

// RangeWindow converts a UI range key (24h/7d/30d) into ISO-8601 Zulu from/to
// bounds. The window ends at the next full minute, so every load within that
// minute reuses the cached response and the window still covers now.
func (c *TrafficClient) RangeWindow(rangeKey string) (string, string) {
	return RangeWindowAt(c.now(), rangeKey)
}

// RangeWindowAt is RangeWindow for a given clock.
func RangeWindowAt(now time.Time, rangeKey string) (string, string) {
	utc := now.UTC()
	to := utc.Truncate(time.Minute)
	if utc.Sub(to) > 0 {
		to = to.Add(time.Minute)
	}

	from := to.AddDate(0, 0, -1)
	switch rangeKey {
	case "7d":
		from = to.AddDate(0, 0, -7)
	case "30d":
		from = to.AddDate(0, 0, -30)
	}

	return from.Format("2006-01-02T15:04:05Z"), to.Format("2006-01-02T15:04:05Z")
}

// Overview fetches the overview of one app key, or of the whole server when
// appKey is nil.
func (c *TrafficClient) Overview(ctx context.Context, appKey *string, from, to string) (Overview, error) {
	if appKey != nil && !isSafeKey(*appKey) {
		return Overview{}, ErrInvalidKey
	}

	return c.fetchOverview(ctx, c.overviewURL(appKey, from, to, scopeApp))
}

// ResourceOverview fetches the exact overview of one resource: every key of the
// resource merged by Sentinel.
func (c *TrafficClient) ResourceOverview(ctx context.Context, resourceUUID, from, to string) (Overview, error) {
	if !isSafeKey(resourceUUID) {
		return Overview{}, ErrInvalidKey
	}

	return c.fetchOverview(ctx, c.overviewURL(&resourceUUID, from, to, scopeResource))
}

// Paths fetches the top paths of one app key.
func (c *TrafficClient) Paths(ctx context.Context, appKey *string, from, to string, limit int) ([]PathRow, error) {
	if appKey != nil && !isSafeKey(*appKey) {
		return nil, ErrInvalidKey
	}

	return c.fetchPaths(ctx, c.pathsURL(appKey, from, to, limit, scopeApp))
}

// ResourcePaths fetches the top paths of one resource. Each row keeps the real
// Sentinel key in its App field.
func (c *TrafficClient) ResourcePaths(ctx context.Context, resourceUUID, from, to string, limit int) ([]PathRow, error) {
	if !isSafeKey(resourceUUID) {
		return nil, ErrInvalidKey
	}

	return c.fetchPaths(ctx, c.pathsURL(&resourceUUID, from, to, limit, scopeResource))
}

// Breakdown fetches one breakdown dimension of one app key.
func (c *TrafficClient) Breakdown(ctx context.Context, appKey *string, dimension, from, to string, limit int) ([]BreakdownRow, error) {
	if appKey != nil && !isSafeKey(*appKey) {
		return nil, ErrInvalidKey
	}
	if !isAllowedDimension(dimension) {
		return nil, ErrInvalidDimension
	}

	return c.fetchBreakdown(ctx, c.breakdownURL(appKey, dimension, from, to, limit, scopeApp))
}

// ResourceBreakdown fetches one breakdown dimension of one resource.
func (c *TrafficClient) ResourceBreakdown(ctx context.Context, resourceUUID, dimension, from, to string, limit int) ([]BreakdownRow, error) {
	if !isSafeKey(resourceUUID) {
		return nil, ErrInvalidKey
	}
	if !isAllowedDimension(dimension) {
		return nil, ErrInvalidDimension
	}

	return c.fetchBreakdown(ctx, c.breakdownURL(&resourceUUID, dimension, from, to, limit, scopeResource))
}

// Series fetches the status-class time series of one app key. The series route
// takes a single range knob rather than from/to and always returns a
// fixed-length, zero-filled list.
func (c *TrafficClient) Series(ctx context.Context, appKey *string, rangeKey string) ([]SeriesBucket, error) {
	if appKey != nil && !isSafeKey(*appKey) {
		return nil, ErrInvalidKey
	}

	return c.fetchSeries(ctx, c.seriesURL(appKey, rangeKey, scopeApp))
}

// ResourceSeries fetches the status-class time series of one resource.
func (c *TrafficClient) ResourceSeries(ctx context.Context, resourceUUID, rangeKey string) ([]SeriesBucket, error) {
	if !isSafeKey(resourceUUID) {
		return nil, ErrInvalidKey
	}

	return c.fetchSeries(ctx, c.seriesURL(&resourceUUID, rangeKey, scopeResource))
}

// SupportsResourceScope is false while this server's Sentinel is known to lack
// the resource routes.
func (c *TrafficClient) SupportsResourceScope(ctx context.Context) bool {
	stored, ok, _ := c.cache().Get(ctx, c.resourceScopeAbsenceKey())

	return !(ok && stored == "1")
}

// TryResourceOverview returns the exact overview of one resource, or nil when
// Sentinel has no resource routes. A failed probe is remembered, so later calls
// return nil at once.
func (c *TrafficClient) TryResourceOverview(ctx context.Context, resourceUUID, from, to string) *Overview {
	if !isSafeKey(resourceUUID) || !c.SupportsResourceScope(ctx) {
		return nil
	}

	body, err := c.genuineOverview(ctx, c.overviewURL(&resourceUUID, from, to, scopeResource))
	if err != nil {
		c.markResourceScopeAbsent(ctx)
		return nil
	}

	overview := overviewFromBody(body)

	return &overview
}

// PrefetchResourceScope warms every resource endpoint in one exec with the
// resource dashboard bundle. It returns false, and remembers it, when Sentinel
// has no resource routes.
func (c *TrafficClient) PrefetchResourceScope(ctx context.Context, resourceUUID, from, to string, dimensions []string, rangeKey string, pathLimit, breakdownLimit int) bool {
	if !isSafeKey(resourceUUID) || !c.SupportsResourceScope(ctx) {
		return false
	}

	bundle, err := c.fetchBundle(ctx, c.dashboardURL(&resourceUUID, from, to, rangeKey, pathLimit, breakdownLimit, 0, scopeResource))
	if err != nil || bundle == nil {
		c.markResourceScopeAbsent(ctx)
		return false
	}

	c.seedFromDashboard(ctx, &resourceUUID, from, to, rangeKey, dimensions, pathLimit, breakdownLimit, bundle, scopeResource)

	return true
}

// Apps lists the Sentinel keys recorded on the server.
func (c *TrafficClient) Apps(ctx context.Context) ([]string, error) {
	body, err := c.Raw(ctx, c.appsURL())
	if err != nil {
		return nil, err
	}

	rows, ok := jsonArray(body)
	if !ok {
		return []string{}, nil
	}

	apps := make([]string, 0, len(rows))
	for _, row := range rows {
		if text, ok := row.(string); ok {
			apps = append(apps, text)
		}
	}

	return apps, nil
}

// KeyBelongsTo reports whether a Sentinel key belongs to the resource with the
// given UUID. A resource owns the bare `{uuid}` key and every `{uuid}-…` key:
// compose services, previews, and preview compose services.
func KeyBelongsTo(key, resourceUUID string) bool {
	return resourceUUID != "" && (key == resourceUUID || strings.HasPrefix(key, resourceUUID+"-"))
}

// CandidateOwnerUUIDs are the UUIDs that could own key, most specific first:
// the key itself, then every prefix that ends before a `-`.
func CandidateOwnerUUIDs(key string) []string {
	candidates := []string{key}
	position := len(key)
	for {
		found := strings.LastIndex(key[:position], "-")
		if found < 0 {
			break
		}
		if found > 0 {
			candidates = append(candidates, key[:found])
		}
		position = found
	}

	return candidates
}

// ResourceKeys are the Sentinel keys recorded on this server that belong to the
// resource. It falls back to the bare UUID when none is recorded, so per-key
// queries still run and return an empty result instead of failing.
func (c *TrafficClient) ResourceKeys(ctx context.Context, resourceUUID string) []string {
	if !isSafeKey(resourceUUID) {
		return []string{resourceUUID}
	}

	recorded, err := c.Apps(ctx)
	if err != nil {
		recorded = []string{}
	}

	keys := make([]string, 0, len(recorded))
	for _, key := range recorded {
		if isSafeKey(key) && KeyBelongsTo(key, resourceUUID) {
			keys = append(keys, key)
		}
	}
	keys = sortedStrings(uniqueStrings(keys))
	if len(keys) == 0 {
		return []string{resourceUUID}
	}

	return keys
}

// PrefetchResource resolves the resource's keys and warms every endpoint for
// each key in as few SSH round-trips as possible.
func (c *TrafficClient) PrefetchResource(ctx context.Context, resourceUUID, from, to string, dimensions []string, rangeKey string, pathLimit, breakdownLimit int) []string {
	if !isSafeKey(resourceUUID) {
		return []string{resourceUUID}
	}

	urls := []string{c.appsURL()}
	if stored, ok, _ := c.cache().Get(ctx, c.dashboardAbsenceKey()); !(ok && stored == "1") {
		urls = append(urls, c.dashboardURL(&resourceUUID, from, to, rangeKey, pathLimit, breakdownLimit, 0, scopeApp))
	}
	c.warm(ctx, urls)

	keys := c.ResourceKeys(ctx, resourceUUID)
	c.PrefetchKeys(ctx, keys, from, to, dimensions, rangeKey, pathLimit, breakdownLimit)

	return keys
}

// PrefetchKeys warms every endpoint for several app keys. Several keys batch
// their dashboard bundles into one exec instead of one round-trip per key.
func (c *TrafficClient) PrefetchKeys(ctx context.Context, appKeys []string, from, to string, dimensions []string, rangeKey string, pathLimit, breakdownLimit int) {
	appKeys = uniqueStrings(appKeys)
	if len(appKeys) == 0 {
		return
	}
	for _, appKey := range appKeys {
		if !isSafeKey(appKey) {
			return
		}
	}

	if _, batchable := c.transport().(BatchTransport); len(appKeys) == 1 || !batchable {
		for _, appKey := range appKeys {
			c.prefetchServerWide(ctx, &appKey, from, to, dimensions, rangeKey, pathLimit, breakdownLimit, 200)
		}
		return
	}

	if stored, ok, _ := c.cache().Get(ctx, c.dashboardAbsenceKey()); ok && stored == "1" {
		return
	}

	urls := make([]string, 0, len(appKeys))
	for _, appKey := range appKeys {
		urls = append(urls, c.dashboardURL(&appKey, from, to, rangeKey, pathLimit, breakdownLimit, 0, scopeApp))
	}
	c.warm(ctx, urls)

	if _, cached, _ := c.cache().Get(ctx, c.CacheKey(urls[0])); !cached {
		// No traffic routes or unreachable: remember it like fetchDashboard does.
		_ = c.cache().Put(ctx, c.dashboardAbsenceKey(), "1", responseTTL)
		return
	}

	for _, appKey := range appKeys {
		c.prefetchServerWide(ctx, &appKey, from, to, dimensions, rangeKey, pathLimit, breakdownLimit, 200)
	}
}

// Attribution reads the server's attribution (the Coolify instance that
// collected the traffic).
func (c *TrafficClient) Attribution(ctx context.Context) (*string, error) {
	body, err := c.Raw(ctx, c.attributionURL())
	if err != nil {
		return nil, err
	}

	payload, ok := jsonObject(body)
	if !ok {
		return nil, nil
	}
	if text, ok := payload["attribution"].(string); ok {
		return &text, nil
	}

	return nil, nil
}

// PrefetchServerWide warms the 60-second response cache for every endpoint the
// dashboard reads with one call to Sentinel's aggregate `/traffic/dashboard`.
// It returns the leaderboard's app UUIDs for the server-wide view.
func (c *TrafficClient) PrefetchServerWide(ctx context.Context, appKey *string, from, to string, dimensions []string, rangeKey string, pathLimit, breakdownLimit, appsLimit int) []string {
	if appKey != nil && !isSafeKey(*appKey) {
		return []string{}
	}

	return c.prefetchServerWide(ctx, appKey, from, to, dimensions, rangeKey, pathLimit, breakdownLimit, appsLimit)
}

func (c *TrafficClient) prefetchServerWide(ctx context.Context, appKey *string, from, to string, dimensions []string, rangeKey string, pathLimit, breakdownLimit, appsLimit int) []string {
	bundle := c.fetchDashboard(ctx, appKey, from, to, rangeKey, pathLimit, breakdownLimit, appsLimit)
	if bundle == nil {
		return []string{}
	}

	c.seedFromDashboard(ctx, appKey, from, to, rangeKey, dimensions, pathLimit, breakdownLimit, bundle, scopeApp)

	if appKey != nil {
		return []string{}
	}

	return c.safeReportedKeys(bundleAppUUIDs(bundle))
}

// PrefetchServerWideConcurrently fetches the server-wide dashboard bundle of
// several servers at the same time, so a page waits for the slowest server
// instead of for every server in turn.
func PrefetchServerWideConcurrently(ctx context.Context, clients []*TrafficClient, from, to, rangeKey string, pathLimit, breakdownLimit, appsLimit int) {
	var wait sync.WaitGroup
	for _, client := range clients {
		if _, batchable := client.transport().(BatchTransport); !batchable {
			continue
		}

		url := client.dashboardURL(nil, from, to, rangeKey, pathLimit, breakdownLimit, appsLimit, scopeApp)
		if _, cached, _ := client.cache().Get(ctx, client.CacheKey(url)); cached {
			continue
		}
		if stored, ok, _ := client.cache().Get(ctx, client.dashboardAbsenceKey()); ok && stored == "1" {
			continue
		}

		wait.Add(1)
		go func(client *TrafficClient, url string) {
			defer wait.Done()
			client.warm(ctx, []string{url})
			if _, cached, _ := client.cache().Get(ctx, client.CacheKey(url)); !cached {
				_ = client.cache().Put(ctx, client.dashboardAbsenceKey(), "1", responseTTL)
			}
		}(client, url)
	}
	wait.Wait()
}

func (c *TrafficClient) safeReportedKeys(keys []string) []string {
	safe := make([]string, 0, len(keys))
	for _, key := range keys {
		if key != "" && isSafeKey(key) {
			safe = append(safe, key)
		}
	}

	return safe
}

// fetchDashboard fetches the aggregate dashboard bundle, or nil when the route
// is absent, the server is unreachable, or the response is not a real bundle.
func (c *TrafficClient) fetchDashboard(ctx context.Context, appKey *string, from, to string, rangeKey string, pathLimit, breakdownLimit, appsLimit int) map[string]json.RawMessage {
	if stored, ok, _ := c.cache().Get(ctx, c.dashboardAbsenceKey()); ok && stored == "1" {
		return nil
	}

	bundle, err := c.fetchBundle(ctx, c.dashboardURL(appKey, from, to, rangeKey, pathLimit, breakdownLimit, appsLimit, scopeApp))
	if err != nil || bundle == nil {
		_ = c.cache().Put(ctx, c.dashboardAbsenceKey(), "1", responseTTL)
		return nil
	}

	return bundle
}

// fetchBundle fetches one dashboard bundle, or nil when the response has no
// `overview` member.
func (c *TrafficClient) fetchBundle(ctx context.Context, url string) (map[string]json.RawMessage, error) {
	body, err := c.Raw(ctx, url)
	if err != nil {
		return nil, err
	}

	var bundle map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &bundle); err != nil {
		return nil, nil
	}
	if _, present := bundle["overview"]; !present {
		return nil, nil
	}

	return bundle, nil
}

// genuineOverview decodes an overview that sent `requests`, also for an empty
// range, so a stub `{}` does not count as support.
func (c *TrafficClient) genuineOverview(ctx context.Context, url string) (string, error) {
	body, err := c.Raw(ctx, url)
	if err != nil {
		return "", err
	}

	payload, ok := jsonObject(body)
	if !ok {
		return "", errTrafficInvalid
	}
	if _, present := payload["requests"]; !present {
		return "", errTrafficInvalid
	}

	return body, nil
}

// seedFromDashboard decomposes the aggregate bundle back into the per-endpoint
// response cache, so the per-call methods read it as a cache hit.
func (c *TrafficClient) seedFromDashboard(ctx context.Context, appKey *string, from, to, rangeKey string, dimensions []string, pathLimit, breakdownLimit int, bundle map[string]json.RawMessage, scope string) {
	put := func(url, member string) {
		_ = c.cache().Put(ctx, c.CacheKey(url), member, responseTTL)
	}

	put(c.overviewURL(appKey, from, to, scope), bundleMember(bundle, "overview"))
	put(c.pathsURL(appKey, from, to, pathLimit, scope), bundleMember(bundle, "paths"))
	put(c.seriesURL(appKey, rangeKey, scope), bundleMember(bundle, "series"))
	put(c.attributionURL(), `{"attribution":`+bundleNullable(bundle, "attribution")+`}`)

	var breakdowns map[string]json.RawMessage
	if member, ok := bundle["breakdowns"]; ok {
		_ = json.Unmarshal(member, &breakdowns)
	}
	for _, dimension := range dimensions {
		member := "[]"
		if raw, ok := breakdowns[dimension]; ok && string(raw) != "null" {
			member = string(raw)
		}
		put(c.breakdownURL(appKey, dimension, from, to, breakdownLimit, scope), member)
	}

	for app, overview := range bundleAppOverviews(bundle) {
		if isSafeKey(app) {
			put(c.overviewURL(&app, from, to, scopeApp), overview)
		}
	}
}

// bundleMember returns a bundle member as JSON, with an absent or null member
// read as an empty list, as `$bundle['overview'] ?? []` does.
func bundleMember(bundle map[string]json.RawMessage, key string) string {
	member, ok := bundle[key]
	if !ok || string(member) == "null" {
		return "[]"
	}

	return string(member)
}

// bundleNullable returns a bundle member as JSON, with an absent member read as
// null, as `$bundle['attribution'] ?? null` does.
func bundleNullable(bundle map[string]json.RawMessage, key string) string {
	member, ok := bundle[key]
	if !ok {
		return "null"
	}

	return string(member)
}

// bundleAppUUIDs are the leaderboard UUIDs of a dashboard bundle.
func bundleAppUUIDs(bundle map[string]json.RawMessage) []string {
	var apps []struct {
		UUID string `json:"uuid"`
	}
	if member, ok := bundle["apps"]; ok {
		_ = json.Unmarshal(member, &apps)
	}

	uuids := make([]string, 0, len(apps))
	for _, app := range apps {
		uuids = append(uuids, app.UUID)
	}

	return uuids
}

// bundleAppOverviews are the leaderboard entries that carry an overview, keyed
// by UUID.
func bundleAppOverviews(bundle map[string]json.RawMessage) map[string]string {
	var apps []struct {
		UUID     string          `json:"uuid"`
		Overview json.RawMessage `json:"overview"`
	}
	if member, ok := bundle["apps"]; ok {
		_ = json.Unmarshal(member, &apps)
	}

	overviews := make(map[string]string, len(apps))
	for _, app := range apps {
		if app.UUID != "" && len(app.Overview) > 0 && string(app.Overview) != "null" {
			overviews[app.UUID] = string(app.Overview)
		}
	}

	return overviews
}

func (c *TrafficClient) markResourceScopeAbsent(ctx context.Context) {
	_ = c.cache().Put(ctx, c.resourceScopeAbsenceKey(), "1", ResourceScopeAbsenceTTL)
}

func (c *TrafficClient) resourceScopeAbsenceKey() string {
	return "traffic:resource-scope-absent:" + c.Target.UUID
}

func (c *TrafficClient) dashboardAbsenceKey() string {
	return "traffic:dashboard-absent:" + c.Target.UUID
}

func (c *TrafficClient) fetchOverview(ctx context.Context, url string) (Overview, error) {
	body, err := c.Raw(ctx, url)
	if err != nil {
		return Overview{}, err
	}

	return overviewFromBody(body), nil
}

func (c *TrafficClient) fetchPaths(ctx context.Context, url string) ([]PathRow, error) {
	body, err := c.Raw(ctx, url)
	if err != nil {
		return nil, err
	}
	rows, ok := jsonArray(body)
	if !ok {
		return []PathRow{}, nil
	}

	paths := make([]PathRow, 0, len(rows))
	for _, row := range rows {
		object, ok := row.(map[string]any)
		if !ok {
			continue
		}
		paths = append(paths, PathRow{
			Path:     phpString(digValue(object, "path")),
			Requests: asInt(digValue(object, "requests")),
			BytesOut: asInt(digValue(object, "bytes_out")),
			S4xx:     asInt(digValue(object, "s4xx")),
			S5xx:     asInt(digValue(object, "s5xx")),
			P50:      asFloat(digValue(object, "p50")),
			P95:      asFloat(digValue(object, "p95")),
			App:      phpString(digValue(object, "app")),
		})
	}

	return paths, nil
}

func (c *TrafficClient) fetchBreakdown(ctx context.Context, url string) ([]BreakdownRow, error) {
	body, err := c.Raw(ctx, url)
	if err != nil {
		return nil, err
	}
	rows, ok := jsonArray(body)
	if !ok {
		return []BreakdownRow{}, nil
	}

	dimension := make([]BreakdownRow, 0, len(rows))
	for _, row := range rows {
		object, ok := row.(map[string]any)
		if !ok {
			continue
		}
		entry := BreakdownRow{
			Value:    phpString(digValue(object, "value")),
			Requests: asInt(digValue(object, "requests")),
			BytesOut: asInt(digValue(object, "bytes_out")),
		}
		if lat, latOK := number(digValue(object, "lat")); latOK {
			if lon, lonOK := number(digValue(object, "lon")); lonOK && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
				entry.Lat = &lat
				entry.Lon = &lon
			}
		}
		dimension = append(dimension, entry)
	}

	return dimension, nil
}

func (c *TrafficClient) fetchSeries(ctx context.Context, url string) ([]SeriesBucket, error) {
	body, err := c.Raw(ctx, url)
	if err != nil {
		return nil, err
	}
	rows, ok := jsonArray(body)
	if !ok {
		return []SeriesBucket{}, nil
	}

	series := make([]SeriesBucket, 0, len(rows))
	for _, row := range rows {
		object, ok := row.(map[string]any)
		if !ok {
			continue
		}
		series = append(series, SeriesBucket{
			Bucket:         asInt(digValue(object, "bucket")),
			S2xx:           asInt(digValue(object, "s2xx")),
			S3xx:           asInt(digValue(object, "s3xx")),
			S4xx:           asInt(digValue(object, "s4xx")),
			S5xx:           asInt(digValue(object, "s5xx")),
			Requests:       asInt(digValue(object, "requests")),
			BytesIn:        asInt(digValue(object, "bytes_in")),
			BytesOut:       asInt(digValue(object, "bytes_out")),
			UniqueVisitors: asInt(digValue(object, "unique_visitors")),
			P95:            asFloat(digValue(object, "p95")),
		})
	}

	return series, nil
}

func (c *TrafficClient) overviewURL(appKey *string, from, to, scope string) string {
	return c.url(c.appScopedPath(appKey, "overview", scope), [][2]string{{"from", from}, {"to", to}})
}

func (c *TrafficClient) pathsURL(appKey *string, from, to string, limit int, scope string) string {
	return c.url(c.appScopedPath(appKey, "paths", scope), [][2]string{{"from", from}, {"to", to}, {"limit", strconv.Itoa(limit)}})
}

func (c *TrafficClient) breakdownURL(appKey *string, dimension, from, to string, limit int, scope string) string {
	return c.url(c.appScopedPath(appKey, "breakdown/"+dimension, scope), [][2]string{{"from", from}, {"to", to}, {"limit", strconv.Itoa(limit)}})
}

func (c *TrafficClient) seriesURL(appKey *string, rangeKey, scope string) string {
	return c.url(c.appScopedPath(appKey, "series", scope), [][2]string{{"range", normalizedRange(rangeKey)}})
}

func (c *TrafficClient) dashboardURL(appKey *string, from, to, rangeKey string, pathLimit, breakdownLimit, appsLimit int, scope string) string {
	params := [][2]string{
		{"from", from},
		{"to", to},
		{"range", normalizedRange(rangeKey)},
		{"paths_limit", strconv.Itoa(pathLimit)},
		{"breakdown_limit", strconv.Itoa(breakdownLimit)},
	}
	if appKey == nil {
		params = append(params, [2]string{"apps_limit", strconv.Itoa(appsLimit)})

		return c.url("/traffic/dashboard", params)
	}

	return c.url(c.appScopedPath(appKey, "dashboard", scope), params)
}

func (c *TrafficClient) appsURL() string {
	return c.url("/traffic/apps", nil)
}

func (c *TrafficClient) attributionURL() string {
	return c.url("/traffic/attribution", nil)
}

func (c *TrafficClient) appScopedPath(appKey *string, suffix, scope string) string {
	if appKey == nil {
		return "/traffic/" + suffix
	}

	return "/" + scope + "/" + *appKey + "/traffic/" + suffix
}

func (c *TrafficClient) url(path string, params [][2]string) string {
	return buildURL(path, params)
}

// CacheKey is the 60-second cache key of one URL.
func (c *TrafficClient) CacheKey(url string) string {
	return "traffic:" + c.Target.UUID + ":" + md5Key(url)
}

// Raw returns the guarded body of one URL, from the cache or the transport. A
// failed fetch is not cached.
func (c *TrafficClient) Raw(ctx context.Context, url string) (string, error) {
	if url == "" {
		return "", ErrInvalidKey
	}

	key := c.CacheKey(url)
	if cached, ok, _ := c.cache().Get(ctx, key); ok {
		return cached, nil
	}

	body, err := c.transport().Fetch(ctx, url)
	if err != nil {
		return "", err
	}

	guarded, err := guardTraffic(body)
	if err != nil {
		return "", err
	}
	_ = c.cache().Put(ctx, key, guarded, responseTTL)

	return guarded, nil
}

// warm fetches several URLs in one exec and fills the response cache under the
// key Raw reads, so the per-call methods become cache hits. Warming is an
// optimization, never a correctness dependency.
func (c *TrafficClient) warm(ctx context.Context, urls []string) {
	batch, ok := c.transport().(BatchTransport)
	if !ok {
		return
	}

	misses := make([]string, 0, len(urls))
	for _, url := range urls {
		if _, cached, _ := c.cache().Get(ctx, c.CacheKey(url)); !cached {
			misses = append(misses, url)
		}
	}
	if len(misses) == 0 {
		return
	}

	responses, err := batch.FetchBatch(ctx, misses)
	if err != nil || len(responses) != len(misses) {
		return
	}

	for index, url := range misses {
		body, guardErr := guardTraffic(responses[index])
		if guardErr != nil {
			continue
		}
		_ = c.cache().Put(ctx, c.CacheKey(url), body, responseTTL)
	}
}

func (c *TrafficClient) transport() Transport {
	if c.Transport != nil {
		return c.Transport
	}

	return TrafficTransport{Remote: c.Remote, Target: c.Target, Cache: c.cache()}
}

// guardTraffic accepts a JSON object or list and surfaces an error payload's
// message.
func guardTraffic(body string) (string, error) {
	var payload any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return "", errTrafficInvalid
	}

	switch value := payload.(type) {
	case map[string]any:
		if _, present := value["error"]; present {
			return "", errorFromPayload(value)
		}
	case []any:
	default:
		return "", errTrafficInvalid
	}

	return body, nil
}

// errorFromPayload is the traffic guard's error message for an error payload.
func errorFromPayload(object map[string]any) error {
	if message, ok := object["error"]; ok {
		if text, ok := message.(string); ok {
			return errors.New(text)
		}
	}

	return errors.New("Traffic analytics request failed.")
}

// overviewFromBody reads an overview object. A body that is not an object
// yields the zero overview, as `json_decode(...) ?? []` does in PHP.
func overviewFromBody(body string) Overview {
	object, ok := jsonObject(body)
	if !ok {
		return Overview{}
	}

	return Overview{
		Requests:       asInt(digValue(object, "requests")),
		BytesIn:        asInt(digValue(object, "bytes_in")),
		BytesOut:       asInt(digValue(object, "bytes_out")),
		S2xx:           asInt(digValue(object, "status", "s2xx")),
		S3xx:           asInt(digValue(object, "status", "s3xx")),
		S4xx:           asInt(digValue(object, "status", "s4xx")),
		S5xx:           asInt(digValue(object, "status", "s5xx")),
		LatencyP50:     asFloat(digValue(object, "latency", "p50")),
		LatencyP95:     asFloat(digValue(object, "latency", "p95")),
		LatencyP99:     asFloat(digValue(object, "latency", "p99")),
		UniqueVisitors: asInt(digValue(object, "unique_visitors")),
	}
}

// normalizedRange keeps only the ranges the series and dashboard routes accept.
func normalizedRange(rangeKey string) string {
	switch rangeKey {
	case "24h", "7d", "30d":
		return rangeKey
	}

	return "24h"
}

// IsSafeKey reports whether a value may be interpolated into the remote curl
// command: a bare CUID2/UUID or hostname, with no quotes, spaces, slashes, or
// shell metacharacters.
func IsSafeKey(value string) bool {
	return isSafeKey(value)
}

func isSafeKey(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9':
		case char == '.', char == '_', char == ':', char == '-':
		default:
			return false
		}
	}

	return true
}

// IsAllowedDimension reports whether a breakdown dimension is accepted.
func IsAllowedDimension(dimension string) bool {
	return isAllowedDimension(dimension)
}

func isAllowedDimension(dimension string) bool {
	for _, allowed := range allowedDimensions {
		if allowed == dimension {
			return true
		}
	}

	return false
}
