package middleware

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"
)

// u007QueryStats accumulates the database cost of one request.
type u007QueryStats struct {
	Queries int
	Total   time.Duration
	Slowest time.Duration
}

type u007QueryStatsKey struct{}

// U007ServerTiming is AddServerTimingHeaders: in local and dev it reports app
// and database cost in the W3C Server-Timing header so Chrome DevTools shows
// the server work per response.
type U007ServerTiming struct{}

// Handle measures the whole request, including the middleware inside it, and
// adds the metrics after the response is ready.
func (U007ServerTiming) Handle(r *web.Request, next web.Next) *web.Response {
	if !u007Config.ServerTiming {
		return next(r)
	}

	start := time.Now()
	stats := &u007QueryStats{}

	res := next(r.WithContext(context.WithValue(r, u007QueryStatsKey{}, stats)))
	total := time.Since(start)

	u007SetServerTiming(res, total, stats)

	return res
}

// U007QueryListener feeds the Server-Timing middleware. Requests without the
// middleware in their context cost one map lookup per query.
func U007QueryListener(ctx context.Context, query db.ExecutedQuery) {
	stats, ok := ctx.Value(u007QueryStatsKey{}).(*u007QueryStats)
	if !ok {
		return
	}

	stats.Queries++
	stats.Total += query.Duration
	if query.Duration > stats.Slowest {
		stats.Slowest = query.Duration
	}
}

func u007SetServerTiming(res *web.Response, total time.Duration, stats *u007QueryStats) {
	appMs := u007Milliseconds(total)
	dbMs := u007Milliseconds(stats.Total)
	phpMs := math.Round(max(0, appMs-dbMs)*100) / 100
	slowMs := u007Milliseconds(stats.Slowest)
	htmlBytes := len(res.Body)
	memoryMB := u007MemoryMB()

	res.Header.Set("Server-Timing", fmt.Sprintf(
		`app;desc="Total";dur=%.2f, `+
			`db;desc="Database (%d queries)";dur=%.2f, `+
			`php;desc="PHP (excl. DB)";dur=%.2f, `+
			`dbslow;desc="Slowest query";dur=%.2f, `+
			`queries;desc="Query count";dur=%d, `+
			`html;desc="Response bytes";dur=%d, `+
			`mem;desc="Peak memory (MB)";dur=%.2f`,
		appMs, stats.Queries, dbMs, phpMs, slowMs, stats.Queries, htmlBytes, memoryMB,
	))

	// Convenience mirrors for curl and non-DevTools clients.
	res.Header.Set("X-Debug-Memory-MB", fmt.Sprintf("%.2f", memoryMB))
	res.Header.Set("X-Debug-Query-Count", fmt.Sprint(stats.Queries))
	res.Header.Set("X-Debug-Html-Bytes", fmt.Sprint(htmlBytes))
}

func u007Milliseconds(duration time.Duration) float64 {
	return math.Round(float64(duration)/float64(time.Millisecond)*100) / 100
}

// u007MemoryMB reports the memory the process holds, the closest Go has to the
// peak PHP reports without tracking every allocation.
func u007MemoryMB() float64 {
	var memory runtime.MemStats
	runtime.ReadMemStats(&memory)

	return math.Round(float64(memory.Sys)/1024/1024*100) / 100
}
