package routes

import (
	"go.laravel.com/routing"

	"app/handlers/databases"
	"app/middleware"
)

// apiA11bDatabases registers the rest of the databases API of task A-11b:
// delete, move, migrate, clone, logs, environment variables, storages, tags,
// and the lifecycle actions that queue a real job.
func apiA11bDatabases(route *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	deleteAbility := middleware.APIAbility{Abilities: []string{"delete"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}
	readSensitive := middleware.APIAbility{Abilities: []string{"read:sensitive"}}

	route.Delete("/databases/{uuid}", databases.A11bDestroy).Middleware(deleteAbility)
	route.Get("/databases/{uuid}/logs", databases.A11bLogs).Middleware(readSensitive)

	route.Post("/databases/{uuid}/move", databases.A11bMove).Middleware(write)
	route.Post("/databases/{uuid}/migrate", databases.A11bMigrate).Middleware(write)
	route.Post("/databases/{uuid}/clone", databases.A11bClone).Middleware(write)

	route.Get("/databases/{uuid}/envs", databases.A11bEnvIndex).Middleware(read)
	route.Post("/databases/{uuid}/envs", databases.A11bEnvCreate).Middleware(write)
	route.Patch("/databases/{uuid}/envs/bulk", databases.A11bEnvBulk).Middleware(write)
	route.Patch("/databases/{uuid}/envs", databases.A11bEnvUpdate).Middleware(write)
	route.Delete("/databases/{uuid}/envs/{env_uuid}", databases.A11bEnvDestroy).Middleware(deleteAbility)

	route.Get("/databases/{uuid}/storages", databases.A11bStorageIndex).Middleware(read)
	route.Post("/databases/{uuid}/storages", databases.A11bStorageCreate).Middleware(write)
	route.Patch("/databases/{uuid}/storages", databases.A11bStorageUpdate).Middleware(write)
	route.Delete("/databases/{uuid}/storages/{storage_uuid}", databases.A11bStorageDestroy).Middleware(deleteAbility)

	route.Get("/databases/{uuid}/tags", databases.A11bTagIndex).Middleware(read)
	route.Post("/databases/{uuid}/tags", databases.A11bTagCreate).Middleware(write)
	route.Delete("/databases/{uuid}/tags/{tag_uuid}", databases.A11bTagDestroy).Middleware(deleteAbility)

	route.Post("/databases/{uuid}/start", databases.A11bStart).Middleware(deploy)
	route.Post("/databases/{uuid}/stop", databases.A11bStop).Middleware(deploy)
	route.Post("/databases/{uuid}/restart", databases.A11bRestart).Middleware(deploy)
}
