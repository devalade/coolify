package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	manageddns "app/internal/dns"
	"app/internal/secretmanagers"
	"app/models"
	"app/policies"
)

// u17IntegrationProviders are the providers a token can name, in the order the
// PHP picker lists them.
var u17IntegrationProviders = []string{
	models.IntegrationProviderCloudflare,
	models.IntegrationProviderDoppler,
	models.IntegrationProviderInfisical,
	models.IntegrationProviderVault,
}

// U17IntegrationZone is one DNS zone of a Cloudflare token.
type U17IntegrationZone struct {
	ID                  int64   `json:"id"`
	Name                string  `json:"name"`
	AccountName         *string `json:"accountName"`
	ManagedRecordsCount int     `json:"managedRecordsCount"`
}

// U17IntegrationToken is one row of the integration token list.
type U17IntegrationToken struct {
	UUID          string               `json:"uuid"`
	Name          string               `json:"name"`
	Provider      string               `json:"provider"`
	ProviderName  string               `json:"providerName"`
	Capabilities  []string             `json:"capabilities"`
	AutomaticDNS  bool                 `json:"automaticDns"`
	ProxiedDNS    bool                 `json:"proxiedDns"`
	ZoneCount     int                  `json:"zoneCount"`
	ZonesSyncedAt *string              `json:"zonesSyncedAt"`
	Zones         []U17IntegrationZone `json:"zones"`
	CanUpdate     bool                 `json:"canUpdate"`
	CanDelete     bool                 `json:"canDelete"`
}

// U17IntegrationTokenPage is the props of the integration tokens page.
type U17IntegrationTokenPage struct {
	Tokens    []U17IntegrationToken `json:"tokens"`
	Providers []U17ScopeOption      `json:"providers"`
	CanCreate bool                  `json:"canCreate"`
}

// U17IntegrationTokenRequest is the create and edit form. The token field is
// empty on an edit that keeps the stored secret.
type U17IntegrationTokenRequest struct {
	Provider     string         `json:"provider"`
	Name         string         `json:"name"`
	Token        *string        `json:"token"`
	Capabilities []string       `json:"capabilities"`
	Metadata     map[string]any `json:"metadata"`
	AutomaticDNS *bool          `json:"automaticDns"`
	ProxiedDNS   *bool          `json:"proxiedDns"`
}

// U17IntegrationTokens answers GET /security/integration-tokens.
func U17IntegrationTokens(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.ViewAnyIntegrationToken(teamID)); failure != nil {
		return failure
	}

	tokens, err := model.Query[models.IntegrationToken]().
		WhereEq("team_id", teamID).
		OrderByDesc("created_at").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the integration tokens of team %d: %w", teamID, err))
	}

	rows := make([]U17IntegrationToken, 0, len(tokens))
	for index := range tokens {
		row, err := u17IntegrationTokenRow(r, &tokens[index])
		if err != nil {
			return web.Fail(err)
		}
		rows = append(rows, row)
	}

	return inertia.Render("Security/IntegrationTokens", inertia.Props{
		"tokens": rows,
		"providers": []U17ScopeOption{
			{Value: models.IntegrationProviderCloudflare, Label: "Cloudflare"},
			{Value: models.IntegrationProviderDoppler, Label: "Doppler"},
			{Value: models.IntegrationProviderInfisical, Label: "Infisical"},
			{Value: models.IntegrationProviderVault, Label: "HashiCorp Vault"},
		},
		"canCreate": true,
	})
}

// U17StoreIntegrationToken answers POST /security/integration-tokens.
func U17StoreIntegrationToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.CreateIntegrationToken(teamID)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17IntegrationTokenRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if failure := u17ValidateIntegrationForm(r, &form, true); failure != nil {
		return failure
	}

	provider := form.Provider
	secret := ""
	if form.Token != nil {
		secret = strings.TrimSpace(*form.Token)
	}
	capabilities := u17IntegrationCapabilities(provider, form.Capabilities)
	metadata := u17IntegrationMetadata(provider, form.Metadata, form.AutomaticDNS, form.ProxiedDNS)

	ok, connectionErr, err := u17ProviderAccepts(r, provider, secret, capabilities, metadata)
	if err != nil {
		return web.Fail(err)
	}
	if connectionErr {
		u17FlashToast(r, u17ToastError, u17ConnectionErrorMessage(provider))

		return web.Back()
	}
	if !ok {
		u17FlashToast(r, u17ToastError, u17ProviderErrorMessage(provider))

		return web.Back()
	}

	var stored *models.IntegrationToken
	err = db.Transaction(r, func(ctx context.Context) error {
		token := models.IntegrationToken{
			TeamID:       teamID,
			Provider:     provider,
			Name:         form.Name,
			Token:        integrationSecret(secret),
			Capabilities: db.NewJSON(capabilities),
		}
		if len(metadata) > 0 {
			token.Metadata = integrationMetadata(metadata)
		}
		if err := model.Create(ctx, &token); err != nil {
			return err
		}
		if provider == models.IntegrationProviderCloudflare {
			if _, err := manageddns.NewProvider().SyncZones(ctx, &token); err != nil {
				return err
			}
		}
		stored = &token

		return nil
	})
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			u17FlashToast(r, u17ToastError, u17ConnectionErrorMessage(provider))

			return web.Back()
		}
		return web.Fail(fmt.Errorf("create an integration token for team %d: %w", teamID, err))
	}

	audit.LogRequest(r, "ui.integration_token.created", map[string]any{
		"team_id":                teamID,
		"integration_token_uuid": stored.UUID,
		"integration_token_name": stored.Name,
		"provider":               stored.Provider,
	}, "")

	u17FlashToast(r, u17ToastSuccess, "Integration token added successfully.")

	return web.RedirectRoute("security.integration-tokens")
}

// U17UpdateIntegrationToken answers PATCH /security/integration-tokens/{uuid}.
func U17UpdateIntegrationToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17FindIntegrationToken(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdateIntegrationToken(token)); failure != nil {
		return failure
	}

	form, err := r.Validate[U17IntegrationTokenRequest]()
	if err != nil {
		return web.Fail(err)
	}
	if failure := u17ValidateIntegrationForm(r, &form, false); failure != nil {
		return failure
	}

	stored := u17StoredIntegrationMetadata(token)
	merged := map[string]any{}
	for key, value := range stored {
		merged[key] = value
	}
	for key, value := range form.Metadata {
		merged[key] = value
	}
	if token.Provider != models.IntegrationProviderCloudflare {
		merged = u17FilterIntegrationMetadata(merged)
	} else {
		merged = u17CloudflareMetadata(stored, form.AutomaticDNS, form.ProxiedDNS)
	}

	capabilities := u17IntegrationCapabilities(token.Provider, form.Capabilities)
	var newSecret *string
	if form.Token != nil && strings.TrimSpace(*form.Token) != "" {
		value := strings.TrimSpace(*form.Token)
		newSecret = &value
	}

	changedConnection := u17ChangedConnectionFields(token.Provider, stored, merged)
	if len(changedConnection) > 0 && newSecret == nil {
		return web.Invalid("newToken", u17ReenterSecretMessage(token.Provider))
	}

	capabilitiesChanged := !slices.Equal(sortedStrings(capabilities), sortedStrings(u17CapabilitiesOf(token)))
	metadataChanged := !u17EqualMaps(merged, stored)
	if newSecret != nil || capabilitiesChanged || metadataChanged {
		secret := token.Token.Value
		if newSecret != nil {
			secret = *newSecret
		}
		ok, connectionErr, err := u17ProviderAccepts(r, token.Provider, secret, capabilities, merged)
		if err != nil {
			return web.Fail(err)
		}
		if connectionErr {
			u17FlashToast(r, u17ToastError, u17ConnectionErrorMessage(token.Provider))

			return web.Back()
		}
		if !ok {
			u17FlashToast(r, u17ToastError, u17ProviderErrorMessage(token.Provider))

			return web.Back()
		}
	}

	values := db.Values{
		"name":         form.Name,
		"capabilities": db.NewJSON(capabilities),
		"metadata":     nil,
	}
	if len(merged) > 0 {
		values["metadata"] = integrationMetadata(merged)
	}
	if newSecret != nil {
		values["token"] = *newSecret
	}
	if err := model.Update(r, token, values); err != nil {
		return web.Fail(fmt.Errorf("update integration token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "ui.integration_token.updated", map[string]any{
		"team_id":                   token.TeamID,
		"integration_token_uuid":    token.UUID,
		"integration_token_name":    token.Name,
		"provider":                  token.Provider,
		"rotated":                   newSecret != nil,
		"connection_changed_fields": changedConnection,
	}, "")

	if token.Provider == models.IntegrationProviderCloudflare && (newSecret != nil || capabilitiesChanged) {
		if _, err := manageddns.NewProvider().SyncZones(r, token); err != nil {
			var urlErr *url.Error
			if errors.As(err, &urlErr) {
				u17FlashToast(r, u17ToastError, u17ConnectionErrorMessage(token.Provider))

				return web.Back()
			}
			u17FlashToast(r, u17ToastError, err.Error())

			return web.Back()
		}
	}

	u17FlashToast(r, u17ToastSuccess, "Integration token updated successfully.")

	return web.Back()
}

// U17DestroyIntegrationToken answers DELETE /security/integration-tokens/{uuid}.
func U17DestroyIntegrationToken(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17FindIntegrationToken(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.DeleteIntegrationToken(token)); failure != nil {
		return failure
	}

	blocker, err := token.DeletionBlocker(r)
	if err != nil {
		return web.Fail(err)
	}
	if blocker != "" {
		u17FlashToast(r, u17ToastError, blocker)

		return web.Back()
	}

	uuid, name, provider := token.UUID, token.Name, token.Provider
	if err := model.Delete(r, token); err != nil {
		return web.Fail(fmt.Errorf("delete integration token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "ui.integration_token.deleted", map[string]any{
		"team_id":                token.TeamID,
		"integration_token_uuid": uuid,
		"integration_token_name": name,
		"provider":               provider,
	}, "")

	u17FlashToast(r, u17ToastSuccess, "Integration token deleted successfully.")

	return web.Back()
}

// U17SyncIntegrationZones answers POST /security/integration-tokens/{uuid}/sync-zones.
func U17SyncIntegrationZones(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	teamID, failure := u17TeamID(r)
	if failure != nil {
		return failure
	}

	token, failure := u17FindIntegrationToken(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u17Authorize(r, policies.UpdateIntegrationToken(token)); failure != nil {
		return failure
	}

	count, err := manageddns.NewProvider().SyncZones(r, token)
	if err != nil {
		u17FlashToast(r, u17ToastError, err.Error())

		return web.Back()
	}

	u17FlashToast(r, u17ToastSuccess, fmt.Sprintf("Cloudflare zones refreshed. %d accessible zones found.", count))

	return web.Back()
}

func u17FindIntegrationToken(r *web.Request, teamID int64) (*models.IntegrationToken, *web.Response) {
	token, err := model.Query[models.IntegrationToken]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, u17NotFound("Integration token not found.")
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find integration token %q: %w", r.PathValue("uuid"), err))
	}

	return &token, nil
}

func u17IntegrationTokenRow(r *web.Request, token *models.IntegrationToken) (U17IntegrationToken, error) {
	row := U17IntegrationToken{
		UUID:         token.UUID,
		Name:         token.Name,
		Provider:     token.Provider,
		ProviderName: token.ProviderName(),
		Capabilities: u17CapabilitiesOf(token),
		Zones:        []U17IntegrationZone{},
	}
	if token.Provider == models.IntegrationProviderCloudflare {
		row.AutomaticDNS = token.AutomaticDNSEnabled()
		row.ProxiedDNS = token.ProxiedDNSEnabled()
		if synced, ok := u17StoredIntegrationMetadata(token)["zones_synced_at"].(string); ok {
			row.ZonesSyncedAt = &synced
		}
	}

	zones, err := db.Table("dns_provider_zones").
		WhereEq("integration_token_id", token.ID).
		OrderBy("name").
		Get[models.DnsProviderZone](r)
	if err != nil {
		return row, fmt.Errorf("list the DNS zones of integration token %d: %w", token.ID, err)
	}
	row.ZoneCount = len(zones)
	for _, zone := range zones {
		count, err := db.Table("managed_dns_records").WhereEq("dns_provider_zone_id", zone.ID).Count(r)
		if err != nil {
			return row, fmt.Errorf("count the DNS records of zone %d: %w", zone.ID, err)
		}
		row.Zones = append(row.Zones, U17IntegrationZone{
			ID:                  zone.ID,
			Name:                zone.Name,
			AccountName:         zone.AccountName,
			ManagedRecordsCount: count,
		})
	}

	canUpdate, err := auth.Can(r, policies.UpdateIntegrationToken(token))
	if err != nil {
		return row, err
	}
	canDelete, err := auth.Can(r, policies.DeleteIntegrationToken(token))
	if err != nil {
		return row, err
	}
	row.CanUpdate = canUpdate
	row.CanDelete = canDelete

	return row, nil
}

func u17ValidateIntegrationForm(r *web.Request, form *U17IntegrationTokenRequest, creating bool) *web.Response {
	if creating {
		if !slices.Contains(u17IntegrationProviders, form.Provider) {
			return web.Invalid("provider", "The selected provider is invalid.")
		}
	}
	if strings.TrimSpace(form.Name) == "" {
		return web.Invalid("name", "The name field is required.")
	}
	if len([]rune(form.Name)) > 255 {
		return web.Invalid("name", "The name field must not be greater than 255 characters.")
	}
	if creating && (form.Token == nil || strings.TrimSpace(*form.Token) == "") {
		return web.Invalid("token", "The token field is required.")
	}
	if form.Provider == models.IntegrationProviderDoppler && form.Token != nil {
		token := strings.TrimSpace(*form.Token)
		if token != "" && !strings.HasPrefix(token, "dp.st.") && !strings.HasPrefix(token, "dp.sa.") {
			return web.Invalid("token", "Use a Doppler service token (dp.st.*) or service account token (dp.sa.*).")
		}
	}

	capabilities := u17IntegrationCapabilities(form.Provider, form.Capabilities)
	if len(capabilities) == 0 {
		return web.Invalid("capabilities", "Select at least one capability.")
	}
	for _, capability := range capabilities {
		if !slices.Contains(models.AllowedCapabilities(form.Provider), capability) {
			return web.Invalid("capabilities", "The selected capability is invalid.")
		}
	}

	switch form.Provider {
	case models.IntegrationProviderInfisical:
		if u17MetadataString(form.Metadata, "base_url") == "" {
			return web.Invalid("metadata.base_url", "The base URL field is required.")
		}
		if u17MetadataString(form.Metadata, "client_id") == "" {
			return web.Invalid("metadata.client_id", "The client ID field is required.")
		}
		if !u17ValidHTTPURL(u17MetadataString(form.Metadata, "base_url")) {
			return web.Invalid("metadata.base_url", "The base URL field must be a valid URL.")
		}
	case models.IntegrationProviderVault:
		if u17MetadataString(form.Metadata, "base_url") == "" {
			return web.Invalid("metadata.base_url", "The base URL field is required.")
		}
		if !u17ValidHTTPURL(u17MetadataString(form.Metadata, "base_url")) {
			return web.Invalid("metadata.base_url", "The base URL field must be a valid URL.")
		}
	}
	if timeout := u17MetadataInt(form.Metadata, "timeout"); timeout != nil && (*timeout < 1 || *timeout > 300) {
		return web.Invalid("metadata.timeout", "The request timeout must be between 1 and 300.")
	}

	return nil
}

func u17IntegrationCapabilities(provider string, values []string) []string {
	capabilities := append([]string{}, values...)
	slices.Sort(capabilities)
	capabilities = slices.Compact(capabilities)
	if provider == models.IntegrationProviderCloudflare && slices.Contains(capabilities, "tunnel") && !slices.Contains(capabilities, "dns") {
		capabilities = append(capabilities, "dns")
		slices.Sort(capabilities)
	}

	return capabilities
}

func u17IntegrationMetadata(provider string, metadata map[string]any, automaticDNS, proxiedDNS *bool) map[string]any {
	if provider == models.IntegrationProviderCloudflare {
		return u17CloudflareMetadata(map[string]any{}, automaticDNS, proxiedDNS)
	}

	return u17FilterIntegrationMetadata(metadata)
}

func u17FilterIntegrationMetadata(metadata map[string]any) map[string]any {
	filtered := map[string]any{}
	for _, key := range []string{"base_url", "client_id", "namespace"} {
		if value := u17MetadataString(metadata, key); value != "" {
			filtered[key] = value
		}
	}
	if timeout := u17MetadataInt(metadata, "timeout"); timeout != nil {
		filtered["timeout"] = *timeout
	}
	if len(filtered) == 0 {
		return nil
	}

	return filtered
}

func u17CloudflareMetadata(stored map[string]any, automaticDNS, proxiedDNS *bool) map[string]any {
	metadata := map[string]any{}
	for key, value := range stored {
		if key == "automatic_dns" || key == "proxied_dns" {
			continue
		}
		metadata[key] = value
	}
	if automaticDNS != nil && !*automaticDNS {
		metadata["automatic_dns"] = false
	}
	if proxiedDNS != nil && *proxiedDNS {
		metadata["proxied_dns"] = true
	}
	if len(metadata) == 0 {
		return nil
	}

	return metadata
}

func u17StoredIntegrationMetadata(token *models.IntegrationToken) map[string]any {
	if token.Metadata == nil {
		return map[string]any{}
	}
	if values, ok := token.Metadata.V.(map[string]any); ok {
		return values
	}

	return map[string]any{}
}

func u17CapabilitiesOf(token *models.IntegrationToken) []string {
	if token.Capabilities.V == nil {
		return []string{}
	}

	return append([]string{}, token.Capabilities.V...)
}

func u17MetadataString(metadata map[string]any, key string) string {
	value, ok := metadata[key].(string)
	if !ok {
		return ""
	}

	return strings.TrimSpace(value)
}

func u17MetadataInt(metadata map[string]any, key string) *int {
	switch value := metadata[key].(type) {
	case float64:
		number := int(value)
		if value == float64(number) {
			return &number
		}
	case int:
		return &value
	case int64:
		number := int(value)
		return &number
	case string:
		if strings.TrimSpace(value) == "" {
			return nil
		}
		if number, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			return &number
		}
	}

	return nil
}

func u17ValidHTTPURL(value string) bool {
	parsed, err := url.Parse(value)

	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func u17ChangedConnectionFields(provider string, stored, updated map[string]any) []string {
	fields := []string{}
	switch provider {
	case models.IntegrationProviderVault:
		fields = []string{"base_url", "namespace"}
	case models.IntegrationProviderInfisical:
		fields = []string{"base_url", "client_id"}
	}
	changed := []string{}
	for _, field := range fields {
		if u17MetadataString(stored, field) != u17MetadataString(updated, field) {
			changed = append(changed, field)
		}
	}

	return changed
}

func u17ReenterSecretMessage(provider string) string {
	switch provider {
	case models.IntegrationProviderInfisical:
		return "Enter the client secret again when you change the base URL or the client ID."
	case models.IntegrationProviderVault:
		return "Enter the token again when you change the base URL or the namespace."
	}

	return "Enter the token again when you change the connection settings."
}

func u17ConnectionErrorMessage(provider string) string {
	return "Could not connect to the " + u17ProviderName(provider) + " API. Check the network connection of Coolify and try again."
}

func u17ProviderErrorMessage(provider string) string {
	switch provider {
	case models.IntegrationProviderCloudflare:
		return "The token could not access the selected Cloudflare capabilities. Check its permissions and zone resources."
	case models.IntegrationProviderDoppler:
		return "The Doppler token could not be verified. Check the token and its access."
	case models.IntegrationProviderInfisical:
		return "Infisical login failed. Check the base URL, the client ID, and the client secret."
	case models.IntegrationProviderVault:
		return "The Vault token could not be verified. Check the base URL, the namespace, and the token."
	}

	return "The token could not be verified."
}

func u17ProviderName(provider string) string {
	switch provider {
	case models.IntegrationProviderCloudflare:
		return "Cloudflare"
	case models.IntegrationProviderDoppler:
		return "Doppler"
	case models.IntegrationProviderInfisical:
		return "Infisical"
	case models.IntegrationProviderVault:
		return "HashiCorp Vault"
	}

	return provider
}

func integrationSecret(value string) crypt.Encrypted[string] {
	return crypt.Encrypted[string]{Value: value}
}

func integrationMetadata(value map[string]any) *db.JSON[any] {
	column := db.NewJSON[any](value)

	return &column
}

func sortedStrings(values []string) []string {
	sorted := append([]string{}, values...)
	slices.Sort(sorted)

	return sorted
}

func u17EqualMaps(first, second map[string]any) bool {
	if len(first) != len(second) {
		return false
	}
	for key, value := range first {
		other, ok := second[key]
		if !ok || fmt.Sprintf("%v", value) != fmt.Sprintf("%v", other) {
			return false
		}
	}

	return true
}

// u17ProviderAccepts asks the provider whether it accepts the token. A
// connection failure is reported separately, as the PHP page shows it.
func u17ProviderAccepts(r *web.Request, provider, secret string, capabilities []string, metadata map[string]any) (bool, bool, error) {
	switch provider {
	case models.IntegrationProviderCloudflare:
		return u17ValidateCloudflareToken(r, secret, capabilities)
	case models.IntegrationProviderDoppler:
		return secretmanagers.NewDoppler(secret).Validate(r), false, nil
	case models.IntegrationProviderInfisical:
		timeout := u17MetadataInt(metadata, "timeout")
		client, err := secretmanagers.NewInfisical(r, u17MetadataStringOr(metadata, "base_url", "https://app.infisical.com"), u17MetadataString(metadata, "client_id"), secret, timeout)
		if err != nil {
			return false, false, nil
		}

		return client.Validate(r), false, nil
	case models.IntegrationProviderVault:
		timeout := u17MetadataInt(metadata, "timeout")
		var namespace *string
		if value := u17MetadataString(metadata, "namespace"); value != "" {
			namespace = &value
		}
		client, err := secretmanagers.NewVault(r, u17MetadataString(metadata, "base_url"), secret, namespace, timeout)
		if err != nil {
			return false, false, nil
		}

		return client.Validate(r), false, nil
	}

	return false, false, nil
}

func u17MetadataStringOr(metadata map[string]any, key, fallback string) string {
	if value := u17MetadataString(metadata, key); value != "" {
		return value
	}

	return fallback
}

func u17ValidateCloudflareToken(r *web.Request, secret string, capabilities []string) (bool, bool, error) {
	status, body, err := u17CloudflareGet(r, secret, "/user/tokens/verify", nil)
	if err != nil {
		return false, true, nil
	}
	var verification struct {
		Result struct {
			Status string `json:"status"`
		} `json:"result"`
	}
	if status < 200 || status >= 300 || json.Unmarshal(body, &verification) != nil || verification.Result.Status != "active" {
		return false, false, nil
	}
	if !slices.Contains(capabilities, "dns") {
		return true, false, nil
	}

	status, body, err = u17CloudflareGet(r, secret, "/zones", url.Values{"per_page": {"1"}})
	if err != nil {
		return false, true, nil
	}
	var zones struct {
		Result []struct {
			ID      string `json:"id"`
			Account struct {
				ID string `json:"id"`
			} `json:"account"`
		} `json:"result"`
	}
	if status < 200 || status >= 300 || json.Unmarshal(body, &zones) != nil || len(zones.Result) == 0 || zones.Result[0].ID == "" {
		return false, false, nil
	}

	status, _, err = u17CloudflareGet(r, secret, "/zones/"+zones.Result[0].ID+"/dns_records", url.Values{"per_page": {"1"}})
	if err != nil {
		return false, true, nil
	}
	if status < 200 || status >= 300 {
		return false, false, nil
	}

	if slices.Contains(capabilities, "tunnel") {
		accountID := zones.Result[0].Account.ID
		if accountID == "" {
			return false, false, nil
		}
		status, _, err = u17CloudflareGet(r, secret, "/accounts/"+accountID+"/cfd_tunnel", url.Values{"per_page": {"1"}, "is_deleted": {"false"}})
		if err != nil {
			return false, true, nil
		}
		if status < 200 || status >= 300 {
			return false, false, nil
		}
	}

	return true, false, nil
}

func u17CloudflareGet(r *web.Request, secret, path string, query url.Values) (int, []byte, error) {
	target := "https://api.cloudflare.com/client/v4" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+secret)
	request.Header.Set("Accept", "application/json")

	response, err := (&http.Client{Timeout: 30 * time.Second}).Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return 0, nil, err
	}

	return response.StatusCode, body, nil
}
