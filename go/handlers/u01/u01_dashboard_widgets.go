package u01

import (
	"time"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/sentinel"
	"app/models"
)

// U01TrafficSummary is the dashboard traffic panel.
type U01TrafficSummary struct {
	Overview           *sentinel.Overview      `json:"overview"`
	LatencyApproximate bool                    `json:"latencyApproximate"`
	UniquesApproximate bool                    `json:"uniquesApproximate"`
	Series             []sentinel.SeriesBucket `json:"series"`
	Servers            int                     `json:"servers"`
}

// U01DashboardTraffic answers GET /dashboard/traffic, the deferred panel of the
// dashboard. It returns a null overview when no server answered.
func U01DashboardTraffic(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return web.JSON(U01TrafficSummary{Series: []sentinel.SeriesBucket{}})
	}
	wide, err := u01CoversWholeTeam(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !wide {
		return web.Fail(&u01HTTPError{status: 403, message: "This action is unauthorized."})
	}
	rangeKey := u01Range(r.URL.Query().Get("range"))

	servers, err := u01TeamServers(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	targets := make([]models.Server, 0, len(servers))
	for _, server := range servers {
		if server.IsTrafficAnalyticsEnabled() {
			targets = append(targets, server)
		}
	}
	summary := U01TrafficSummary{Series: []sentinel.SeriesBucket{}, Servers: len(targets)}
	if len(targets) == 0 {
		return web.JSON(summary)
	}

	from, to := sentinel.RangeWindowAt(time.Now(), rangeKey)
	aggregator := sentinel.NewTrafficAggregator(nil)
	for index := range targets {
		client := u01TrafficClient(r.Context(), &targets[index])
		overview, err := client.Overview(r.Context(), nil, from, to)
		if err != nil {
			continue
		}
		aggregator.AddOverview(overview)
		series, err := client.Series(r.Context(), nil, rangeKey)
		if err != nil {
			continue
		}
		aggregator.AddSeries(series)
	}

	if !aggregator.HasOverview() {
		return web.JSON(summary)
	}
	merged := aggregator.Overview()
	summary.Overview = &merged.Overview
	summary.LatencyApproximate = merged.LatencyApproximate
	summary.UniquesApproximate = merged.UniquesApproximate
	summary.Series = aggregator.Series()

	return web.JSON(summary)
}

// U01ServerMetrics is the CPU and memory history of one server card.
type U01ServerMetrics struct {
	CPU    []sentinel.SeriesPoint `json:"cpu"`
	Memory []sentinel.SeriesPoint `json:"memory"`
}

// U01DashboardServerMetrics answers GET /dashboard/server-metrics/{uuid}.
func U01DashboardServerMetrics(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return web.JSON(U01ServerMetrics{CPU: []sentinel.SeriesPoint{}, Memory: []sentinel.SeriesPoint{}})
	}
	wide, err := u01CoversWholeTeam(r, user, teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !wide {
		return web.Fail(&u01HTTPError{status: 403, message: "This action is unauthorized."})
	}

	server, err := model.Query[models.Server]().WhereEq("uuid", r.PathValue("uuid")).With("settings").First(r.Context())
	if err != nil {
		return u01NotFound("Server not found.")
	}
	if server.TeamID != teamID || !server.IsMetricsEnabled() || !server.IsFunctional() {
		return web.JSON(U01ServerMetrics{CPU: []sentinel.SeriesPoint{}, Memory: []sentinel.SeriesPoint{}})
	}

	client := u01MetricsClient(r.Context(), &server)
	return web.JSON(U01ServerMetrics{
		CPU:    client.History(r.Context(), "cpu", "24h"),
		Memory: client.History(r.Context(), "memory", "24h"),
	})
}
