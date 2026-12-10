package routes

import (
	"go.laravel.com/routing"

	"app/handlers/services"
	"app/middleware"
)

// a12Services registers the service endpoints of task A-12. The controller
// split of the PHP application (services, their applications, their databases)
// becomes one handler package.
func a12Services(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	remove := middleware.APIAbility{Abilities: []string{"delete"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}

	v1.Get("/services", services.Index).Middleware(read)
	v1.Post("/services", services.Create).Middleware(write)
	v1.Get("/services/{uuid}", services.Show).Middleware(read)
	v1.Patch("/services/{uuid}", services.Update).Middleware(write)
	v1.Delete("/services/{uuid}", services.Destroy).Middleware(remove)
	v1.Post("/services/{uuid}/start", services.Deploy).Middleware(deploy)
	v1.Post("/services/{uuid}/restart", services.Restart).Middleware(deploy)
	v1.Post("/services/{uuid}/stop", services.Stop).Middleware(deploy)

	v1.Get("/services/{uuid}/applications", services.ApplicationsIndex).Middleware(read)
	v1.Get("/services/{uuid}/applications/{app_uuid}", services.ApplicationsShow).Middleware(read)
	v1.Patch("/services/{uuid}/applications/{app_uuid}", services.ApplicationsUpdate).Middleware(write)
	v1.Post("/services/{uuid}/applications/{app_uuid}/start", services.ApplicationsStart).Middleware(deploy)
	v1.Post("/services/{uuid}/applications/{app_uuid}/restart", services.ApplicationsRestart).Middleware(deploy)
	v1.Post("/services/{uuid}/applications/{app_uuid}/stop", services.ApplicationsStop).Middleware(deploy)

	v1.Get("/services/{uuid}/databases", services.DatabasesIndex).Middleware(read)
	v1.Get("/services/{uuid}/databases/{database_uuid}", services.DatabasesShow).Middleware(read)
	v1.Patch("/services/{uuid}/databases/{database_uuid}", services.DatabasesUpdate).Middleware(write)
	v1.Post("/services/{uuid}/databases/{database_uuid}/start", services.DatabasesStart).Middleware(deploy)
	v1.Post("/services/{uuid}/databases/{database_uuid}/restart", services.DatabasesRestart).Middleware(deploy)
	v1.Post("/services/{uuid}/databases/{database_uuid}/stop", services.DatabasesStop).Middleware(deploy)
}
