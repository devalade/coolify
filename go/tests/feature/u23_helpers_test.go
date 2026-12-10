package feature_test

import (
	"context"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/filedownload"
	"app/models"
	"app/tests/dbname"
)

// U-23: S3 storages, shared variables, and destinations. The tests drive the
// real handlers over the PHP schema, with the network seams faked.

const u23Password = "Password1!"

var u23Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"private_keys",
	"servers",
	"server_settings",
	"projects",
	"environments",
	"applications",
	"services",
	"service_applications",
	"service_databases",
	"standalone_postgresqls",
	"standalone_mysqls",
	"standalone_mariadbs",
	"standalone_mongodbs",
	"standalone_redis",
	"standalone_keydbs",
	"standalone_dragonflies",
	"standalone_clickhouses",
	"standalone_sqlites",
	"standalone_dockers",
	"swarm_dockers",
	"audit_events",
	"github_apps",
	"gitlab_apps",
	"gitea_apps",
	"s3_storages",
	"scheduled_database_backups",
	"scheduled_database_backup_s3_storage",
	"scheduled_database_backup_executions",
	"scheduled_volume_backups",
	"scheduled_volume_backup_s3_storage",
	"scheduled_volume_backup_executions",
	"database_backup_s3_replicas",
	"volume_backup_s3_replicas",
	"local_persistent_volumes",
	"local_file_volumes",
	"shared_environment_variables",
	"environment_variables",
	"additional_destinations",
	"application_previews",
	"tags",
	"resource_links",
}

// u23Fixture is an app with two teams: team 0 (owner Jane, member Alex) and
// team 1 (owner Casey), which must never see team 0's data.
type u23Fixture struct {
	client *laraveltest.Client
	owner  *models.User
	member *models.User
	other  *models.User
}

func u23App(t *testing.T) u23Fixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u23Database(t),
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
	}))
	u23Seed(t, client.Context())
	u23FakeResolver(t)

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(client.Context())
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u23Fixture{client: client, owner: load("jane@example.com"), member: load("alex@example.com"), other: load("casey@example.com")}
}

// u23FakeResolver answers the host lookups of the storage endpoint check, so no
// test sends a DNS query. The hosts that end in .private resolve to a private
// address and metadata.example.com to the link-local metadata address; any
// other host is public, and coolify-minio is a Docker network address.
func u23FakeResolver(t *testing.T) {
	t.Helper()

	previous := filedownload.U23Resolver
	filedownload.U23Resolver = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch {
		case strings.HasSuffix(host, ".private.example.com"):
			return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
		case host == "metadata.example.com":
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		case host == "coolify-minio":
			return []netip.Addr{netip.MustParseAddr("172.18.0.9")}, nil
		}

		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	t.Cleanup(func() { filedownload.U23Resolver = previous })
}

func u23Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the U-23 tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	name := dbname.Name("coolify_u23")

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
	for _, table := range u23Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u23Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashed, err := bcrypt.GenerateFromPassword([]byte(u23Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	insert := func(table string, values db.Values) {
		t.Helper()
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}
	insert("instance_settings", db.Values{"id": 0})
	insert("teams", db.Values{"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now})
	insert("teams", db.Values{"id": 1, "name": "Other Team", "personal_team": false, "created_at": now, "updated_at": now})
	for _, user := range []db.Values{
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "current_team_id": 0},
		{"id": 2, "name": "Alex Member", "email": "alex@example.com", "current_team_id": 0},
		{"id": 3, "name": "Casey Other", "email": "casey@example.com", "current_team_id": 1},
	} {
		user["password"] = string(hashed)
		user["email_verified_at"] = now
		user["created_at"] = now
		user["updated_at"] = now
		insert("users", user)
	}
	for _, membership := range []db.Values{
		{"team_id": 0, "user_id": 1, "role": "owner"},
		{"team_id": 0, "user_id": 2, "role": "member"},
		{"team_id": 1, "user_id": 3, "role": "owner"},
	} {
		membership["created_at"] = now
		membership["updated_at"] = now
		insert("team_user", membership)
	}
}

// u23SeedWorld adds a project, an environment, and a server to each team.
// Team 0 owns ids 1; team 1 owns ids 2.
func u23SeedWorld(t *testing.T, app u23Fixture) {
	t.Helper()

	ctx := app.client.Context()
	now := time.Now().UTC()
	insert := func(table string, values db.Values) {
		t.Helper()
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}
	for _, team := range []int64{0, 1} {
		id := team + 1
		insert("private_keys", db.Values{
			"id": id, "uuid": "u23-key-" + u23ID(id), "name": "key " + u23ID(id), "private_key": "not-a-real-key",
			"team_id": team, "created_at": now, "updated_at": now,
		})
		insert("servers", db.Values{
			"id": id, "uuid": "u23-server-" + u23ID(id), "name": "server-" + u23ID(id), "ip": "10.0.0." + u23ID(id),
			"team_id": team, "private_key_id": id,
		})
		insert("server_settings", db.Values{"id": id, "server_id": id, "is_reachable": true, "is_usable": true})
		insert("projects", db.Values{
			"id": id, "uuid": "u23-project-" + u23ID(id), "name": "Project " + u23ID(id), "team_id": team,
			"created_at": now, "updated_at": now,
		})
		insert("environments", db.Values{"id": id, "uuid": "u23-environment-" + u23ID(id), "name": "production", "project_id": id})
	}
}

func u23ID(id int64) string { return strconv.FormatInt(id, 10) }
