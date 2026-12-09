package auth

import (
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/hash"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// u001PasswordUpdateRequest is the change-password form of a profile page.
type u001PasswordUpdateRequest struct {
	CurrentPassword string `json:"current_password"`
	Password        string `json:"password"`
}

func (f *u001PasswordUpdateRequest) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f,
		rule.Field(&f.CurrentPassword, rule.Required,
			auth.CurrentPassword.Message("The provided password does not match your current password.")),
		rule.Field(&f.Password, rule.Required, u001PasswordRule(r), hash.Password, rule.Confirmed),
	), nil
}

// PasswordUpdate answers PUT /user/password, as UpdateUserPassword does.
func PasswordUpdate(r *web.Request) *web.Response {
	form, err := r.ValidateIn[u001PasswordUpdateRequest]("updatePassword")
	if err != nil {
		return web.Fail(err)
	}

	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}

	if err := auth.UpdatePassword(r, form.Password); err != nil {
		return web.Fail(fmt.Errorf("update the password of user %d: %w", user.ID, err))
	}

	audit.LogRequest(r, "ui.user.password_changed", u001PasswordChangedContext(user), models.AuditLevelInfo)

	return web.Back().With("status", "Password updated.")
}
