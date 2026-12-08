package secretmanagers_test

import (
	"context"
	"errors"
	"net/netip"
	"reflect"
	"testing"

	"app/internal/secretmanagers"
)

func x03Public(context.Context, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
}

func x03Private(context.Context, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
}

func x03Unresolved(context.Context, string) ([]netip.Addr, error) {
	return nil, errors.New("no such host")
}

func TestX03ValidateExternalURL(t *testing.T) {
	allowPrivateRange := secretmanagers.URLPolicy{Allowlist: []string{"10.0.0.0/8"}}
	allowPrivateHost := secretmanagers.URLPolicy{Allowlist: []string{"infisical.acme.test"}}
	allowLocalhost := secretmanagers.URLPolicy{AllowLocalhost: true}
	allowLocalhostIP := secretmanagers.URLPolicy{Allowlist: []string{"127.0.0.1"}, AllowLocalhost: true}

	cases := []struct {
		name    string
		url     string
		policy  secretmanagers.URLPolicy
		resolve secretmanagers.Resolver
		wantErr bool
	}{
		{name: "public host", url: "https://app.infisical.com", resolve: x03Public},
		{name: "http scheme", url: "http://vault.acme.test", resolve: x03Public},
		{name: "ftp scheme", url: "ftp://vault.acme.test", resolve: x03Public, wantErr: true},
		{name: "no url", url: "not a url", resolve: x03Public, wantErr: true},
		{name: "localhost name", url: "https://localhost", resolve: x03Public, wantErr: true},
		{name: "localhost name with allow localhost", url: "https://localhost", policy: allowLocalhost, resolve: x03Public, wantErr: true},
		{name: "loopback ip", url: "https://127.0.0.1", resolve: x03Public, wantErr: true},
		{name: "loopback ip with allow localhost only", url: "https://127.0.0.1", policy: allowLocalhost, resolve: x03Public, wantErr: true},
		{name: "loopback ip allowlisted and allowed", url: "https://127.0.0.1", policy: allowLocalhostIP, resolve: x03Public},
		{name: "link local metadata", url: "https://169.254.169.254", resolve: x03Public, wantErr: true},
		{name: "private ip", url: "https://10.0.0.5", resolve: x03Public, wantErr: true},
		{name: "private ip allowlisted range", url: "https://10.0.0.5", policy: allowPrivateRange, resolve: x03Public},
		{name: "internal name", url: "https://infisical.internal", resolve: x03Public, wantErr: true},
		{name: "private resolution", url: "https://infisical.acme.test", resolve: x03Private, wantErr: true},
		{name: "private resolution allowlisted host", url: "https://infisical.acme.test", policy: allowPrivateHost, resolve: x03Private},
		{name: "trailing dot", url: "https://vault.acme.test.", resolve: x03Public, wantErr: true},
		{name: "unresolved", url: "https://unresolved.acme.test", resolve: x03Unresolved, wantErr: true},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			err := secretmanagers.ValidateExternalURL(context.Background(), test.url, test.policy, test.resolve)
			if (err != nil) != test.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, test.wantErr)
			}
			if err != nil && !errors.Is(err, secretmanagers.ErrURLNotAllowed) {
				t.Fatalf("error %q does not wrap ErrURLNotAllowed", err)
			}
		})
	}
}

func TestX03ResolveExternalURLPinsHost(t *testing.T) {
	pin, err := secretmanagers.ResolveExternalURL(context.Background(), "https://app.infisical.com/v1/", secretmanagers.URLPolicy{}, x03Public)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if pin.Host != "app.infisical.com" || len(pin.Addresses) != 1 || pin.Addresses[0].String() != "93.184.216.34" {
		t.Fatalf("pin = %+v", pin)
	}

	ipPin, err := secretmanagers.ResolveExternalURL(context.Background(), "https://93.184.216.34", secretmanagers.URLPolicy{}, x03Public)
	if err != nil {
		t.Fatalf("resolve ip: %v", err)
	}
	if ipPin.Host != "93.184.216.34" || len(ipPin.Addresses) != 0 {
		t.Fatalf("ip pin = %+v", ipPin)
	}
}

func TestX03PlanImport(t *testing.T) {
	got := secretmanagers.PlanImport(
		[]string{"ZETA", "db-password", "ALPHA", "BETA", ""},
		map[string]struct{}{"ALPHA": {}},
	)

	want := secretmanagers.ImportResult{
		Imported: []string{"BETA", "ZETA"},
		Skipped:  []string{"", "db-password"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %+v, want %+v", got, want)
	}
}

func TestX03ReferenceHelpers(t *testing.T) {
	if got := secretmanagers.ReferenceValue("DB_PASSWORD"); got != "{{vault.DB_PASSWORD}}" {
		t.Fatalf("reference value = %q", got)
	}

	if err := secretmanagers.ReferenceKeyError("DB_PASSWORD", map[string]struct{}{}); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if err := secretmanagers.ReferenceKeyError("db-password", map[string]struct{}{}); err == nil {
		t.Fatal("invalid key accepted")
	}
	if err := secretmanagers.ReferenceKeyError("DB_PASSWORD", map[string]struct{}{"DB_PASSWORD": {}}); err == nil {
		t.Fatal("duplicate key accepted")
	}
}

func TestX03NormalizeSettings(t *testing.T) {
	got := secretmanagers.NormalizeSettings(map[string]any{
		"project": "acme",
		"config":  "",
		"path":    nil,
		"zero":    "0",
	})
	want := map[string]any{"project": "acme", "zero": "0"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("settings = %v, want %v", got, want)
	}

	if got := secretmanagers.NormalizeSettings(map[string]any{"project": ""}); got != nil {
		t.Fatalf("blank settings = %v, want nil", got)
	}
}

func TestX03SourceTeamMismatch(t *testing.T) {
	otherTeam := int64(2)

	if _, err := (secretmanagers.Source{Provider: "vault", TeamID: 1, ResourceTeamID: &otherTeam}).FetchSecrets(context.Background()); !errors.Is(err, secretmanagers.ErrTokenTeamMismatch) {
		t.Fatalf("team mismatch error = %v", err)
	}
	if _, err := (secretmanagers.Source{Provider: "vault", TeamID: 1}).FetchSecrets(context.Background()); !errors.Is(err, secretmanagers.ErrTokenTeamMismatch) {
		t.Fatalf("missing resource team error = %v", err)
	}
}

func TestX03SourceUnsupportedProvider(t *testing.T) {
	team := int64(1)

	_, err := (secretmanagers.Source{Provider: "cloudflare", TeamID: 1, ResourceTeamID: &team}).FetchSecrets(context.Background())
	if err == nil || err.Error() != "Unsupported secret manager provider [cloudflare]." {
		t.Fatalf("error = %v", err)
	}
}

func TestX03SourceDispatchesDoppler(t *testing.T) {
	team := int64(1)
	client, replay := x03Client(t, []x03Exchange{{
		Method:       "GET",
		URL:          "https://api.doppler.com/v3/configs/config/secrets/download?format=json",
		Headers:      map[string]string{"accept": "application/json", "authorization": "Bearer dp.st.source"},
		Status:       200,
		ResponseBody: `{"ZETA":"z","ALPHA":"a"}`,
	}})

	source := secretmanagers.Source{Provider: "doppler", Token: "dp.st.source", TeamID: 1, ResourceTeamID: &team, HTTP: client}
	got, err := source.KeyNames(context.Background())
	if err != nil {
		t.Fatalf("key names: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"ALPHA", "ZETA"}) {
		t.Fatalf("keys = %v", got)
	}
	replay.assertDone()
}

func TestX03SourceDispatchesInfisicalDefaults(t *testing.T) {
	team := int64(1)
	client, replay := x03Client(t, []x03Exchange{
		{
			Method:       "POST",
			URL:          "https://infisical.acme.test/api/v1/auth/universal-auth/login",
			Headers:      map[string]string{"accept": "application/json", "content-type": "application/json"},
			Body:         `{"clientId":"client-id","clientSecret":"infisical-secret"}`,
			Status:       200,
			ResponseBody: `{"accessToken":"access-recorded"}`,
		},
		{
			Method:       "GET",
			URL:          "https://infisical.acme.test/api/v4/secrets?projectId=p1&environment=dev&secretPath=%2F&includeImports=true&expandSecretReferences=true&viewSecretValue=true",
			Headers:      map[string]string{"accept": "application/json", "authorization": "Bearer access-recorded"},
			Status:       200,
			ResponseBody: `{"secrets":[{"secretKey":"FOO","secretValue":"bar"}]}`,
		},
	})

	source := secretmanagers.Source{
		Provider:       "infisical",
		Token:          "infisical-secret",
		Metadata:       map[string]any{"base_url": "https://infisical.acme.test/", "client_id": "client-id"},
		Settings:       map[string]any{"project_id": "p1", "environment": "dev"},
		TeamID:         1,
		ResourceTeamID: &team,
		HTTP:           client,
		CheckBaseURL:   func(context.Context, string) error { return nil },
	}
	got, err := source.FetchSecrets(context.Background())
	if err != nil {
		t.Fatalf("fetch secrets: %v", err)
	}
	if !reflect.DeepEqual(got, map[string]string{"FOO": "bar"}) {
		t.Fatalf("secrets = %v", got)
	}
	replay.assertDone()
}

func TestX03SourceDispatchesVaultDefaults(t *testing.T) {
	team := int64(1)
	client, replay := x03Client(t, []x03Exchange{{
		Method:       "GET",
		URL:          "https://vault.acme.test/v1/secret/data/apps/api",
		Headers:      map[string]string{"accept": "application/json", "x-vault-token": "vault-secret"},
		Status:       200,
		ResponseBody: `{"data":{"data":{"FOO":"bar"}}}`,
	}})

	source := secretmanagers.Source{
		Provider:       "vault",
		Token:          "vault-secret",
		Metadata:       map[string]any{"base_url": "https://vault.acme.test"},
		Settings:       map[string]any{"path": "apps/api"},
		TeamID:         1,
		ResourceTeamID: &team,
		HTTP:           client,
		CheckBaseURL:   func(context.Context, string) error { return nil },
	}
	got, err := source.FetchSecrets(context.Background())
	if err != nil {
		t.Fatalf("fetch secrets: %v", err)
	}
	if !reflect.DeepEqual(got, map[string]string{"FOO": "bar"}) {
		t.Fatalf("secrets = %v", got)
	}
	replay.assertDone()
}
