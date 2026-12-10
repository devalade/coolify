package audit_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/bootstrap"
	"app/internal/audit"
	"app/models"
	"app/tests/dbname"
)

// TestP11WritesTheSameRowsAsPHP is the gate for P-11. The real PHP auditLog
// helper writes three sample actions, the Go port writes the same three, and
// every stored column must match.
func TestP11WritesTheSameRowsAsPHP(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the audit gate")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	dsn := p11PrepareDatabase(t, baseURL)
	appKey := "base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	cases := p11Cases()

	phpRows := map[string]map[string]any{}
	for _, c := range cases {
		p11Truncate(t, dsn)
		phpRows[c.name] = p11RunPHP(t, php, autoload, appKey, p11DatabaseInput(t, dsn), c)
	}

	p11Truncate(t, dsn)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              appKey,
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
	for _, c := range cases {
		p11RecordGo(t, client, c)
	}

	goRows, err := model.Query[models.AuditEvent]().Get(client.Context())
	if err != nil {
		t.Fatalf("read the audit events Go wrote: %v", err)
	}
	sort.Slice(goRows, func(i, j int) bool { return goRows[i].ID < goRows[j].ID })

	if len(goRows) != len(cases) {
		t.Fatalf("Go wrote %d audit events, want %d", len(goRows), len(cases))
	}

	for i, c := range cases {
		want := p11Normalize(phpRows[c.name])
		got := p11Normalize(p11GoRow(goRows[i]))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s differs from PHP\nGo:  %s\nPHP: %s", c.name, p11JSON(got), p11JSON(want))
		}
	}
}

// TestP11ResolvesTheApplicationTeam proves the team fallback that PHP reads
// through the application when no token or team is given: an application
// belongs to an environment, which belongs to a project that holds the team.
func TestP11ResolvesTheApplicationTeam(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the audit gate")
	}

	dsn := p11PrepareDatabase(t, baseURL)
	p11Truncate(t, dsn)
	p11Exec(t, dsn, "insert into projects (id, uuid, name, team_id) values (31, 'project-uuid-1', 'Acme', 9)")
	p11Exec(t, dsn, "insert into environments (id, name, project_id, uuid) values (17, 'production', 31, 'environment-uuid-1')")
	p11Exec(t, dsn, "insert into applications (id, uuid, name, git_repository, git_branch, build_pack, environment_id) values (5, 'app-uuid-1', 'Acme App', 'https://github.com/acme/app.git', 'main', 'dockerfile', 17)")

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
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

	audit.Log(client.Context(), "scheduler.application.deployment.started", map[string]any{
		"application_uuid": "app-uuid-1",
	}, models.AuditLevelInfo)

	event, err := model.Query[models.AuditEvent]().First(client.Context())
	if err != nil {
		t.Fatalf("read the audit event: %v", err)
	}
	if event.TeamID == nil || *event.TeamID != 9 {
		t.Fatalf("the event team is %v, want 9", event.TeamID)
	}
	if event.ActorType != "scheduler" || event.Source != "scheduler" {
		t.Fatalf("the event actor is %q/%q", event.ActorType, event.Source)
	}
}

type p11Case struct {
	name    string
	event   string
	level   string
	context map[string]any
	changes map[string]models.AuditChange
	actor   *p11Actor
	request p11Request
	webhook *p11Webhook
}

type p11Actor struct {
	userID    int64
	name      string
	email     string
	tokenID   int64
	tokenName string
	teamID    string
}

type p11Request struct {
	url       string
	method    string
	ip        string
	userAgent string
	headers   map[string]string
}

type p11Webhook struct {
	provider string
	reason   string
}

func p11Cases() []p11Case {
	return []p11Case{
		{
			name:  "api token creates a private key",
			event: "api.private_key.created",
			level: models.AuditLevelInfo,
			context: map[string]any{
				"private_key_uuid": "pk-uuid-1",
				"private_key_name": "Deploy key",
				"project_uuid":     "project-uuid-1",
				"private_key":      "-----BEGIN PRIVATE KEY-----\nsecret\n-----END PRIVATE KEY-----",
				"repository":       "https://user:token@github.com/acme/infra.git",
			},
			actor: &p11Actor{userID: 7, name: "Ada Lovelace", email: "ada@example.com", tokenID: 21, tokenName: "Deploy token", teamID: "9"},
			request: p11Request{
				url:       "https://coolify.example.com/api/v1/private-keys",
				method:    "POST",
				ip:        "203.0.113.9",
				userAgent: "Pest/3.0",
			},
		},
		{
			name:  "user updates application settings",
			event: "ui.application.settings_updated",
			level: models.AuditLevelInfo,
			context: map[string]any{
				"team_id":          int64(9),
				"application_uuid": "app-uuid-1",
				"application_name": "Acme App",
				"changed_fields":   []string{"is_preview_deployments_enabled"},
				"actor_ip":         "198.51.100.7",
				"actor_user_agent": "Mozilla/5.0 (Test Browser)",
			},
			actor: &p11Actor{userID: 7, name: "Ada Lovelace", email: "ada@example.com"},
			request: p11Request{
				url:       "https://coolify.example.com/project/abc/environment/def/application/ghi",
				method:    "POST",
				ip:        "203.0.113.9",
				userAgent: "Mozilla/5.0",
			},
		},
		{
			name:  "github webhook signature fails",
			level: models.AuditLevelInfo,
			context: map[string]any{
				"server_uuid": "srv-uuid-1",
			},
			request: p11Request{
				url:       "https://coolify.example.com/webhooks/github",
				method:    "POST",
				ip:        "203.0.113.9",
				userAgent: "GitHub-Hookshot/abc123",
				headers:   map[string]string{"X-GitHub-Event": "push"},
			},
			webhook: &p11Webhook{provider: "github", reason: "invalid_signature"},
		},
		{
			name:  "user renames a server",
			event: "ui.server.updated",
			level: models.AuditLevelInfo,
			context: map[string]any{
				"team_id":        int64(9),
				"server_uuid":    "srv-uuid-1",
				"server_name":    "Hetzer",
				"changed_fields": []string{"name", "port"},
			},
			changes: map[string]models.AuditChange{
				"name": {Old: "Hetzner", New: "Hetzer"},
				"port": {Old: 22, New: 2222},
			},
			actor: &p11Actor{userID: 7, name: "Ada Lovelace", email: "ada@example.com"},
			request: p11Request{
				url:       "https://coolify.example.com/server/srv-uuid-1",
				method:    "PATCH",
				ip:        "203.0.113.9",
				userAgent: "Mozilla/5.0",
			},
		},
	}
}

func p11RecordGo(t *testing.T, client *laraveltest.Client, c p11Case) {
	t.Helper()

	ctx := client.Context()
	if c.actor != nil {
		ctx = auth.WithUser(ctx, &models.User{ID: c.actor.userID, Name: c.actor.name, Email: c.actor.email})
		if c.actor.tokenID != 0 {
			ctx = audit.WithToken(ctx, &models.PersonalAccessToken{
				ID:     c.actor.tokenID,
				Name:   c.actor.tokenName,
				TeamID: c.actor.teamID,
			})
		}
	}

	httpRequest := httptest.NewRequest(c.request.method, c.request.url, nil)
	httpRequest.RemoteAddr = c.request.ip + ":1234"
	httpRequest.Header.Set("User-Agent", c.request.userAgent)
	for name, value := range c.request.headers {
		httpRequest.Header.Set(name, value)
	}

	r := web.NewRequest(httpRequest).WithContext(ctx)
	if c.webhook != nil {
		audit.LogWebhookFailure(r, c.webhook.provider, c.webhook.reason, c.context)

		return
	}
	if c.changes != nil {
		if err := audit.Record(r, audit.Entry{
			Event:   c.event,
			Context: c.context,
			Level:   c.level,
			Changes: c.changes,
			Request: audit.FromRequest(r),
		}); err != nil {
			t.Fatalf("record %s: %v", c.name, err)
		}

		return
	}
	audit.LogRequest(r, c.event, c.context, c.level)
}

func p11GoRow(event models.AuditEvent) map[string]any {
	row := map[string]any{
		"team_id":          p11Deref(event.TeamID),
		"event":            event.Event,
		"source":           event.Source,
		"action":           event.Action,
		"level":            event.Level,
		"actor_type":       event.ActorType,
		"actor_id":         p11Deref(event.ActorID),
		"actor_name":       p11Deref(event.ActorName),
		"actor_email":      p11Deref(event.ActorEmail),
		"actor_token_id":   p11Deref(event.ActorTokenID),
		"actor_token_name": p11Deref(event.ActorTokenName),
		"resource_type":    p11Deref(event.ResourceType),
		"resource_uuid":    p11Deref(event.ResourceUUID),
		"resource_name":    p11Deref(event.ResourceName),
		"description":      event.Description,
		"metadata":         nil,
		"changes":          nil,
		"ip_address":       p11Deref(event.IPAddress),
		"user_agent":       p11Deref(event.UserAgent),
	}
	if event.Metadata != nil {
		row["metadata"] = event.Metadata.V
	}
	if event.Changes != nil {
		changes := make(map[string]any, len(event.Changes.Value))
		for field, change := range event.Changes.Value {
			changes[field] = map[string]any{"old": change.Old, "new": change.New}
		}
		row["changes"] = changes
	}

	return row
}

func p11RunPHP(t *testing.T, php, autoload, appKey string, database map[string]any, c p11Case) map[string]any {
	t.Helper()

	input := map[string]any{
		"app_key":  appKey,
		"database": database,
		"event":    c.event,
		"level":    c.level,
		"context":  c.context,
		"request": map[string]any{
			"url":        c.request.url,
			"method":     c.request.method,
			"ip":         c.request.ip,
			"user_agent": c.request.userAgent,
			"headers":    c.request.headers,
		},
	}
	if c.actor != nil {
		actor := map[string]any{
			"user_id": c.actor.userID,
			"name":    c.actor.name,
			"email":   c.actor.email,
		}
		if c.actor.tokenID != 0 {
			actor["token_id"] = c.actor.tokenID
			actor["token_name"] = c.actor.tokenName
			actor["team_id"] = c.actor.teamID
		}
		input["actor"] = actor
	}
	if c.changes != nil {
		input["changes"] = c.changes
	}
	if c.webhook != nil {
		input["webhook"] = map[string]any{"provider": c.webhook.provider, "reason": c.webhook.reason}
	}

	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("encode the PHP input: %v", err)
	}

	command := exec.Command(php, "testdata/p11/record_actions.php", autoload)
	command.Stdin = bytes.NewReader(encoded)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP recorded %s: %v: %s", c.name, err, stderr.String())
	}

	decoder := json.NewDecoder(&stdout)
	decoder.UseNumber()

	var row map[string]any
	if err := decoder.Decode(&row); err != nil {
		t.Fatalf("decode the PHP row: %v: %s", err, stdout.String())
	}

	return row
}

// p11Normalize makes values decoded from PHP, decoded from a JSON column, and
// read through the Go model comparable: every integral number becomes int64
// and every slice becomes []any.
func p11Normalize(value any) any {
	switch value := value.(type) {
	case nil:
		return nil
	case json.Number:
		if integer, err := value.Int64(); err == nil {
			return integer
		}
		decimal, _ := value.Float64()

		return decimal
	case int:
		return int64(value)
	case int32:
		return int64(value)
	case int64:
		return value
	case float32:
		return p11NormalizeFloat(float64(value))
	case float64:
		return p11NormalizeFloat(value)
	case []string:
		items := make([]any, len(value))
		for i, item := range value {
			items[i] = item
		}

		return items
	case []any:
		items := make([]any, len(value))
		for i, item := range value {
			items[i] = p11Normalize(item)
		}

		return items
	case map[string]any:
		items := make(map[string]any, len(value))
		for key, item := range value {
			items[key] = p11Normalize(item)
		}

		return items
	}

	return value
}

func p11NormalizeFloat(value float64) any {
	if value == float64(int64(value)) {
		return int64(value)
	}

	return value
}

func p11Deref[T any](value *T) any {
	if value == nil {
		return nil
	}

	return *value
}

func p11JSON(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}

	return string(encoded)
}

// TestP11DeduplicatesAndRenames proves the recording path keeps one repeated
// webhook failure per window, and records an event that an MCP tool raised
// through a REST controller as an mcp. event.
func TestP11DeduplicatesAndRenames(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the audit gate")
	}

	dsn := p11PrepareDatabase(t, baseURL)
	p11Truncate(t, dsn)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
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

	ctx := audit.WithRequest(client.Context(), &audit.Request{IP: "203.0.113.9"})
	for range 2 {
		audit.Log(ctx, "webhook.github.signature_failed", map[string]any{"reason": "invalid_signature"}, models.AuditLevelWarning)
	}
	audit.Log(ctx, "webhook.github.signature_failed", map[string]any{"reason": "missing_header"}, models.AuditLevelWarning)

	count, err := model.Query[models.AuditEvent]().Where("event", "=", "webhook.github.signature_failed").Count(client.Context())
	if err != nil {
		t.Fatalf("count the webhook failures: %v", err)
	}
	if count != 2 {
		t.Fatalf("stored %d webhook failures, want 2: one repeated failure and one new reason", count)
	}

	failure, err := model.Query[models.AuditEvent]().Where("event", "=", "webhook.github.signature_failed").First(client.Context())
	if err != nil {
		t.Fatalf("read the webhook failure: %v", err)
	}
	if failure.IPAddress == nil || *failure.IPAddress != "203.0.113.9" {
		t.Fatalf("the failure source ip is %v, want the request ip", failure.IPAddress)
	}

	audit.Log(audit.WithMCPBridge(client.Context()), "api.private_key.created", nil, models.AuditLevelInfo)

	event, err := model.Query[models.AuditEvent]().Where("event", "=", "mcp.private_key.created").First(client.Context())
	if err != nil {
		t.Fatalf("read the renamed event: %v", err)
	}
	if event.Source != "mcp" || event.ActorType != "mcp" {
		t.Fatalf("the renamed event is %q/%q", event.Source, event.ActorType)
	}
}

func p11PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_p11")

	adminURL := *base
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()

	adminCtx := admin.Context(t.Context())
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

	p11Exec(t, targetURL.String(), "drop table if exists audit_events cascade")
	p11Exec(t, targetURL.String(), "drop sequence if exists audit_events_id_seq")
	p11Exec(t, targetURL.String(), "drop table if exists applications cascade")
	p11Exec(t, targetURL.String(), "drop table if exists environments cascade")
	p11Exec(t, targetURL.String(), "drop table if exists projects cascade")

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	for _, statement := range []string{
		p11CreateTableSQL(t, string(dump), "audit_events"),
		"create sequence public.audit_events_id_seq",
		"alter table public.audit_events alter column id set default nextval('public.audit_events_id_seq')",
		"alter table public.audit_events add constraint audit_events_pkey primary key (id)",
		p11CreateTableSQL(t, string(dump), "projects"),
		p11CreateTableSQL(t, string(dump), "environments"),
		p11CreateTableSQL(t, string(dump), "applications"),
	} {
		p11Exec(t, targetURL.String(), statement)
	}

	return targetURL.String()
}

func p11CreateTableSQL(t *testing.T, dump, table string) string {
	t.Helper()

	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		t.Fatalf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n)")
	if end < 0 {
		t.Fatalf("the CREATE TABLE for %s has no end", table)
	}

	// A table with storage options continues after the closing paren with
	// "\nWITH (...);", so the statement is closed here instead.
	return rest[:end+2] + ";"
}

func p11DatabaseInput(t *testing.T, dsn string) map[string]any {
	t.Helper()

	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the test database URL: %v", err)
	}
	password, _ := parsed.User.Password()
	port, _ := strconv.Atoi(parsed.Port())

	return map[string]any{
		"host":     parsed.Hostname(),
		"port":     port,
		"database": strings.TrimPrefix(parsed.Path, "/"),
		"username": parsed.User.Username(),
		"password": password,
	}
}

func p11Truncate(t *testing.T, dsn string) {
	t.Helper()

	p11Exec(t, dsn, "truncate table audit_events restart identity")
}

func p11Exec(t *testing.T, dsn, statement string, args ...any) {
	t.Helper()

	target, err := db.Open(db.Config{URL: dsn}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	defer target.Close()

	if _, err := db.Exec(target.Context(t.Context()), statement, args...); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}
