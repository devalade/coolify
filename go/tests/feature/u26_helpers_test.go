package feature_test

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// U-26: admin, tags, dev previews and the star button. The tests drive the real
// handlers over the PHP schema. Team 0 (the root team) has the root user 0,
// owner Jane, and member Alex; team 1 has owner Casey and must never see the
// data of team 0.

var u26Tables = append([]string{
	"stars",
	"project_settings",
	"environment_variables",
	"taggables",
	"subscriptions",
	"application_deployment_queues",
	"application_settings",
	"user_changelog_reads",
	"email_notification_settings",
	"discord_notification_settings",
	"slack_notification_settings",
	"telegram_notification_settings",
	"pushover_notification_settings",
	"webhook_notification_settings",
}, u23Tables...)

type u26Fixture struct {
	client *laraveltest.Client
	root   *models.User
	owner  *models.User
	member *models.User
	other  *models.User
}

func u26App(t *testing.T, env map[string]string) u26Fixture {
	t.Helper()

	environment := map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u26Database(t),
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
	for key, value := range env {
		environment[key] = value
	}
	// The handlers read isCloud() from the process environment, like the shell does.
	t.Setenv("SELF_HOSTED", environment["SELF_HOSTED"])
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(environment))
	ctx := client.Context()

	u23Seed(t, ctx)
	now := time.Now().UTC()
	if err := db.Table("users").Insert(ctx, db.Values{
		"id": 0, "name": "Root User", "email": "root@example.com", "password": "unused",
		"current_team_id": 0, "email_verified_at": now, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the root user: %v", err)
	}
	if err := db.Table("team_user").Insert(ctx, db.Values{"team_id": 0, "user_id": 0, "role": "owner", "created_at": now, "updated_at": now}); err != nil {
		t.Fatalf("seed the root membership: %v", err)
	}
	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	fixture := u26Fixture{
		client: client,
		root:   load("root@example.com"), owner: load("jane@example.com"),
		member: load("alex@example.com"), other: load("casey@example.com"),
	}
	u26SeedWorld(t, fixture)

	return fixture
}

func u26Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the U-26 tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	name := dbname.Name("coolify_u26")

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
	for _, table := range u26Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u26SeedWorld adds, for each team, a docker destination, an application and a
// service. Team 0 owns id 1 of each, team 1 owns id 2.
func u26SeedWorld(t *testing.T, app u26Fixture) {
	t.Helper()

	u23SeedWorld(t, u23Fixture{client: app.client})
	ctx := app.client.Context()
	now := time.Now().UTC()
	insert := func(table string, values db.Values) {
		t.Helper()
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}
	for _, id := range []int64{1, 2} {
		insert("standalone_dockers", db.Values{
			"id": id, "uuid": "u26-destination-" + u23ID(id), "name": "coolify-" + u23ID(id), "network": "coolify",
			"server_id": id, "created_at": now, "updated_at": now,
		})
		insert("applications", db.Values{
			"id": id, "uuid": "u26-application-" + u23ID(id), "name": "app-" + u23ID(id), "environment_id": id,
			"destination_id": id, "destination_type": models.StandaloneDockerMorphName, "build_pack": "railpack",
			"git_repository": "https://github.com/example/repo", "git_branch": "main", "git_commit_sha": "HEAD",
			"status": "running:healthy", "created_at": now, "updated_at": now,
		})
		insert("application_settings", db.Values{"id": id, "application_id": id})
		insert("services", db.Values{
			"id": id, "uuid": "u26-service-" + u23ID(id), "name": "svc-" + u23ID(id), "environment_id": id,
			"server_id": id, "destination_id": id, "destination_type": models.StandaloneDockerMorphName,
			"docker_compose_raw": "services:\n  web:\n    image: nginx:alpine\n", "created_at": now, "updated_at": now,
		})
	}
	// The server pages decrypt the key; the shared seed stores it in plain text.
	if _, err := db.Exec(ctx, "update private_keys set private_key = ?", crypt.NewEncrypted("not-a-real-key")); err != nil {
		t.Fatalf("encrypt the private keys: %v", err)
	}
	// Team 0 has the tag "backend" on its application, team 1 the tag "secret".
	insert("tags", db.Values{"id": 1, "uuid": "u26-tag-0001", "name": "backend", "team_id": 0, "created_at": now, "updated_at": now})
	insert("tags", db.Values{"id": 2, "uuid": "u26-tag-0002", "name": "secret", "team_id": 1, "created_at": now, "updated_at": now})
	insert("taggables", db.Values{"tag_id": 1, "taggable_type": models.ApplicationMorphName, "taggable_id": 1})
	insert("taggables", db.Values{"tag_id": 1, "taggable_type": models.ServiceMorphName, "taggable_id": 1})
	insert("taggables", db.Values{"tag_id": 2, "taggable_type": models.ApplicationMorphName, "taggable_id": 2})
}
