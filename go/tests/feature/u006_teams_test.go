package feature_test

import (
	"context"
	"encoding/json"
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
	"go.laravel.com/session"
	"go.laravel.com/web"
	"golang.org/x/crypto/bcrypt"

	laravel "go.laravel.com"

	"app/bootstrap"
	"app/internal/phpsession"
	"app/middleware"
	"app/models"
	"app/routes"
	"app/tests/dbname"
)

// These tests are the U0-06 gate for the Go side: a team switch writes the
// session and the user row, a direct link to a record of another team switches
// the session, a member limited to one project is refused on team-level pages,
// a user without a team gets one again, and a concurrent switch survives the
// request that started before it.

const (
	u006Password = "Password1!"
	u006Email    = "jane@example.com"
)

var u006Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
}

// u006App is a test application on the PHP schema, with probe routes that show
// what the middleware decided.
func u006App(t *testing.T, driver string) *laraveltest.Client {
	t.Helper()

	dsn := u006Database(t)

	client := laraveltest.New(t, u006Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"DATABASE_URL":      dsn,
		"CACHE_STORE":       "memory",
		"FEATURE_STORE":     "memory",
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SEARCH_ENGINE":     "database",
		"SESSION_DRIVER":    driver,
		"SELF_HOSTED":       "true",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}))

	return client
}

func u006Options() laravel.Options {
	options := bootstrap.Options()
	options.Routes.Web = u006TestRoutes

	return options
}

func u006TestRoutes(route *routing.Router, cfg *config.Config) {
	route.Get("/u006/probe", func(*web.Request) *web.Response {
		return web.Text("ok")
	}).Name("u006.probe")

	route.Get("/u006/project/{project_uuid}", func(*web.Request) *web.Response {
		return web.Text("project")
	}).Name("u006.project")

	route.Get("/u006/team-wide", func(*web.Request) *web.Response {
		return web.Text("team")
	}).Middleware(middleware.U006TeamWideAccess{}).Name("u006.team-wide")

	route.Get("/u006/concurrent", u006ConcurrentTeamSwitch).Name("u006.concurrent")

	routes.Web(route, cfg)
}

// u006ConcurrentTeamSwitch stands in for another request that switches the
// team while this one is open: it rewrites the stored session row to team 2
// without touching the session this request holds.
func u006ConcurrentTeamSwitch(r *web.Request) *web.Response {
	store := phpsession.New()
	id := r.Session().ID()

	payload, err := store.Read(r, id)
	if err != nil {
		return web.Fail(fmt.Errorf("read the stored session: %w", err))
	}

	var document map[string]any
	if err := json.Unmarshal(payload, &document); err != nil {
		return web.Fail(fmt.Errorf("decode the stored session: %w", err))
	}
	data, ok := document["data"].(map[string]any)
	if !ok {
		data = map[string]any{}
		document["data"] = data
	}
	data["currentTeam"] = map[string]any{"id": 2, "name": "Beta Team"}

	encoded, err := json.Marshal(document)
	if err != nil {
		return web.Fail(fmt.Errorf("encode the stored session: %w", err))
	}
	if err := store.Write(r, id, encoded, session.Write{}); err != nil {
		return web.Fail(fmt.Errorf("write the stored session: %w", err))
	}

	return web.Text("ok")
}

// u006Database creates the U0-06 database from the PHP schema and clears it.
func u006Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the team session tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u006")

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
	for _, table := range u006Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}
	// The sessions table has a text id, so it needs no identity sequence.
	if err := u006CreateTable(t, ctx, string(dump), "sessions", false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "truncate table public.sessions"); err != nil {
		t.Fatalf("clear sessions: %v", err)
	}
	primary, err := db.Select[int](ctx, "select 1 from pg_constraint where conrelid = 'public.sessions'::regclass and contype = 'p'")
	if err != nil {
		t.Fatalf("look for the sessions primary key: %v", err)
	}
	if len(primary) == 0 {
		if _, err := db.Exec(ctx, "alter table public.sessions add primary key (id)"); err != nil {
			t.Fatalf("add the sessions primary key: %v", err)
		}
	}

	return targetURL.String()
}

func u006CreateTable(t *testing.T, ctx context.Context, dump, table string, identity bool) error {
	t.Helper()

	exists, err := db.Select[int](ctx, "select 1 from pg_tables where schemaname = 'public' and tablename = ?", table)
	if err != nil {
		return fmt.Errorf("look for %s: %w", table, err)
	}
	if len(exists) > 0 {
		return nil
	}

	ddl, err := u006CreateTableSQL(dump, table)
	if err != nil {
		return err
	}
	if _, err := db.Exec(ctx, ddl); err != nil {
		return fmt.Errorf("create %s: %w", table, err)
	}
	// A pivot such as taggables has no id column to number.
	if !identity || !strings.Contains(ddl, "\n    id ") {
		return nil
	}
	if _, err := db.Exec(ctx, "alter table public."+table+" alter column id add generated by default as identity"); err != nil {
		return fmt.Errorf("add the identity of %s: %w", table, err)
	}

	return nil
}

// u006CreateTableSQL copies one CREATE TABLE statement out of the PHP dump.
func u006CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n)")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}
	semicolon := strings.Index(rest[end:], ";")
	if semicolon < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no terminator", table)
	}

	return rest[:end+semicolon+1], nil
}

// u006Seed inserts the install rows and the accounts of the tests.
func u006Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashed, err := bcrypt.GenerateFromPassword([]byte(u006Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}

	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0, "is_registration_enabled": false}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}

	for _, team := range []db.Values{
		{"id": 1, "name": "Alpha Team", "personal_team": true},
		{"id": 2, "name": "Beta Team", "personal_team": false},
	} {
		if err := db.Table("teams").Insert(ctx, team); err != nil {
			t.Fatalf("seed team %v: %v", team["id"], err)
		}
	}

	for _, user := range []db.Values{
		{"id": 1, "name": "Jane Cooper", "email": u006Email, "password": string(hashed), "current_team_id": 1},
		{"id": 2, "name": "Alex Member", "email": "alex@example.com", "password": string(hashed)},
		{"id": 3, "name": "Casey Fresh", "email": "casey@example.com", "password": string(hashed)},
	} {
		user["email_verified_at"] = now
		user["created_at"] = now
		user["updated_at"] = now
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("seed user %v: %v", user["id"], err)
		}
	}

	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id": 1, "user_id": 1, "role": "owner", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the owner membership: %v", err)
	}
	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id": 2, "user_id": 1, "role": "member", "access": `[{"scope":"team","levels":["read"]}]`, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the second membership: %v", err)
	}
	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id": 1, "user_id": 2, "role": "member", "access": `[{"scope":"project","uuid":"11111111-1111-1111-1111-111111111111","levels":["read"]}]`, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the limited membership: %v", err)
	}

	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "11111111-1111-1111-1111-111111111111", "name": "Alpha Project", "team_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 2, "uuid": "22222222-2222-2222-2222-222222222222", "name": "Beta Project", "team_id": 2, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the second project: %v", err)
	}

	for _, table := range u006Tables {
		if _, err := db.Exec(ctx, "select setval(pg_get_serial_sequence('"+table+"', 'id'), greatest((select max(id) from public."+table+"), 1))"); err != nil {
			t.Fatalf("reset the %s sequence: %v", table, err)
		}
	}
}

func u006User(t *testing.T, ctx context.Context, id int64) *models.User {
	t.Helper()

	user, err := modelUserByID(ctx, id)
	if err != nil {
		t.Fatalf("load user %d: %v", id, err)
	}

	return user
}

func modelUserByID(ctx context.Context, id int64) (*models.User, error) {
	user, err := db.Table("users").WhereEq("id", id).First[models.User](ctx)
	if err != nil {
		return nil, err
	}

	return &user, nil
}

// TestU006SwitchingATeamStoresItInTheSessionAndOnTheUser is the team switch
// journey: the chosen team becomes the session team, survives a reload of the
// user row, and a team the user does not belong to changes nothing.
func TestU006SwitchingATeamStoresItInTheSessionAndOnTheUser(t *testing.T) {
	client := u006App(t, "memory")
	u006Seed(t, client.Context())
	user := u006User(t, client.Context(), 1)

	active := client.ActingAs(user).WithSession(map[string]any{
		"currentTeam": map[string]any{"id": 1, "name": "Alpha Team"},
	})

	active.Post("/team/switch", url.Values{"team_id": {"2"}}).
		AssertRedirect("/").
		AssertSessionWhere("currentTeam.id", func(id int64) bool { return id == 2 })

	reloaded := u006User(t, client.Context(), 1)
	if reloaded.CurrentTeamID == nil || *reloaded.CurrentTeamID != 2 {
		t.Errorf("current_team_id = %v, want 2", reloaded.CurrentTeamID)
	}

	active.Post("/team/switch", url.Values{"team_id": {"99"}}).
		AssertRedirect("/").
		AssertSessionWhere("currentTeam.id", func(id int64) bool { return id == 2 })
}

// TestU006ADirectLinkToAResourceSwitchesTheSessionTeam opens a project of
// another team the user belongs to: the page opens, and the session now works
// in that team, so the next request in the new tab does not need the switch.
func TestU006ADirectLinkToAResourceSwitchesTheSessionTeam(t *testing.T) {
	client := u006App(t, "memory")
	u006Seed(t, client.Context())
	user := u006User(t, client.Context(), 1)

	client.ActingAs(user).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": 1, "name": "Alpha Team"}}).
		Get("/u006/project/22222222-2222-2222-2222-222222222222").
		AssertOK().
		AssertSessionWhere("currentTeam.id", func(id int64) bool { return id == 2 })

	reloaded := u006User(t, client.Context(), 1)
	if reloaded.CurrentTeamID == nil || *reloaded.CurrentTeamID != 2 {
		t.Errorf("current_team_id = %v, want 2", reloaded.CurrentTeamID)
	}
}

// TestU006AMultiTeamUserWithoutAChoicePicksATeam proves the selection screen
// and the switch that follows: no team is guessed, and the chosen team becomes
// active.
func TestU006AMultiTeamUserWithoutAChoicePicksATeam(t *testing.T) {
	client := u006App(t, "memory")
	u006Seed(t, client.Context())
	user := u006User(t, client.Context(), 1)
	if _, err := db.Table("users").WhereEq("id", 1).Update(client.Context(), db.Values{"current_team_id": nil}); err != nil {
		t.Fatalf("clear the stored team: %v", err)
	}
	user = u006User(t, client.Context(), 1)
	active := client.ActingAs(user)

	active.Get("/u006/probe").AssertRedirect("/select-team")

	active.Get("/select-team").AssertOK().AssertInertia("Teams/Select")

	active.Post("/select-team", url.Values{"team_id": {"2"}}).
		AssertRedirect("/").
		AssertSessionWhere("currentTeam.id", func(id int64) bool { return id == 2 })
}

// TestU006AUserWithoutATeamGetsOneAgain recreates the personal team of a user
// who lost every team, as DecideWhatToDoWithUser does.
func TestU006AUserWithoutATeamGetsOneAgain(t *testing.T) {
	client := u006App(t, "memory")
	u006Seed(t, client.Context())
	user := u006User(t, client.Context(), 3)

	client.ActingAs(user).Get("/u006/probe").AssertOK()

	reloaded := u006User(t, client.Context(), 3)
	if reloaded.CurrentTeamID == nil {
		t.Fatal("the recreated team was not stored on the user")
	}

	role, err := reloaded.RoleInTeam(client.Context(), *reloaded.CurrentTeamID)
	if err != nil {
		t.Fatal(err)
	}
	if role != models.RoleOwner {
		t.Errorf("role in the recreated team = %q, want owner", role)
	}

	created, err := db.Table("teams").WhereEq("id", *reloaded.CurrentTeamID).First[models.Team](client.Context())
	if err != nil {
		t.Fatalf("load the recreated team: %v", err)
	}
	if created.Name != "Casey Fresh Team" {
		t.Errorf("recreated team name = %q, want Casey Fresh Team", created.Name)
	}
}

// TestU006TeamWidePagesRefuseAMemberLimitedToAProject proves EnsureTeamWideAccess:
// a member with a grant on one project is refused on a team-level page, while an
// owner and a member with a team-wide grant pass.
func TestU006TeamWidePagesRefuseAMemberLimitedToAProject(t *testing.T) {
	client := u006App(t, "memory")
	u006Seed(t, client.Context())

	limited := u006User(t, client.Context(), 2)
	client.ActingAs(limited).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": 1, "name": "Alpha Team"}}).
		Get("/u006/team-wide").
		AssertForbidden().
		AssertSee(middleware.U006TeamWideDeniedMessage)

	owner := u006User(t, client.Context(), 1)
	client.ActingAs(owner).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": 1, "name": "Alpha Team"}}).
		Get("/u006/team-wide").
		AssertOK()

	if _, err := db.Table("team_user").WhereEq("user_id", 2).Update(client.Context(), db.Values{"access": `[{"scope":"team","levels":["read"]}]`}); err != nil {
		t.Fatalf("give the member a team-wide grant: %v", err)
	}
	client.ActingAs(limited).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": 1, "name": "Alpha Team"}}).
		Get("/u006/team-wide").
		AssertOK()
}

// TestU006AConcurrentTeamSwitchSurvivesTheOlderRequest proves
// KeepConcurrentTeamSwitch with the database session store: the stored team
// that another request wrote wins over the team this request loaded.
func TestU006AConcurrentTeamSwitchSurvivesTheOlderRequest(t *testing.T) {
	client := u006App(t, "database")
	u006Seed(t, client.Context())
	user := u006User(t, client.Context(), 1)

	client.ActingAs(user).
		WithSession(map[string]any{"currentTeam": map[string]any{"id": 1, "name": "Alpha Team"}}).
		Get("/u006/concurrent").
		AssertOK().
		AssertSessionWhere("currentTeam.id", func(id int64) bool { return id == 2 })
}
