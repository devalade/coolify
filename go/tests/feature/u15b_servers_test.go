package feature_test

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-15b gate for the Go side: the resources and unmanaged
// containers, the log drains, the metrics, the GitHub runners, the transfer
// and its finish list, the Cloudflare tunnel, the validation page, and the old
// security links.

const u15bPassword = "Password1!"

var u15bTables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"servers",
	"server_settings",
	"private_keys",
	"standalone_dockers",
	"swarm_dockers",
	"additional_destinations",
	"environments",
	"projects",
	"applications",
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
	"github_apps",
	"github_runner_configs",
	"github_runner_executions",
	"integration_tokens",
	"audit_events",
	// U-24 reads its image scan settings on the server security page.
	"image_scans",
	"image_sboms",
	"image_scan_ignores",
	"image_scan_policies",
	"image_scan_notification_states",
}

type u15bFixture struct {
	client *laraveltest.Client
	owner  *models.User
	member *models.User
	server models.Server
	app    models.Application
}

func TestTheResourcesPageListsManagedResourcesAndHidesThemFromAMember(t *testing.T) {
	fixture := u15bSetup(t)

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.server.UUID+"/resources").
		AssertOK().
		AssertInertia("Server/Resources").
		AssertProp("tab", "managed").
		AssertProp("total", 1).
		AssertProp("resources.0.name", "Shop").
		AssertProp("resources.0.project", "Store").
		AssertProp("resources.0.environment", "Production").
		AssertProp("resources.0.type", "Application").
		AssertProp("canManage", true)

	fixture.client.ActingAs(fixture.member).
		Get("/server/"+fixture.server.UUID+"/resources").
		AssertOK().
		AssertProp("canManage", false)

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.server.UUID+"/resources?tab=unmanaged").
		AssertOK().
		AssertProp("tab", "unmanaged").
		AssertProp("total", 0)
}

func TestAnUnmanagedContainerActionRefusesAnInvalidName(t *testing.T) {
	fixture := u15bSetup(t)

	// The name is refused before any SSH call, so the server stays unreachable.
	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.server.UUID+"/resources?tab=unmanaged").
		Post("/server/"+fixture.server.UUID+"/resources/unmanaged/bad:name/start", url.Values{}).
		AssertRedirect("/server/" + fixture.server.UUID + "/resources?tab=unmanaged")
}

func TestTheLogDrainPageSavesOneDrainAndRefusesTwo(t *testing.T) {
	fixture := u15bSetup(t)
	base := "/server/" + fixture.server.UUID + "/log-drains"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/LogDrains").
		AssertProp("settings.isLogDrainNewRelicEnabled", false).
		AssertProp("canManage", true)

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base, url.Values{
			"isLogDrainNewRelicEnabled": {"true"},
			"isLogDrainAxiomEnabled":    {"true"},
		}).
		AssertInvalid("logDrain")

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if settings.IsLogdrainNewrelicEnabled || settings.IsLogdrainAxiomEnabled {
		t.Fatal("a refused save wrote the drain flags")
	}

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base, url.Values{
			"isLogDrainNewRelicEnabled":   {"true"},
			"logDrainNewRelicLicenseKey":  {"licence_key"},
			"logDrainNewRelicBaseUri":     {"https://log-api.eu.newrelic.com/log/v1"},
			"isLogDrainAxiomEnabled":      {"false"},
			"isLogDrainCustomEnabled":     {"false"},
			"isLogDrainCloudwatchEnabled": {"false"},
		}).
		AssertRedirect(base)

	settings, err = model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("reload the settings: %v", err)
	}
	if !settings.IsLogdrainNewrelicEnabled {
		t.Fatal("the New Relic drain was not saved")
	}
	if settings.LogdrainNewrelicBaseURI == nil || *settings.LogdrainNewrelicBaseURI != "https://log-api.eu.newrelic.com/log/v1" {
		t.Fatalf("the endpoint was not saved: %v", settings.LogdrainNewrelicBaseURI)
	}
}

func TestTheMetricsPageShowsTheSettingsAndSavesThem(t *testing.T) {
	fixture := u15bSetup(t)
	base := "/server/" + fixture.server.UUID + "/metrics"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/Metrics").
		AssertProp("enabled", false).
		AssertProp("interval", 5).
		AssertProp("settings.refreshRateSeconds", 5).
		AssertProp("settings.historyDays", 7).
		AssertProp("settings.pushIntervalSeconds", 30)

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/settings", url.Values{
			"refreshRateSeconds":  {"10"},
			"historyDays":         {"14"},
			"pushIntervalSeconds": {"60"},
		}).
		AssertRedirect(base)

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if settings.SentinelMetricsRefreshRateSeconds != 10 || settings.SentinelMetricsHistoryDays != 14 || settings.SentinelPushIntervalSeconds != 60 {
		t.Fatalf("the metrics settings were not saved: %d/%d/%d", settings.SentinelMetricsRefreshRateSeconds, settings.SentinelMetricsHistoryDays, settings.SentinelPushIntervalSeconds)
	}

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/settings", url.Values{
			"refreshRateSeconds":  {"0"},
			"historyDays":         {"14"},
			"pushIntervalSeconds": {"5"},
		}).
		AssertInvalid("refreshRateSeconds")
}

func TestTheGithubRunnersPageSavesAConfigAndCancelsARunner(t *testing.T) {
	fixture := u15bSetup(t)
	base := "/server/" + fixture.server.UUID + "/github-runners"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/GithubRunners").
		AssertProp("canBuild", true).
		AssertProp("enabled", false).
		AssertProp("apps.0.name", "Runner App")

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base, url.Values{
			"githubAppId":         {"1"},
			"labels":              {"Coolify, coolify, linux"},
			"maxRunners":          {"3"},
			"dockerMode":          {"none"},
			"capacityWaitTimeout": {"60"},
			"idleTimeout":         {"10"},
			"jobTimeout":          {"360"},
			"isDedicated":         {"false"},
			"allowPullRequests":   {"false"},
		}).
		AssertRedirect(base)

	config, err := model.Query[models.GithubRunnerConfig]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the runner config: %v", err)
	}
	if config.MaxRunners != 3 {
		t.Fatalf("the runner count was not saved: %d", config.MaxRunners)
	}
	if len(config.Labels.V) != 1 || config.Labels.V[0] != "coolify" {
		t.Fatalf("the labels were not normalized: %v", config.Labels.V)
	}

	queued := models.GithubRunnerExecution{
		GithubAppID:        1,
		ServerID:           &fixture.server.ID,
		Status:             models.RunnerQueued,
		RepositoryFullName: u15bText("acme/shop"),
	}
	if err := model.Create(fixture.client.Context(), &queued); err != nil {
		t.Fatalf("seed a queued runner: %v", err)
	}
	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/executions/1/cancel", url.Values{}).
		AssertRedirect(base)

	cancelled, err := model.Find[models.GithubRunnerExecution](fixture.client.Context(), queued.ID)
	if err != nil {
		t.Fatalf("reload the runner: %v", err)
	}
	if cancelled.Status != models.RunnerCancelled {
		t.Fatalf("the runner was not cancelled: %s", cancelled.Status)
	}
}

func TestTheTransferPageRendersAndRefusesLocalhost(t *testing.T) {
	fixture := u15bSetup(t)
	base := "/server/" + fixture.server.UUID + "/transfer"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/Transfer").
		AssertProp("isLocalhost", false).
		AssertProp("transferredAway", false)

	fixture.client.ActingAs(fixture.member).
		Get(base).
		AssertForbidden()

	// The localhost server has id 0, and the page refuses it without a call.
	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/migrate", url.Values{
			"targetUrl":   {"https://coolify.example.com"},
			"targetToken": {"1|secret"},
		}).
		AssertRedirect(base)
}

func TestTheCloudflareTunnelPageMarksAManualConfiguration(t *testing.T) {
	fixture := u15bSetup(t)
	base := "/server/" + fixture.server.UUID + "/cloudflare-tunnel"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/CloudflareTunnel").
		AssertProp("enabled", false).
		AssertProp("functional", false)

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/manual", url.Values{}).
		AssertRedirect(base)

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if !settings.IsCloudflareTunnel {
		t.Fatal("the manual configuration was not saved")
	}
}

func TestTheValidationPageShowsTheCheckpoints(t *testing.T) {
	fixture := u15bSetup(t)

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.server.UUID+"/validate").
		AssertOK().
		AssertInertia("Server/Validate").
		AssertProp("canManage", true).
		AssertProp("checkpoints.0.title", "Server is reachable").
		AssertProp("checkpoints.5.title", "Minimum Docker version")

	fixture.client.ActingAs(fixture.member).
		Get("/server/"+fixture.server.UUID+"/validate").
		AssertOK().
		AssertProp("canManage", false)
}

func TestTheOldSecurityLinksRedirect(t *testing.T) {
	fixture := u15bSetup(t)
	base := "/server/" + fixture.server.UUID + "/security"

	for page, target := range map[string]string{
		"terminal-access": base + "#server-terminal-access-section",
		"host-key":        base + "#server-host-key-section",
		"image-scanning":  base + "/vulnerabilities",
	} {
		fixture.client.ActingAs(fixture.owner).
			Get(base + "/" + page).
			AssertRedirect(target)
	}
}

func u15bText(value string) *string {
	return &value
}

func u15bSetup(t *testing.T) u15bFixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u15bDatabase(t),
		"FEATURE_STORE":     "memory",
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"SEARCH_ENGINE":     "database",
		"SELF_HOSTED":       "true",
		"SESSION_DRIVER":    "memory",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}), laraveltest.Queue("discard"))
	ctx := client.Context()
	now := time.Now().UTC()

	hashed, err := bcrypt.GenerateFromPassword([]byte(u15bPassword), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	if err := db.Table("teams").Insert(ctx, db.Values{
		"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the team: %v", err)
	}
	for _, user := range []db.Values{
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "password": string(hashed), "current_team_id": 0},
		{"id": 2, "name": "Alex Member", "email": "alex@example.com", "password": string(hashed), "current_team_id": 0},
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

	key := models.PrivateKey{Name: "u15b-key", TeamID: 0, PrivateKey: &crypt.Encrypted[string]{Value: u13PrivateKeyPEM(t)}}
	if err := model.Create(ctx, &key); err != nil {
		t.Fatalf("seed the private key: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15b-server", "name": "U15b Server", "ip": "10.15.2.1", "port": 22, "user": "root",
		"team_id": 0, "private_key_id": key.ID,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": false, "is_usable": false, "server_role": "both",
		"is_metrics_enabled":                    false,
		"sentinel_metrics_refresh_rate_seconds": 5,
		"sentinel_metrics_history_days":         7,
		"sentinel_push_interval_seconds":        30,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15b-docker-0001", "name": "U15b Server-coolify", "network": "coolify", "server_id": 1,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15b-project-0001", "name": "Store", "team_id": 0,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15b-env-0001", "name": "Production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15b-app-0001", "name": "Shop", "status": "running:healthy",
		"git_repository": "acme/shop", "git_branch": "main", "build_pack": "nixpacks",
		"destination_type": "App\\Models\\StandaloneDocker", "destination_id": 1, "environment_id": 1,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	if err := db.Table("github_apps").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15b-github-app-1", "name": "Runner App", "organization": "acme",
		"app_id": 10, "installation_id": 20, "api_url": "https://api.github.com", "html_url": "https://github.com",
		"team_id": 0,
	}); err != nil {
		t.Fatalf("seed the GitHub App: %v", err)
	}

	owner, err := model.Find[models.User](ctx, 1)
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}
	member, err := model.Find[models.User](ctx, 2)
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	server, err := model.Query[models.Server]().WhereEq("uuid", "u15b-server").With("settings").First(ctx)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	application, err := model.Find[models.Application](ctx, 1)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}

	return u15bFixture{client: client, owner: &owner, member: &member, server: server, app: application}
}

func u15bDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the server screen tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u15b")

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
	for _, table := range u15bTables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}
