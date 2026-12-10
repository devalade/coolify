package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/u01"
	"app/middleware"
)

// U01Pages registers the U-01 screens: the dashboard widgets, the fleet
// metrics page, the analytics page, the activity monitor poll and the two
// canvases. The dashboard itself is the route U-00 registers at "/", whose
// handler now renders the U-01 page.
func U01Pages(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/dashboard/deployments", u01.U01DeploymentsRefresh).Name("dashboard.deployments")
		route.Get("/dashboard/traffic", u01.U01DashboardTraffic).Name("dashboard.traffic")
		route.Get("/dashboard/server-metrics/{uuid}", u01.U01DashboardServerMetrics).Name("dashboard.server-metrics")
		route.Post("/dashboard/stars/{id}", u01.U01Unstar).Name("dashboard.stars.destroy")
		route.Post("/dashboard/stars/order", u01.U01ReorderStars).Name("dashboard.stars.order")
		route.Get("/activity/{id}", u01.U01Activity).Name("activity.show")

		teamWide := route.Middleware(middleware.U006TeamWideAccess{})
		teamWide.Get("/dashboard/canvas", u01.U01DashboardCanvas).Name("dashboard.canvas")
		teamWide.Get("/metrics", u01.U01Metrics).Name("metrics")
		teamWide.Post("/metrics/enable", u01.U01MetricsEnable).Name("metrics.enable")
		teamWide.Get("/metrics/data", u01.U01MetricsData).Name("metrics.data")
		teamWide.Get("/analytics", u01.U01Analytics).Name("analytics")
		teamWide.Get("/analytics/data", u01.U01AnalyticsData).Name("analytics.data")
		teamWide.Get("/server/{server_uuid}/analytics", u01.U01Analytics).Name("server.analytics")
		teamWide.Get("/canvas", u01.U01DeployCanvas).Name("deploy-canvas")
	})
}
