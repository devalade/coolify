package profile

import (
	"go.laravel.com/inertia"
	"go.laravel.com/web"
)

// U19Appearance answers GET /profile/appearance. The choices live in the
// browser, so the page has no data of its own.
func U19Appearance(r *web.Request) *web.Response {
	if _, denied := u19User(r); denied != nil {
		return denied
	}

	return inertia.Render("Profile/Appearance", inertia.Props{})
}
