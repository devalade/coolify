package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/queue"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/sentinel"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
)

// U15b's metrics page: App\Livewire\Server\Charts and HasMetrics.

// U15bMetricsSettings are the Sentinel metrics settings of the page.
type U15bMetricsSettings struct {
	RefreshRateSeconds int32 `json:"refreshRateSeconds"`
	HistoryDays        int32 `json:"historyDays"`
	PushInterval       int32 `json:"pushIntervalSeconds"`
}

// U15bMetricsSeries is the chart data of one refresh, as [timeMs, value]
// pairs.
type U15bMetricsSeries struct {
	CPU         [][2]float64 `json:"cpuSeries"`
	Memory      [][2]float64 `json:"memorySeries"`
	Disk        [][2]float64 `json:"diskSeries"`
	Load        [][2]float64 `json:"loadSeries"`
	NetworkRX   [][2]float64 `json:"networkRxSeries"`
	NetworkTX   [][2]float64 `json:"networkTxSeries"`
	Unavailable bool         `json:"unavailable"`
}

// U15Metrics answers GET /server/{server_uuid}/metrics.
func U15Metrics(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u15bCanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	interval := u15bMetricInterval(r.URL.Query().Get("interval"))

	return inertia.Render("Server/Metrics", inertia.Props{
		"server":    u13Summary(server),
		"canManage": canManage,
		"enabled":   server.IsMetricsEnabled(),
		"sentinel":  server.IsSentinelEnabled(),
		"interval":  interval,
		"live":      interval <= 60,
		"settings": U15bMetricsSettings{
			RefreshRateSeconds: settings.SentinelMetricsRefreshRateSeconds,
			HistoryDays:        settings.SentinelMetricsHistoryDays,
			PushInterval:       settings.SentinelPushIntervalSeconds,
		},
	})
}

// u15bMetricInterval keeps the time range of the chart.
func u15bMetricInterval(raw string) int {
	allowed := map[int]bool{5: true, 10: true, 30: true, 60: true, 720: true, 10080: true, 43200: true}
	value := 5
	if parsed, err := strconv.Atoi(raw); err == nil {
		value = parsed
	}
	if !allowed[value] {
		return 5
	}

	return value
}

// U15bMetricsSettingsRequest is the metrics settings form.
type U15bMetricsSettingsRequest struct {
	RefreshRateSeconds int32 `json:"refreshRateSeconds"`
	HistoryDays        int32 `json:"historyDays"`
	PushInterval       int32 `json:"pushIntervalSeconds"`
}

func (f *U15bMetricsSettingsRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.RefreshRateSeconds, rule.Required, rule.Min[int32](1)),
		rule.Field(&f.HistoryDays, rule.Required, rule.Min[int32](1)),
		rule.Field(&f.PushInterval, rule.Required, rule.Min[int32](10)),
	)
}

// U15MetricsSave answers POST /server/{server_uuid}/metrics/settings:
// saveMetricsSettings().
func U15MetricsSave(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	form, err := r.Validate[U15bMetricsSettingsRequest]()
	if err != nil {
		return web.Fail(err)
	}
	values := db.Values{
		"sentinel_metrics_refresh_rate_seconds": form.RefreshRateSeconds,
		"sentinel_metrics_history_days":         form.HistoryDays,
		"sentinel_push_interval_seconds":        form.PushInterval,
	}
	if response := u15bSaveSettings(r, server, "ui.server.sentinel.updated", values); response != nil {
		return response
	}
	u13FlashToast(r, "success", "Metrics settings updated. Restarting Sentinel.")

	return web.Back()
}

// U15MetricsToggle answers POST /server/{server_uuid}/metrics/toggle:
// toggleMetrics() enables metrics and starts Sentinel, or disables and
// restarts it.
func U15MetricsToggle(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireManage(r, server); failure != nil {
		return failure
	}
	settings, err := u15bSettings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	enabled := !settings.IsMetricsEnabled
	if err := a04ApplySettings(r.Context(), settings, db.Values{"is_metrics_enabled": enabled}); err != nil {
		return web.Fail(fmt.Errorf("toggle metrics of server %d: %w", server.ID, err))
	}
	auditSentinelToggle(r, server, enabled)
	if enabled {
		if _, err := queue.Dispatch(r, jobs.CheckAndStartSentinel{Server: *server}); err != nil {
			return web.Fail(fmt.Errorf("start Sentinel on server %d: %w", server.ID, err))
		}
		u13FlashToast(r, "success", "Metrics enabled. Starting Sentinel.")

		return web.Redirect("/server/" + server.UUID + "/metrics")
	}
	if _, err := queue.Dispatch(r, jobs.CheckAndStartSentinel{Server: *server}); err != nil {
		return web.Fail(fmt.Errorf("restart Sentinel on server %d: %w", server.ID, err))
	}
	u13FlashToast(r, "success", "Metrics disabled. Restarting Sentinel.")

	return web.Back()
}

// auditSentinelToggle records the metrics switch as the PHP page does.
func auditSentinelToggle(r *web.Request, server *models.Server, enabled bool) {
	u15bAudit(r, server, "ui.server.sentinel.updated", map[string]any{
		"changed_fields": []string{"is_metrics_enabled"},
		"enabled":        enabled,
	})
}

// u15bAudit records one page action with the server context.
func u15bAudit(r *web.Request, server *models.Server, event string, context map[string]any) {
	payload := map[string]any{
		"team_id":     server.TeamID,
		"server_uuid": server.UUID,
		"server_name": server.Name,
	}
	for key, value := range context {
		payload[key] = value
	}
	audit.LogRequest(r, event, payload, "")
}

// U15MetricsData answers GET /server/{server_uuid}/metrics/data: one refresh of
// the series, replacing the Livewire refreshChartData event.
func U15MetricsData(r *web.Request) *web.Response {
	server, failure := u15bPageServer(r)
	if failure != nil {
		return failure
	}
	if failure := u15bRequireView(r, server); failure != nil {
		return failure
	}
	interval := u15bMetricInterval(r.URL.Query().Get("interval"))
	series, err := u15bReadMetrics(r.Context(), server, interval)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(series)
}

// u15bReadMetrics reads every chart of one range, as loadData() does.
func u15bReadMetrics(ctx context.Context, server *models.Server, interval int) (U15bMetricsSeries, error) {
	series := U15bMetricsSeries{}
	if !server.IsMetricsEnabled() {
		return series, nil
	}

	client := u15bMetricsClient(ctx, server)
	from := time.Now().UTC().Add(-time.Duration(interval) * time.Minute).Format("2006-01-02T15:04:05Z")
	bucket := ""
	if interval > 60 {
		bucketMinutes := int(math.Ceil(float64(interval) / 1000))
		if bucketMinutes < 1 {
			bucketMinutes = 1
		}
		bucket = fmt.Sprint(bucketMinutes * 60_000)
	}

	fetch := func(metric, field string, rootOnly bool) ([][2]float64, bool) {
		url := "http://localhost:8888/api/" + metric + "/history?from=" + from
		if bucket != "" {
			url += "&bucket_ms=" + bucket
		}
		body, err := client.Raw(ctx, url)
		if err != nil {
			return nil, false
		}
		rows, err := u15bMetricRows(body)
		if err != nil {
			return nil, false
		}
		if rootOnly && u15bRowsHaveMount(rows) {
			rows = u15bRootMountRows(rows)
		}

		return u15bMapRows(rows, field, interval), true
	}

	var ok bool
	series.CPU, ok = fetch("cpu", "percent", false)
	if !ok {
		series.Unavailable = true

		return series, nil
	}
	series.Memory, _ = fetch("memory", "usedPercent", false)
	series.Disk, _ = fetch("disk", "usedPercent", true)
	series.Load, _ = fetch("load", "load1", false)

	networkURL := "http://localhost:8888/api/network/history?from=" + from + u15bBucketSuffix(bucket)
	if network, err := u15bMetricRows(u15bRawOrDefault(client, ctx, networkURL)); err == nil {
		series.NetworkRX = u15bMapRows(network, "rxBytesPerSec", interval)
		series.NetworkTX = u15bMapRows(network, "txBytesPerSec", interval)
	}

	return series, nil
}

// u15bRawOrDefault reads a URL and discards an error.
func u15bRawOrDefault(client *sentinel.MetricsClient, ctx context.Context, url string) string {
	body, err := client.Raw(ctx, url)
	if err != nil {
		return ""
	}

	return body
}

// u15bBucketSuffix is the bucket_ms parameter of a range.
func u15bBucketSuffix(bucket string) string {
	if bucket == "" {
		return ""
	}

	return "&bucket_ms=" + bucket
}

// u15bMetricsClient builds the Sentinel client of the server.
func u15bMetricsClient(ctx context.Context, server *models.Server) *sentinel.MetricsClient {
	target := sentinel.Target{ID: server.ID, UUID: server.UUID, Unreachable: !server.IsFunctional()}
	if server.Settings != nil && server.Settings.SentinelToken != nil {
		target.Token = server.Settings.SentinelToken.Value
	}
	if !server.IsFunctional() {
		return &sentinel.MetricsClient{Target: target, Cache: sentinel.DefaultStore, Now: time.Now}
	}
	sshTarget, runner, err := u13SSHTarget(ctx, server)
	if err != nil {
		target.Unreachable = true

		return &sentinel.MetricsClient{Target: target, Cache: sentinel.DefaultStore, Now: time.Now}
	}

	return sentinel.NewMetricsClient(target, u15bSentinelExecutor{runner: runner, target: sshTarget})
}

// u15bSentinelExecutor adapts the SSH runner to the Sentinel transport, which
// takes the serverops options.
type u15bSentinelExecutor struct {
	runner *ssh.Runner
	target ssh.Target
}

// Execute runs the commands on the server.
func (e u15bSentinelExecutor) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	result, err := e.runner.Run(ctx, e.target, commands, ssh.RunOptions{
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
		MaxAttempts:         options.MaxAttempts,
	})

	return result.Stdout, err
}

// u15bMetricRows decodes the history rows of a Sentinel response.
func u15bMetricRows(body string) ([]map[string]any, error) {
	if body == "" {
		return nil, fmt.Errorf("empty metrics response")
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		return nil, fmt.Errorf("decode the metrics response: %w", err)
	}

	return rows, nil
}

// u15bRowsHaveMount reports the disk rows that carry a mount name.
func u15bRowsHaveMount(rows []map[string]any) bool {
	for _, row := range rows {
		if _, present := row["mount"]; present {
			return true
		}
	}

	return false
}

// u15bRootMountRows keeps the rows of the root mount.
func u15bRootMountRows(rows []map[string]any) []map[string]any {
	name := ""
	for _, row := range rows {
		if mount, ok := row["mount"].(string); ok && mount == "/" {
			name = mount
		}
	}
	kept := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if mount, ok := row["mount"].(string); ok && mount == name {
			kept = append(kept, row)
		}
	}

	return kept
}

// u15bMapRows is HasMetrics::mapRows: [time, value] pairs, averaged per minute
// above a day, and downsampled above a thousand points.
func u15bMapRows(rows []map[string]any, field string, interval int) [][2]float64 {
	points := make([][2]float64, 0, len(rows))
	for _, row := range rows {
		timestamp, _ := row["time"].(float64)
		value, _ := row[field].(float64)
		points = append(points, [2]float64{timestamp, value})
	}
	if interval > 24*60 {
		points = u15bAveragePerMinute(points)
	}
	if interval > 60 && len(points) > 1000 {
		points = u15bDownsampleLTTB(points, 1000)
	}

	return points
}

// u15bAveragePerMinute averages samples into whole-minute buckets.
func u15bAveragePerMinute(points [][2]float64) [][2]float64 {
	type bucket struct {
		time  int64
		sum   float64
		count int
	}
	buckets := map[int64]*bucket{}
	order := make([]int64, 0, len(points))
	for _, point := range points {
		key := int64(point[0]) / 60_000 * 60_000
		entry, ok := buckets[key]
		if !ok {
			entry = &bucket{time: key}
			buckets[key] = entry
			order = append(order, key)
		}
		entry.sum += point[1]
		entry.count++
	}
	sort.Slice(order, func(left, right int) bool { return order[left] < order[right] })
	average := make([][2]float64, 0, len(order))
	for _, key := range order {
		entry := buckets[key]
		average = append(average, [2]float64{float64(entry.time), entry.sum / float64(entry.count)})
	}

	return average
}

// u15bDownsampleLTTB is downsampleLTTB() of bootstrap/helpers/shared.php.
func u15bDownsampleLTTB(points [][2]float64, threshold int) [][2]float64 {
	length := len(points)
	if threshold >= length || threshold <= 2 {
		return points
	}
	sampled := make([][2]float64, 0, threshold)
	sampled = append(sampled, points[0])
	bucketSize := float64(length-2) / float64(threshold-2)
	previous := 0
	for index := 0; index < threshold-2; index++ {
		bucketStart := int(math.Floor(float64(index+1)*bucketSize)) + 1
		bucketEnd := min(int(math.Floor(float64(index+2)*bucketSize))+1, length-1)
		nextStart := int(math.Floor(float64(index+2)*bucketSize)) + 1
		nextEnd := min(int(math.Floor(float64(index+3)*bucketSize))+1, length-1)
		var averageX, averageY float64
		nextCount := nextEnd - nextStart + 1
		if nextCount > 0 {
			for point := nextStart; point <= nextEnd; point++ {
				averageX += points[point][0]
				averageY += points[point][1]
			}
			averageX /= float64(nextCount)
			averageY /= float64(nextCount)
		}
		maxArea := -1.0
		maxIndex := bucketStart
		pointAX, pointAY := points[previous][0], points[previous][1]
		for point := bucketStart; point <= bucketEnd; point++ {
			area := math.Abs((pointAX-averageX)*(points[point][1]-pointAY)-(pointAX-points[point][0])*(averageY-pointAY)) * 0.5
			if area > maxArea {
				maxArea = area
				maxIndex = point
			}
		}
		sampled = append(sampled, points[maxIndex])
		previous = maxIndex
	}
	sampled = append(sampled, points[length-1])

	return sampled
}
