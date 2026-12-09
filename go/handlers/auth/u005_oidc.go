package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/oauth"
	"app/models"
)

// u005OIDCFlowTTL is how long a started OIDC login may take to come back, as
// OidcProvider::OIDC_FLOW_TTL_MINUTES gives it.
const u005OIDCFlowTTL = 10 * time.Minute

// u005FlowValue is one nonce or PKCE verifier of a pending login. The PHP
// provider stores the same shape under the same session keys, so a login that
// starts on one stack finishes on the other during the move.
type u005FlowValue struct {
	Value     string `json:"value"`
	ExpiresAt int64  `json:"expires_at"`
}

// u005OIDCRedirect answers GET /auth/oidc/redirect: it reads the provider's
// discovery document and sends the visitor there with a nonce and, unless the
// setting turns it off, a PKCE challenge.
func u005OIDCRedirect(r *web.Request, setting *models.OauthSetting) *web.Response {
	redirectURI, err := u004RedirectURI(r, setting)
	if err != nil {
		return web.Fail(err)
	}
	cfg := oauth.U005OIDCConfigFromSetting(setting, redirectURI)

	state := str.Random(40)
	nonce := str.Random(40)
	u005PutFlow(r, u005NonceKey(state), nonce)

	verifier := ""
	if cfg.UsePKCE {
		verifier, err = u005CodeVerifier()
		if err != nil {
			return web.Fail(err)
		}
		u005PutFlow(r, u005VerifierKey(state), verifier)
	}

	authorize, err := oauth.U005OIDCAuthorizeURL(r, cfg, state, nonce, verifier)
	if err != nil {
		return web.Fail(err)
	}

	r.Session().Put(u004StateKey, state)

	return inertia.Location(authorize)
}

// u005OIDCCallback answers GET /auth/oidc/callback: it exchanges the code,
// validates the id_token, and signs the resolved account in. Every refusal
// travels to the login page the way OauthController::callback reports it.
func u005OIDCCallback(r *web.Request, setting *models.OauthSetting) (*web.Response, error) {
	state, found := r.Session().Pull[string](u004StateKey)
	if !found || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("state")), []byte(state)) != 1 {
		return nil, oauth.ErrInvalidState
	}

	redirectURI, err := u004RedirectURI(r, setting)
	if err != nil {
		return nil, err
	}
	cfg := oauth.U005OIDCConfigFromSetting(setting, redirectURI)

	verifier := ""
	if cfg.UsePKCE {
		value, ok := u005PullFlow(r, u005VerifierKey(state))
		if !ok {
			return nil, errors.New("OIDC login session expired. Please try again.")
		}
		verifier = value
	}
	nonce, ok := u005PullFlow(r, u005NonceKey(state))
	if !ok {
		return nil, errors.New("OIDC login session expired. Please try again.")
	}

	profile, err := oauth.U005OIDCProfileFromCode(r, cfg, r.URL.Query().Get("code"), verifier, nonce)
	if err != nil {
		return nil, err
	}

	user, err := oauth.U005OIDCLogin(r, setting, profile)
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
		"provider":    setting.Provider,
	}, models.AuditLevelInfo)

	return web.Redirect(homePath), nil
}

// u005CodeVerifier is the PKCE verifier of one login: 64 random bytes in
// unpadded base64url, as the PHP provider generates it.
func u005CodeVerifier() (string, error) {
	buffer := make([]byte, 64)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate the OIDC code verifier: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func u005PutFlow(r *web.Request, key, value string) {
	r.Session().Put(key, u005FlowValue{
		Value:     value,
		ExpiresAt: date.Now(r).Add(u005OIDCFlowTTL).Unix(),
	})
}

// u005PullFlow reads and removes one value of the pending login. An expired
// value is a login whose session sat too long, and reads as missing.
func u005PullFlow(r *web.Request, key string) (string, bool) {
	entry, ok := r.Session().Pull[u005FlowValue](key)
	if !ok || entry.Value == "" || entry.ExpiresAt < date.Now(r).Unix() {
		return "", false
	}

	return entry.Value, true
}

func u005NonceKey(state string) string {
	return "oidc.nonce." + state
}

func u005VerifierKey(state string) string {
	return "oidc.code_verifier." + state
}
