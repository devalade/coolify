package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/applications"
	"app/handlers/databases"
	"app/handlers/runtimeui"
	"app/handlers/serviceui"
	"app/middleware"
)

// U11Shared registers the runtime screens of task U-11 for an application, a
// standalone database and a service: logs, terminal, metrics and traffic. The
// route names match the PHP application, so old links and redirects keep
// working. The terminal screens sit behind the terminal access gate, as in PHP.
func U11Shared(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		application := "/project/{project_uuid}/environment/{environment_uuid}/application/{application_uuid}"
		route.Get(application+"/logs", applications.U11ApplicationLogs).Name("project.application.logs")
		route.Get(application+"/metrics", applications.U11ApplicationMetrics).Name("project.application.metrics")
		route.Get(application+"/analytics", applications.U11ApplicationAnalytics).Name("project.application.analytics")
		u11DataRoutes(route, application, applications.U11ApplicationSubject, true, true)

		databasePath := "/project/{project_uuid}/environment/{environment_uuid}/database/{database_uuid}"
		route.Get(databasePath+"/logs", databases.U11DatabaseLogs).Name("project.database.logs")
		route.Get(databasePath+"/metrics", databases.U11DatabaseMetrics).Name("project.database.metrics")
		u11DataRoutes(route, databasePath, databases.U11DatabaseSubject, true, false)

		service := "/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}"
		route.Get(service+"/logs", serviceui.U11ServiceLogs).Name("project.service.logs")
		route.Get(service+"/analytics", serviceui.U11ServiceAnalytics).Name("project.service.analytics")
		u11DataRoutes(route, service, serviceui.U11ServiceSubject, false, true)

		route.Middleware(middleware.U007CanAccessTerminal{}).Group(func(route *routing.Router) {
			route.Get(application+"/terminal", applications.U11ApplicationTerminal).Name("project.application.command")
			route.Get(databasePath+"/terminal", databases.U11DatabaseTerminal).Name("project.database.command")
			route.Get(service+"/terminal", serviceui.U11ServiceTerminal).Name("project.service.command")

			route.Get(application+"/files", applications.U10bApplicationFiles).Name("project.application.files")
			route.Get(databasePath+"/files", databases.U10bDatabaseFiles).Name("project.database.files")
			route.Get(service+"/files", serviceui.U10bServiceFiles).Name("project.service.files")
			files := func(base string, load runtimeui.U11Loader) {
				route.Get(base+"/files/state", runtimeui.U10bFilesStateOf(load))
				route.Post(base+"/files/mkdir", runtimeui.U10bMakeDirectory(load))
				route.Post(base+"/files/create", runtimeui.U10bCreateFile(load))
				route.Post(base+"/files/chmod", runtimeui.U10bChmod(load))
				route.Post(base+"/files/rename", runtimeui.U10bRename(load))
				route.Post(base+"/files/delete", runtimeui.U10bDelete(load))
				route.Post(base+"/files/read", runtimeui.U10bRead(load))
				route.Post(base+"/files/save", runtimeui.U10bSave(load)).Limits(runtimeui.U10bSaveLimits)
				route.Post(base+"/files/upload", runtimeui.U10bUpload(load)).Limits(runtimeui.U10bUploadLimits).Timeout(runtimeui.U10bUploadTimeout)
				route.Post(base+"/files/download", runtimeui.U10bDownloadPrepare(load))
				route.Get(base+"/files/download/{token}", runtimeui.U10bDownloadStream(load)).Timeout(runtimeui.U10bUploadTimeout)
				route.Get(base+"/files/download-status/{id}", runtimeui.U10bDownloadStatus(load))
			}
			files(application, applications.U11ApplicationSubject)
			files(databasePath, databases.U11DatabaseSubject)
			files(service, serviceui.U11ServiceSubject)

			terminal := func(base string, load runtimeui.U11Loader) {
				route.Get(base+"/terminal/containers", runtimeui.U11TerminalContainers(load))
				route.Post(base+"/terminal/session", runtimeui.U11TerminalSession(load))
			}
			terminal(application, applications.U11ApplicationSubject)
			terminal(databasePath, databases.U11DatabaseSubject)
			terminal(service, serviceui.U11ServiceSubject)
		})
	})
}

// u11DataRoutes registers the JSON endpoints that the logs, metrics and traffic
// screens poll.
func u11DataRoutes(route *routing.Router, base string, load runtimeui.U11Loader, metrics, traffic bool) {
	route.Get(base+"/logs/containers", runtimeui.U11LogsContainers(load))
	route.Get(base+"/logs/data", runtimeui.U11LogsData(load))
	route.Post(base+"/logs/timestamps", runtimeui.U11LogsTimestamps(load))
	if metrics {
		route.Get(base+"/metrics/data", runtimeui.U11MetricsData(load))
	}
	if traffic {
		route.Get(base+"/analytics/data", runtimeui.U11TrafficData(load))
	}
}
