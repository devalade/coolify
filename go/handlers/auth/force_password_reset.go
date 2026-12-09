package auth

import (
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// u001ForceResetRequest is the form of an invited user who must choose a
// password.
type u001ForceResetRequest struct {
	Email    string `json:"email" transform:"lowercase"`
	Password string `json:"password"`
}

func (f *u001ForceResetRequest) Rules(r *web.Request) (validation.Rules, error) {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.Email),
		u001PasswordValidation(r, &f.Password),
	), nil
}

// ForcePasswordResetShow answers GET /force-password-reset.
func ForcePasswordResetShow(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}
	if !user.ForcePasswordReset {
		return web.Redirect(homePath)
	}

	return inertia.Render("auth/ForcePasswordReset", inertia.Props{"email": user.Email})
}

// ForcePasswordResetStore answers POST /force-password-reset: the account keeps
// the new password, and the mandatory change is cleared.
func ForcePasswordResetStore(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.Fail(auth.ErrUnauthenticated)
	}
	if !user.ForcePasswordReset {
		return web.Redirect(homePath)
	}

	if _, err := rate.Attempt(r, "force-password-reset:"+u001UserID(user.ID), rate.PerMinute(10)); err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[u001ForceResetRequest]()
	if err != nil {
		return web.Fail(err)
	}

	if err := auth.UpdatePassword(r, form.Password); err != nil {
		return web.Fail(fmt.Errorf("set the new password of user %d: %w", user.ID, err))
	}
	if err := model.Update(r, user, db.Values{"force_password_reset": false}); err != nil {
		return web.Fail(fmt.Errorf("clear the forced reset of user %d: %w", user.ID, err))
	}

	context := u001PasswordChangedContext(user)
	context["reason"] = "forced_reset"
	audit.LogRequest(r, "ui.user.password_changed", context, models.AuditLevelInfo)

	return web.Redirect(homePath).With("status", "Your password has been updated.")
}

// u001PasswordChangedContext is the audit context of a password change.
func u001PasswordChangedContext(user *models.User) map[string]any {
	context := map[string]any{
		"resource":  "user",
		"user_name": user.Name,
	}
	if user.CurrentTeamID != nil {
		context["team_id"] = *user.CurrentTeamID
	}

	return context
}
