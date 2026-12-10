package feature_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"golang.org/x/crypto/bcrypt"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-06 gate for the Go side: the general screen of a
// standalone database, its per-engine fields, the save, and the policy. They
// check the behavior that the e2e/ui/databases.spec.ts journey observes in the
// browser.

const u06Password = "Password1!"

var u06Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
	"project_settings",
	"environments",
	"standalone_postgresqls",
	"standalone_mysqls",
	"standalone_mariadbs",
	"standalone_mongodbs",
	"standalone_redis",
	"standalone_keydbs",
	"standalone_dragonflies",
	"standalone_clickhouses",
	"standalone_sqlites",
	"environment_variables",
	"shared_environment_variables",
	"standalone_dockers",
	"swarm_dockers",
	"servers",
	"server_settings",
	"user_changelog_reads",
}

func TestU06TheDatabasePageShowsTheGeneralFields(t *testing.T) {
	client, user := u06Client(t)

	client.ActingAs(user).
		Get("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001").
		AssertOK().
		AssertInertia("Project/Database/Show").
		AssertProp("database.name", "App Database").
		AssertProp("database.typeLabel", "PostgreSQL").
		AssertProp("details.0.label", "Name").
		AssertProp("details.2.label", "Image").
		AssertProp("credentials.0.label", "Username").
		AssertProp("credentials.0.value", "appuser").
		AssertProp("credentials.2.label", "Initial database").
		AssertProp("initialization.0.label", "Initial database arguments").
		AssertProp("configuration.label", "Custom PostgreSQL configuration").
		AssertProp("hasInitScripts", true).
		AssertProp("canUpdate", true).
		AssertProp("canDeploy", true).
		AssertProp("access.hasAccess", true)
}

func TestU06ThePageSavesTheGeneralValues(t *testing.T) {
	client, user := u06Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001", url.Values{
			"name":                      {"Renamed Database"},
			"description":               {"Managed in the UI"},
			"image":                     {"postgres:17-alpine"},
			"postgres_user":             {"appuser"},
			"postgres_password":         {"Sup3rSecret!"},
			"postgres_db":               {"appdb"},
			"postgres_initdb_args":      {"--data-checksums"},
			"postgres_host_auth_method": {"scram-sha-256"},
			"postgres_conf":             {"max_connections = 200"},
			"public_port":               {"25432"},
			"public_port_timeout":       {"1800"},
			"ports_mappings":            {"3001 : 5432"},
			"custom_docker_run_options": {"--cap-add SYS_ADMIN"},
			"is_log_drain_enabled":      {"1"},
			"init_scripts":              {`[{"filename":"01_seed.sql","content":"CREATE DATABASE test;"}]`},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}
	if location := response.Header.Get("Location"); location != "/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001" {
		t.Fatalf("Location = %q, want the database page", location)
	}

	stored, err := model.Query[models.StandalonePostgresql]().
		WhereEq("uuid", "u06-postgres-0001").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the saved database: %v", err)
	}
	if stored.Name != "Renamed Database" || stored.PostgresUser != "appuser" || stored.PostgresDb != "appdb" {
		t.Fatalf("row = %q/%q/%q, want the saved identity", stored.Name, stored.PostgresUser, stored.PostgresDb)
	}
	if stored.PostgresPassword.Value != "Sup3rSecret!" {
		t.Fatalf("password = %q, want the saved password", stored.PostgresPassword.Value)
	}
	if stored.PublicPort == nil || *stored.PublicPort != 25432 {
		t.Fatalf("public port = %v, want 25432", stored.PublicPort)
	}
	if stored.PortsMappings == nil || *stored.PortsMappings != "3001:5432" {
		t.Fatalf("ports mappings = %v, want 3001:5432", stored.PortsMappings)
	}
	if stored.PostgresConf == nil || *stored.PostgresConf != "max_connections = 200" {
		t.Fatalf("configuration = %v, want the saved text", stored.PostgresConf)
	}
	if !stored.IsLogDrainEnabled {
		t.Fatal("the log drain is off, want on")
	}
	if stored.InitScripts == nil || len(stored.InitScripts.V) != 1 {
		t.Fatalf("init scripts = %v, want one script", stored.InitScripts)
	}
}

func TestU06AnInvalidSaveKeepsTheDatabase(t *testing.T) {
	client, user := u06Client(t)

	client.ActingAs(user).
		From("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001").
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001", url.Values{
			"name":              {""},
			"image":             {"postgres:18-alpine"},
			"postgres_password": {"secret"},
		}).
		AssertRedirectBackWithErrors("name")

	client.AssertDatabaseHas("standalone_postgresqls", db.Values{"uuid": "u06-postgres-0001", "name": "App Database"})
}

func TestU06TheMySQLPageShowsAndSavesItsOwnFields(t *testing.T) {
	client, user := u06Client(t)

	client.ActingAs(user).
		Get("/project/u06-project-0001/environment/u06-environment-0001/database/u06-mysql-0001").
		AssertOK().
		AssertInertia("Project/Database/Show").
		AssertProp("database.typeLabel", "MySQL").
		AssertProp("credentials.0.label", "Root password").
		AssertProp("credentials.1.label", "Normal user").
		AssertProp("configuration.label", "Custom MySQL configuration").
		AssertProp("hasInitScripts", false)

	client.ActingAs(user).
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-mysql-0001", url.Values{
			"name":                {"Renamed MySQL"},
			"image":               {"mysql:8"},
			"mysql_root_password": {"RootSecret1!"},
			"mysql_user":          {"appuser"},
			"mysql_password":      {"Secret1!"},
			"mysql_database":      {"appdb"},
			"mysql_conf":          {"max_connections = 200"},
		}).
		AssertRedirect("/project/u06-project-0001/environment/u06-environment-0001/database/u06-mysql-0001")

	stored, err := model.Query[models.StandaloneMysql]().WhereEq("uuid", "u06-mysql-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the saved MySQL database: %v", err)
	}
	if stored.Name != "Renamed MySQL" || stored.MysqlUser != "appuser" || stored.MysqlDatabase != "appdb" {
		t.Fatalf("row = %q/%q/%q, want the saved identity", stored.Name, stored.MysqlUser, stored.MysqlDatabase)
	}
	if stored.MysqlConf == nil || *stored.MysqlConf != "max_connections = 200" {
		t.Fatalf("configuration = %v, want the saved text", stored.MysqlConf)
	}
}

func TestU06TheSQLitePageHasNoAccessSection(t *testing.T) {
	client, user := u06Client(t)

	client.ActingAs(user).
		Get("/project/u06-project-0001/environment/u06-environment-0001/database/u06-sqlite-0001").
		AssertOK().
		AssertInertia("Project/Database/Show").
		AssertProp("database.typeLabel", "SQLite").
		AssertProp("access.hasAccess", false).
		AssertProp("credentials.0.label", "File names")
}

func TestU06AMemberCannotChangeTheDatabase(t *testing.T) {
	client, _ := u06Client(t)

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}

	client.ActingAs(&member).
		Get("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001").
		AssertOK().
		AssertProp("canUpdate", false).
		AssertProp("credentials.1.label", "Password").
		AssertProp("credentials.1.value", "")

	client.ActingAs(&member).
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001", url.Values{
			"name":              {"Member Database"},
			"image":             {"postgres:18-alpine"},
			"postgres_password": {"secret"},
		}).
		AssertForbidden()

	client.AssertDatabaseHas("standalone_postgresqls", db.Values{"uuid": "u06-postgres-0001", "name": "App Database"})
}

func TestU06ADatabaseOfAnotherTeamIsNotFound(t *testing.T) {
	client, _ := u06Client(t)

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}

	client.ActingAs(&member).
		Get("/project/u06-other-project-0001/environment/u06-other-environment-0001/database/u06-other-postgres-0001").
		AssertNotFound()
}

func u06Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u06Database(t),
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
	u06Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u06Database creates the U-06 database from the PHP schema and clears it.
func u06Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the database tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u06")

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
	for _, table := range u06Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if err := u03AddPrimaryKey(t, ctx, table); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u06Seed writes the root team, an owner and a member, a project with an
// environment, a database of several engines, and a second team with its own
// database.
func u06Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u06Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)

	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	for _, team := range []db.Values{
		{"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now},
		{"id": 1, "name": "Other Team", "personal_team": false, "created_at": now, "updated_at": now},
	} {
		if err := db.Table("teams").Insert(ctx, team); err != nil {
			t.Fatalf("seed team %v: %v", team["id"], err)
		}
	}

	for _, user := range []db.Values{
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "password": hashed, "current_team_id": 0},
		{"id": 2, "name": "Alex Member", "email": "alex@example.com", "password": hashed, "current_team_id": 0},
	} {
		user["email_verified_at"] = now
		user["created_at"] = now
		user["updated_at"] = now
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("seed user %v: %v", user["id"], err)
		}
	}
	for _, membership := range []db.Values{
		{"team_id": 0, "user_id": 1, "role": "owner", "created_at": now, "updated_at": now},
		{"team_id": 0, "user_id": 2, "role": "member", "created_at": now, "updated_at": now},
		{"team_id": 1, "user_id": 1, "role": "owner", "created_at": now, "updated_at": now},
	} {
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	for _, project := range []db.Values{
		{"id": 1, "uuid": "u06-project-0001", "name": "Alpha Project", "description": "The first project", "team_id": 0, "created_at": now, "updated_at": now},
		{"id": 2, "uuid": "u06-other-project-0001", "name": "Other Project", "description": "The other team project", "team_id": 1, "created_at": now, "updated_at": now},
	} {
		if err := db.Table("projects").Insert(ctx, project); err != nil {
			t.Fatalf("seed project %v: %v", project["id"], err)
		}
	}
	for _, settings := range []db.Values{
		{"id": 1, "project_id": 1},
		{"id": 2, "project_id": 2},
	} {
		if err := db.Table("project_settings").Insert(ctx, settings); err != nil {
			t.Fatalf("seed the project settings: %v", err)
		}
	}
	for _, environment := range []db.Values{
		{"id": 1, "uuid": "u06-environment-0001", "name": "production", "project_id": 1},
		{"id": 2, "uuid": "u06-other-environment-0001", "name": "production", "project_id": 2},
	} {
		if err := db.Table("environments").Insert(ctx, environment); err != nil {
			t.Fatalf("seed environment %v: %v", environment["id"], err)
		}
	}

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u06-server-0001", "name": "localhost", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u06-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}

	environmentID := int64(1)
	postgres := models.StandalonePostgresql{
		ID: 1, UUID: "u06-postgres-0001", Name: "App Database", EnvironmentID: &environmentID,
		DestinationID: 1, DestinationType: `App\Models\StandaloneDocker`, Status: "running:healthy",
		Image: "postgres:18-alpine", PostgresUser: "appuser", PostgresDb: "appdb",
		PostgresPassword: crypt.NewEncrypted("secret"),
	}
	if err := model.Create(ctx, &postgres); err != nil {
		t.Fatalf("seed the PostgreSQL database: %v", err)
	}
	mysql := models.StandaloneMysql{
		ID: 1, UUID: "u06-mysql-0001", Name: "App MySQL", EnvironmentID: &environmentID,
		DestinationID: 1, DestinationType: `App\Models\StandaloneDocker`, Status: "exited:unhealthy",
		Image: "mysql:8", MysqlUser: "mysql", MysqlDatabase: "mysql",
		MysqlRootPassword: crypt.NewEncrypted("root"), MysqlPassword: crypt.NewEncrypted("secret"),
	}
	if err := model.Create(ctx, &mysql); err != nil {
		t.Fatalf("seed the MySQL database: %v", err)
	}
	sqlite := models.StandaloneSqlite{
		ID: 1, UUID: "u06-sqlite-0001", Name: "App SQLite", EnvironmentID: &environmentID,
		DestinationID: 1, DestinationType: `App\Models\StandaloneDocker`, Status: "exited:unhealthy",
		Image: "ghcr.io/coollabsio/sqlite:3", SqliteDatabases: "app.sqlite",
	}
	if err := model.Create(ctx, &sqlite); err != nil {
		t.Fatalf("seed the SQLite database: %v", err)
	}
	otherEnvironmentID := int64(2)
	other := models.StandalonePostgresql{
		ID: 2, UUID: "u06-other-postgres-0001", Name: "Other Database", EnvironmentID: &otherEnvironmentID,
		DestinationID: 1, DestinationType: `App\Models\StandaloneDocker`, Status: "exited:unhealthy",
		Image: "postgres:18-alpine", PostgresPassword: crypt.NewEncrypted("secret"),
	}
	if err := model.Create(ctx, &other); err != nil {
		t.Fatalf("seed the other PostgreSQL database: %v", err)
	}

	u06ResetSequences(t, ctx)
}

// u06ResetSequences moves every identity past the explicit ids of the seed.
func u06ResetSequences(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, table := range u06Tables {
		if _, err := db.Select[int](ctx, fmt.Sprintf("select setval(pg_get_serial_sequence('public.%s', 'id'), greatest(coalesce((select max(id) from public.%s), 1), 1))", table, table)); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}
