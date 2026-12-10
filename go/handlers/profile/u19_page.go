package profile

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	authhandlers "app/handlers/auth"
	"app/internal/avatar"
	"app/internal/teamadmin"
	"app/internal/webauthn"
	"app/models"
	"app/notifications"
)

const (
	// u19RecoveryFlag is the session key that makes the next profile page show the
	// recovery codes, once, after a confirmation or a regeneration.
	u19RecoveryFlag = "profile.show_recovery_codes"
	// u19PasskeyFormFlag makes the next profile page open the form that adds a
	// passkey, as the passkey-add status does in PHP.
	u19PasskeyFormFlag = "profile.passkey_form"
	// u19EmailCodeMinutes is constants.email_change.verification_code_expiry_minutes.
	u19EmailCodeMinutes = 10
)

// U19Profile is the identity block of the page.
type U19Profile struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Initial   string `json:"initial"`
	AvatarURL string `json:"avatarUrl"`
}

// U19Sso says the account signs in through an identity provider.
type U19Sso struct {
	Enabled       bool   `json:"enabled"`
	ProviderLabel string `json:"providerLabel"`
}

// U19EmailChange is the state of a pending email change.
type U19EmailChange struct {
	PendingEmail  string `json:"pendingEmail"`
	Verifying     bool   `json:"verifying"`
	ExpiryMinutes int    `json:"expiryMinutes"`
	Available     bool   `json:"available"`
}

// U19TwoFactor is the state of the two-factor section.
type U19TwoFactor struct {
	Enabled       bool     `json:"enabled"`
	Pending       bool     `json:"pending"`
	QRCodeSVG     string   `json:"qrCodeSvg"`
	SetupKey      string   `json:"setupKey"`
	SetupURL      string   `json:"setupUrl"`
	RecoveryCodes []string `json:"recoveryCodes"`
}

// U19Passkey is one passkey row.
type U19Passkey struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  *time.Time `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

// U19Passkeys is the passkey section.
type U19Passkeys struct {
	Enabled   bool         `json:"enabled"`
	Available bool         `json:"available"`
	AddForm   bool         `json:"addForm"`
	Items     []U19Passkey `json:"items"`
}

// U19Danger is the account deletion section.
type U19Danger struct {
	Blockers []string `json:"blockers"`
	Actions  []string `json:"actions"`
}

// U19Confirm says which dialogs ask for the account password.
type U19Confirm struct {
	TwoFactorPassword bool `json:"twoFactorPassword"`
	DangerPassword    bool `json:"dangerPassword"`
}

// U19ProfilePage is the props of GET /profile.
type U19ProfilePage struct {
	Profile   U19Profile     `json:"profile"`
	Sso       U19Sso         `json:"sso"`
	Email     U19EmailChange `json:"email"`
	TwoFactor U19TwoFactor   `json:"twoFactor"`
	Passkeys  U19Passkeys    `json:"passkeys"`
	Danger    U19Danger      `json:"danger"`
	Confirm   U19Confirm     `json:"confirm"`
}

// Show answers GET /profile.
func Show(r *web.Request) *web.Response {
	user, denied := u19User(r)
	if denied != nil {
		return denied
	}

	page := U19ProfilePage{
		Profile: U19Profile{
			Name:      user.Name,
			Email:     user.Email,
			Initial:   u19Initial(user),
			ID:        user.ID,
			AvatarURL: avatar.UserURL(r, user, user.ID),
		},
	}

	var err error
	if page.Sso, err = u19SsoState(r, user); err != nil {
		return web.Fail(err)
	}
	if page.Email, err = u19EmailState(r, user, page.Sso.Enabled); err != nil {
		return web.Fail(err)
	}
	if page.TwoFactor, err = u19TwoFactorState(r, user); err != nil {
		return web.Fail(err)
	}
	if page.Passkeys, err = u19PasskeyState(r, user); err != nil {
		return web.Fail(err)
	}
	if page.Danger, err = u19DangerState(r, user); err != nil {
		return web.Fail(err)
	}
	if page.Confirm.TwoFactorPassword, err = u19AsksPassword(r, user, false); err != nil {
		return web.Fail(err)
	}
	if page.Confirm.DangerPassword, err = u19AsksPassword(r, user, true); err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Profile/Show", inertia.Props{
		"profile":   page.Profile,
		"sso":       page.Sso,
		"email":     page.Email,
		"twoFactor": page.TwoFactor,
		"passkeys":  page.Passkeys,
		"danger":    page.Danger,
		"confirm":   page.Confirm,
	})
}

func u19Initial(user *models.User) string {
	value := strings.TrimSpace(user.Name)
	if value == "" {
		value = user.Email
	}
	for _, letter := range value {
		return strings.ToUpper(string(letter))
	}

	return "?"
}

func u19SsoState(ctx context.Context, user *models.User) (U19Sso, error) {
	identity, err := model.Query[models.OauthIdentity]().WhereEq("user_id", user.ID).Latest("id").First(ctx)
	if db.IsNotFound(err) {
		return U19Sso{}, nil
	}
	if err != nil {
		return U19Sso{}, fmt.Errorf("load the OAuth identity of user %d: %w", user.ID, err)
	}

	return U19Sso{Enabled: true, ProviderLabel: u19ProviderLabel(identity.Provider)}, nil
}

func u19ProviderLabel(provider string) string {
	if provider == "oidc" {
		return "OIDC"
	}
	words := strings.FieldsFunc(provider, func(letter rune) bool { return letter == '_' || letter == '-' || letter == ' ' })
	for index, word := range words {
		words[index] = strings.ToUpper(word[:1]) + word[1:]
	}

	return strings.Join(words, " ")
}

func u19EmailState(r *web.Request, user *models.User, sso bool) (U19EmailChange, error) {
	state := U19EmailChange{ExpiryMinutes: u19EmailCodeMinutes}

	enabled, err := notifications.IsTransactionalEmailsEnabled(r)
	if err != nil {
		return state, err
	}
	state.Available = enabled || u19Cloud()

	if !sso && u19HasEmailChangeRequest(r, user) {
		state.Verifying = true
		state.PendingEmail = *user.PendingEmail
	}

	return state, nil
}

// u19HasEmailChangeRequest is User::hasEmailChangeRequest.
func u19HasEmailChangeRequest(ctx context.Context, user *models.User) bool {
	return user.PendingEmail != nil && user.EmailChangeCode != nil &&
		user.EmailChangeCodeExpiresAt != nil && date.Now(ctx).Before(*user.EmailChangeCodeExpiresAt)
}

func u19TwoFactorState(r *web.Request, user *models.User) (U19TwoFactor, error) {
	state := U19TwoFactor{Enabled: user.TwoFactorConfirmedAt != nil, RecoveryCodes: []string{}}

	if !state.Enabled && user.TwoFactorSecret != nil {
		setup, err := authhandlers.U19Setup(r, user)
		if err != nil {
			return state, err
		}
		if setup != nil {
			state.Pending = true
			state.QRCodeSVG = setup.SVG
			state.SetupKey = setup.Key
			state.SetupURL = setup.URL
		}
	}

	if show, _ := r.Session().Pull[bool](u19RecoveryFlag); show && state.Enabled {
		codes, err := authhandlers.U19RecoveryCodes(r, user)
		if err != nil {
			return state, err
		}
		state.RecoveryCodes = codes
	}

	return state, nil
}

func u19PasskeyState(r *web.Request, user *models.User) (U19Passkeys, error) {
	state := U19Passkeys{Items: []U19Passkey{}}
	// The flag is read on every render so a stale one never opens the form later.
	addForm, _ := r.Session().Pull[bool](u19PasskeyFormFlag)

	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return state, fmt.Errorf("load the instance settings: %w", err)
	}
	state.Enabled = settings.IsPasskeyEnabled
	if !state.Enabled {
		return state, nil
	}

	fqdn := ""
	if settings.FQDN != nil {
		fqdn = *settings.FQDN
	}
	state.Available = webauthn.ResolveRelyingParty(
		fqdn,
		config.From(r).App.URL,
		r.Hostname(),
		webauthn.RequestPort(r.Host, r.IsSecure()),
		r.IsSecure(),
	) != nil

	state.AddForm = addForm && state.Available

	passkeys, err := models.PasskeysOf(r, user.ID)
	if err != nil {
		return state, err
	}
	for _, passkey := range passkeys {
		state.Items = append(state.Items, U19Passkey{
			ID:         passkey.ID,
			Name:       passkey.Name,
			CreatedAt:  passkey.CreatedAt,
			LastUsedAt: passkey.LastUsedAt,
		})
	}

	return state, nil
}

func u19DangerState(r *web.Request, user *models.User) (U19Danger, error) {
	blockers, err := teamadmin.U19AccountBlockers(r, user)
	if err != nil {
		return U19Danger{}, err
	}

	return U19Danger{Blockers: blockers, Actions: teamadmin.U19AccountActions()}, nil
}
