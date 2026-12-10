package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/databases"
)

// U06Databases registers the database settings screens of task U-06 with the
// names that the PHP application uses: the general screen of a standalone
// database and its start, stop, restart, and save actions.
func U06Databases(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}",
			databases.U06Show).Name("project.database.configuration")
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}",
			databases.U06Update).Name("project.database.update")
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}/start",
			databases.U06Start)
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}/stop",
			databases.U06Stop)
		route.Post("/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}/restart",
			databases.U06Restart)
	})
}
