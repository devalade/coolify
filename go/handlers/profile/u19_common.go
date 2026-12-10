// Package profile serves the Profile pages of the signed-in user: name, avatar,
// email change, password, two-factor authentication, passkeys, account deletion,
// and the browser appearance settings, plus the avatar images. App\Livewire\Profile
// and the two avatar controllers do the same in the PHP application.
package profile

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/internal/audit"
	apphash "app/internal/auth/hash"
	"app/internal/teamscope"
	"app/models"
)

const (
	// u19PasswordConfirmedKey is the session key of the last password check.
	u19PasswordConfirmedKey = "auth.password_confirmed_at"
	// u19PasswordTimeout is config('auth.password_timeout').
	u19PasswordTimeout = 3 * time.Hour

	u19ToastSuccess = "success"
	u19ToastError   = "error"
)

// u19User returns the signed-in user, or a response that sends a guest away.
func u19User(r *web.Request) (*models.User, *web.Response) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, web.Fail(auth.ErrUnauthenticated)
	}

	return user, nil
}

func u19Toast(r *web.Request, kind, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": kind, "message": message})
}

// u19Cloud is isCloud(): an instance image sets SELF_HOSTED=false.
func u19Cloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}

// u19Dev is isDev(): a development checkout skips the rate limits.
func u19Dev(r *web.Request) bool {
	return config.From(r).App.Env == "local"
}

// u19HasSso reports whether the account signs in through an OAuth identity.
func u19HasSso(ctx context.Context, userID int64) (bool, error) {
	linked, err := db.Table("oauth_identities").WhereEq("user_id", userID).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("read the OAuth identities of user %d: %w", userID, err)
	}

	return linked, nil
}

// u19RecentConfirmation is hasRecentPasswordConfirmation().
func u19RecentConfirmation(r *web.Request) bool {
	var confirmed int64
	switch value := r.Session().Get(u19PasswordConfirmedKey).(type) {
	case float64:
		confirmed = int64(value)
	case int64:
		confirmed = value
	case int:
		confirmed = int64(value)
	default:
		return false
	}

	return date.Now(r).Sub(time.Unix(confirmed, 0)) < u19PasswordTimeout
}

// u19AsksPassword is !shouldSkipPasswordConfirmation(): the dialogs of a
// sensitive action ask for the account password, unless the instance turned the
// second step off (honorTwoStep), the account has no password or signs in with
// SSO, or the session confirmed its password in the last three hours.
func u19AsksPassword(r *web.Request, user *models.User, honorTwoStep bool) (bool, error) {
	if honorTwoStep {
		settings, err := models.InstanceSettingsFor(r)
		if err != nil && !db.IsNotFound(err) {
			return false, fmt.Errorf("load the instance settings: %w", err)
		}
		if settings != nil && settings.DisableTwoStepConfirmation {
			return false, nil
		}
	}
	if !user.HasPassword() {
		return false, nil
	}
	sso, err := u19HasSso(r, user.ID)
	if err != nil {
		return false, err
	}
	if sso {
		return false, nil
	}

	return !u19RecentConfirmation(r), nil
}

// u19PasswordRequest is the body of every action behind a password dialog. The
// field is absent when the dialog did not ask for a password.
type u19PasswordRequest struct {
	Password string `json:"password"`
}

// u19CheckPassword is verifyPasswordConfirmation(): it returns a response when
// the password is wrong, and nil when no password is asked or the submitted one
// matches the account.
func u19CheckPassword(r *web.Request, user *models.User, password string, honorTwoStep bool) *web.Response {
	asks, err := u19AsksPassword(r, user, honorTwoStep)
	if err != nil {
		return web.Fail(err)
	}
	if !asks {
		return nil
	}
	if password == "" || user.Password == nil || !apphash.Verify(password, *user.Password) {
		return web.Invalid("password", "The provided password is incorrect.")
	}

	return nil
}

// u19AuditContext is the context of a ui.user audit event.
func u19AuditContext(r *web.Request, user *models.User, extra map[string]any) map[string]any {
	context := map[string]any{
		"resource":  "user",
		"user_name": user.Name,
	}
	if teamID, ok := teamscope.U006SessionTeamID(r); ok {
		context["team_id"] = teamID
	}
	for key, value := range extra {
		context[key] = value
	}

	return context
}

func u19Audit(r *web.Request, event string, user *models.User, extra map[string]any) {
	audit.LogRequest(r, event, u19AuditContext(r, user, extra), models.AuditLevelInfo)
}
