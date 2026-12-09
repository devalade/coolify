package routes

import (
	"os"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/middleware"
)

func API(route *routing.Router, cfg *config.Config) {
	route.Get("/version", version)

	// The REST API of Coolify lives under /api/v1, with the token checks of
	// the PHP application: a Sanctum token, its team, the instance API switch,
	// and the sensitive-data flags. A handler adds the ability it requires.
	v1 := route.Prefix("/v1").Middleware(
		middleware.APIAuthenticate{},
		middleware.APITokenTeam{},
		middleware.APIAllowed{},
		middleware.APISensitiveData{},
	)

	v1.Get("/version", coolifyVersion).Middleware(middleware.APIAbility{Abilities: []string{"read"}})

	// Task A-10: the databases create and read endpoints.
	apiA10Databases(v1)

	// Until the API wave registers the rest of the endpoints, an unknown v1
	// path still makes the token decision of its method before it answers 404.
	v1.Fallback(middleware.APINotFound)
}

// version is the scaffold endpoint of Laravel Go.
func version(*web.Request) *web.Response {
	return web.JSON(map[string]string{"laravel": laravel.Version})
}

// coolifyVersion answers GET /api/v1/version with the running Coolify version,
// as OtherController::version does. The production image sets COOLIFY_VERSION;
// the API fixtures pin it too. A-01 owns the real OtherController and replaces
// this with the version of config/constants.php.
func coolifyVersion(*web.Request) *web.Response {
	return web.Text(os.Getenv("COOLIFY_VERSION"))
}
