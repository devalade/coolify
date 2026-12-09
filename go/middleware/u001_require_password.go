package middleware

import (
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/models"
)

// u001PasswordConfirmedKey is the session key of the last password
// confirmation, as Laravel's RequirePassword middleware stores it.
const u001PasswordConfirmedKey = "auth.password_confirmed_at"

// u001PasswordTimeout is config('auth.password_timeout'): three hours.
const u001PasswordTimeout = 3 * time.Hour

// U001RequirePassword is the password.confirm middleware: a signed-in user must
// have confirmed their password within three hours of opening a secure area.
type U001RequirePassword struct{}

// Handle sends a user without a recent confirmation to the password.confirm
// page.
func (U001RequirePassword) Handle(r *web.Request, next web.Next) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}
	if !u001RequiresPasswordConfirmation(r, user) {
		return next(r)
	}

	confirmed, ok := r.Session().Value[float64](u001PasswordConfirmedKey)
	if ok && date.Now(r).Sub(time.Unix(int64(confirmed), 0)) <= u001PasswordTimeout {
		return next(r)
	}

	return web.RedirectRoute("password.confirm")
}

// u001RequiresPasswordConfirmation is User::requiresPasswordConfirmation: the
// account has a password and no linked OAuth identity.
func u001RequiresPasswordConfirmation(r *web.Request, user *models.User) bool {
	if !user.HasPassword() {
		return false
	}

	linked, err := db.Table("oauth_identities").WhereEq("user_id", user.ID).Exists(r)
	if err != nil {
		return true
	}

	return !linked
}
