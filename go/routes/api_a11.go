package routes

import (
	"go.laravel.com/routing"

	"app/handlers/databases"
	"app/middleware"
)

// apiA11Databases registers the database update, backup, and action endpoints
// of task A-11.
func apiA11Databases(route *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	deleteAbility := middleware.APIAbility{Abilities: []string{"delete"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}

	route.Patch("/databases/{uuid}", databases.A11Update).Middleware(write)

	route.Get("/databases/{uuid}/backups", databases.A11BackupList).Middleware(read)
	route.Post("/databases/{uuid}/backups", databases.A11BackupCreate).Middleware(write)
	route.Patch("/databases/{uuid}/backups/{scheduled_backup_uuid}", databases.A11BackupUpdate).Middleware(write)
	route.Delete("/databases/{uuid}/backups/{scheduled_backup_uuid}", databases.A11BackupDelete).Middleware(deleteAbility)
	route.Get("/databases/{uuid}/backups/{scheduled_backup_uuid}/executions", databases.A11BackupExecutionList).Middleware(read)
	route.Delete("/databases/{uuid}/backups/{scheduled_backup_uuid}/executions/{execution_uuid}", databases.A11BackupExecutionDelete).Middleware(deleteAbility)

	route.Post("/databases/{uuid}/start", databases.A11Start).Middleware(deploy)
	route.Post("/databases/{uuid}/stop", databases.A11Stop).Middleware(deploy)
	route.Post("/databases/{uuid}/restart", databases.A11Restart).Middleware(deploy)
}
