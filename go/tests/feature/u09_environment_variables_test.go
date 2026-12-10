package feature_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-09 gate for the Go side: the shared environment
// variable page of an application, a service, and a database, its editor, the
// developer view, and the secret manager source. They check the behavior that
// e2e/ui/environment-variables.spec.ts observes in the browser.

var u09Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
	"project_settings",
	"environments",
	"applications",
	"application_settings",
	"services",
	"standalone_postgresqls",
	"servers",
	"server_settings",
	"standalone_dockers",
	"private_keys",
	"environment_variables",
	"integration_tokens",
	"secret_manager_links",
	"audit_events",
}

func TestU09ThePageListsTheVariablesOfAnApplication(t *testing.T) {
	client, user := u09Client(t)

	response := client.ActingAs(user).
		Get("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		AssertOK().
		AssertInertia("Project/Shared/EnvironmentVariables").
		AssertProp("screen.resource.name", "Shop").
		AssertProp("screen.canManage", true).
		AssertProp("screen.canSensitive", true).
		AssertProp("form.supportsPreview", true).
		AssertProp("screen.links.3.label", "Environment Variables").
		AssertProp("screen.links.12.label", "Deployment Logs").
		AssertProp("screen.links.14.label", "Rollback")
	response.AssertProp("variables.0.key", "SERVICE_FQDN_APP").AssertProp("variables.0.isMagic", true)

	client.ActingAs(user).
		Get("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables?view=dev").
		AssertOK().
		AssertInertia("Project/Shared/EnvironmentVariables")

	dev := u09DevView(t, client, "/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables?view=dev")
	if !strings.Contains(dev, "API_URL=https://api.example.com") {
		t.Fatalf("the developer view does not show API_URL: %q", dev)
	}
	if !strings.Contains(dev, "SERVICE_FQDN_APP=(Locked Secret") && !strings.Contains(dev, "SECRET_TOKEN=(Locked Secret") {
		t.Fatalf("a locked variable must not show its value: %q", dev)
	}

	searched := client.ActingAs(user).
		Get("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables?search=API&scope=production").
		AssertOK().
		AssertInertia("Project/Shared/EnvironmentVariables")
	searched.AssertProp("pagination.total", 1)
	searched.AssertProp("variables.0.key", "API_URL")

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	client.ActingAs(&member).
		Get("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		AssertOK().
		AssertInertia("Project/Shared/EnvironmentVariables").
		AssertProp("screen.canManage", false).
		AssertProp("variables.0.isValueHidden", true)
}

func TestU09AddVariableWritesTheRow(t *testing.T) {
	client, user := u09Client(t)

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/add", url.Values{
			"key":          {"NEW_KEY"},
			"value":        {"new-value"},
			"comment":      {"A new variable"},
			"is_multiline": {"0"},
			"is_literal":   {"1"},
			"is_runtime":   {"0"},
			"is_buildtime": {"1"},
		}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables")

	row, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", 1).
		WhereEq("is_preview", false).
		WhereEq("key", "NEW_KEY").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the new variable: %v", err)
	}
	if row.PlainValue() != "new-value" || row.Comment == nil || *row.Comment != "A new variable" {
		t.Fatalf("value / comment = %q / %v, want the posted ones", row.PlainValue(), row.Comment)
	}
	if !row.IsLiteral || row.IsRuntime || !row.IsBuildtime {
		t.Fatalf("flags = literal %v runtime %v buildtime %v, want true / false / true", row.IsLiteral, row.IsRuntime, row.IsBuildtime)
	}

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/add", url.Values{
			"key":   {"NEW_KEY"},
			"value": {"other"},
		}).
		AssertInvalidMessage("key", "already exists")
}

func TestU09UpdateVariableSavesAndRefusesAnEmptyRequiredValue(t *testing.T) {
	client, user := u09Client(t)

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/update", url.Values{
			"id":           {u09VariableIDString(t, client, "API_URL")},
			"key":          {"API_URL"},
			"value":        {"https://api2.example.com"},
			"comment":      {"Updated"},
			"is_multiline": {"0"},
			"is_literal":   {"1"},
			"is_runtime":   {"1"},
			"is_buildtime": {"0"},
			"is_required":  {"1"},
		}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables")

	variable, err := model.Find[models.EnvironmentVariable](client.Context(), u09VariableID(t, client, "API_URL"))
	if err != nil {
		t.Fatalf("load the variable: %v", err)
	}
	if variable.PlainValue() != "https://api2.example.com" || variable.Comment == nil || *variable.Comment != "Updated" {
		t.Fatalf("value / comment = %q / %v, want the edited ones", variable.PlainValue(), variable.Comment)
	}
	if !variable.IsLiteral || variable.IsBuildtime || !variable.IsRequired {
		t.Fatalf("flags = literal %v buildtime %v required %v, want true / false / true", variable.IsLiteral, variable.IsBuildtime, variable.IsRequired)
	}

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/update", url.Values{
			"id":           {u09VariableIDString(t, client, "API_URL")},
			"key":          {"API_URL"},
			"value":        {""},
			"is_multiline": {"0"},
			"is_literal":   {"0"},
			"is_runtime":   {"1"},
			"is_buildtime": {"1"},
			"is_required":  {"1"},
		}).
		AssertInvalidMessage("value", "cannot be empty")
}

func TestU09DeleteVariableRefusesAComposeVariable(t *testing.T) {
	client, user := u09Client(t)

	unusedID := u09VariableID(t, client, "UNUSED_KEY")
	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/delete", url.Values{
			"id":      {strconv.FormatInt(unusedID, 10)},
			"confirm": {"UNUSED_KEY"},
		}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables")
	if _, err := model.Find[models.EnvironmentVariable](client.Context(), unusedID); err == nil {
		t.Fatal("the unused variable must be deleted")
	}

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/service/u09-service-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/service/u09-service-0001/environment-variables/delete", url.Values{
			"id":      {u09VariableIDString(t, client, "DB_PASSWORD")},
			"confirm": {"DB_PASSWORD"},
		}).
		AssertInvalidMessage("confirm", "Docker Compose")
}

func TestU09BulkSaveReplacesTheDeveloperView(t *testing.T) {
	client, user := u09Client(t)

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/bulk", url.Values{
			"variables": {"# coolify: literal buildtime=false\nAPI_URL=https://bulk.example.com\nBULK_KEY=bulk-value\nSERVICE_FQDN_APP=shop.example.com"},
		}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables")

	ctx := client.Context()
	if _, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_id", 1).
		WhereEq("is_preview", false).
		WhereEq("key", "LOCKED_KEY").
		First(ctx); err == nil {
		t.Fatal("a variable left out of the developer view must be deleted")
	}
	if _, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", 1).
		WhereEq("is_preview", false).
		WhereEq("key", "SERVICE_FQDN_APP").
		First(ctx); err != nil {
		t.Fatalf("a generated variable must survive the bulk save: %v", err)
	}

	bulk, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_id", 1).
		WhereEq("is_preview", false).
		WhereEq("key", "BULK_KEY").
		First(ctx)
	if err != nil {
		t.Fatalf("load the bulk variable: %v", err)
	}
	if bulk.PlainValue() != "bulk-value" {
		t.Fatalf("bulk value = %q, want bulk-value", bulk.PlainValue())
	}
	api, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_id", 1).
		WhereEq("is_preview", false).
		WhereEq("key", "API_URL").
		First(ctx)
	if err != nil {
		t.Fatalf("load API_URL: %v", err)
	}
	if api.PlainValue() != "https://bulk.example.com" || !api.IsLiteral || api.IsBuildtime {
		t.Fatalf("API_URL = %q literal %v buildtime %v, want the bulk value and flags", api.PlainValue(), api.IsLiteral, api.IsBuildtime)
	}

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/bulk", url.Values{
			"variables": {"# coolify: nope\nBROKEN=1"},
		}).
		AssertInvalidMessage("variables", "unknown flag")
}

func TestU09LockHidesTheValue(t *testing.T) {
	client, user := u09Client(t)

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/lock", url.Values{
			"id": {u09VariableIDString(t, client, "SECRET_TOKEN")},
		}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables")

	dev := u09DevView(t, client, "/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables?view=dev")
	if strings.Contains(dev, "SECRET_TOKEN=locked-value") {
		t.Fatal("a locked variable must hide its value after the lock")
	}
	if !strings.Contains(dev, "SECRET_TOKEN=(Locked Secret") {
		t.Fatalf("the developer view must show the locked placeholder: %q", dev)
	}
}

func TestU09TheServicePageShowsHardcodedComposeVariables(t *testing.T) {
	client, user := u09Client(t)

	client.ActingAs(user).
		Get("/project/u09-project-0001/environment/u09-environment-0001/service/u09-service-0001/environment-variables").
		AssertOK().
		AssertInertia("Project/Shared/EnvironmentVariables").
		AssertProp("screen.type", "service").
		AssertProp("hardcoded.0.key", "APP_ENV").
		AssertProp("hardcoded.0.value", "production").
		AssertProp("form.showsHardcoded", true)
}

func TestU09TheDatabasePageUsesTheSharedScreen(t *testing.T) {
	client, user := u09Client(t)

	client.ActingAs(user).
		Get("/project/u09-project-0001/environment/u09-environment-0001/database/u09-database-0001/environment-variables").
		AssertOK().
		AssertInertia("Project/Shared/EnvironmentVariables").
		AssertProp("screen.type", "standalone-postgresql").
		AssertProp("screen.resource.name", "Orders").
		AssertProp("form.showsHardcoded", false).
		AssertProp("screen.links.1.label", "Backups").
		AssertProp("screen.links.2.label", "Persistent Storage").
		AssertProp("screen.links.3.label", "Environment Variables")
}

func TestU09TheSettingsSaveTheApplicationAndServiceColumns(t *testing.T) {
	client, user := u09Client(t)

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/settings", url.Values{
			"is_env_sorting_enabled":            {"1"},
			"use_build_secrets":                 {"1"},
			"include_coolify_default_variables": {"0"},
			"redact_all_env_values_in_logs":     {"0"},
		}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables")

	settings, err := model.Query[models.ApplicationSetting]().WhereEq("application_id", 1).First(client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if !settings.IsEnvSortingEnabled || !settings.UseBuildSecrets || settings.IncludeCoolifyDefaultVariables || settings.RedactAllEnvValuesInLogs {
		t.Fatalf("settings = %+v, want sorting and secrets on and the defaults off", settings)
	}

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/service/u09-service-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/service/u09-service-0001/environment-variables/settings", url.Values{
			"include_coolify_default_variables": {"0"},
			"redact_all_env_values_in_logs":     {"0"},
		}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/service/u09-service-0001/environment-variables")

	service, err := model.Query[models.Service]().WhereEq("uuid", "u09-service-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the service: %v", err)
	}
	if service.IncludeCoolifyDefaultVariables || service.RedactAllEnvValuesInLogs {
		t.Fatalf("service = %+v, want both settings off", service)
	}
}

func TestU09SecretManagerLinksAndRemovesTheSource(t *testing.T) {
	client, user := u09Client(t)

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/secret-manager", url.Values{
			"integration_token_uuid": {"u09-token-0001"},
		}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables")

	link, err := model.Query[models.SecretManagerLink]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", 1).
		First(client.Context())
	if err != nil {
		t.Fatalf("load the link: %v", err)
	}
	if link.IntegrationTokenID != 1 {
		t.Fatalf("token = %d, want 1", link.IntegrationTokenID)
	}

	client.ActingAs(user).
		Get("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		AssertOK().
		AssertProp("secretManager.link.providerName", "Doppler").
		AssertProp("secretManager.link.tokenName", "Secrets").
		AssertProp("secretManager.tokens.0.name", "Secrets")

	client.ActingAs(user).
		From("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables").
		Post("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables/secret-manager/remove", url.Values{}).
		AssertRedirect("/project/u09-project-0001/environment/u09-environment-0001/application/u09-application-0001/environment-variables")

	if _, err := model.Query[models.SecretManagerLink]().WhereEq("resourceable_id", 1).First(client.Context()); err == nil {
		t.Fatal("the source must be removed")
	}
}

func TestU09AnotherTeamCannotOpenThePage(t *testing.T) {
	client, _ := u09Client(t)

	owner, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	client.ActingAs(&owner).
		Get("/project/u09-other-project-0001/environment/u09-other-environment-0001/application/u09-other-application-0001/environment-variables").
		AssertNotFound()
}

func u09VariableIDString(t *testing.T, client *laraveltest.Client, key string) string {
	t.Helper()

	return strconv.FormatInt(u09VariableID(t, client, key), 10)
}

// u09VariableID reads the id of a seeded variable of the application or the
// service by its key.
func u09VariableID(t *testing.T, client *laraveltest.Client, key string) int64 {
	t.Helper()

	variable, err := model.Query[models.EnvironmentVariable]().
		WhereEq("key", key).
		WhereEq("is_preview", false).
		OrderBy("id").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the id of the variable %q: %v", key, err)
	}

	return variable.ID
}

// u09DevView reads the developer view text of the page.
func u09DevView(t *testing.T, client *laraveltest.Client, path string) string {
	t.Helper()

	response := client.ActingAs(u09User(t, client)).Get(path).AssertOK()

	return response.Prop[string]("form.variables")
}

func u09User(t *testing.T, client *laraveltest.Client) *models.User {
	t.Helper()

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return &user
}

func u09Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u09Database(t),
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
	u09Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u09Database creates the U-09 database from the PHP schema and clears it.
func u09Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the environment variable tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u09")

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
	for _, table := range u09Tables {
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

// u09Seed writes the root team with an owner and a member, a project with an
// application, a service, a PostgreSQL database, a second team, and a Doppler
// token.
func u09Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte("Password1!"), 4)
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
	} {
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	for _, project := range []db.Values{
		{"id": 1, "uuid": "u09-project-0001", "name": "Store", "team_id": 0, "created_at": now, "updated_at": now},
		{"id": 2, "uuid": "u09-other-project-0001", "name": "Other Store", "team_id": 1, "created_at": now, "updated_at": now},
	} {
		if err := db.Table("projects").Insert(ctx, project); err != nil {
			t.Fatalf("seed project %v: %v", project["id"], err)
		}
	}
	if err := db.Table("project_settings").Insert(ctx, db.Values{"id": 1, "project_id": 1}); err != nil {
		t.Fatalf("seed the project settings: %v", err)
	}
	for _, environment := range []db.Values{
		{"id": 1, "uuid": "u09-environment-0001", "name": "production", "project_id": 1},
		{"id": 2, "uuid": "u09-other-environment-0001", "name": "production", "project_id": 2},
	} {
		if err := db.Table("environments").Insert(ctx, environment); err != nil {
			t.Fatalf("seed the environment: %v", err)
		}
	}

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u09-server-0001", "name": "localhost", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u09-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}

	key := models.PrivateKey{ID: 1, TeamID: 0, Name: "Deploy key"}
	encrypted := crypt.NewEncrypted(u09PrivateKeyPEM(t))
	key.PrivateKey = &encrypted
	if err := model.Create(ctx, &key); err != nil {
		t.Fatalf("seed the private key: %v", err)
	}

	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u09-application-0001", "name": "Shop", "git_repository": "coollabsio/shop",
		"git_branch": "main", "git_commit_sha": "HEAD", "build_pack": "railpack",
		"environment_id": 1, "destination_id": 1, "destination_type": models.StandaloneDockerMorphName,
		"status": "running", "fqdn": "http://shop.example.com", "private_key_id": 1,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{
		"id": 1, "application_id": 1, "is_env_sorting_enabled": false, "use_build_secrets": false,
	}); err != nil {
		t.Fatalf("seed the application settings: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 2, "uuid": "u09-other-application-0001", "name": "Other Shop", "git_repository": "other/shop",
		"git_branch": "main", "build_pack": "railpack", "environment_id": 2, "destination_id": 1,
		"destination_type": models.StandaloneDockerMorphName,
	}); err != nil {
		t.Fatalf("seed the other application: %v", err)
	}

	compose := "services:\n  app:\n    image: nginx:alpine\n    environment:\n      - APP_ENV=production\n      - DB_PASSWORD=${DB_PASSWORD}\n"
	if err := db.Table("services").Insert(ctx, db.Values{
		"id": 1, "uuid": "u09-service-0001", "name": "Stack", "environment_id": 1,
		"docker_compose_raw": compose, "compose_parsing_version": "5",
	}); err != nil {
		t.Fatalf("seed the service: %v", err)
	}

	if err := db.Table("standalone_postgresqls").Insert(ctx, db.Values{
		"id": 1, "uuid": "u09-database-0001", "name": "Orders", "environment_id": 1,
		"postgres_password": crypt.NewEncrypted("password"), "destination_type": models.StandaloneDockerMorphName,
		"destination_id": 1, "status": "running",
	}); err != nil {
		t.Fatalf("seed the database: %v", err)
	}

	token := models.IntegrationToken{
		ID:           1,
		UUID:         "u09-token-0001",
		TeamID:       0,
		Provider:     models.IntegrationProviderDoppler,
		Name:         "Secrets",
		Capabilities: db.NewJSON([]string{"secrets"}),
	}
	tokenValue := crypt.NewEncrypted("dp.st.test")
	token.Token = tokenValue
	if err := model.Create(ctx, &token); err != nil {
		t.Fatalf("seed the Doppler token: %v", err)
	}

	u09Variable(t, ctx, models.EnvironmentVariable{Key: "API_URL"})
	u09Variable(t, ctx, models.EnvironmentVariable{Key: "UNUSED_KEY"})
	u09Variable(t, ctx, models.EnvironmentVariable{Key: "SECRET_TOKEN", IsShownOnce: true})
	u09ServiceVariable(t, ctx, models.EnvironmentVariable{Key: "DB_PASSWORD"})
	u09Variable(t, ctx, models.EnvironmentVariable{Key: "SERVICE_FQDN_APP"})
	u09Variable(t, ctx, models.EnvironmentVariable{Key: "LOCKED_KEY", IsShownOnce: true})

	u09ResetSequences(t, ctx)
}

func u09Variable(t *testing.T, ctx context.Context, variable models.EnvironmentVariable) {
	t.Helper()

	value := crypt.NewEncrypted("https://api.example.com")
	if variable.Key == "SECRET_TOKEN" || variable.Key == "LOCKED_KEY" {
		value = crypt.NewEncrypted("locked-value")
	}
	if variable.Key == "SERVICE_FQDN_APP" {
		value = crypt.NewEncrypted("shop.example.com")
	}
	if variable.Key == "UNUSED_KEY" {
		value = crypt.NewEncrypted("unused")
	}
	morph := models.ApplicationMorphName
	resourceID := int64(1)
	variable.Value = &value
	variable.ResourceableType = &morph
	variable.ResourceableID = &resourceID
	variable.IsRuntime = true
	variable.IsBuildtime = true
	if err := model.Create(ctx, &variable); err != nil {
		t.Fatalf("seed the variable %q: %v", variable.Key, err)
	}
}

func u09ServiceVariable(t *testing.T, ctx context.Context, variable models.EnvironmentVariable) {
	t.Helper()

	value := crypt.NewEncrypted("database-password")
	morph := models.ServiceMorphName
	resourceID := int64(1)
	variable.Value = &value
	variable.ResourceableType = &morph
	variable.ResourceableID = &resourceID
	variable.IsRuntime = true
	variable.IsBuildtime = true

	if err := model.Create(ctx, &variable); err != nil {
		t.Fatalf("seed the service variable %q: %v", variable.Key, err)
	}
}

func u09ResetSequences(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, table := range u09Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}

func u09PrivateKeyPEM(t *testing.T) string {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate a key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatalf("encode the key: %v", err)
	}

	return string(pem.EncodeToMemory(block))
}
