package routes

import (
	"go.laravel.com/routing"

	"app/handlers/canvas"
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
}
