package routes

import (
	"go.laravel.com/routing"

	authhandlers "app/handlers/auth"
)

// U004OAuth registers the OAuth routes of task U0-04 with the paths and names
// of App\Http\Controllers\OauthController, so the links of the login page and
// the callback URLs registered with each provider keep working during the
// move.
func U004OAuth(route *routing.Router) {
	route.Get("/auth/{provider}/redirect", authhandlers.U004OAuthRedirect).Name("auth.redirect")
	route.Get("/auth/{provider}/callback", authhandlers.U004OAuthCallback).Name("auth.callback")
}
