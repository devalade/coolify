package routes

// X-04c: the REST routes that the MCP action table calls. The routes mirror the
// PHP paths so the MCP table reaches the same handlers as /api/v1.

import (
	"go.laravel.com/routing"

	"app/handlers/applications"
	"app/handlers/databases"
	"app/handlers/services"
	"app/middleware"
)

func x04cRoutes(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	sensitive := middleware.APIAbility{Abilities: []string{"read:sensitive"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	remove := middleware.APIAbility{Abilities: []string{"delete"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}

	// Applications.
	v1.Delete("/applications/{uuid}", applications.X04cDelete).Middleware(remove)
	v1.Post("/applications/{uuid}/clone", applications.X04cClone).Middleware(write)
	v1.Post("/applications/{uuid}/move", applications.X04cMove).Middleware(write)
	v1.Get("/applications/{uuid}/destinations", applications.X04cDestinations).Middleware(read)
	v1.Post("/applications/{uuid}/destinations", applications.X04cDestinationAdd).Middleware(write)
	v1.Delete("/applications/{uuid}/destinations/{destination_uuid}", applications.X04cDestinationRemove).Middleware(remove)
	v1.Get("/applications/{uuid}/rollback-images", applications.X04cRollbackImages).Middleware(read)
	v1.Post("/applications/{uuid}/rollback", applications.X04cRollback).Middleware(deploy)
	v1.Get("/applications/{uuid}/previews/{pull_request_id}/logs", applications.X04cPreviewLogs).Middleware(sensitive)
	v1.Patch("/applications/{uuid}/previews/{pull_request_id}", applications.X04cPreviewUpdate).Middleware(write)
	v1.Delete("/applications/{uuid}/previews/{pull_request_id}", applications.X04cPreviewDelete).Middleware(remove)
	v1.Get("/applications/{uuid}/storages", applications.X04cStorageIndex).Middleware(read)
	v1.Post("/applications/{uuid}/storages", applications.X04cStorageCreate).Middleware(write)
	v1.Patch("/applications/{uuid}/storages", applications.X04cStorageUpdate).Middleware(write)
	v1.Delete("/applications/{uuid}/storages/{storage_uuid}", applications.X04cStorageDestroy).Middleware(remove)
	v1.Get("/applications/{uuid}/tags", applications.X04cTagIndex).Middleware(read)
	v1.Post("/applications/{uuid}/tags", applications.X04cTagCreate).Middleware(write)
	v1.Delete("/applications/{uuid}/tags/{tag_uuid}", applications.X04cTagDestroy).Middleware(remove)

	// Services.
	v1.Post("/services/{uuid}/move", services.X04cMove).Middleware(write)
	v1.Post("/services/{uuid}/clone", services.X04cClone).Middleware(write)
	v1.Get("/services/{uuid}/envs", services.X04cEnvIndex).Middleware(read)
	v1.Post("/services/{uuid}/envs", services.X04cEnvCreate).Middleware(write)
	v1.Patch("/services/{uuid}/envs/bulk", services.X04cEnvBulk).Middleware(write)
	v1.Patch("/services/{uuid}/envs", services.X04cEnvUpdate).Middleware(write)
	v1.Delete("/services/{uuid}/envs/{env_uuid}", services.X04cEnvDestroy).Middleware(remove)
	v1.Get("/services/{uuid}/storages", services.X04cStorageIndex).Middleware(read)
	v1.Post("/services/{uuid}/storages", services.X04cStorageCreate).Middleware(write)
	v1.Patch("/services/{uuid}/storages", services.X04cStorageUpdate).Middleware(write)
	v1.Delete("/services/{uuid}/storages/{storage_uuid}", services.X04cStorageDestroy).Middleware(remove)
	v1.Get("/services/{uuid}/tags", services.X04cTagIndex).Middleware(read)
	v1.Post("/services/{uuid}/tags", services.X04cTagCreate).Middleware(write)
	v1.Delete("/services/{uuid}/tags/{tag_uuid}", services.X04cTagDestroy).Middleware(remove)
	v1.Post("/services/{uuid}/databases/{database_uuid}/imports", services.X04cServiceImportCreate).Middleware(write)
	v1.Get("/services/{uuid}/databases/{database_uuid}/imports/{activity_id}", services.X04cServiceImportShow).Middleware(read)

	// Databases.
	v1.Post("/databases/{uuid}/imports", databases.X04cImportCreate).Middleware(write)
	v1.Get("/databases/{uuid}/imports/{activity_id}", databases.X04cImportShow).Middleware(read)
}
