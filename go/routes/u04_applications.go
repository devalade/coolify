package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/applications"
)

// U04Applications registers the application configuration screens of task
// U-04: the general settings with the build and deploy fields, the source, and
// the advanced settings. The route names are the ones that the PHP application
// uses, so the breadcrumb and the redirects of other screens keep working.
func U04Applications(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		prefix := "/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}"
		route.Get(prefix, applications.U04General).Name("project.application.configuration")
		route.Post(prefix, applications.U04GeneralUpdate)

		route.Get(prefix+"/source", applications.U04Source).Name("project.application.source")
		route.Post(prefix+"/source", applications.U04SourceUpdate)
		route.Post(prefix+"/source/https-credential/delete", applications.U04SourceRemoveHTTPS)

		route.Get(prefix+"/advanced", applications.U04Advanced).Name("project.application.advanced")
		route.Post(prefix+"/advanced", applications.U04AdvancedUpdate)
	})
}
