package sentinel

import (
	"context"
	"net/url"
	"sort"
	"strings"
)

// MergedOverview is the summed overview of several sources, with the two
// values that are only exact for one source.
type MergedOverview struct {
	Overview           Overview `json:"overview"`
	LatencyApproximate bool     `json:"latencyApproximate"`
	UniquesApproximate bool     `json:"uniquesApproximate"`
}

// TrafficAggregator merges Sentinel traffic data from several sources (servers,
// or the several app keys of one resource) into one view. Counters are summed;
// latency takes the worst value and uniques are summed, so both are flagged
// approximate once more than one source is merged.
type TrafficAggregator struct {
	dimensions     []string
	overviews      []Overview
	paths          map[string]*aggregatedPath
	pathOrder      []string
	breakdowns     map[string]map[string]*aggregatedBreakdown
	breakdownOrder map[string][]string
	series         map[int64]*SeriesBucket
	attribution    *string
}

type aggregatedPath struct {
	Path     string
	Domain   *string
	Requests int64
	BytesOut int64
	S4xx     int64
	S5xx     int64
	P95      float64
}

type aggregatedBreakdown struct {
	Value    string
	Requests int64
	BytesOut int64
	Lat      *float64
	Lon      *float64
}

// Path is one merged top path, with the domain of its Sentinel key.
type Path struct {
	Path     string  `json:"path"`
	Domain   *string `json:"domain"`
	Requests int64   `json:"requests"`
	BytesOut int64   `json:"bytesOut"`
	S4xx     int64   `json:"s4xx"`
	S5xx     int64   `json:"s5xx"`
	P95      float64 `json:"p95"`
}

// AggregatedBreakdown is one merged breakdown value. City rows carry
// coordinates from the first source that has them.
type AggregatedBreakdown struct {
	Value    string   `json:"value"`
	Requests int64    `json:"requests"`
	BytesOut int64    `json:"bytesOut"`
	Lat      *float64 `json:"lat,omitempty"`
	Lon      *float64 `json:"lon,omitempty"`
}

// NewTrafficAggregator returns an aggregator for the given breakdown
// dimensions.
func NewTrafficAggregator(dimensions []string) *TrafficAggregator {
	breakdowns := make(map[string]map[string]*aggregatedBreakdown, len(dimensions))
	for _, dimension := range dimensions {
		breakdowns[dimension] = map[string]*aggregatedBreakdown{}
	}

	return &TrafficAggregator{
		dimensions:     dimensions,
		paths:          map[string]*aggregatedPath{},
		breakdowns:     breakdowns,
		breakdownOrder: map[string][]string{},
		series:         map[int64]*SeriesBucket{},
	}
}

// SumOverviews sums several overviews. Latency takes the worst value and
// uniques are summed, so both are approximate once more than one source is
// merged.
func SumOverviews(overviews []Overview) MergedOverview {
	merged := Overview{}
	for _, overview := range overviews {
		merged.Requests += overview.Requests
		merged.BytesIn += overview.BytesIn
		merged.BytesOut += overview.BytesOut
		merged.S2xx += overview.S2xx
		merged.S3xx += overview.S3xx
		merged.S4xx += overview.S4xx
		merged.S5xx += overview.S5xx
		merged.UniqueVisitors += overview.UniqueVisitors
		if overview.LatencyP50 > merged.LatencyP50 {
			merged.LatencyP50 = overview.LatencyP50
		}
		if overview.LatencyP95 > merged.LatencyP95 {
			merged.LatencyP95 = overview.LatencyP95
		}
		if overview.LatencyP99 > merged.LatencyP99 {
			merged.LatencyP99 = overview.LatencyP99
		}
	}

	multi := len(overviews) > 1

	return MergedOverview{Overview: merged, LatencyApproximate: multi, UniquesApproximate: multi}
}

// Collect fetches every shape for one app key (or the whole server when
// appKey is nil) and merges it in.
func (a *TrafficAggregator) Collect(ctx context.Context, client *TrafficClient, appKey *string, from, to, rangeKey string, domainForKey func(string) *string, limit int) error {
	return a.collectScope(ctx, client, appKey, false, from, to, rangeKey, domainForKey, limit)
}

// CollectResource fetches every shape for one resource on one server and merges
// it in. It uses Sentinel's resource scope when the server has it (one exact
// source); otherwise every key of the resource is fetched and merged as its own
// source.
func (a *TrafficAggregator) CollectResource(ctx context.Context, client *TrafficClient, resourceUUID, from, to, rangeKey string, domainForKey func(string) *string, limit int) error {
	if client.PrefetchResourceScope(ctx, resourceUUID, from, to, a.dimensions, rangeKey, limit, limit) {
		return a.collectScope(ctx, client, &resourceUUID, true, from, to, rangeKey, domainForKey, limit)
	}

	for _, key := range client.PrefetchResource(ctx, resourceUUID, from, to, a.dimensions, rangeKey, limit, limit) {
		if err := a.Collect(ctx, client, &key, from, to, rangeKey, domainForKey, limit); err != nil {
			return err
		}
	}

	return nil
}

func (a *TrafficAggregator) collectScope(ctx context.Context, client *TrafficClient, key *string, resourceScope bool, from, to, rangeKey string, domainForKey func(string) *string, limit int) error {
	var (
		overview Overview
		paths    []PathRow
		err      error
	)

	if resourceScope {
		overview, err = client.ResourceOverview(ctx, *key, from, to)
		if err == nil {
			paths, err = client.ResourcePaths(ctx, *key, from, to, limit)
		}
	} else {
		overview, err = client.Overview(ctx, key, from, to)
		if err == nil {
			paths, err = client.Paths(ctx, key, from, to, limit)
		}
	}
	if err != nil {
		return err
	}

	a.AddOverview(overview)
	a.AddPaths(paths, domainForKey)

	for _, dimension := range a.dimensions {
		var rows []BreakdownRow
		if resourceScope {
			rows, err = client.ResourceBreakdown(ctx, *key, dimension, from, to, limit)
		} else {
			rows, err = client.Breakdown(ctx, key, dimension, from, to, limit)
		}
		if err != nil {
			return err
		}
		a.AddBreakdown(dimension, rows)
	}

	if a.attribution == nil {
		attribution, err := client.Attribution(ctx)
		if err != nil {
			return err
		}
		a.attribution = attribution
	}

	var series []SeriesBucket
	if resourceScope {
		series, err = client.ResourceSeries(ctx, *key, rangeKey)
	} else {
		series, err = client.Series(ctx, key, rangeKey)
	}
	if err != nil {
		return err
	}
	a.AddSeries(series)

	return nil
}

// AddOverview adds one source's overview.
func (a *TrafficAggregator) AddOverview(overview Overview) {
	a.overviews = append(a.overviews, overview)
}

// AddPaths merges path rows keyed by (app, path), so the same path under two
// apps stays two rows. Sentinel's `__other__` overflow rows fold into one row
// without a domain.
func (a *TrafficAggregator) AddPaths(rows []PathRow, domainForKey func(string) *string) {
	for _, row := range rows {
		appID := row.App
		if row.Path == "__other__" {
			appID = ""
		}
		key := appID + "\n" + row.Path

		entry, ok := a.paths[key]
		if !ok {
			entry = &aggregatedPath{Path: row.Path}
			if appID != "" && domainForKey != nil {
				entry.Domain = domainForKey(appID)
			}
			a.paths[key] = entry
			a.pathOrder = append(a.pathOrder, key)
		}
		entry.Requests += row.Requests
		entry.BytesOut += row.BytesOut
		entry.S4xx += row.S4xx
		entry.S5xx += row.S5xx
		if row.P95 > entry.P95 {
			entry.P95 = row.P95
		}
	}
}

// AddBreakdown merges breakdown rows of one dimension.
func (a *TrafficAggregator) AddBreakdown(dimension string, rows []BreakdownRow) {
	if a.breakdowns[dimension] == nil {
		a.breakdowns[dimension] = map[string]*aggregatedBreakdown{}
	}

	for _, row := range rows {
		entry, ok := a.breakdowns[dimension][row.Value]
		if !ok {
			entry = &aggregatedBreakdown{Value: row.Value}
			a.breakdowns[dimension][row.Value] = entry
			a.breakdownOrder[dimension] = append(a.breakdownOrder[dimension], row.Value)
		}
		entry.Requests += row.Requests
		entry.BytesOut += row.BytesOut

		// City rows carry coordinates; the first source that has them wins.
		if row.Lat != nil && row.Lon != nil {
			if entry.Lat == nil {
				lat := *row.Lat
				entry.Lat = &lat
			}
			if entry.Lon == nil {
				lon := *row.Lon
				entry.Lon = &lon
			}
		}
	}
}

// AddSeries sums status buckets. Uniques are summed (approximate); p95 takes
// the worst bucket.
func (a *TrafficAggregator) AddSeries(buckets []SeriesBucket) {
	for _, bucket := range buckets {
		entry, ok := a.series[bucket.Bucket]
		if !ok {
			entry = &SeriesBucket{Bucket: bucket.Bucket}
			a.series[bucket.Bucket] = entry
		}
		entry.S2xx += bucket.S2xx
		entry.S3xx += bucket.S3xx
		entry.S4xx += bucket.S4xx
		entry.S5xx += bucket.S5xx
		entry.Requests += bucket.Requests
		entry.BytesIn += bucket.BytesIn
		entry.BytesOut += bucket.BytesOut
		entry.UniqueVisitors += bucket.UniqueVisitors
		if bucket.P95 > entry.P95 {
			entry.P95 = bucket.P95
		}
	}
}

// HasOverview reports whether a source was merged.
func (a *TrafficAggregator) HasOverview() bool {
	return len(a.overviews) > 0
}

// Overview is the merged overview of every source.
func (a *TrafficAggregator) Overview() MergedOverview {
	return SumOverviews(a.overviews)
}

// TopPaths are the merged paths, most requested first.
func (a *TrafficAggregator) TopPaths(limit int) []Path {
	rows := make([]Path, 0, len(a.paths))
	for _, key := range a.pathOrder {
		entry := a.paths[key]
		rows = append(rows, Path{
			Path:     entry.Path,
			Domain:   entry.Domain,
			Requests: entry.Requests,
			BytesOut: entry.BytesOut,
			S4xx:     entry.S4xx,
			S5xx:     entry.S5xx,
			P95:      entry.P95,
		})
	}

	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Requests > rows[j].Requests })
	if limit < len(rows) {
		rows = rows[:limit]
	}

	return rows
}

// Breakdowns are the merged breakdown rows per dimension, most requested first.
// Referer rows are grouped by hostname.
func (a *TrafficAggregator) Breakdowns(limit int) map[string][]AggregatedBreakdown {
	result := make(map[string][]AggregatedBreakdown, len(a.dimensions))
	for _, dimension := range a.dimensions {
		rows := make([]AggregatedBreakdown, 0, len(a.breakdowns[dimension]))
		for _, value := range a.breakdownOrder[dimension] {
			entry := a.breakdowns[dimension][value]
			rows = append(rows, AggregatedBreakdown{
				Value:    entry.Value,
				Requests: entry.Requests,
				BytesOut: entry.BytesOut,
				Lat:      entry.Lat,
				Lon:      entry.Lon,
			})
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Requests > rows[j].Requests })
		if dimension == "referer" {
			rows = groupRefererRows(rows)
		}
		if limit < len(rows) {
			rows = rows[:limit]
		}
		result[dimension] = rows
	}

	return result
}

// Series are the merged status buckets, oldest first.
func (a *TrafficAggregator) Series() []SeriesBucket {
	out := make([]SeriesBucket, 0, len(a.series))
	for _, bucket := range a.series {
		out = append(out, *bucket)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bucket < out[j].Bucket })

	return out
}

// Attribution is the attribution of the first source that had one.
func (a *TrafficAggregator) Attribution() *string {
	return a.attribution
}

// TopByRequests orders rows by requests, largest first, and keeps the first
// limit. PHP 8's usort is stable, so equal rows keep their order.
func TopByRequests[T any](rows []T, requests func(T) int64, limit int) []T {
	ranked := append([]T(nil), rows...)
	sort.SliceStable(ranked, func(i, j int) bool { return requests(ranked[i]) > requests(ranked[j]) })
	if limit < len(ranked) {
		ranked = ranked[:limit]
	}

	return ranked
}

// groupRefererRows groups referrer rows by hostname and sums their metrics.
func groupRefererRows(rows []AggregatedBreakdown) []AggregatedBreakdown {
	grouped := map[string]*AggregatedBreakdown{}
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		host := row.Value
		if host != "__other__" {
			if parsed := refererHost(row.Value); parsed != nil {
				host = *parsed
			}
		}

		entry, ok := grouped[host]
		if !ok {
			entry = &AggregatedBreakdown{Value: host}
			grouped[host] = entry
			order = append(order, host)
		}
		entry.Requests += row.Requests
		entry.BytesOut += row.BytesOut
	}

	out := make([]AggregatedBreakdown, 0, len(order))
	for _, host := range order {
		out = append(out, *grouped[host])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Requests > out[j].Requests })

	return out
}

// refererHost is the bare host of a referer value (full URL or bare host),
// without a leading "www.".
func refererHost(referer string) *string {
	trimmed := strings.TrimSpace(referer)
	if trimmed == "" {
		return nil
	}

	withScheme := trimmed
	if !strings.Contains(trimmed, "://") {
		withScheme = "http://" + trimmed
	}

	parsed, err := url.Parse(withScheme)
	if err != nil {
		return nil
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return nil
	}
	trimmedHost := strings.TrimPrefix(host, "www.")

	return &trimmedHost
}
