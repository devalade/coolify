package routes

import (
	"time"

	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/databases"
)

// U07Databases registers the backup and import screens of a standalone
// database with the paths that the PHP application uses.
func U07Databases(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		base := "/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}"

		route.Get(base+"/backups", databases.U07Index).Name("project.database.backup.index")
		route.Post(base+"/backups", databases.U07ScheduleCreate)
		route.Post(base+"/backups/update", databases.U07ScheduleUpdate)
		route.Post(base+"/backups/toggle", databases.U07ScheduleToggle)
		route.Post(base+"/backups/run", databases.U07ScheduleRun)
		route.Post(base+"/backups/delete", databases.U07ScheduleDelete)
		route.Post(base+"/backups/executions/delete", databases.U07ExecutionDelete)
		route.Post(base+"/backups/executions/cleanup", databases.U07ExecutionCleanup)
		route.Post(base+"/backups/import/check", databases.U07ImportCheck).Timeout(time.Minute)
		route.Post(base+"/backups/import", databases.U07Import).Timeout(databases.U07ImportTimeout)

		route.Get("/download/backup/{executionId}", databases.U07BackupDownload).Name("download.backup")
	})
}
