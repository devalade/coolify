package oauth

import (
	"net/url"
	"strings"

	"app/models"
)

// selfHostableProviders are the providers whose subject IDs are only unique
// within one instance of the software, with the base URL each uses when its
// setting configures none.
var selfHostableProviders = map[string]string{
	"authentik": "",
	"clerk":     "",
	GitLab:      "https://gitlab.com",
	"zitadel":   "",
}

// azureMultiTenantEndpoints are the Microsoft endpoints that accept users from
// any tenant. Their object IDs are globally unique GUIDs, so they share one
// stable issuer.
var azureMultiTenantEndpoints = []string{"common", "organizations", "consumers"}

// IssuerForSetting returns the instance key stored in oauth_identities.issuer
// for a non-OIDC provider, as App\Services\Auth\OauthIdentityIssuer computes
// it: the normalized base URL for self-hostable providers, the tenant for
// Azure, and the provider name for the single-instance SaaS providers. It
// returns an empty string for OIDC, whose identities use the verified iss
// claim, and for a self-hostable provider with no usable base URL.
func IssuerForSetting(setting *models.OauthSetting) string {
	switch setting.Provider {
	case models.OauthProviderOIDC:
		return ""
	}

	if fallback, ok := selfHostableProviders[setting.Provider]; ok {
		baseURL := ""
		if setting.BaseURL != nil {
			baseURL = strings.TrimSpace(*setting.BaseURL)
		}
		if baseURL == "" {
			baseURL = fallback
		}

		return NormalizeBaseURL(baseURL)
	}

	if setting.Provider == Azure {
		tenant := ""
		if setting.Tenant != nil {
			tenant = strings.ToLower(strings.TrimSpace(*setting.Tenant))
		}
		if tenant == "" || contains(azureMultiTenantEndpoints, tenant) {
			return Azure
		}

		return tenant
	}

	return setting.Provider
}

// NormalizeBaseURL lowercases the scheme and host, drops default ports,
// credentials, query, and fragment, and keeps the path without a trailing
// slash. It returns an empty string when no usable URL is left.
func NormalizeBaseURL(baseURL string) string {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL == "" {
		return ""
	}
	if !strings.Contains(baseURL, "://") {
		baseURL = "https://" + baseURL
	}

	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host == "" || parsed.Scheme == "" {
		return ""
	}

	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	port := parsed.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	path := strings.TrimRight(parsed.EscapedPath(), "/")

	normalized := scheme + "://" + host
	if port != "" {
		normalized += ":" + port
	}

	return normalized + path
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}

	return false
}
