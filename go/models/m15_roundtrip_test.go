package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestM15ModelsRoundTripWithPHP is the gate for M-15. It inserts the rows the
// PHP models write, reads them through the Go models, compares every cast
// value, updates them, and asks the PHP models to read the rows Go wrote back.
func TestM15ModelsRoundTripWithPHP(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the model round trip")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := m15Autoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	fixture := m15GenerateRows(t, php, autoload)
	dsn := m15PrepareDatabase(t, baseURL)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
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
	ctx := client.Context()

	m15InsertRows(t, ctx, fixture)
	m15AssertInitialValues(t, ctx, fixture)
	m15AssertScopes(t, ctx)
	m15AssertRelationships(t, ctx)
	expected := m15UpdateRows(t, ctx, fixture)

	m15VerifyWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
	m15AssertAnonymize(t, ctx)
}

const m15Tables = "users, teams, audit_events, integration_tokens, oauth_identities, oauth_settings, subscriptions"

// m15ReferencedTables hold the rows a token must not have before it can be
// deleted; the round trip creates them but inserts none.
const m15ReferencedTables = "secret_manager_links, managed_dns_records"

// m15VerifiedTables are the tables whose PHP models read the rows Go wrote.
const m15VerifiedTables = "audit_events, integration_tokens, oauth_identities, oauth_settings, subscriptions"

type m15Fixture struct {
	AppKey string            `json:"app_key"`
	Rows   map[string]m15Row `json:"rows"`
}

type m15Row struct {
	ID    int64          `json:"id"`
	Raw   map[string]any `json:"raw"`
	Plain map[string]any `json:"plain"`
}

func m15GenerateRows(t *testing.T, php, autoload string) m15Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m15/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m15Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func m15PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m15")

	adminURL := *base
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()

	adminCtx := admin.Context(context.Background())
	existing, err := db.Select[int](adminCtx, "select 1 from pg_database where datname = ?", name)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
			t.Fatalf("create the %s database: %v", name, err)
		}
	}

	targetURL := *base
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the %s database: %v", name, err)
	}
	defer target.Close()

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	for _, table := range strings.Split(m15Tables+", "+m15ReferencedTables, ", ") {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := m15CreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func m15CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}

func m15InsertRows(t *testing.T, ctx context.Context, fixture m15Fixture) {
	t.Helper()

	for _, table := range strings.Split(m15Tables, ", ") {
		values := db.Values{}
		for column, value := range fixture.Rows[table].Raw {
			values[column] = m15SQLValue(value)
		}
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("insert %s: %v", table, err)
		}
	}

	// An event of the instance itself has no team, and is newer than the one
	// of the team.
	if err := db.Table("audit_events").Insert(ctx, db.Values{
		"id":          52,
		"team_id":     nil,
		"event":       "instance.updated",
		"source":      "system",
		"action":      "updated",
		"actor_type":  "system",
		"description": "Instance Updated",
		"metadata":    db.NewJSON[any](map[string]any{}),
		"created_at":  time.Date(2026, time.March, 6, 7, 8, 9, 0, time.UTC),
		"level":       "info",
	}); err != nil {
		t.Fatalf("insert the instance audit event: %v", err)
	}
}

func m15SQLValue(value any) any {
	number, ok := value.(json.Number)
	if !ok {
		return value
	}
	if integer, err := number.Int64(); err == nil {
		return integer
	}
	if decimal, err := number.Float64(); err == nil {
		return decimal
	}

	return number.String()
}

func m15AssertInitialValues(t *testing.T, ctx context.Context, fixture m15Fixture) {
	t.Helper()

	audit, err := model.Find[models.AuditEvent](ctx, fixture.Rows["audit_events"].ID)
	if err != nil {
		t.Fatalf("read the audit event: %v", err)
	}
	if audit.Event != "application.deployment.started" || audit.Source != "system" || audit.Action != "started" || audit.Level != "info" {
		t.Fatalf("the audit event is %q/%q/%q/%q", audit.Event, audit.Source, audit.Action, audit.Level)
	}
	if audit.ActorID == nil || *audit.ActorID != 7 || audit.ActorTokenName == nil || *audit.ActorTokenName != "Deploy token" {
		t.Fatalf("the audit actor is %v/%v", audit.ActorID, audit.ActorTokenName)
	}
	if audit.ResourceUUID == nil || *audit.ResourceUUID != "app-uuid-1" {
		t.Fatalf("the audit resource uuid is %v", audit.ResourceUUID)
	}
	m15AssertJSON(t, "audit metadata", audit.Metadata.V, fixture.Rows["audit_events"].Plain["metadata"])
	m15AssertJSON(t, "audit changes", audit.Changes.Value, fixture.Rows["audit_events"].Plain["changes"])
	if audit.Changes == nil || !reflect.DeepEqual(audit.Changes.Value["settings.memory"].New, float64(1024)) {
		t.Fatalf("the audit change for settings.memory is %+v", audit.Changes)
	}

	token, err := model.Find[models.IntegrationToken](ctx, fixture.Rows["integration_tokens"].ID)
	if err != nil {
		t.Fatalf("read the integration token: %v", err)
	}
	if token.Token.Value != "cf-secret" {
		t.Fatalf("the token secret is %q", token.Token.Value)
	}
	if token.UUID != "integrationtokenpublicid" {
		t.Fatalf("the token uuid is %q", token.UUID)
	}
	m15AssertJSON(t, "token capabilities", token.Capabilities.V, []string{"dns", "tunnel"})
	m15AssertJSON(t, "token metadata", token.Metadata.V, fixture.Rows["integration_tokens"].Plain["metadata"])
	if !token.HasCapability("tunnel") || token.HasCapability("secrets") {
		t.Fatalf("the token capabilities are %v", token.Capabilities.V)
	}
	if !token.AutomaticDNSEnabled() || !token.ProxiedDNSEnabled() {
		t.Fatal("the Cloudflare token does not write proxied DNS records")
	}

	identity, err := model.Find[models.OauthIdentity](ctx, fixture.Rows["oauth_identities"].ID)
	if err != nil {
		t.Fatalf("read the oauth identity: %v", err)
	}
	if identity.Provider != "azure" || identity.Issuer == "" || identity.ProviderUserID != "azure-user-1" {
		t.Fatalf("the oauth identity is %+v", identity)
	}
	m15AssertJSON(t, "identity claims", identity.RawClaims.V, fixture.Rows["oauth_identities"].Plain["raw_claims"])

	setting, err := model.Find[models.OauthSetting](ctx, fixture.Rows["oauth_settings"].ID)
	if err != nil {
		t.Fatalf("read the oauth setting: %v", err)
	}
	if setting.ClientSecret == nil || setting.ClientSecret.Value != "client-secret" {
		t.Fatalf("the oauth client secret is %v", setting.ClientSecret)
	}
	if setting.ClockSkewSeconds != 90 || !setting.Enabled || !setting.UsePkce || setting.RequireEmailVerified {
		t.Fatalf("the oauth setting is %+v", setting)
	}
	if m15Join(setting.ScopeList()) != "openid email profile" {
		t.Fatalf("the oauth scopes are %v", setting.ScopeList())
	}
	if label := setting.LoginLabel(); label != "Company SSO" {
		t.Fatalf("the oauth label is %q", label)
	}

	subscription, err := model.Find[models.Subscription](ctx, fixture.Rows["subscriptions"].ID)
	if err != nil {
		t.Fatalf("read the subscription: %v", err)
	}
	if !subscription.IsPaying() {
		t.Fatal("a past-due subscription does not count as paying")
	}
	if subscription.StripePlanID == nil || *subscription.StripePlanID != "price_dynamic_yearly" {
		t.Fatalf("the subscription plan is %v", subscription.StripePlanID)
	}
	if interval := subscription.BillingInterval([]string{"price_dynamic_yearly"}); interval != "yearly" {
		t.Fatalf("the billing interval is %q", interval)
	}
}

// m15AssertScopes proves the audit visibility, filter, and order scopes build
// the queries the API reads.
func m15AssertScopes(t *testing.T, ctx context.Context) {
	t.Helper()

	audit := models.AuditEvent{}
	count := func(q *model.Builder[models.AuditEvent]) int {
		t.Helper()
		n, err := q.Count(ctx)
		if err != nil {
			t.Fatalf("count the audit events: %v", err)
		}

		return n
	}

	if n := count(audit.VisibleToTeam(model.Query[models.AuditEvent](), 9, false)); n != 1 {
		t.Fatalf("the team sees %d events, want 1", n)
	}
	if n := count(audit.VisibleToTeam(model.Query[models.AuditEvent](), 9, true)); n != 2 {
		t.Fatalf("the team sees %d events with the instance, want 2", n)
	}
	if n := count(audit.VisibleToTeam(model.Query[models.AuditEvent](), 8, false)); n != 0 {
		t.Fatalf("another team sees %d events, want 0", n)
	}
	if n := count(audit.Filtered(model.Query[models.AuditEvent](), "Analytics", models.AuditFilterAll, models.AuditFilterAll, true)); n != 1 {
		t.Fatalf("the search finds %d events, want 1", n)
	}
	if n := count(audit.Filtered(model.Query[models.AuditEvent](), "", "started", models.AuditFilterAll, true)); n != 1 {
		t.Fatalf("the action filter finds %d events, want 1", n)
	}
	if n := count(audit.Filtered(model.Query[models.AuditEvent](), "", models.AuditFilterAll, "webhook", true)); n != 0 {
		t.Fatalf("the source filter finds %d events, want 0", n)
	}

	latest, err := audit.LatestFirst(model.Query[models.AuditEvent]()).Get(ctx)
	if err != nil {
		t.Fatalf("read the latest events: %v", err)
	}
	if len(latest) != 2 || latest[0].ID != 52 {
		t.Fatalf("the latest events are %+v", latest)
	}
}

func m15AssertRelationships(t *testing.T, ctx context.Context) {
	t.Helper()

	identity, err := model.Query[models.OauthIdentity]().With("user").First(ctx)
	if err != nil {
		t.Fatalf("load the oauth identity's user: %v", err)
	}
	if identity.User == nil || identity.User.Name != "Ada Lovelace" {
		t.Fatalf("the oauth identity's user is %+v", identity.User)
	}

	subscription, err := model.Query[models.Subscription]().With("team").First(ctx)
	if err != nil {
		t.Fatalf("load the subscription's team: %v", err)
	}
	if subscription.Team == nil || subscription.Team.Name != "Analytical Engines Team" {
		t.Fatalf("the subscription's team is %+v", subscription.Team)
	}

	token, err := model.Query[models.IntegrationToken]().With("team").First(ctx)
	if err != nil {
		t.Fatalf("load the token's team: %v", err)
	}
	if token.Team == nil || token.Team.ID != 9 {
		t.Fatalf("the token's team is %+v", token.Team)
	}

	blocker, err := token.DeletionBlocker(ctx)
	if err != nil || blocker != "" {
		t.Fatalf("an unused token is blocked from deletion: %q, %v", blocker, err)
	}

	if err := db.Table("secret_manager_links").Insert(ctx, db.Values{
		"id":                   1,
		"uuid":                 "secretmanagerlinkuuid",
		"resourceable_type":    "App\\Models\\Application",
		"resourceable_id":      1,
		"integration_token_id": token.ID,
	}); err != nil {
		t.Fatalf("insert a secret manager link: %v", err)
	}
	if blocker, err = token.DeletionBlocker(ctx); err != nil || blocker == "" {
		t.Fatalf("a linked token is not blocked from deletion: %q, %v", blocker, err)
	}
}

func m15UpdateRows(t *testing.T, ctx context.Context, fixture m15Fixture) map[string]m15Row {
	t.Helper()

	expected := map[string]m15Row{}
	for _, table := range strings.Split(m15VerifiedTables, ", ") {
		spec := fixture.Rows[table]
		expected[table] = m15Row{ID: spec.ID, Plain: m15CopyMap(spec.Plain)}
	}

	audit, err := model.Find[models.AuditEvent](ctx, 51)
	if err != nil {
		t.Fatalf("read the audit event: %v", err)
	}
	if err := model.Update(ctx, &audit, db.Values{
		"level":       "warning",
		"description": "Analytics Restarted",
		"actor_name":  "Grace Hopper",
		"actor_email": nil,
		"metadata": db.NewJSON[any](map[string]any{
			"application_uuid": "app-uuid-1",
			"note":             "safe",
		}),
		"changes": map[string]models.AuditChange{
			"level": {Old: "info", New: "warning"},
		},
	}); err != nil {
		t.Fatalf("update the audit event: %v", err)
	}
	audit, err = model.Find[models.AuditEvent](ctx, 51)
	if err != nil {
		t.Fatalf("read the updated audit event: %v", err)
	}
	if audit.Level != "warning" || audit.Description != "Analytics Restarted" {
		t.Fatalf("the updated audit event is %+v", audit)
	}
	if audit.ActorEmail != nil || audit.ActorName == nil || *audit.ActorName != "Grace Hopper" {
		t.Fatalf("the updated audit actor is %v/%v", audit.ActorName, audit.ActorEmail)
	}
	if audit.Changes == nil || audit.Changes.Value["level"].New != "warning" {
		t.Fatalf("the updated audit changes are %+v", audit.Changes)
	}
	m15SetPlain(t, expected, "audit_events", map[string]any{
		"level":       "warning",
		"description": "Analytics Restarted",
		"actor_name":  "Grace Hopper",
		"actor_email": nil,
		"metadata": map[string]any{
			"application_uuid": "app-uuid-1",
			"note":             "safe",
		},
		"changes": map[string]any{
			"level": map[string]any{"old": "info", "new": "warning"},
		},
	})

	token, err := model.Find[models.IntegrationToken](ctx, 21)
	if err != nil {
		t.Fatalf("read the integration token: %v", err)
	}
	if err := model.Update(ctx, &token, db.Values{
		"name":         "Edge token renamed",
		"token":        "cf-secret-2",
		"capabilities": db.NewJSON([]string{"dns"}),
		"metadata":     db.NewJSON[any](map[string]any{"automatic_dns": false}),
	}); err != nil {
		t.Fatalf("update the integration token: %v", err)
	}
	token, err = model.Find[models.IntegrationToken](ctx, 21)
	if err != nil {
		t.Fatalf("read the updated integration token: %v", err)
	}
	if token.Name != "Edge token renamed" || token.Token.Value != "cf-secret-2" {
		t.Fatalf("the updated token is %+v", token)
	}
	if token.AutomaticDNSEnabled() || token.ProxiedDNSEnabled() {
		t.Fatal("the updated token still writes DNS records")
	}
	m15SetPlain(t, expected, "integration_tokens", map[string]any{
		"name":         "Edge token renamed",
		"token":        "cf-secret-2",
		"capabilities": []string{"dns"},
		"metadata":     map[string]any{"automatic_dns": false},
	})

	identity, err := model.Find[models.OauthIdentity](ctx, 4)
	if err != nil {
		t.Fatalf("read the oauth identity: %v", err)
	}
	if err := model.Update(ctx, &identity, db.Values{
		"email":      "Identity2@Example.COM",
		"raw_claims": db.NewJSON[any](map[string]any{"sub": "azure-user-2"}),
	}); err != nil {
		t.Fatalf("update the oauth identity: %v", err)
	}
	m15SetPlain(t, expected, "oauth_identities", map[string]any{
		"email":      "Identity2@Example.COM",
		"raw_claims": map[string]any{"sub": "azure-user-2"},
	})

	setting, err := model.Find[models.OauthSetting](ctx, 2)
	if err != nil {
		t.Fatalf("read the oauth setting: %v", err)
	}
	if err := model.Update(ctx, &setting, db.Values{
		"enabled":            false,
		"client_secret":      "client-secret-2",
		"scopes":             "openid email",
		"allow_registration": false,
		"clock_skew_seconds": 120,
		"base_url":           nil,
	}); err != nil {
		t.Fatalf("update the oauth setting: %v", err)
	}
	setting, err = model.Find[models.OauthSetting](ctx, 2)
	if err != nil {
		t.Fatalf("read the updated oauth setting: %v", err)
	}
	if setting.Enabled || setting.ClientSecret == nil || setting.ClientSecret.Value != "client-secret-2" {
		t.Fatalf("the updated oauth setting is %+v", setting)
	}
	if setting.ClockSkewSeconds != 120 || m15Join(setting.ScopeList()) != "openid email" {
		t.Fatalf("the updated oauth setting is %+v", setting)
	}
	if setting.CouldBeEnabled() {
		t.Fatal("an oidc setting without a base url could be enabled")
	}
	if setting.IsOidc() != true {
		t.Fatal("the oidc setting is not reported as oidc")
	}
	m15SetPlain(t, expected, "oauth_settings", map[string]any{
		"enabled":            false,
		"client_secret":      "client-secret-2",
		"scopes":             "openid email",
		"allow_registration": false,
		"clock_skew_seconds": 120,
		"base_url":           nil,
	})

	subscription, err := model.Find[models.Subscription](ctx, 31)
	if err != nil {
		t.Fatalf("read the subscription: %v", err)
	}
	if err := model.Update(ctx, &subscription, db.Values{"stripe_invoice_paid": true}); err != nil {
		t.Fatalf("mark the subscription paid: %v", err)
	}
	subscription, err = model.Find[models.Subscription](ctx, 31)
	if err != nil {
		t.Fatalf("read the paid subscription: %v", err)
	}
	if !subscription.IsPaying() || subscription.EndedAt != nil {
		t.Fatalf("a paid subscription has an end: %+v", subscription)
	}
	if plan := subscription.PlanType(true, map[string]string{"price_dynamic_yearly": "dynamic"}); plan != "dynamic" {
		t.Fatalf("the paid plan is %q", plan)
	}

	if err := model.Update(ctx, &subscription, db.Values{
		"stripe_invoice_paid": false,
		"stripe_past_due":     false,
		"stripe_plan_id":      "price_other",
	}); err != nil {
		t.Fatalf("stop the subscription: %v", err)
	}
	subscription, err = model.Find[models.Subscription](ctx, 31)
	if err != nil {
		t.Fatalf("read the stopped subscription: %v", err)
	}
	if subscription.IsPaying() || subscription.EndedAt == nil {
		t.Fatalf("an unpaid subscription has no end: %+v", subscription)
	}
	if plan := subscription.PlanType(true, map[string]string{"price_dynamic_yearly": "dynamic"}); plan != "" {
		t.Fatalf("an unpaid plan is %q", plan)
	}
	m15SetPlain(t, expected, "subscriptions", map[string]any{
		"stripe_invoice_paid": false,
		"stripe_past_due":     false,
		"stripe_plan_id":      "price_other",
	})

	return expected
}

func m15VerifyWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string]m15Row) {
	t.Helper()

	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the test database URL: %v", err)
	}
	password, _ := parsed.User.Password()
	port, _ := strconv.Atoi(parsed.Port())

	input, err := json.Marshal(map[string]any{
		"app_key": appKey,
		"database": map[string]any{
			"host":     parsed.Hostname(),
			"port":     port,
			"database": strings.TrimPrefix(parsed.Path, "/"),
			"username": parsed.User.Username(),
			"password": password,
		},
		"rows": rows,
	})
	if err != nil {
		t.Fatalf("encode the PHP verification input: %v", err)
	}

	command := exec.Command(php, "testdata/m15/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

// m15AssertAnonymize proves the audit query finds the events about a user and
// that the personal values in them are replaced at any depth.
func m15AssertAnonymize(t *testing.T, ctx context.Context) {
	t.Helper()

	if err := db.Table("audit_events").Insert(ctx, db.Values{
		"id":            101,
		"team_id":       9,
		"event":         "team.member.removed",
		"source":        "system",
		"action":        "removed",
		"actor_type":    "user",
		"actor_id":      42,
		"actor_name":    "Grace Hopper",
		"actor_email":   "grace@example.com",
		"resource_type": "user",
		"resource_name": "Grace Hopper",
		"description":   "Grace Hopper Removed",
		"metadata":      db.NewJSON[any](map[string]any{"member_id": 42, "note": "Grace Hopper"}),
		"ip_address":    "203.0.113.9",
		"user_agent":    "curl/8",
		"created_at":    time.Date(2026, time.March, 5, 6, 7, 8, 0, time.UTC),
		"level":         "info",
	}); err != nil {
		t.Fatalf("insert the event to anonymize: %v", err)
	}

	if err := models.AnonymizeUserEvents(ctx, &models.User{
		ID:    42,
		Name:  "Grace Hopper",
		Email: "Grace@Example.com",
	}); err != nil {
		t.Fatalf("anonymize the user: %v", err)
	}

	event, err := model.Find[models.AuditEvent](ctx, 101)
	if err != nil {
		t.Fatalf("read the anonymized event: %v", err)
	}
	if event.ActorName == nil || *event.ActorName != "[deleted user]" || event.ActorEmail != nil {
		t.Fatalf("the actor stays %v/%v", event.ActorName, event.ActorEmail)
	}
	if event.IPAddress != nil || event.UserAgent != nil {
		t.Fatalf("the request stays %v/%v", event.IPAddress, event.UserAgent)
	}
	if event.ResourceName == nil || *event.ResourceName != "[deleted user]" || event.Description != "[deleted user] Removed" {
		t.Fatalf("the resource stays %v/%q", event.ResourceName, event.Description)
	}
	m15AssertJSON(t, "anonymized metadata", event.Metadata.V, map[string]any{"member_id": 42, "note": "[deleted user]"})

	// This event is about the user without being done by them, so only the
	// metadata JSON query finds it.
	if err := db.Table("audit_events").Insert(ctx, db.Values{
		"id":          102,
		"team_id":     9,
		"event":       "team.member.added",
		"source":      "system",
		"action":      "added",
		"actor_type":  "system",
		"description": "Member Added",
		"metadata":    db.NewJSON[any](map[string]any{"target_user_id": 42, "invited": "grace@example.com"}),
		"created_at":  time.Date(2026, time.March, 6, 6, 7, 8, 0, time.UTC),
		"level":       "info",
	}); err != nil {
		t.Fatalf("insert the member event: %v", err)
	}
	if err := models.AnonymizeUserEvents(ctx, &models.User{
		ID:    42,
		Name:  "Grace Hopper",
		Email: "Grace@Example.com",
	}); err != nil {
		t.Fatalf("anonymize the member event: %v", err)
	}
	member, err := model.Find[models.AuditEvent](ctx, 102)
	if err != nil {
		t.Fatalf("read the member event: %v", err)
	}
	m15AssertJSON(t, "member metadata", member.Metadata.V, map[string]any{"target_user_id": 42, "invited": "[deleted user]"})

	if _, err := models.PruneAuditEvents(ctx); err != nil {
		t.Fatalf("prune the audit events: %v", err)
	}
}

func m15SetPlain(t *testing.T, expected map[string]m15Row, table string, values map[string]any) {
	t.Helper()

	spec, ok := expected[table]
	if !ok {
		t.Fatalf("no expected row for %s", table)
	}
	for column, value := range values {
		spec.Plain[column] = value
	}
	expected[table] = spec
}

func m15CopyMap(values map[string]any) map[string]any {
	copied := make(map[string]any, len(values))
	for key, value := range values {
		copied[key] = value
	}

	return copied
}

func m15AssertJSON(t *testing.T, label string, got, want any) {
	t.Helper()

	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}

	var gotValue, wantValue any
	if err := json.Unmarshal(gotJSON, &gotValue); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if err := json.Unmarshal(wantJSON, &wantValue); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("%s is %s, want %s", label, gotJSON, wantJSON)
	}
}

func m15Join(values []string) string {
	return strings.Join(values, " ")
}

func m15Autoload() string {
	if path := os.Getenv("COOLIFY_PHP_AUTOLOAD"); path != "" {
		return path
	}
	const fallback = "/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php"
	if _, err := os.Stat(fallback); err == nil {
		return fallback
	}

	return ""
}
