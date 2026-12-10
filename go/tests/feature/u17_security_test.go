package feature_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// U-17: the Keys & Tokens pages create, change, pause, roll, and revoke API
// tokens, generate and edit SSH keys, and list integration tokens. The tests
// drive the real handlers over the PHP schema.

const u17Password = "Password1!"

var u17Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"personal_access_tokens",
	"private_keys",
	"integration_tokens",
	"dns_provider_zones",
	"managed_dns_records",
	"secret_manager_links",
	"servers",
	"server_settings",
	"projects",
	"environments",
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
	"audit_events",
	"github_apps",
	"gitlab_apps",
	"gitea_apps",
	"s3_storages",
}

type u17Fixture struct {
	client *laraveltest.Client
	owner  *models.User
	member *models.User
}

func TestU17APITokenLifecycle(t *testing.T) {
	app := u17App(t)
	owner := app.client.ActingAs(app.owner)

	owner.WithoutRedirects().PostJSON("/security/api-tokens", map[string]any{
		"description":    "CI deployment token",
		"expiresInDays":  "30",
		"permissions":    []string{"read", "write"},
		"scopeMode":      "team",
		"selectedScopes": []string{},
	}).AssertRedirect("/security/api-tokens")

	issued := owner.Get("/security/api-tokens").AssertOK().Flash[string]("issuedToken")
	if issued == "" {
		t.Fatal("the page did not carry the new token")
	}
	stored, err := models.FindPersonalAccessToken(app.client.Context(), issued)
	if err != nil {
		t.Fatalf("resolve the new token: %v", err)
	}
	if stored.Name != "CI deployment token" || stored.TeamID != "0" {
		t.Fatalf("stored token = %+v, want the CI token of team 0", stored)
	}
	if !stored.Can("read") || !stored.Can("write") || stored.Can("delete") {
		t.Fatalf("abilities = %+v, want read and write", stored.Abilities)
	}

	page := owner.Get("/security/api-tokens").AssertOK().AssertInertia("Security/ApiTokens")
	page.AssertProp("tokens.0.name", "CI deployment token")
	page.AssertProp("tokens.0.scopesSummary", "All resources in the team")

	owner.From("/security/api-tokens").PatchJSON("/security/api-tokens/"+u17ID(stored.ID), map[string]any{
		"description":    "CI deployment token renamed",
		"expiresInDays":  "keep",
		"permissions":    []string{"read"},
		"scopeMode":      "team",
		"selectedScopes": []string{},
	}).AssertRedirectBack()
	updated, err := model.Find[models.PersonalAccessToken](app.client.Context(), stored.ID)
	if err != nil {
		t.Fatalf("reload the token: %v", err)
	}
	if updated.Name != "CI deployment token renamed" || updated.Can("write") {
		t.Fatalf("updated token = %+v, want the renamed read-only token", updated)
	}

	owner.From("/security/api-tokens").Post("/security/api-tokens/"+u17ID(stored.ID)+"/pause", url.Values{}).AssertRedirectBack()
	paused, err := model.Find[models.PersonalAccessToken](app.client.Context(), stored.ID)
	if err != nil {
		t.Fatalf("reload the paused token: %v", err)
	}
	if !paused.IsPaused() {
		t.Fatal("the token was not paused")
	}
	owner.From("/security/api-tokens").Post("/security/api-tokens/"+u17ID(stored.ID)+"/resume", url.Values{}).AssertRedirectBack()
	resumed, err := model.Find[models.PersonalAccessToken](app.client.Context(), stored.ID)
	if err != nil {
		t.Fatalf("reload the resumed token: %v", err)
	}
	if resumed.IsPaused() {
		t.Fatal("the token was not resumed")
	}

	owner.WithoutRedirects().From("/security/api-tokens").Post("/security/api-tokens/"+u17ID(stored.ID)+"/roll", url.Values{}).AssertRedirectBack()
	rolled := owner.Get("/security/api-tokens").AssertOK().Flash[string]("issuedToken")
	if rolled == issued {
		t.Fatal("the roll kept the old secret")
	}
	if _, err := models.FindPersonalAccessToken(app.client.Context(), issued); err == nil {
		t.Fatal("the old secret still authenticates")
	}
	if _, err := models.FindPersonalAccessToken(app.client.Context(), rolled); err != nil {
		t.Fatalf("the new secret does not authenticate: %v", err)
	}

	owner.From("/security/api-tokens").Delete("/security/api-tokens/" + u17ID(stored.ID)).AssertRedirectBack()
	if _, err := model.Find[models.PersonalAccessToken](app.client.Context(), stored.ID); err == nil {
		t.Fatal("the revoked token is still stored")
	}
}

func TestU17APITokenScopesDropCoveredParents(t *testing.T) {
	app := u17App(t)
	owner := app.client.ActingAs(app.owner)

	owner.PostJSON("/security/api-tokens", map[string]any{
		"description":   "Project token",
		"expiresInDays": "7",
		"permissions":   []string{"read"},
		"scopeMode":     "selected",
		"selectedScopes": []string{
			"project:u17-project-0001",
			"environment:u17-environment-0001",
			"resource:u17-application-0001",
		},
	}).AssertRedirect("/security/api-tokens")

	token, err := model.Query[models.PersonalAccessToken]().
		WhereEq("name", "Project token").
		First(app.client.Context())
	if err != nil {
		t.Fatalf("load the project token: %v", err)
	}
	if token.Scopes == nil || len(token.Scopes.V) != 1 {
		t.Fatalf("scopes = %+v, want the project alone", token.Scopes)
	}
	if scope := token.Scopes.V[0]; scope.Scope != "project" || scope.UUID != "u17-project-0001" {
		t.Fatalf("scope = %+v, want the project grant", scope)
	}
}

func TestU17MemberCannotCreateRootToken(t *testing.T) {
	app := u17App(t)
	member := app.client.ActingAs(app.member)

	member.From("/security/api-tokens").PostJSON("/security/api-tokens", map[string]any{
		"description":    "Root token",
		"expiresInDays":  "7",
		"permissions":    []string{"root"},
		"scopeMode":      "team",
		"selectedScopes": []string{},
	}).AssertStatus(422)

	exists, err := db.Table("personal_access_tokens").WhereEq("name", "Root token").Exists(app.client.Context())
	if err != nil {
		t.Fatalf("look for the root token: %v", err)
	}
	if exists {
		t.Fatal("the member created a root token")
	}
}

func TestU17PrivateKeyEditor(t *testing.T) {
	app := u17App(t)
	owner := app.client.ActingAs(app.owner)
	private := u17GeneratePrivateKey(t)

	owner.PostJSON("/security/private-key", map[string]any{
		"name":        "Deploy key",
		"description": "Used by the e2e suite",
		"value":       private,
	}).AssertRedirect("/security/private-key")

	key, err := model.Query[models.PrivateKey]().WhereEq("name", "Deploy key").First(app.client.Context())
	if err != nil {
		t.Fatalf("load the key: %v", err)
	}
	if key.Fingerprint == nil || *key.Fingerprint == "" {
		t.Fatal("the key has no fingerprint")
	}
	if key.PublicKey() == "Error loading private key" {
		t.Fatal("the stored key cannot be loaded")
	}

	owner.From("/security/private-key").PostJSON("/security/private-key", map[string]any{
		"name":  "Deploy key again",
		"value": private,
	}).AssertStatus(422)

	owner.From("/security/private-key").PatchJSON("/security/private-key/"+key.UUID, map[string]any{
		"name":          "Deploy key renamed",
		"description":   nil,
		"newPrivateKey": "",
		"isGitRelated":  false,
	}).AssertRedirectBack()
	renamed, err := model.Query[models.PrivateKey]().WhereEq("uuid", key.UUID).First(app.client.Context())
	if err != nil {
		t.Fatalf("reload the key: %v", err)
	}
	if renamed.Name != "Deploy key renamed" || renamed.Description != nil {
		t.Fatalf("renamed key = %+v, want the new name and no description", renamed)
	}

	owner.From("/security/private-key").Delete("/security/private-key/" + key.UUID).AssertRedirectBack()
	if _, err := model.Query[models.PrivateKey]().WhereEq("uuid", key.UUID).First(app.client.Context()); err == nil {
		t.Fatal("the unused key was not deleted")
	}
}

func TestU17PrivateKeyInUseCannotBeDeleted(t *testing.T) {
	app := u17App(t)
	owner := app.client.ActingAs(app.owner)
	private := u17GeneratePrivateKey(t)

	owner.PostJSON("/security/private-key", map[string]any{
		"name":  "Server key",
		"value": private,
	}).AssertRedirect("/security/private-key")
	key, err := model.Query[models.PrivateKey]().WhereEq("name", "Server key").First(app.client.Context())
	if err != nil {
		t.Fatalf("load the key: %v", err)
	}
	if _, err := db.Table("servers").WhereEq("id", 1).Update(app.client.Context(), db.Values{"private_key_id": key.ID}); err != nil {
		t.Fatalf("attach the key to the server: %v", err)
	}

	owner.From("/security/private-key").Delete("/security/private-key/" + key.UUID).AssertRedirectBack()
	if _, err := model.Query[models.PrivateKey]().WhereEq("uuid", key.UUID).First(app.client.Context()); err != nil {
		t.Fatalf("the in-use key was deleted: %v", err)
	}
}

func TestU17GeneratedKeyAndRootKeyUpdate(t *testing.T) {
	app := u17App(t)
	owner := app.client.ActingAs(app.owner)

	owner.From("/security/private-key").PostJSON("/security/private-key/generate", map[string]any{"type": "ed25519"}).AssertRedirectBack()
	generated, err := model.Query[models.PrivateKey]().WhereEq("description", "Created by Coolify").First(app.client.Context())
	if err != nil {
		t.Fatalf("load the generated key: %v", err)
	}
	if generated.Fingerprint == nil || *generated.Fingerprint == "" {
		t.Fatal("the generated key has no fingerprint")
	}

	owner.From("/security/private-key").PatchJSON("/security/private-key/"+generated.UUID, map[string]any{
		"name":          "Generated key renamed",
		"description":   "Created by Coolify",
		"newPrivateKey": "",
		"isGitRelated":  false,
	}).AssertRedirectBack()

	root, err := model.Query[models.PrivateKey]().WhereEq("id", 0).First(app.client.Context())
	if err != nil {
		t.Fatalf("load the localhost key: %v", err)
	}
	owner.From("/security/private-key").PatchJSON("/security/private-key/"+root.UUID, map[string]any{
		"name":          "localhost key",
		"description":   nil,
		"newPrivateKey": "",
		"isGitRelated":  false,
	}).AssertRedirectBack()
	updated, err := model.Find[models.PrivateKey](app.client.Context(), 0)
	if err != nil {
		t.Fatalf("reload the localhost key: %v", err)
	}
	if updated.Name != "localhost key" {
		t.Fatalf("localhost key name = %q, want the update", updated.Name)
	}
}

func TestU17IntegrationTokensNeedAnAdmin(t *testing.T) {
	app := u17App(t)

	app.client.ActingAs(app.member).Get("/security/integration-tokens").AssertForbidden()

	app.client.ActingAs(app.owner).
		Get("/security/integration-tokens").
		AssertOK().
		AssertInertia("Security/IntegrationTokens").
		AssertProp("tokens", []any{})

	app.client.ActingAs(app.owner).From("/security/integration-tokens").PostJSON("/security/integration-tokens", map[string]any{
		"provider":     "unknown",
		"name":         "Bad token",
		"token":        "secret",
		"capabilities": []string{"dns"},
	}).AssertStatus(422)
}

func u17ID(id int64) string {
	return strconv.FormatInt(id, 10)
}

func u17App(t *testing.T) u17Fixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u17Database(t),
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
	u17Seed(t, client.Context())

	owner, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}
	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}

	return u17Fixture{client: client, owner: &owner, member: &member}
}

func u17Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the security page tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u17")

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
	for _, table := range u17Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u17Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u17Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)
	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	if err := db.Table("teams").Insert(ctx, db.Values{
		"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the root team: %v", err)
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

	private := u17GeneratePrivateKey(t)
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id": 0, "uuid": "u17-private-key-0000", "name": "localhost key", "private_key": crypt.Encrypted[string]{Value: private},
		"team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the localhost key: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u17-server-0001", "name": "localhost", "ip": "127.0.0.1",
		"team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}

	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "u17-project-0001", "name": "Alpha Project", "team_id": 0,
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u17-environment-0001", "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u17-application-0001", "name": "Preview App",
		"git_repository": "https://example.com/app.git", "git_branch": "main",
		"build_pack": "dockerfile", "environment_id": 1,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
}

// u17GeneratePrivateKey returns an Ed25519 key in OpenSSH format, as the
// generate action writes one.
func u17GeneratePrivateKey(t *testing.T) string {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatalf("marshal the key: %v", err)
	}

	return string(pem.EncodeToMemory(block))
}
