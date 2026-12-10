package feature_test

import (
	"context"
	"net/url"
	"os"
	"strings"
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

// These tests are the U-03 gate for the Go side: the project list, a project
// and its environments, the settings of both, the resources of an
// environment, and the new-resource wizard. They check the behavior that the
// e2e/ui/projects.spec.ts journey observes in the browser.

const u03Password = "Password1!"

var u03Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
	"project_settings",
	"environments",
	"applications",
	"application_settings",
	"application_deployment_queues",
	"services",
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
	"servers",
	"server_settings",
	"shared_environment_variables",
	"user_changelog_reads",
	"email_notification_settings",
	"discord_notification_settings",
	"slack_notification_settings",
	"telegram_notification_settings",
	"pushover_notification_settings",
	"webhook_notification_settings",
}

func TestU03TheProjectListShowsCountsAndLinks(t *testing.T) {
	client, user := u03Client(t)

	client.ActingAs(user).
		Get("/projects").
		AssertOK().
		AssertInertia("Project/Index").
		AssertProp("canCreate", true).
		AssertProp("projects.0.name", "Alpha Project").
		AssertProp("projects.0.environmentCount", 1).
		AssertProp("projects.0.resourceCount", 3).
		AssertProp("projects.0.settingsHref", "/project/u03-project-0001/edit").
		AssertProp("projects.0.addResourceHref", "/project/u03-project-0001/environment/u03-environment-0001/new")
}

func TestU03AProjectIsCreatedWithItsProductionEnvironment(t *testing.T) {
	client, user := u03Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/projects", url.Values{"name": {"Beta Project"}, "description": {"Made in the UI"}})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}

	project, err := model.Query[models.Project]().WhereEq("name", "Beta Project").First(client.Context())
	if err != nil {
		t.Fatalf("load the created project: %v", err)
	}
	environment, err := model.Query[models.Environment]().WhereEq("project_id", project.ID).First(client.Context())
	if err != nil {
		t.Fatalf("load the production environment: %v", err)
	}
	if environment.Name != "production" {
		t.Fatalf("environment = %q, want production", environment.Name)
	}
	if location := response.Header.Get("Location"); location != "/project/"+project.UUID+"/environment/"+environment.UUID {
		t.Fatalf("Location = %q, want /project/%s/environment/%s", location, project.UUID, environment.UUID)
	}
	client.AssertDatabaseHas("project_settings", db.Values{"project_id": project.ID})
}

func TestU03AProjectPageListsItsEnvironments(t *testing.T) {
	client, user := u03Client(t)

	client.ActingAs(user).
		Get("/project/u03-project-0001").
		AssertOK().
		AssertInertia("Project/Show").
		AssertProp("project.name", "Alpha Project").
		AssertProp("canUpdate", true).
		AssertProp("environments.0.name", "production").
		AssertProp("environments.0.resourceCount", 3).
		AssertProp("environments.0.href", "/project/u03-project-0001/environment/u03-environment-0001")
}

func TestU03AnEnvironmentIsCreatedAndDuplicatesAreRefused(t *testing.T) {
	client, user := u03Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u03-project-0001/environments", url.Values{"name": {"staging"}})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}
	environment, err := model.Query[models.Environment]().
		WhereEq("project_id", 1).
		WhereEq("name", "staging").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the created environment: %v", err)
	}
	if location := response.Header.Get("Location"); location != "/project/u03-project-0001/environment/"+environment.UUID {
		t.Fatalf("Location = %q, want the new environment", location)
	}

	client.ActingAs(user).
		From("/project/u03-project-0001").
		Post("/project/u03-project-0001/environments", url.Values{"name": {"staging"}}).
		AssertRedirectBackWithErrors("name")
}

func TestU03TheProjectSettingsRenameAndDeleteTheProject(t *testing.T) {
	client, user := u03Client(t)

	client.ActingAs(user).
		Post("/project/u03-empty-project-0001/edit", url.Values{"name": {"Renamed Project"}, "description": {""}}).
		AssertRedirect("/project/u03-empty-project-0001/edit").
		AssertInertia("Project/Edit").
		AssertProp("project.name", "Renamed Project")

	client.AssertDatabaseHas("projects", db.Values{"uuid": "u03-empty-project-0001", "name": "Renamed Project"})

	client.ActingAs(user).
		Post("/project/u03-empty-project-0001/delete", nil).
		AssertRedirect("/projects").
		AssertInertia("Project/Index")
	client.AssertDatabaseMissing("projects", db.Values{"uuid": "u03-empty-project-0001"})
}

func TestU03AProjectWithResourcesIsNotDeleted(t *testing.T) {
	client, user := u03Client(t)

	client.ActingAs(user).
		From("/project/u03-project-0001/edit").
		Post("/project/u03-project-0001/delete", nil).
		AssertRedirect("/project/u03-project-0001/edit")

	client.AssertDatabaseHas("projects", db.Values{"uuid": "u03-project-0001"})
}

func TestU03TheEnvironmentSettingsRenameAndDeleteTheEnvironment(t *testing.T) {
	client, user := u03Client(t)

	client.ActingAs(user).
		Post("/project/u03-empty-project-0001/environment/u03-empty-environment-0001/edit", url.Values{"name": {"preview"}}).
		AssertRedirect("/project/u03-empty-project-0001/environment/u03-empty-environment-0001/edit").
		AssertInertia("Project/EnvironmentEdit").
		AssertProp("environment.name", "preview")

	client.ActingAs(user).
		Post("/project/u03-empty-project-0001/environment/u03-empty-environment-0001/delete", nil).
		AssertRedirect("/project/u03-empty-project-0001")
	client.AssertDatabaseMissing("environments", db.Values{"uuid": "u03-empty-environment-0001"})
}

func TestU03TheEnvironmentPageListsTheResources(t *testing.T) {
	client, user := u03Client(t)

	client.ActingAs(user).
		Get("/project/u03-project-0001/environment/u03-environment-0001").
		AssertOK().
		AssertInertia("Project/Resources").
		AssertProp("project.name", "Alpha Project").
		AssertProp("environment.name", "production").
		AssertProp("canCreate", true).
		AssertProp("resources.0.name", "Preview App").
		AssertProp("resources.0.typeLabel", "Application").
		AssertProp("resources.0.server", "localhost")
}

func TestU03TheWizardListsTypesAndAsksForAServer(t *testing.T) {
	client, user := u03Client(t)

	client.ActingAs(user).
		Get("/project/u03-project-0001/environment/u03-environment-0001/new").
		AssertOK().
		AssertInertia("Project/New").
		AssertProp("step", "type").
		AssertProp("applications.2.name", "Docker Image").
		AssertProp("databases.0.name", "PostgreSQL")

	client.ActingAs(user).
		Get("/project/u03-project-0001/environment/u03-environment-0001/new?type=docker-image").
		AssertOK().
		AssertInertia("Project/New").
		AssertProp("step", "servers").
		AssertProp("servers.0.name", "localhost")
}

func TestU03TheWizardCreatesADockerImageApplication(t *testing.T) {
	client, user := u03Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u03-project-0001/environment/u03-environment-0001/new/store", url.Values{
			"type":         {"docker-image"},
			"server_id":    {"1"},
			"destination":  {"u03-destination-0001"},
			"image_name":   {"nginx"},
			"image_tag":    {"1.27"},
			"image_sha256": {""},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}
	// U-04 changed the redirect: the wizard now opens the application page it
	// created, as the PHP components redirect to the application configuration.
	if location := response.Header.Get("Location"); !strings.HasPrefix(location, "/project/u03-project-0001/environment/u03-environment-0001/application/") {
		t.Fatalf("Location = %q, want the new application page", location)
	}

	application, err := model.Query[models.Application]().
		WhereEq("build_pack", "dockerimage").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the created application: %v", err)
	}
	if application.DockerRegistryImageName == nil || *application.DockerRegistryImageName != "nginx" {
		t.Fatalf("image name = %v, want nginx", application.DockerRegistryImageName)
	}
	if application.DockerRegistryImageTag == nil || *application.DockerRegistryImageTag != "1.27" {
		t.Fatalf("image tag = %v, want 1.27", application.DockerRegistryImageTag)
	}
	if application.FQDN == nil || *application.FQDN == "" {
		t.Fatal("the application has no generated domain")
	}
	client.AssertDatabaseHas("application_settings", db.Values{"application_id": application.ID})
}

func TestU03TheWizardCreatesAPostgresqlDatabase(t *testing.T) {
	client, user := u03Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u03-project-0001/environment/u03-environment-0001/new/store", url.Values{
			"type":        {"postgresql"},
			"server_id":   {"1"},
			"destination": {"u03-destination-0001"},
			"name":        {"Wizard Database"},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}

	database, err := model.Query[models.StandalonePostgresql]().WhereEq("name", "Wizard Database").First(client.Context())
	if err != nil {
		t.Fatalf("load the created database: %v", err)
	}
	if database.EnvironmentID == nil || *database.EnvironmentID != 1 {
		t.Fatalf("environment = %v, want 1", database.EnvironmentID)
	}
	if database.DestinationID != 1 {
		t.Fatalf("destination = %d, want 1", database.DestinationID)
	}
	if database.PostgresPassword.Value == "" {
		t.Fatal("the database has no generated password")
	}
}

func TestU03AMemberCannotCreateOrDeleteAProject(t *testing.T) {
	client, _ := u03Client(t)

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}

	client.ActingAs(&member).
		Post("/projects", url.Values{"name": {"Member Project"}}).
		AssertForbidden()
	client.ActingAs(&member).
		Post("/project/u03-project-0001/delete", nil).
		AssertForbidden()
}

func TestU03AProjectOfAnotherTeamIsNotFound(t *testing.T) {
	client, user := u03Client(t)

	client.ActingAs(user).
		Get("/project/u03-other-project-0001").
		AssertNotFound()
}

func u03Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u03Database(t),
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
	u03Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u03Database creates the U-03 database from the PHP schema and clears it.
func u03Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the project tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u03")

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
	for _, table := range u03Tables {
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

// u03AddPrimaryKey gives a table the primary key that the PHP dump adds in a
// separate ALTER statement, which u006CreateTable does not copy. Without it a
// database update by id would change every row of the table.
func u03AddPrimaryKey(t *testing.T, ctx context.Context, table string) error {
	t.Helper()

	hasID, err := db.Select[int](ctx,
		"select 1 from information_schema.columns where table_schema = 'public' and table_name = ? and column_name = 'id'", table)
	if err != nil {
		return err
	}
	if len(hasID) == 0 {
		return nil
	}
	hasKey, err := db.Select[int](ctx,
		"select 1 from pg_constraint where conrelid = ?::regclass and contype = 'p'", "public."+table)
	if err != nil {
		return err
	}
	if len(hasKey) > 0 {
		return nil
	}
	if _, err := db.Exec(ctx, "alter table public."+table+" add primary key (id)"); err != nil {
		return err
	}

	return nil
}

// u03Seed writes the root team and an owner and a member, one project with an
// environment and one resource of each kind, a second team with a project, and
// the localhost server with its destination.
func u03Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u03Password), 4)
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

	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "u03-project-0001", "name": "Alpha Project", "description": "The first project",
		"team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("project_settings").Insert(ctx, db.Values{"id": 1, "project_id": 1}); err != nil {
		t.Fatalf("seed the project settings: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 2, "uuid": "u03-other-project-0001", "name": "Other Project",
		"team_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the other project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u03-environment-0001", "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 3, "uuid": "u03-empty-project-0001", "name": "Empty Project",
		"team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the empty project: %v", err)
	}
	if err := db.Table("project_settings").Insert(ctx, db.Values{"id": 3, "project_id": 3}); err != nil {
		t.Fatalf("seed the empty project settings: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 3, "uuid": "u03-empty-environment-0001", "name": "production", "project_id": 3,
	}); err != nil {
		t.Fatalf("seed the empty environment: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u03-server-0001", "name": "localhost", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u03-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}

	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u03-application-0001", "name": "Preview App", "git_repository": "https://example.com/app.git",
		"git_branch": "main", "build_pack": "dockerfile", "environment_id": 1, "destination_id": 1,
		"destination_type": `App\Models\StandaloneDocker`, "status": "running", "fqdn": "http://app.example.com",
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{"id": 1, "application_id": 1}); err != nil {
		t.Fatalf("seed the application settings: %v", err)
	}
	if err := db.Table("services").Insert(ctx, db.Values{
		"id": 1, "uuid": "u03-service-0001", "name": "Preview Service", "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"docker_compose_raw": "services:\n  app:\n    image: nginx\n",
	}); err != nil {
		t.Fatalf("seed the service: %v", err)
	}
	environmentID := int64(1)
	database := models.StandalonePostgresql{
		ID: 1, UUID: "u03-postgres-0001", Name: "Preview Database", EnvironmentID: &environmentID,
		DestinationID: 1, DestinationType: `App\Models\StandaloneDocker`, Status: "running",
		PostgresPassword: crypt.NewEncrypted("secret"),
	}
	if err := model.Create(ctx, &database); err != nil {
		t.Fatalf("seed the PostgreSQL database: %v", err)
	}

	u03ResetSequences(t, ctx)
}

// u03ResetSequences moves every identity past the explicit ids of the seed, so
// the next row of a handler gets a free id.
func u03ResetSequences(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, table := range u03Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}

// Server 0 is the localhost server Coolify seeds; choosing it must not send the
// user back to the server step.
func TestU03TheWizardAcceptsServerZero(t *testing.T) {
	client, user := u03Client(t)
	ctx := client.Context()
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 0, "uuid": "u03-server-0000", "name": "coolify-host", "ip": "host.docker.internal", "team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed server 0: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 0, "server_id": 0, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the settings of server 0: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 0, "uuid": "u03-destination-0000", "name": "coolify", "network": "coolify", "server_id": 0,
	}); err != nil {
		t.Fatalf("seed the destination of server 0: %v", err)
	}

	response := client.ActingAs(user).
		WithoutRedirects().
		Get("/project/u03-project-0001/environment/u03-environment-0001/new?type=docker-image&server_id=0")
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect to the form step: %s", response.Status, response.Body)
	}
	location := response.Header.Get("Location")
	if !strings.Contains(location, "server_id=0") || !strings.Contains(location, "destination=u03-destination-0000") {
		t.Fatalf("Location = %q, want server 0 and its destination", location)
	}
}
