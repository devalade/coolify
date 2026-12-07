package audit_test

import (
	"testing"
	"time"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/internal/audit"
	"app/models"
)

func TestURL(t *testing.T) {
	ptr := func(value string) *string { return &value }

	cases := map[string]struct {
		value any
		want  *string
	}{
		"not a string": {value: 42},
		"empty":        {value: ""},
		"user info":    {value: "https://user:token@example.com:8443/path?q=1#frag", want: ptr("https://example.com:8443/path")},
		"no path":      {value: "https://example.com", want: ptr("https://example.com")},
		"invalid":      {value: "not a url", want: ptr("[invalid-url]")},
		"no host":      {value: "https:///path", want: ptr("[invalid-url]")},
		"other scheme": {value: "ftp://host/a/b", want: ptr("ftp://host/a/b")},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := audit.URL(c.value)
			if c.want == nil {
				if got != nil {
					t.Fatalf("URL(%v) = %q, want nil", c.value, *got)
				}

				return
			}
			if got == nil || *got != *c.want {
				t.Fatalf("URL(%v) = %v, want %q", c.value, got, *c.want)
			}
		})
	}
}

func TestChangedFieldsIgnoresTimestampsAndEqualValues(t *testing.T) {
	before := map[string]any{
		"name":       "Analytics",
		"enabled":    false,
		"limit":      "10",
		"created_at": "2026-01-01 00:00:00",
	}
	after := map[string]any{
		"name":       "Analytics",
		"enabled":    0,
		"limit":      10,
		"created_at": "2026-01-01 00:00:00",
		"updated_at": "2026-01-02 00:00:00",
	}

	if got := audit.ChangedFields(before, after); len(got) != 0 {
		t.Fatalf("loosely equal values count as changes: %v", got)
	}

	after["name"] = "Engines"
	after["team_id"] = nil
	if got := audit.ChangedFields(before, after); len(got) != 1 || got[0] != "name" {
		t.Fatalf("ChangedFields = %v, want [name]", got)
	}

	after["team_id"] = 9
	if got := audit.ChangedFields(before, after); len(got) != 2 || got[0] != "name" || got[1] != "team_id" {
		t.Fatalf("ChangedFields = %v, want [name team_id]", got)
	}
}

func TestSavedFieldsDropsTimestamps(t *testing.T) {
	changes := map[string]models.AuditChange{
		"name":       {Old: "a", New: "b"},
		"created_at": {Old: nil, New: "2026-01-01"},
		"updated_at": {Old: "2026-01-01", New: "2026-01-02"},
	}

	got := audit.SavedFields(changes)
	if len(got) != 1 || got[0] != "name" {
		t.Fatalf("SavedFields = %v, want [name]", got)
	}
}

func TestFailureDeduplicationWindow(t *testing.T) {
	cases := []struct {
		event string
		attrs map[string]any
		want  time.Duration
	}{
		{event: "auth.user.login_failed", want: time.Minute},
		{event: "webhook.sentinel.signature_failed", attrs: map[string]any{"reason": "server_not_found"}, want: time.Hour},
		{event: "webhook.sentinel.signature_failed", attrs: map[string]any{"reason": "subscription_unpaid"}, want: time.Hour},
		{event: "webhook.sentinel.signature_failed", attrs: map[string]any{"reason": "bad_signature"}, want: 5 * time.Minute},
		{event: "api.auth.unauthenticated", want: 5 * time.Minute},
		{event: "api.auth.ability_denied", want: 5 * time.Minute},
		{event: "mcp.auth.scope_denied", want: 5 * time.Minute},
		{event: "webhook.GitHub.signature_failed", want: 5 * time.Minute},
		{event: "ui.application.settings_updated", want: 0},
		{event: "api.private_key.created", want: 0},
	}

	for _, c := range cases {
		t.Run(c.event, func(t *testing.T) {
			if got := audit.FailureDeduplicationWindow(c.event, c.attrs); got != c.want {
				t.Fatalf("FailureDeduplicationWindow = %s, want %s", got, c.want)
			}
		})
	}
}

func TestShouldRecordKeepsOneFailurePerWindow(t *testing.T) {
	client := p11Client(t)
	attrs := map[string]any{"reason": "invalid_signature"}

	if !audit.ShouldRecord(client.Context(), "webhook.github.signature_failed", attrs) {
		t.Fatal("the first failure was dropped")
	}
	if audit.ShouldRecord(client.Context(), "webhook.github.signature_failed", attrs) {
		t.Fatal("a repeated failure from the same source was recorded")
	}

	otherIP := audit.WithRequest(client.Context(), &audit.Request{IP: "198.51.100.7"})
	if !audit.ShouldRecord(otherIP, "webhook.github.signature_failed", attrs) {
		t.Fatal("a failure from another IP was dropped")
	}

	for range 2 {
		if !audit.ShouldRecord(client.Context(), "api.private_key.created", nil) {
			t.Fatal("an event without a deduplication window was dropped")
		}
	}
}

func p11Client(t *testing.T) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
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
