package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/servers"
	"app/middleware"
)

// U14Servers registers the proxy, Sentinel and analytics screens of task U-14
// with the names of the PHP routes.
func U14Servers(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/server/{server_uuid}/proxy", servers.U14Proxy).Name("server.proxy")
			route.Get("/server/{server_uuid}/proxy/configuration", servers.U14ProxyConfiguration)
			route.Post("/server/{server_uuid}/proxy", servers.U14ProxySave)
			route.Post("/server/{server_uuid}/proxy/settings", servers.U14ProxySave)
			route.Post("/server/{server_uuid}/proxy/reset", servers.U14ProxyReset)
			route.Post("/server/{server_uuid}/proxy/reset-error-page", servers.U14ProxyResetErrorPage)
			route.Post("/server/{server_uuid}/proxy/switch", servers.U14ProxySwitch)
			route.Post("/server/{server_uuid}/proxy/restart", servers.U14ProxyRestart)

			route.Get("/server/{server_uuid}/proxy/certificates", servers.U14ProxyCertificates).Name("server.proxy.certificates")
			route.Get("/server/{server_uuid}/proxy/certificates/data", servers.U14ProxyCertificateData)
			route.Post("/server/{server_uuid}/proxy/certificates/delete", servers.U14ProxyCertificateDelete)
			route.Post("/server/{server_uuid}/proxy/certificates/delete-unused", servers.U14ProxyCertificateDeleteUnused)
			route.Post("/server/{server_uuid}/proxy/certificates/backups/restore", servers.U14ProxyAcmeRestore)
			route.Post("/server/{server_uuid}/proxy/certificates/backups/delete", servers.U14ProxyAcmeDelete)

			route.Get("/server/{server_uuid}/proxy/dynamic", servers.U14ProxyDynamic).Name("server.proxy.dynamic-confs")
			route.Get("/server/{server_uuid}/proxy/dynamic/data", servers.U14ProxyDynamicData)
			route.Post("/server/{server_uuid}/proxy/dynamic", servers.U14ProxyDynamicSave)
			route.Post("/server/{server_uuid}/proxy/dynamic/delete", servers.U14ProxyDynamicDelete)

			route.Get("/server/{server_uuid}/proxy/logs", servers.U14ProxyLogs).Name("server.proxy.logs")
			route.Get("/server/{server_uuid}/proxy/logs/data", servers.U14ProxyLogsData)

			route.Get("/server/{server_uuid}/sentinel", servers.U14Sentinel).Name("server.sentinel")
			route.Get("/server/{server_uuid}/sentinel/status", servers.U14SentinelStatus)
			route.Post("/server/{server_uuid}/sentinel", servers.U14SentinelSave)
			route.Post("/server/{server_uuid}/sentinel/restart", servers.U14SentinelRestart)
			route.Post("/server/{server_uuid}/sentinel/token", servers.U14SentinelToken)
			route.Post("/server/{server_uuid}/sentinel/defaults", servers.U14SentinelDefaults)
			route.Get("/server/{server_uuid}/sentinel/logs", servers.U14SentinelLogs).Name("server.sentinel.logs")
			route.Get("/server/{server_uuid}/sentinel/logs/data", servers.U14SentinelLogsData)

			route.Get("/server/{server_uuid}/analytics", servers.U14Analytics).Name("server.analytics")
			route.Post("/server/{server_uuid}/analytics/toggle", servers.U14AnalyticsToggle)
			route.Post("/server/{server_uuid}/analytics/settings", servers.U14AnalyticsSettings)
		})
	})
}
