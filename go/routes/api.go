package routes

import (
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/handlers/api/other"
	"app/handlers/instanceemail"
	"app/handlers/notifications"
	"app/handlers/projects"
	"app/handlers/s3storages"
	"app/handlers/secretsources"
	"app/handlers/servers"
	"app/handlers/sharedvariables"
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

	// Projects and the environments inside them (task A-02). The catch-all
	// environment route comes after the fixed /environments routes; the router
	// prefers a fixed segment over a parameter.
	v1.Get("/projects", projects.Index).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/projects", projects.Store).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Get("/projects/{uuid}", projects.Show).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/projects/{uuid}", projects.Update).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Delete("/projects/{uuid}", projects.Destroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})
	v1.Get("/projects/{uuid}/environments", projects.EnvironmentsIndex).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/projects/{uuid}/environments", projects.EnvironmentStore).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Patch("/projects/{uuid}/environments/{environment_name_or_uuid}", projects.EnvironmentUpdate).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Delete("/projects/{uuid}/environments/{environment_name_or_uuid}", projects.EnvironmentDestroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})
	v1.Get("/projects/{uuid}/{environment_name_or_uuid}", projects.EnvironmentShow).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	// Backup storages (A-16).
	v1.Get("/s3-storages", s3storages.Index).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/s3-storages", s3storages.Store).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Get("/s3-storages/{uuid}", s3storages.Show).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/s3-storages/{uuid}", s3storages.Update).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Delete("/s3-storages/{uuid}", s3storages.Destroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})
	v1.Post("/s3-storages/{uuid}/validate", s3storages.Validate).Middleware(middleware.APIAbility{Abilities: []string{"write"}})

	// Notification settings (A-16).
	v1.Get("/notifications/email", notifications.Email).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/notifications/email", notifications.UpdateEmail).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Get("/notifications/discord", notifications.Discord).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/notifications/discord", notifications.UpdateDiscord).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Get("/notifications/slack", notifications.Slack).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/notifications/slack", notifications.UpdateSlack).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Get("/notifications/telegram", notifications.Telegram).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/notifications/telegram", notifications.UpdateTelegram).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Get("/notifications/pushover", notifications.Pushover).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/notifications/pushover", notifications.UpdatePushover).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Get("/notifications/webhook", notifications.Webhook).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/notifications/webhook", notifications.UpdateWebhook).Middleware(middleware.APIAbility{Abilities: []string{"write"}})

	// Instance email settings (A-16).
	v1.Get("/settings/email", instanceemail.Show).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Patch("/settings/email", instanceemail.Update).Middleware(middleware.APIAbility{Abilities: []string{"write:sensitive"}})
	a07Applications(v1)
	a08Applications(v1)
	a12Services(v1)
	a21bRoutes(v1)
	// Servers. A-03 owns ServersController; the rest of the server subsystem
	// is A-04, A-05, and A-06.
	v1.Get("/servers", servers.Index).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Get("/servers/{uuid}", servers.Show).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Get("/servers/{uuid}/domains", servers.Domains).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Get("/servers/{uuid}/resources", servers.Resources).Middleware(middleware.APIAbility{Abilities: []string{"read"}})
	v1.Post("/servers", servers.Store).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Patch("/servers/{uuid}", servers.Update).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Delete("/servers/{uuid}", servers.Destroy).Middleware(middleware.APIAbility{Abilities: []string{"delete"}})
	v1.Post("/servers/{uuid}/validate", servers.Validate).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	v1.Post("/servers/{uuid}/host-key/reset", servers.ResetHostKey).Middleware(middleware.APIAbility{Abilities: []string{"write"}})
	a04Routes(v1)
	a05Routes(route, v1)
	a06Routes(v1)
	a17GitSources(v1)
	a18CloudProviders(v1)
	a19Routes(v1)
	a13Routes(v1)
	a14Routes(v1)
	a09Deployments(v1)

	// Task A-10: the databases create and read endpoints.
	apiA10Databases(v1)
	// Task A-11: the database update, backup, and action endpoints.
	apiA11Databases(v1)
	// Task A-11b: the rest of the databases API.
	apiA11bDatabases(v1)
	// Task X-04c: the routes behind the MCP action table.
	x04cRoutes(v1)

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
