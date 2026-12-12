package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/servers"
	"app/middleware"
)

// U13Servers registers the server screens of task U-13 with the names that the
// PHP application uses: the list, the "connect a server" form, the server page
// that hosts the private key and CA certificate screens, and their actions.
// The team-wide gate of the PHP routes keeps a member whose grants cover only
// some projects out, as EnsureTeamWideAccess does.
func U13Servers(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/servers", servers.U13Index).Name("server.index")
			route.Get("/servers/new", servers.U13CreatePage).Name("server.create")
			route.Get("/servers/new/{type}", servers.U13CreatePage).Name("server.create.type")
			route.Get("/servers/new/{type}/{token_uuid}", servers.U13CreatePage).Name("server.create.token")
			route.Post("/servers", servers.U13Store).Name("server.store")
			route.Post("/servers/new/hetzner/{token_uuid}", servers.U13bHetznerStore).Name("server.create.hetzner.store")
			route.Post("/servers/new/digital-ocean/{token_uuid}", servers.U13bDigitalOceanStore).Name("server.create.digital-ocean.store")
			route.Post("/servers/new/vultr/{token_uuid}", servers.U13cVultrStore).Name("server.create.vultr.store")
			route.Post("/servers/new/hostinger/{token_uuid}", servers.U13cHostingerStore).Name("server.create.hostinger.store")
			route.Post("/servers/keys", servers.U13PrivateKeyStore).Name("server.private-key.store")
			route.Post("/servers/keys/generate", servers.U13PrivateKeyGenerate).Name("server.private-key.generate")

			route.Get("/server/{server_uuid}", servers.U13Show).Name("server.show")
			route.Post("/server/{server_uuid}/validate", servers.U13Validate)

			route.Get("/server/{server_uuid}/private-key", servers.U13PrivateKeyShow).Name("server.private-key")
			route.Post("/server/{server_uuid}/private-key", servers.U13PrivateKeyUpdate)
			route.Post("/server/{server_uuid}/private-key/check", servers.U13PrivateKeyCheck)

			route.Get("/server/{server_uuid}/ca-certificate", servers.U13CaCertificateShow).Name("server.ca-certificate")
			route.Post("/server/{server_uuid}/ca-certificate", servers.U13CaCertificateStore)
			route.Post("/server/{server_uuid}/ca-certificate/regenerate", servers.U13CaCertificateRegenerate)
		})
	})
}
