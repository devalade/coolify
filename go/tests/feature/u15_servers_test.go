package feature_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	cryptossh "golang.org/x/crypto/ssh"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/handlers/servers"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-15 gate for the Go side: the security pages, the
// Docker registries, the cloud provider token, and the remaining server pages.

const u15Password = "Password1!"

var u15Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"servers",
	"server_settings",
	"standalone_dockers",
	"swarm_dockers",
	"applications",
	"additional_destinations",
	"environments",
	"projects",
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
	"private_keys",
	"cloud_provider_tokens",
	"docker_cleanup_executions",
	"server_host_scans",
	"audit_events",
	"oauth_identities",
	// U-24 reads its image scan settings on the server security page.
	"image_scans",
	"image_sboms",
	"image_scan_ignores",
	"image_scan_policies",
	"image_scan_notification_states",
}

type u15Fixture struct {
	client  *laraveltest.Client
	owner   *models.User
	member  *models.User
	other   *models.User
	server  models.Server
	hostKey string
}

func TestTheSecurityPageShowsTheHostKeyAndTerminalAccess(t *testing.T) {
	fixture := u15Setup(t)

	fingerprint := models.SSHHostKeyFingerprints(&fixture.hostKey)[0]

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.server.UUID+"/security").
		AssertOK().
		AssertInertia("Server/Security").
		AssertProp("server.uuid", fixture.server.UUID).
		AssertProp("hostKey.mode", "warn").
		AssertProp("hostKey.fingerprints.0", fingerprint).
		AssertProp("terminal.enabled", true).
		AssertProp("canManage", true)

	fixture.client.ActingAs(fixture.member).
		Get("/server/" + fixture.server.UUID + "/security").
		AssertForbidden()
}

func TestTheOwnerChangesTheHostKeyAndTheTerminalAccess(t *testing.T) {
	fixture := u15Setup(t)
	base := "/server/" + fixture.server.UUID + "/security"

	modeResponse := fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/host-key/mode", url.Values{"mode": {"enforce"}})
	modeResponse.AssertRedirect(base)

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if !settings.IsSSHHostKeyCheckEnforced {
		t.Fatal("the enforce mode was not saved")
	}

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/terminal", url.Values{"password": {"wrong"}}).
		AssertInvalid("password")

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/terminal", url.Values{"password": {u15Password}}).
		AssertRedirect(base)

	settings, err = model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("reload the settings: %v", err)
	}
	if settings.IsTerminalEnabled {
		t.Fatal("the terminal was not disabled")
	}
}

func TestThePatchesPageShowsTheSavedResultAndSavesTheSchedule(t *testing.T) {
	fixture := u15Setup(t)
	base := "/server/" + fixture.server.UUID + "/security/patches"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/SecurityPatches").
		AssertProp("result.package_manager", "apt").
		AssertProp("result.total_updates", float64(2)).
		AssertProp("settings.autoTime", "03:00")

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/settings", url.Values{"frequency": {"*/5 * * * *"}, "autoTime": {"03:00"}}).
		AssertInvalid("frequency")

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/settings", url.Values{"frequency": {"daily"}, "autoTime": {"04:30"}}).
		AssertRedirect(base)

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if settings.PatchCheckFrequency == nil || *settings.PatchCheckFrequency != "daily" {
		t.Fatalf("the frequency is %v, want daily", settings.PatchCheckFrequency)
	}
	if settings.AutoSecurityUpdatesTime != "04:30" {
		t.Fatalf("the automatic update time is %q, want 04:30", settings.AutoSecurityUpdatesTime)
	}
}

func TestTheVulnerabilitiesPageListsTheHostScanFindings(t *testing.T) {
	fixture := u15Setup(t)
	base := "/server/" + fixture.server.UUID + "/security/vulnerabilities"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/HostVulnerabilities").
		AssertProp("total", 2).
		AssertProp("rows.0.displayId", "CVE-2026-0001").
		AssertProp("rows.0.severity", "critical").
		AssertProp("runningKernel", "6.8.0-31-generic")

	fixture.client.ActingAs(fixture.owner).
		Get(base + "/export?format=csv").
		AssertOK()

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertInertia("Server/HostVulnerabilities").
		AssertProp("scanAvailable", false)
}

func TestTheRegistriesPageListsTheRegistriesOfTheResources(t *testing.T) {
	fixture := u15Setup(t)
	base := "/server/" + fixture.server.UUID + "/registries"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/Registries").
		AssertProp("registries.0.registry", "ghcr.io").
		AssertProp("registries.0.logged_in", false).
		AssertProp("registries.0.used_by.0.name", "u15-app").
		AssertProp("error", "The server is not reachable. Validate the server to read its registry logins.")

	fixture.client.ActingAs(fixture.member).
		Get(base).
		AssertForbidden()
}

func TestTheCloudProviderTokenPageListsAndAssignsAToken(t *testing.T) {
	fixture := u15Setup(t)
	base := "/server/" + fixture.server.UUID + "/cloud-provider-token"
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusOK)
	}))
	defer provider.Close()
	previous := servers.U15CloudHTTP
	servers.U15CloudHTTP = provider.Client()
	defer func() { servers.U15CloudHTTP = previous }()

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/CloudProviderToken").
		AssertProp("provider", "hetzner").
		AssertProp("tokens.0.name", "u15-hetzner-token").
		AssertProp("tokens.0.active", false)

	// The provider endpoints are HTTPS URLs, so the assignment is checked
	// through the account call of a token against the test client: the call
	// fails, which the page reports instead of assigning.
	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base+"/assign", url.Values{"tokenId": {"1"}}).
		AssertInvalid("token")
}

func TestTheAdvancedPageSavesTheBuildSettings(t *testing.T) {
	fixture := u15Setup(t)
	base := "/server/" + fixture.server.UUID + "/advanced"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/Advanced").
		AssertProp("settings.concurrentBuilds", float64(2))

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base, url.Values{
			"diskUsageCheckFrequency": {"not a cron"},
			"diskUsageThreshold":      {"50"},
			"diskUsageIntervalHours":  {"24"},
			"concurrentBuilds":        {"3"},
			"dynamicTimeout":          {"300"},
			"deploymentQueueLimit":    {"25"},
			"backupCompressionCpu":    {"50"},
		}).
		AssertInvalid("diskUsageCheckFrequency")

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base, url.Values{
			"diskUsageCheckFrequency": {"0 23 * * *"},
			"diskUsageThreshold":      {"70"},
			"diskUsageIntervalHours":  {"12"},
			"concurrentBuilds":        {"3"},
			"dynamicTimeout":          {"600"},
			"deploymentQueueLimit":    {"50"},
			"backupCompressionCpu":    {"75"},
		}).
		AssertRedirect(base)

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if settings.ConcurrentBuilds != 3 || settings.DeploymentQueueLimit != 50 {
		t.Fatalf("the build settings are %d/%d, want 3/50", settings.ConcurrentBuilds, settings.DeploymentQueueLimit)
	}
}

func TestTheSwarmSettingsOfANewTeamAreRefused(t *testing.T) {
	fixture := u15Setup(t)
	base := "/server/" + fixture.server.UUID + "/swarm"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/Swarm").
		AssertProp("canUseSwarm", false)

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base, url.Values{"isSwarmManager": {"1"}}).
		AssertInvalid("swarm")
}

func TestTheOwnerAddsADestination(t *testing.T) {
	fixture := u15Setup(t)
	base := "/server/" + fixture.server.UUID + "/destinations"

	fixture.client.ActingAs(fixture.owner).
		Get(base).
		AssertOK().
		AssertInertia("Server/Destinations").
		AssertProp("destinations.0.network", "coolify")

	fixture.client.ActingAs(fixture.owner).
		From(base).
		Post(base, url.Values{"name": {"u15-network"}}).
		AssertRedirect(base)

	found, err := model.Query[models.StandaloneDocker]().
		WhereEq("server_id", fixture.server.ID).
		WhereEq("network", "u15-network").
		First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the new destination: %v", err)
	}
	if found.Name != fixture.server.Name+"-u15-network" {
		t.Fatalf("the destination name is %q", found.Name)
	}
}

func TestTheDockerCleanupSaveAndTheDangerDelete(t *testing.T) {
	fixture := u15Setup(t)
	cleanup := "/server/" + fixture.server.UUID + "/docker-cleanup"

	fixture.client.ActingAs(fixture.owner).
		Get(cleanup).
		AssertOK().
		AssertInertia("Server/DockerCleanup").
		AssertProp("settings.frequency", "*/10 * * * *")

	fixture.client.ActingAs(fixture.owner).
		From(cleanup).
		Post(cleanup+"/settings", url.Values{"frequency": {"every minute"}, "threshold": {"20"}}).
		AssertInvalid("frequency")

	fixture.client.ActingAs(fixture.owner).
		From(cleanup).
		Post(cleanup+"/settings", url.Values{"frequency": {"every_30_minutes"}, "threshold": {"20"}}).
		AssertRedirect(cleanup)

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", fixture.server.ID).First(fixture.client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if settings.DockerCleanupFrequency != "every_30_minutes" || settings.DockerCleanupThreshold != 20 {
		t.Fatalf("the cleanup settings are %q/%d", settings.DockerCleanupFrequency, settings.DockerCleanupThreshold)
	}

	danger := "/server/" + fixture.server.UUID + "/danger"
	fixture.client.ActingAs(fixture.owner).
		Get(danger).
		AssertOK().
		AssertInertia("Server/Danger").
		AssertProp("resources.0.name", "u15-app")

	fixture.client.ActingAs(fixture.owner).
		From(danger).
		Post(danger, url.Values{"password": {u15Password}}).
		AssertInvalid("server")

	// Without resources the server row is removed.
	if _, err := db.Table("applications").WhereEq("name", "u15-app").Delete(fixture.client.Context()); err != nil {
		t.Fatalf("delete the application: %v", err)
	}
	fixture.client.ActingAs(fixture.owner).
		From(danger).
		Post(danger, url.Values{"password": {u15Password}}).
		AssertRedirect("/servers")

	count, err := db.Select[int](fixture.client.Context(), "select count(*) from servers where id = ?", fixture.server.ID)
	if err != nil {
		t.Fatalf("count the server: %v", err)
	}
	if len(count) == 0 || count[0] != 0 {
		t.Fatalf("the server row still exists: %v", count)
	}
}

func TestTheRegistriesOverviewNeedsAnInstanceAdmin(t *testing.T) {
	fixture := u15Setup(t)

	fixture.client.ActingAs(fixture.member).Get("/registries").AssertForbidden()
	fixture.client.ActingAs(fixture.owner).
		Get("/registries").
		AssertOK().
		AssertInertia("Server/RegistryOverview").
		AssertProp("servers.0.uuid", fixture.server.UUID)
}

func u15Setup(t *testing.T) u15Fixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u15Database(t),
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

	hashed, err := bcrypt.GenerateFromPassword([]byte(u15Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	for _, team := range []db.Values{
		{"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now},
		{"id": 1, "name": "Other Team", "personal_team": true, "created_at": now, "updated_at": now},
	} {
		if err := db.Table("teams").Insert(ctx, team); err != nil {
			t.Fatalf("seed team %v: %v", team["id"], err)
		}
	}
	for _, user := range []db.Values{
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "password": string(hashed), "current_team_id": 0},
		{"id": 2, "name": "Alex Member", "email": "alex@example.com", "password": string(hashed), "current_team_id": 0},
		{"id": 3, "name": "Other Owner", "email": "other@example.com", "password": string(hashed), "current_team_id": 1},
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
		{"team_id": 1, "user_id": 3, "role": "owner", "created_at": now, "updated_at": now},
	} {
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	key := models.PrivateKey{Name: "u15-key", TeamID: 0, PrivateKey: &crypt.Encrypted[string]{Value: u13PrivateKeyPEM(t)}}
	if err := model.Create(ctx, &key); err != nil {
		t.Fatalf("seed the private key: %v", err)
	}

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15-server", "name": "U15 Server", "ip": "10.15.0.1", "port": 22, "user": "root",
		"team_id": 0, "private_key_id": key.ID,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	patchResult, err := json.Marshal(map[string]any{
		"package_manager": "apt",
		"total_updates":   2,
		"updates": []map[string]any{
			{"package": "curl", "current_version": "7.81.0-1", "new_version": "7.85.0-1", "security": true, "risk": "system"},
			{"package": "openssh-server", "current_version": "8.9p1-3", "new_version": "9.0p1-1"},
		},
		"kernels": map[string]any{"running": "6.8.0-31-generic", "installed": []map[string]any{{"release": "6.8.0-31-generic", "version": "6.8.0-31.31"}}},
	})
	if err != nil {
		t.Fatalf("encode the patch result: %v", err)
	}
	_, hostPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the host key: %v", err)
	}
	hostPublic, err := cryptossh.NewPublicKey(hostPrivate.Public())
	if err != nil {
		t.Fatalf("encode the host key: %v", err)
	}
	hostKey := strings.TrimSpace(string(cryptossh.MarshalAuthorizedKey(hostPublic)))
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": false, "is_usable": false, "server_role": "both",
		"ssh_host_key":                                  hostKey,
		"patch_check_result":                            string(patchResult),
		"docker_cleanup_frequency":                      "*/10 * * * *",
		"docker_cleanup_threshold":                      10,
		"concurrent_builds":                             2,
		"dynamic_timeout":                               300,
		"deployment_queue_limit":                        25,
		"server_disk_usage_check_frequency":             "0 23 * * *",
		"server_disk_usage_notification_threshold":      50,
		"server_disk_usage_notification_interval_hours": 24,
		"backup_compression_cpu_percentage":             25,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15-docker-0001", "name": "U15 Server-coolify", "network": "coolify", "server_id": 1,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}

	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15-project", "name": "U15 Project", "team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15-environment", "name": "production", "project_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u15-app-uuid", "name": "u15-app", "environment_id": 1,
		"destination_type": string(models.StandaloneDockerMorphName), "destination_id": 1,
		"docker_registry_image_name": "ghcr.io/u15/app",
		"git_repository":             "https://github.com/u15/app", "git_branch": "main", "build_pack": "nixpacks",
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	tokenName := "u15-hetzner-token"
	token := models.CloudProviderToken{
		TeamID: 0, Provider: "hetzner", Name: &tokenName,
		Token: crypt.Encrypted[string]{Value: "u15-token-secret"},
	}
	if err := model.Create(ctx, &token); err != nil {
		t.Fatalf("seed the cloud provider token: %v", err)
	}
	hostScan, err := json.Marshal([]map[string]any{
		{"id": "CVE-2026-0001", "package": "openssl", "version": "3.0.2", "severity": "critical", "fixedIn": "3.0.13", "title": "OpenSSL flaw"},
		{"id": "CVE-2026-0002", "package": "zlib1g", "version": "1.2.11", "severity": "medium", "title": "zlib flaw"},
	})
	if err != nil {
		t.Fatalf("encode the host scan: %v", err)
	}
	if err := db.Table("server_host_scans").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "findings": string(hostScan),
		"summary": `{"running_kernel":"6.8.0-31-generic"}`,
	}); err != nil {
		t.Fatalf("seed the host scan: %v", err)
	}

	owner, err := model.Find[models.User](ctx, 1)
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}
	member, err := model.Find[models.User](ctx, 2)
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	other, err := model.Find[models.User](ctx, 3)
	if err != nil {
		t.Fatalf("load the other owner: %v", err)
	}
	server, err := model.Find[models.Server](ctx, 1)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}

	return u15Fixture{
		client:  client,
		owner:   &owner,
		member:  &member,
		other:   &other,
		server:  server,
		hostKey: hostKey,
	}
}

func u15Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the server screen tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u15")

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
	for _, table := range u15Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}
