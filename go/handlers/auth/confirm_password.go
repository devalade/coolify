package auth

import (
	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

// u001ConfirmRequest is the password confirmation form of a secure area.
type u001ConfirmRequest struct {
	Password string `json:"password"`
}

func (f *u001ConfirmRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Password, rule.Required, auth.CurrentPassword))
}

// ConfirmPasswordShow answers GET /user/confirm-password.
func ConfirmPasswordShow(r *web.Request) *web.Response {
	return inertia.Render("auth/ConfirmPassword")
}

// ConfirmPasswordStore answers POST /user/confirm-password and remembers the
// confirmation for three hours, as Laravel's RequirePassword middleware reads
// it.
func ConfirmPasswordStore(r *web.Request) *web.Response {
	if _, err := r.Validate[u001ConfirmRequest](); err != nil {
		return web.Fail(err)
	}

	r.Session().Put(u001PasswordConfirmedKey, date.Now(r).Unix())

	return auth.RedirectIntended(homePath)
}
