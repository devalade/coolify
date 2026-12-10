package audit_test

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"os"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/audit"
	"app/models"
	"app/tests/dbname"
)

// TestE01cApplicationEventStoresItsTeam is the gate for E-01c. The
// applications table has no team_id column, so an event that names only an
// application resolves its team through the environment and the project.
func TestE01cApplicationEventStoresItsTeam(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the audit gate")
	}

	dsn := e01cPrepareDatabase(t, baseURL)
	e01cExec(t, dsn, "insert into projects (id, uuid, name, team_id) values (31, 'project-uuid-1', 'Acme', 42)")
	e01cExec(t, dsn, "insert into environments (id, name, project_id, uuid) values (17, 'production', 31, 'environment-uuid-1')")
	e01cExec(t, dsn, "insert into applications (id, uuid, name, git_repository, git_branch, build_pack, environment_id) values (5, 'app-uuid-1', 'Acme App', 'https://github.com/acme/app.git', 'main', 'dockerfile', 17)")

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)),
		"DATABASE_URL":         dsn,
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

	for _, uuid := range []string{"app-uuid-1", "missing-uuid"} {
		err := audit.Record(client.Context(), audit.Entry{
			Event:   "scheduler.application.deployment.started",
			Context: map[string]any{"application_uuid": uuid},
			Level:   models.AuditLevelInfo,
		})
		if err != nil {
			t.Fatalf("record the event of application %s: %v", uuid, err)
		}
	}

	event, err := model.Query[models.AuditEvent]().
		Where("resource_uuid", "=", "app-uuid-1").
		First(client.Context())
	if err != nil {
		t.Fatalf("read the audit event: %v", err)
	}
	if event.TeamID == nil || *event.TeamID != 42 {
		t.Fatalf("the event team is %v, want 42", event.TeamID)
	}

	unknown, err := model.Query[models.AuditEvent]().
		Where("resource_uuid", "=", "missing-uuid").
		First(client.Context())
	if err != nil {
		t.Fatalf("read the event of the unknown application: %v", err)
	}
	if unknown.TeamID != nil {
		t.Fatalf("the event of an unknown application has team %v, want none", *unknown.TeamID)
	}
}

// e01cPrepareDatabase creates this task's own database with the audit table
// and the tables an application team is resolved through.
func e01cPrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_e01c")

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
	dsn := targetURL.String()

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	for _, table := range []string{"audit_events", "applications", "environments", "projects"} {
		e01cExec(t, dsn, "drop table if exists "+table+" cascade")
	}
	e01cExec(t, dsn, "drop sequence if exists audit_events_id_seq")

	for _, statement := range []string{
		e01cCreateTableSQL(t, string(dump), "audit_events"),
		"create sequence public.audit_events_id_seq",
		"alter table public.audit_events alter column id set default nextval('public.audit_events_id_seq')",
		"alter table public.audit_events add constraint audit_events_pkey primary key (id)",
		e01cCreateTableSQL(t, string(dump), "projects"),
		e01cCreateTableSQL(t, string(dump), "environments"),
		e01cCreateTableSQL(t, string(dump), "applications"),
	} {
		e01cExec(t, dsn, statement)
	}

	return dsn
}

func e01cCreateTableSQL(t *testing.T, dump, table string) string {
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

func e01cExec(t *testing.T, dsn, statement string, args ...any) {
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
