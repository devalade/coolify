package auth

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/mail"
	"app/models"
	"app/notifications"
)

// LoginRequest is the sign-in form.
type LoginRequest struct {
	Email    string `json:"email" transform:"lowercase"`
	Password string `json:"password"`
}

func (f *LoginRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.Email),
		rule.Field(&f.Password, rule.Required),
	)
}

// u001LoginLimit is the number of sign-in requests a minute, as the PHP login
// rate limiter allows.
const u001LoginLimit = 5

// LoginShow answers GET /login. An instance with no account yet is sent to the
// registration page, as Fortify::loginView does.
func LoginShow(r *web.Request) *web.Response {
	if auth.Check(r) {
		return auth.RedirectIntended(homePath)
	}

	count, err := model.Query[models.User]().Count(r)
	if err != nil {
		return web.Fail(fmt.Errorf("count the users: %w", err))
	}

	settings, err := u001Settings(r)
	if err != nil {
		return web.Fail(err)
	}
	registrationAllowed, err := settings.U001PasswordRegistrationAllowed(r)
	if err != nil {
		return web.Fail(err)
	}

	if count == 0 && registrationAllowed {
		return web.RedirectRoute("register")
	}

	providers, err := model.Query[models.OauthSetting]().Where("enabled", "=", true).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("load the enabled OAuth providers: %w", err))
	}
	oauth := make([]map[string]string, 0, len(providers))
	for _, provider := range providers {
		oauth = append(oauth, map[string]string{
			"provider": provider.Provider,
			"label":    provider.LoginLabel(),
		})
	}

	return inertia.Render("auth/Login", inertia.Props{
		"registrationEnabled": registrationAllowed,
		"canResetPassword":    notifications.EnabledEmailProvider(settings.ResendEnabled, settings.SmtpEnabled) != notifications.EmailProviderNone,
		"oauthProviders":      oauth,
	})
}

// LoginStore answers POST /login with the throttle, credential check and team
// resolution of the PHP application.
func LoginStore(r *web.Request) *web.Response {
	if err := u001LimitLogin(r); err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[LoginRequest]()
	if err != nil {
		return web.Fail(err)
	}

	user, err := auth.Validate[models.User](r, form.Email, form.Password)
	if err != nil {
		return web.Fail(err)
	}
	if user == nil {
		return web.Invalid("email", "These credentials do not match our records.")
	}

	// The second factor is a task of its own. A user who has one must not be
	// signed in without it.
	if user.TwoFactorConfirmedAt != nil {
		return web.Fail(&web.Error{
			Status:  http.StatusForbidden,
			Message: "Two-factor authentication is not available on this Coolify version yet.",
		})
	}

	if err := model.Update(r, user, db.Values{"updated_at": date.Now(r)}); err != nil {
		return web.Fail(fmt.Errorf("touch the login time of user %d: %w", user.ID, err))
	}

	team, err := u001ResolveTeam(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	if team == nil {
		// A vanished team, or a user who never got one, gets a personal team.
		member, err := db.Table("team_user").WhereEq("user_id", user.ID).Exists(r)
		if err != nil {
			return web.Fail(fmt.Errorf("load the teams of user %d: %w", user.ID, err))
		}
		if !member {
			created, err := u001PersonalTeam(r, user.Name)
			if err != nil {
				return web.Fail(err)
			}
			if err := u001AttachTeam(r, user.ID, created.ID); err != nil {
				return web.Fail(err)
			}
			team = created
		}
	}

	if err := auth.Login(r, user, false); err != nil {
		return web.Fail(fmt.Errorf("log in user %d: %w", user.ID, err))
	}
	if team != nil {
		u001RememberTeam(r, team)
	}

	return u001Home(r)
}

// u001LimitLogin counts a sign-in request for both limiters of
// RouteServiceProvider: one email and address, and the normalized email
// identity alone.
func u001LimitLogin(r *web.Request) error {
	form, _ := r.Bind[u001EmailField]()
	key := strings.ToLower(form.Email) + "|" + r.IP()
	if _, err := rate.Attempt(r, "login:"+key, rate.PerMinute(u001LoginLimit)); err != nil {
		return err
	}

	identity, ok := mail.NormalizeEmailIdentity(form.Email)
	if !ok {
		return nil
	}
	if _, err := rate.Attempt(r, "login:email-identity:"+identity, rate.PerMinute(u001LoginLimit)); err != nil {
		return err
	}

	return nil
}

// u001EmailField is the one field a limiter reads before validation.
type u001EmailField struct {
	Email string `json:"email" transform:"lowercase"`
}

// u001UserID formats a user ID the way the session store expects it.
func u001UserID(id int64) string {
	return strconv.FormatInt(id, 10)
}
