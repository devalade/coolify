package middleware_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/bootstrap"
	"app/middleware"
	"app/models"
	"app/tests/dbname"
)

// TestTheV1GateRejectsARequestWithoutAToken is the first 401 case of
// e2e/api/smoke.spec.ts.
func TestTheV1GateRejectsARequestWithoutAToken(t *testing.T) {
	api := newAPIFixture(t, nil)

	api.client.GetJSON("/api/v1/servers").
		AssertUnauthorized().
		AssertJSONPath("message", "Unauthenticated.")
}

// TestTheV1GateRejectsATokenWithoutTheReadAbility is the 403 case of
// e2e/api/smoke.spec.ts.
func TestTheV1GateRejectsATokenWithoutTheReadAbility(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("owner@example.com")
	team := api.team("Root Team")
	api.member(team, user, "owner", "")
	token := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["deploy"]`})

	api.client.WithToken(token).GetJSON("/api/v1/servers").
		AssertForbidden().
		AssertJSONPath("message", "Missing required permissions: read")

	// The one v1 route that exists makes the same decision.
	api.client.WithToken(token).GetJSON("/api/v1/version").
		AssertForbidden().
		AssertJSONPath("message", "Missing required permissions: read")

	read := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`})
	api.client.WithToken(read).GetJSON("/api/v1/version").AssertOK()
}

func TestAValidTokenRecordsItsLastUse(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("owner@example.com")
	team := api.team("Root Team")
	api.member(team, user, "owner", "")
	token := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`})

	api.client.WithToken(token).GetJSON("/api/v1/version").AssertOK()

	used, err := db.Table("personal_access_tokens").Where("id", "=", 1).Value[time.Time](api.ctx, "last_used_at")
	if err != nil {
		t.Fatalf("read last_used_at: %v", err)
	}
	if used.IsZero() {
		t.Fatal("a valid token did not record its last use")
	}
}

func TestAPausedOrExpiredTokenDoesNotAuthenticate(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("owner@example.com")
	team := api.team("Root Team")
	api.member(team, user, "owner", "")

	past := time.Now().Add(-time.Hour)
	paused := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`, pausedAt: &past})
	expired := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`, expiresAt: &past})

	for _, token := range map[string]string{"paused": paused, "expired": expired} {
		api.client.WithToken(token).GetJSON("/api/v1/servers").
			AssertUnauthorized().
			AssertJSONPath("message", "Unauthenticated.")
	}
}

func TestATokenOfATeamItsOwnerLeftIsInvalid(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("owner@example.com")
	team := api.team("Root Team")
	api.member(team, user, "owner", "")

	for name, teamID := range map[string]string{"left team": "99", "no team": ""} {
		t.Run(name, func(t *testing.T) {
			token := api.token(tokenSpec{userID: user, teamID: teamID, abilities: `["read"]`})
			api.client.WithToken(token).GetJSON("/api/v1/servers").
				AssertUnauthorized().
				AssertJSONPath("message", middleware.InvalidTokenMessage)
		})
	}
}

func TestTheRootTeamIDZeroIsNotMissing(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("owner@example.com")
	api.member(0, user, "owner", "")
	token := api.token(tokenSpec{userID: user, teamID: "0", abilities: `["read"]`})

	api.client.WithToken(token).GetJSON("/api/v1/version").AssertOK()
}

func TestATokenCannotExceedItsMember(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("member@example.com")
	team := api.team("Root Team")
	api.member(team, user, "member", "")

	root := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["root"]`})
	api.client.WithToken(root).GetJSON("/api/v1/servers").
		AssertForbidden().
		AssertJSONPath("message", middleware.ExceedsAccessMessage)

	read := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`})
	api.client.WithToken(read).GetJSON("/api/v1/version").AssertOK()
}

func TestATokenLimitedToAProjectCannotUseATeamEndpoint(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("member@example.com")
	team := api.team("Root Team")
	api.member(team, user, "member", `[{"scope":"project","uuid":"p1","levels":["read"]}]`)

	scoped := api.token(tokenSpec{
		userID:    user,
		teamID:    fmt.Sprint(team),
		abilities: `["read"]`,
		scopes:    `[{"scope":"project","uuid":"p1"}]`,
	})
	api.client.WithToken(scoped).GetJSON("/api/v1/servers").
		AssertForbidden().
		AssertJSONPath("message", middleware.ScopedAccessDeniedMessage)

	teamWide := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`})
	api.client.WithToken(teamWide).GetJSON("/api/v1/servers").
		AssertForbidden().
		AssertJSONPath("message", middleware.ExceedsAccessMessage)
}

func TestADisabledAPIAnswersWithThePHPMessage(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("owner@example.com")
	team := api.team("Root Team")
	api.member(team, user, "owner", "")
	api.instance(false, "")
	token := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`})

	api.client.WithToken(token).GetJSON("/api/v1/version").
		AssertForbidden().
		AssertExactJSON(map[string]any{"success": false, "message": "API is disabled."})
}

func TestTheIPAllowlistAnswersWithThePHPMessage(t *testing.T) {
	api := newAPIFixture(t, nil)
	user := api.user("owner@example.com")
	team := api.team("Root Team")
	api.member(team, user, "owner", "")
	api.instance(true, "203.0.113.9")
	token := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`})

	api.client.WithToken(token).GetJSON("/api/v1/version").
		AssertForbidden().
		AssertExactJSON(map[string]any{"success": false, "message": "You are not allowed to access the API."})

	api.client.WithIP("203.0.113.9").WithToken(token).GetJSON("/api/v1/version").AssertOK()
}

func TestTheSensitiveFlagsFollowTheTokenAndTheRole(t *testing.T) {
	api := newProbeFixture(t, nil)
	owner := api.user("owner@example.com")
	member := api.user("member@example.com")
	team := api.team("Root Team")
	api.member(team, owner, "owner", "")
	api.member(team, member, "member", `[{"scope":"team","levels":["read:sensitive"]}]`)

	read := api.token(tokenSpec{userID: owner, teamID: fmt.Sprint(team), abilities: `["read"]`})
	api.client.WithToken(read).GetJSON("/api/v1/probe").AssertJSON(map[string]any{
		"can_read_sensitive":         false,
		"has_read_sensitive_ability": false,
		"can_read_server_sensitive":  false,
	})

	sensitive := api.token(tokenSpec{userID: owner, teamID: fmt.Sprint(team), abilities: `["read:sensitive"]`})
	api.client.WithToken(sensitive).GetJSON("/api/v1/probe").AssertJSON(map[string]any{
		"can_read_sensitive":         true,
		"has_read_sensitive_ability": true,
		"can_read_server_sensitive":  true,
	})

	// A member who may read secrets is still not an admin, and a token limited
	// to one project may not read the secrets of a server.
	memberToken := api.token(tokenSpec{userID: member, teamID: fmt.Sprint(team), abilities: `["read:sensitive"]`})
	api.client.WithToken(memberToken).GetJSON("/api/v1/probe").AssertJSON(map[string]any{
		"can_read_sensitive":         false,
		"has_read_sensitive_ability": true,
		"can_read_server_sensitive":  false,
	})

	scoped := api.token(tokenSpec{
		userID:    owner,
		teamID:    fmt.Sprint(team),
		abilities: `["read:sensitive"]`,
		scopes:    `[{"scope":"project","uuid":"p1"}]`,
	})
	api.client.WithToken(scoped).GetJSON("/api/v1/probe").AssertJSON(map[string]any{
		"can_read_sensitive":         true,
		"has_read_sensitive_ability": true,
		"can_read_server_sensitive":  false,
	})
}

func TestTheFailedRequestThrottleBlocksAfterTheLimit(t *testing.T) {
	api := newAPIFixture(t, map[string]string{"API_FAILED_REQUEST_RATE_LIMIT": "2"})
	user := api.user("owner@example.com")
	team := api.team("Root Team")
	api.member(team, user, "owner", "")
	past := time.Now().Add(-time.Hour)
	token := api.token(tokenSpec{userID: user, teamID: fmt.Sprint(team), abilities: `["read"]`, expiresAt: &past})

	notified := 0
	previous := middleware.SetFailedTokenNotifier(func(_ context.Context, teamID int64, _ *models.PersonalAccessToken, lastRequest string) error {
		notified++
		if teamID != team {
			t.Errorf("the notifier names team %d, want %d", teamID, team)
		}
		if lastRequest != "GET /api/v1/servers → 401" {
			t.Errorf("the notifier says %q", lastRequest)
		}

		return nil
	})
	t.Cleanup(func() { middleware.SetFailedTokenNotifier(previous) })

	for range 2 {
		api.client.WithToken(token).GetJSON("/api/v1/servers").AssertUnauthorized()
	}

	api.client.WithToken(token).GetJSON("/api/v1/servers").
		AssertTooManyRequests().
		AssertHeader("Retry-After", "60").
		AssertJSONPath("message", "Too many failed API requests. Retry after 60 seconds.")

	if notified != 1 {
		t.Fatalf("the team was warned %d times, want once", notified)
	}

	api.client.Travel(61 * time.Second).WithToken(token).GetJSON("/api/v1/servers").AssertUnauthorized()
	if notified != 1 {
		t.Fatalf("the second block warned the team again: %d warnings", notified)
	}
}

// apiFixture is a test application with the PHP tables the API middleware
// read, in a database of its own.
type apiFixture struct {
	t          *testing.T
	client     *laraveltest.Client
	ctx        context.Context
	nextMember int64
	nextToken  int64
	nextActor  int64
}

type tokenSpec struct {
	userID    int64
	teamID    string
	abilities string
	scopes    string
	expiresAt *time.Time
	pausedAt  *time.Time
}

func newAPIFixture(t *testing.T, extra map[string]string) *apiFixture {
	return newFixture(t, extra, nil)
}

// newProbeFixture serves the v1 stack with a probe that reports the
// sensitive-data flags.
func newProbeFixture(t *testing.T, extra map[string]string) *apiFixture {
	return newFixture(t, extra, probeRoutes)
}

func newFixture(t *testing.T, extra map[string]string, apiRoutes func(*routing.Router, *config.Config)) *apiFixture {
	t.Helper()

	dsn := prepareDatabase(t)

	env := map[string]string{
		"APP_ENV":                       "testing",
		"APP_DEBUG":                     "true",
		"BCRYPT_ROUNDS":                 "4",
		"BROADCAST_CONNECTION":          "discard",
		"CACHE_STORE":                   "memory",
		"DATABASE_URL":                  dsn,
		"FEATURE_STORE":                 "memory",
		"INERTIA_SSR":                   "false",
		"MAIL_MAILER":                   "log",
		"OTEL_SDK_DISABLED":             "true",
		"QUEUE_CONNECTION":              "sync",
		"SEARCH_ENGINE":                 "database",
		"SESSION_DRIVER":                "memory",
		"SMS_SENDER":                    "log",
		"WORKFLOW_STORE":                "memory",
		"API_FAILED_REQUEST_RATE_LIMIT": "0",
	}
	for name, value := range extra {
		env[name] = value
	}

	options := bootstrap.Options()
	if apiRoutes != nil {
		options.Routes.API = apiRoutes
	}

	api := &apiFixture{
		t:      t,
		client: laraveltest.New(t, options, laraveltest.Env(env)),
	}

	api.ctx = api.client.Context()
	api.instance(true, "")

	return api
}

// probeRoutes serves the v1 group of routes/api.go, plus a probe that reports
// the sensitive-data flags.
func probeRoutes(route *routing.Router, _ *config.Config) {
	v1 := route.Prefix("/v1").Middleware(
		middleware.APIAuthenticate{},
		middleware.APITokenTeam{},
		middleware.APIAllowed{},
		middleware.APISensitiveData{},
	)
	v1.Get("/probe", func(r *web.Request) *web.Response {
		flags, _ := middleware.SensitiveFlagsFrom(r.Context())

		return web.JSON(flags)
	})
	v1.Fallback(middleware.APINotFound)
}

func (f *apiFixture) user(email string) int64 {
	f.t.Helper()
	f.nextActor++
	id := f.nextActor

	f.insert("users", db.Values{
		"id":    id,
		"name":  strings.Split(email, "@")[0],
		"email": email,
	})

	return id
}

func (f *apiFixture) team(name string) int64 {
	f.t.Helper()
	f.nextActor++
	id := f.nextActor

	f.insert("teams", db.Values{"id": id, "name": name})

	return id
}

func (f *apiFixture) member(teamID, userID int64, role, access string) {
	f.t.Helper()
	f.nextMember++

	values := db.Values{"id": f.nextMember, "team_id": teamID, "user_id": userID, "role": role}
	if access != "" {
		values["access"] = access
	}

	f.insert("team_user", values)
}

func (f *apiFixture) instance(apiEnabled bool, allowedIPs string) {
	f.t.Helper()

	values := db.Values{"is_api_enabled": apiEnabled}
	if allowedIPs != "" {
		values["allowed_ips"] = allowedIPs
	}

	existing, err := db.Table("instance_settings").Where("id", "=", 0).Count(f.ctx)
	if err != nil {
		f.t.Fatalf("count instance_settings: %v", err)
	}
	if existing == 0 {
		values["id"] = 0
		f.insert("instance_settings", values)

		return
	}

	if _, err := db.Table("instance_settings").Where("id", "=", 0).Update(f.ctx, values); err != nil {
		f.t.Fatalf("update instance_settings: %v", err)
	}
}

func (f *apiFixture) token(spec tokenSpec) string {
	f.t.Helper()
	f.nextToken++
	id := f.nextToken
	secret := models.GenerateTokenSecret()

	abilities := spec.abilities
	if abilities == "" {
		abilities = `["read"]`
	}

	values := db.Values{
		"id":             id,
		"tokenable_type": models.UserMorphName,
		"tokenable_id":   spec.userID,
		"name":           "test",
		"token":          models.HashToken(secret),
		"team_id":        spec.teamID,
		"abilities":      abilities,
		"expires_at":     spec.expiresAt,
		"paused_at":      spec.pausedAt,
	}
	if spec.scopes != "" {
		values["scopes"] = spec.scopes
	}

	f.insert("personal_access_tokens", values)

	return fmt.Sprintf("%d|%s", id, secret)
}

func (f *apiFixture) insert(table string, values db.Values) {
	f.t.Helper()

	if err := db.Table(table).Insert(f.ctx, values); err != nil {
		f.t.Fatalf("insert into %s: %v", table, err)
	}
}

// prepareDatabase creates coolify_f05 with the PHP tables the API middleware
// read, and returns its URL.
func prepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the API middleware tests")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_f05")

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

	tables := []string{"users", "teams", "team_user", "personal_access_tokens", "instance_settings"}

	ctx := target.Context(context.Background())
	for _, table := range tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := createTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func createTableSQL(dump, table string) (string, error) {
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
