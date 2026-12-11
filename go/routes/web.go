package routes

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/dev"
	"app/handlers/welcome"
)

func Web(route *routing.Router, cfg *config.Config) {
	route.Get("/welcome", welcome.Show)

	if cfg.App.Env == "local" {
		route.Get("/dev/kit", dev.Kit)
	}

	U00AppShell(route)
	U01Pages(route)
	U02Boarding(route)
	U03Projects(route)
	U04Applications(route)
	U05Applications(route)
	U08Services(route)
	U09EnvironmentVariables(route)
	U001Auth(route)
	U002TwoFactor(route)
	U003Passkeys(route)
	U004OAuth(route)
	U006Teams(route)
	U13Servers(route)
	U06Databases(route)
	U07Databases(route)
	U10Shared(route)
	U11Shared(route)
	U12Shared(route)
	U14Servers(route)
	U15Servers(route)
	U15bServers(route)
	U16Terminal(route)
	U17Security(route)
	U17BSecurity(route)
	U18Team(route)
	U18BInvitations(route)
	U19Profile(route)
	U20Settings(route)
	U21Notifications(route)
	U22Sources(route)
	U23Storages(route)
	U23SharedVariables(route)
	U23Destinations(route)
	U26Pages(route, cfg)
	U27Uploads(route)
	U24ImageScan(route)
	U25Subscription(route)
	H05Webhooks(route)
	H01Webhooks(route)
	H02Webhooks(route)
	H03Webhooks(route)
	H04Webhooks(route)

	A20Canvas(route)

	route.Fallback(func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})
}
