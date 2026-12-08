package dns_test

import (
	"context"
	"encoding/binary"
	"net/http"
	"os"
	"reflect"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/dns"
	"app/models"
)

func TestE23PublicAddresses(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8":              true,
		"10.0.0.1":             false,
		"172.16.5.4":           false,
		"192.168.1.1":          false,
		"127.0.0.1":            false,
		"169.254.1.1":          false,
		"100.64.0.1":           false,
		"100.128.0.1":          true,
		"224.0.0.1":            false,
		"239.1.1.1":            false,
		"0.0.0.0":              false,
		"255.255.255.255":      false,
		"240.0.0.1":            false,
		"192.0.2.5":            true,
		"198.51.100.7":         true,
		"203.0.113.9":          true,
		"::1":                  false,
		"fe80::1":              false,
		"fc00::1":              false,
		"fd12::1":              false,
		"2001:db8::1":          true,
		"2606:4700::1111":      true,
		"::ffff:8.8.8.8":       true,
		"::ffff:10.0.0.1":      false,
		"ff02::1":              false,
		"64:ff9b::1.1.1.1":     false,
		"2001:4860:4860::8888": true,
	}
	for address, want := range cases {
		if got := dns.IsPublicAddress(address); got != want {
			t.Errorf("IsPublicAddress(%q) = %v, want %v", address, got, want)
		}
	}
}

func TestE23SameAddress(t *testing.T) {
	cases := []struct {
		first  string
		second string
		want   bool
	}{
		{"2001:db8::1", "2001:0DB8:0:0::1", true},
		{"2001:db8::1", "2001:db8::2", false},
		{" 203.0.113.10 ", "203.0.113.10", true},
		{"target.example.com", "target.example.com", true},
		{"target.example.com", "other.example.com", false},
	}
	for _, test := range cases {
		first, second := test.first, test.second
		if got := dns.SameAddress(&first, &second); got != test.want {
			t.Errorf("SameAddress(%q, %q) = %v, want %v", test.first, test.second, got, test.want)
		}
	}
}

func TestE23RecordType(t *testing.T) {
	cases := map[string]string{
		"203.0.113.10":       "A",
		"2001:db8::1":        "AAAA",
		"target.example.com": "CNAME",
	}
	for content, want := range cases {
		if got := dns.RecordType(content); got != want {
			t.Errorf("RecordType(%q) = %q, want %q", content, got, want)
		}
	}
}

// TestE23ParseAnswers reads a crafted response: one A record, one AAAA record,
// and names that are compression pointers. The parser must keep the address
// records and never follow a pointer.
func TestE23ParseAnswers(t *testing.T) {
	response := []byte{
		0x12, 0x34, 0x81, 0x80, // id, flags
		0x00, 0x01, 0x00, 0x02, // one question, two answers
		0x00, 0x00, 0x00, 0x00, // no authority, no additional
	}
	response = append(response, 3, 'a', 'p', 'p', 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 0)
	response = binary.BigEndian.AppendUint16(response, 1) // QTYPE A
	response = binary.BigEndian.AppendUint16(response, 1) // QCLASS IN

	response = append(response, 0xC0, 0x0C)
	response = binary.BigEndian.AppendUint16(response, 1)
	response = binary.BigEndian.AppendUint16(response, 1)
	response = binary.BigEndian.AppendUint32(response, 60)
	response = binary.BigEndian.AppendUint16(response, 4)
	response = append(response, 203, 0, 113, 10)

	response = append(response, 0xC0, 0x0C)
	response = binary.BigEndian.AppendUint16(response, 28)
	response = binary.BigEndian.AppendUint16(response, 1)
	response = binary.BigEndian.AppendUint32(response, 60)
	response = binary.BigEndian.AppendUint16(response, 16)
	response = append(response, 0x20, 0x01, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1)

	a := dns.ParseAnswers(response, dns.TypeA)
	if len(a) != 1 || a[0].Data != "203.0.113.10" {
		t.Fatalf("A answers = %+v", a)
	}
	aaaa := dns.ParseAnswers(response, dns.TypeAAAA)
	if len(aaaa) != 1 || aaaa[0].Data != "2001:db8::1" {
		t.Fatalf("AAAA answers = %+v", aaaa)
	}

	looping := []byte{0x12, 0x34, 0x81, 0x80, 0, 0, 0, 1, 0, 0, 0, 0}
	looping = append(looping, 0xC0, 0x0C)
	looping = binary.BigEndian.AppendUint16(looping, 1)
	looping = binary.BigEndian.AppendUint16(looping, 1)
	looping = binary.BigEndian.AppendUint32(looping, 60)
	looping = binary.BigEndian.AppendUint16(looping, 4)
	looping = append(looping, 203, 0, 113, 10)
	if got := dns.ParseAnswers(looping, dns.TypeA); len(got) != 1 {
		t.Fatalf("a self-referencing pointer broke the parse: %+v", got)
	}
}

func TestE23HostnamesFrom(t *testing.T) {
	fqdn := "https://App.Example.com, http://other.example.com:8080/path"
	compose := `{"web":{"domain":"https://web.example.com"},"api":{"domain":"api.example.com, api2.example.com"}}`
	got := dns.HostnamesFrom(&fqdn, &compose)
	want := []string{"app.example.com", "other.example.com", "web.example.com", "api.example.com", "api2.example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("HostnamesFrom = %v, want %v", got, want)
	}
}

func TestE23DNSGuidance(t *testing.T) {
	ipv4, ipv6 := "203.0.113.10", "2001:db8::1"
	if got := dns.DNSMismatchGuidanceMessage(&ipv4, &ipv4); got != "Required DNS record type A pointing to 203.0.113.10" {
		t.Errorf("IPv4 guidance = %q", got)
	}
	if got := dns.DNSMismatchGuidanceMessage(&ipv6, &ipv6); got != "Required DNS record type AAAA pointing to 2001:db8::1" {
		t.Errorf("IPv6 guidance = %q", got)
	}

	for address, want := range map[string]bool{
		"104.16.0.1":   true,
		"2606:4700::1": true,
		"203.0.113.10": false,
	} {
		if got := dns.IsCloudflareIP(address); got != want {
			t.Errorf("IsCloudflareIP(%q) = %v, want %v", address, got, want)
		}
	}
}

func TestE23ServerAddressesKeepBothFamilies(t *testing.T) {
	addresses := &dns.ServerAddresses{
		Address:    e23StrPtr("203.0.113.10"),
		PublicIPv4: e23StrPtr("203.0.113.10"),
		PublicIPv6: e23StrPtr("2001:db8::1"),
	}
	want := []string{"203.0.113.10", "2001:db8::1"}
	if got := addresses.PublicAddresses(); !reflect.DeepEqual(got, want) {
		t.Fatalf("PublicAddresses = %v, want %v", got, want)
	}
	if got := addresses.RecordContent(e23StrPtr("2001:0db8::1")); got == nil || *got != "2001:db8::1" {
		t.Fatalf("RecordContent of the equivalent IPv6 = %v", got)
	}
	if got := addresses.RecordContent(e23StrPtr("198.51.100.7")); got != nil {
		t.Fatalf("RecordContent accepted a foreign address: %v", *got)
	}
}

// TestE23CleanupRules proves the usage checks and the release rules on a real
// database: a second app of the same team keeps the hostname in use and takes
// the reference, another team's app keeps the record from being deleted, and a
// record Coolify does not own is never removed.
func TestE23CleanupRules(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the DNS cleanup test")
	}

	dsn := e23PrepareDatabase(t, baseURL)
	client := e23Client(t, dsn)
	ctx := client.Context()

	e23Reset(t, ctx)
	e23InsertSetup(t, ctx, map[string][]map[string]any{
		"teams":              {{"id": 1, "name": "Acme"}, {"id": 2, "name": "Other"}},
		"projects":           {{"id": 1, "uuid": "e23project000000000001", "name": "Acme", "team_id": 1}, {"id": 2, "uuid": "e23project000000000002", "name": "Other", "team_id": 2}},
		"environments":       {{"id": 1, "uuid": "e23env00000000000000001", "name": "production", "project_id": 1}, {"id": 2, "uuid": "e23env00000000000000002", "name": "production", "project_id": 2}},
		"integration_tokens": {{"id": 1, "uuid": "e23token0000000000000001", "team_id": 1, "provider": "cloudflare", "name": "Cloudflare", "token": "cf-token", "capabilities": []any{"dns"}, "metadata": map[string]any{"automatic_dns": true}}},
		"dns_provider_zones": {{"id": 1, "uuid": "e23zone00000000000000001", "integration_token_id": 1, "provider_zone_id": "zone-1", "name": "example.com"}},
		"applications": {
			{"id": 1, "uuid": "e23app0000000000000001", "name": "Web", "environment_id": 1, "git_repository": "https://github.com/acme/web", "git_branch": "main", "build_pack": "nixpacks", "fqdn": "https://app.example.com"},
			{"id": 2, "uuid": "e23app0000000000000002", "name": "Other", "environment_id": 2, "git_repository": "https://github.com/other/web", "git_branch": "main", "build_pack": "dockercompose", "docker_compose_domains": `{"web":{"domain":"https://app.example.com"}}`},
			{"id": 3, "uuid": "e23app0000000000000003", "name": "Api", "environment_id": 1, "git_repository": "https://github.com/acme/api", "git_branch": "main", "build_pack": "nixpacks", "fqdn": "https://app.example.com"},
		},
		"managed_dns_records": {
			{"id": 1, "uuid": "e23record000000000000001", "team_id": 1, "integration_token_id": 1, "dns_provider_zone_id": 1, "provider_record_id": "rec-1", "type": "A", "name": "app.example.com", "content": "203.0.113.10", "owned": true},
			{"id": 2, "uuid": "e23record000000000000002", "team_id": 1, "integration_token_id": 1, "dns_provider_zone_id": 1, "provider_record_id": "rec-2", "type": "A", "name": "manual.example.com", "content": "203.0.113.11", "owned": false},
		},
		"managed_dns_record_references": {
			{"id": 1, "managed_dns_record_id": 1, "resource_type": dns.ApplicationType, "resource_id": 1},
			{"id": 2, "managed_dns_record_id": 2, "resource_type": dns.ApplicationType, "resource_id": 1},
		},
	})

	cleanup := &dns.Cleanup{Provider: e23Provider(nil), Now: func() time.Time { return time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC) }}

	used, err := cleanup.ResourcesUsingHostname(ctx, "app.example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(used) != 3 {
		t.Fatalf("ResourcesUsingHostname = %+v, want the three apps", used)
	}

	used, err = cleanup.ResourcesUsingHostname(ctx, "app.example.com", []string{dns.ApplicationType + "|1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(used) != 2 {
		t.Fatalf("ResourcesUsingHostname except the owner = %+v", used)
	}

	// The domain is removed from the first app. The same team still uses the
	// hostname, so the record stays and the third app takes the reference.
	if _, err := db.Table("applications").WhereEq("id", 1).Update(ctx, db.Values{"fqdn": nil}); err != nil {
		t.Fatal(err)
	}
	result, err := cleanup.ReleaseHostname(ctx, &dns.ResourceRef{Type: dns.ApplicationType, ID: 1}, "app.example.com", 1, true)
	if err != nil || result != nil {
		t.Fatalf("releasing a shared hostname = %v, %v", result, err)
	}
	reference, err := model.Query[models.ManagedDnsRecordReference]().WhereEq("managed_dns_record_id", 1).First(ctx)
	if err != nil || reference.ResourceID != 3 {
		t.Fatalf("the record reference = %+v, %v, want the third app", reference, err)
	}

	// A record Coolify did not create is forgotten locally and never reaches
	// the provider.
	result, err = cleanup.ReleaseHostname(ctx, &dns.ResourceRef{Type: dns.ApplicationType, ID: 1}, "manual.example.com", 1, true)
	if err != nil || result == nil || *result != dns.NotOwned {
		t.Fatalf("releasing a record Coolify does not own = %v, %v", result, err)
	}
	if kind := e23RecordKind(t, ctx, "manual.example.com"); kind != "forgotten" {
		t.Fatalf("a record Coolify does not own was %s", kind)
	}
}

// TestE23CleanupForgetsARecordOnlyAnotherTeamUses proves the local row is
// dropped without touching the provider when another team owns the hostname.
func TestE23CleanupForgetsARecordOnlyAnotherTeamUses(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the DNS cleanup test")
	}

	dsn := e23PrepareDatabase(t, baseURL)
	client := e23Client(t, dsn)
	ctx := client.Context()

	e23Reset(t, ctx)
	e23InsertSetup(t, ctx, map[string][]map[string]any{
		"teams":              {{"id": 1, "name": "Acme"}, {"id": 2, "name": "Other"}},
		"projects":           {{"id": 1, "uuid": "e23project000000000001", "name": "Acme", "team_id": 1}, {"id": 2, "uuid": "e23project000000000002", "name": "Other", "team_id": 2}},
		"environments":       {{"id": 1, "uuid": "e23env00000000000000001", "name": "production", "project_id": 1}, {"id": 2, "uuid": "e23env00000000000000002", "name": "production", "project_id": 2}},
		"integration_tokens": {{"id": 1, "uuid": "e23token0000000000000001", "team_id": 1, "provider": "cloudflare", "name": "Cloudflare", "token": "cf-token", "capabilities": []any{"dns"}, "metadata": map[string]any{}}},
		"dns_provider_zones": {{"id": 1, "uuid": "e23zone00000000000000001", "integration_token_id": 1, "provider_zone_id": "zone-1", "name": "example.com"}},
		"applications": {
			{"id": 1, "uuid": "e23app0000000000000001", "name": "Web", "environment_id": 1, "git_repository": "https://github.com/acme/web", "git_branch": "main", "build_pack": "nixpacks", "fqdn": "https://app.example.com"},
			{"id": 2, "uuid": "e23app0000000000000002", "name": "Other", "environment_id": 2, "git_repository": "https://github.com/other/web", "git_branch": "main", "build_pack": "nixpacks", "fqdn": "https://app.example.com"},
		},
		"managed_dns_records": {
			{"id": 1, "uuid": "e23record000000000000001", "team_id": 1, "integration_token_id": 1, "dns_provider_zone_id": 1, "provider_record_id": "rec-1", "type": "A", "name": "app.example.com", "content": "203.0.113.10", "owned": true},
		},
		"managed_dns_record_references": {
			{"id": 1, "managed_dns_record_id": 1, "resource_type": dns.ApplicationType, "resource_id": 1},
		},
	})

	if _, err := db.Table("applications").WhereEq("id", 1).Update(ctx, db.Values{"fqdn": nil}); err != nil {
		t.Fatal(err)
	}

	cleanup := &dns.Cleanup{Provider: e23Provider(nil)}
	result, err := cleanup.ReleaseHostname(ctx, &dns.ResourceRef{Type: dns.ApplicationType, ID: 1}, "app.example.com", 1, true)
	if err != nil || result != nil {
		t.Fatalf("releasing a hostname only another team uses = %v, %v", result, err)
	}
	if kind := e23RecordKind(t, ctx, "app.example.com"); kind != "forgotten" {
		t.Fatalf("the local record was %s, want forgotten", kind)
	}
}

func e23Client(t *testing.T, dsn string) *laraveltest.Client {
	t.Helper()

	fixture := e23LoadFixture(t)

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              fixture.AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
}

func e23Provider(transport http.RoundTripper) *dns.Provider {
	provider := dns.NewProvider()
	provider.InstanceID = func(context.Context) string { return "" }
	if transport != nil {
		provider.HTTP = &http.Client{Transport: transport}
	}

	return provider
}

func e23ReferenceCount(t *testing.T, ctx context.Context, recordID int64) int {
	t.Helper()

	count, err := db.Table("managed_dns_record_references").WhereEq("managed_dns_record_id", recordID).Count(ctx)
	if err != nil {
		t.Fatalf("count the references of record %d: %v", recordID, err)
	}

	return count
}

func e23RecordKind(t *testing.T, ctx context.Context, hostname string) string {
	t.Helper()

	record, err := model.Query[models.ManagedDnsRecord]().WhereEq("name", hostname).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return "forgotten"
		}
		t.Fatalf("check the record of %s: %v", hostname, err)
	}

	return "kept: " + record.ProviderRecordID
}

func e23StrPtr(value string) *string {
	return &value
}
