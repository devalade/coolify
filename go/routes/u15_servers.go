package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/servers"
	"app/middleware"
)

// U15Servers registers the server screens of task U-15 with the names that the
// PHP application uses: the security pages, the Docker registries of a server
// and of the team, the cloud provider token, and the remaining server pages.
// The team-wide gate of the PHP routes keeps a member whose grants cover only
// some projects out, as EnsureTeamWideAccess does.
func U15Servers(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/registries", servers.U15RegistriesOverview).Name("registries.index")
			route.Post("/registries/login", servers.U15MultiRegistryLogin)

			route.Get("/server/{server_uuid}/security", servers.U15SecurityIndex).Name("server.security")
			route.Post("/server/{server_uuid}/security/host-key/trust", servers.U15HostKeyTrust)
			route.Post("/server/{server_uuid}/security/host-key/reset", servers.U15HostKeyReset)
			route.Post("/server/{server_uuid}/security/host-key/check", servers.U15HostKeyCheck)
			route.Post("/server/{server_uuid}/security/host-key/mode", servers.U15HostKeyMode)
			route.Post("/server/{server_uuid}/security/terminal", servers.U15TerminalToggle)

			route.Get("/server/{server_uuid}/security/patches", servers.U15PatchesPage).Name("server.security.patches")
			route.Post("/server/{server_uuid}/security/patches/settings", servers.U15PatchesSettings)
			route.Post("/server/{server_uuid}/security/patches/check", servers.U15PatchesCheck)
			route.Post("/server/{server_uuid}/security/patches/auto", servers.U15PatchesAuto)
			route.Post("/server/{server_uuid}/security/patches/update", servers.U15PatchesUpdate)

			route.Get("/server/{server_uuid}/security/vulnerabilities", servers.U15VulnerabilitiesPage).Name("server.security.vulnerabilities")
			route.Get("/server/{server_uuid}/security/vulnerabilities/export", servers.U15VulnerabilitiesExport)
			route.Post("/server/{server_uuid}/security/vulnerabilities/scan", servers.U15VulnerabilitiesScan)
			route.Post("/server/{server_uuid}/security/vulnerabilities/update", servers.U15VulnerabilitiesUpdate)

			route.Get("/server/{server_uuid}/registries", servers.U15RegistriesPage).Name("server.registries")
			route.Post("/server/{server_uuid}/registries/login", servers.U15RegistryLogin)
			route.Post("/server/{server_uuid}/registries/test", servers.U15RegistryTest)
			route.Post("/server/{server_uuid}/registries/logout", servers.U15RegistryLogout)

			route.Get("/server/{server_uuid}/cloud-provider-token", servers.U15CloudTokenShow).Name("server.cloud-provider-token")
			route.Post("/server/{server_uuid}/cloud-provider-token/assign", servers.U15CloudTokenAssign)
			route.Post("/server/{server_uuid}/cloud-provider-token/validate", servers.U15CloudTokenValidate)

			route.Get("/server/{server_uuid}/advanced", servers.U15AdvancedPage).Name("server.advanced")
			route.Post("/server/{server_uuid}/advanced", servers.U15AdvancedSave)

			route.Get("/server/{server_uuid}/swarm", servers.U15SwarmPage).Name("server.swarm")
			route.Post("/server/{server_uuid}/swarm", servers.U15SwarmSave)

			route.Get("/server/{server_uuid}/danger", servers.U15DangerPage).Name("server.delete")
			route.Post("/server/{server_uuid}/danger", servers.U15DangerDelete)

			route.Get("/server/{server_uuid}/destinations", servers.U15DestinationsPage).Name("server.destinations")
			route.Post("/server/{server_uuid}/destinations", servers.U15DestinationStore)

			route.Get("/server/{server_uuid}/docker-cleanup", servers.U15DockerCleanupPage).Name("server.docker-cleanup")
			route.Post("/server/{server_uuid}/docker-cleanup/settings", servers.U15DockerCleanupSave)
			route.Post("/server/{server_uuid}/docker-cleanup/run", servers.U15DockerCleanupRun)

			route.Get("/server/{server_uuid}/images", servers.U15DockerImagesPage).Name("server.docker-images")
			route.Post("/server/{server_uuid}/images/delete", servers.U15DockerImageDelete)
		})
	})
}
