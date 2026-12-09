package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	passkeyhandlers "app/handlers/passkeys"
	"app/middleware"
)

// U003Passkeys registers the passkey routes of task U0-03 with the paths and
// names of the Laravel passkeys package, so the browser code of the PHP
// application works against this stack.
func U003Passkeys(route *routing.Router) {
	route.Middleware(middleware.U003ConfigurePasskeys{}).Group(func(route *routing.Router) {
		route.Middleware(laravelauth.RedirectIfAuthenticated{}).Group(func(route *routing.Router) {
			route.Get("/passkeys/login/options", passkeyhandlers.LoginOptions).Name("passkey.login-options")
			route.Post("/passkeys/login", passkeyhandlers.Login).Name("passkey.login")
		})

		route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
			route.Get("/passkeys/confirm/options", passkeyhandlers.ConfirmOptions).Name("passkey.confirm-options")
			route.Post("/passkeys/confirm", passkeyhandlers.Confirm).Name("passkey.confirm")

			route.Middleware(middleware.U001RequirePassword{}).Group(func(route *routing.Router) {
				route.Get("/user/passkeys/options", passkeyhandlers.RegistrationOptions).Name("passkey.registration-options")
				route.Post("/user/passkeys", passkeyhandlers.Store).Name("passkey.store")
			})

			route.Delete("/user/passkeys/{passkey}", passkeyhandlers.Destroy).Name("passkey.destroy")
		})
	})
}
