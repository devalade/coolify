package routes

import (
	"go.laravel.com/routing"

	"app/handlers/api/other"
	"app/handlers/applications"
	"app/handlers/services"
	"app/handlers/uploads"
	"app/middleware"
)

// a21bRoutes registers the routes that the OpenAPI parity check (A-21) found
// missing: the logs of applications, services and their containers, the
// application start, the application and service migrate, the backup uploads
// of databases, and the GET requests that PHP answers with 405 and
// "Allow: POST" because the action moved to POST.
func a21bRoutes(v1 *routing.Router) {
	write := middleware.APIAbility{Abilities: []string{"write"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}
	readSensitive := middleware.APIAbility{Abilities: []string{"read:sensitive"}}

	v1.Get("/applications/{uuid}/logs", applications.Logs).Middleware(readSensitive)
	v1.Post("/applications/{uuid}/start", applications.Start).Middleware(deploy)
	v1.Post("/applications/{uuid}/migrate", applications.Migrate).Middleware(write)

	v1.Get("/services/{uuid}/logs", services.Logs).Middleware(readSensitive)
	v1.Post("/services/{uuid}/migrate", services.Migrate).Middleware(write)
	v1.Get("/services/{uuid}/applications/{app_uuid}/logs", services.ApplicationsLogs).Middleware(readSensitive)
	v1.Post("/services/{uuid}/applications/{app_uuid}/logs", services.ApplicationsLogs).Middleware(readSensitive)
	v1.Get("/services/{uuid}/databases/{database_uuid}/logs", services.DatabasesLogs).Middleware(readSensitive)

	v1.Post("/databases/{uuid}/imports/uploads", uploads.A21bDatabaseUpload).
		Middleware(write).
		Limits(uploads.U27RequestLimits).
		Timeout(uploads.U27UploadTimeout)
	v1.Post("/services/{uuid}/databases/{database_uuid}/imports/uploads", uploads.A21bServiceDatabaseUpload).
		Middleware(write).
		Limits(uploads.U27RequestLimits).
		Timeout(uploads.U27UploadTimeout)

	postRequired := func(path string, ability middleware.APIAbility) {
		v1.Get(path, other.PostRequired).Middleware(ability)
	}
	postRequired("/deploy", deploy)
	postRequired("/servers/{uuid}/validate", write)
	for _, resource := range []string{
		"/applications/{uuid}",
		"/databases/{uuid}",
		"/services/{uuid}",
		"/services/{uuid}/applications/{app_uuid}",
	} {
		for _, action := range []string{"/start", "/restart", "/stop"} {
			postRequired(resource+action, deploy)
		}
	}
}
