package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/sharedui"
	"app/middleware"
)

// U23SharedVariables registers the shared variable pages with the paths and
// names of routes/web.php. Team and server variables sit behind the team-wide
// gate, as in PHP; project and environment variables follow the access level
// on the project or environment, which the handlers check.
func U23SharedVariables(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Prefix("/shared-variables").Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/", sharedui.Overview).Name("shared-variables.index")
			route.Get("/team", sharedui.Team).Name("shared-variables.team.index")
			route.Get("/team/canvas", sharedui.TeamCanvas).Name("shared-variables.team.canvas")
			route.Post("/team/variables", sharedui.TeamStore).Name("shared-variables.team.store")
			route.Post("/team/variables/bulk", sharedui.TeamBulk).Name("shared-variables.team.bulk")
			route.Patch("/team/variables/{variable_id}", sharedui.TeamUpdate).Name("shared-variables.team.update")
			route.Delete("/team/variables/{variable_id}", sharedui.TeamDestroy).Name("shared-variables.team.destroy")

			route.Get("/servers", sharedui.Servers).Name("shared-variables.server.index")
			route.Get("/server/{server_uuid}", sharedui.Server).Name("shared-variables.server.show")
			route.Get("/server/{server_uuid}/canvas", sharedui.ServerCanvas).Name("shared-variables.server.canvas")
			route.Post("/server/{server_uuid}/variables", sharedui.ServerStore).Name("shared-variables.server.store")
			route.Post("/server/{server_uuid}/variables/bulk", sharedui.ServerBulk).Name("shared-variables.server.bulk")
			route.Patch("/server/{server_uuid}/variables/{variable_id}", sharedui.ServerUpdate).Name("shared-variables.server.update")
			route.Delete("/server/{server_uuid}/variables/{variable_id}", sharedui.ServerDestroy).Name("shared-variables.server.destroy")
		})

		route.Get("/projects", sharedui.Projects).Name("shared-variables.project.index")
		route.Get("/project/{project_uuid}", sharedui.Project).Name("shared-variables.project.show")
		route.Get("/project/{project_uuid}/canvas", sharedui.ProjectCanvas).Name("shared-variables.project.canvas")
		route.Post("/project/{project_uuid}/variables", sharedui.ProjectStore).Name("shared-variables.project.store")
		route.Post("/project/{project_uuid}/variables/bulk", sharedui.ProjectBulk).Name("shared-variables.project.bulk")
		route.Patch("/project/{project_uuid}/variables/{variable_id}", sharedui.ProjectUpdate).Name("shared-variables.project.update")
		route.Delete("/project/{project_uuid}/variables/{variable_id}", sharedui.ProjectDestroy).Name("shared-variables.project.destroy")

		route.Get("/environments", sharedui.Environments).Name("shared-variables.environment.index")
		env := "/environments/project/{project_uuid}/environment/{environment_uuid}"
		route.Get(env, sharedui.Environment).Name("shared-variables.environment.show")
		route.Get(env+"/canvas", sharedui.EnvironmentCanvas).Name("shared-variables.environment.canvas")
		route.Post(env+"/variables", sharedui.EnvironmentStore).Name("shared-variables.environment.store")
		route.Post(env+"/variables/bulk", sharedui.EnvironmentBulk).Name("shared-variables.environment.bulk")
		route.Patch(env+"/variables/{variable_id}", sharedui.EnvironmentUpdate).Name("shared-variables.environment.update")
		route.Delete(env+"/variables/{variable_id}", sharedui.EnvironmentDestroy).Name("shared-variables.environment.destroy")
	})
}
