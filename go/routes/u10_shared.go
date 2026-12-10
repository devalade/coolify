package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/applications"
	"app/handlers/databases"
	"app/handlers/serviceui"
)

// U10Shared registers the shared resource screens of task U-10: the persistent
// storage page of an application and a standalone database, the maintenance
// page of an application and a service, and the container file browser. The
// route names match the PHP application so old links and redirects keep
// working.
func U10Shared(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		application := "/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}"
		route.Get(application+"/persistent-storage", applications.U10ApplicationStorages).Name("project.application.persistent-storage")
		route.Post(application+"/persistent-storage/volumes", applications.U10ApplicationVolumeCreate)
		route.Post(application+"/persistent-storage/volumes/{storage_uuid}", applications.U10ApplicationVolumeUpdate)
		route.Post(application+"/persistent-storage/volumes/{storage_uuid}/delete", applications.U10ApplicationVolumeDelete)
		route.Post(application+"/persistent-storage/files", applications.U10ApplicationFileCreate)
		route.Post(application+"/persistent-storage/files/{storage_uuid}", applications.U10ApplicationFileUpdate)
		route.Post(application+"/persistent-storage/files/{storage_uuid}/delete", applications.U10ApplicationFileDelete)
		route.Post(application+"/persistent-storage/host-files", applications.U10ApplicationHostFileCreate)
		route.Post(application+"/persistent-storage/directories", applications.U10ApplicationDirectoryCreate)

		route.Get(application+"/maintenance", applications.U10ApplicationMaintenance).Name("project.application.maintenance")
		route.Post(application+"/maintenance/toggle", applications.U10ApplicationMaintenanceToggle)
		route.Post(application+"/maintenance/page", applications.U10ApplicationMaintenanceSave)
		route.Post(application+"/maintenance/page/reset", applications.U10ApplicationMaintenanceReset)

		databasePath := "/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}"
		route.Get(databasePath+"/persistent-storage", databases.U10DatabaseStorages).Name("project.database.persistent-storage")
		route.Post(databasePath+"/persistent-storage/volumes", databases.U10DatabaseVolumeCreate)
		route.Post(databasePath+"/persistent-storage/volumes/{storage_uuid}", databases.U10DatabaseVolumeUpdate)
		route.Post(databasePath+"/persistent-storage/volumes/{storage_uuid}/delete", databases.U10DatabaseVolumeDelete)
		route.Post(databasePath+"/persistent-storage/files", databases.U10DatabaseFileCreate)
		route.Post(databasePath+"/persistent-storage/files/{storage_uuid}", databases.U10DatabaseFileUpdate)
		route.Post(databasePath+"/persistent-storage/files/{storage_uuid}/delete", databases.U10DatabaseFileDelete)
		route.Post(databasePath+"/persistent-storage/host-files", databases.U10DatabaseHostFileCreate)
		route.Post(databasePath+"/persistent-storage/directories", databases.U10DatabaseDirectoryCreate)

		service := "/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}"
		route.Get(service+"/maintenance", serviceui.U10ServiceMaintenance).Name("project.service.maintenance")
		route.Post(service+"/maintenance/toggle", serviceui.U10ServiceMaintenanceToggle)
		route.Post(service+"/maintenance/page", serviceui.U10ServiceMaintenanceSave)
		route.Post(service+"/maintenance/page/reset", serviceui.U10ServiceMaintenanceReset)
	})
}
