package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/adminui"
	"app/handlers/dev"
	"app/handlers/starui"
	"app/handlers/tagsui"
	"app/middleware"
)

// U26Pages registers the admin page, the tag pages, the star button and the
// development previews with the paths and names of routes/web.php.
//
// The previews exist only when APP_ENV is local or testing, as in PHP. The
// admin handlers check the instance (Cloud or development) and the user
// themselves, because a root team admin who is not user 0 gets a 403, not a
// redirect.
func U26Pages(route *routing.Router, cfg *config.Config) {
	if cfg.App.Env == "local" || cfg.App.Env == "testing" {
		route.Get("/__livewire-request-failure", dev.U26FailurePreview).Name("dev.livewire-request-failure-preview")
		route.Post("/__livewire-request-failure/{status}", dev.U26Fail)
		route.Get("/__exception", dev.U26Exception).Name("dev.exception-preview")
		route.Get("/__error/{code}", dev.U26Error).Name("dev.error-preview")
	}

	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/admin", adminui.U26Index).Name("admin.index")
		route.Post("/admin/users/{id}/switch", adminui.U26SwitchUser).Name("admin.switch-user")
		route.Post("/admin/back", adminui.U26Back).Name("admin.back")

		route.Post("/stars/toggle", starui.U26Toggle).Name("stars.toggle")

		route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
			route.Get("/canvas/tags", tagsui.U26Canvas).Name("tags.canvas")
			route.Get("/tags", tagsui.U26Index).Name("tags.show")
			route.Post("/tags", tagsui.U26Store).Name("tags.store")
			route.Get("/tags/{tagName}", tagsui.U26Show).Name("tags.show.tag")
			route.Delete("/tags/{tagName}", tagsui.U26Destroy).Name("tags.destroy")
			route.Post("/tags/{tagName}/redeploy", tagsui.U26Redeploy).Name("tags.redeploy")
			route.Post("/tags/{tagName}/resources/{uuid}/toggle", tagsui.U26Toggle).Name("tags.toggle")
		})
	})
}
