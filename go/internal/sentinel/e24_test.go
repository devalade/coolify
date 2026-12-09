package sentinel_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/sentinel"
)

// e24Fixtures is testdata/fixtures.json, recorded from the PHP services by
// testdata/gen_fixtures.php.
type e24Fixtures struct {
	Now   string `json:"now"`
	From  string `json:"from"`
	To    string `json:"to"`
	Fleet struct {
		Rows      []sentinel.FleetRow `json:"rows"`
		KPIs      map[string]any      `json:"kpis"`
		SumSeries []struct {
			Mode   string         `json:"mode"`
			Series [][][2]float64 `json:"series"`
			Want   [][2]float64   `json:"want"`
		} `json:"sum_series"`
		Rank []struct {
			Metric     string           `json:"metric"`
			Limit      int              `json:"limit"`
			Containers []map[string]any `json:"containers"`
			Want       []map[string]any `json:"want"`
		} `json:"rank"`
	} `json:"fleet"`
	Metrics struct {
		Summary struct {
			Value map[string]any `json:"value"`
			URLs  []string       `json:"urls"`
		} `json:"summary"`
		Containers struct {
			Value []map[string]any `json:"value"`
			URLs  []string         `json:"urls"`
		} `json:"containers"`
		History map[string]struct {
			Points [][2]float64 `json:"points"`
			URLs   []string     `json:"urls"`
		} `json:"history"`
		Network7d struct {
			RX   [][2]float64 `json:"rx"`
			TX   [][2]float64 `json:"tx"`
			URLs []string     `json:"urls"`
		} `json:"network_7d"`
		Range map[string]struct {
			From     string `json:"from"`
			BucketMs int64  `json:"bucket_ms"`
		} `json:"range"`
		RootMounts []struct {
			Rows []map[string]any `json:"rows"`
			Want *string          `json:"want"`
		} `json:"root_mounts"`
	} `json:"metrics"`
	Pressure []struct {
		Percent *float64 `json:"percent"`
		Kind    string   `json:"kind"`
		Level   string   `json:"level"`
		Text    string   `json:"text"`
		Bar     string   `json:"bar"`
	} `json:"pressure"`
	Traffic struct {
		RangeWindows map[string]struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"range_windows"`
		KeyBelongs []struct {
			Key  string `json:"key"`
			UUID string `json:"uuid"`
			Want bool   `json:"want"`
		} `json:"key_belongs"`
		Candidates []struct {
			Key  string   `json:"key"`
			Want []string `json:"want"`
		} `json:"candidates"`
		Server   e24TrafficBlock          `json:"server"`
		Resource e24TrafficBlock          `json:"resource"`
		Keys     []e24ResourceKeysFixture `json:"resource_keys"`
		Agg      e24AggregateFixture      `json:"aggregator"`
		ResAgg   e24AggregateFixture      `json:"resource_aggregator"`
		Fallback e24AggregateFixture      `json:"fallback_aggregator"`
		SafeKeys []struct {
			Key  string `json:"key"`
			Want bool   `json:"want"`
		} `json:"safe_keys"`
		Dimensions []struct {
			Dimension string `json:"dimension"`
			Want      bool   `json:"want"`
		} `json:"dimensions"`
	} `json:"traffic"`
}

type e24TrafficBlock struct {
	Overview    map[string]any   `json:"overview"`
	Paths       []map[string]any `json:"paths"`
	Status      []map[string]any `json:"status"`
	City        []map[string]any `json:"city"`
	Referer     []map[string]any `json:"referer"`
	Series      []map[string]any `json:"series"`
	Attribution *string          `json:"attribution"`
	Apps        []string         `json:"apps"`
	URLs        []string         `json:"urls"`
}

type e24ResourceKeysFixture struct {
	UUID string   `json:"uuid"`
	Want []string `json:"want"`
}

type e24AggregateFixture struct {
	Dimensions  []string                    `json:"dimensions"`
	Keys        []string                    `json:"keys"`
	Overview    map[string]any              `json:"overview"`
	TopPaths    []map[string]any            `json:"top_paths"`
	Breakdowns  map[string][]map[string]any `json:"breakdowns"`
	Series      []map[string]any            `json:"series"`
	Attribution *string                     `json:"attribution"`
}

// e24Transport serves recorded Sentinel bodies by URL path and records every
// request.
type e24Transport struct {
	mu      sync.Mutex
	bodies  map[string]string
	fetches []string
	batches [][]string
}

func (t *e24Transport) Fetch(_ context.Context, requestURL string) (string, error) {
	t.mu.Lock()
	t.fetches = append(t.fetches, requestURL)
	t.mu.Unlock()

	body, ok := t.bodies[e24Path(requestURL)]
	if !ok {
		return "", errors.New("no recorded body for " + requestURL)
	}

	return body, nil
}

func (t *e24Transport) FetchBatch(_ context.Context, urls []string) ([]string, error) {
	t.mu.Lock()
	t.batches = append(t.batches, urls)
	t.mu.Unlock()

	responses := make([]string, 0, len(urls))
	for _, requestURL := range urls {
		body, ok := t.bodies[e24Path(requestURL)]
		if !ok {
			return nil, errors.New("no recorded body for " + requestURL)
		}
		responses = append(responses, body)
	}

	return responses, nil
}

func (t *e24Transport) fetchCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	return len(t.fetches)
}

func e24Path(requestURL string) string {
	parsed, err := url.Parse(requestURL)
	if err != nil {
		return ""
	}

	return parsed.Path
}

func e24LoadFixtures(t *testing.T) (e24Fixtures, map[string]string) {
	t.Helper()

	var fixtures e24Fixtures
	raw, err := os.ReadFile(filepath.Join("testdata", "fixtures.json"))
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatalf("decode fixtures: %v", err)
	}

	return fixtures, e24Bodies(t)
}

func e24Bodies(t *testing.T) map[string]string {
	t.Helper()

	files := map[string]string{
		"/api/summary":                                     "metrics_summary",
		"/api/containers/current":                          "metrics_containers",
		"/api/cpu/history":                                 "metrics_cpu_history",
		"/api/memory/history":                              "metrics_memory_history",
		"/api/disk/history":                                "metrics_disk_history",
		"/api/load/history":                                "metrics_load_history",
		"/api/network/history":                             "metrics_network_history",
		"/api/traffic/overview":                            "traffic_overview",
		"/api/traffic/paths":                               "traffic_paths",
		"/api/traffic/series":                              "traffic_series",
		"/api/traffic/attribution":                         "traffic_attribution",
		"/api/traffic/apps":                                "traffic_apps",
		"/api/traffic/dashboard":                           "traffic_dashboard",
		"/api/traffic/breakdown/status":                    "traffic_status",
		"/api/traffic/breakdown/city":                      "traffic_city",
		"/api/traffic/breakdown/referer":                   "traffic_referer",
		"/api/traffic/breakdown/browser":                   "traffic_browser",
		"/api/resource/uuid-app/traffic/overview":          "resource_overview",
		"/api/resource/uuid-app/traffic/paths":             "resource_paths",
		"/api/resource/uuid-app/traffic/series":            "resource_series",
		"/api/resource/uuid-app/traffic/dashboard":         "resource_dashboard",
		"/api/resource/uuid-app/traffic/breakdown/status":  "resource_status",
		"/api/resource/uuid-app/traffic/breakdown/city":    "resource_city",
		"/api/resource/uuid-app/traffic/breakdown/referer": "resource_referer",
		"/api/resource/uuid-app/traffic/breakdown/browser": "resource_browser",
		"/api/app/uuid-app/traffic/overview":               "app_uuid_overview",
		"/api/app/uuid-app/traffic/paths":                  "app_uuid_paths",
		"/api/app/uuid-app/traffic/series":                 "app_uuid_series",
		"/api/app/uuid-app/traffic/dashboard":              "traffic_dashboard",
		"/api/app/uuid-app/traffic/breakdown/status":       "app_uuid_status",
		"/api/app/uuid-app/traffic/breakdown/city":         "app_uuid_city",
		"/api/app/uuid-app/traffic/breakdown/referer":      "app_uuid_referer",
		"/api/app/uuid-app/traffic/breakdown/browser":      "app_uuid_browser",
		"/api/app/uuid-shop/traffic/overview":              "app_shop_overview",
		"/api/app/uuid-shop/traffic/paths":                 "app_shop_paths",
		"/api/app/uuid-shop/traffic/series":                "app_shop_series",
		"/api/app/uuid-shop/traffic/dashboard":             "traffic_dashboard",
		"/api/app/uuid-shop/traffic/breakdown/status":      "app_shop_status",
		"/api/app/uuid-shop/traffic/breakdown/city":        "app_shop_city",
		"/api/app/uuid-shop/traffic/breakdown/referer":     "app_shop_referer",
		"/api/app/uuid-shop/traffic/breakdown/browser":     "app_shop_browser",
	}

	bodies := make(map[string]string, len(files))
	for path, name := range files {
		body, err := os.ReadFile(filepath.Join("testdata", "bodies", name+".json"))
		if err != nil {
			t.Fatalf("read body %s: %v", name, err)
		}
		bodies[path] = string(body)
	}

	return bodies
}

func e24FixedNow(t *testing.T, value string) func() time.Time {
	t.Helper()

	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse now %q: %v", value, err)
	}

	return func() time.Time { return parsed }
}

// e24AssertJSON compares got with an already-decoded PHP value. Numbers go
// through JSON so int and float fields compare the same way.
func e24AssertJSON(t *testing.T, name string, got, want any) {
	t.Helper()

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: marshal Go value: %v", name, err)
	}

	var normalized any
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		t.Fatalf("%s: decode Go value: %v", name, err)
	}
	wantEncoded, _ := json.Marshal(want)
	var wantNormalized any
	if err := json.Unmarshal(wantEncoded, &wantNormalized); err != nil {
		t.Fatalf("%s: decode PHP value: %v", name, err)
	}

	if !reflect.DeepEqual(normalized, wantNormalized) {
		t.Fatalf("%s:\n got %s\nwant %s", name, encoded, wantEncoded)
	}
}

func e24FetchURLs(transport *e24Transport) []string {
	transport.mu.Lock()
	defer transport.mu.Unlock()

	return append([]string(nil), transport.fetches...)
}

// e24SameURLs compares the URL sets of a fake transport with the PHP recording.
// The PHP fake bypasses its response cache, so it records a repeated URL once
// per call; the Go cache answers the second call without a fetch.
func e24SameURLs(t *testing.T, name string, got, want []string) {
	t.Helper()

	normalize := func(urls []string) []string {
		unique := make([]string, 0, len(urls))
		seen := map[string]bool{}
		for _, value := range urls {
			if seen[value] {
				continue
			}
			seen[value] = true
			unique = append(unique, value)
		}
		sort.Strings(unique)

		return unique
	}

	if !reflect.DeepEqual(normalize(got), normalize(want)) {
		t.Fatalf("%s urls = %v, want %v", name, got, want)
	}
}

func e24Points(points []sentinel.SeriesPoint) [][2]float64 {
	out := make([][2]float64, 0, len(points))
	for _, point := range points {
		out = append(out, [2]float64{float64(point.Time), point.Value})
	}

	return out
}

func e24MetricsClient(t *testing.T, fixtures e24Fixtures, transport sentinel.Transport) *sentinel.MetricsClient {
	t.Helper()

	return &sentinel.MetricsClient{
		Target:    sentinel.Target{UUID: "server-e24"},
		Transport: transport,
		Cache:     sentinel.NewMemoryStore(),
		Now:       e24FixedNow(t, fixtures.Now),
	}
}

func e24TrafficClient(t *testing.T, fixtures e24Fixtures, transport sentinel.Transport) *sentinel.TrafficClient {
	t.Helper()

	return &sentinel.TrafficClient{
		Target:    sentinel.Target{UUID: "server-e24"},
		Transport: transport,
		Cache:     sentinel.NewMemoryStore(),
		Now:       e24FixedNow(t, fixtures.Now),
	}
}

func TestE24MetricsMatchPHP(t *testing.T) {
	fixtures, bodies := e24LoadFixtures(t)
	ctx := context.Background()

	transport := &e24Transport{bodies: bodies}
	client := e24MetricsClient(t, fixtures, transport)

	summary := client.Summary(ctx)
	e24AssertJSON(t, "summary", summary, fixtures.Metrics.Summary.Value)
	e24SameURLs(t, "summary", e24FetchURLs(transport), fixtures.Metrics.Summary.URLs)

	transport = &e24Transport{bodies: bodies}
	client = e24MetricsClient(t, fixtures, transport)
	containers := client.ContainersCurrent(ctx)
	e24AssertJSON(t, "containers", containers, fixtures.Metrics.Containers.Value)
	e24SameURLs(t, "containers", e24FetchURLs(transport), fixtures.Metrics.Containers.URLs)

	cases := map[string]struct{ metric, rangeKey string }{
		"cpu_7d":     {"cpu", "7d"},
		"memory_24h": {"memory", "24h"},
		"disk_30d":   {"disk", "30d"},
		"load_24h":   {"load", "24h"},
	}
	for name, testCase := range cases {
		want := fixtures.Metrics.History[name]
		transport = &e24Transport{bodies: bodies}
		client = e24MetricsClient(t, fixtures, transport)
		points := client.History(ctx, testCase.metric, testCase.rangeKey)
		e24AssertJSON(t, name, e24Points(points), want.Points)
		e24SameURLs(t, name, e24FetchURLs(transport), want.URLs)
	}

	transport = &e24Transport{bodies: bodies}
	client = e24MetricsClient(t, fixtures, transport)
	network := client.NetworkHistory(ctx, "7d")
	e24AssertJSON(t, "network rx", e24Points(network.RX), fixtures.Metrics.Network7d.RX)
	e24AssertJSON(t, "network tx", e24Points(network.TX), fixtures.Metrics.Network7d.TX)
	e24SameURLs(t, "network", e24FetchURLs(transport), fixtures.Metrics.Network7d.URLs)

	for rangeKey, want := range fixtures.Metrics.Range {
		if got := client.RangeFrom(rangeKey); got != want.From {
			t.Fatalf("rangeFrom(%s) = %s, want %s", rangeKey, got, want.From)
		}
		if got := client.BucketMs(rangeKey); got != want.BucketMs {
			t.Fatalf("bucketMs(%s) = %d, want %d", rangeKey, got, want.BucketMs)
		}
	}

	for _, mount := range fixtures.Metrics.RootMounts {
		if got := sentinel.RootMountName(mount.Rows); !reflect.DeepEqual(got, mount.Want) {
			t.Fatalf("rootMountName(%v) = %v, want %v", mount.Rows, got, mount.Want)
		}
	}
}

func TestE24FleetAndPressureMatchPHP(t *testing.T) {
	fixtures, _ := e24LoadFixtures(t)

	e24AssertJSON(t, "fleet kpis", sentinel.FleetKPIs(fixtures.Fleet.Rows), fixtures.Fleet.KPIs)

	for _, testCase := range fixtures.Fleet.SumSeries {
		series := make([][]sentinel.SeriesPoint, 0, len(testCase.Series))
		for _, points := range testCase.Series {
			converted := make([]sentinel.SeriesPoint, 0, len(points))
			for _, point := range points {
				converted = append(converted, sentinel.SeriesPoint{Time: int64(point[0]), Value: point[1]})
			}
			series = append(series, converted)
		}
		e24AssertJSON(t, "sum series "+testCase.Mode, e24Points(sentinel.SumSeriesByBucket(series, testCase.Mode)), testCase.Want)
	}

	for _, testCase := range fixtures.Fleet.Rank {
		containers := make([]sentinel.ContainerUsage, 0, len(testCase.Containers))
		for _, row := range testCase.Containers {
			containers = append(containers, e24ContainerFromFixture(row))
		}
		ranked := sentinel.RankContainers(containers, testCase.Metric, testCase.Limit)
		got := make([]string, 0, len(ranked))
		for _, container := range ranked {
			got = append(got, container.ID)
		}
		want := make([]string, 0, len(testCase.Want))
		for _, row := range testCase.Want {
			want = append(want, row["id"].(string))
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("rank %s = %v, want %v", testCase.Metric, got, want)
		}
	}

	for _, testCase := range fixtures.Pressure {
		if got := sentinel.PressureFor(testCase.Percent, testCase.Kind); got != testCase.Level {
			t.Fatalf("pressure(%v, %s) = %s, want %s", testCase.Percent, testCase.Kind, got, testCase.Level)
		}
		if got := sentinel.PressureTextClass(testCase.Level); got != testCase.Text {
			t.Fatalf("text class(%s) = %s, want %s", testCase.Level, got, testCase.Text)
		}
		if got := sentinel.PressureBarClass(testCase.Level); got != testCase.Bar {
			t.Fatalf("bar class(%s) = %s, want %s", testCase.Level, got, testCase.Bar)
		}
	}
}

func e24ContainerFromFixture(row map[string]any) sentinel.ContainerUsage {
	container := sentinel.ContainerUsage{ID: row["id"].(string)}
	if value, ok := row["cpu"].(float64); ok {
		container.CPU = &value
	}
	if value, ok := row["memUsed"].(float64); ok {
		converted := int64(value)
		container.MemUsed = &converted
	}
	if value, ok := row["diskBytes"].(float64); ok {
		converted := int64(value)
		container.DiskBytes = &converted
	}
	if value, ok := row["net"].(float64); ok {
		container.Net = &value
	}

	return container
}

func TestE24TrafficClientMatchesPHP(t *testing.T) {
	fixtures, bodies := e24LoadFixtures(t)
	ctx := context.Background()
	from, to := fixtures.From, fixtures.To

	transport := &e24Transport{bodies: bodies}
	client := e24TrafficClient(t, fixtures, transport)

	overview, err := client.Overview(ctx, nil, from, to)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "traffic overview", overview, fixtures.Traffic.Server.Overview)

	paths, err := client.Paths(ctx, nil, from, to, 50)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "traffic paths", paths, fixtures.Traffic.Server.Paths)

	status, err := client.Breakdown(ctx, nil, "status", from, to, 50)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "traffic status", status, fixtures.Traffic.Server.Status)

	city, err := client.Breakdown(ctx, nil, "city", from, to, 50)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "traffic city", city, fixtures.Traffic.Server.City)

	referer, err := client.Breakdown(ctx, nil, "referer", from, to, 50)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "traffic referer", referer, fixtures.Traffic.Server.Referer)

	series, err := client.Series(ctx, nil, "24h")
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "traffic series", series, fixtures.Traffic.Server.Series)

	attribution, err := client.Attribution(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(attribution, fixtures.Traffic.Server.Attribution) {
		t.Fatalf("attribution = %v, want %v", attribution, fixtures.Traffic.Server.Attribution)
	}

	apps, err := client.Apps(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "traffic apps", apps, fixtures.Traffic.Server.Apps)

	e24SameURLs(t, "traffic", e24FetchURLs(transport), fixtures.Traffic.Server.URLs)

	transport = &e24Transport{bodies: bodies}
	client = e24TrafficClient(t, fixtures, transport)
	resourceOverview, err := client.ResourceOverview(ctx, "uuid-app", from, to)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "resource overview", resourceOverview, fixtures.Traffic.Resource.Overview)

	resourcePaths, err := client.ResourcePaths(ctx, "uuid-app", from, to, 50)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "resource paths", resourcePaths, fixtures.Traffic.Resource.Paths)

	resourceCity, err := client.ResourceBreakdown(ctx, "uuid-app", "city", from, to, 50)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "resource city", resourceCity, fixtures.Traffic.Resource.City)

	resourceSeries, err := client.ResourceSeries(ctx, "uuid-app", "24h")
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "resource series", resourceSeries, fixtures.Traffic.Resource.Series)

	for _, testCase := range fixtures.Traffic.Keys {
		if got := client.ResourceKeys(ctx, testCase.UUID); !reflect.DeepEqual(got, testCase.Want) {
			t.Fatalf("resourceKeys(%s) = %v, want %v", testCase.UUID, got, testCase.Want)
		}
	}

	for rangeKey, want := range fixtures.Traffic.RangeWindows {
		gotFrom, gotTo := client.RangeWindow(rangeKey)
		if gotFrom != want.From || gotTo != want.To {
			t.Fatalf("rangeWindow(%s) = %s/%s, want %s/%s", rangeKey, gotFrom, gotTo, want.From, want.To)
		}
	}

	for _, testCase := range fixtures.Traffic.KeyBelongs {
		if got := sentinel.KeyBelongsTo(testCase.Key, testCase.UUID); got != testCase.Want {
			t.Fatalf("keyBelongsTo(%s, %s) = %t, want %t", testCase.Key, testCase.UUID, got, testCase.Want)
		}
	}
	for _, testCase := range fixtures.Traffic.Candidates {
		if got := sentinel.CandidateOwnerUUIDs(testCase.Key); !reflect.DeepEqual(got, testCase.Want) {
			t.Fatalf("candidateOwnerUuids(%s) = %v, want %v", testCase.Key, got, testCase.Want)
		}
	}
	for _, testCase := range fixtures.Traffic.SafeKeys {
		if got := sentinel.IsSafeKey(testCase.Key); got != testCase.Want {
			t.Fatalf("isSafeKey(%q) = %t, want %t", testCase.Key, got, testCase.Want)
		}
	}
	for _, testCase := range fixtures.Traffic.Dimensions {
		if got := sentinel.IsAllowedDimension(testCase.Dimension); got != testCase.Want {
			t.Fatalf("dimension %q = %t, want %t", testCase.Dimension, got, testCase.Want)
		}
	}
}

func TestE24TrafficAggregatorMatchesPHP(t *testing.T) {
	fixtures, bodies := e24LoadFixtures(t)
	ctx := context.Background()
	from, to := fixtures.From, fixtures.To
	domainForKey := func(key string) *string {
		switch key {
		case "uuid-app":
			value := "app.example.com"
			return &value
		case "uuid-shop":
			value := "shop.example.com"
			return &value
		}

		return nil
	}

	transport := &e24Transport{bodies: bodies}
	client := e24TrafficClient(t, fixtures, transport)
	aggregator := sentinel.NewTrafficAggregator(fixtures.Traffic.Agg.Dimensions)
	for _, key := range fixtures.Traffic.Agg.Keys {
		appKey := key
		if err := aggregator.Collect(ctx, client, &appKey, from, to, "24h", domainForKey, 50); err != nil {
			t.Fatal(err)
		}
	}
	e24AssertAggregate(t, "aggregator", aggregator, fixtures.Traffic.Agg)

	transport = &e24Transport{bodies: bodies}
	client = e24TrafficClient(t, fixtures, transport)
	resourceAggregator := sentinel.NewTrafficAggregator(fixtures.Traffic.ResAgg.Dimensions)
	if err := resourceAggregator.CollectResource(ctx, client, "uuid-app", from, to, "24h", domainForKey, 50); err != nil {
		t.Fatal(err)
	}
	e24AssertAggregate(t, "resource aggregator", resourceAggregator, fixtures.Traffic.ResAgg)
}

func e24AssertAggregate(t *testing.T, name string, aggregator *sentinel.TrafficAggregator, want e24AggregateFixture) {
	t.Helper()

	e24AssertJSON(t, name+" overview", aggregator.Overview(), want.Overview)
	e24AssertJSON(t, name+" top paths", aggregator.TopPaths(50), want.TopPaths)
	e24AssertJSON(t, name+" breakdowns", aggregator.Breakdowns(50), want.Breakdowns)
	e24AssertJSON(t, name+" series", aggregator.Series(), want.Series)
	if !reflect.DeepEqual(aggregator.Attribution(), want.Attribution) {
		t.Fatalf("%s attribution = %v, want %v", name, aggregator.Attribution(), want.Attribution)
	}
	if !aggregator.HasOverview() {
		t.Fatalf("%s has no overview", name)
	}
}

func TestE24CollectResourceFallsBackToTheKeysOfAnOlderSentinel(t *testing.T) {
	fixtures, bodies := e24LoadFixtures(t)
	ctx := context.Background()
	from, to := fixtures.From, fixtures.To
	dimensions := fixtures.Traffic.ResAgg.Dimensions
	domainForKey := func(key string) *string {
		switch key {
		case "uuid-app":
			value := "app.example.com"
			return &value
		case "uuid-shop":
			value := "shop.example.com"
			return &value
		}

		return nil
	}

	// A Sentinel before 1.0.2 answers the resource dashboard with an empty
	// list. The preview key is recorded as belonging to the resource but has no
	// traffic, so it contributes zeroes.
	bodies["/api/resource/uuid-app/traffic/dashboard"] = "[]"
	for _, suffix := range []string{"overview", "paths", "series"} {
		path := "/api/app/uuid-app-preview-3/traffic/" + suffix
		if suffix == "overview" {
			bodies[path] = "{}"
		} else {
			bodies[path] = "[]"
		}
	}
	for _, dimension := range []string{"status", "city", "referer", "browser"} {
		bodies["/api/app/uuid-app-preview-3/traffic/breakdown/"+dimension] = "[]"
	}
	bodies["/api/app/uuid-app-preview-3/traffic/dashboard"] = e24Bundle(t, "{}", "[]", "[]", map[string]string{})

	// Each key's own dashboard bundle carries that key's shapes, as Sentinel's
	// per-app dashboard does.
	bodies["/api/app/uuid-app/traffic/dashboard"] = e24AppBundle(t, bodies, "uuid-app")
	bodies["/api/app/uuid-shop/traffic/dashboard"] = e24AppBundle(t, bodies, "uuid-shop")

	transport := &e24Transport{bodies: bodies}
	client := e24TrafficClient(t, fixtures, transport)
	if client.PrefetchResourceScope(ctx, "uuid-app", from, to, dimensions, "24h", 50, 50) {
		t.Fatal("an empty resource dashboard must not count as resource-scope support")
	}

	aggregator := sentinel.NewTrafficAggregator(dimensions)
	if err := aggregator.CollectResource(ctx, client, "uuid-app", from, to, "24h", domainForKey, 50); err != nil {
		t.Fatal(err)
	}
	e24AssertAggregate(t, "fallback aggregate", aggregator, fixtures.Traffic.Fallback)
}

func TestE24MetricsResponseCache(t *testing.T) {
	fixtures, bodies := e24LoadFixtures(t)
	ctx := context.Background()

	transport := &e24Transport{bodies: bodies}
	client := e24MetricsClient(t, fixtures, transport)
	if client.Summary(ctx) == nil {
		t.Fatal("first summary failed")
	}
	if client.Summary(ctx) == nil {
		t.Fatal("second summary failed")
	}
	if transport.fetchCount() != 1 {
		t.Fatalf("fetches = %d, want 1 (the second read must come from the cache)", transport.fetchCount())
	}
}

func TestE24TrafficResponseCacheAndGuards(t *testing.T) {
	fixtures, bodies := e24LoadFixtures(t)
	ctx := context.Background()
	from, to := fixtures.From, fixtures.To

	transport := &e24Transport{bodies: bodies}
	client := e24TrafficClient(t, fixtures, transport)
	for index := 0; index < 2; index++ {
		if _, err := client.Overview(ctx, nil, from, to); err != nil {
			t.Fatal(err)
		}
	}
	if transport.fetchCount() != 1 {
		t.Fatalf("fetches = %d, want 1 (the second read must come from the cache)", transport.fetchCount())
	}

	// An error payload is not cached, so it surfaces on every call.
	errorTransport := &e24Transport{bodies: map[string]string{
		"/api/traffic/overview": `{"error":"Sentinel is not ready."}`,
	}}
	errorClient := e24TrafficClient(t, fixtures, errorTransport)
	for index := 0; index < 2; index++ {
		if _, err := errorClient.Overview(ctx, nil, from, to); err == nil || !strings.Contains(err.Error(), "Sentinel is not ready.") {
			t.Fatalf("overview error = %v, want the Sentinel message", err)
		}
	}
	if errorTransport.fetchCount() != 2 {
		t.Fatalf("fetches = %d, want 2 (an error payload must not be cached)", errorTransport.fetchCount())
	}

	// A bad app key and a bad dimension are refused before any SSH call.
	if _, err := client.Overview(ctx, e24StringPointer("bad key"), from, to); !errors.Is(err, sentinel.ErrInvalidKey) {
		t.Fatalf("unsafe key error = %v, want ErrInvalidKey", err)
	}
	if _, err := client.Breakdown(ctx, nil, "nope", from, to, 50); !errors.Is(err, sentinel.ErrInvalidDimension) {
		t.Fatalf("unknown dimension error = %v, want ErrInvalidDimension", err)
	}
}

func e24StringPointer(value string) *string {
	return &value
}

// e24AppBundle builds a per-key dashboard bundle from the recorded per-endpoint
// bodies, the way Sentinel's `/api/app/{key}/traffic/dashboard` answers.
func e24AppBundle(t *testing.T, bodies map[string]string, keyName string) string {
	t.Helper()

	prefix := "/api/app/" + keyName + "/traffic/"
	read := func(suffix string) string {
		body, ok := bodies[prefix+suffix]
		if !ok {
			t.Fatalf("no recorded body for %s%s", prefix, suffix)
		}

		return body
	}

	breakdowns := map[string]string{}
	for _, dimension := range []string{"status", "city", "referer", "browser"} {
		breakdowns[dimension] = read("breakdown/" + dimension)
	}

	return e24Bundle(t, read("overview"), read("paths"), read("series"), breakdowns)
}

func e24Bundle(t *testing.T, overview, paths, series string, breakdowns map[string]string) string {
	t.Helper()

	bundle := map[string]any{
		"overview":    json.RawMessage(overview),
		"paths":       json.RawMessage(paths),
		"series":      json.RawMessage(series),
		"attribution": "https://coolify.example.com",
	}
	rawBreakdowns := map[string]json.RawMessage{}
	for dimension, body := range breakdowns {
		rawBreakdowns[dimension] = json.RawMessage(body)
	}
	bundle["breakdowns"] = rawBreakdowns

	encoded, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("encode bundle: %v", err)
	}

	return string(encoded)
}

func TestE24PrefetchServerWideSeedsTheResponseCache(t *testing.T) {
	fixtures, bodies := e24LoadFixtures(t)
	ctx := context.Background()
	from, to := fixtures.From, fixtures.To
	dimensions := fixtures.Traffic.Agg.Dimensions

	transport := &e24Transport{bodies: bodies}
	client := e24TrafficClient(t, fixtures, transport)

	keys := client.PrefetchServerWide(ctx, nil, from, to, dimensions, "24h", 50, 50, 200)
	if !reflect.DeepEqual(keys, []string{"uuid-app", "uuid-shop"}) {
		t.Fatalf("leaderboard keys = %v, want the two safe keys", keys)
	}
	fetchesAfterPrefetch := transport.fetchCount()

	overview, err := client.Overview(ctx, nil, from, to)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "seeded overview", overview, fixtures.Traffic.Server.Overview)
	if transport.fetchCount() != fetchesAfterPrefetch {
		t.Fatalf("overview fetched again after the dashboard bundle warmed the cache")
	}

	paths, err := client.Paths(ctx, nil, from, to, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 3 || paths[0].Path != "/" || paths[0].Requests != 500 {
		t.Fatalf("seeded paths = %+v, want the dashboard bundle's three rows", paths)
	}

	city, err := client.Breakdown(ctx, nil, "city", from, to, 50)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "seeded city", city, fixtures.Traffic.Server.City)

	series, err := client.Series(ctx, nil, "24h")
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "seeded series", series, fixtures.Traffic.Server.Series)

	leaderboardOverview, err := client.Overview(ctx, e24StringPointer("uuid-app"), from, to)
	if err != nil {
		t.Fatal(err)
	}
	e24AssertJSON(t, "seeded leaderboard overview", leaderboardOverview, map[string]any{
		"requests": 700, "bytesIn": 300000, "bytesOut": 500000,
		"s2xx": 650, "s3xx": 20, "s4xx": 25, "s5xx": 5,
		"latencyP50": 10, "latencyP95": 80, "latencyP99": 120, "uniqueVisitors": 200,
	})

	if transport.fetchCount() != fetchesAfterPrefetch {
		t.Fatalf("a seeded endpoint fetched again after the dashboard bundle warmed the cache")
	}

	attribution, err := client.Attribution(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if attribution == nil || *attribution != "https://coolify.example.com" {
		t.Fatalf("attribution = %v, want the seeded value", attribution)
	}

	// The resource dashboard bundle seeds the resource endpoints the same way.
	resourceTransport := &e24Transport{bodies: bodies}
	resourceClient := e24TrafficClient(t, fixtures, resourceTransport)
	if !resourceClient.PrefetchResourceScope(ctx, "uuid-app", from, to, dimensions, "24h", 50, 50) {
		t.Fatal("resource scope not detected")
	}
	resourceFetches := resourceTransport.fetchCount()
	if _, err := resourceClient.ResourceOverview(ctx, "uuid-app", from, to); err != nil {
		t.Fatal(err)
	}
	if resourceTransport.fetchCount() != resourceFetches {
		t.Fatal("resource overview fetched again after the resource bundle warmed the cache")
	}
}

func TestE24DashboardAbsenceIsRemembered(t *testing.T) {
	fixtures, _ := e24LoadFixtures(t)
	ctx := context.Background()
	from, to := fixtures.From, fixtures.To

	transport := &e24Transport{bodies: map[string]string{"/api/traffic/dashboard": "[]"}}
	client := e24TrafficClient(t, fixtures, transport)

	if keys := client.PrefetchServerWide(ctx, nil, from, to, nil, "24h", 50, 50, 200); len(keys) != 0 {
		t.Fatalf("keys = %v, want none", keys)
	}
	if transport.fetchCount() != 1 {
		t.Fatalf("fetches = %d, want 1", transport.fetchCount())
	}
	if keys := client.PrefetchServerWide(ctx, nil, from, to, nil, "24h", 50, 50, 200); len(keys) != 0 {
		t.Fatalf("keys = %v, want none", keys)
	}
	if transport.fetchCount() != 1 {
		t.Fatal("the absent dashboard route must not be probed again inside the window")
	}
}

func TestE24MetricsPrefetchConcurrently(t *testing.T) {
	fixtures, bodies := e24LoadFixtures(t)
	ctx := context.Background()

	transportA := &e24Transport{bodies: bodies}
	transportB := &e24Transport{bodies: bodies}
	clientA := e24MetricsClient(t, fixtures, transportA)
	clientB := e24MetricsClient(t, fixtures, transportB)
	clientB.Target.UUID = "server-e24-b"

	sentinel.PrefetchConcurrently(ctx, []*sentinel.MetricsClient{clientA, clientB}, "24h")

	if len(transportA.batches) != 1 || len(transportB.batches) != 1 {
		t.Fatalf("batches = %d/%d, want 1 each", len(transportA.batches), len(transportB.batches))
	}
	if len(transportA.batches[0]) != 7 {
		t.Fatalf("batch urls = %d, want 7", len(transportA.batches[0]))
	}
	if summary := clientA.Summary(ctx); summary == nil {
		t.Fatal("summary from the prefetch failed")
	}
	if transportA.fetchCount() != 0 {
		t.Fatal("a prefetched summary must not fetch again")
	}
}

// e24Executor answers remote calls from a table.
type e24Executor struct {
	calls       int
	lastCommand string
	output      string
	err         error
}

func (e *e24Executor) Execute(_ context.Context, commands []string, _ sentinel.ExecOptions) (string, error) {
	e.calls++
	e.lastCommand = strings.Join(commands, "\n")

	return e.output, e.err
}

func TestE24FetchOverSSHRemembersAnUnavailableServer(t *testing.T) {
	ctx := context.Background()
	cache := sentinel.NewMemoryStore()
	executor := &e24Executor{err: errors.New("ssh: connect: Connection refused")}
	client := &sentinel.MetricsClient{
		Target: sentinel.Target{ID: 7},
		Remote: executor,
		Cache:  cache,
		Now:    time.Now,
	}

	if response := client.FetchOverSSH(ctx, []string{"docker stats"}, "stats"); response != nil {
		t.Fatalf("response = %v, want nil", response)
	}
	if response := client.FetchOverSSH(ctx, []string{"docker stats"}, "stats"); response != nil {
		t.Fatalf("response = %v, want nil", response)
	}
	if executor.calls != 1 {
		t.Fatalf("calls = %d, want 1 (the second read is inside the unavailable window)", executor.calls)
	}
}

func TestE24RemoteCommandKeepsTheTokenOnStdin(t *testing.T) {
	ctx := context.Background()
	executor := &e24Executor{output: `{"cpu":{"percent":1}}`}
	transport := sentinel.MetricsTransport{
		Remote: executor,
		Target: sentinel.Target{ID: 7, UUID: "server-e24", Token: "token-abc"},
		Cache:  sentinel.NewMemoryStore(),
	}

	if _, err := transport.Fetch(ctx, "http://localhost:8888/api/summary"); err != nil {
		t.Fatal(err)
	}
	if executor.calls != 1 {
		t.Fatalf("calls = %d, want 1", executor.calls)
	}
	if executor.lastCommand == "" {
		t.Fatal("no command recorded")
	}
	if strings.Contains(executor.lastCommand, "Bearer token-abc\"") {
		t.Fatal("the token must not be a curl argument")
	}
	if !strings.Contains(executor.lastCommand, "Authorization: Bearer token-abc") {
		t.Fatalf("command = %q, want the token on stdin", executor.lastCommand)
	}
}
