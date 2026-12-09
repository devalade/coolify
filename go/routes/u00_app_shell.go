package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/appshell"
)

// U00AppShell registers the routes of the U-00 application shell. The page
// routes live behind the auth middleware, as the PHP layout does; the welcome
// page of the scaffold stays public at /welcome.
func U00AppShell(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Get("/", appshell.U00Dashboard).Name("dashboard")
		route.Get("/deployments", appshell.U00Deployments).Name("app-shell.deployments")
		route.Get("/search", appshell.U00Search).Name("app-shell.search")
		route.Post("/help", appshell.U00HelpStore).Name("app-shell.help")
		route.Post("/upgrade", appshell.U00UpgradeStore).Name("app-shell.upgrade")
		route.Post("/team", appshell.U00TeamStore).Name("app-shell.team.store")
		route.Get("/whats-new", appshell.U00WhatsNewShow).Name("app-shell.whats-new")
		route.Post("/whats-new/read", appshell.U00WhatsNewStore).Name("app-shell.whats-new.read")
	})
}
