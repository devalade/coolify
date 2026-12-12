package feature_test

import (
	"context"
	"crypto/ed25519"
	cryptorand "crypto/rand"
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

// These tests are the U-02 gate for the Go side: the onboarding wizard opens
// on the welcome step, walks the server type and SSH key steps, creates the
// server, project and resource records of the PHP page, and turns the wizard
// off when the user skips or finishes it.

const (
	u02Password = "Password1!"
	u02Email    = "jane@example.com"
)

var u02Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"private_keys",
	"servers",
	"server_settings",
	"standalone_dockers",
	"shared_environment_variables",
	"projects",
	"project_settings",
	"environments",
	"activity_log",
	"ssl_certificates",
}

func TestTheOnboardingOpensOnTheWelcomeStep(t *testing.T) {
	client, user := u02Client(t)

	client.ActingAs(user).
		Get("/onboarding").
		AssertOK().
		AssertInertia("Onboarding").
		AssertProp("step", "welcome").
		AssertProp("minDockerVersion", "24").
		AssertProp("serverType", "")
}

func TestAGuestAndAMemberDoNotOpenTheOnboarding(t *testing.T) {
	client, _ := u02Client(t)

	client.Get("/onboarding").AssertRedirect("/login")

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	client.ActingAs(&member).Get("/onboarding").AssertRedirect("/")
}

func TestTheOverviewOpensTheServerTypeStep(t *testing.T) {
	client, user := u02Client(t)

	client.ActingAs(user).
		Get("/onboarding?step=explanation").
		AssertOK().
		AssertInertia("Onboarding").
		AssertProp("step", "explanation")

	client.ActingAs(user).
		Post("/onboarding/explanation", url.Values{}).
		AssertRedirectContains("step=select-server-type")

	client.ActingAs(user).
		Get("/onboarding?step=select-server-type").
		AssertOK().
		AssertInertia("Onboarding").
		AssertProp("step", "select-server-type")
}

func TestTheRemoteBranchGeneratesAnSSHKeyPair(t *testing.T) {
	client, user := u02Client(t)

	client.ActingAs(user).
		Post("/onboarding/server-type", url.Values{"type": {"remote"}}).
		AssertRedirectContains("step=private-key")

	page := client.ActingAs(user).
		Get("/onboarding?step=create-private-key&selectedServerType=remote&privateKeyType=create")
	page.AssertOK().
		AssertInertia("Onboarding").
		AssertProp("privateKeyType", "create")

	privateKey := page.Prop[string]("privateKey")
	publicKey := page.Prop[string]("publicKey")
	if !strings.HasPrefix(privateKey, "-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("the generated private key = %q, want an OpenSSH key", privateKey[:min(40, len(privateKey))])
	}
	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		t.Fatalf("parse the generated private key: %v", err)
	}
	authorized := strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(signer.PublicKey())), "\n")
	if !strings.HasPrefix(publicKey, authorized) {
		t.Fatalf("the public key %q does not belong to the private key", publicKey)
	}
}

func TestASavedKeyLeadsToTheServerForm(t *testing.T) {
	client, user := u02Client(t)

	client.ActingAs(user).
		Post("/onboarding/private-key", url.Values{
			"privateKeyName": {"e2e-onboarding-key"},
			"privateKey":     {u02TestSSHKey(t)},
		}).
		AssertRedirectContains("step=create-server")

	key, err := model.Query[models.PrivateKey]().WhereEq("name", "e2e-onboarding-key").First(client.Context())
	if err != nil {
		t.Fatalf("load the saved key: %v", err)
	}
	if key.TeamID != models.RootTeamID {
		t.Fatalf("the key belongs to team %d, want the root team", key.TeamID)
	}

	client.ActingAs(user).
		Get("/onboarding?step=create-server&selectedServerType=remote&selectedExistingPrivateKey="+u02Int(key.ID)).
		AssertOK().
		AssertProp("createdPrivateKey.name", "e2e-onboarding-key")
}

func TestASavedServerWaitsForValidation(t *testing.T) {
	client, user := u02Client(t)

	form := url.Values{
		"remoteServerName":           {"e2e-onboarding-server"},
		"remoteServerHost":           {"192.0.2.10"},
		"remoteServerPort":           {"2222"},
		"remoteServerUser":           {"root"},
		"selectedExistingPrivateKey": {"1"},
	}
	response := client.ActingAs(user).Post("/onboarding/server", form)
	response.AssertRedirectContains("step=validate-server")

	server, err := model.Query[models.Server]().WhereEq("name", "e2e-onboarding-server").First(client.Context())
	if err != nil {
		t.Fatalf("load the created server: %v", err)
	}
	if server.IP != "192.0.2.10" || server.Port != 2222 || server.TeamID != models.RootTeamID {
		t.Fatalf("the server = %+v, want 192.0.2.10:2222 in the root team", server)
	}

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(client.Context())
	if err != nil {
		t.Fatalf("load the settings of the server: %v", err)
	}
	if settings.ServerRole == nil || *settings.ServerRole != models.ServerRoleBoth {
		t.Fatalf("the server role = %v, want both", settings.ServerRole)
	}

	client.AssertDatabaseHas("standalone_dockers", db.Values{"server_id": server.ID, "network": "coolify"})
	client.AssertDatabaseHas("shared_environment_variables", db.Values{
		"key": "COOLIFY_SERVER_UUID", "server_id": server.ID,
	})

	client.ActingAs(user).
		Get("/onboarding?step=validate-server&selectedServerType=remote&selectedExistingServer="+u02Int(server.ID)).
		AssertOK().
		AssertProp("createdServer.name", "e2e-onboarding-server")
}

func TestAServerFormRejectsAnInvalidHost(t *testing.T) {
	client, user := u02Client(t)

	client.ActingAs(user).
		From("/onboarding?step=create-server").
		Post("/onboarding/server", url.Values{
			"remoteServerName":           {"e2e-bad-host"},
			"remoteServerHost":           {"not a host!"},
			"remoteServerPort":           {"22"},
			"remoteServerUser":           {"root"},
			"selectedExistingPrivateKey": {"1"},
		}).
		AssertRedirectBackWithErrors("remoteServerHost")
}

func TestTheProjectStepFinishesOnTheResourcePage(t *testing.T) {
	client, user := u02Client(t)

	client.ActingAs(user).
		Post("/onboarding/project", url.Values{"server": {"0"}}).
		AssertRedirectContains("step=create-resource")

	project, err := model.Query[models.Project]().WhereEq("name", "My first project").With("environments").First(client.Context())
	if err != nil {
		t.Fatalf("load the created project: %v", err)
	}
	if len(project.Environments) != 1 || project.Environments[0].Name != "production" {
		t.Fatalf("the project environments = %+v, want one production environment", project.Environments)
	}
	client.AssertDatabaseHas("project_settings", db.Values{"project_id": project.ID})

	client.ActingAs(user).
		Post("/onboarding/resource", url.Values{
			"server":  {"0"},
			"project": {u02Int(project.ID)},
		}).
		AssertRedirect("/project/" + project.UUID + "/environment/" + project.Environments[0].UUID + "/new?server=0")

	team, err := model.Find[models.Team](client.Context(), models.RootTeamID)
	if err != nil {
		t.Fatalf("load the root team: %v", err)
	}
	if team.ShowBoarding {
		t.Fatal("the onboarding is still on after the first resource")
	}
}

func TestSkipTurnsTheBoardingOff(t *testing.T) {
	client, user := u02Client(t)

	client.ActingAs(user).Post("/onboarding/skip", url.Values{}).AssertRedirect("/")

	team, err := model.Find[models.Team](client.Context(), models.RootTeamID)
	if err != nil {
		t.Fatalf("load the root team: %v", err)
	}
	if team.ShowBoarding {
		t.Fatal("skip setup left show_boarding on")
	}
}

func u02Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u02Database(t),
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
	u02Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", u02Email).First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u02Database creates the U-02 database from the PHP schema and clears it.
func u02Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the onboarding tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u02")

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
	for _, table := range u02Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u02Seed writes the install rows and the two accounts of the wizard tests.
func u02Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u02Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)

	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	if err := db.Table("teams").Insert(ctx, db.Values{
		"id": 0, "name": "Root Team", "personal_team": true, "show_boarding": true,
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the root team: %v", err)
	}

	for _, user := range []db.Values{
		{"id": 1, "name": "Jane Cooper", "email": u02Email, "password": hashed, "current_team_id": 0},
		{"id": 2, "name": "Alex Member", "email": "alex@example.com", "password": hashed},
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

	hostKey := u02TestSSHKey(t)
	encryptedHostKey, err := crypt.EncryptString(ctx, models.FormatPrivateKey(hostKey))
	if err != nil {
		t.Fatalf("encrypt the host key: %v", err)
	}
	encryptedTeamKey, err := crypt.EncryptString(ctx, models.FormatPrivateKey(hostKey))
	if err != nil {
		t.Fatalf("encrypt the team key: %v", err)
	}
	for _, key := range []db.Values{
		{
			"id": 0, "uuid": "u02-host-key", "name": "localhost's key", "private_key": encryptedHostKey,
			"team_id": 0, "created_at": now, "updated_at": now,
		},
		{
			"id": 1, "uuid": "u02-team-key", "name": "deploy key", "private_key": encryptedTeamKey,
			"team_id": 0, "created_at": now, "updated_at": now,
		},
	} {
		if err := db.Table("private_keys").Insert(ctx, key); err != nil {
			t.Fatalf("seed private key %v: %v", key["id"], err)
		}
	}

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 0, "uuid": "u02-server-0001", "name": "localhost", "ip": "127.0.0.1",
		"port": 22, "user": "root", "team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the localhost server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 0, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}

	u02ResetSequences(t, ctx)
}

// u02ResetSequences moves the id sequences past the rows seeded with explicit
// ids, so a model.Create in a test gets a free id.
func u02ResetSequences(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, table := range []string{
		"users", "teams", "private_keys", "servers", "server_settings",
		"standalone_dockers", "shared_environment_variables", "projects",
		"project_settings", "environments",
	} {
		query := "select setval(pg_get_serial_sequence('public." + table + "', 'id'), " +
			"(select greatest(coalesce(max(id), 0), 1) from public." + table + "), true)"
		if _, err := db.Exec(ctx, query); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}

// u02TestSSHKey makes one ED25519 key for the seed rows and the key forms.
func u02TestSSHKey(t *testing.T) string {
	t.Helper()

	_, private, err := ed25519.GenerateKey(cryptorand.Reader)
	if err != nil {
		t.Fatalf("generate the test key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatalf("encode the test key: %v", err)
	}

	return string(pem.EncodeToMemory(block))
}

func u02Int(value int64) string {
	return strconv.FormatInt(value, 10)
}
