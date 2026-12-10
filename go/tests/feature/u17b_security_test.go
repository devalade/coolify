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
	securitypages "app/handlers/security"
	"app/models"
	"app/tests/dbname"
)

// U-17b: the Cloud Tokens and Cloud-Init Scripts pages. The tests drive the
// real handlers over the PHP schema, like the Keys & Tokens pages of U-17.

var u17bTables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"cloud_provider_tokens",
	"cloud_init_scripts",
	"servers",
	"server_settings",
	"audit_events",
}

type u17bFixture struct {
	client *laraveltest.Client
	owner  *models.User
	member *models.User
}

func TestU17BCloudTokenLifecycle(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)
	u17bStubProvider(t, true)

	page := owner.Get("/security/cloud-tokens").AssertOK().AssertInertia("Security/CloudTokens")
	page.AssertProp("tokens", []any{})
	page.AssertProp("canCreate", true)

	owner.WithoutRedirects().PostJSON("/security/cloud-tokens", map[string]any{
		"provider":    "hetzner",
		"name":        "Hetzner production",
		"token":       "u17b-provider-secret",
		"description": "Used by the staging servers",
	}).AssertRedirect("/security/cloud-tokens")

	token, err := model.Query[models.CloudProviderToken]().WhereEq("name", "Hetzner production").First(app.client.Context())
	if err != nil {
		t.Fatalf("load the created token: %v", err)
	}
	if token.Provider != "hetzner" || token.TeamID != 0 || token.Token.Value != "u17b-provider-secret" {
		t.Fatalf("stored token = %+v, want the Hetzner token of team 0", token)
	}
	if token.Description == nil || *token.Description != "Used by the staging servers" {
		t.Fatalf("description = %v, want the form text", token.Description)
	}
	if token.UUID == "" {
		t.Fatal("the created token has no public id")
	}

	list := owner.Get("/security/cloud-tokens").AssertOK().AssertInertia("Security/CloudTokens")
	list.AssertProp("tokens.0.name", "Hetzner production")
	list.AssertProp("tokens.0.providerName", "Hetzner")
	if toast := list.Flash[map[string]any]("toast"); toast["type"] != "success" {
		t.Fatalf("toast = %v, want the success of the create", toast)
	}

	owner.From("/security/cloud-tokens").PatchJSON("/security/cloud-tokens/"+token.UUID, map[string]any{
		"name":        "Hetzner production renamed",
		"description": "",
	}).AssertRedirectBack()
	renamed, err := model.Find[models.CloudProviderToken](app.client.Context(), token.ID)
	if err != nil {
		t.Fatalf("reload the token: %v", err)
	}
	if renamed.Name == nil || *renamed.Name != "Hetzner production renamed" || renamed.Description != nil {
		t.Fatalf("renamed token = %+v, want the new name and no description", renamed)
	}

	owner.From("/security/cloud-tokens").PostJSON("/security/cloud-tokens/"+token.UUID+"/validate", map[string]any{}).AssertRedirectBack()
	events, err := model.Query[models.AuditEvent]().
		WhereEq("event", "ui.cloud_token.validated").
		Get(app.client.Context())
	if err != nil {
		t.Fatalf("load the audit events: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("audit events = %d, want the validation record", len(events))
	}

	owner.From("/security/cloud-tokens").Delete("/security/cloud-tokens/" + token.UUID).AssertRedirect("/security/cloud-tokens")
	if _, err := model.Find[models.CloudProviderToken](app.client.Context(), token.ID); err == nil {
		t.Fatal("the token is still stored after the delete")
	}
}

func TestU17BCloudTokenNeedsAWorkingToken(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)
	u17bStubProvider(t, false)

	owner.WithoutRedirects().From("/security/cloud-tokens").PostJSON("/security/cloud-tokens", map[string]any{
		"provider": "vultr",
		"name":     "Broken Vultr",
		"token":    "wrong",
	}).AssertRedirectBack()

	exists, err := db.Table("cloud_provider_tokens").WhereEq("name", "Broken Vultr").Exists(app.client.Context())
	if err != nil {
		t.Fatalf("look for the refused token: %v", err)
	}
	if exists {
		t.Fatal("a token the provider refused was stored")
	}
	if toast := owner.Get("/security/cloud-tokens").AssertOK().Flash[map[string]any]("toast"); toast["type"] != "error" {
		t.Fatalf("toast = %v, want the error of the refused token", toast)
	}
}

func TestU17BCloudTokenInUseCannotBeDeleted(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)
	u17bStubProvider(t, true)

	owner.PostJSON("/security/cloud-tokens", map[string]any{
		"provider": "digitalocean",
		"name":     "DigitalOcean shared",
		"token":    "u17b-do-secret",
	}).AssertRedirect("/security/cloud-tokens")
	token, err := model.Query[models.CloudProviderToken]().WhereEq("name", "DigitalOcean shared").First(app.client.Context())
	if err != nil {
		t.Fatalf("load the token: %v", err)
	}
	if _, err := db.Table("servers").WhereEq("id", 1).Update(app.client.Context(), db.Values{"cloud_provider_token_id": token.ID}); err != nil {
		t.Fatalf("attach the token to the server: %v", err)
	}

	owner.From("/security/cloud-tokens").Delete("/security/cloud-tokens/" + token.UUID).AssertRedirectBack()
	if _, err := model.Find[models.CloudProviderToken](app.client.Context(), token.ID); err != nil {
		t.Fatalf("the in-use token was deleted: %v", err)
	}
}

func TestU17BMemberCannotSeeCloudPages(t *testing.T) {
	app := u17bApp(t)
	member := app.client.ActingAs(app.member)

	member.Get("/security/cloud-tokens").AssertForbidden()
	member.Get("/security/cloud-init-scripts").AssertForbidden()
}

func TestU17BCloudTokenOfAnotherTeamIsNotFound(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)

	now := time.Now().UTC()
	if err := db.Table("cloud_provider_tokens").Insert(app.client.Context(), db.Values{
		"id": 9, "team_id": 5, "provider": "hetzner", "token": "u17b-other-team",
		"name": "Other team token", "uuid": "u17b-other-team-token-0001",
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the token of another team: %v", err)
	}

	owner.Get("/security/cloud-tokens/u17b-other-team-token-0001").AssertNotFound()
	list := owner.Get("/security/cloud-tokens").AssertOK().AssertInertia("Security/CloudTokens")
	list.AssertProp("tokens", []any{})
}

func TestU17BCloudTokenDirectLinkOpensTheEditor(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)
	u17bStubProvider(t, true)

	owner.PostJSON("/security/cloud-tokens", map[string]any{
		"provider": "hostinger",
		"name":     "Hostinger production",
		"token":    "u17b-hostinger-secret",
	}).AssertRedirect("/security/cloud-tokens")
	token, err := model.Query[models.CloudProviderToken]().WhereEq("name", "Hostinger production").First(app.client.Context())
	if err != nil {
		t.Fatalf("load the token: %v", err)
	}

	page := owner.Get("/security/cloud-tokens/" + token.UUID).AssertOK().AssertInertia("Security/CloudTokens")
	page.AssertProp("openUuid", token.UUID)
	page.AssertProp("tokens.0.providerName", "Hostinger")
}

func TestU17BCloudInitScriptLifecycle(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)

	owner.WithoutRedirects().PostJSON("/security/cloud-init-scripts", map[string]any{
		"name":   "Install Docker",
		"script": "#!/bin/bash\napt-get update -y",
	}).AssertRedirect("/security/cloud-init-scripts")

	script, err := model.Query[models.CloudInitScript]().WhereEq("name", "Install Docker").First(app.client.Context())
	if err != nil {
		t.Fatalf("load the created script: %v", err)
	}
	if script.Script.Value != "#!/bin/bash\napt-get update -y" || script.UUID == "" {
		t.Fatalf("stored script = %+v, want the bash script with a public id", script)
	}

	page := owner.Get("/security/cloud-init-scripts").AssertOK().AssertInertia("Security/CloudInitScripts")
	page.AssertProp("scripts.0.name", "Install Docker")
	page.AssertProp("canCreate", true)
	if toast := page.Flash[map[string]any]("toast"); toast["type"] != "success" {
		t.Fatalf("toast = %v, want the success of the create", toast)
	}

	owner.From("/security/cloud-init-scripts").PatchJSON("/security/cloud-init-scripts/"+script.UUID, map[string]any{
		"name":   "Install Docker and Compose",
		"script": "#cloud-config\npackages:\n  - docker.io",
	}).AssertRedirectBack()
	updated, err := model.Find[models.CloudInitScript](app.client.Context(), script.ID)
	if err != nil {
		t.Fatalf("reload the script: %v", err)
	}
	if updated.Name != "Install Docker and Compose" || updated.Script.Value != "#cloud-config\npackages:\n  - docker.io" {
		t.Fatalf("updated script = %+v, want the new name and body", updated)
	}

	owner.From("/security/cloud-init-scripts").Delete("/security/cloud-init-scripts/" + script.UUID).AssertRedirect("/security/cloud-init-scripts")
	if _, err := model.Find[models.CloudInitScript](app.client.Context(), script.ID); err == nil {
		t.Fatal("the script is still stored after the delete")
	}
}

func TestU17BCloudInitScriptRejectsBrokenYAML(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)

	owner.From("/security/cloud-init-scripts").PostJSON("/security/cloud-init-scripts", map[string]any{
		"name":   "Broken",
		"script": "#cloud-config\npackages: [docker.io",
	}).AssertStatus(422)

	exists, err := db.Table("cloud_init_scripts").WhereEq("name", "Broken").Exists(app.client.Context())
	if err != nil {
		t.Fatalf("look for the refused script: %v", err)
	}
	if exists {
		t.Fatal("a script with broken YAML was stored")
	}
}

func TestU17BCloudInitScriptListAddsTheMissingPublicID(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)

	now := time.Now().UTC()
	if err := db.Table("cloud_init_scripts").Insert(app.client.Context(), db.Values{
		"id": 4, "team_id": 0, "name": "Legacy script", "script": crypt.Encrypted[string]{Value: "#!/bin/sh\ntrue"},
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the script without a public id: %v", err)
	}

	page := owner.Get("/security/cloud-init-scripts").AssertOK().AssertInertia("Security/CloudInitScripts")
	page.AssertProp("scripts.0.name", "Legacy script")

	stored, err := model.Find[models.CloudInitScript](app.client.Context(), 4)
	if err != nil {
		t.Fatalf("reload the legacy script: %v", err)
	}
	if stored.UUID == "" {
		t.Fatal("the page did not give the legacy script a public id")
	}
}

func TestU17BCloudInitScriptOfAnotherTeamIsNotFound(t *testing.T) {
	app := u17bApp(t)
	owner := app.client.ActingAs(app.owner)

	now := time.Now().UTC()
	if err := db.Table("cloud_init_scripts").Insert(app.client.Context(), db.Values{
		"id": 10, "team_id": 5, "name": "Other team script", "script": crypt.Encrypted[string]{Value: "#!/bin/sh\ntrue"},
		"uuid": "u17b-other-team-script-0001", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the script of another team: %v", err)
	}

	owner.Get("/security/cloud-init-scripts/u17b-other-team-script-0001").AssertNotFound()
	owner.From("/security/cloud-init-scripts").Delete("/security/cloud-init-scripts/u17b-other-team-script-0001").AssertNotFound()
}

// u17bStubProvider answers the provider check of the page with valid, so the
// tests never call a provider API. The real check runs in production.
func u17bStubProvider(t *testing.T, valid bool) {
	t.Helper()

	previous := securitypages.U17BValidateProviderToken
	securitypages.U17BValidateProviderToken = func(context.Context, string, string) bool {
		return valid
	}
	t.Cleanup(func() { securitypages.U17BValidateProviderToken = previous })
}

func u17bApp(t *testing.T) u17bFixture {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u17bDatabase(t),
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
	u17bSeed(t, client.Context())

	owner, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}
	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}

	return u17bFixture{client: client, owner: &owner, member: &member}
}

func u17bDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the cloud security page tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u17b")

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
	for _, table := range u17bTables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u17bSeed(t *testing.T, ctx context.Context) {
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
	for _, team := range []db.Values{
		{"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now},
		{"id": 5, "name": "Other Team", "personal_team": true, "created_at": now, "updated_at": now},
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

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u17b-server-0001", "name": "localhost", "ip": "127.0.0.1",
		"team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
}
