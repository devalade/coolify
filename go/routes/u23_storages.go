package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/s3ui"
	"app/middleware"
)

// U23Storages registers the backup storage pages with the names that the PHP
// application uses. The team-wide gate keeps a member whose grants cover only
// some projects out, as the access.team-wide middleware does.
func U23Storages(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/storages", s3ui.Index).Name("storage.index")
			route.Post("/storages", s3ui.Store).Name("storage.store")
			route.Get("/storages/{storage_uuid}", s3ui.Show).Name("storage.show")
			route.Get("/storages/{storage_uuid}/danger", s3ui.Danger).Name("storage.danger")
			route.Get("/storages/{storage_uuid}/resources", s3ui.Resources).Name("storage.resources")
			route.Patch("/storages/{storage_uuid}", s3ui.Update).Name("storage.update")
			route.Delete("/storages/{storage_uuid}", s3ui.Destroy).Name("storage.destroy")
			route.Post("/storages/{storage_uuid}/test", s3ui.Test).Name("storage.test")
			route.Post("/storages/{storage_uuid}/reset-host-key", s3ui.ResetHostKey).Name("storage.reset-host-key")
			route.Post("/storages/{storage_uuid}/schedules/{kind}/{schedule_uuid}/move", s3ui.MoveSchedule).Name("storage.schedule.move")
			route.Post("/storages/{storage_uuid}/schedules/{kind}/{schedule_uuid}/disable", s3ui.DisableSchedule).Name("storage.schedule.disable")
		})
	})
}
