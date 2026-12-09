package sentinel

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// rootMounts are the mounts that can hold the root disk, in the order
// rootMountName() prefers them.
var rootMounts = []string{"/", "/app/db", "/data/coolify", "/data"}

// metricsFetchLocks serializes the optional chart reads of one server.
var metricsFetchLocks sync.Map

// MetricsClient reads one server's Sentinel metrics API. It is its own type so
// a page can hold the metrics and the traffic client without merging their
// caches or their guards.
type MetricsClient struct {
	Target    Target
	Remote    Executor
	Transport Transport
	Cache     Store
	Now       func() time.Time

	// prefetched holds the bodies of PrefetchConcurrently; a nil entry marks
	// a URL that failed, so a page does not retry it per metric.
	prefetched map[string]*string
}

// NewMetricsClient returns a client that reaches the server over SSH.
func NewMetricsClient(target Target, remote Executor) *MetricsClient {
	return &MetricsClient{
		Target:    target,
		Remote:    remote,
		Transport: MetricsTransport{Remote: remote, Target: target, Cache: DefaultStore},
		Cache:     DefaultStore,
		Now:       time.Now,
	}
}

// MetricsSummary is the Fleet Metrics summary of one server. A nil field is a
// value the Sentinel summary did not carry.
type MetricsSummary struct {
	Online      bool     `json:"online"`
	CPU         *float64 `json:"cpu"`
	MemUsed     *int64   `json:"memUsed"`
	MemTotal    *int64   `json:"memTotal"`
	DiskUsed    *int64   `json:"diskUsed"`
	DiskTotal   *int64   `json:"diskTotal"`
	DiskPercent *float64 `json:"diskPercent"`
	Load1       *float64 `json:"load1"`
	NetRx       *float64 `json:"netRx"`
	NetTx       *float64 `json:"netTx"`
}

// ContainerUsage is the live load of one running container.
type ContainerUsage struct {
	ID         string   `json:"id"`
	CPU        *float64 `json:"cpu"`
	MemUsed    *int64   `json:"memUsed"`
	MemPercent *float64 `json:"memPercent"`
	DiskBytes  *int64   `json:"diskBytes"`
	Net        *float64 `json:"net"`
}

// SeriesPoint is one bucket of a history series: epoch milliseconds and the
// averaged value.
type SeriesPoint struct {
	Time  int64   `json:"time"`
	Value float64 `json:"value"`
}

// SeriesRows is a pair of series, used by the network chart.
type NetworkHistory struct {
	RX []SeriesPoint `json:"rx"`
	TX []SeriesPoint `json:"tx"`
}

// cache returns the store of the client.
func (c *MetricsClient) cache() Store {
	if c.Cache != nil {
		return c.Cache
	}

	return DefaultStore
}

// now returns the clock of the client.
func (c *MetricsClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}

	return time.Now()
}

// PageURLs are every URL the Fleet Metrics page reads for one server.
func (c *MetricsClient) pageURLs(rangeKey string) []string {
	urls := []string{
		c.url("/summary", nil),
		c.url("/containers/current", nil),
	}
	for _, metric := range []string{"cpu", "memory", "disk", "load", "network"} {
		urls = append(urls, c.historyURL(metric, rangeKey))
	}

	return urls
}

// PrefetchConcurrently fetches the Fleet Metrics responses of several servers
// at the same time, with one batch per server, so a page waits for the slowest
// server only. Raw() then reads the prefetched responses.
func PrefetchConcurrently(ctx context.Context, clients []*MetricsClient, rangeKey string) {
	var wait sync.WaitGroup
	for _, client := range clients {
		batch, ok := client.transport().(BatchTransport)
		if !ok {
			continue
		}

		urls := make([]string, 0, 7)
		for _, url := range client.pageURLs(rangeKey) {
			if _, cached, _ := client.cache().Get(ctx, client.CacheKey(url)); !cached {
				urls = append(urls, url)
			}
		}
		if len(urls) == 0 {
			continue
		}

		wait.Add(1)
		go func(client *MetricsClient, batch BatchTransport, urls []string) {
			defer wait.Done()
			client.prefetchBatch(ctx, batch, urls)
		}(client, batch, urls)
	}
	wait.Wait()
}

func (c *MetricsClient) prefetchBatch(ctx context.Context, batch BatchTransport, urls []string) {
	responses, err := batch.FetchBatch(ctx, urls)
	if err != nil || len(responses) != len(urls) {
		responses = make([]string, len(urls))
	}
	if c.prefetched == nil {
		c.prefetched = map[string]*string{}
	}

	for index, url := range urls {
		body, guardErr := guardMetrics(strings.TrimSpace(responses[index]))
		if guardErr != nil {
			c.prefetched[url] = nil
			continue
		}
		_ = c.cache().Put(ctx, c.CacheKey(url), body, responseTTL)
		stored := body
		c.prefetched[url] = &stored
	}
}

// FetchOverSSH runs the optional chart commands on the server with a short
// single-attempt read. It returns nil within the unavailable cooldown and
// while another read of the same server is in flight.
func (c *MetricsClient) FetchOverSSH(ctx context.Context, commands []string, cacheKey string) *string {
	cache := c.cache()
	prefix := fmt.Sprintf("sentinel:metrics-ssh:%d", c.Target.ID)
	responseKey := prefix + ":response:" + hashKey(cacheKey)

	if stored, ok, _ := cache.Get(ctx, prefix+":unavailable"); ok && stored == "1" {
		return nil
	}
	if cached, ok, _ := cache.Get(ctx, responseKey); ok {
		return &cached
	}

	lock := metricsLock(c.Target.ID)
	if !lock.TryLock() {
		return nil
	}
	defer lock.Unlock()

	// Another request may have completed a fetch while this one waited.
	if stored, ok, _ := cache.Get(ctx, prefix+":unavailable"); ok && stored == "1" {
		return nil
	}
	if cached, ok, _ := cache.Get(ctx, responseKey); ok {
		return &cached
	}
	if c.Remote == nil {
		return nil
	}

	callCtx, cancel := context.WithTimeout(ctx, fetchOverSSHTimeout)
	defer cancel()

	output, err := c.Remote.Execute(callCtx, commands, ExecOptions{DisableMultiplexing: true, MaxAttempts: 1})
	if err != nil || strings.TrimSpace(output) == "" {
		_ = cache.Put(ctx, prefix+":unavailable", "1", unavailableTTL)
		return nil
	}

	_ = cache.Put(ctx, responseKey, output, fetchOverSSHResponseTTL)

	return &output
}

func metricsLock(serverID int64) *sync.Mutex {
	value, _ := metricsFetchLocks.LoadOrStore(serverID, &sync.Mutex{})

	return value.(*sync.Mutex)
}

// RangeFrom is the start of a range, rounded to the minute so the history URL
// and its cache key stay stable within a minute.
func (c *MetricsClient) RangeFrom(rangeKey string) string {
	now := c.now().UTC().Truncate(time.Minute)
	from := now.AddDate(0, 0, -1)
	switch rangeKey {
	case "7d":
		from = now.AddDate(0, 0, -7)
	case "30d":
		from = now.AddDate(0, 0, -30)
	}

	return from.Format("2006-01-02T15:04:05Z")
}

// BucketMs is the bucket width of a range, kept at roughly 300 points per
// series.
func (c *MetricsClient) BucketMs(rangeKey string) int64 {
	switch rangeKey {
	case "7d":
		return 30 * 60_000
	case "30d":
		return 2 * 60 * 60_000
	}

	return 5 * 60_000
}

// Summary reads the current summary of the server, or nil when Sentinel does
// not answer with a summary object.
func (c *MetricsClient) Summary(ctx context.Context) *MetricsSummary {
	body, err := c.Raw(ctx, c.url("/summary", nil))
	if err != nil {
		return nil
	}

	payload, ok := jsonObject(body)
	if !ok {
		return nil
	}

	disk := c.rootMount(objectList(payload["disk"]))

	summary := &MetricsSummary{Online: true}
	if digPresent(payload, "cpu", "percent") {
		value := asFloat(digValue(payload, "cpu", "percent"))
		summary.CPU = &value
	}
	if digPresent(payload, "memory", "used") {
		value := asInt(digValue(payload, "memory", "used"))
		summary.MemUsed = &value
	}
	if digPresent(payload, "memory", "total") {
		value := asInt(digValue(payload, "memory", "total"))
		summary.MemTotal = &value
	}
	summary.DiskUsed = disk.Used
	summary.DiskTotal = disk.Total
	summary.DiskPercent = disk.Percent
	if digPresent(payload, "load", "load1") {
		value := asFloat(digValue(payload, "load", "load1"))
		summary.Load1 = &value
	}
	if digPresent(payload, "network", "rxBytesPerSec") {
		value := asFloat(digValue(payload, "network", "rxBytesPerSec"))
		summary.NetRx = &value
	}
	if digPresent(payload, "network", "txBytesPerSec") {
		value := asFloat(digValue(payload, "network", "txBytesPerSec"))
		summary.NetTx = &value
	}

	return summary
}

// ContainersCurrent reads the running containers of the server. Sentinel keeps
// the last samples of a removed container until retention deletes them, so only
// a container that Docker still lists as running is returned.
func (c *MetricsClient) ContainersCurrent(ctx context.Context) []ContainerUsage {
	body, err := c.Raw(ctx, c.url("/containers/current", nil))
	if err != nil {
		return []ContainerUsage{}
	}

	rows, ok := jsonArray(body)
	if !ok {
		return []ContainerUsage{}
	}

	containers := make([]ContainerUsage, 0, len(rows))
	for _, row := range rows {
		container, ok := row.(map[string]any)
		if !ok {
			continue
		}
		if state, _ := digValue(container, "status", "state").(string); state != "running" {
			continue
		}

		usage := ContainerUsage{ID: phpString(digValue(container, "id"))}
		if digPresent(container, "cpu", "percent") {
			value := asFloat(digValue(container, "cpu", "percent"))
			usage.CPU = &value
		}
		if digPresent(container, "memory", "used") {
			value := asInt(digValue(container, "memory", "used"))
			usage.MemUsed = &value
		}
		if digPresent(container, "memory", "usedPercent") {
			value := asFloat(digValue(container, "memory", "usedPercent"))
			usage.MemPercent = &value
		}
		if container["disk"] != nil {
			value := asInt(digValue(container, "disk", "writableLayer")) + asInt(digValue(container, "disk", "volumesTotal"))
			usage.DiskBytes = &value
		}
		if container["network"] != nil {
			value := asFloat(digValue(container, "network", "rxBytesPerSec")) + asFloat(digValue(container, "network", "txBytesPerSec"))
			usage.Net = &value
		}
		containers = append(containers, usage)
	}

	return containers
}

// History reads one metric history of the server.
func (c *MetricsClient) History(ctx context.Context, metric, rangeKey string) []SeriesPoint {
	field := "percent"
	switch metric {
	case "memory":
		field = "used"
	case "disk":
		field = "usedPercent"
	case "load":
		field = "load1"
	}

	return c.seriesRows(ctx, c.historyURL(metric, rangeKey), field, rangeKey, metric == "disk")
}

// NetworkHistory reads the network history of the server.
func (c *MetricsClient) NetworkHistory(ctx context.Context, rangeKey string) NetworkHistory {
	url := c.historyURL("network", rangeKey)

	return NetworkHistory{
		RX: c.seriesRows(ctx, url, "rxBytesPerSec", rangeKey, false),
		TX: c.seriesRows(ctx, url, "txBytesPerSec", rangeKey, false),
	}
}

// seriesRows averages samples into epoch-aligned buckets so every server shares
// the same timestamps and the fleet aggregator can sum them point by point.
func (c *MetricsClient) seriesRows(ctx context.Context, url, field, rangeKey string, rootOnly bool) []SeriesPoint {
	body, err := c.Raw(ctx, url)
	if err != nil {
		return []SeriesPoint{}
	}

	rows, ok := jsonArray(body)
	if !ok {
		return []SeriesPoint{}
	}

	objects := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if object, ok := row.(map[string]any); ok {
			objects = append(objects, object)
		}
	}

	// Disk history interleaves every mount; keep the root filesystem only.
	if rootOnly && anyRowHasMount(objects) {
		mount := RootMountName(objects)
		filtered := make([]map[string]any, 0, len(objects))
		for _, row := range objects {
			if sameMount(row, mount) {
				filtered = append(filtered, row)
			}
		}
		objects = filtered
	}

	bucketMs := c.BucketMs(rangeKey)
	sums := map[int64]float64{}
	counts := map[int64]int64{}
	for _, row := range objects {
		bucket := (asInt(row["time"]) / bucketMs) * bucketMs
		sums[bucket] += asFloat(row[field])
		counts[bucket]++
	}

	buckets := make([]int64, 0, len(sums))
	for bucket := range sums {
		buckets = append(buckets, bucket)
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i] < buckets[j] })

	points := make([]SeriesPoint, 0, len(buckets))
	for _, bucket := range buckets {
		points = append(points, SeriesPoint{
			Time:  bucket,
			Value: roundTo(sums[bucket]/float64(counts[bucket]), 2),
		})
	}

	return points
}

// RootMountName is the mount that stands for the root disk: `/`, else the disk
// that holds /data/coolify. Sentinel runs in a container and reports only the
// disks of its own mounts, so with a single reported mount that mount is the
// root; with several and none of rootMounts, the right one is unknown.
func RootMountName(rows []map[string]any) *string {
	mounts := make([]*string, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		value, present := row["mount"]
		if !present {
			continue
		}
		var mount *string
		if value != nil {
			text := phpString(value)
			mount = &text
		}
		key := ""
		if mount != nil {
			key = *mount
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		mounts = append(mounts, mount)
	}

	for _, candidate := range rootMounts {
		for _, mount := range mounts {
			if mount != nil && *mount == candidate {
				value := candidate
				return &value
			}
		}
	}

	if len(mounts) == 1 {
		return mounts[0]
	}

	return nil
}

type diskUsage struct {
	Used    *int64
	Total   *int64
	Percent *float64
}

// rootMount picks the root disk out of the summary's mounts.
func (c *MetricsClient) rootMount(mounts []map[string]any) diskUsage {
	var root map[string]any
	if anyRowHasMount(mounts) {
		name := RootMountName(mounts)
		for _, mount := range mounts {
			if sameMount(mount, name) {
				root = mount
				break
			}
		}
	} else if len(mounts) > 0 {
		root = mounts[0]
	}

	if root == nil {
		return diskUsage{}
	}

	used := asInt(root["used"])
	total := asInt(root["total"])
	percent := asFloat(root["usedPercent"])

	return diskUsage{Used: &used, Total: &total, Percent: &percent}
}

func anyRowHasMount(rows []map[string]any) bool {
	for _, row := range rows {
		if _, present := row["mount"]; present {
			return true
		}
	}

	return false
}

// sameMount compares a row's mount with name, as `($row['mount'] ?? null) === $mount`.
func sameMount(row map[string]any, name *string) bool {
	value, present := row["mount"]
	if !present || value == nil {
		return name == nil
	}

	return name != nil && phpString(value) == *name
}

func (c *MetricsClient) historyURL(metric, rangeKey string) string {
	path := "/cpu/history"
	switch metric {
	case "memory", "disk", "load", "network":
		path = "/" + metric + "/history"
	}

	return c.url(path, [][2]string{
		{"from", c.RangeFrom(rangeKey)},
		{"bucket_ms", fmt.Sprint(c.BucketMs(rangeKey))},
	})
}

func (c *MetricsClient) url(path string, params [][2]string) string {
	return buildURL(path, params)
}

// CacheKey is the 60-second cache key of one URL.
func (c *MetricsClient) CacheKey(url string) string {
	return "metrics:" + c.Target.UUID + ":" + md5Key(url)
}

// Raw returns the guarded body of one URL, from the prefetch, the cache, or the
// transport. A failed fetch is not cached.
func (c *MetricsClient) Raw(ctx context.Context, url string) (string, error) {
	if body, ok := c.prefetched[url]; ok {
		if body == nil {
			return "", errMetricsFailed
		}

		return *body, nil
	}

	key := c.CacheKey(url)
	if cached, ok, _ := c.cache().Get(ctx, key); ok {
		return cached, nil
	}

	body, err := c.transport().Fetch(ctx, url)
	if err != nil {
		return "", err
	}

	guarded, err := guardMetrics(body)
	if err != nil {
		return "", err
	}
	_ = c.cache().Put(ctx, key, guarded, responseTTL)

	return guarded, nil
}

func (c *MetricsClient) transport() Transport {
	if c.Transport != nil {
		return c.Transport
	}

	return MetricsTransport{Remote: c.Remote, Target: c.Target, Cache: c.cache()}
}

// guardMetrics accepts any valid JSON body except null and an error object.
func guardMetrics(body string) (string, error) {
	var payload any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return "", errMetricsInvalid
	}
	if payload == nil {
		return "", errMetricsInvalid
	}
	if object, ok := payload.(map[string]any); ok {
		if _, present := object["error"]; present {
			return "", errMetricsFailed
		}
	}

	return body, nil
}

// phpString is PHP's (string) cast for the values a Sentinel body carries.
func phpString(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case bool:
		if value {
			return "1"
		}
		return ""
	case float64:
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%f", value), "0"), ".")
	case json.Number:
		return value.String()
	}

	return fmt.Sprint(value)
}

// objectList turns `$json['disk'] ?? []` into a list of objects, ignoring
// members that are not objects.
func objectList(value any) []map[string]any {
	rows, ok := value.([]any)
	if !ok {
		return nil
	}

	objects := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if object, ok := row.(map[string]any); ok {
			objects = append(objects, object)
		}
	}

	return objects
}
