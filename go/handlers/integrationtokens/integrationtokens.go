// Package integrationtokens serves the integration tokens of the REST API: the
// Cloudflare, Doppler, Infisical, and Vault credentials of a team.
package integrationtokens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/audit"
	manageddns "app/internal/dns"
	"app/internal/secretmanagers"
	"app/middleware"
	"app/models"
)

// a19Providers are the providers a token can name, in the order the PHP model
// lists them.
var a19Providers = []string{
	models.IntegrationProviderCloudflare,
	models.IntegrationProviderDoppler,
	models.IntegrationProviderInfisical,
	models.IntegrationProviderVault,
}

// a19StoreFields are the fields a create call allows.
var a19StoreFields = []string{"provider", "name", "token", "capabilities", "automatic_dns", "proxied_dns", "metadata"}

// a19UpdateFields are the fields an update call allows.
var a19UpdateFields = []string{"name", "token", "capabilities", "automatic_dns", "proxied_dns", "metadata"}

// Index lists the integration tokens of the token team, newest first.
func Index(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return apiresponse.A19Unauthenticated()
	}
	if failure := a19RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	tokens, err := model.Query[models.IntegrationToken]().
		WhereEq("team_id", teamID).
		OrderByDesc("created_at").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the integration tokens of team %d: %w", teamID, err))
	}

	bodies := make([]map[string]any, 0, len(tokens))
	for index := range tokens {
		count, err := a19ZoneCount(r, tokens[index].ID)
		if err != nil {
			return web.Fail(err)
		}
		bodies = append(bodies, a19TokenData(&tokens[index], count))
	}

	return web.JSON(bodies)
}

// Show answers one integration token of the token team.
func Show(r *web.Request) *web.Response {
	token, teamID, failure := a19Find(r)
	if failure != nil {
		return failure
	}
	if failure := a19RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	count, err := a19ZoneCount(r, token.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a19TokenData(token, count))
}

// Store creates and validates an integration token. A Cloudflare token also
// gets its zones; it is not stored when they cannot be read.
func Store(r *web.Request) *web.Response {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return apiresponse.A19Unauthenticated()
	}
	if failure := a19RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	body, invalid := apiresponse.A16DecodeBody(r)
	if invalid != nil {
		return invalid
	}

	provider, _ := body["provider"].(string)
	if value, present := body["capabilities"]; !present || value == nil {
		if provider == models.IntegrationProviderCloudflare {
			body["capabilities"] = []any{"dns"}
		} else {
			body["capabilities"] = []any{"secrets"}
		}
	}

	fields := a19ValidateBody(body, provider, true)
	a19AddExtraFields(body, a19StoreFields, fields)
	if len(fields) > 0 {
		return apiresponse.A19ValidationFailed(fields)
	}

	name, _ := body["name"].(string)
	secret, _ := body["token"].(string)
	capabilities := a19Capabilities(body)
	metadata := a19Metadata(body)
	automaticDNS := a19BoolDefault(body, "automatic_dns", true)
	proxiedDNS := a19BoolDefault(body, "proxied_dns", false)

	token, connectionErr, err := a19Create(r, teamID, provider, name, secret, capabilities, metadata, automaticDNS, proxiedDNS)
	if err != nil {
		return a19SyncFailure(provider, err)
	}
	if connectionErr {
		return apiresponse.A19Message(http.StatusBadGateway, a19ConnectionError(provider))
	}
	if token == nil {
		return apiresponse.A19Message(http.StatusBadRequest, a19ProviderError(provider))
	}

	audit.LogRequest(r, "api.integration_token.created", map[string]any{
		"team_id":                teamID,
		"integration_token_uuid": token.UUID,
		"provider":               token.Provider,
	}, "")

	return web.JSON(map[string]any{"uuid": token.UUID}).WithStatus(http.StatusCreated)
}

// Update renames an integration token, rotates its secret, or changes its
// capabilities and settings.
func Update(r *web.Request) *web.Response {
	token, teamID, failure := a19Find(r)
	if failure != nil {
		return failure
	}
	if failure := a19RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	body, invalid := apiresponse.A16DecodeBody(r)
	if invalid != nil {
		return invalid
	}

	stored := a19StoredMetadata(token)
	mergedMetadata := stored
	if provided, ok := body["metadata"].(map[string]any); ok {
		mergedMetadata = map[string]any{}
		for key, value := range stored {
			mergedMetadata[key] = value
		}
		for key, value := range provided {
			mergedMetadata[key] = value
		}
	}

	// The rules validate the whole token, with the stored values of the fields
	// the body leaves out.
	merged := map[string]any{
		"name":         a19ValueOr(body, "name", token.Name),
		"capabilities": a19ValueOr(body, "capabilities", a19CapabilitiesOf(token)),
		"metadata":     mergedMetadata,
	}
	if value, present := body["token"]; present {
		merged["token"] = value
	}
	fields := a19ValidateBody(merged, token.Provider, false)
	a19ValidateFlags(body, token.Provider, fields)
	a19AddExtraFields(body, a19UpdateFields, fields)
	if len(fields) > 0 {
		return apiresponse.A19ValidationFailed(fields)
	}

	name, _ := merged["name"].(string)
	var newSecret *string
	if value, present := body["token"]; present && value != nil {
		if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
			newSecret = &text
		}
	}
	capabilities := a19Capabilities(merged)
	metadata := a19FilterFilled(mergedMetadata)
	if token.Provider == models.IntegrationProviderCloudflare {
		metadata = a19CloudflareMetadata(token, a19BoolDefault(body, "automatic_dns", token.AutomaticDNSEnabled()), a19BoolDefault(body, "proxied_dns", token.ProxiedDNSEnabled()))
	}
	changed := a19ChangedConnectionFields(token.Provider, stored, metadata)
	if len(changed) > 0 && newSecret == nil {
		return apiresponse.A19ValidationFailed(map[string][]string{"token": {a19ReenterSecretMessage(token.Provider)}})
	}

	capabilitiesChanged := !slices.Equal(sortedCopy(capabilities), sortedCopy(a19CapabilitiesOf(token)))
	metadataChanged := !a19EqualMaps(metadata, stored)

	if newSecret != nil || capabilitiesChanged || metadataChanged {
		ok, connectionErr, err := a19ProviderAccepts(r, token.Provider, a19SecretOr(newSecret, token.Token.Value), capabilities, metadata)
		if err != nil {
			return web.Fail(err)
		}
		if connectionErr {
			return apiresponse.A19Message(http.StatusBadGateway, a19ConnectionError(token.Provider))
		}
		if !ok {
			return apiresponse.A19Message(http.StatusBadRequest, a19ProviderError(token.Provider))
		}
	}

	values := db.Values{"name": name, "capabilities": db.NewJSON(capabilities)}
	if metadata != nil {
		values["metadata"] = db.NewJSON[any](metadata)
	} else {
		values["metadata"] = nil
	}
	if newSecret != nil {
		values["token"] = *newSecret
	}
	if err := model.Update(r, token, values); err != nil {
		return web.Fail(fmt.Errorf("update integration token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "api.integration_token.updated", map[string]any{
		"team_id":                   token.TeamID,
		"integration_token_uuid":    token.UUID,
		"integration_token_name":    token.Name,
		"provider":                  token.Provider,
		"rotated":                   newSecret != nil,
		"connection_changed_fields": changed,
	}, "")

	if slices.Contains(changed, "base_url") {
		audit.LogRequest(r, "api.integration_token.base_url_changed", map[string]any{
			"team_id":                token.TeamID,
			"integration_token_uuid": token.UUID,
			"integration_token_name": token.Name,
			"provider":               token.Provider,
			"previous_base_url":      stored["base_url"],
			"base_url":               metadata["base_url"],
		}, models.AuditLevelWarning)
	}

	if token.Provider == models.IntegrationProviderCloudflare && (newSecret != nil || capabilitiesChanged) {
		provider := manageddns.NewProvider()
		if _, err := provider.SyncZones(r, token); err != nil {
			return a19SyncFailure(token.Provider, err)
		}
	}

	refreshed, err := model.Find[models.IntegrationToken](r, token.ID)
	if err != nil {
		return web.Fail(fmt.Errorf("reload integration token %d: %w", token.ID, err))
	}
	count, err := a19ZoneCount(r, refreshed.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a19TokenData(&refreshed, count))
}

// Destroy deletes an integration token that no resource and no DNS record uses.
func Destroy(r *web.Request) *web.Response {
	token, teamID, failure := a19Find(r)
	if failure != nil {
		return failure
	}
	if failure := a19RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	blocker, err := token.DeletionBlocker(r)
	if err != nil {
		return web.Fail(err)
	}
	if blocker != "" {
		return apiresponse.A19Message(http.StatusConflict, blocker)
	}

	uuid, name, provider := token.UUID, token.Name, token.Provider
	if err := model.Delete(r, token); err != nil {
		return web.Fail(fmt.Errorf("delete integration token %d: %w", token.ID, err))
	}

	audit.LogRequest(r, "api.integration_token.deleted", map[string]any{
		"team_id":                token.TeamID,
		"integration_token_uuid": uuid,
		"integration_token_name": name,
		"provider":               provider,
	}, "")

	return apiresponse.A19Message(http.StatusOK, "Integration token deleted.")
}

// SyncZones reads the DNS zones of a Cloudflare token again.
func SyncZones(r *web.Request) *web.Response {
	token, teamID, failure := a19Find(r)
	if failure != nil {
		return failure
	}
	if failure := a19RequireAdmin(r, teamID); failure != nil {
		return failure
	}

	if token.Provider != models.IntegrationProviderCloudflare {
		return apiresponse.A19Message(http.StatusUnprocessableEntity, "Only Cloudflare tokens have DNS zones.")
	}

	provider := manageddns.NewProvider()
	count, err := provider.SyncZones(r, token)
	if err != nil {
		return a19SyncFailure(token.Provider, err)
	}

	return web.JSON(map[string]any{"zones_count": count})
}

func a19Find(r *web.Request) (*models.IntegrationToken, int64, *web.Response) {
	teamID, ok := middleware.A16TeamID(r)
	if !ok {
		return nil, 0, apiresponse.A19Unauthenticated()
	}

	token, err := model.Query[models.IntegrationToken]().
		WhereEq("team_id", teamID).
		WhereEq("uuid", r.PathValue("uuid")).
		First(r)
	if db.IsNotFound(err) {
		return nil, teamID, apiresponse.A19Message(http.StatusNotFound, "Integration token not found.")
	}
	if err != nil {
		return nil, teamID, web.Fail(fmt.Errorf("find integration token %q: %w", r.PathValue("uuid"), err))
	}

	return &token, teamID, nil
}

func a19ZoneCount(r *web.Request, tokenID int64) (int, error) {
	count, err := db.Table("dns_provider_zones").WhereEq("integration_token_id", tokenID).Count(r)
	if err != nil {
		return 0, fmt.Errorf("count the DNS zones of integration token %d: %w", tokenID, err)
	}

	return count, nil
}

// a19TokenData is the API view of one token: no secret, and no provider
// settings, which a base URL can carry credentials in.
func a19TokenData(token *models.IntegrationToken, zoneCount int) map[string]any {
	capabilities := a19CapabilitiesOf(token)
	data := map[string]any{
		"uuid":         token.UUID,
		"name":         token.Name,
		"provider":     token.Provider,
		"capabilities": capabilities,
	}
	if token.Provider == models.IntegrationProviderCloudflare {
		metadata := a19StoredMetadata(token)
		data["automatic_dns"] = token.AutomaticDNSEnabled()
		data["proxied_dns"] = token.ProxiedDNSEnabled()
		data["dns_zones_count"] = zoneCount
		data["zones_synced_at"] = metadata["zones_synced_at"]
	}
	data["created_at"] = a19Time(token.CreatedAt)
	data["updated_at"] = a19Time(token.UpdatedAt)

	return data
}

func a19Encrypted(value string) crypt.Encrypted[string] {
	return crypt.Encrypted[string]{Value: value}
}

func a19JSON(value map[string]any) *db.JSON[any] {
	column := db.NewJSON[any](value)

	return &column
}

func a19Time(value *time.Time) any {
	if value == nil {
		return nil
	}

	return *value
}

// a19ValidateBody checks the token fields with the rules and messages of
// CreateIntegrationToken::rules and UpdateIntegrationToken::rules.
func a19ValidateBody(body map[string]any, provider string, creating bool) map[string][]string {
	errors := map[string][]string{}

	if creating {
		a19RequiredString(body, "provider", errors)
		if value, ok := body["provider"].(string); !ok || !slices.Contains(a19Providers, value) {
			a19AddOnly(errors, "provider", "The selected provider is invalid.")
		}
	}
	a19RequiredString(body, "name", errors)
	if name, ok := body["name"].(string); ok && len([]rune(name)) > 255 {
		a19AddOnly(errors, "name", "The name field must not be greater than 255 characters.")
	}

	if creating {
		a19RequiredString(body, "token", errors)
	} else if value, present := body["token"]; present && value != nil {
		if _, ok := value.(string); !ok {
			a19AddOnly(errors, "token", "The token field must be a string.")
		}
	}
	if provider == models.IntegrationProviderDoppler {
		if token, ok := body["token"].(string); ok && token != "" &&
			!strings.HasPrefix(token, "dp.st.") && !strings.HasPrefix(token, "dp.sa.") {
			a19AddOnly(errors, "token", "The token field format is invalid.")
		}
	}

	capabilities, ok := body["capabilities"].([]any)
	if !ok {
		if _, typed := body["capabilities"].([]string); !typed {
			a19Only(errors, "capabilities", "The capabilities field must be an array.")
		} else {
			capabilities = a19AnyList(body["capabilities"])
		}
	}
	if len(capabilities) == 0 {
		a19Only(errors, "capabilities", "The capabilities field must have at least 1 item.")
	}
	allowedCapabilities := models.AllowedCapabilities(provider)
	values := make([]string, 0, len(capabilities))
	for index, raw := range capabilities {
		value, ok := raw.(string)
		if !ok || !slices.Contains(allowedCapabilities, value) {
			a19AddOnly(errors, fmt.Sprintf("capabilities.%d", index), "The selected capabilities."+fmt.Sprint(index)+" is invalid.")
			continue
		}
		values = append(values, value)
	}
	if slices.Contains(values, "tunnel") && !slices.Contains(values, "dns") {
		a19AddOnly(errors, "capabilities", "Cloudflare Tunnel also needs the DNS capability.")
	}

	if provider != models.IntegrationProviderCloudflare {
		if _, present := body["metadata"]; present && body["metadata"] != nil {
			if _, ok := body["metadata"].(map[string]any); !ok {
				a19AddOnly(errors, "metadata", "The metadata field must be an array.")
			}
		}
	}

	metadata, _ := body["metadata"].(map[string]any)
	switch provider {
	case models.IntegrationProviderInfisical:
		a19RequiredMetadata(metadata, "base_url", errors)
		a19RequiredMetadata(metadata, "client_id", errors)
		a19MetadataURL(metadata, "base_url", errors)
		a19MetadataTimeout(metadata, errors)
	case models.IntegrationProviderVault:
		a19RequiredMetadata(metadata, "base_url", errors)
		a19MetadataURL(metadata, "base_url", errors)
		a19MetadataTimeout(metadata, errors)
	}

	return errors
}

// a19ValidateFlags applies the automatic_dns, proxied_dns, and metadata rules,
// which a Cloudflare token accepts and the other providers prohibit.
func a19ValidateFlags(body map[string]any, provider string, errors map[string][]string) {
	cloudflare := provider == models.IntegrationProviderCloudflare
	if !cloudflare {
		for _, field := range []string{"automatic_dns", "proxied_dns"} {
			if _, present := body[field]; present {
				a19AddOnly(errors, field, "The "+a19Words(field)+" field is prohibited.")
			}
		}

		return
	}

	if _, present := body["metadata"]; present && body["metadata"] != nil {
		a19AddOnly(errors, "metadata", "The metadata field is prohibited.")
	}
	for _, field := range []string{"automatic_dns", "proxied_dns"} {
		if value, present := body[field]; present && value != nil {
			if _, ok := value.(bool); !ok {
				a19AddOnly(errors, field, "The "+a19Words(field)+" field must be true or false.")
			}
		}
	}
}

func a19AddExtraFields(body map[string]any, allowed []string, errors map[string][]string) {
	for key := range body {
		if !slices.Contains(allowed, key) {
			a19AddOnly(errors, key, "This field is not allowed.")
		}
	}
}

// a19RequiredString adds the required error for a missing or non-string field.
func a19RequiredString(body map[string]any, field string, errors map[string][]string) {
	value, present := body[field]
	if !present || value == nil {
		a19AddOnly(errors, field, "This field is required.")

		return
	}
	if _, ok := value.(string); !ok {
		a19AddOnly(errors, field, "The "+a19Words(field)+" field must be a string.")
	}
}

func a19RequiredMetadata(metadata map[string]any, field string, errors map[string][]string) {
	value, present := metadata[field]
	if !present || value == nil {
		a19AddOnly(errors, "metadata."+field, "This field is required.")

		return
	}
	if text, ok := value.(string); !ok || strings.TrimSpace(text) == "" {
		a19AddOnly(errors, "metadata."+field, "This field is required.")
	}
}

func a19MetadataURL(metadata map[string]any, field string, errors map[string][]string) {
	value, ok := metadata[field].(string)
	if !ok || value == "" {
		return
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		a19AddOnly(errors, "metadata."+field, "The metadata."+field+" field must be a valid URL.")
	}
}

func a19MetadataTimeout(metadata map[string]any, errors map[string][]string) {
	value, present := metadata["timeout"]
	if !present || value == nil {
		return
	}
	timeout, ok := a19Int(value)
	if !ok {
		a19AddOnly(errors, "metadata.timeout", "The metadata.timeout field must be an integer.")

		return
	}
	if timeout < 1 || timeout > 300 {
		a19AddOnly(errors, "metadata.timeout", "The metadata.timeout field must be between 1 and 300.")
	}
}

// a19AddOnly adds message to field unless the field already reports an error,
// so a later rule does not repeat the first failure.
func a19AddOnly(errors map[string][]string, field, message string) {
	if len(errors[field]) > 0 {
		return
	}
	errors[field] = []string{message}
}

func a19Only(errors map[string][]string, field, message string) {
	errors[field] = []string{message}
}

// a19Words is Laravel's displayable attribute: underscores become spaces.
func a19Words(field string) string {
	return strings.ReplaceAll(field, "_", " ")
}

func a19Capabilities(body map[string]any) []string {
	return a19CapabilitiesOfValue(body["capabilities"])
}

func a19CapabilitiesOf(token *models.IntegrationToken) []string {
	if token.Capabilities.V == nil {
		return []string{}
	}

	return append([]string{}, token.Capabilities.V...)
}

func a19CapabilitiesOfValue(value any) []string {
	switch typed := value.(type) {
	case []string:
		return append([]string{}, typed...)
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				result = append(result, text)
			}
		}

		return result
	}

	return []string{}
}

func a19AnyList(value any) []any {
	switch typed := value.(type) {
	case []string:
		result := make([]any, 0, len(typed))
		for _, item := range typed {
			result = append(result, item)
		}

		return result
	case []any:
		return typed
	}

	return nil
}

func a19Metadata(body map[string]any) map[string]any {
	metadata, _ := body["metadata"].(map[string]any)

	return metadata
}

func a19StoredMetadata(token *models.IntegrationToken) map[string]any {
	if token.Metadata == nil {
		return map[string]any{}
	}
	metadata, ok := token.Metadata.V.(map[string]any)
	if !ok {
		return map[string]any{}
	}

	return metadata
}

// a19FilterFilled drops the blank values of a metadata map, as array_filter
// with filled() does.
func a19FilterFilled(metadata map[string]any) map[string]any {
	filtered := make(map[string]any, len(metadata))
	for key, value := range metadata {
		if a19Filled(value) {
			filtered[key] = value
		}
	}
	if len(filtered) == 0 {
		return nil
	}

	return filtered
}

func a19Filled(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	case bool:
		return typed
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}

	return true
}

func a19CloudflareMetadata(token *models.IntegrationToken, automaticDNS, proxiedDNS bool) map[string]any {
	metadata := map[string]any{}
	for key, value := range a19StoredMetadata(token) {
		if key == "automatic_dns" || key == "proxied_dns" {
			continue
		}
		metadata[key] = value
	}
	if !automaticDNS {
		metadata["automatic_dns"] = false
	}
	if proxiedDNS {
		metadata["proxied_dns"] = true
	}
	if len(metadata) == 0 {
		return nil
	}

	return metadata
}

func a19ValueOr(body map[string]any, key string, fallback any) any {
	if value, present := body[key]; present && value != nil {
		return value
	}

	return fallback
}

func a19BoolDefault(body map[string]any, key string, fallback bool) bool {
	if value, ok := body[key].(bool); ok {
		return value
	}

	return fallback
}

func a19Int(value any) (int, bool) {
	switch typed := value.(type) {
	case float64:
		return int(typed), typed == float64(int(typed))
	case int:
		return typed, true
	case int64:
		return int(typed), true
	}

	return 0, false
}

func a19SecretOr(secret *string, fallback string) string {
	if secret != nil {
		return *secret
	}

	return fallback
}

func a19EqualMaps(first, second map[string]any) bool {
	if len(first) != len(second) {
		return false
	}
	for key, value := range first {
		other, ok := second[key]
		if !ok || !a19EqualValues(value, other) {
			return false
		}
	}

	return true
}

func a19EqualValues(first, second any) bool {
	switch left := first.(type) {
	case float64:
		right, ok := second.(float64)

		return ok && left == right
	case []any:
		right, ok := second.([]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for index := range left {
			if !a19EqualValues(left[index], right[index]) {
				return false
			}
		}

		return true
	}

	return first == second
}

func sortedCopy(values []string) []string {
	copied := append([]string{}, values...)
	slices.Sort(copied)

	return copied
}

func a19ConnectionFields(provider string) []string {
	switch provider {
	case models.IntegrationProviderVault:
		return []string{"base_url", "namespace"}
	case models.IntegrationProviderInfisical:
		return []string{"base_url", "client_id"}
	}

	return nil
}

func a19ChangedConnectionFields(provider string, stored, updated map[string]any) []string {
	changed := make([]string, 0, 2)
	for _, field := range a19ConnectionFields(provider) {
		if a19MetadataString(stored, field) != a19MetadataString(updated, field) {
			changed = append(changed, field)
		}
	}

	return changed
}

func a19MetadataString(metadata map[string]any, field string) string {
	value, _ := metadata[field].(string)

	return value
}

func a19ReenterSecretMessage(provider string) string {
	switch provider {
	case models.IntegrationProviderInfisical:
		return "Enter the client secret again when you change the base URL or the client ID."
	case models.IntegrationProviderVault:
		return "Enter the token again when you change the base URL or the namespace."
	}

	return "Enter the token again when you change the connection settings."
}

// a19Create validates the token at its provider and stores it, with the zones
// of a Cloudflare token in the same transaction.
func a19Create(r *web.Request, teamID int64, provider, name, secret string, capabilities []string, metadata map[string]any, automaticDNS, proxiedDNS bool) (*models.IntegrationToken, bool, error) {
	metadata = a19FilterFilled(metadata)
	if metadata == nil {
		metadata = map[string]any{}
	}
	if provider == models.IntegrationProviderCloudflare && !automaticDNS {
		metadata["automatic_dns"] = false
	}
	if provider == models.IntegrationProviderCloudflare && proxiedDNS {
		metadata["proxied_dns"] = true
	}

	ok, connectionErr, err := a19ProviderAccepts(r, provider, secret, capabilities, metadata)
	if err != nil {
		return nil, false, err
	}
	if connectionErr {
		return nil, true, nil
	}
	if !ok {
		return nil, false, nil
	}

	var stored *models.IntegrationToken
	err = db.Transaction(r, func(ctx context.Context) error {
		token := models.IntegrationToken{
			TeamID:       teamID,
			Provider:     provider,
			Name:         name,
			Token:        a19Encrypted(secret),
			Capabilities: db.NewJSON(capabilities),
		}
		if len(metadata) > 0 {
			token.Metadata = a19JSON(metadata)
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
		return nil, false, fmt.Errorf("create integration token for team %d: %w", teamID, err)
	}

	return stored, false, nil
}

// a19ProviderAccepts asks the provider whether it accepts the token. It reports
// a connection failure separately, which PHP answers with 502.
func a19ProviderAccepts(r *web.Request, provider, secret string, capabilities []string, metadata map[string]any) (bool, bool, error) {
	switch provider {
	case models.IntegrationProviderCloudflare:
		return a19ValidateCloudflare(r, secret, capabilities)
	case models.IntegrationProviderDoppler:
		return secretmanagers.NewDoppler(secret).Validate(r), false, nil
	case models.IntegrationProviderInfisical:
		client, err := secretmanagers.NewInfisical(r, a19MetadataStringDefault(metadata, "base_url", "https://app.infisical.com"), a19MetadataString(metadata, "client_id"), secret, models.RequestTimeout(metadata))
		if err != nil {
			return false, false, nil
		}

		return client.Validate(r), false, nil
	case models.IntegrationProviderVault:
		client, err := secretmanagers.NewVault(r, a19MetadataString(metadata, "base_url"), secret, a19OptionalMetadataString(metadata, "namespace"), models.RequestTimeout(metadata))
		if err != nil {
			return false, false, nil
		}

		return client.Validate(r), false, nil
	}

	return false, false, nil
}

func a19MetadataStringDefault(metadata map[string]any, field, fallback string) string {
	if value := a19MetadataString(metadata, field); value != "" {
		return value
	}

	return fallback
}

func a19OptionalMetadataString(metadata map[string]any, field string) *string {
	value, ok := metadata[field].(string)
	if !ok || value == "" {
		return nil
	}

	return &value
}

// a19ValidateCloudflare is CloudflareTokenValidator::validate: the token must
// be active, and with the dns capability read a zone and edit its records, and
// with tunnel read the account's tunnels.
func a19ValidateCloudflare(r *web.Request, secret string, capabilities []string) (bool, bool, error) {
	status, body, err := a19CloudflareRequest(r, secret, "/user/tokens/verify", nil)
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

	status, body, err = a19CloudflareRequest(r, secret, "/zones", url.Values{"per_page": {"1"}})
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

	status, _, err = a19CloudflareRequest(r, secret, "/zones/"+zones.Result[0].ID+"/dns_records", url.Values{"per_page": {"1"}})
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
		status, _, err = a19CloudflareRequest(r, secret, "/accounts/"+accountID+"/cfd_tunnel", url.Values{"per_page": {"1"}, "is_deleted": {"false"}})
		if err != nil {
			return false, true, nil
		}
		if status < 200 || status >= 300 {
			return false, false, nil
		}
	}

	return true, false, nil
}

func a19CloudflareRequest(r *web.Request, secret, path string, query url.Values) (int, []byte, error) {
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

func a19SyncFailure(provider string, err error) *web.Response {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return apiresponse.A19Message(http.StatusBadGateway, a19ConnectionError(provider))
	}

	return apiresponse.A19Message(http.StatusBadRequest, err.Error())
}

func a19ConnectionError(provider string) string {
	name := strUpperFirst(a19ProviderName(provider))

	return "Could not connect to the " + name + " API. Check the network connection of Coolify and try again."
}

func a19ProviderError(provider string) string {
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

func a19ProviderName(provider string) string {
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

func strUpperFirst(value string) string {
	if value == "" {
		return value
	}

	return strings.ToUpper(value[:1]) + value[1:]
}

func a19RequireAdmin(r *web.Request, teamID int64) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return apiresponse.A19Unauthenticated()
	}
	admin, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}
	if !admin {
		return apiresponse.A19Forbidden("")
	}

	return nil
}
