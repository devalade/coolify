package routes

import (
	"go.laravel.com/routing"

	"app/handlers/scheduledtasks"
	"app/middleware"
)

// a14Routes registers the scheduled task and storage backup endpoints of task
// A-14.
func a14Routes(v1 *routing.Router) {
	read := middleware.APIAbility{Abilities: []string{"read"}}
	write := middleware.APIAbility{Abilities: []string{"write"}}
	remove := middleware.APIAbility{Abilities: []string{"delete"}}
	deploy := middleware.APIAbility{Abilities: []string{"deploy"}}

	v1.Get("/applications/{uuid}/scheduled-tasks", scheduledtasks.ApplicationTasksIndex).Middleware(read)
	v1.Post("/applications/{uuid}/scheduled-tasks", scheduledtasks.ApplicationTaskCreate).Middleware(write)
	v1.Patch("/applications/{uuid}/scheduled-tasks/{task_uuid}", scheduledtasks.ApplicationTaskUpdate).Middleware(write)
	v1.Delete("/applications/{uuid}/scheduled-tasks/{task_uuid}", scheduledtasks.ApplicationTaskDelete).Middleware(remove)
	v1.Get("/applications/{uuid}/scheduled-tasks/{task_uuid}/executions", scheduledtasks.ApplicationTaskExecutions).Middleware(read)
	v1.Post("/applications/{uuid}/scheduled-tasks/{task_uuid}/execute", scheduledtasks.ApplicationTaskExecute).Middleware(deploy)

	v1.Get("/services/{uuid}/scheduled-tasks", scheduledtasks.ServiceTasksIndex).Middleware(read)
	v1.Post("/services/{uuid}/scheduled-tasks", scheduledtasks.ServiceTaskCreate).Middleware(write)
	v1.Patch("/services/{uuid}/scheduled-tasks/{task_uuid}", scheduledtasks.ServiceTaskUpdate).Middleware(write)
	v1.Delete("/services/{uuid}/scheduled-tasks/{task_uuid}", scheduledtasks.ServiceTaskDelete).Middleware(remove)
	v1.Get("/services/{uuid}/scheduled-tasks/{task_uuid}/executions", scheduledtasks.ServiceTaskExecutions).Middleware(read)
	v1.Post("/services/{uuid}/scheduled-tasks/{task_uuid}/execute", scheduledtasks.ServiceTaskExecute).Middleware(deploy)

	v1.Put("/applications/{uuid}/storages/{storage_uuid}/backups", scheduledtasks.ApplicationBackupUpsert).Middleware(write)
	v1.Post("/applications/{uuid}/storages/{storage_uuid}/backups/run", scheduledtasks.ApplicationBackupRun).Middleware(write, deploy)
	v1.Delete("/applications/{uuid}/storages/{storage_uuid}/backups", scheduledtasks.ApplicationBackupDestroy).Middleware(remove)

	v1.Put("/services/{uuid}/storages/{storage_uuid}/backups", scheduledtasks.ServiceBackupUpsert).Middleware(write)
	v1.Post("/services/{uuid}/storages/{storage_uuid}/backups/run", scheduledtasks.ServiceBackupRun).Middleware(write, deploy)
	v1.Delete("/services/{uuid}/storages/{storage_uuid}/backups", scheduledtasks.ServiceBackupDestroy).Middleware(remove)

	v1.Put("/databases/{uuid}/storages/{storage_uuid}/backups", scheduledtasks.DatabaseBackupUpsert).Middleware(write)
	v1.Post("/databases/{uuid}/storages/{storage_uuid}/backups/run", scheduledtasks.DatabaseBackupRun).Middleware(write, deploy)
	v1.Delete("/databases/{uuid}/storages/{storage_uuid}/backups", scheduledtasks.DatabaseBackupDestroy).Middleware(remove)
}
