package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/crypt"
)

// OauthProviderOIDC is the generic OpenID Connect provider, the only one with
// a provider-level user creation setting.
const OauthProviderOIDC = "oidc"

// OauthSetting holds the credentials and options of one login provider.
// ClientSecret is encrypted at rest and never rendered.
type OauthSetting struct {
	ID                   int64                    `json:"id"`
	Provider             string                   `json:"provider"`
	Enabled              bool                     `json:"enabled" db:",default"`
	ClientID             *string                  `json:"client_id"`
	ClientSecret         *crypt.Encrypted[string] `json:"-"`
	RedirectURI          *string                  `json:"redirect_uri"`
	Tenant               *string                  `json:"tenant"`
	CreatedAt            *time.Time               `json:"created_at"`
	UpdatedAt            *time.Time               `json:"updated_at"`
	BaseURL              *string                  `json:"base_url"`
	CustomLabel          *string                  `json:"custom_label"`
	Scopes               *string                  `json:"scopes"`
	AllowRegistration    bool                     `json:"allow_registration" db:",default"`
	RequireEmailVerified bool                     `json:"require_email_verified" db:",default"`
	UsePkce              bool                     `json:"use_pkce" db:",default"`
	ClockSkewSeconds     int16                    `json:"clock_skew_seconds" db:",default"`
	AutoJoinRootTeam     bool                     `json:"auto_join_root_team" db:",default"`
}

// AllowsUserCreation reports whether this provider may create a user. Only
// OIDC has a provider-level setting; the other providers follow the instance
// registration setting.
func (s OauthSetting) AllowsUserCreation(ctx context.Context) (bool, error) {
	settings, err := InstanceSettingsFor(ctx)
	if err != nil {
		return false, err
	}
	if settings.IsRegistrationEnabled {
		return true, nil
	}

	return s.Provider == OauthProviderOIDC && s.AllowRegistration, nil
}

// CouldBeEnabled reports whether the provider has the credentials it needs.
func (s OauthSetting) CouldBeEnabled() bool {
	switch s.Provider {
	case "azure":
		return filledPointer(s.ClientID) && s.hasClientSecret() && filledPointer(s.Tenant)
	case "authentik", "clerk", OauthProviderOIDC:
		return filledPointer(s.ClientID) && s.hasClientSecret() && filledPointer(s.BaseURL)
	default:
		return filledPointer(s.ClientID) && s.hasClientSecret()
	}
}

// ScopeList returns the OAuth scopes of the provider as a unique list, with
// the default scopes when it configures none.
func (s OauthSetting) ScopeList() []string {
	scopes := "openid email profile"
	if s.Scopes != nil && *s.Scopes != "" {
		scopes = *s.Scopes
	}

	seen := map[string]bool{}
	list := make([]string, 0, 3)
	for _, scope := range strings.Fields(strings.ReplaceAll(scopes, ",", " ")) {
		if scope == "" || seen[scope] {
			continue
		}
		seen[scope] = true
		list = append(list, scope)
	}
	if len(list) == 0 {
		return []string{"openid", "email", "profile"}
	}

	return list
}

// LoginLabel returns the text of the provider's login button: its custom
// label, then the translation of its login key.
func (s OauthSetting) LoginLabel() string {
	if s.CustomLabel != nil && *s.CustomLabel != "" {
		return *s.CustomLabel
	}
	if label, ok := providerLoginLabels[s.Provider]; ok {
		return label
	}

	return "auth.login." + s.Provider
}

// IsOidc reports whether the provider is the generic OpenID Connect provider.
func (s OauthSetting) IsOidc() bool {
	return s.Provider == OauthProviderOIDC
}

func (s OauthSetting) hasClientSecret() bool {
	return s.ClientSecret != nil && s.ClientSecret.Value != ""
}

// providerLoginLabels are the English translations of auth.login.<provider>.
var providerLoginLabels = map[string]string{
	"authentik":       "Login with Authentik",
	"azure":           "Login with Microsoft",
	"bitbucket":       "Login with Bitbucket",
	"clerk":           "Login with Clerk",
	"discord":         "Login with Discord",
	"github":          "Login with GitHub",
	"gitlab":          "Login with Gitlab",
	"google":          "Login with Google",
	"infomaniak":      "Login with Infomaniak",
	OauthProviderOIDC: "Login with SSO",
	"zitadel":         "Login with Zitadel",
}

// filledPointer is Laravel's filled() for a nullable string column.
func filledPointer(value *string) bool {
	return value != nil && strings.TrimSpace(*value) != ""
}
