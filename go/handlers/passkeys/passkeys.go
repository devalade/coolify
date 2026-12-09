// Package passkeys serves the WebAuthn routes of task U0-03: registering a
// passkey, signing in with one, confirming a password with one, and deleting
// one. The routes, request bodies, and responses match the Laravel passkeys
// package the PHP application serves, so one passkey row works on both stacks.
package passkeys

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/webauthn"
	"app/models"
)

const (
	// u003Limit is RouteServiceProvider's 'passkeys' limiter: 30 requests a
	// minute per client address.
	u003Limit = 30
	// u003Home is Fortify's home, where a sign-in without an intended page
	// lands.
	u003Home = "/"
	// u003SessionTeamKey is the session key of the active team.
	u003SessionTeamKey = "currentTeam"
	// u003IntendedKey is the session key of the page a guest asked for.
	u003IntendedKey = "url.intended"
)

// u003RelyingParty returns the relying party the middleware resolved.
func u003RelyingParty(r *web.Request) (*webauthn.RelyingParty, error) {
	rp, ok := webauthn.RelyingPartyFrom(r.Context())
	if !ok {
		return nil, &web.Error{Status: http.StatusNotFound}
	}

	return rp, nil
}

// u003Throttle counts a passkey request, as the route's throttle does.
func u003Throttle(r *web.Request) error {
	if _, err := rate.Attempt(r, "passkeys:"+r.IP(), rate.PerMinute(u003Limit)); err != nil {
		return err
	}

	return nil
}

// u003Invalid answers a credential the user can act on with a 422, the way the
// package's InvalidPasskeyException renders.
func u003Invalid(err error) *web.Response {
	return web.Invalid("credential", webauthn.MessageOf(err, "Unable to verify passkey. Please try again."))
}

// u003UserHandle is User::getPasskeyUserHandle: a stable, non-identifying handle
// for the user, hex encoded because some platforms corrupt binary handles.
func u003UserHandle(r *web.Request, userID int64) string {
	secret := os.Getenv("PASSKEYS_USER_HANDLE_SECRET")
	if strings.TrimSpace(secret) == "" {
		secret = config.From(r).App.Key
	}
	digest := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(digest, "users|%d", userID)

	return hex.EncodeToString(digest.Sum(nil))
}

// u003User is the WebAuthn user entity of an account.
func u003User(r *web.Request, user *models.User) webauthn.User {
	return webauthn.User{
		Handle:      []byte(u003UserHandle(r, user.ID)),
		Name:        user.Email,
		DisplayName: user.Name,
	}
}

// u003Descriptors names the passkeys of a user, the way the package excludes
// them from a new registration.
func u003Descriptors(ctx context.Context, userID int64) ([]webauthn.Descriptor, error) {
	passkeys, err := models.PasskeysOf(ctx, userID)
	if err != nil {
		return nil, err
	}
	descriptors := make([]webauthn.Descriptor, 0, len(passkeys))
	for _, passkey := range passkeys {
		descriptors = append(descriptors, webauthn.Descriptor{Type: "public-key", ID: passkey.CredentialID})
	}

	return descriptors, nil
}

// u003RememberOptions stores the pending ceremony options in the session, as a
// serialized JSON string, the way the PHP application keeps them.
func u003RememberOptions(r *web.Request, key string, options any) error {
	serialized, err := json.Marshal(options)
	if err != nil {
		return fmt.Errorf("serialize the passkey options: %w", err)
	}
	r.Session().Put(key, string(serialized))

	return nil
}

// u003PullOptions reads and clears the pending ceremony options.
func u003PullOptions[T any](r *web.Request, key string) (T, bool) {
	var options T

	serialized, ok := r.Session().Pull[string](key)
	if !ok || serialized == "" {
		return options, false
	}
	if err := json.Unmarshal([]byte(serialized), &options); err != nil {
		return options, false
	}

	return options, true
}

// u003Intended is the page to return to after a sign-in: the page the guest
// asked for, or fallback.
func u003Intended(r *web.Request, fallback string) string {
	if intended, ok := r.Session().Pull[string](u003IntendedKey); ok && intended != "" {
		return intended
	}

	return fallback
}

// u003LoggedIn finishes a sign-in, as the package's PasskeyLoginResponse does:
// a JSON caller gets the redirect target, a form post is redirected.
func u003LoggedIn(r *web.Request) *web.Response {
	if r.WantsJSON() {
		return web.JSON(map[string]string{"redirect": u003Intended(r, r.Root()+u003Home)})
	}

	return web.Redirect(u003Intended(r, u003Home))
}

// u003ResolveTeam picks the team to activate after a sign-in: the user's last
// active team when they still belong to it, or the only team of a single-team
// user. It is the step App\Models\User::currentTeam does after any sign-in,
// shared with the password login of task U0-01 until the session team
// middleware of U0-06 lands.
func u003ResolveTeam(ctx context.Context, userID int64) (*models.Team, error) {
	user, err := model.Query[models.User]().With("teams").Where("id", "=", userID).First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the teams of user %d: %w", userID, err)
	}

	if user.CurrentTeamID != nil {
		for _, membership := range user.Teams {
			if membership.ID == *user.CurrentTeamID {
				team := membership.Team

				return &team, nil
			}
		}
	}

	if len(user.Teams) == 1 {
		team := user.Teams[0].Team

		return &team, nil
	}

	return nil, nil
}

// u003RememberTeam stores the active team in the session.
func u003RememberTeam(r *web.Request, team *models.Team) {
	if team == nil {
		return
	}
	r.Session().Put(u003SessionTeamKey, map[string]any{"id": team.ID, "name": team.Name})
}

// u003Audit records a passkey change, as the PasskeyRegistered, PasskeyVerified,
// and PasskeyDeleted listeners do.
func u003Audit(r *web.Request, event string, user *models.User) {
	teamID := u003SessionTeam(r)
	audit.LogRequest(r, event, map[string]any{
		"team_id":     teamID,
		"resource":    "user",
		"user_name":   user.Name,
		"actor_id":    user.ID,
		"actor_name":  user.Name,
		"actor_email": user.Email,
	}, models.AuditLevelInfo)
}

// u003SessionTeam returns the active team of the session.
func u003SessionTeam(r *web.Request) any {
	team, ok := r.Session().Get(u003SessionTeamKey).(map[string]any)
	if !ok {
		return nil
	}

	switch id := team["id"].(type) {
	case float64:
		return int64(id)
	case int:
		return int64(id)
	default:
		return id
	}
}

// u003Unauthenticated is the guest answer of the authenticated passkey routes.
func u003Unauthenticated() *web.Response {
	return web.Fail(auth.ErrUnauthenticated)
}
