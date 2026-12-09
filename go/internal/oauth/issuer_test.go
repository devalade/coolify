package oauth

import (
	"testing"

	"app/models"
)

func u004String(value string) *string {
	return &value
}

// TestU004IssuerForSetting pins the instance key an identity is bound to, as
// App\Services\Auth\OauthIdentityIssuer computes it.
func TestU004IssuerForSetting(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		baseURL  *string
		tenant   *string
		want     string
	}{
		{name: "github", provider: GitHub, want: "github"},
		{name: "google", provider: Google, want: "google"},
		{name: "gitlab default host", provider: GitLab, want: "https://gitlab.com"},
		{name: "gitlab self-hosted", provider: GitLab, baseURL: u004String("https://GitLab.Example.com/"), want: "https://gitlab.example.com"},
		{name: "gitlab path and default port", provider: GitLab, baseURL: u004String("https://gitlab.example.com:443/sub/"), want: "https://gitlab.example.com/sub"},
		{name: "gitlab without a scheme", provider: GitLab, baseURL: u004String("gitlab.example.com"), want: "https://gitlab.example.com"},
		{name: "azure tenant", provider: Azure, tenant: u004String(" Example.COM "), want: "example.com"},
		{name: "azure common", provider: Azure, tenant: u004String("common"), want: Azure},
		{name: "azure organizations", provider: Azure, tenant: u004String("organizations"), want: Azure},
		{name: "azure consumers", provider: Azure, tenant: u004String("consumers"), want: Azure},
		{name: "azure without a tenant", provider: Azure, want: Azure},
		{name: "oidc is unset", provider: models.OauthProviderOIDC, want: ""},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			setting := &models.OauthSetting{
				Provider: testCase.provider,
				BaseURL:  testCase.baseURL,
				Tenant:   testCase.tenant,
			}

			if got := IssuerForSetting(setting); got != testCase.want {
				t.Errorf("IssuerForSetting(%s) = %q, want %q", testCase.provider, got, testCase.want)
			}
		})
	}
}

func TestU004NormalizeBaseURL(t *testing.T) {
	cases := map[string]string{
		"":                                  "",
		"   ":                               "",
		"example.com":                       "https://example.com",
		"HTTP://Example.COM:80/path/":       "http://example.com/path",
		"https://user:pass@example.com/x?y": "https://example.com/x",
		"https://example.com:8443":          "https://example.com:8443",
	}

	for input, want := range cases {
		if got := NormalizeBaseURL(input); got != want {
			t.Errorf("NormalizeBaseURL(%q) = %q, want %q", input, got, want)
		}
	}
}
