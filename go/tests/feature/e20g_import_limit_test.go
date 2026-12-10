package feature_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

const (
	e20gAppKey = "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	e20gToken  = "1|e20g-import-token-000000000000000000000"
)

// TestE20gImportAcceptsABundleAboveTheFrameworkBodyLimit is the gate of the
// fifth E-20g fix: a real bundle is larger than the 2 MiB default of the
// framework, which PHP accepts. The oversized body must reach the validation,
// which answers 422 for the unknown field, instead of 413.
func TestE20gImportAcceptsABundleAboveTheFrameworkBodyLimit(t *testing.T) {
	dsn := e20gDatabase(t)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":                       "testing",
		"APP_DEBUG":                     "true",
		"APP_KEY":                       e20gAppKey,
		"APP_URL":                       "https://coolify.test",
		"BCRYPT_ROUNDS":                 "4",
		"BROADCAST_CONNECTION":          "discard",
		"CACHE_STORE":                   "memory",
		"DATABASE_URL":                  dsn,
		"FEATURE_STORE":                 "memory",
		"INERTIA_SSR":                   "false",
		"MAIL_MAILER":                   "log",
		"OTEL_SDK_DISABLED":             "true",
		"QUEUE_CONNECTION":              "sync",
		"SEARCH_ENGINE":                 "database",
		"SESSION_DRIVER":                "memory",
		"SELF_HOSTED":                   "true",
		"SMS_SENDER":                    "log",
		"WORKFLOW_STORE":                "memory",
		"API_FAILED_REQUEST_RATE_LIMIT": "0",
	}))
	e20gSeed(t, client.Context())

	pad := strings.Repeat("a", 3<<20)
	body := fmt.Sprintf(`{"bundle":{},"dry_run":true,"pad":%q}`, pad)

	response := client.WithHeader("Authorization", "Bearer "+e20gToken).
		WithHeader("Accept", "application/json").
		PostBody("/api/v1/servers/import", "application/json", []byte(body))
	if response.Status == 413 {
		t.Fatalf("a %d MiB bundle was refused by the body limit: %s", len(body)>>20, response.Body)
	}
	if response.Status != 422 || !strings.Contains(response.Body, "pad") {
		t.Fatalf("status = %d, want the 422 of the unknown field: %s", response.Status, response.Body)
	}
}

// e20gSeed inserts the team, the user, the API token, and the instance settings
// that the v1 middleware reads.
func e20gSeed(t *testing.T, ctx context.Context) {
	t.Helper()

	e20gInsert(t, ctx, "teams", db.Values{"id": 1, "name": "E-20g Team", "personal_team": true})
	e20gInsert(t, ctx, "users", db.Values{"id": 1, "name": "Owner", "email": "owner@example.com", "current_team_id": 1})
	e20gInsert(t, ctx, "team_user", db.Values{"id": 1, "team_id": 1, "user_id": 1, "role": "owner"})
	e20gInsert(t, ctx, "instance_settings", db.Values{
		"id":             0,
		"is_api_enabled": true,
		"fqdn":           "https://coolify.test",
	})
	e20gInsert(t, ctx, "personal_access_tokens", db.Values{
		"id":             1,
		"tokenable_type": models.UserMorphName,
		"tokenable_id":   1,
		"name":           "e20g",
		"token":          models.HashToken(strings.TrimPrefix(e20gToken, "1|")),
		"team_id":        "1",
		"abilities":      `["write","deploy"]`,
	})
}

func e20gInsert(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()

	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("seed %s: %v", table, err)
	}
}

// e20gDatabase creates the task database with the PHP tables this test reads.
func e20gDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the E-20g import body limit test")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_e20g")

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

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	for _, table := range []string{"users", "teams", "team_user", "personal_access_tokens", "instance_settings"} {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := e20gCreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func e20gCreateTableSQL(dump, table string) (string, error) {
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
