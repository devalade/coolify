package routes

import (
	"go.laravel.com/routing"

	"app/handlers/servers"
	"app/middleware"
)

// a05Routes registers the Sentinel, Cloudflare tunnel, and image scanning
// endpoints of task A-05.
//
// The Sentinel push is a webhook of the Sentinel container, which has no API
// token: it lives in a group of its own, and the token of the server settings is
// what it authenticates with.
func a05Routes(api *routing.Router, v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}

	v1.Get("/servers/{uuid}/sentinel", servers.A05ShowSentinel).Middleware(read)
	v1.Patch("/servers/{uuid}/sentinel", servers.A05UpdateSentinel).Middleware(write, deploy)

	v1.Get("/servers/{uuid}/cloudflare-tunnel", servers.A05ShowCloudflareTunnel).Middleware(read)
	v1.Patch("/servers/{uuid}/cloudflare-tunnel", servers.A05UpdateCloudflareTunnel).Middleware(write)
	v1.Post("/servers/{uuid}/cloudflare-tunnel/enable", servers.A05EnableCloudflareTunnel).Middleware(write)
	v1.Post("/servers/{uuid}/cloudflare-tunnel/disable", servers.A05DisableCloudflareTunnel).Middleware(write)

	v1.Get("/servers/{uuid}/image-scanning", servers.A05ShowImageScanning).Middleware(read)
	v1.Patch("/servers/{uuid}/image-scanning", servers.A05UpdateImageScanning).Middleware(write)

	api.Prefix("/v1").Post("/sentinel/push", servers.A05PushSentinel)
}
