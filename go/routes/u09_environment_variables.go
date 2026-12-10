package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/sharedenv"
)

// U09EnvironmentVariables registers the shared environment variable screens of
// task U-09 for an application, a service, and a standalone database. The route
// names are the ones that the PHP application uses.
func U09EnvironmentVariables(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		for _, target := range []struct {
			prefix string
			name   string
		}{
			{"/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}", "project.application.environment-variables"},
			{"/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}", "project.service.environment-variables"},
			{"/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}", "project.database.environment-variables"},
		} {
			prefix, name := target.prefix, target.name
			route.Get(prefix+"/environment-variables", sharedenv.U09EnvironmentVariables).Name(name)
			route.Post(prefix+"/environment-variables/add", sharedenv.U09AddVariable).Name(name + ".add")
			route.Post(prefix+"/environment-variables/update", sharedenv.U09UpdateVariable).Name(name + ".update")
			route.Post(prefix+"/environment-variables/delete", sharedenv.U09DeleteVariable).Name(name + ".delete")
			route.Post(prefix+"/environment-variables/lock", sharedenv.U09LockVariable).Name(name + ".lock")
			route.Post(prefix+"/environment-variables/settings", sharedenv.U09SaveSettings).Name(name + ".settings")
			route.Post(prefix+"/environment-variables/bulk", sharedenv.U09BulkSave).Name(name + ".bulk")

			route.Post(prefix+"/environment-variables/secret-manager", sharedenv.U09SecretManagerSelect).Name(name + ".secret-manager")
			route.Post(prefix+"/environment-variables/secret-manager/settings", sharedenv.U09SecretManagerSaveSettings).Name(name + ".secret-manager.settings")
			route.Post(prefix+"/environment-variables/secret-manager/remove", sharedenv.U09SecretManagerRemove).Name(name + ".secret-manager.remove")
			route.Post(prefix+"/environment-variables/secret-manager/keys", sharedenv.U09SecretManagerKeys).Name(name + ".secret-manager.keys")
			route.Post(prefix+"/environment-variables/secret-manager/reference", sharedenv.U09SecretManagerAddReference).Name(name + ".secret-manager.reference")
			route.Post(prefix+"/environment-variables/secret-manager/import", sharedenv.U09SecretManagerImport).Name(name + ".secret-manager.import")
		}
	})
}
