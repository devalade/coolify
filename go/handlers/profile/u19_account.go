package profile

import (
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/teamadmin"
	"app/models"
)

// U19UpdateRequest is the profile details form.
type U19UpdateRequest struct {
	Name string `json:"name"`
}

func (f *U19UpdateRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required, rule.Max(255)))
}

// U19Update answers PATCH /profile: the display name.
func U19Update(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	form, err := r.Validate[U19UpdateRequest]()
	if err != nil {
		return web.Fail(err)
	}

	if err := models.F14Update(r, user, db.Values{"name": form.Name}); err != nil {
		return web.Fail(fmt.Errorf("update the profile of user %d: %w", user.ID, err))
	}
	u19Audit(r, "ui.user.profile_updated", user, map[string]any{"changed_fields": []string{"name"}})
	u19Toast(r, u19ToastSuccess, "Profile updated.")

	return web.Back()
}

// U19Destroy answers DELETE /profile: the account is deleted when nothing
// blocks it, and the browser is signed out.
func U19Destroy(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}
	form, err := r.Bind[u19PasswordRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if wrong := u19CheckPassword(r, user, form.Password, true); wrong != nil {
		return wrong
	}

	if err := teamadmin.U19DeleteAccount(r, user); err != nil {
		if refused, ok := errors.AsType[teamadmin.U18UserError](err); ok {
			u19Toast(r, u19ToastError, strings.TrimSpace(refused.Error()))

			return web.Back()
		}

		return web.Fail(fmt.Errorf("delete the account of user %d: %w", user.ID, err))
	}
	u19Audit(r, "ui.user.account_deleted", user, nil)

	// The row is gone, so there is no remember token to rotate: end the session
	// itself.
	r.Session().Invalidate()
	inertia.ClearHistory(r)

	return web.Redirect("/login")
}
