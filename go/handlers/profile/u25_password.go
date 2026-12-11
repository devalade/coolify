package profile

import (
	"go.laravel.com/web"

	apphash "app/internal/auth/hash"
	"app/models"
)

// U25AsksPassword is !shouldSkipPasswordConfirmation(): whether a billing
// dialog asks for the account password.
func U25AsksPassword(r *web.Request, user *models.User) (bool, error) {
	return u19AsksPassword(r, user, true)
}

// U25CheckPassword is the Hash::check of the billing actions: it returns a
// response when the password is wrong, and nil when none is asked or it matches.
// The wrong-password text is the one the PHP billing actions return.
func U25CheckPassword(r *web.Request, user *models.User, password string) *web.Response {
	asks, err := u19AsksPassword(r, user, true)
	if err != nil {
		return web.Fail(err)
	}
	if !asks {
		return nil
	}
	if password == "" || user.Password == nil || !apphash.Verify(password, *user.Password) {
		return web.Invalid("password", "Invalid password.")
	}

	return nil
}
