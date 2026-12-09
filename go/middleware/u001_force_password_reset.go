package middleware

import (
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/web"

	"app/models"
)

// U001ForcePasswordReset sends a signed-in user who must change their password
// to the reset page, as CheckForcePasswordReset does. The page itself, the
// second factor, Livewire updates, and the logout POST stay reachable.
type U001ForcePasswordReset struct{}

// Handle redirects every other request of a user with force_password_reset set.
func (U001ForcePasswordReset) Handle(r *web.Request, next web.Next) *web.Response {
	// Webhook routes run without auth.Session, so no guard exists there.
	if auth.ID(r) == "" {
		return next(r)
	}

	user := models.CurrentUser(r.Context())
	if user == nil || !user.ForcePasswordReset {
		return next(r)
	}

	switch strings.TrimPrefix(r.URL.Path, "/") {
	case "force-password-reset", "two-factor-challenge", "livewire/update", "logout":
		return next(r)
	}

	return web.RedirectRoute("auth.force-password-reset")
}
