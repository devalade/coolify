package feature_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/database"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-13 gate for the Go side: the server list, the manual
// "connect a server" form with its private key actions, and the private key
// and CA certificate screens.

const u13Password = "Password1!"

var u13Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"servers",
	"server_settings",
	"standalone_dockers",
	"swarm_dockers",
	"shared_environment_variables",
	"private_keys",
	"ssl_certificates",
	"applications",
	"standalone_postgresqls",
	"standalone_redis",
	"standalone_mongodbs",
	"standalone_mysqls",
	"standalone_mariadbs",
	"standalone_keydbs",
	"standalone_dragonflies",
	"standalone_clickhouses",
	"standalone_sqlites",
	"services",
	"additional_destinations",
	"audit_events",
	"cloud_provider_tokens",
	"cloud_init_scripts",
}

type u13Fixture struct {
	client *laraveltest.Client
	owner  *models.User
	member *models.User
	other  *models.User
	alpha  models.Server
	beta   models.Server
	key    *models.PrivateKey
}

func TestTheServerListShowsTheServersOfTheTeam(t *testing.T) {
	fixture := u13Setup(t)

	fixture.client.ActingAs(fixture.owner).
		Get("/servers").
		AssertOK().
		AssertInertia("Server/Index").
		AssertProp("servers.0.name", "Alpha Server").
		AssertProp("servers.0.status", "Ready").
		AssertProp("servers.0.statusType", "success").
		AssertProp("servers.0.resourceCount", 0).
		AssertProp("servers.1.name", "Beta Server").
		AssertProp("servers.1.status", "Validation required").
		AssertProp("servers.1.statusType", "error").
		AssertProp("canCreate", true)

	fixture.client.ActingAs(fixture.member).
		Get("/servers").
		AssertOK().
		AssertInertia("Server/Index").
		AssertProp("canCreate", false)
}

func TestAMemberCannotOpenTheNewServerPage(t *testing.T) {
	fixture := u13Setup(t)

	fixture.client.ActingAs(fixture.member).Get("/servers/new/manual").AssertForbidden()
	fixture.client.ActingAs(fixture.owner).Get("/servers/new").
		AssertOK().
		AssertInertia("Server/Create").
		AssertProp("type", "")
	fixture.client.ActingAs(fixture.owner).Get("/servers/new/manual").
		AssertOK().
		AssertInertia("Server/Create").
		AssertProp("type", "manual").
		AssertProp("privateKeys.0.name", "u13-alpha-key").
		AssertProp("selectedKeyId", fixture.key.ID).
		AssertProp("defaultUser", "root")
}

func TestTheOwnerCreatesAPrivateKeyAndAServer(t *testing.T) {
	fixture := u13Setup(t)
	ctx := fixture.client.Context()

	fixture.client.ActingAs(fixture.owner).
		From("/servers/new/manual").
		Post("/servers/keys", url.Values{
			"name":  {"u13-pasted-key"},
			"value": {u13PrivateKeyPEM(t)},
		}).
		AssertRedirect("/servers/new/manual")

	key, err := model.Query[models.PrivateKey]().WhereEq("name", "u13-pasted-key").First(ctx)
	if err != nil {
		t.Fatalf("load the key that the form created: %v", err)
	}
	if key.TeamID != 0 {
		t.Fatalf("the key belongs to team %d, want 0", key.TeamID)
	}
	path := filepath.Join(config.From(ctx).App.StoragePath("app", "ssh", "keys"), "ssh_key@"+key.UUID)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the key file %s was not written: %v", path, err)
	}

	fixture.client.ActingAs(fixture.owner).
		From("/servers/new/manual").
		Post("/servers/keys/generate", url.Values{"type": {"ed25519"}}).
		AssertRedirect("/servers/new/manual")
	fixture.client.AssertDatabaseCount("private_keys", 4)

	response := fixture.client.WithoutRedirects().ActingAs(fixture.owner).
		From("/servers/new/manual").
		Post("/servers", url.Values{
			"name":           {"u13-created-server"},
			"description":    {"A server of the test"},
			"ip":             {"u13.example.com"},
			"user":           {"root"},
			"port":           {"22"},
			"private_key_id": {fmt.Sprint(key.ID)},
			"server_role":    {"both"},
			"scan_images":    {"off"},
		})
	created, err := model.Query[models.Server]().WhereEq("name", "u13-created-server").First(ctx)
	if err != nil {
		t.Fatalf("load the server the form created: %v", err)
	}
	response.AssertRedirect("/server/" + created.UUID)
	if created.Proxy == nil {
		t.Fatalf("the created server has no proxy")
	}

	if created.TeamID != 0 || created.PrivateKeyID != key.ID || created.IP != "u13.example.com" {
		t.Fatalf("created server = %+v, want the form values", created)
	}
	fixture.client.AssertDatabaseHas("server_settings", db.Values{"server_id": created.ID})
	fixture.client.AssertDatabaseHas("standalone_dockers", db.Values{"server_id": created.ID})
	fixture.client.AssertDatabaseCount("shared_environment_variables", 2)

	fixture.client.ActingAs(fixture.owner).Get("/server/"+created.UUID).
		AssertOK().
		AssertInertia("Server/Show").
		AssertProp("server.name", "u13-created-server").
		AssertProp("canManage", true)
}

func TestAServerWithTheSameAddressAndPortIsRefused(t *testing.T) {
	fixture := u13Setup(t)

	fixture.client.ActingAs(fixture.owner).
		From("/servers/new/manual").
		Post("/servers", url.Values{
			"name":           {"u13-duplicate"},
			"ip":             {fixture.alpha.IP},
			"user":           {"root"},
			"port":           {"22"},
			"private_key_id": {fmt.Sprint(fixture.key.ID)},
			"server_role":    {"both"},
		}).
		AssertRedirect("/servers/new/manual")

	fixture.client.AssertDatabaseMissing("servers", db.Values{"name": "u13-duplicate"})
}

func TestThePrivateKeyScreenSwitchesTheKey(t *testing.T) {
	fixture := u13Setup(t)
	ctx := fixture.client.Context()

	second := u13SeedKey(t, ctx, 0, "u13-second-key")

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.beta.UUID+"/private-key").
		AssertOK().
		AssertInertia("Server/PrivateKey").
		AssertProp("privateKeys.0.name", "u13-alpha-key").
		AssertProp("privateKeys.0.isActive", true).
		AssertProp("canManage", true)

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.beta.UUID+"/private-key").
		Post("/server/"+fixture.beta.UUID+"/private-key", url.Values{
			"private_key_id": {fmt.Sprint(second.ID)},
		}).
		AssertRedirect("/server/" + fixture.beta.UUID + "/private-key")

	updated, err := model.Find[models.Server](ctx, fixture.beta.ID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	if updated.PrivateKeyID != second.ID {
		t.Fatalf("the server keeps key %d, want %d", updated.PrivateKeyID, second.ID)
	}
}

func TestTheCaCertificateRegeneratesAndRefusesAnotherKey(t *testing.T) {
	fixture := u13Setup(t)
	ctx := fixture.client.Context()

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.beta.UUID+"/ca-certificate").
		Post("/server/"+fixture.beta.UUID+"/ca-certificate/regenerate", nil).
		AssertRedirect("/server/" + fixture.beta.UUID + "/ca-certificate")

	certificate, err := model.Query[models.SslCertificate]().
		WhereEq("server_id", fixture.beta.ID).
		WhereEq("is_ca_certificate", true).
		First(ctx)
	if err != nil {
		t.Fatalf("load the CA certificate that the action created: %v", err)
	}
	if certificate.SSLCertificate == nil || certificate.SSLPrivateKey == nil {
		t.Fatalf("the CA certificate has no key material")
	}

	fixture.client.ActingAs(fixture.owner).
		Get("/server/"+fixture.beta.UUID+"/ca-certificate").
		AssertOK().
		AssertInertia("Server/CaCertificate").
		AssertProp("certificate.exists", true).
		AssertProp("certificate.status", "Valid")

	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.beta.UUID+"/ca-certificate").
		Post("/server/"+fixture.beta.UUID+"/ca-certificate", url.Values{
			"certificate": {certificate.SSLCertificate.Value},
		}).
		AssertRedirect("/server/" + fixture.beta.UUID + "/ca-certificate")

	other, err := database.GenerateCACertificate("Another CA", time.Now())
	if err != nil {
		t.Fatalf("generate another CA: %v", err)
	}
	fixture.client.ActingAs(fixture.owner).
		From("/server/"+fixture.beta.UUID+"/ca-certificate").
		Post("/server/"+fixture.beta.UUID+"/ca-certificate", url.Values{
			"certificate": {other.CertificatePEM},
		}).
		AssertRedirectBackWithErrors("certificate")
}

func TestAServerOfAnotherTeamIsNotFound(t *testing.T) {
	fixture := u13Setup(t)

	fixture.client.ActingAs(fixture.owner).Get("/server/u13-other-server").AssertNotFound()
	fixture.client.ActingAs(fixture.other).Get("/server/" + fixture.alpha.UUID).AssertNotFound()
}

func u13Setup(t *testing.T) u13Fixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u13Database(t),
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

	hashed, err := bcrypt.GenerateFromPassword([]byte(u13Password), 4)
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

	key := u13SeedKey(t, ctx, 0, "u13-alpha-key")
	otherKey := u13SeedKey(t, ctx, 1, "u13-other-key")

	alpha := u13SeedServer(t, ctx, 1, "u13-server-alpha", "Alpha Server", "10.13.0.1", 0, key.ID, true, true)
	beta := u13SeedServer(t, ctx, 2, "u13-server-beta", "Beta Server", "10.13.0.2", 0, key.ID, false, false)
	u13SeedServer(t, ctx, 3, "u13-other-server", "Other Server", "10.13.0.3", 1, otherKey.ID, true, true)

	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u13-docker-0001", "name": "coolify", "network": "coolify", "server_id": alpha.ID,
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

	return u13Fixture{
		client: client,
		owner:  &owner,
		member: &member,
		other:  &other,
		alpha:  *alpha,
		beta:   *beta,
		key:    key,
	}
}

func u13SeedKey(t *testing.T, ctx context.Context, teamID int64, name string) *models.PrivateKey {
	t.Helper()

	key := models.PrivateKey{
		Name:       name,
		TeamID:     teamID,
		PrivateKey: &crypt.Encrypted[string]{Value: u13PrivateKeyPEM(t)},
	}
	if err := model.Create(ctx, &key); err != nil {
		t.Fatalf("seed private key %q: %v", name, err)
	}

	return &key
}

func u13SeedServer(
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
		"team_id": teamID, "private_key_id": keyID,
	}); err != nil {
		t.Fatalf("seed server %q: %v", name, err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": id, "server_id": id, "is_reachable": reachable, "is_usable": usable, "server_role": "both",
	}); err != nil {
		t.Fatalf("seed the settings of server %q: %v", name, err)
	}

	server, err := model.Find[models.Server](ctx, id)
	if err != nil {
		t.Fatalf("load server %q: %v", name, err)
	}

	return &server
}

func u13PrivateKeyPEM(t *testing.T) string {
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

func u13Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the server screen tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u13")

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
	for _, table := range u13Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}
