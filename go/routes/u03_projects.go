package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/projectui"
)

// U03Projects registers the U-03 project screens: the list, a project and its
// environments, their settings, the resources of an environment, and the
// new-resource wizard.
func U03Projects(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/projects", projectui.U03Index).Name("project.index")
		route.Post("/projects", projectui.U03Store).Name("project.store")

		route.Get("/project/{project_uuid}", projectui.U03Show).Name("project.show")
		route.Get("/project/{project_uuid}/edit", projectui.U03Edit).Name("project.edit")
		route.Post("/project/{project_uuid}/edit", projectui.U03EditStore).Name("project.update")
		route.Post("/project/{project_uuid}/delete", projectui.U03Destroy).Name("project.destroy")

		route.Get("/project/{project_uuid}/environment/{environment_uuid}", projectui.U03Resources).Name("project.resource.index")
		route.Get("/project/{project_uuid}/environment/{environment_uuid}/new", projectui.U03Create).Name("project.resource.create")
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/new", projectui.U03TypeStore).Name("project.resource.type")
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/new/server", projectui.U03ServerStore).Name("project.resource.server")
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/new/destination", projectui.U03DestinationStore).Name("project.resource.destination")
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/new/store", projectui.U03ResourceStore).Name("project.resource.store")

		route.Get("/project/{project_uuid}/environment/{environment_uuid}/edit", projectui.U03EnvironmentEdit).Name("project.environment.edit")
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/edit", projectui.U03EnvironmentUpdate).Name("project.environment.update")
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/delete", projectui.U03EnvironmentDestroy).Name("project.environment.destroy")
		route.Post("/project/{project_uuid}/environments", projectui.U03EnvironmentStore).Name("project.environment.store")
	})
}
