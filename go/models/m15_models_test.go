package models_test

import (
	"reflect"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/models"
)

func TestAuditRedaction(t *testing.T) {
	metadata := map[string]any{
		"application_uuid": "app-uuid-1",
		"resource_name":    "Analytics",
		"repository":       "https://user:token@github.com/acme/analytics.git",
		"password":         "hidden",
		"nested": map[string]any{
			"api_key":               "secret",
			"token_id":              4,
			"safe":                  "value",
			"dockerfile":            "FROM node:22",
			"environment_variables": []any{"A=1"},
		},
	}

	got := models.RedactContext(metadata)

	if got["application_uuid"] != "app-uuid-1" || got["resource_name"] != "Analytics" {
		t.Fatalf("the ids and names are redacted: %v", got)
	}
	if got["password"] != "[REDACTED]" {
		t.Fatalf("the password is %v", got["password"])
	}
	if got["repository"] != "https://github.com/acme/analytics.git" {
		t.Fatalf("the repository is %v", got["repository"])
	}

	nested := got["nested"].(map[string]any)
	if nested["api_key"] != "[REDACTED]" || nested["dockerfile"] != "[REDACTED]" || nested["environment_variables"] != "[REDACTED]" {
		t.Fatalf("the nested secrets are %v", nested)
	}
	if nested["token_id"] != 4 || nested["safe"] != "value" {
		t.Fatalf("the nested ids and values are %v", nested)
	}

	if models.Redact("https://user:token@example.com/path") != "https://example.com/path" {
		t.Fatal("a bare URL keeps its credentials")
	}
	if models.Redact("plain") != "plain" {
		t.Fatal("a plain string changed")
	}
}

func TestAuditSensitiveFieldsAndLevels(t *testing.T) {
	for field, want := range map[string]bool{
		"git_full_url":     true,
		"smtp_password":    true,
		"api_token":        true,
		"private_key":      true,
		"resource_name":    false,
		"application_uuid": false,
		"token_id":         true,
	} {
		if got := models.IsSensitiveField(field); got != want {
			t.Errorf("IsSensitiveField(%q) = %v, want %v", field, got, want)
		}
	}

	for level, want := range map[string]string{
		"info":    models.AuditLevelInfo,
		"warning": models.AuditLevelWarning,
		"error":   models.AuditLevelError,
		"debug":   models.AuditLevelInfo,
		"":        models.AuditLevelInfo,
	} {
		if got := models.NormalizeLevel(level); got != want {
			t.Errorf("NormalizeLevel(%q) = %q, want %q", level, got, want)
		}
	}
}

func TestIntegrationTokenAccessors(t *testing.T) {
	if got := models.AllowedCapabilities("cloudflare"); !reflect.DeepEqual(got, []string{"dns", "tunnel"}) {
		t.Fatalf("the Cloudflare capabilities are %v", got)
	}
	if got := models.AllowedCapabilities("doppler"); !reflect.DeepEqual(got, []string{"secrets"}) {
		t.Fatalf("the Doppler capabilities are %v", got)
	}

	const dnsURL = "https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%5D&accountId=%2A&zoneId=all&name=Coolify%20DNS%20Management&ref=coolify.io"
	if got := models.CloudflareTokenTemplateURL([]string{"dns"}); got != dnsURL {
		t.Fatalf("the DNS token URL is\n%s\nwant\n%s", got, dnsURL)
	}

	const tunnelURL = "https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%2C%7B%22key%22%3A%22zone%22%2C%22type%22%3A%22read%22%7D%2C%7B%22key%22%3A%22argotunnel%22%2C%22type%22%3A%22edit%22%7D%5D&accountId=%2A&zoneId=all&name=Coolify%20DNS%20and%20Tunnel%20Management&ref=coolify.io"
	if got := models.CloudflareTokenTemplateURL([]string{"dns", "tunnel"}); got != tunnelURL {
		t.Fatalf("the tunnel token URL is\n%s\nwant\n%s", got, tunnelURL)
	}

	vault := models.IntegrationToken{Provider: "vault"}
	if !vault.IsSecretManager() || vault.ProviderName() != "HashiCorp Vault" {
		t.Fatalf("the Vault token is %v/%q", vault.IsSecretManager(), vault.ProviderName())
	}
	if got := (models.IntegrationToken{Provider: "custom"}).ProviderName(); got != "Custom" {
		t.Fatalf("an unknown provider is named %q", got)
	}

	token := models.IntegrationToken{Provider: "doppler", Token: crypt.NewEncrypted("dp.st.abc")}
	if kind := token.DopplerTokenType(); kind == nil || *kind != "service" {
		t.Fatalf("the Doppler token type is %v", kind)
	}
	token = models.IntegrationToken{Provider: "doppler", Token: crypt.NewEncrypted("dp.sa.abc")}
	if kind := token.DopplerTokenType(); kind == nil || *kind != "service_account" {
		t.Fatalf("the Doppler service account type is %v", kind)
	}
	if (models.IntegrationToken{Provider: "doppler", Token: crypt.NewEncrypted("other")}).DopplerTokenType() != nil {
		t.Fatal("an unknown Doppler token has a type")
	}

	if timeout := models.RequestTimeout(map[string]any{"timeout": float64(30)}); timeout == nil || *timeout != 30 {
		t.Fatalf("the timeout is %v", timeout)
	}
	if models.RequestTimeout(map[string]any{"timeout": 0}) == nil {
		t.Fatal("a zero timeout is dropped")
	}
	if models.RequestTimeout(map[string]any{"timeout": ""}) != nil {
		t.Fatal("an empty timeout is set")
	}
	if models.RequestTimeout(map[string]any{}) != nil {
		t.Fatal("a missing timeout is set")
	}
}

func TestOauthSettingAccessors(t *testing.T) {
	cases := map[string][]string{
		"":                            {"openid", "email", "profile"},
		"openid, email profile email": {"openid", "email", "profile"},
		"  ":                          {"openid", "email", "profile"},
		"openid offline_access":       {"openid", "offline_access"},
	}
	for scopes, want := range cases {
		setting := models.OauthSetting{Scopes: &scopes}
		if got := setting.ScopeList(); !reflect.DeepEqual(got, want) {
			t.Errorf("ScopeList(%q) = %v, want %v", scopes, got, want)
		}
	}

	label := "Company SSO"
	if got := (models.OauthSetting{Provider: "oidc", CustomLabel: &label}).LoginLabel(); got != "Company SSO" {
		t.Fatalf("the custom label is %q", got)
	}
	if got := (models.OauthSetting{Provider: "google"}).LoginLabel(); got != "Login with Google" {
		t.Fatalf("the Google label is %q", got)
	}
	if got := (models.OauthSetting{Provider: "unknown"}).LoginLabel(); got != "auth.login.unknown" {
		t.Fatalf("the unknown label is %q", got)
	}

	clientID, clientSecret, baseURL, tenant := "id", "secret", "https://idp.example.com", "tenant"
	azure := models.OauthSetting{Provider: "azure", ClientID: &clientID, Tenant: &tenant}
	if azure.CouldBeEnabled() {
		t.Fatal("Azure without a secret could be enabled")
	}
	azure.ClientSecret = m15EncryptedString(clientSecret)
	if !azure.CouldBeEnabled() {
		t.Fatal("a configured Azure provider could not be enabled")
	}
	oidc := models.OauthSetting{Provider: "oidc", ClientID: &clientID, BaseURL: &baseURL, ClientSecret: m15EncryptedString(clientSecret)}
	if !oidc.CouldBeEnabled() || !oidc.IsOidc() {
		t.Fatal("a configured OIDC provider could not be enabled")
	}
	if !(models.OauthSetting{Provider: "github", ClientID: &clientID, ClientSecret: m15EncryptedString(clientSecret)}).CouldBeEnabled() {
		t.Fatal("a configured GitHub provider could not be enabled")
	}
}

func TestSubscriptionPaymentState(t *testing.T) {
	ctx := laraveltest.New(t, laravel.Options{Drivers: []db.Driver{postgres.Driver}}).TravelTo(time.Date(2026, time.March, 5, 6, 7, 8, 0, time.UTC)).Context()

	paid := models.Subscription{StripeInvoicePaid: true}
	if err := paid.Creating(ctx); err != nil {
		t.Fatalf("create the paid subscription: %v", err)
	}
	if paid.EndedAt != nil {
		t.Fatal("a paid subscription has an end")
	}

	unpaid := models.Subscription{}
	if err := unpaid.Creating(ctx); err != nil {
		t.Fatalf("create the unpaid subscription: %v", err)
	}
	if unpaid.EndedAt == nil {
		t.Fatal("an unpaid subscription has no end")
	}

	values := db.Values{"stripe_invoice_paid": true}
	if err := unpaid.Updating(ctx, values); err != nil {
		t.Fatalf("pay the subscription: %v", err)
	}
	if values["ended_at"] != nil {
		t.Fatalf("paying keeps the end %v", values["ended_at"])
	}

	values = db.Values{"stripe_invoice_paid": false}
	if err := paid.Updating(ctx, values); err != nil {
		t.Fatalf("stop the subscription: %v", err)
	}
	ended, ok := values["ended_at"].(*time.Time)
	if !ok || ended == nil {
		t.Fatalf("stopping keeps no end: %v", values["ended_at"])
	}

	dunning := models.Subscription{StripePastDue: true}
	if !dunning.IsPaying() {
		t.Fatal("a past-due subscription does not count as paying")
	}

	plan := "price_dynamic_yearly"
	paid.StripePlanID = &plan
	if interval := paid.BillingInterval([]string{plan}); interval != "yearly" {
		t.Fatalf("the yearly interval is %q", interval)
	}
	if interval := paid.BillingInterval([]string{"price_other"}); interval != "monthly" {
		t.Fatalf("the monthly interval is %q", interval)
	}
	if kind := paid.PlanType(false, nil); kind != "zero" {
		t.Fatalf("a self-hosted plan is %q", kind)
	}
	if kind := paid.PlanType(true, map[string]string{plan: "dynamic"}); kind != "dynamic" {
		t.Fatalf("the paid plan is %q", kind)
	}
	if kind := paid.PlanType(true, map[string]string{"price_other": "starter"}); kind != "zero" {
		t.Fatalf("an unknown paid plan is %q", kind)
	}
	paid.StripeInvoicePaid = false
	if kind := paid.PlanType(true, map[string]string{plan: "dynamic"}); kind != "" {
		t.Fatalf("an unpaid plan is %q, want the empty string", kind)
	}
}

func m15EncryptedString(value string) *crypt.Encrypted[string] {
	encrypted := crypt.NewEncrypted(value)

	return &encrypted
}
