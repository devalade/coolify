package routes

import (
	"go.laravel.com/routing"

	"app/handlers/api/security"
	"app/handlers/applications"
	"app/handlers/canvas"
	"app/handlers/databases"
	"app/handlers/deploy"
	"app/handlers/destinations"
	"app/handlers/gitsources"
	"app/handlers/projects"
	"app/handlers/servers"
	"app/handlers/services"
	"app/middleware"
)

// A20Canvas registers the canvas API the deploy canvas calls with the browser
// session, as routes/web.php registers it: the session bridge builds the token,
// and api.ability and access.team-wide then run per route.
func A20Canvas(route *routing.Router) {
	group := route.Prefix("/canvas/api").
		Middleware(middleware.A20CanvasSession{}, middleware.APISensitiveData{})

	read := middleware.A20CanvasAbility{Abilities: []string{"read"}}
	write := middleware.A20CanvasAbility{Abilities: []string{"write"}}

	group.Get("/projects/canvas", canvas.A20ProjectsCanvas).Middleware(read)
	group.Patch("/projects/canvas/positions", canvas.A20ProjectsUpdatePositions).Middleware(write)
	group.Get("/projects/{uuid}/canvas", canvas.A20ProjectCanvas).Middleware(read)
	group.Get("/projects/{uuid}/environments/{environment_name_or_uuid}/canvas", canvas.A20EnvironmentCanvas).Middleware(read)
	group.Patch("/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/positions", canvas.A20EnvironmentUpdatePositions).Middleware(write)
	group.Post("/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links", canvas.A20EnvironmentStoreLink).Middleware(write)
	group.Patch("/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links/{link_uuid}", canvas.A20EnvironmentUpdateLink).Middleware(write)
	group.Delete("/projects/{uuid}/environments/{environment_name_or_uuid}/canvas/links/{link_uuid}", canvas.A20EnvironmentDestroyLink).Middleware(write)

	group.Get("/tags/canvas", canvas.A20TagsCanvas).Middleware(middleware.A20CanvasTeamWide{}, read)
	group.Post("/tags/canvas/links", canvas.A20TagsStoreLink).Middleware(middleware.A20CanvasTeamWide{}, write)
	group.Delete("/tags/canvas/links/{link_id}", canvas.A20TagsDestroyLink).Middleware(middleware.A20CanvasTeamWide{}, write)

	group.Get("/shared-variables/team/canvas", canvas.A20SharedVariablesCanvas).Middleware(middleware.A20CanvasTeamWide{}, read)
	group.Post("/shared-variables/team/canvas/links", canvas.A20SharedVariablesStoreLink).Middleware(middleware.A20CanvasTeamWide{}, write)
	group.Delete("/shared-variables/team/canvas/links/{link_id}", canvas.A20SharedVariablesDestroyLink).Middleware(middleware.A20CanvasTeamWide{}, write)
	scoped := group.Where("scope", routing.In("project", "environment", "server"))
	scoped.Get("/shared-variables/{scope}/{uuid}/canvas", canvas.A20SharedVariablesCanvas).Middleware(read)
	scoped.Post("/shared-variables/{scope}/{uuid}/canvas/links", canvas.A20SharedVariablesStoreLink).Middleware(write)
	scoped.Delete("/shared-variables/{scope}/{uuid}/canvas/links/{link_id}", canvas.A20SharedVariablesDestroyLink).Middleware(write)

	group.Get("/servers/canvas", canvas.A20ServersCanvas).Middleware(middleware.A20CanvasTeamWide{}, read)
	group.Patch("/servers/canvas/positions", canvas.A20ServersUpdatePositions).Middleware(middleware.A20CanvasTeamWide{}, write)
	group.Get("/dashboard/canvas", canvas.A20DashboardCanvas).Middleware(middleware.A20CanvasTeamWide{}, read)
	group.Patch("/dashboard/canvas/positions", canvas.A20ServersUpdatePositions).Middleware(middleware.A20CanvasTeamWide{}, write)
	group.Get("/servers/{uuid}/canvas", canvas.A20ServerCanvas).Middleware(middleware.A20CanvasTeamWide{}, read)

	a20DeployCanvasRoutes(group, read, write)
}

// a20DeployCanvasRoutes registers the API controllers the deploy canvas calls
// with the browser session, as routes/web.php lists them: the pickers of the
// steps (projects, environments, servers, networks, GitHub apps, keys), the
// create endpoints of every resource type, the settings and variables the
// later steps patch, and the deploy and its log. The handlers are the ones of
// /api/v1; only the ability check differs (A20CanvasAbility).
//
// The Environment variables step creates its variables one by one with POST
// .../envs. PHP's canvas calls PATCH .../envs/bulk, which reads the items with
// $request->get('data') and so answers 400 "Bulk data is required." to a JSON
// body (the A-08 fixtures record it): that step never worked on PHP.
func a20DeployCanvasRoutes(group *routing.Router, read, write middleware.A20CanvasAbility) {
	deployAbility := middleware.A20CanvasAbility{Abilities: []string{"deploy"}}
	teamWide := middleware.A20CanvasTeamWide{}

	group.Get("/projects", projects.Index).Middleware(read)
	group.Post("/projects", projects.Store).Middleware(write)
	group.Get("/projects/{uuid}/environments", projects.EnvironmentsIndex).Middleware(read)
	group.Post("/projects/{uuid}/environments", projects.EnvironmentStore).Middleware(write)

	group.Get("/servers", servers.Index).Middleware(teamWide, read)
	group.Get("/servers/{server_uuid}/destinations", destinations.ServerIndex).Middleware(teamWide, read)
	group.Get("/github-apps", gitsources.GithubIndex).Middleware(teamWide, read)
	group.Get("/github-apps/{github_app_id}/repositories", gitsources.GithubRepositories).Middleware(teamWide, read)
	group.Get("/github-apps/{github_app_id}/repositories/{owner}/{repo}/branches", gitsources.GithubBranches).Middleware(teamWide, read)
	group.Get("/security/keys", security.Index).Middleware(teamWide, read)

	group.Post("/applications/public", applications.StorePublic).Middleware(write)
	group.Post("/applications/private-github-app", applications.StorePrivateGithubApp).Middleware(write)
	group.Post("/applications/private-deploy-key", applications.StorePrivateDeployKey).Middleware(write)
	group.Post("/applications/dockerfile", applications.StoreDockerfile).Middleware(write)
	group.Post("/applications/dockerimage", applications.StoreDockerImage).Middleware(write)
	group.Get("/applications/{uuid}", applications.Show).Middleware(read)
	group.Patch("/applications/{uuid}", applications.Update).Middleware(write)
	group.Post("/applications/{uuid}/envs", applications.CreateEnv).Middleware(write)

	group.Post("/services", services.Create).Middleware(write)
	group.Post("/services/{uuid}/envs", services.X04cEnvCreate).Middleware(write)

	for _, engine := range []databases.A10Engine{
		databases.A10Postgresql,
		databases.A10Mysql,
		databases.A10Mariadb,
		databases.A10Mongodb,
		databases.A10Redis,
		databases.A10Clickhouse,
		databases.A10Dragonfly,
		databases.A10Keydb,
		databases.A10Sqlite,
	} {
		group.Post("/databases/"+string(engine), databases.A10Store(engine)).Middleware(write)
	}

	group.Post("/deploy", deploy.Deploy).Middleware(deployAbility)
	group.Get("/deployments/{uuid}", deploy.Show).Middleware(read)
}
