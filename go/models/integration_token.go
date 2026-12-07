package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

// Integration token providers.
const (
	IntegrationProviderCloudflare = "cloudflare"
	IntegrationProviderDoppler    = "doppler"
	IntegrationProviderInfisical  = "infisical"
	IntegrationProviderVault      = "vault"
)

// IntegrationToken is a credential of a third-party service, such as a
// Cloudflare API token or a secret manager token. Only the ciphertext of the
// token is stored.
type IntegrationToken struct {
	ID           int64                   `json:"id"`
	UUID         string                  `json:"uuid"`
	TeamID       int64                   `json:"team_id"`
	Provider     string                  `json:"provider"`
	Name         string                  `json:"name"`
	Token        crypt.Encrypted[string] `json:"-"`
	Capabilities db.JSON[[]string]       `json:"capabilities"`
	CreatedAt    *time.Time              `json:"created_at"`
	UpdatedAt    *time.Time              `json:"updated_at"`
	Metadata     *db.JSON[any]           `json:"metadata"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// integrationProviderNames are the names the UI shows for each provider.
var integrationProviderNames = map[string]string{
	IntegrationProviderCloudflare: "Cloudflare",
	IntegrationProviderDoppler:    "Doppler",
	IntegrationProviderInfisical:  "Infisical",
	IntegrationProviderVault:      "HashiCorp Vault",
}

// secretManagerProviders can hold the secrets of a resource.
var secretManagerProviders = []string{
	IntegrationProviderDoppler,
	IntegrationProviderInfisical,
	IntegrationProviderVault,
}

// OwnedByTeam keeps the tokens of teamID.
func (IntegrationToken) OwnedByTeam(q *model.Builder[IntegrationToken], teamID int64) *model.Builder[IntegrationToken] {
	return q.WhereEq("team_id", teamID)
}

// Creating gives the token its public id, like the other BaseModel rows.
func (t *IntegrationToken) Creating(_ context.Context) error {
	if t.UUID == "" {
		t.UUID = newPublicID()
	}

	return nil
}

// DeletionBlocker returns why the token cannot be deleted yet, or the empty
// string when it can.
func (t IntegrationToken) DeletionBlocker(ctx context.Context) (string, error) {
	linked, err := db.Table("secret_manager_links").Where("integration_token_id", "=", t.ID).Exists(ctx)
	if err != nil {
		return "", fmt.Errorf("check the secret manager links of integration token %d: %w", t.ID, err)
	}
	if linked {
		return "This token is used by one or more resources as a secret manager source. Remove those links first.", nil
	}

	managing, err := db.Table("managed_dns_records").Where("integration_token_id", "=", t.ID).Exists(ctx)
	if err != nil {
		return "", fmt.Errorf("check the DNS records of integration token %d: %w", t.ID, err)
	}
	if managing {
		return "This token manages DNS records. Remove those domains or records first.", nil
	}

	return "", nil
}

// IsSecretManager reports whether the token can hold a resource's secrets.
func (t IntegrationToken) IsSecretManager() bool {
	return slices.Contains(secretManagerProviders, t.Provider)
}

// ProviderName returns the provider name the UI shows.
func (t IntegrationToken) ProviderName() string {
	if name, ok := integrationProviderNames[t.Provider]; ok {
		return name
	}

	return str.UpperFirst(t.Provider)
}

// AllowedCapabilities returns the capabilities a token of provider can have.
// Cloudflare Tunnel setup also writes DNS records, so tunnel needs dns.
func AllowedCapabilities(provider string) []string {
	if provider == IntegrationProviderCloudflare {
		return []string{"dns", "tunnel"}
	}

	return []string{"secrets"}
}

// CloudflareTokenTemplateURL returns the Cloudflare dashboard link that
// pre-fills an API token with the permissions the capabilities need.
func CloudflareTokenTemplateURL(capabilities []string) string {
	permissions := []map[string]string{
		{"key": "dns", "type": "edit"},
		{"key": "zone", "type": "read"},
	}
	tunnel := slices.Contains(capabilities, "tunnel")
	if tunnel {
		// argotunnel is Cloudflare's internal key for the Cloudflare Tunnel permission group.
		permissions = append(permissions, map[string]string{"key": "argotunnel", "type": "edit"})
	}

	encoded, err := json.Marshal(permissions)
	if err != nil {
		encoded = []byte("[]")
	}

	name := "Coolify DNS Management"
	if tunnel {
		name = "Coolify DNS and Tunnel Management"
	}

	query := make([]string, 0, 5)
	for _, pair := range [][2]string{
		{"permissionGroupKeys", string(encoded)},
		{"accountId", "*"},
		{"zoneId", "all"},
		{"name", name},
		{"ref", "coolify.io"},
	} {
		// http_build_query with PHP_QUERY_RFC3986 encodes a space as %20, not +.
		query = append(query, url.QueryEscape(pair[0])+"="+strings.ReplaceAll(url.QueryEscape(pair[1]), "+", "%20"))
	}

	return "https://dash.cloudflare.com/profile/api-tokens?" + strings.Join(query, "&")
}

// HasCapability reports whether the token carries capability.
func (t IntegrationToken) HasCapability(capability string) bool {
	return slices.Contains(t.Capabilities.V, capability)
}

// AutomaticDNSEnabled reports whether a Cloudflare token writes DNS records
// for new domains. It is on unless its metadata turns it off.
func (t IntegrationToken) AutomaticDNSEnabled() bool {
	if t.Provider != IntegrationProviderCloudflare {
		return false
	}

	if metadata, ok := t.metadata(); ok {
		if value, ok := metadata["automatic_dns"]; ok {
			return value != false
		}
	}

	return true
}

// ProxiedDNSEnabled reports whether a Cloudflare token creates new records
// proxied, so the server IP stays hidden.
func (t IntegrationToken) ProxiedDNSEnabled() bool {
	if t.Provider != IntegrationProviderCloudflare {
		return false
	}

	if metadata, ok := t.metadata(); ok {
		return metadata["proxied_dns"] == true
	}

	return false
}

// RequestTimeout returns the optional request timeout in seconds that a secret
// manager's metadata sets, or nil when it sets none.
func RequestTimeout(metadata map[string]any) *int {
	value, ok := metadata["timeout"]
	if !ok || blankMetadataValue(value) {
		return nil
	}

	switch value := value.(type) {
	case int:
		return &value
	case int64:
		timeout := int(value)
		return &timeout
	case float64:
		timeout := int(value)
		return &timeout
	case json.Number:
		if timeout, err := value.Int64(); err == nil {
			seconds := int(timeout)
			return &seconds
		}
	case string:
		if timeout, err := strconv.Atoi(strings.TrimSpace(value)); err == nil {
			return &timeout
		}
	}

	return nil
}

// DopplerTokenType returns the kind of a Doppler token: service for a
// service token and service_account for a service account token.
func (t IntegrationToken) DopplerTokenType() *string {
	if t.Provider != IntegrationProviderDoppler {
		return nil
	}

	kind := ""
	switch {
	case strings.HasPrefix(t.Token.Value, "dp.st."):
		kind = "service"
	case strings.HasPrefix(t.Token.Value, "dp.sa."):
		kind = "service_account"
	default:
		return nil
	}

	return &kind
}

func (t IntegrationToken) metadata() (map[string]any, bool) {
	if t.Metadata == nil {
		return nil, false
	}

	metadata, ok := t.Metadata.V.(map[string]any)

	return metadata, ok
}

// blankMetadataValue is Laravel's blank() for the values a JSON column holds.
func blankMetadataValue(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(value) == ""
	case bool:
		return !value
	case []any:
		return len(value) == 0
	case map[string]any:
		return len(value) == 0
	}

	return false
}
