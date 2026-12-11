package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/inertia"
	laravelmiddleware "go.laravel.com/middleware"
	"go.laravel.com/routing"

	"app/handlers/runtimeui"
	"app/handlers/servers"
	"app/handlers/terminalui"
	"app/middleware"
	"app/models"
)

// U16Terminal registers the web terminal of task U-16 with the paths and names
// of the PHP routes. The terminal server (docker/coolify-terminal) keeps its
// JavaScript and calls these routes with the cookie of the browser: the auth
// routes answer who the user is and which hosts they may reach, the session
// routes hand out and check the SSH command, and the end route is its report.
func U16Terminal(route *routing.Router) {
	// The resource terminal tabs ask the terminal service for their tokens.
	runtimeui.U11IssueTerminalSession = terminalui.U16IssueForResource

	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		route.Middleware(middleware.U007CanAccessTerminal{}).Group(func(route *routing.Router) {
			route.Middleware(middleware.U006TeamWideAccess{}).Group(func(route *routing.Router) {
				route.Get("/terminal", terminalui.U16Index).Name("terminal")
				route.Get("/server/{server_uuid}/terminal", servers.U16Terminal).Name("server.command")
			})

			route.Post("/terminal/auth", terminalui.U16Auth).Name("terminal.auth")
			route.Post("/terminal/auth/ips", terminalui.U16AuthIPs).Name("terminal.auth.ips")
			route.Post("/terminal/session", terminalui.U16Session).Name("terminal.session")

			route.Get("/terminal/targets", terminalui.U16Targets)
			route.Get("/terminal/config", terminalui.U16Config)
			route.Post("/terminal/token", terminalui.U16Token)
		})

		// No page gates: the check uses the team of the server, and the user can
		// switch teams in another tab. The page middleware of a user with a forced
		// password reset or a team two-factor rule must not turn it into a redirect,
		// or the terminal server would read the answer as a revoked session.
		route.Without(
			middleware.U001ForcePasswordReset{},
			middleware.U006DecideWhatToDoWithUser{},
			middleware.U002RequireTeamTwoFactor{},
		).Post("/terminal/session/check", terminalui.U16SessionCheck).Name("terminal.session.check")
	})

	// Called by the terminal server when a PTY ends, also after a logout. The
	// secret session id authenticates it, so it has no browser session.
	route.Post("/terminal/session/end", terminalui.U16SessionEnd).
		Without(laravelauth.Session[models.User]{}, inertia.Middleware{}, laravelmiddleware.ValidateCSRFToken{}).
		Name("terminal.session.end")
}
