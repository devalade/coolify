package runtimeui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"go.laravel.com/web"

	"app/internal/sentinel"
	"app/models"
)

// U11MetricIntervals are the time ranges of the metrics page, in minutes.
var U11MetricIntervals = []int{5, 10, 30, 60, 720, 10080, 43200}

// U11MetricsAvailability says why a resource has no chart, or is empty when it
// has one. The cases are the branches of the PHP metrics view.
func (s *U11Subject) metricsAvailability() string {
	switch {
	case s.Kind == U11KindApplication && s.BuildPack == string(models.BuildPackDockerCompose):
		return "compose"
	case s.PrimaryServer == nil || !s.PrimaryServer.IsMetricsEnabled():
		return "disabled"
	case !strings.Contains(s.Status, "running"):
		return "stopped"
	}

	return ""
}

// U11MetricsAvailability is the availability of the metrics of a subject.
func U11MetricsAvailability(s *U11Subject) string { return s.metricsAvailability() }

// U11MetricsData answers GET /metrics/data: Metrics::loadData().
func U11MetricsData(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		interval := U11MetricInterval(r.URL.Query().Get("interval"))
		result := map[string]any{"interval": interval, "state": "ok", "cpu": [][2]float64{}, "memory": [][2]float64{}}
		if state := subject.metricsAvailability(); state != "" {
			result["state"] = state

			return web.JSON(result)
		}

		cpu, memory, err := subject.readContainerMetrics(r.Context(), interval)
		if err != nil {
			result["state"] = "unavailable"
			result["error"] = err.Error()

			return web.JSON(result)
		}
		result["cpu"] = cpu
		result["memory"] = memory

		return web.JSON(result)
	}
}

// U11MetricInterval keeps the time range of a chart.
func U11MetricInterval(raw string) int {
	value := 5
	if _, err := fmt.Sscanf(raw, "%d", &value); err != nil {
		return 5
	}
	for _, allowed := range U11MetricIntervals {
		if allowed == value {
			return value
		}
	}

	return 5
}

// readContainerMetrics fetches the CPU and memory history of the container in
// one SSH round-trip, as prefetchMetrics() does.
func (s *U11Subject) readContainerMetrics(ctx context.Context, interval int) ([][2]float64, [][2]float64, error) {
	server := s.PrimaryServer
	if !server.IsFunctional() {
		return nil, nil, errors.New("The server is not reachable.")
	}
	remote, err := U11RemoteFor(ctx, server)
	if err != nil {
		return nil, nil, errors.New(u11cPublicError(ctx, server, err))
	}
	target := sentinel.Target{ID: server.ID, UUID: server.UUID}
	if server.Settings != nil && server.Settings.SentinelToken != nil {
		target.Token = server.Settings.SentinelToken.Value
	}
	if !models.IsValidSentinelToken(target.Token) {
		return nil, nil, errors.New("Unauthorized, please check your metrics token or restart Sentinel to set a new token.")
	}

	from := time.Now().UTC().Add(-time.Duration(interval) * time.Minute).Format("2006-01-02T15:04:05Z")
	urls := []string{s.metricsURL("cpu", from, interval), s.metricsURL("memory", from, interval)}
	transport := sentinel.MetricsTransport{Remote: remote, Target: target, Cache: sentinel.DefaultStore}
	bodies, err := transport.FetchBatch(ctx, urls)
	if err != nil || len(bodies) != len(urls) {
		u11cLogError(ctx, "metrics could not be read", server, err)

		return nil, nil, errors.New("Metrics are not available right now.")
	}

	cpuRows, err := u11MetricRows(bodies[0])
	if err != nil {
		return nil, nil, err
	}
	memoryRows, err := u11MetricRows(bodies[1])
	if err != nil {
		return nil, nil, err
	}
	memory := u11MapRows(memoryRows, "used", interval)
	for index := range memory {
		memory[index][1] = math.Round(memory[index][1]/1024/1024*100) / 100
	}

	return u11MapRows(cpuRows, "percent", interval), memory, nil
}

// metricsURL is getMetricsEndpoint() of a container.
func (s *U11Subject) metricsURL(metric, from string, interval int) string {
	query := "from=" + from
	if interval > 60 {
		query += fmt.Sprintf("&bucket_ms=%d", int(math.Ceil(float64(interval)/1000))*60_000)
	}

	return "http://localhost:8888/api/container/" + s.UUID + "/" + metric + "/history?" + query
}

// u11MetricRows decodes a Sentinel history body. An error object is the error
// of the page.
func u11MetricRows(body string) ([]map[string]any, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, errors.New("Metrics returned an empty response.")
	}
	if strings.Contains(body, "error") {
		var object map[string]any
		if json.Unmarshal([]byte(body), &object) == nil {
			message, _ := object["error"].(string)
			switch message {
			case "":
				message = "Something is not okay, are you okay?"
			case "Unauthorized":
				message = "Unauthorized, please check your metrics token or restart Sentinel to set a new token."
			}

			return nil, errors.New(message)
		}
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(body), &rows); err != nil {
		return []map[string]any{}, nil
	}

	return rows, nil
}

// u11MapRows is HasMetrics::mapRows(): [time, value] pairs, averaged per minute
// above a day, and downsampled above a thousand points.
func u11MapRows(rows []map[string]any, field string, interval int) [][2]float64 {
	points := make([][2]float64, 0, len(rows))
	for _, row := range rows {
		timestamp, _ := row["time"].(float64)
		value, _ := row[field].(float64)
		points = append(points, [2]float64{timestamp, value})
	}
	if interval > 24*60 {
		points = u11AveragePerMinute(points)
	}
	if interval > 60 && len(points) > 1000 {
		points = u11DownsampleLTTB(points, 1000)
	}

	return points
}

func u11AveragePerMinute(points [][2]float64) [][2]float64 {
	sums := map[int64]float64{}
	counts := map[int64]int{}
	for _, point := range points {
		key := int64(point[0]) / 60_000 * 60_000
		sums[key] += point[1]
		counts[key]++
	}
	keys := make([]int64, 0, len(sums))
	for key := range sums {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(left, right int) bool { return keys[left] < keys[right] })
	average := make([][2]float64, 0, len(keys))
	for _, key := range keys {
		average = append(average, [2]float64{float64(key), sums[key] / float64(counts[key])})
	}

	return average
}

// u11DownsampleLTTB is downsampleLTTB() of bootstrap/helpers/shared.php.
func u11DownsampleLTTB(points [][2]float64, threshold int) [][2]float64 {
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

	return append(sampled, points[length-1])
}
