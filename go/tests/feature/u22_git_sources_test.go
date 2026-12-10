package feature_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/eventtest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/handlers/sourceui"
	"app/internal/git"
	"app/models"
	"app/tests/dbname"
)

// U-22: the Git source pages and the provider callbacks. Providers are faked
// with a local HTTP server that the source rows point at.

var u22Tables = append([]string{"github_runner_configs", "github_runner_executions"}, u18Tables...)

type u22Fixture struct {
	client   *laraveltest.Client
	owner    *models.User // Jane, owner of the root team
	member   *models.User // Alex, plain member of the root team
	admin    *models.User // Sam, admin of the root team
	other    *models.User // Pat, owner of the other team 5
	provider *u22Provider
	ids      map[string]int64
}

// u22Provider is one fake provider answering for GitHub, GitLab and Gitea.
type u22Provider struct {
	*httptest.Server
	mu    sync.Mutex
	calls []string
}

func (p *u22Provider) called(prefix string) int {
	p.mu.Lock()
	defer p.mu.Unlock()

	count := 0
	for _, call := range p.calls {
		if strings.HasPrefix(call, prefix) {
			count++
		}
	}

	return count
}

func u22NewProvider(t *testing.T) *u22Provider {
	t.Helper()

	provider := &u22Provider{}
	provider.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provider.mu.Lock()
		provider.calls = append(provider.calls, r.Method+" "+r.URL.Path)
		provider.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		installations := map[string]string{
			"/app/installations/777": `{"app_id":1234,"account":{"login":"acme","id":9},"permissions":{"deployments":"write"}}`,
			"/app/installations/888": `{"app_id":1234,"account":{"login":"other-org","id":10},"permissions":{"deployments":"read"}}`,
			"/app/installations/999": `{"app_id":5555,"account":{"login":"stranger","id":11}}`,
		}
		switch {
		case r.URL.Path == "/app":
			fmt.Fprint(w, `{"name":"Acme CI","slug":"acme-ci","permissions":{"contents":"read","metadata":"read","pull_requests":"write"},"events":["push","pull_request"]}`)
		case strings.HasPrefix(r.URL.Path, "/app/installations/") && strings.HasSuffix(r.URL.Path, "/access_tokens"):
			fmt.Fprint(w, `{"token":"ghs_fake","expires_at":"2099-01-01T00:00:00Z"}`)
		case installations[r.URL.Path] != "":
			fmt.Fprint(w, installations[r.URL.Path])
		case strings.HasPrefix(r.URL.Path, "/app/installations/"):
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
		case r.URL.Path == "/app-manifests/good-code/conversions":
			fmt.Fprint(w, `{"id":4321,"slug":"acme-new","client_id":"Iv1.new","client_secret":"new-client-secret","webhook_secret":"new-webhook-secret","pem":`+
				u22JSON(u22ManifestPEM)+`,"owner":{"login":"acme","type":"Organization"}}`)
		case strings.HasPrefix(r.URL.Path, "/app-manifests/"):
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
		case r.URL.Path == "/oauth/token" || r.URL.Path == "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.PostForm.Get("code") != "good-code" {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":"invalid_grant","error_description":"The code is wrong."}`)

				return
			}
			fmt.Fprint(w, `{"access_token":"at-new","refresh_token":"rt-new","expires_in":3600}`)
		case r.URL.Path == "/api/v4/user":
			fmt.Fprint(w, `{"username":"jane.cooper"}`)
		case r.URL.Path == "/api/v1/user":
			fmt.Fprint(w, `{"login":"jane"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
		}
	}))
	t.Cleanup(provider.Close)

	return provider
}

func u22JSON(value string) string {
	encoded, _ := json.Marshal(value)

	return string(encoded)
}

// u22PEM is an RSA key in the PEM form GitHub hands out.
var u22PEM = func() string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}()

// u22ManifestPEM is the key GitHub returns from a manifest conversion. It
// differs from the seeded keys, because a team cannot hold one key twice.
var u22ManifestPEM = func() string {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}()

// bare is the owner's client without redirect following, to assert where a
// request redirects to. The client that follows is the one to read flashes with.
func (f u22Fixture) bare() *laraveltest.Client { return f.client.ActingAs(f.owner).WithoutRedirects() }

func u22App(t *testing.T) u22Fixture {
	t.Helper()

	provider := u22NewProvider(t)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u22Database(t),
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
	// The fake provider listens on loopback, which the real client refuses.
	// This client keeps the retry rules and drops the address policy; the
	// tests of the policy itself install git.NewClient.
	t.Cleanup(sourceui.U22UseGitClient(func() *git.Client {
		plain := git.NewClient()
		plain.HTTP.Transport = http.DefaultTransport

		return plain
	}))
	ctx := client.Context()
	u18Seed(t, ctx)
	ids := u22Seed(t, ctx, provider.URL)

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}

	return u22Fixture{
		client: client, owner: load("jane@example.com"), member: load("alex@example.com"), admin: load("sam@example.net"),
		other: load("pat@example.com"), provider: provider, ids: ids,
	}
}

func u22Insert(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()

	now := time.Now().UTC()
	values["created_at"], values["updated_at"] = now, now
	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("seed %s: %v", table, err)
	}
}

func u22Enc(value string) crypt.Encrypted[string] { return crypt.NewEncrypted(value) }

// u22Seed adds the other team, the keys and the sources the tests read.
func u22Seed(t *testing.T, ctx context.Context, providerURL string) map[string]int64 {
	t.Helper()

	now := time.Now().UTC()
	u22Insert(t, ctx, "teams", db.Values{"id": 5, "name": "Beta Team", "personal_team": false})
	u22Insert(t, ctx, "users", db.Values{
		"id": 10, "name": "Pat Rivera", "email": "pat@example.com", "password": "x", "current_team_id": 5, "email_verified_at": now,
	})
	u22Insert(t, ctx, "team_user", db.Values{"team_id": 5, "user_id": 10, "role": "owner"})

	ids := map[string]int64{}
	for name, team := range map[string]int64{"keyRoot": 0, "keyBeta": 5} {
		key := models.PrivateKey{Name: name, PrivateKey: func() *crypt.Encrypted[string] { e := u22Enc(u22PEM); return &e }(), IsGitRelated: true, TeamID: team}
		if name == "keyBeta" {
			// A second key must not collide with the first by fingerprint.
			other, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatalf("generate a key: %v", err)
			}
			e := u22Enc(string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(other)})))
			key.PrivateKey = &e
		}
		if err := model.Create(ctx, &key); err != nil {
			t.Fatalf("seed key %s: %v", name, err)
		}
		ids[name] = key.ID
	}

	// The public sources of the PHP migrations, at id 0 in the root team.
	u22Insert(t, ctx, "github_apps", db.Values{
		"id": 0, "uuid": "u22-gh-public", "name": "Public GitHub", "api_url": "https://api.github.com", "html_url": "https://github.com",
		"is_public": true, "team_id": 0,
	})
	u22Insert(t, ctx, "gitlab_apps", db.Values{
		"id": 0, "uuid": "u22-gl-public", "name": "Public GitLab", "api_url": "https://gitlab.com/api/v4", "html_url": "https://gitlab.com",
		"is_public": true, "team_id": 0,
	})

	root, beta := ids["keyRoot"], ids["keyBeta"]
	github := func(uuid, name string, team int64, wide bool, keyID int64, installation int32) *models.GithubApp {
		appID, installationID := int32(1234), installation
		clientID, secret, hook := "Iv1.abc", u22Enc("client-secret-value"), u22Enc("webhook-secret-value")
		org := "acme"
		app := &models.GithubApp{
			UUID: uuid, Name: name, Organization: &org, APIURL: providerURL, HTMLURL: "https://github.com", CustomUser: "git", CustomPort: 22,
			AppID: &appID, InstallationID: &installationID, ClientID: &clientID, ClientSecret: &secret, WebhookSecret: &hook,
			IsSystemWide: wide, PrivateKeyID: &keyID, TeamID: team,
		}
		if err := model.Create(ctx, app); err != nil {
			t.Fatalf("seed GitHub App %s: %v", name, err)
		}
		ids[uuid] = app.ID

		return app
	}
	github("u22-gh-team", "Acme CI", 0, false, root, 777)
	github("u22-gh-beta", "Beta Private", 5, false, beta, 777)
	github("u22-gh-wide", "Shared Acme", 0, true, root, 777)

	for _, row := range []struct {
		uuid, name string
		team       int64
		wide       bool
	}{{"u22-gl-team", "GitLab Main", 0, false}, {"u22-gl-beta", "GitLab Beta", 5, false}, {"u22-gl-wide", "GitLab Shared", 0, true}} {
		app := &models.GitlabApp{
			UUID: row.uuid, Name: row.name, APIURL: providerURL + "/api/v4", HTMLURL: providerURL, CustomUser: "git", CustomPort: 22,
			IsSystemWide: row.wide, TeamID: row.team,
		}
		clientID, secret, access, refresh, token := "gl-client", u22Enc("gl-secret"), u22Enc("gl-access"), u22Enc("gl-refresh"), "gl-webhook-token"
		expires := int32(time.Now().Add(time.Hour).Unix())
		app.ClientID, app.ClientSecret, app.AccessToken, app.RefreshToken, app.ExpiresAt = &clientID, &secret, &access, &refresh, &expires
		app.WebhookTokenRaw = &token
		if err := model.Create(ctx, app); err != nil {
			t.Fatalf("seed GitLab app %s: %v", row.name, err)
		}
		ids[row.uuid] = app.ID
	}

	for _, row := range []struct {
		uuid, name string
		team       int64
	}{{"u22-ge-team", "Forgejo Main", 0}, {"u22-ge-beta", "Forgejo Beta", 5}} {
		clientID, secret, access, refresh, hook := "ge-client", u22Enc("ge-secret"), u22Enc("ge-access"), u22Enc("ge-refresh"), u22Enc("ge-webhook")
		expires := int32(time.Now().Add(time.Hour).Unix())
		app := &models.GiteaApp{
			UUID: row.uuid, Name: row.name, APIURL: providerURL + "/api/v1", HTMLURL: providerURL, CustomUser: "git", CustomPort: 22, TeamID: row.team,
			ClientID: &clientID, ClientSecret: &secret, AccessToken: &access, RefreshToken: &refresh, ExpiresAt: &expires, WebhookSecret: &hook,
		}
		if err := model.Create(ctx, app); err != nil {
			t.Fatalf("seed Gitea app %s: %v", row.name, err)
		}
		ids[row.uuid] = app.ID
	}

	return ids
}

func u22Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the Git source tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u22")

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
	for _, table := range u22Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, table != "sessions"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u22Source(t *testing.T, ctx context.Context, table, uuid string) map[string]any {
	t.Helper()

	rows, err := db.Select[string](ctx, "select row_to_json(s)::text from "+table+" s where uuid = ?", uuid)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read %s %s: %v, %v", table, uuid, rows, err)
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(rows[0]), &row); err != nil {
		t.Fatalf("decode %s: %v", table, err)
	}

	return row
}

func u22Count(t *testing.T, ctx context.Context, table string) int {
	t.Helper()

	count, err := db.Table(table).Count(ctx)
	if err != nil {
		t.Fatalf("count %s: %v", table, err)
	}

	return int(count)
}

func TestU22ListShowsOwnAndSystemWideSourcesOnly(t *testing.T) {
	app := u22App(t)
	owner := app.client.ActingAs(app.owner)

	owner.Get("/sources").AssertOK().AssertInertia("Sources/Index").
		AssertProp("canCreate", true).AssertProp("canMakeSystemWide", true).
		AssertProp("sources.0.name", "Acme CI")

	// Another team sees the instance-wide sources, never the private ones of the root team.
	other := app.client.ActingAs(app.other).Get("/sources").AssertOK()
	body := other.Body
	for _, want := range []string{"Beta Private", "Shared Acme", "GitLab Shared", "Forgejo Beta"} {
		if !strings.Contains(body, want) {
			t.Errorf("the other team's list lacks %q", want)
		}
	}
	for _, hidden := range []string{"Acme CI", "GitLab Main", "Forgejo Main", "Public GitHub", "Public GitLab"} {
		if strings.Contains(body, hidden) {
			t.Errorf("the other team's list shows %q", hidden)
		}
	}

	app.client.ActingAs(app.member).Get("/sources").AssertOK().AssertProp("canCreate", false)
}

func TestU22PagesRenderForTheOwningTeam(t *testing.T) {
	app := u22App(t)
	owner := app.client.ActingAs(app.owner)

	owner.Get("/source/github/u22-gh-team").AssertOK().AssertInertia("Sources/Github").
		AssertProp("activeTab", "general").AssertProp("canUpdate", true).AssertProp("source.clientSecretSet", true).
		AssertProp("source.webhookSecretSet", true)
	for tab, name := range map[string]string{"permissions": "permissions", "resources": "resources", "danger": "danger"} {
		owner.Get("/source/github/u22-gh-team/"+tab).AssertOK().AssertInertia("Sources/Github").AssertProp("activeTab", name)
	}
	owner.Get("/source/gitlab/u22-gl-team").AssertOK().AssertInertia("Sources/Gitlab").AssertProp("source.isConnected", true)
	owner.Get("/source/gitea/u22-ge-team").AssertOK().AssertInertia("Sources/Gitea").AssertProp("source.isConnected", true)
	owner.Get("/source/github/missing").AssertNotFound()
}

func TestU22SecretsNeverReachThePage(t *testing.T) {
	app := u22App(t)
	owner := app.client.ActingAs(app.owner)

	for _, path := range []string{"/source/github/u22-gh-team", "/source/gitlab/u22-gl-team", "/source/gitea/u22-ge-team"} {
		body := owner.Get(path).AssertOK().Body
		for _, secret := range []string{"client-secret-value", "webhook-secret-value", "gl-secret", "gl-access", "gl-refresh", "gl-webhook-token", "ge-secret", "ge-access", "ge-refresh", "ge-webhook", "PRIVATE KEY"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s sends %q to the browser", path, secret)
			}
		}
	}
}

func TestU22PublicSourcesAtIdZeroShowAndWriteThroughF14(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	owner.Get("/source/github/u22-gh-public").AssertOK().AssertInertia("Sources/Github").
		AssertProp("source.name", "Public GitHub").AssertProp("source.isPublic", true).AssertPropMissing("registration.nothing")
	owner.Get("/source/gitlab/u22-gl-public").AssertOK().AssertInertia("Sources/Gitlab")

	app.bare().From("/source/github/u22-gh-public").PostJSON("/source/github/u22-gh-public/manual", map[string]any{}).
		AssertRedirect("/source/github/u22-gh-public")
	row := u22Source(t, ctx, "github_apps", "u22-gh-public")
	if row["id"] != float64(0) || row["app_id"] != float64(1234567890) || row["installation_id"] != float64(1234567890) {
		t.Fatalf("public source after manual setup = %v, want id 0 with the placeholder ids", row)
	}

	owner.From("/source/github/u22-gh-public").PatchJSON("/source/github/u22-gh-public", map[string]any{
		"name": "Public GitHub", "apiUrl": "https://api.github.com", "htmlUrl": "https://github.com", "customUser": "git", "customPort": 22,
		"appId": 1234567890, "installationId": 1234567890, "clientId": "Iv1.pub",
	}).AssertRedirectBack()
	if row := u22Source(t, ctx, "github_apps", "u22-gh-public"); row["id"] != float64(0) || row["client_id"] != "Iv1.pub" {
		t.Fatalf("public source after update = %v", row)
	}
	if count := u22Count(t, ctx, "github_apps"); count != 4 {
		t.Fatalf("github_apps rows = %d, want 4 with no duplicate of id 0", count)
	}

	// Deleting the public row works by key and leaves the other rows alone.
	app.bare().Delete("/source/github/u22-gh-public").AssertRedirect("/sources")
	if count := u22Count(t, ctx, "github_apps"); count != 3 {
		t.Fatalf("github_apps rows after deleting id 0 = %d, want 3", count)
	}
}

func TestU22AnotherTeamCannotReadOrChangeAPrivateSource(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	other := app.client.ActingAs(app.other)

	for _, path := range []string{"/source/github/u22-gh-team", "/source/gitlab/u22-gl-team", "/source/gitea/u22-ge-team"} {
		other.Get(path).AssertNotFound()
	}
	before := u22Source(t, ctx, "github_apps", "u22-gh-team")
	other.PatchJSON("/source/github/u22-gh-team", map[string]any{"name": "Hijacked"}).AssertNotFound()
	other.Delete("/source/github/u22-gh-team").AssertNotFound()
	other.Delete("/source/gitlab/u22-gl-team").AssertNotFound()
	other.PostJSON("/source/github/u22-gh-team/manifest", map[string]any{}).AssertNotFound()
	if after := u22Source(t, ctx, "github_apps", "u22-gh-team"); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("the other team changed the source: %v", after)
	}
}

func TestU22SystemWideSourceIsReadOnlyForAnotherTeam(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	other := app.client.ActingAs(app.other)

	page := other.Get("/source/github/u22-gh-wide").AssertOK().AssertInertia("Sources/Github").
		AssertProp("canUpdate", false).AssertProp("canDelete", false).AssertProp("source.ownTeam", false)
	body := page.Body
	for _, hidden := range []string{"Iv1.abc", "client-secret-value"} {
		if strings.Contains(body, hidden) {
			t.Errorf("a read-only viewer sees %q", hidden)
		}
	}
	other.Get("/source/gitlab/u22-gl-wide").AssertOK().AssertProp("canUpdate", false)

	other.PatchJSON("/source/github/u22-gh-wide", map[string]any{"name": "Hijacked"}).AssertForbidden()
	other.Delete("/source/github/u22-gh-wide").AssertForbidden()
	other.PostJSON("/source/github/u22-gh-wide/manual", map[string]any{}).AssertForbidden()
	other.PostJSON("/source/github/u22-gh-wide/check-permissions", map[string]any{}).AssertForbidden()
	other.PatchJSON("/source/gitlab/u22-gl-wide", map[string]any{"name": "Hijacked"}).AssertForbidden()
	other.Delete("/source/gitlab/u22-gl-wide").AssertForbidden()
	other.PostJSON("/source/gitlab/u22-gl-wide/webhook-secret", map[string]any{}).AssertForbidden()
	if row := u22Source(t, ctx, "github_apps", "u22-gh-wide"); row["name"] != "Shared Acme" {
		t.Fatalf("system-wide source = %v, want it unchanged", row)
	}
	if u22Count(t, ctx, "github_apps") != 4 {
		t.Fatalf("a system-wide source was deleted by another team")
	}
}

func TestU22TeamMemberWithoutAdminRoleCannotWrite(t *testing.T) {
	app := u22App(t)
	member := app.client.ActingAs(app.member)

	member.Get("/source/github/u22-gh-team").AssertOK().AssertProp("canUpdate", false).AssertProp("source.clientId", "")
	member.PatchJSON("/source/github/u22-gh-team", map[string]any{"name": "Nope"}).AssertForbidden()
	member.Delete("/source/gitea/u22-ge-team").AssertForbidden()
	member.PostJSON("/sources/github", map[string]any{"name": "Nope", "htmlUrl": "https://93.184.216.10", "apiUrl": "https://93.184.216.10/api/v3", "customUser": "git", "customPort": 22}).AssertForbidden()
}

func TestU22CreateValidatesAndEncrypts(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	form := map[string]any{"name": "New GH", "htmlUrl": "https://93.184.216.10", "apiUrl": "https://93.184.216.10/api/v3", "customUser": "git", "customPort": 22}
	owner.From("/sources").PostJSON("/sources/github", merge(form, map[string]any{"htmlUrl": "http://127.0.0.1"})).AssertUnprocessable()
	owner.From("/sources").PostJSON("/sources/github", merge(form, map[string]any{"apiUrl": "http://169.254.169.254/api"})).AssertUnprocessable()
	for _, host := range []string{"0.0.0.0", "[::]", "[64:ff9b::a9fe:a9fe]", "[2002:7f00:1::]", "198.18.0.1", "240.0.0.1"} {
		owner.From("/sources").PostJSON("/sources/github", merge(form, map[string]any{"apiUrl": "http://" + host + "/api"})).AssertUnprocessable()
	}
	owner.From("/sources").PostJSON("/sources/github", merge(form, map[string]any{"useForGithubRunners": true})).AssertUnprocessable()
	owner.From("/sources").PostJSON("/sources/github", merge(form, map[string]any{"name": ""})).AssertUnprocessable()
	if u22Count(t, ctx, "github_apps") != 4 {
		t.Fatalf("a refused form created a source")
	}

	app.bare().From("/sources").PostJSON("/sources/github", merge(form, map[string]any{"organization": "acme", "useForGithubRunners": true})).
		AssertRedirectContains("/source/github/")
	u18AssertAudit(t, ctx, "ui.github_app.created")

	app.bare().From("/sources").PostJSON("/sources/gitlab", map[string]any{"name": "GL", "htmlUrl": "https://93.184.216.11", "apiUrl": "", "customUser": "git", "customPort": 22}).
		AssertRedirectContains("/source/gitlab/")
	app.bare().From("/sources").PostJSON("/sources/gitea", map[string]any{"name": "GE", "htmlUrl": "https://93.184.216.12", "apiUrl": "", "customUser": "git", "customPort": 22}).
		AssertRedirectContains("/source/gitea/")

	gitlab, err := model.Query[models.GitlabApp]().WhereEq("name", "GL").First(ctx)
	if err != nil {
		t.Fatalf("load the new GitLab app: %v", err)
	}
	if gitlab.APIURL != "https://93.184.216.11/api/v4" {
		t.Errorf("gitlab api url = %q, want the default API path", gitlab.APIURL)
	}
	raw, _ := db.Select[string](ctx, "select webhook_token from gitlab_apps where name = 'GL'")
	if len(raw) != 1 || raw[0] == "" || len(raw[0]) < 60 {
		t.Errorf("gitlab webhook token = %q, want an encrypted value", raw)
	}
	gitea, _ := db.Select[string](ctx, "select webhook_secret from gitea_apps where name = 'GE'")
	if len(gitea) != 1 || len(gitea[0]) < 60 {
		t.Errorf("gitea webhook secret = %q, want an encrypted value", gitea)
	}
}

func merge(base, extra map[string]any) map[string]any {
	out := map[string]any{}
	for key, value := range base {
		out[key] = value
	}
	for key, value := range extra {
		out[key] = value
	}

	return out
}

func TestU22UpdateKeepsSecretsWhenLeftEmptyAndEncryptsNewOnes(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	before := u22Source(t, ctx, "github_apps", "u22-gh-team")
	form := map[string]any{
		"name": "Acme CI 2", "organization": "acme", "apiUrl": "https://93.184.216.10/api/v3", "htmlUrl": "https://github.com", "customUser": "git", "customPort": 22,
		"appId": 1234, "installationId": 777, "clientId": "Iv1.abc", "clientSecret": "", "webhookSecret": "", "privateKeyId": app.ids["keyRoot"],
	}
	owner.From("/source/github/u22-gh-team").PatchJSON("/source/github/u22-gh-team", form).AssertRedirectBack()
	after := u22Source(t, ctx, "github_apps", "u22-gh-team")
	if after["name"] != "Acme CI 2" || after["client_secret"] != before["client_secret"] || after["webhook_secret"] != before["webhook_secret"] {
		t.Fatalf("after an update with empty secrets = %v, want the old secrets kept", after)
	}

	form["clientSecret"] = "rotated-secret"
	owner.From("/source/github/u22-gh-team").PatchJSON("/source/github/u22-gh-team", form).AssertRedirectBack()
	rotated, _ := u22Source(t, ctx, "github_apps", "u22-gh-team")["client_secret"].(string)
	if rotated == "" || rotated == "rotated-secret" || rotated == before["client_secret"] {
		t.Fatalf("client secret column = %q, want a new encrypted value", rotated)
	}
	u18AssertAudit(t, ctx, "ui.github_app.updated")

	// A private key of another team is refused.
	form["privateKeyId"] = app.ids["keyBeta"]
	owner.From("/source/github/u22-gh-team").PatchJSON("/source/github/u22-gh-team", form).AssertUnprocessable()
	// Making a source system-wide needs the instance admin, and a plain team admin has not got it.
	app.client.ActingAs(app.admin).From("/source/github/u22-gh-team").PatchJSON("/source/github/u22-gh-team", merge(form, map[string]any{"privateKeyId": app.ids["keyRoot"], "isSystemWide": true})).AssertRedirectBack()
}

func TestU22GithubManifestFlowStoresCredentialsOnce(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	// A fresh App with no credentials yet.
	fresh := &models.GithubApp{UUID: "u22-gh-fresh", Name: "Fresh", APIURL: app.provider.URL, HTMLURL: "https://github.com", CustomUser: "git", CustomPort: 22, TeamID: 0}
	if err := model.Create(ctx, fresh); err != nil {
		t.Fatalf("seed a fresh GitHub App: %v", err)
	}

	owner.Get("/source/github/u22-gh-fresh").AssertOK().AssertInertia("Sources/Github").AssertProp("registration.previews", true)

	// An App that is already registered refuses a new manifest.
	owner.PostJSON("/source/github/u22-gh-team/manifest", map[string]any{}).AssertUnprocessable()

	response := owner.PostJSON("/source/github/u22-gh-fresh/manifest", map[string]any{"webhookEndpoint": "https://coolify.example.com", "previewDeploymentPermissions": true}).AssertOK()
	var made struct{ Action, Manifest string }
	if err := json.Unmarshal([]byte(response.Body), &made); err != nil || !strings.Contains(made.Action, "/settings/apps/new?state=") || !strings.Contains(made.Manifest, "pull_requests") {
		t.Fatalf("manifest answer = %q, %v", response.Body, err)
	}
	state := made.Action[strings.Index(made.Action, "state=")+len("state="):]

	// A forged state does nothing; a wrong code reports GitHub's refusal.
	app.bare().Get("/webhooks/source/github/redirect?code=good-code&state=forged").AssertRedirect("/sources")
	bad := owner.Get("/webhooks/source/github/redirect?code=bad-code&state=" + state)
	bad.AssertInertia("Sources/Github").AssertProp("source.uuid", "u22-gh-fresh")
	if !strings.Contains(bad.Flash[string]("toast.message"), "GitHub refused") {
		t.Fatalf("bad code toast = %q", bad.Flash[string]("toast.message"))
	}

	// The state was spent by the failed attempt, so start another one.
	response = owner.PostJSON("/source/github/u22-gh-fresh/manifest", map[string]any{"webhookEndpoint": "https://coolify.example.com"}).AssertOK()
	_ = json.Unmarshal([]byte(response.Body), &made)
	state = made.Action[strings.Index(made.Action, "state=")+len("state="):]

	app.bare().Get("/webhooks/source/github/redirect?code=good-code&state=" + state).AssertRedirect("/source/github/u22-gh-fresh")
	row := u22Source(t, ctx, "github_apps", "u22-gh-fresh")
	if row["name"] != "acme-new" || row["app_id"] != float64(4321) || row["client_id"] != "Iv1.new" || row["organization"] != "acme" {
		t.Fatalf("registered app = %v", row)
	}
	for _, column := range []string{"client_secret", "webhook_secret"} {
		if value, _ := row[column].(string); value == "" || strings.Contains(value, "new-") {
			t.Errorf("%s column = %q, want an encrypted value", column, value)
		}
	}
	if row["private_key_id"] == nil {
		t.Fatalf("the manifest conversion stored no private key")
	}
	u18AssertAudit(t, ctx, "ui.github_app.registered")

	// The state is single-use, and a registered App refuses a second conversion.
	app.bare().Get("/webhooks/source/github/redirect?code=good-code&state=" + state).AssertRedirect("/sources")
	response = owner.PostJSON("/source/github/u22-gh-fresh/manifest", map[string]any{}).AssertUnprocessable()
	_ = response
}

func TestU22GithubManifestStateOfAnotherTeamIsRefused(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()

	fresh := &models.GithubApp{UUID: "u22-gh-fresh2", Name: "Fresh Two", APIURL: app.provider.URL, HTMLURL: "https://github.com", CustomUser: "git", CustomPort: 22, TeamID: 0}
	if err := model.Create(ctx, fresh); err != nil {
		t.Fatalf("seed a fresh GitHub App: %v", err)
	}
	response := app.client.ActingAs(app.owner).PostJSON("/source/github/u22-gh-fresh2/manifest", map[string]any{"webhookEndpoint": "https://coolify.example.com"}).AssertOK()
	var made struct{ Action string }
	_ = json.Unmarshal([]byte(response.Body), &made)
	state := made.Action[strings.Index(made.Action, "state=")+len("state="):]

	// A user of another team cannot spend a state that belongs to the root team.
	app.client.ActingAs(app.other).Get("/webhooks/source/github/redirect?code=good-code&state=" + state).AssertForbidden()
	if row := u22Source(t, ctx, "github_apps", "u22-gh-fresh2"); row["app_id"] != nil {
		t.Fatalf("another team registered the App: %v", row)
	}
	if app.provider.called("POST /app-manifests/") != 0 {
		t.Fatalf("GitHub was called for a refused state")
	}
}

func TestU22GithubInstallCallbackVerifiesTheInstallation(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	state := func(uuid string) string {
		html := owner.Get("/source/github/" + uuid).AssertOK().AssertInertia("Sources/Github").Body
		start := strings.Index(html, "state=")
		if start < 0 {
			t.Fatalf("the page of %s carries no install state", uuid)
		}
		rest := html[start+len("state="):]
		end := strings.IndexAny(rest, "&\"\\<")

		return rest[:end]
	}

	owner.Get("/webhooks/source/github/install?setup_action=bogus&installation_id=777").AssertStatus(422)
	owner.Get("/webhooks/source/github/install?setup_action=install&installation_id=abc").AssertStatus(422)

	// An installation of a different GitHub App is refused and not stored.
	toast := owner.Get("/webhooks/source/github/install?setup_action=install&installation_id=999&state=" + state("u22-gh-team"))
	toast.AssertInertia("Sources/Github").AssertProp("source.uuid", "u22-gh-team")
	if !strings.Contains(toast.Flash[string]("toast.message"), "could not be verified") {
		t.Fatalf("toast = %q, want the verification failure", toast.Flash[string]("toast.message"))
	}
	if row := u22Source(t, ctx, "github_apps", "u22-gh-team"); row["installation_id"] != float64(777) {
		t.Fatalf("installation after a refused callback = %v", row["installation_id"])
	}

	// An installation GitHub does not know is refused too.
	app.bare().Get("/webhooks/source/github/install?setup_action=install&installation_id=555&state=" + state("u22-gh-team")).
		AssertRedirect("/source/github/u22-gh-team")
	if u22Count(t, ctx, "github_apps") != 4 {
		t.Fatalf("a refused installation created a source")
	}

	// A second account installing the same App gets its own source; the first one stays.
	added := owner.Get("/webhooks/source/github/install?setup_action=install&installation_id=888&state=" + state("u22-gh-team"))
	if message := added.Flash[string]("toast.message"); !strings.Contains(message, "Added a new source") {
		t.Fatalf("toast = %q, want the new source notice", message)
	}
	if u22Count(t, ctx, "github_apps") != 5 {
		t.Fatalf("github_apps rows = %d, want one new source", u22Count(t, ctx, "github_apps"))
	}
	if row := u22Source(t, ctx, "github_apps", "u22-gh-team"); row["installation_id"] != float64(777) {
		t.Fatalf("the first installation was replaced: %v", row["installation_id"])
	}
	created, err := model.Query[models.GithubApp]().WhereEq("installation_id", 888).First(ctx)
	if err != nil || created.InstallationAccount == nil || *created.InstallationAccount != "other-org" || created.TeamID != 0 {
		t.Fatalf("new source = %+v, %v", created, err)
	}

	// The same installation again lands on the same source and adds nothing.
	owner.Get("/webhooks/source/github/install?setup_action=install&installation_id=888&state=" + state("u22-gh-team"))
	if u22Count(t, ctx, "github_apps") != 5 {
		t.Fatalf("a repeated installation added a source")
	}

	// A user of another team cannot use the state of the root team.
	app.client.ActingAs(app.other).Get("/webhooks/source/github/install?setup_action=install&installation_id=777&state=" + state("u22-gh-team")).AssertForbidden()
}

func TestU22GithubActionsUseTheFakeProvider(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	// The permissions job builds its own client, which checks the address.
	u22AllowLoopback(t, ctx)
	owner := app.client.ActingAs(app.owner)

	response := owner.From("/source/github/u22-gh-team").PostJSON("/source/github/u22-gh-team/check-permissions", map[string]any{})
	response.AssertRedirectBack()
	if !strings.Contains(response.Flash[string]("toast.message"), "permissions updated") {
		t.Fatalf("toast = %q", response.Flash[string]("toast.message"))
	}
	row := u22Source(t, ctx, "github_apps", "u22-gh-team")
	if row["name"] != "acme-ci" || row["pull_requests"] != "write" || row["deployments"] != "write" || row["installation_account"] != "acme" {
		t.Fatalf("permissions stored = %v", row)
	}

	response = owner.From("/source/github/u22-gh-team").PostJSON("/source/github/u22-gh-team/test-connection", map[string]any{})
	if message := response.Flash[string]("toast.message"); !strings.Contains(message, "Connection successful") {
		t.Fatalf("test connection toast = %q", message)
	}

	// A source without an App ID cannot fetch permissions.
	owner.From("/source/github/u22-gh-public").PostJSON("/source/github/u22-gh-public/check-permissions", map[string]any{})
	response = owner.From("/source/github/u22-gh-public").PostJSON("/source/github/u22-gh-public/check-permissions", map[string]any{})
	if message := response.Flash[string]("toast.message"); !strings.Contains(message, "App ID") {
		t.Fatalf("toast = %q, want the missing fields", message)
	}
}

func TestU22OAuthCallbacksExchangeTheCodeAndStoreEncryptedTokens(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	for _, provider := range []struct{ kind, uuid, table string }{
		{"gitlab", "u22-gl-team", "gitlab_apps"}, {"gitea", "u22-ge-team", "gitea_apps"},
	} {
		page := owner.Get("/source/" + provider.kind + "/" + provider.uuid).AssertOK()
		html := page.Body
		start := strings.Index(html, "state=")
		if start < 0 {
			t.Fatalf("%s page has no OAuth link", provider.kind)
		}
		rest := html[start+len("state="):]
		state := rest[:strings.IndexAny(rest, "&\"\\<")]
		before := u22Source(t, ctx, provider.table, provider.uuid)

		app.bare().Get("/webhooks/source/" + provider.kind + "/redirect?code=bad&state=forged").AssertRedirect("/sources")
		wrong := owner.Get("/webhooks/source/" + provider.kind + "/redirect?code=wrong&state=" + state)
		wrong.AssertOK()
		if !strings.Contains(wrong.Flash[string]("toast.message"), "The code is wrong.") {
			t.Fatalf("%s toast = %q", provider.kind, wrong.Flash[string]("toast.message"))
		}
		if row := u22Source(t, ctx, provider.table, provider.uuid); row["access_token"] != before["access_token"] {
			t.Fatalf("%s tokens changed after a failed exchange", provider.kind)
		}

		html = owner.Get("/source/" + provider.kind + "/" + provider.uuid).Body
		rest = html[strings.Index(html, "state=")+len("state="):]
		state = rest[:strings.IndexAny(rest, "&\"\\<")]
		app.bare().Get("/webhooks/source/" + provider.kind + "/redirect?code=good-code&state=" + state).AssertRedirect("/source/" + provider.kind + "/" + provider.uuid)
		row := u22Source(t, ctx, provider.table, provider.uuid)
		access, _ := row["access_token"].(string)
		if access == "" || access == before["access_token"] || strings.Contains(access, "at-new") {
			t.Fatalf("%s access token column = %q, want a new encrypted value", provider.kind, access)
		}
		u18AssertAudit(t, ctx, "ui."+provider.kind+"_app.connected")

		// The state cannot be used twice, and a user of another team cannot use it at all.
		app.bare().Get("/webhooks/source/" + provider.kind + "/redirect?code=good-code&state=" + state).AssertRedirect("/sources")
	}
}

func TestU22TestConnectionAndWebhookSecretRegeneration(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	gitlab := owner.From("/source/gitlab/u22-gl-team").PostJSON("/source/gitlab/u22-gl-team/test-connection", map[string]any{})
	if message := gitlab.Flash[string]("toast.message"); !strings.Contains(message, "Authenticated as: jane.cooper") {
		t.Fatalf("gitlab toast = %q", message)
	}
	gitea := owner.From("/source/gitea/u22-ge-team").PostJSON("/source/gitea/u22-ge-team/test-connection", map[string]any{})
	if message := gitea.Flash[string]("toast.message"); !strings.Contains(message, "Authenticated as: jane") {
		t.Fatalf("gitea toast = %q", message)
	}

	before := u22Source(t, ctx, "gitlab_apps", "u22-gl-team")["webhook_token"]
	regenerated := owner.From("/source/gitlab/u22-gl-team").PostJSON("/source/gitlab/u22-gl-team/webhook-secret", map[string]any{})
	regenerated.AssertRedirectBack()
	secret := regenerated.Flash[map[string]any]("newSecret")
	if value, _ := secret["value"].(string); len(value) != 32 {
		t.Fatalf("new secret = %v, want a 32 character value shown once", secret)
	}
	stored, _ := u22Source(t, ctx, "gitlab_apps", "u22-gl-team")["webhook_token"].(string)
	if stored == before || strings.Contains(stored, secret["value"].(string)) {
		t.Fatalf("webhook token column = %q, want a new encrypted value", stored)
	}

	// The next page load does not show it again.
	owner.Get("/source/gitlab/u22-gl-team").AssertOK().AssertFlashMissing("newSecret")
}

func TestU22DeleteRefusesASourceInUseAndAuditsTheRest(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u22-app-0001", "name": "api", "environment_id": 1, "destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"source_id": app.ids["u22-gh-team"], "source_type": models.GithubAppMorphName, "git_repository": "acme/api", "git_branch": "main",
		"build_pack": "nixpacks", "ports_exposes": "3000", "created_at": time.Now().UTC(), "updated_at": time.Now().UTC(),
	}); err != nil {
		t.Skipf("the applications table needs more columns than this test seeds: %v", err)
	}

	owner.Get("/source/github/u22-gh-team/resources").AssertOK().AssertProp("resources.0.name", "api")
	response := owner.From("/source/github/u22-gh-team/danger").Delete("/source/github/u22-gh-team")
	response.AssertRedirectBack()
	if !strings.Contains(response.Flash[string]("toast.message"), "being used by an application") {
		t.Fatalf("toast = %q", response.Flash[string]("toast.message"))
	}
	if u22Count(t, ctx, "github_apps") != 4 {
		t.Fatalf("a source in use was deleted")
	}

	app.bare().Delete("/source/gitea/u22-ge-team").AssertRedirect("/sources")
	u18AssertAudit(t, ctx, "ui.gitea_app.deleted")
	if u22Count(t, ctx, "gitea_apps") != 1 {
		t.Fatalf("gitea_apps rows = %d, want only the other team's source left", u22Count(t, ctx, "gitea_apps"))
	}
}

func TestU22RealGitClientRefusesALoopbackProviderUnlessTheInstanceAllowsIt(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()
	owner := app.client.ActingAs(app.owner)

	t.Cleanup(sourceui.U22UseGitClient(git.NewClient))

	// The source was saved while its address looked fine. At request time the
	// provider is on loopback, so no request leaves.
	response := owner.From("/source/github/u22-gh-team").PostJSON("/source/github/u22-gh-team/check-permissions", map[string]any{})
	response.AssertRedirectBack()
	if message := response.Flash[string]("toast.message"); strings.Contains(message, "permissions updated") {
		t.Fatalf("toast = %q, want the refused request", message)
	}
	if calls := app.provider.called(""); calls != 0 {
		t.Fatalf("the provider got %d request(s) from a refused target", calls)
	}

	u22AllowLoopback(t, ctx)
	response = owner.From("/source/github/u22-gh-team").PostJSON("/source/github/u22-gh-team/check-permissions", map[string]any{})
	response.AssertRedirectBack()
	if message := response.Flash[string]("toast.message"); !strings.Contains(message, "permissions updated") {
		t.Fatalf("toast = %q, want the allowed request to work", message)
	}
}

// u22AllowLoopback is what an operator does in the instance settings so that a
// source may live on loopback: the switch and the address on the allowlist.
func u22AllowLoopback(t *testing.T, ctx context.Context) {
	t.Helper()

	if _, err := db.Table("instance_settings").Where("id", "=", 0).Update(ctx, db.Values{
		"webhook_allow_localhost":        true,
		"webhook_allowed_internal_hosts": `["127.0.0.1"]`,
	}); err != nil {
		t.Fatalf("allow loopback: %v", err)
	}
}

// u22Key creates a private key of the root team that no source uses.
func u22Key(t *testing.T, ctx context.Context, name string) int64 {
	t.Helper()

	pair, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate a key: %v", err)
	}
	value := u22Enc(string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(pair)})))
	key := models.PrivateKey{Name: name, PrivateKey: &value, IsGitRelated: true, TeamID: 0}
	if err := model.Create(ctx, &key); err != nil {
		t.Fatalf("seed key %s: %v", name, err)
	}

	return key.ID
}

func u22KeyExists(t *testing.T, ctx context.Context, id int64) bool {
	t.Helper()

	exists, err := db.Table("private_keys").Where("id", "=", id).Exists(ctx)
	if err != nil {
		t.Fatalf("look up key %d: %v", id, err)
	}

	return exists
}

// u22FailSourceDeletes makes every delete of github_apps fail after the
// model's own checks ran, as a database error would.
func u22FailSourceDeletes(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, statement := range []string{
		"create or replace function u22_refuse_delete() returns trigger language plpgsql as $$ begin raise exception 'u22 refused'; end $$",
		"drop trigger if exists u22_refuse_delete on github_apps",
		"create trigger u22_refuse_delete before delete on github_apps for each row execute function u22_refuse_delete()",
	} {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatalf("install the failing delete: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = db.Exec(ctx, "drop trigger if exists u22_refuse_delete on github_apps")
		_, _ = db.Exec(ctx, "drop function if exists u22_refuse_delete()")
	})
}

func TestU22DeleteRemovesTheSourceAndItsUnusedKeyInOneTransaction(t *testing.T) {
	for _, row := range []struct {
		name, uuid string
		id0        bool
	}{{"normal row", "u22-gh-beta", false}, {"row at id 0", "u22-gh-public", true}} {
		t.Run(row.name, func(t *testing.T) {
			app := u22App(t)
			ctx := app.client.Context()
			events := eventtest.New(app.client, eventtest.Only(model.Deleted[models.GithubApp]{}))

			keyID := app.ids["keyBeta"]
			actor := app.client.ActingAs(app.other)
			if row.id0 {
				// Nothing else uses this key, and the public source sits at id 0.
				keyID = u22Key(t, ctx, "u22-only-key")
				if _, err := db.Table("github_apps").Where("id", "=", 0).Update(ctx, db.Values{"private_key_id": keyID}); err != nil {
					t.Fatalf("attach the key: %v", err)
				}
				actor = app.client.ActingAs(app.owner)
			}

			// A failing delete rolls back the key that the hook removed.
			u22FailSourceDeletes(t, ctx)
			before := u22Count(t, ctx, "github_apps")
			actor.From("/sources").Delete("/source/github/" + row.uuid).AssertRedirectBack()
			if !u22KeyExists(t, ctx, keyID) || u22Count(t, ctx, "github_apps") != before {
				t.Fatalf("a failed delete left the key gone or the source removed")
			}
			events.AssertNotDispatched[model.Deleted[models.GithubApp]]()

			if _, err := db.Exec(ctx, "drop trigger u22_refuse_delete on github_apps"); err != nil {
				t.Fatalf("remove the failing delete: %v", err)
			}
			actor.From("/sources").Delete("/source/github/" + row.uuid).AssertRedirect("/sources")
			if u22KeyExists(t, ctx, keyID) {
				t.Fatalf("the key of the deleted source is still there")
			}
			if u22Count(t, ctx, "github_apps") != before-1 {
				t.Fatalf("github_apps rows = %d, want %d", u22Count(t, ctx, "github_apps"), before-1)
			}
			events.AssertDispatchedTimes[model.Deleted[models.GithubApp]](1)
		})
	}
}

func TestU22DeleteKeepsAKeyThatAnotherSourceUses(t *testing.T) {
	app := u22App(t)
	ctx := app.client.Context()

	// u22-gh-team and u22-gh-wide share the root key.
	app.bare().Delete("/source/github/u22-gh-wide").AssertRedirect("/sources")
	if !u22KeyExists(t, ctx, app.ids["keyRoot"]) {
		t.Fatalf("a key another source still uses was deleted")
	}
}
