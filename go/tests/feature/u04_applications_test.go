package feature_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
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
	"golang.org/x/crypto/ssh"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-04 gate for the Go side: the application configuration
// page, its source page, the advanced page, and the private Git types of the
// new-resource wizard. They check the behavior that e2e/ui/application.spec.ts
// observes in the browser.

const u04Password = "Password1!"

var u04Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
	"project_settings",
	"environments",
	"applications",
	"application_settings",
	"private_keys",
	"github_apps",
	"gitlab_apps",
	"gitea_apps",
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

func TestU04TheConfigurationPageShowsTheApplication(t *testing.T) {
	client, user := u04Client(t)

	client.ActingAs(user).
		Get("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001").
		AssertOK().
		AssertInertia("Project/Application/General").
		AssertProp("screen.application.name", "Shop").
		AssertProp("screen.application.status", "running").
		AssertProp("screen.application.server", "localhost").
		AssertProp("screen.canUpdate", true).
		AssertProp("form.name", "Shop").
		AssertProp("form.buildPack", "railpack").
		AssertProp("form.baseDirectory", "/").
		AssertProp("options.canSetBuildCommands", true)
}

func TestU04TheConfigurationPageSavesTheDetailsAndTheBuildPack(t *testing.T) {
	client, user := u04Client(t)

	client.ActingAs(user).
		Post("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001", url.Values{
			"name":              {"Shop renamed"},
			"description":       {"Sells things"},
			"build_pack":        {"static"},
			"static_image":      {"nginx:alpine"},
			"site_type":         {"dynamic"},
			"base_directory":    {"/"},
			"ports_exposes":     {""},
			"install_command":   {"npm ci"},
			"docker_image_name": {""},
		}).
		AssertRedirect("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001")

	application, err := model.Query[models.Application]().WhereEq("uuid", "u04-application-0001").With("settings").First(client.Context())
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.Name != "Shop renamed" || application.BuildPack != models.BuildPackStatic {
		t.Fatalf("application = %q / %q, want the renamed static one", application.Name, application.BuildPack)
	}
	if application.PortsExposes == nil || *application.PortsExposes != "80" {
		t.Fatalf("ports exposes = %v, want 80 for a static application", application.PortsExposes)
	}
	if application.Settings == nil || !application.Settings.IsStatic || application.Settings.IsSpa {
		t.Fatalf("settings = %+v, want a static site", application.Settings)
	}
	if application.Description == nil || *application.Description != "Sells things" {
		t.Fatalf("description = %v, want the posted one", application.Description)
	}
}

func TestU04TheConfigurationPageRefusesAnotherTeamAndReadOnlyMembers(t *testing.T) {
	client, _ := u04Client(t)

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	client.ActingAs(&member).
		Post("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001", url.Values{
			"name":           {"Member rename"},
			"build_pack":     {"railpack"},
			"site_type":      {"dynamic"},
			"base_directory": {"/"},
		}).
		AssertForbidden()

	owner, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}
	client.ActingAs(&owner).
		Get("/project/u04-other-project-0001/environment/u04-other-environment-0001/application/u04-other-application-0001").
		AssertNotFound()
}

func TestU04TheSourcePageShowsTheDeployKeyAndSavesTheRepository(t *testing.T) {
	client, user := u04Client(t)

	client.ActingAs(user).
		Get("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/source").
		AssertOK().
		AssertInertia("Project/Application/Source").
		AssertProp("screen.application.name", "Shop").
		AssertProp("gitRepository", "coollabsio/shop").
		AssertProp("gitBranch", "main").
		AssertProp("privateKeys.0.name", "Deploy key")

	client.ActingAs(user).
		Post("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/source", url.Values{
			"git_repository": {"coollabsio/shop"},
			"git_branch":     {"release"},
			"git_commit_sha": {""},
			"private_key_id": {"1"},
		}).
		AssertRedirect("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/source")

	application, err := model.Query[models.Application]().WhereEq("uuid", "u04-application-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.GitBranch != "release" || application.GitCommitSha != "HEAD" {
		t.Fatalf("branch / commit = %q / %q, want release / HEAD", application.GitBranch, application.GitCommitSha)
	}
	if application.PrivateKeyID == nil || *application.PrivateKeyID != 1 {
		t.Fatalf("private key = %v, want 1", application.PrivateKeyID)
	}
}

func TestU04TheSourcePageRefusesAKeyOfAnotherTeam(t *testing.T) {
	client, user := u04Client(t)

	client.ActingAs(user).
		From("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/source").
		Post("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/source", url.Values{
			"git_repository": {"coollabsio/shop"},
			"git_branch":     {"main"},
			"private_key_id": {"2"},
		}).
		AssertInvalidMessage("private_key_id", "not allowed")
}

func TestU04TheAdvancedPageSavesTheSettings(t *testing.T) {
	client, user := u04Client(t)

	client.ActingAs(user).
		Get("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/advanced").
		AssertOK().
		AssertInertia("Project/Application/Advanced").
		AssertProp("form.isGzipEnabled", true).
		AssertProp("form.rollingUpdateDrainSeconds", 5)

	client.ActingAs(user).
		Post("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/advanced", url.Values{
			"is_gzip_enabled":              {"0"},
			"is_force_https_enabled":       {"1"},
			"is_auto_cancel_building":      {"1"},
			"stop_grace_period":            {"45"},
			"rolling_update_drain_seconds": {"10"},
			"max_restart_count":            {"3"},
			"custom_internal_name":         {"Shop Internal"},
			"custom_container_name_prefix": {"shop"},
			"certificate_resolver_mode":    {"none"},
		}).
		AssertRedirect("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/advanced")

	application, err := model.Query[models.Application]().WhereEq("uuid", "u04-application-0001").With("settings").First(client.Context())
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	settings := application.Settings
	if settings == nil {
		t.Fatal("the application has no settings row")
	}
	if settings.IsGzipEnabled || !settings.IsForceHTTPSEnabled {
		t.Fatalf("gzip / https = %v / %v, want off / on", settings.IsGzipEnabled, settings.IsForceHTTPSEnabled)
	}
	if !settings.IsAutoCancelQueuedDeploymentsEnabled || !settings.IsAutoCancelBuildingDeploymentsEnabled {
		t.Fatal("stopping an older build must also cancel the older queued deployments")
	}
	if settings.StopGracePeriod == nil || *settings.StopGracePeriod != 45 {
		t.Fatalf("stop grace = %v, want 45", settings.StopGracePeriod)
	}
	if settings.RollingUpdateDrainSeconds != 10 || application.MaxRestartCount != 3 {
		t.Fatalf("drain / restart = %d / %d, want 10 / 3", settings.RollingUpdateDrainSeconds, application.MaxRestartCount)
	}
	if settings.CustomInternalName == nil || *settings.CustomInternalName != "shop-internal" {
		t.Fatalf("internal name = %v, want the slug shop-internal", settings.CustomInternalName)
	}
	if settings.TraefikCertificateResolver == nil || *settings.TraefikCertificateResolver != "none" {
		t.Fatalf("resolver = %v, want none", settings.TraefikCertificateResolver)
	}
}

func TestU04TheAdvancedPageRefusesBothGpuCountForms(t *testing.T) {
	client, user := u04Client(t)

	client.ActingAs(user).
		From("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/advanced").
		Post("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001/advanced", url.Values{
			"rolling_update_drain_seconds": {"5"},
			"certificate_resolver_mode":    {"server"},
			"gpu_count":                    {"all"},
			"gpu_device_ids":               {"0"},
		}).
		AssertInvalidMessage("gpu_count", "both")
}

func TestU04TheWizardListsThePrivateGitTypes(t *testing.T) {
	client, user := u04Client(t)

	client.ActingAs(user).
		Get("/project/u04-project-0001/environment/u04-environment-0001/new").
		AssertOK().
		AssertInertia("Project/New").
		AssertProp("applications.3.name", "Private Git Repository (with Deploy Key)").
		AssertProp("applications.4.name", "Git Repository (with GitHub App)")

	client.ActingAs(user).
		Get("/project/u04-project-0001/environment/u04-environment-0001/new?type=private-deploy-key&server_id=1&destination=u04-destination-0001").
		AssertOK().
		AssertInertia("Project/New").
		AssertProp("step", "form").
		AssertProp("form.privateKeys.0.name", "Deploy key")
}

func TestU04TheWizardCreatesADeployKeyApplicationAndOpensIt(t *testing.T) {
	client, user := u04Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u04-project-0001/environment/u04-environment-0001/new/store", url.Values{
			"type":           {"private-deploy-key"},
			"server_id":      {"1"},
			"destination":    {"u04-destination-0001"},
			"private_key_id": {"1"},
			"repository_url": {"https://github.com/example/private-shop"},
			"git_branch":     {"main"},
			"build_pack":     {"railpack"},
			"ports_exposes":  {"3000"},
			"base_directory": {"/"},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}

	application, err := model.Query[models.Application]().
		WhereEq("git_repository", "git@github.com:example/private-shop.git").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the created application: %v", err)
	}
	if application.PrivateKeyID == nil || *application.PrivateKeyID != 1 {
		t.Fatalf("private key = %v, want 1", application.PrivateKeyID)
	}
	if application.SourceType == nil || *application.SourceType != models.GithubAppMorphName {
		t.Fatalf("source = %v, want the public GitHub App for github.com", application.SourceType)
	}
	want := "/project/u04-project-0001/environment/u04-environment-0001/application/" + application.UUID
	if location := response.Header.Get("Location"); location != want {
		t.Fatalf("Location = %q, want %q", location, want)
	}
}

func TestU04TheWizardCreatesAnApplicationThroughAGitHubApp(t *testing.T) {
	client, user := u04Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u04-project-0001/environment/u04-environment-0001/new/store", url.Values{
			"type":           {"private-gh-app"},
			"server_id":      {"1"},
			"destination":    {"u04-destination-0001"},
			"git_source_id":  {"1"},
			"repository_url": {"coollabsio/private-shop"},
			"git_branch":     {"main"},
			"build_pack":     {"static"},
			"ports_exposes":  {""},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}

	application, err := model.Query[models.Application]().
		WhereEq("git_repository", "coollabsio/private-shop").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the created application: %v", err)
	}
	if application.SourceID == nil || *application.SourceID != 1 ||
		application.SourceType == nil || *application.SourceType != models.GithubAppMorphName {
		t.Fatalf("source = %v / %v, want GitHub App 1", application.SourceType, application.SourceID)
	}
	if application.PortsExposes == nil || *application.PortsExposes != "80" {
		t.Fatalf("ports = %v, want 80 for a static application", application.PortsExposes)
	}
	settings, err := model.Query[models.ApplicationSetting]().
		WhereEq("application_id", application.ID).
		First(client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if !settings.IsStatic {
		t.Fatal("a static build pack must write a static application")
	}
}

func u04Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u04Database(t),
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
	u04Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u04Database creates the U-04 database from the PHP schema and clears it.
func u04Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the application tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u04")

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
	for _, table := range u04Tables {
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

// u04Seed writes the root team with an owner and a member, a project with one
// application, a second team, the localhost server, a deploy key, and the Git
// Apps that the wizard offers.
func u04Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u04Password), 4)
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
		{"id": 1, "uuid": "u04-project-0001", "name": "Store", "team_id": 0, "created_at": now, "updated_at": now},
		{"id": 2, "uuid": "u04-other-project-0001", "name": "Other Store", "team_id": 1, "created_at": now, "updated_at": now},
	} {
		if err := db.Table("projects").Insert(ctx, project); err != nil {
			t.Fatalf("seed project %v: %v", project["id"], err)
		}
	}
	if err := db.Table("project_settings").Insert(ctx, db.Values{"id": 1, "project_id": 1}); err != nil {
		t.Fatalf("seed the project settings: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u04-environment-0001", "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 2, "uuid": "u04-other-environment-0001", "name": "production", "project_id": 2,
	}); err != nil {
		t.Fatalf("seed the other environment: %v", err)
	}

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u04-server-0001", "name": "localhost", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u04-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}

	key := models.PrivateKey{ID: 1, TeamID: 0, Name: "Deploy key"}
	encrypted := crypt.NewEncrypted(u04PrivateKeyPEM(t))
	key.PrivateKey = &encrypted
	if err := model.Create(ctx, &key); err != nil {
		t.Fatalf("seed the private key: %v", err)
	}
	otherKey := models.PrivateKey{ID: 2, TeamID: 1, Name: "Other key"}
	otherEncrypted := crypt.NewEncrypted(u04PrivateKeyPEM(t))
	otherKey.PrivateKey = &otherEncrypted
	if err := model.Create(ctx, &otherKey); err != nil {
		t.Fatalf("seed the other private key: %v", err)
	}

	if err := db.Table("github_apps").Insert(ctx, db.Values{
		"id": 1, "uuid": "u04-github-app-0001", "name": "GitHub App", "team_id": 0,
		"api_url": "https://api.github.com", "html_url": "https://github.com", "app_id": 42,
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the GitHub App: %v", err)
	}

	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u04-application-0001", "name": "Shop", "git_repository": "coollabsio/shop",
		"git_branch": "main", "git_commit_sha": "HEAD", "build_pack": "railpack",
		"environment_id": 1, "destination_id": 1, "destination_type": models.StandaloneDockerMorphName,
		"status": "running", "fqdn": "http://shop.example.com", "private_key_id": 1,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{
		"id": 1, "application_id": 1, "is_gzip_enabled": true, "is_stripprefix_enabled": true,
	}); err != nil {
		t.Fatalf("seed the application settings: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 2, "uuid": "u04-other-application-0001", "name": "Other Shop", "git_repository": "other/shop",
		"git_branch": "main", "build_pack": "railpack", "environment_id": 2, "destination_id": 1,
		"destination_type": models.StandaloneDockerMorphName,
	}); err != nil {
		t.Fatalf("seed the other application: %v", err)
	}

	u04ResetSequences(t, ctx)
}

// u04ResetSequences moves every identity past the explicit ids of the seed.
func u04ResetSequences(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, table := range u04Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}

func u04PrivateKeyPEM(t *testing.T) string {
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

// An install can lack the seeded public GitHub source; PHP then treats the
// repository as private instead of failing the page.
func TestU04TheConfigurationPageOpensWhenTheSourceRowIsMissing(t *testing.T) {
	client, user := u04Client(t)
	if _, err := db.Table("applications").WhereEq("id", 1).Update(client.Context(), db.Values{
		"source_id": 999, "source_type": models.GithubAppMorphName,
	}); err != nil {
		t.Fatalf("point the application at a missing source: %v", err)
	}

	client.ActingAs(user).
		Get("/project/u04-project-0001/environment/u04-environment-0001/application/u04-application-0001").
		AssertOK().
		AssertInertia("Project/Application/General").
		AssertProp("options.supportsWatchPaths", true)
}
