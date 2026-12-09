package routes

import (
	"os"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/secretsources"
	"app/handlers/sharedvariables"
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

	// Shared environment variables (A-15): a team, a project, an environment,
	// or a server owns a set of variables that its resources reference.
	v1.Get("/team/envs", sharedvariables.TeamIndex).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/team/envs", sharedvariables.TeamStore).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Patch("/team/envs/{env_id}", sharedvariables.TeamUpdate).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Delete("/team/envs/{env_id}", sharedvariables.TeamDestroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})

	v1.Get("/projects/{uuid}/envs", sharedvariables.ProjectIndex).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/projects/{uuid}/envs", sharedvariables.ProjectStore).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Patch("/projects/{uuid}/envs/{env_id}", sharedvariables.ProjectUpdate).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Delete("/projects/{uuid}/envs/{env_id}", sharedvariables.ProjectDestroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})

	v1.Get("/projects/{uuid}/environments/{environment_name_or_uuid}/envs", sharedvariables.EnvironmentIndex).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/projects/{uuid}/environments/{environment_name_or_uuid}/envs", sharedvariables.EnvironmentStore).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Patch("/projects/{uuid}/environments/{environment_name_or_uuid}/envs/{env_id}", sharedvariables.EnvironmentUpdate).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Delete("/projects/{uuid}/environments/{environment_name_or_uuid}/envs/{env_id}", sharedvariables.EnvironmentDestroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})

	v1.Get("/servers/{uuid}/envs", sharedvariables.ServerIndex).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/servers/{uuid}/envs", sharedvariables.ServerStore).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Patch("/servers/{uuid}/envs/{env_id}", sharedvariables.ServerUpdate).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Delete("/servers/{uuid}/envs/{env_id}", sharedvariables.ServerDestroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})

	// The secret manager source of an application, service, or database (A-15).
	for _, resourceType := range []string{"applications", "services", "databases"} {
		base := "/" + resourceType + "/{uuid}/secret-manager"
		v1.Get(base, secretsources.Show).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
		v1.Patch(base, secretsources.Update).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
		v1.Delete(base, secretsources.Destroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})
		v1.Get(base+"/keys", secretsources.Keys).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
		v1.Post(base+"/references", secretsources.StoreReference).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
		v1.Post(base+"/import", secretsources.StoreImport).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	}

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
