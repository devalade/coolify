package routes

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/api/other"
	"app/middleware"
)

func API(route *routing.Router, cfg *config.Config) {
	route.Get("/version", version)
	route.Get("/health", other.Health)
	// The v1 healthcheck is public, as it is in the PHP route file: the
	// upgrade page reads it before anyone has a token.
	route.Prefix("/v1").Get("/health", other.Health)

	// The REST API of Coolify lives under /api/v1, with the token checks of
	// the PHP application: a Sanctum token, its team, the instance API switch,
	// and the sensitive-data flags. A handler adds the ability it requires.
	v1 := route.Prefix("/v1").Middleware(
		middleware.APIAuthenticate{},
		middleware.APITokenTeam{},
		middleware.APIAllowed{},
		middleware.APISensitiveData{},
	)

	v1.Get("/version", other.Version).Middleware(middleware.APIAbility{Abilities: []string{"read"}})

	A01(route, v1)

	// Until the API wave registers the rest of the endpoints, an unknown v1
	// path still makes the token decision of its method before it answers 404.
	v1.Fallback(middleware.APINotFound)
}

// version is the scaffold endpoint of Laravel Go.
func version(*web.Request) *web.Response {
	return web.JSON(map[string]string{"laravel": laravel.Version})
}
