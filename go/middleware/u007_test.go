package middleware_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/bootstrap"
	"app/middleware"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U0-07 gate: the web middleware that the PHP kernel adds
// besides auth, sessions, and teams.

func TestU007MaintenanceBlocksExceptWebhooksAndHealth(t *testing.T) {
	f := newU007Fixture(t)

	u007PutMaintenance(t, f.client.Context(), map[string]any{"retry": 60})

	f.client.Get("/u007/hello").
		AssertServiceUnavailable().
		AssertHeader("Retry-After", "60")
	f.client.Get("/webhooks/u007").AssertOK()
	f.client.Get("/api/health").AssertOK()

	u007ForgetMaintenance(t, f.client.Context())
	f.client.Get("/u007/hello").AssertOK()
}

func TestU007MaintenanceSecretSetsTheBypassCookie(t *testing.T) {
	f := newU007Fixture(t)
	u007PutMaintenance(t, f.client.Context(), map[string]any{"secret": "let-me-in"})

	f.client.Get("/u007/hello").AssertServiceUnavailable()
	f.client.Get("/let-me-in").
		AssertRedirect("/").
		AssertCookiePresent("laravel_maintenance")
	f.client.Get("/u007/hello").AssertOK()
}

func TestU007MaintenanceRedirectsToItsTarget(t *testing.T) {
	f := newU007Fixture(t)
	u007PutMaintenance(t, f.client.Context(), map[string]any{"redirect": "/status", "except": []any{"status"}})

	f.client.Get("/u007/hello").AssertRedirect("/status")
	f.client.Get("/status").AssertOK()
}

func TestU007MaintenanceReadsTheDownFile(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(base+"/storage/framework", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base+"/storage/framework/down", []byte(`{"retry":120}`), 0o644); err != nil {
		t.Fatal(err)
	}

	client := u007App(t, map[string]string{
		"APP_BASE_PATH":          base,
		"APP_MAINTENANCE_DRIVER": "file",
	})

	client.Get("/u007/hello").
		AssertServiceUnavailable().
		AssertHeader("Retry-After", "120")
}

func TestU007MaintenanceReadsThePHPRedisFlag(t *testing.T) {
	f := newU007FixtureWith(t, map[string]string{
		"APP_MAINTENANCE_STORE": "redis",
		"CACHE_PREFIX":          "u007_cache_",
		"REDIS_CACHE_DB":        "1",
	})

	ctx := f.client.Context()
	client := redis.Connection(ctx, "cache")
	if err := client.Ping(ctx).Err(); err != nil {
		t.Skipf("no Redis for the maintenance flag: %v", err)
	}

	key := "u007_cache_illuminate:foundation:down"
	if err := client.Set(ctx, key, `a:1:{s:5:"retry";i:90;}`, time.Minute).Err(); err != nil {
		t.Fatalf("write the PHP flag: %v", err)
	}
	t.Cleanup(func() { _ = client.Del(context.Background(), key).Err() })

	f.client.Get("/u007/hello").
		AssertServiceUnavailable().
		AssertHeader("Retry-After", "90")
}

func TestU007CSRFExemptsWebhooksAndKeepsPasswordsUntrimmed(t *testing.T) {
	f := newU007Fixture(t)

	// A cross-site post needs the token; the test client sends same-origin by
	// default, which the middleware trusts.
	f.client.WithHeader("Sec-Fetch-Site", "cross-site").
		Post("/u007/trim", url.Values{"name": {"  Jane  "}, "value": {"  keep  "}}).
		AssertStatus(419)

	f.client.WithHeader("Sec-Fetch-Site", "cross-site").
		Post("/webhooks/u007", nil).
		AssertOK()

	f.client.Post("/u007/trim", url.Values{"name": {"  Jane  "}, "value": {"  keep  "}}).
		AssertOK().
		AssertSee("Jane|  keep  ")
}

func TestU007TrustsForwardedHeaders(t *testing.T) {
	f := newU007Fixture(t)

	f.client.Get("/u007/scheme").AssertSee("http://")
	f.client.WithHeader("X-Forwarded-Proto", "https").Get("/u007/scheme").AssertSee("https://")
}

func TestU007PlainHTTPGetsItsOwnCookieNames(t *testing.T) {
	f := newU007FixtureWith(t, map[string]string{"SESSION_HTTP_COOKIE_NAMES": "true"})

	f.client.Get("/u007/hello").
		AssertOK().
		AssertCookiePresent("coolify_session_http").
		AssertCookieMissing("coolify_session").
		AssertCookiePresent("XSRF-TOKEN-HTTP").
		AssertCookieMissing("XSRF-TOKEN")

	// The next requests send the HTTP name the browser stored, and the session
	// middleware must still find the same session.
	f.client.Post("/u007/session/set", nil).AssertSee("set")
	f.client.Get("/u007/session").AssertSee("kept")
	f.client.Get("/u007/session").AssertSee("kept")

	secure := u007App(t, map[string]string{
		"SESSION_HTTP_COOKIE_NAMES": "true",
		"SESSION_SECURE_COOKIE":     "true",
	})
	secure.Get("/u007/hello").
		AssertCookiePresent("coolify_session").
		AssertCookieMissing("coolify_session_http")
}

func TestU007ServerTimingReportsTheRequest(t *testing.T) {
	f := newU007FixtureWith(t, map[string]string{"SERVER_TIMING_ENABLED": "true"})

	res := f.client.Get("/u007/html").AssertOK()
	res.AssertHeaderContains("Server-Timing", `app;desc="Total";dur=`)
	res.AssertHeaderContains("Server-Timing", `queries;desc="Query count";dur=`)
	res.AssertHeaderPresent("X-Debug-Memory-MB")
	res.AssertHeader("X-Debug-Query-Count", "0")
	res.AssertHeader("X-Debug-Html-Bytes", fmt.Sprint(len("<html><body>u007</body></html>")))

	off := u007App(t, map[string]string{"SERVER_TIMING_ENABLED": "false"})
	off.Get("/u007/html").AssertHeaderMissing("Server-Timing")
}

func TestU007TerminalNeedsAnAdminOrOwner(t *testing.T) {
	f := newU007Fixture(t)

	for name, test := range map[string]struct {
		role   string
		status int
	}{
		"owner":  {role: "owner", status: 200},
		"admin":  {role: "admin", status: 200},
		"member": {role: "member", status: 403},
	} {
		t.Run(name, func(t *testing.T) {
			user, team := f.actor(test.role, "")

			f.client.ActingAs(user).
				WithSession(map[string]any{"currentTeam": map[string]any{"id": team}}).
				Get("/u007/terminal").
				AssertStatus(test.status)
		})
	}

	u007App(t, nil).Get("/u007/terminal").AssertUnauthorized()
}

func TestU007CreateNeedsWriteAccess(t *testing.T) {
	f := newU007Fixture(t)
	owner, team := f.actor("owner", "")

	f.client.ActingAs(owner).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": team}}).
		Get("/u007/create").
		AssertOK()

	member, memberTeam := f.actor("member", `[{"scope":"team","levels":["read"]}]`)
	f.client.ActingAs(member).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": memberTeam}}).
		Get("/u007/create").
		AssertForbidden()

	// An environment of another team passes through, as the PHP page redirects
	// to the dashboard itself.
	_, otherTeam := f.actor("owner", "")
	otherProject, otherEnvironment := f.project(otherTeam, "u007-other")
	f.client.ActingAs(owner).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": team}}).
		Get("/u007/create/" + otherProject + "/" + otherEnvironment).
		AssertOK()
}

func TestU007UpdateNeedsWriteAccessAndFindsTheResource(t *testing.T) {
	f := newU007Fixture(t)
	owner, team := f.actor("owner", "")
	project, environment := f.project(team, "u007-same")

	f.client.ActingAs(owner).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": team}}).
		Get("/u007/update/project/" + project).
		AssertOK()
	f.client.ActingAs(owner).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": team}}).
		Get("/u007/update/environment/" + environment).
		AssertOK()

	f.client.ActingAs(owner).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": team}}).
		Get("/u007/update/project/u007-missing").
		AssertNotFound()

	member, memberTeam := f.actor("member", `[{"scope":"team","levels":["read"]}]`)
	memberProject, _ := f.project(memberTeam, "u007-member")
	f.client.ActingAs(member).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": memberTeam}}).
		Get("/u007/update/project/" + memberProject).
		AssertForbidden()
}

func TestU007GatesDenyWithoutThePolicies(t *testing.T) {
	f := newU007Fixture(t)
	owner, team := f.actor("owner", "")
	project, _ := f.project(team, "u007-empty")

	previous := middleware.U007Policies
	middleware.U007Policies = middleware.U007PolicySet{}
	t.Cleanup(func() { middleware.U007Policies = previous })

	f.client.ActingAs(owner).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": team}}).
		Get("/u007/update/project/" + project).
		AssertForbidden()
}

// u007Input is the form the trim test binds.
type u007Input struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func u007OK(*web.Request) *web.Response {
	return web.Text("ok")
}

func u007Routes(route *routing.Router, _ *config.Config) {
	route.Get("/u007/hello", u007OK)
	route.Get("/status", u007OK)
	route.Get("/webhooks/u007", u007OK)
	route.Post("/webhooks/u007", u007OK)

	route.Get("/u007/html", func(*web.Request) *web.Response {
		return web.HTML("<html><body>u007</body></html>")
	})
	route.Post("/u007/trim", func(r *web.Request) *web.Response {
		input, err := r.Bind[u007Input]()
		if err != nil {
			return web.Fail(err)
		}

		return web.Text(input.Name + "|" + input.Value)
	})
	route.Get("/u007/scheme", func(r *web.Request) *web.Response {
		return web.Text(r.Root())
	})
	route.Get("/u007/session", func(r *web.Request) *web.Response {
		value, _ := r.Session().Value[string]("u007")

		return web.Text(value)
	})
	route.Post("/u007/session/set", func(r *web.Request) *web.Response {
		r.Session().Put("u007", "kept")

		return web.Text("set")
	})

	route.Get("/u007/terminal", u007OK).Middleware(middleware.U007CanAccessTerminal{})
	route.Get("/u007/create", u007OK).Middleware(middleware.U007CanCreateResources{})
	route.Get("/u007/create/{project_uuid}/{environment_uuid}", u007OK).Middleware(middleware.U007CanCreateResources{})
	route.Get("/u007/update/project/{project_uuid}", u007OK).Middleware(middleware.U007CanUpdateResource{})
	route.Get("/u007/update/environment/{environment_uuid}", u007OK).Middleware(middleware.U007CanUpdateResource{})
}

// u007Fixture is one test application, rebuilt per test, with counters for the
// rows a test adds.
type u007Fixture struct {
	t               *testing.T
	client          *laraveltest.Client
	nextUser        int64
	nextTeam        int64
	nextProject     int64
	nextEnvironment int64
}

func newU007Fixture(t *testing.T) *u007Fixture {
	t.Helper()

	return newU007FixtureWith(t, nil)
}

func newU007FixtureWith(t *testing.T, extra map[string]string) *u007Fixture {
	t.Helper()

	return &u007Fixture{t: t, client: u007App(t, extra)}
}

// actor inserts one account of the team role and returns both.
func (f *u007Fixture) actor(role, access string) (*models.User, int64) {
	f.t.Helper()

	f.nextUser++
	f.nextTeam++
	userID, teamID := f.nextUser, f.nextTeam

	if err := db.Table("users").Insert(f.client.Context(), db.Values{
		"id":    userID,
		"name":  "Jane Cooper",
		"email": fmt.Sprintf("jane%d@example.com", userID),
	}); err != nil {
		f.t.Fatalf("insert the user: %v", err)
	}
	if err := db.Table("teams").Insert(f.client.Context(), db.Values{"id": teamID, "name": fmt.Sprintf("U007 Team %d", teamID)}); err != nil {
		f.t.Fatalf("insert the team: %v", err)
	}

	values := db.Values{"id": userID, "team_id": teamID, "user_id": userID, "role": role}
	if access != "" {
		values["access"] = access
	}
	if err := db.Table("team_user").Insert(f.client.Context(), values); err != nil {
		f.t.Fatalf("insert the membership: %v", err)
	}

	return &models.User{ID: userID, Name: "Jane Cooper", Email: fmt.Sprintf("jane%d@example.com", userID)}, teamID
}

// project inserts a project of teamID with one environment and returns their
// uuids.
func (f *u007Fixture) project(teamID int64, prefix string) (string, string) {
	f.t.Helper()

	f.nextProject++
	f.nextEnvironment++
	projectID, environmentID := f.nextProject, f.nextEnvironment

	projectUUID := fmt.Sprintf("%s-%d-project", prefix, projectID)
	if err := db.Table("projects").Insert(f.client.Context(), db.Values{
		"id":      projectID,
		"uuid":    projectUUID,
		"name":    "U007 Project",
		"team_id": teamID,
	}); err != nil {
		f.t.Fatalf("insert the project: %v", err)
	}

	environmentUUID := fmt.Sprintf("%s-%d-environment", prefix, environmentID)
	if err := db.Table("environments").Insert(f.client.Context(), db.Values{
		"id":         environmentID,
		"uuid":       environmentUUID,
		"name":       "production",
		"project_id": projectID,
	}); err != nil {
		f.t.Fatalf("insert the environment: %v", err)
	}

	return projectUUID, environmentUUID
}

func u007App(t *testing.T, extra map[string]string) *laraveltest.Client {
	t.Helper()

	env := map[string]string{
		"APP_ENV":                       "testing",
		"APP_DEBUG":                     "true",
		"APP_KEY":                       "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"API_FAILED_REQUEST_RATE_LIMIT": "0",
		"BCRYPT_ROUNDS":                 "4",
		"CACHE_STORE":                   "memory",
		"DATABASE_URL":                  u007Database(t),
		"FEATURE_STORE":                 "memory",
		"INERTIA_SSR":                   "false",
		"MAIL_MAILER":                   "log",
		"OTEL_SDK_DISABLED":             "true",
		"QUEUE_CONNECTION":              "sync",
		"SEARCH_ENGINE":                 "database",
		"SELF_HOSTED":                   "true",
		"SERVER_TIMING_ENABLED":         "false",
		"SESSION_COOKIE":                "coolify_session",
		"SESSION_DRIVER":                "memory",
		"SMS_SENDER":                    "log",
		"WORKFLOW_STORE":                "memory",
	}
	for name, value := range extra {
		env[name] = value
	}

	options := bootstrap.Options()
	options.Routes.Web = u007Routes

	return laraveltest.New(t, options, laraveltest.Env(env))
}

func u007PutMaintenance(t *testing.T, ctx context.Context, data map[string]any) {
	t.Helper()

	if err := cache.Put(ctx, "illuminate:foundation:down", data, time.Hour); err != nil {
		t.Fatalf("put the maintenance flag: %v", err)
	}
}

func u007ForgetMaintenance(t *testing.T, ctx context.Context) {
	t.Helper()

	if err := cache.Forget(ctx, "illuminate:foundation:down"); err != nil {
		t.Fatalf("forget the maintenance flag: %v", err)
	}
}

func u007Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the web middleware tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u007")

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

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	for _, table := range []string{"users", "teams", "team_user", "projects", "environments", "instance_settings"} {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := u007TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u007TableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}
