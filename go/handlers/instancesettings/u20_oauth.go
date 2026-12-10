package instancesettings

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// u20OauthRequest is the form of one login provider. The client secret is
// never sent to the page, so an empty value keeps the stored one.
type u20OauthRequest struct {
	Enabled              bool    `json:"enabled"`
	Toggle               bool    `json:"toggle"`
	ClientID             *string `json:"clientId"`
	ClientSecret         *string `json:"clientSecret"`
	RedirectURI          *string `json:"redirectUri"`
	Tenant               *string `json:"tenant"`
	BaseURL              *string `json:"baseUrl"`
	CustomLabel          *string `json:"customLabel"`
	Scopes               *string `json:"scopes"`
	AllowRegistration    bool    `json:"allowRegistration"`
	AutoJoinRootTeam     bool    `json:"autoJoinRootTeam"`
	RequireEmailVerified bool    `json:"requireEmailVerified"`
	UsePkce              bool    `json:"usePkce"`
	ClockSkewSeconds     int32   `json:"clockSkewSeconds"`
}

// U20Oauth answers GET /settings/oauth and GET /settings/oauth/{provider}.
func U20Oauth(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	providers, err := u20Providers(r)
	if err != nil {
		return web.Fail(err)
	}

	selected := r.PathValue("provider")
	if selected != "" && !slices.ContainsFunc(providers, func(p models.OauthSetting) bool { return p.Provider == selected }) {
		return web.Abort(404)
	}

	rows := make([]map[string]any, 0, len(providers))
	for index := range providers {
		rows = append(rows, u20OauthRow(r, &providers[index]))
	}

	return inertia.Render("Settings/Oauth", inertia.Props{
		"providers":                           rows,
		"selectedProvider":                    selected,
		"disableRegistrationWhenOauthEnabled": page.settings.DisableRegistrationWhenOauthEnabled,
	})
}

// u20Providers lists the login providers, OIDC first and the others by name.
func u20Providers(r *web.Request) ([]models.OauthSetting, error) {
	providers, err := model.Query[models.OauthSetting]().OrderBy("provider").Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the OAuth providers: %w", err)
	}
	slices.SortStableFunc(providers, func(a, b models.OauthSetting) int {
		return strings.Compare(u20ProviderSortKey(a), u20ProviderSortKey(b))
	})

	return providers, nil
}

func u20ProviderSortKey(setting models.OauthSetting) string {
	if setting.IsOidc() {
		return ""
	}

	return setting.Provider
}

func u20ProviderLabel(provider string) string {
	switch provider {
	case "oidc":
		return "OpenID Connect"
	case "gitlab":
		return "GitLab"
	}
	if provider == "" {
		return ""
	}

	return strings.ToUpper(provider[:1]) + provider[1:]
}

func u20OauthRow(r *web.Request, setting *models.OauthSetting) map[string]any {
	scopes := "openid email profile"
	if u20Filled(setting.Scopes) {
		scopes = *setting.Scopes
	}

	return map[string]any{
		"provider":             setting.Provider,
		"label":                u20ProviderLabel(setting.Provider),
		"enabled":              setting.Enabled,
		"clientId":             u20Text(setting.ClientID),
		"clientSecretSet":      setting.ClientSecret != nil && setting.ClientSecret.Value != "",
		"redirectUri":          u20Text(setting.RedirectURI),
		"defaultRedirectUri":   u20URL(r, u20CallbackPath(setting.Provider)),
		"tenant":               u20Text(setting.Tenant),
		"baseUrl":              u20Text(setting.BaseURL),
		"customLabel":          u20Text(setting.CustomLabel),
		"scopes":               scopes,
		"allowRegistration":    setting.AllowRegistration,
		"autoJoinRootTeam":     setting.AutoJoinRootTeam,
		"requireEmailVerified": setting.RequireEmailVerified,
		"usePkce":              setting.UsePkce,
		"clockSkewSeconds":     setting.ClockSkewSeconds,
	}
}

func u20CallbackPath(provider string) string {
	return "/auth/" + provider + "/callback"
}

// U20UpdateOauth answers PATCH /settings/oauth/{provider}.
func U20UpdateOauth(r *web.Request) *web.Response {
	if _, failure := u20Load(r); failure != nil {
		return failure
	}
	setting, err := model.Query[models.OauthSetting]().WhereEq("provider", r.PathValue("provider")).First(r)
	if db.IsNotFound(err) {
		return web.Abort(404)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load the OAuth provider: %w", err))
	}
	form, err := r.Bind[u20OauthRequest]()
	if err != nil {
		return web.Fail(err)
	}

	if invalid := u20ValidateOauth(setting.Provider, &form); len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	candidate := setting
	candidate.Enabled = form.Enabled
	candidate.ClientID = u20Pointer(form.ClientID)
	if secret := u20Text(form.ClientSecret); secret != "" {
		candidate.ClientSecret = &crypt.Encrypted[string]{Value: secret}
	}
	candidate.RedirectURI = u20Pointer(form.RedirectURI)
	candidate.Tenant = u20Pointer(form.Tenant)
	candidate.BaseURL = u20Pointer(form.BaseURL)
	candidate.CustomLabel = u20Pointer(form.CustomLabel)
	candidate.Scopes = u20Pointer(form.Scopes)

	problem := ""
	if candidate.Enabled && !candidate.CouldBeEnabled() {
		problem = "OAuth settings are not complete for " + setting.Provider + ".<br/>Please fill in all required fields."
	} else if candidate.Enabled && candidate.IsOidc() && !slices.Contains(candidate.ScopeList(), "openid") {
		problem = "OIDC scopes must include 'openid'."
	}
	if problem != "" && form.Toggle {
		u20Toast(r, "error", problem)

		return web.Back()
	}
	enabled := form.Enabled && problem == ""

	changed := []string{}
	values := db.Values{"enabled": enabled}
	u20Diff(&changed, values, "enabled", setting.Enabled, enabled)
	u20DiffText(&changed, values, "client_id", setting.ClientID, u20Text(form.ClientID))
	u20DiffText(&changed, values, "redirect_uri", setting.RedirectURI, strings.TrimSpace(u20Text(form.RedirectURI)))
	u20DiffText(&changed, values, "tenant", setting.Tenant, u20Text(form.Tenant))
	u20DiffText(&changed, values, "base_url", setting.BaseURL, strings.TrimSpace(u20Text(form.BaseURL)))
	u20DiffText(&changed, values, "custom_label", setting.CustomLabel, u20Text(form.CustomLabel))
	scopes := u20Text(form.Scopes)
	if scopes == "openid email profile" && !u20Filled(setting.Scopes) {
		scopes = u20Text(setting.Scopes)
	}
	u20DiffText(&changed, values, "scopes", setting.Scopes, scopes)
	u20Diff(&changed, values, "allow_registration", setting.AllowRegistration, form.AllowRegistration)
	u20Diff(&changed, values, "auto_join_root_team", setting.AutoJoinRootTeam, form.AutoJoinRootTeam)
	u20Diff(&changed, values, "require_email_verified", setting.RequireEmailVerified, form.RequireEmailVerified)
	u20Diff(&changed, values, "use_pkce", setting.UsePkce, form.UsePkce)
	u20Diff(&changed, values, "clock_skew_seconds", int32(setting.ClockSkewSeconds), form.ClockSkewSeconds)
	if secret := u20Text(form.ClientSecret); secret != "" {
		values["client_secret"] = secret
	}
	// A value that did not change is left out of the write.
	for column := range values {
		if column != "client_secret" && !slices.Contains(changed, column) {
			delete(values, column)
		}
	}

	if len(values) > 0 {
		if values["clock_skew_seconds"] != nil {
			values["clock_skew_seconds"] = int16(form.ClockSkewSeconds)
		}
		if err := model.Update(r, &setting, values); err != nil {
			return web.Fail(fmt.Errorf("save the OAuth provider %s: %w", setting.Provider, err))
		}
	}
	slices.Sort(changed)
	audit.LogRequest(r, "ui.oauth_setting.updated", map[string]any{
		"team_id":            nil,
		"resource":           "oauth_setting",
		"oauth_setting_name": setting.Provider,
		"provider":           setting.Provider,
		"enabled":            setting.Enabled,
		"changed_fields":     changed,
	}, "")

	if problem != "" {
		u20Toast(r, "error", problem)

		return web.Back()
	}
	u20Toast(r, "success", "OAuth settings for "+setting.Provider+" updated successfully!")

	return web.Back()
}

// U20UpdateOauthRegistration answers PATCH /settings/oauth.
func U20UpdateOauthRegistration(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[struct {
		Disable bool `json:"disableRegistrationWhenOauthEnabled"`
	}]()
	if err != nil {
		return web.Fail(err)
	}

	if err := page.settings.Update(r, db.Values{"disable_registration_when_oauth_enabled": form.Disable}); err != nil {
		return web.Fail(fmt.Errorf("save the registration policy: %w", err))
	}
	audit.LogRequest(r, "ui.instance.authentication.updated", map[string]any{
		"team_id":        nil,
		"resource":       "instance",
		"changed_fields": []string{"disable_registration_when_oauth_enabled"},
	}, "")
	u20Toast(r, "success", "Authentication settings updated successfully!")

	return web.Back()
}

func u20ValidateOauth(provider string, form *u20OauthRequest) validation.Errors {
	var invalid validation.Errors
	if redirect := strings.TrimSpace(u20Text(form.RedirectURI)); redirect != "" {
		parsed, err := url.Parse(redirect)
		switch {
		case utf8.RuneCountInString(redirect) > 2048 || !u20ValidURL(redirect):
			invalid.Add("redirectUri", "The redirect uri must be a valid URL.")
		case err == nil && strings.TrimRight(parsed.Path, "/") != u20CallbackPath(provider):
			invalid.Add("redirectUri", "The redirect URI must end with "+u20CallbackPath(provider)+".")
		}
	}
	if base := strings.TrimSpace(u20Text(form.BaseURL)); base != "" &&
		(utf8.RuneCountInString(base) > 2048 || !u20ValidURL(base)) {
		invalid.Add("baseUrl", "The base url must be a valid URL.")
	}
	if utf8.RuneCountInString(u20Text(form.CustomLabel)) > 255 {
		invalid.Add("customLabel", "The custom label may not be greater than 255 characters.")
	}
	if utf8.RuneCountInString(u20Text(form.Scopes)) > 1000 {
		invalid.Add("scopes", "The scopes may not be greater than 1000 characters.")
	}
	if form.ClockSkewSeconds < 0 || form.ClockSkewSeconds > 600 {
		invalid.Add("clockSkewSeconds", "The clock skew seconds must be between 0 and 600.")
	}

	return invalid
}

func u20Pointer(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

func u20Diff[T comparable](changed *[]string, values db.Values, column string, current, next T) {
	if current != next {
		values[column] = next
		*changed = append(*changed, column)
	}
}

// u20DiffText compares a nullable text column with the form value, where the
// empty string means NULL.
func u20DiffText(changed *[]string, values db.Values, column string, current *string, next string) {
	if u20Text(current) == next {
		return
	}
	if next == "" {
		values[column] = nil
	} else {
		values[column] = next
	}
	*changed = append(*changed, column)
}
