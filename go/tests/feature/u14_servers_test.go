package feature_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/bootstrap"
	"app/jobs"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-14 gate for the Go side: the proxy, Sentinel and
// analytics server screens, their authorization, and the settings they save.

const u14Password = "Password1!"

var u14Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"servers",
	"server_settings",
	"private_keys",
	"standalone_dockers",
	"swarm_dockers",
	"projects",
	"environments",
	"applications",
	"application_settings",
	"application_previews",
	"services",
	"service_applications",
	"additional_destinations",
	"audit_events",
}

type u14Fixture struct {
	client *laraveltest.Client
	owner  *models.User
	member *models.User
	other  *models.User
	alpha  models.Server
	beta   models.Server
}

func TestTheProxyPageShowsTheProxyOfTheServer(t *testing.T) {
	fixture := u14Setup(t)

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.alpha.UUID+"/proxy").
		AssertOK().
		AssertInertia("Server/Proxy").
		AssertProp("server.name", "Alpha Server").
		AssertProp("proxyType", "TRAEFIK").
		AssertProp("status", "exited").
		AssertProp("canManage", true).
		AssertProp("isFunctional", true).
		AssertProp("redirectEnabled", true).
		AssertProp("configurationPath", "/data/coolify/proxy/docker-compose.yml")

	fixture.client.ActingAs(fixture.member).
		Get("/server/"+fixture.alpha.UUID+"/proxy").
		AssertOK().
		AssertInertia("Server/Proxy").
		AssertProp("canManage", false)
}

func TestAnotherTeamCannotOpenTheProxyPages(t *testing.T) {
	fixture := u14Setup(t)

	fixture.client.ActingAs(fixture.other).Get("/server/" + fixture.alpha.UUID + "/proxy").AssertNotFound()
	fixture.client.ActingAs(fixture.other).Get("/server/" + fixture.alpha.UUID + "/sentinel").AssertNotFound()
	fixture.client.ActingAs(fixture.other).Get("/server/" + fixture.alpha.UUID + "/analytics").AssertNotFound()
}

func TestTheOwnerSavesTheProxyRoutingSettings(t *testing.T) {
	fixture := u14Setup(t)
	ctx := fixture.client.Context()

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.beta.UUID+"/proxy").
		Post("/server/"+fixture.beta.UUID+"/proxy", url.Values{
			"redirect_enabled":      {"0"},
			"redirect_url":          {"https://example.com/away"},
			"generate_exact_labels": {"1"},
			"certificate_resolver":  {"letsencrypt"},
			"custom_error_page":     {"<html>Service unavailable</html>"},
		}).
		AssertRedirect("/server/" + fixture.beta.UUID + "/proxy")

	server, err := model.Find[models.Server](ctx, fixture.beta.ID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	if server.Proxy == nil {
		t.Fatalf("the server lost its proxy attribute")
	}
	if redirect, _ := server.Proxy.V["redirect_enabled"].(bool); redirect {
		t.Fatalf("redirect_enabled = true, want false")
	}
	if redirectURL, _ := server.Proxy.V["redirect_url"].(string); redirectURL != "https://example.com/away" {
		t.Fatalf("redirect_url = %q", redirectURL)
	}
	if server.ProxyErrorPage == nil || *server.ProxyErrorPage != "<html>Service unavailable</html>" {
		t.Fatalf("proxy error page = %v", server.ProxyErrorPage)
	}
	settings, err := u14Settings(t, ctx, fixture.beta.ID)
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if !settings.GenerateExactLabels {
		t.Fatalf("generate_exact_labels was not stored")
	}
	if settings.TraefikCertificateResolver == nil || *settings.TraefikCertificateResolver != "letsencrypt" {
		t.Fatalf("certificate resolver = %v", settings.TraefikCertificateResolver)
	}
	fixture.client.AssertDatabaseHas("audit_events", db.Values{"event": "ui.server.proxy.updated"})
}

func TestTheProxySaveRefusesAnUnsafeRedirectURL(t *testing.T) {
	fixture := u14Setup(t)
	ctx := fixture.client.Context()

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.beta.UUID+"/proxy").
		Post("/server/"+fixture.beta.UUID+"/proxy", url.Values{
			"redirect_url": {"javascript:alert(1)"},
		}).
		AssertRedirectBackWithErrors("redirect_url")

	server, err := model.Find[models.Server](ctx, fixture.beta.ID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	if redirect, _ := server.Proxy.V["redirect_url"].(string); redirect != "" {
		t.Fatalf("the unsafe redirect URL was stored: %q", redirect)
	}
}

func TestOnlyAnEditorReadsTheProxyConfiguration(t *testing.T) {
	fixture := u14Setup(t)

	fixture.client.ActingAs(fixture.member).
		Get("/server/" + fixture.beta.UUID + "/proxy/configuration").
		AssertForbidden()

	response := fixture.client.ActingAs(fixture.owner).
		Get("/server/" + fixture.beta.UUID + "/proxy/configuration").
		AssertOK()
	var body struct {
		Configuration string `json:"configuration"`
	}
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		t.Fatalf("decode the configuration: %v", err)
	}
	if body.Configuration == "" {
		t.Fatalf("the regenerated configuration is empty")
	}
	// The default Traefik configuration keeps the container name Coolify manages.
	if !strings.Contains(body.Configuration, "container_name: coolify-proxy") {
		t.Fatalf("the configuration does not name the proxy container:\n%s", body.Configuration)
	}
}

func TestSwitchingTheProxyTypeClearsTheStoredConfiguration(t *testing.T) {
	fixture := u14Setup(t)
	queued := queuetest.New(fixture.client)
	ctx := fixture.client.Context()

	if _, err := db.Table("servers").WhereEq("id", fixture.alpha.ID).Update(ctx, db.Values{
		"proxy": `{"type":"TRAEFIK","status":"exited","last_saved_settings":"abc","last_saved_proxy_configuration":"name: coolify-proxy"}`,
	}); err != nil {
		t.Fatalf("seed the stored proxy configuration: %v", err)
	}

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.alpha.UUID+"/proxy").
		Post("/server/"+fixture.alpha.UUID+"/proxy/switch", url.Values{"type": {"CADDY"}}).
		AssertRedirect("/server/" + fixture.alpha.UUID + "/proxy")

	server, err := model.Find[models.Server](ctx, fixture.alpha.ID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	if server.ProxyType() != models.ProxyCaddy {
		t.Fatalf("proxy type = %q, want CADDY", server.ProxyType())
	}
	if stored, _ := server.Proxy.V["last_saved_proxy_configuration"].(string); stored != "" {
		t.Fatalf("the stored configuration survived the switch: %q", stored)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.U14ProxyStart]) bool {
		return job.Job.Server.ID == fixture.alpha.ID
	})
}

func TestTheSentinelPageIsAdminOnlyAndShowsTheStatus(t *testing.T) {
	fixture := u14Setup(t)

	fixture.client.ActingAs(fixture.member).Get("/server/" + fixture.alpha.UUID + "/sentinel").AssertForbidden()

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.alpha.UUID+"/sentinel").
		AssertOK().
		AssertInertia("Server/Sentinel").
		AssertProp("isSentinel", true).
		AssertProp("canManage", true).
		AssertProp("status", "out_of_sync").
		AssertProp("sentinelUrl", "https://coolify.example.com")
}

func TestTheOwnerSavesSentinelSettingsAndQueuesARestart(t *testing.T) {
	fixture := u14Setup(t)
	queued := queuetest.New(fixture.client)
	ctx := fixture.client.Context()

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.alpha.UUID+"/sentinel").
		Post("/server/"+fixture.alpha.UUID+"/sentinel", url.Values{
			"sentinel_url":       {"https://panel.example.com"},
			"sentinel_token":     {"token-abc_123"},
			"is_metrics_enabled": {"1"},
		}).
		AssertRedirect("/server/" + fixture.alpha.UUID + "/sentinel")

	settings, err := u14Settings(t, ctx, fixture.alpha.ID)
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if settings.SentinelCustomURL == nil || *settings.SentinelCustomURL != "https://panel.example.com" {
		t.Fatalf("sentinel_custom_url = %v", settings.SentinelCustomURL)
	}
	if settings.SentinelToken == nil || settings.SentinelToken.Value != "token-abc_123" {
		t.Fatalf("sentinel_token = %v", settings.SentinelToken)
	}
	if !settings.IsMetricsEnabled {
		t.Fatalf("is_metrics_enabled was not stored")
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.E20eRestartSentinel]) bool {
		return job.Job.Server.ID == fixture.alpha.ID
	})
}

func TestAnUnsafeDynamicConfigurationIsRefused(t *testing.T) {
	fixture := u14Setup(t)

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.alpha.UUID+"/proxy/dynamic").
		Post("/server/"+fixture.alpha.UUID+"/proxy/dynamic", url.Values{
			"file_name": {"../escape.yaml"},
			"value":     {"http: {}"},
			"new_file":  {"1"},
		}).
		AssertRedirectBackWithErrors("file_name")

	fixture.client.ActingAs(fixture.member).
		From("/server/"+fixture.alpha.UUID+"/proxy/dynamic").
		Post("/server/"+fixture.alpha.UUID+"/proxy/dynamic", url.Values{
			"file_name": {"ok.yaml"},
			"value":     {"http: {}"},
			"new_file":  {"1"},
		}).
		AssertForbidden()
}

func TestTheCertificatesOfANonTraefikProxyAreEmpty(t *testing.T) {
	fixture := u14Setup(t)
	ctx := fixture.client.Context()

	if _, err := db.Table("servers").WhereEq("id", fixture.alpha.ID).Update(ctx, db.Values{
		"proxy": `{"type":"CADDY","status":"exited"}`,
	}); err != nil {
		t.Fatalf("seed the Caddy proxy: %v", err)
	}

	response := fixture.client.ActingAs(fixture.owner).
		Get("/server/" + fixture.alpha.UUID + "/proxy/certificates/data").
		AssertOK()
	var body struct {
		Certificates []map[string]any `json:"certificates"`
		Error        string           `json:"error"`
	}
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		t.Fatalf("decode the certificates: %v", err)
	}
	if len(body.Certificates) != 0 || body.Error != "" {
		t.Fatalf("certificates = %v, error = %q", body.Certificates, body.Error)
	}
}

func TestTheAnalyticsPageShowsTheTrafficSettings(t *testing.T) {
	fixture := u14Setup(t)

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.alpha.UUID+"/analytics").
		AssertOK().
		AssertInertia("Server/Analytics").
		AssertProp("server.name", "Alpha Server").
		AssertProp("canManage", true).
		AssertProp("settings.enabled", false).
		AssertProp("settings.trafficTopn", 50).
		AssertProp("analytics.scoped", true)
}

func TestDisablingTrafficAnalyticsOnAServerWithoutProxyNeedsNoSSH(t *testing.T) {
	fixture := u14Setup(t)
	queuetest.New(fixture.client)
	ctx := fixture.client.Context()

	if _, err := db.Table("servers").WhereEq("id", fixture.alpha.ID).Update(ctx, db.Values{
		"proxy": `{"type":"NONE","status":"exited"}`,
	}); err != nil {
		t.Fatalf("seed the custom proxy: %v", err)
	}
	if _, err := db.Table("server_settings").WhereEq("server_id", fixture.alpha.ID).Update(ctx, db.Values{
		"is_traffic_analytics_enabled": true,
	}); err != nil {
		t.Fatalf("seed the traffic analytics setting: %v", err)
	}

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.alpha.UUID+"/analytics").
		Post("/server/"+fixture.alpha.UUID+"/analytics/toggle", nil).
		AssertRedirect("/server/" + fixture.alpha.UUID + "/analytics")

	settings, err := u14Settings(t, ctx, fixture.alpha.ID)
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if settings.IsTrafficAnalyticsEnabled {
		t.Fatalf("traffic analytics is still enabled")
	}
	fixture.client.AssertDatabaseHas("audit_events", db.Values{"event": "ui.server.traffic_analytics.disabled"})
}

func u14Setup(t *testing.T) u14Fixture {
	t.Helper()

	return u14SetupEnv(t, "testing")
}

// u14SetupEnv seeds the U-14 fixture on an instance with the given APP_ENV.
func u14SetupEnv(t *testing.T, appEnv string) u14Fixture {
	t.Helper()

	if baseURL := os.Getenv("DATABASE_URL"); baseURL == "" {
		t.Skip("set DATABASE_URL to run the U-14 server screen tests")
	}

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           appEnv,
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BASE_CONFIG_PATH":  "/data/coolify",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u14Database(t),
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
	ctx := client.Context()
	now := time.Now().UTC()

	hashed, err := bcrypt.GenerateFromPassword([]byte(u14Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0, "fqdn": "https://coolify.example.com"}); err != nil {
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

	key := u14SeedKey(t, ctx, 0, "u14-alpha-key")
	otherKey := u14SeedKey(t, ctx, 1, "u14-other-key")

	alpha := u14SeedServer(t, ctx, 1, "u14-server-alpha", "Alpha Server", "10.14.0.1", 0, key.ID, true, true)
	beta := u14SeedServer(t, ctx, 2, "u14-server-beta", "Beta Server", "10.14.0.2", 0, key.ID, false, false)
	u14SeedServer(t, ctx, 3, "u14-other-server", "Other Server", "10.14.0.3", 1, otherKey.ID, false, false)

	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u14-docker-0001", "name": "coolify", "network": "coolify", "server_id": alpha.ID,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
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

	return u14Fixture{
		client: client,
		owner:  &owner,
		member: &member,
		other:  &other,
		alpha:  *alpha,
		beta:   *beta,
	}
}

func u14SeedKey(t *testing.T, ctx context.Context, teamID int64, name string) *models.PrivateKey {
	t.Helper()

	key := models.PrivateKey{
		Name:       name,
		TeamID:     teamID,
		PrivateKey: &crypt.Encrypted[string]{Value: u14PrivateKeyPEM(t)},
	}
	if err := model.Create(ctx, &key); err != nil {
		t.Fatalf("seed private key %q: %v", name, err)
	}

	return &key
}

func u14SeedServer(
	t *testing.T,
	ctx context.Context,
	id int64,
	uuid, name, ip string,
	teamID, keyID int64,
	reachable, usable bool,
) *models.Server {
	t.Helper()

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": id, "uuid": uuid, "name": name, "ip": ip, "port": 22, "user": "root",
		"team_id": teamID, "private_key_id": keyID, "proxy": `{"type":"TRAEFIK","status":"exited"}`,
	}); err != nil {
		t.Fatalf("seed server %q: %v", name, err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": id, "server_id": id, "is_reachable": reachable, "is_usable": usable, "server_role": "both",
		"sentinel_custom_url": "https://coolify.example.com", "sentinel_token": u14Encrypted(t, ctx, "token-existing"),
	}); err != nil {
		t.Fatalf("seed the settings of server %q: %v", name, err)
	}

	server, err := model.Find[models.Server](ctx, id)
	if err != nil {
		t.Fatalf("load server %q: %v", name, err)
	}

	return &server
}

func u14PrivateKeyPEM(t *testing.T) string {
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

func u14Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u14")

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
	for _, table := range u14Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u14Settings(t *testing.T, ctx context.Context, serverID int64) (*models.ServerSetting, error) {
	t.Helper()

	settings, err := model.Query[models.ServerSetting]().
		WhereEq("server_id", serverID).
		First(ctx)
	if err != nil {
		return nil, err
	}

	return &settings, nil
}

func u14Encrypted(t *testing.T, ctx context.Context, value string) string {
	t.Helper()

	encrypted, err := crypt.EncryptString(ctx, value)
	if err != nil {
		t.Fatalf("encrypt %q: %v", value, err)
	}

	return encrypted
}
