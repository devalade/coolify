package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/projectui"
	"app/handlers/reicons"
	"app/handlers/uploads"
)

// U27Uploads registers the chunked backup upload and the project icon routes
// with the paths and names of the PHP application.
func U27Uploads(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Post("/upload/backup/{databaseUuid}", uploads.U27Backup).Limits(uploads.U27RequestLimits).Timeout(uploads.U27UploadTimeout).Name("upload.backup")

		route.Get("/project/{project_uuid}/icon", projectui.U27IconShow).Name("project.icon")
		route.Post("/project/{project_uuid}/icon", projectui.U27IconStore).Name("project.icon.store")
		route.Delete("/project/{project_uuid}/icon", projectui.U27IconDestroy).Name("project.icon.destroy")
	})
}

// U27Bare registers the routes that need neither a session nor the redirects of
// the web group: the MCP endpoint of X-04 and the icon sprite. A shared cache
// must never see a session cookie on the sprite, and a password reset or
// two-factor redirect would break every icon.
func U27Bare(route *routing.Router, cfg *config.Config) {
	X04MCP(route, cfg)
	route.Get("/reicons.svg", reicons.U27Sprite).Name("reicons")
}
