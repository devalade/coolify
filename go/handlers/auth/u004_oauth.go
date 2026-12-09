package auth

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/oauth"
	"app/models"
)

// u004StateKey is the session key of the pending OAuth login state, which the
// PHP application stores under the same name, so a login that starts on one
// stack finishes on the other during the move.
const u004StateKey = "state"

// The messages of lang/en.json that the login page shows for a callback that
// the controller did not attribute to a specific reason.
const (
	u004MessageCallbackFailed = "Failed to process callback from login provider."
	u004MessageOAuthFailed    = "Sign-in with this provider failed. Contact your administrator if the problem continues."
)

// U004OAuthRedirect answers GET /auth/{provider}/redirect: it sends the visitor
// to the provider that the oauth_settings row configures.
func U004OAuthRedirect(r *web.Request) *web.Response {
	provider := r.PathValue("provider")

	setting, err := u004EnabledSetting(r, provider)
	if err != nil {
		return u004SettingFailure(err)
	}
	if setting.IsOidc() {
		return u005OIDCRedirect(r, setting)
	}
	client, err := u004Client(r, setting)
	if err != nil {
		if errors.Is(err, oauth.ErrUnsupportedProvider) {
			return web.Abort(http.StatusNotFound)
		}

		return web.Fail(err)
	}

	state := str.Random(40)
	authorize, err := client.AuthorizeURL(state)
	if err != nil {
		return web.Fail(err)
	}

	// The state is stored before the visitor leaves, so the callback must
	// carry it back.
	r.Session().Put(u004StateKey, state)

	return inertia.Location(authorize)
}

// U004OAuthCallback answers GET /auth/{provider}/callback: it reads the
// provider's profile, signs the account in, and records why it refused when it
// cannot. Every failure sends the visitor back to the login page with the PHP
// application's message, as OauthController::callback does.
func U004OAuthCallback(r *web.Request) *web.Response {
	provider := r.PathValue("provider")

	response, err := u004HandleCallback(r, provider)
	if err != nil {
		u004RecordCallbackFailure(r, provider, err)

		return u004CallbackError(r, err)
	}

	return response
}

func u004HandleCallback(r *web.Request, provider string) (*web.Response, error) {
	setting, err := u004EnabledSetting(r, provider)
	if err != nil {
		return nil, err
	}
	if setting.IsOidc() {
		return u005OIDCCallback(r, setting)
	}
	client, err := u004Client(r, setting)
	if err != nil {
		return nil, err
	}

	state, found := r.Session().Pull[string](u004StateKey)
	if !found || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("state")), []byte(state)) != 1 {
		return nil, oauth.ErrInvalidState
	}

	profile, err := client.Profile(r, r.URL.Query().Get("code"))
	if err != nil {
		return nil, err
	}

	user, err := oauth.Login(r, setting, profile)
	if err != nil {
		return nil, err
	}

	team, err := u004ResolveTeam(r, user)
	if err != nil {
		return nil, err
	}

	if challenge := u002BeginChallenge(r, user, false); challenge != nil {
		return challenge, nil
	}

	if err := auth.Login(r, user, false); err != nil {
		return nil, fmt.Errorf("log in user %d: %w", user.ID, err)
	}

	audit.Log(r, "auth.user.oauth_login_succeeded", map[string]any{
		"team_id":     u004TeamValue(team),
		"resource":    "user",
		"user_name":   user.Name,
		"actor_id":    user.ID,
		"actor_name":  user.Name,
		"actor_email": user.Email,
		"provider":    provider,
	}, models.AuditLevelInfo)

	return web.Redirect(homePath), nil
}

// u004ResolveTeam activates the account's team before the session opens, as
// the PHP login service does: the last active team, or the sole team. An
// account without a team gets its personal team back, and the root account the
// root team.
func u004ResolveTeam(r *web.Request, user *models.User) (*models.Team, error) {
	team, err := u001ResolveTeam(r, user.ID)
	if err != nil {
		return nil, err
	}
	if team != nil {
		u001RememberTeam(r, team)

		return team, nil
	}

	member, err := db.Table("team_user").WhereEq("user_id", user.ID).Exists(r)
	if err != nil {
		return nil, fmt.Errorf("load the teams of user %d: %w", user.ID, err)
	}
	if member {
		r.Session().Forget(u001SessionTeamKey)

		return nil, nil
	}

	team, err = u004RecreatePersonalTeam(r, user)
	if err != nil {
		return nil, err
	}
	u001RememberTeam(r, team)

	return team, nil
}

// u004RecreatePersonalTeam gives an account without a team a new personal
// team, or the root team for the root account, as recreate_personal_team does.
func u004RecreatePersonalTeam(r *web.Request, user *models.User) (*models.Team, error) {
	if user.ID == models.RootTeamID {
		root, err := model.Find[models.Team](r, models.RootTeamID)
		if err == nil {
			member, err := db.Table("team_user").WhereEq("user_id", user.ID).WhereEq("team_id", models.RootTeamID).Exists(r)
			if err != nil {
				return nil, fmt.Errorf("look for the root membership: %w", err)
			}
			if member {
				if _, err := db.Table("team_user").
					WhereEq("user_id", user.ID).
					WhereEq("team_id", models.RootTeamID).
					Update(r, db.Values{"role": string(models.RoleOwner), "updated_at": date.Now(r)}); err != nil {
					return nil, fmt.Errorf("restore the root membership: %w", err)
				}
			} else if err := u001AttachTeam(r, user.ID, models.RootTeamID); err != nil {
				return nil, err
			}

			return &root, nil
		}
		if !db.IsNotFound(err) {
			return nil, fmt.Errorf("load the root team: %w", err)
		}
	}

	team, err := u001PersonalTeam(r, user.Name)
	if err != nil {
		return nil, err
	}
	if err := u001AttachTeam(r, user.ID, team.ID); err != nil {
		return nil, err
	}

	return team, nil
}

// u004EnabledSetting returns the oauth_settings row the request names. A
// missing row, a disabled provider, and a provider without its credentials
// are all a 403, as OauthController::enabledProvider answers.
func u004EnabledSetting(r *web.Request, provider string) (*models.OauthSetting, error) {
	setting, err := model.Query[models.OauthSetting]().WhereEq("provider", provider).First(r)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, errProviderDisabled
		}

		return nil, fmt.Errorf("load the %s OAuth setting: %w", provider, err)
	}
	if !setting.Enabled || !setting.CouldBeEnabled() {
		return nil, errProviderDisabled
	}

	return &setting, nil
}

// errProviderDisabled reports a provider that the instance does not offer.
var errProviderDisabled = errors.New("oauth: the provider is not enabled")

func u004SettingFailure(err error) *web.Response {
	if errors.Is(err, errProviderDisabled) {
		return web.Abort(http.StatusForbidden)
	}

	return web.Fail(err)
}

// u004Client builds the provider client with the callback URL the provider
// registered: the setting's own URL, or the instance address. The address is
// never taken from the request host.
func u004Client(r *web.Request, setting *models.OauthSetting) (*oauth.Client, error) {
	redirectURI, err := u004RedirectURI(r, setting)
	if err != nil {
		return nil, err
	}

	return oauth.NewClient(setting, redirectURI)
}

func u004RedirectURI(r *web.Request, setting *models.OauthSetting) (string, error) {
	if setting.RedirectURI != nil && strings.TrimSpace(*setting.RedirectURI) != "" {
		return strings.TrimSpace(*setting.RedirectURI), nil
	}

	base, err := u004BaseURL(r)
	if err != nil {
		return "", err
	}

	return strings.TrimRight(base, "/") + "/auth/" + setting.Provider + "/callback", nil
}

// u004BaseURL mirrors base_url(): the instance FQDN, then its public address
// with the application port, then APP_URL.
func u004BaseURL(r *web.Request) (string, error) {
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return "", fmt.Errorf("load the instance settings: %w", err)
	}
	if settings.FQDN != nil && *settings.FQDN != "" {
		return *settings.FQDN, nil
	}

	port := u004AppPort()
	if settings.PublicIpv4 != nil && *settings.PublicIpv4 != "" {
		if string(config.From(r).App.Env) == "local" {
			return fmt.Sprintf("http://localhost:%d", port), nil
		}

		return fmt.Sprintf("http://%s:%d", *settings.PublicIpv4, port), nil
	}
	if settings.PublicIpv6 != nil && *settings.PublicIpv6 != "" {
		return fmt.Sprintf("http://[%s]:%d", *settings.PublicIpv6, port), nil
	}

	return config.From(r).App.URL, nil
}

// u004AppPort is config('app.port'), APP_PORT with the PHP default of 8000.
func u004AppPort() int {
	value := strings.TrimSpace(os.Getenv("APP_PORT"))
	if value == "" {
		return 8000
	}
	port, err := strconv.Atoi(value)
	if err != nil {
		return 8000
	}

	return port
}

// u004RecordCallbackFailure audits and logs why a callback did not sign the
// visitor in, as OauthController::logCallbackFailure does.
func u004RecordCallbackFailure(r *web.Request, provider string, err error) {
	reason := "callback_error"
	class := "error"

	var denied *oauth.DeniedError
	var public *oauth.PublicError
	switch {
	case errors.As(err, &denied):
		reason, class = "access_denied", "oauth.DeniedError"
	case errors.As(err, &public):
		class = "oauth.PublicError"
	case errors.Is(err, oauth.ErrInvalidState):
		class = "oauth.ErrInvalidState"
	case errors.Is(err, errProviderDisabled):
		reason, class = "access_denied", "oauth.DisabledProvider"
	}

	audit.LogRequest(r, "auth.oauth.callback_failed", map[string]any{
		"provider":        provider,
		"exception_class": class,
		"reason":          reason,
	}, models.AuditLevelWarning)

	query := r.URL.Query()
	slog.ErrorContext(r, "OAuth callback failed.",
		"provider", provider,
		"exception_class", class,
		"exception_message", err.Error(),
		"request_error", query.Get("error"),
		"request_error_description", query.Get("error_description"),
		"has_code", query.Has("code"),
		"has_state", query.Has("state"),
		"ip", r.IP(),
	)
}

// u004CallbackError sends the visitor back to the login page with the message
// of the refusal, as OauthController::callback does.
func u004CallbackError(r *web.Request, err error) *web.Response {
	var denied *oauth.DeniedError
	var public *oauth.PublicError

	message := u004MessageCallbackFailed
	switch {
	case errors.As(err, &denied), errors.Is(err, errProviderDisabled):
		message = u004MessageOAuthFailed
	case errors.As(err, &public):
		message = public.Message
	}

	return web.RedirectRoute("login").With("error", message)
}

// u004TeamValue passes an optional team ID to the audit context, which reads a
// missing team from nil.
func u004TeamValue(team *models.Team) any {
	if team == nil {
		return nil
	}

	return team.ID
}
