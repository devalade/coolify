package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/servers"
	"app/middleware"
)

// U15bServers registers the server screens of task U-15b with the names of the
// PHP routes: the resources and unmanaged containers, the log drains, the
// metrics, the GitHub runners with their Sysbox status, the transfer with its
// finish list, the Cloudflare tunnel, the validation checkpoints, and the old
// security links.
func U15bServers(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/server/{server_uuid}/resources", servers.U15Resources).Name("server.resources")
			route.Post("/server/{server_uuid}/resources/unmanaged/{container}/{action}", servers.U15ResourcesContainerAction)

			route.Get("/server/{server_uuid}/log-drains", servers.U15LogDrains).Name("server.log-drains")
			route.Post("/server/{server_uuid}/log-drains", servers.U15LogDrainsSave)
			route.Post("/server/{server_uuid}/log-drains/instant", servers.U15LogDrainsInstant)
			route.Post("/server/{server_uuid}/log-drains/type", servers.U15LogDrainsToggle)

			route.Get("/server/{server_uuid}/metrics", servers.U15Metrics).Name("server.metrics")
			route.Get("/server/{server_uuid}/metrics/data", servers.U15MetricsData)
			route.Post("/server/{server_uuid}/metrics/settings", servers.U15MetricsSave)
			route.Post("/server/{server_uuid}/metrics/toggle", servers.U15MetricsToggle)

			route.Get("/server/{server_uuid}/github-runners", servers.U15GithubRunners).Name("server.github-runners")
			route.Post("/server/{server_uuid}/github-runners", servers.U15GithubRunnersSave)
			route.Post("/server/{server_uuid}/github-runners/toggle", servers.U15GithubRunnersToggle)
			route.Post("/server/{server_uuid}/github-runners/executions/{execution_id}/cancel", servers.U15GithubRunnersCancel)
			route.Post("/server/{server_uuid}/github-runners/sysbox", servers.U15bSysbox)
			route.Post("/server/{server_uuid}/github-runners/sysbox/install", servers.U15bSysboxInstall)

			route.Get("/server/{server_uuid}/transfer", servers.U15Transfer).Name("server.transfer")
			route.Post("/server/{server_uuid}/transfer/migrate", servers.U15TransferMigrate)
			route.Post("/server/{server_uuid}/transfer/back", servers.U15TransferBack)
			route.Post("/server/{server_uuid}/transfer/finish/check", servers.U15TransferFinishCheck)
			route.Post("/server/{server_uuid}/transfer/finish/fix", servers.U15TransferFinishFix)
			route.Post("/server/{server_uuid}/transfer/finish/done", servers.U15TransferFinishDone)
			route.Post("/server/{server_uuid}/transfer/finish/complete", servers.U15TransferFinishComplete)
			route.Post("/server/{server_uuid}/transfer/finish/refresh", servers.U15TransferFinishRefresh)

			route.Get("/server/{server_uuid}/cloudflare-tunnel", servers.U15CloudflareTunnel).Name("server.cloudflare-tunnel")
			route.Post("/server/{server_uuid}/cloudflare-tunnel/toggle", servers.U15CloudflareTunnelToggle)
			route.Post("/server/{server_uuid}/cloudflare-tunnel/manual", servers.U15CloudflareTunnelManual)
			route.Post("/server/{server_uuid}/cloudflare-tunnel/automated", servers.U15CloudflareTunnelAutomated)
			route.Post("/server/{server_uuid}/cloudflare-tunnel/update", servers.U15CloudflareTunnelUpdate)
			route.Post("/server/{server_uuid}/cloudflare-tunnel/api", servers.U15CloudflareTunnelAPI)
			route.Post("/server/{server_uuid}/cloudflare-tunnel/replace-dns", servers.U15CloudflareTunnelReplace)

			route.Get("/server/{server_uuid}/validate", servers.U15Validate).Name("server.validate")
			route.Post("/server/{server_uuid}/validate/run", servers.U15ValidateRun)

			// Old security sub pages. Links in sent notifications still use them.
			route.Get("/server/{server_uuid}/security/terminal-access", servers.U15LegacySecurityRedirect).Name("server.security.terminal-access")
			route.Get("/server/{server_uuid}/security/host-key", servers.U15LegacySecurityRedirect).Name("server.security.host-key")
			route.Get("/server/{server_uuid}/security/image-scanning", servers.U15LegacySecurityRedirect).Name("server.security.image-scanning")
		})
	})
}
