package feature_test

import (
	"context"
	"maps"
	"net/url"
	"os"
	"slices"
	"testing"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// U-24: the image scan screens. The tests drive the real handlers over the PHP
// schema. Scans, Docker and SSH never run: the seams are faked.

var u24Tables = append(slices.Clone(u23Tables),
	"application_settings",
	"application_deployment_queues",
	"image_scans",
	"image_sboms",
	"image_scan_ignores",
	"image_scan_policies",
	"image_scan_notification_states",
	"activity_log",
	"server_host_scans",
	"standalone_postgresqls",
)

func u24App(t *testing.T) u23Fixture {
	t.Helper()

	return u24AppWithEnv(t, nil)
}

// u24AppWithEnv is u24App with some environment values replaced.
func u24AppWithEnv(t *testing.T, overrides map[string]string) u23Fixture {
	t.Helper()

	databaseURL := u24Database(t)
	env := map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      databaseURL,
		"FEATURE_STORE":     "memory",
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SEARCH_ENGINE":     "database",
		"SELF_HOSTED":       "true",
		"SESSION_DRIVER":    "memory",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}
	maps.Copy(env, overrides)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(env))
	u23Seed(t, client.Context())

	return u23Fixture{
		client: client,
		owner:  u24User(t, client, "jane@example.com"),
		member: u24User(t, client, "alex@example.com"),
		other:  u24User(t, client, "casey@example.com"),
	}
}

func u24User(t *testing.T, client *laraveltest.Client, email string) *models.User {
	t.Helper()

	user, err := models.UserByEmail(client.Context(), email)
	if err != nil {
		t.Fatalf("load %s: %v", email, err)
	}

	return user
}

func u24Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the U-24 tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	name := dbname.Name("coolify_u24")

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
	for _, table := range u24Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u24SeedWorld seeds the two teams of U-23 and stores their private keys
// encrypted, as the application does, because the server pages load them.
func u24SeedWorld(t *testing.T, app u23Fixture) {
	t.Helper()

	u23SeedWorld(t, app)
	ctx := app.client.Context()
	key, err := crypt.EncryptString(ctx, "not-a-real-key")
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}
	if _, err := db.Table("private_keys").Update(ctx, db.Values{"private_key": key}); err != nil {
		t.Fatalf("store the private keys: %v", err)
	}
}
