package feature_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/runtimeui"
	"app/internal/terminalsession"
	"app/models"
)

// These tests close the gaps an independent review found in the U-16 gate:
// each one fails when the check it names is removed.

// u16Reload reads a user again, because the routes load the row they act on.
func u16Reload(t *testing.T, env *u16Env, id int64) *models.User {
	t.Helper()

	user, err := model.Query[models.User]().WhereEq("id", id).First(env.client.Context())
	if err != nil {
		t.Fatalf("reload user %d: %v", id, err)
	}

	return &user
}

// u16Session redeems a fresh token of the main server and returns the session.
func u16Session(t *testing.T, env *u16Env, user *models.User) string {
	t.Helper()

	token, status := env.token(user, map[string]any{"server": u16Main})
	if status != 200 {
		t.Fatalf("token = %d", status)
	}
	_, sessionID, status := env.redeem(user, token)
	if status != 200 {
		t.Fatalf("redeem = %d", status)
	}

	return sessionID
}

func (e *u16Env) check(user *models.User, sessionID string) int {
	return e.client.ActingAs(user).PostJSON("/terminal/session/check", map[string]any{"session_id": sessionID}).Status
}

func TestU16ALiveSessionEndsWhenTheTeamRequiresTwoFactorAndTheUserHasNone(t *testing.T) {
	env := u16Setup(t)
	sessionID := u16Session(t, env, env.jane)
	if status := env.check(env.jane, sessionID); status != 200 {
		t.Fatalf("check before the rule = %d", status)
	}

	// The route has no page gates, so the service itself must refuse.
	if _, err := db.Table("teams").WhereEq("id", 0).Update(env.client.Context(), db.Values{"is_two_factor_required": true}); err != nil {
		t.Fatalf("require two-factor: %v", err)
	}
	if status := env.check(u16Reload(t, env, 1), sessionID); status != 403 {
		t.Fatalf("a user without two-factor kept a session of a team that requires it: %d", status)
	}

	if _, err := db.Table("users").WhereEq("id", 1).Update(env.client.Context(), db.Values{"two_factor_confirmed_at": time.Now().UTC()}); err != nil {
		t.Fatalf("confirm two-factor: %v", err)
	}
	if status := env.check(u16Reload(t, env, 1), sessionID); status != 200 {
		t.Fatalf("a user with two-factor lost the session: %d", status)
	}
}

func TestU16ALiveSessionIsCheckedAgainstTheServerRulesEveryTime(t *testing.T) {
	env := u16Setup(t)
	sessionID := u16Session(t, env, env.jane)

	// Terminal access turned off while the PTY runs.
	if _, err := db.Table("server_settings").WhereEq("server_id", 0).Update(env.client.Context(), db.Values{"is_terminal_enabled": false}); err != nil {
		t.Fatalf("turn the terminal off: %v", err)
	}
	if status := env.check(env.jane, sessionID); status != 403 {
		t.Fatalf("a session on a server whose terminal was turned off = %d", status)
	}

	// The team loses its subscription while the PTY runs.
	if _, err := db.Table("server_settings").WhereEq("server_id", 0).Update(env.client.Context(), db.Values{"is_terminal_enabled": true}); err != nil {
		t.Fatalf("turn the terminal on: %v", err)
	}
	if status := env.check(env.jane, sessionID); status != 200 {
		t.Fatalf("control: the session should be alive again = %d", status)
	}
	env.backend.subscribed = false
	if status := env.check(env.jane, sessionID); status != 403 {
		t.Fatalf("a session of a team without a subscription = %d", status)
	}
}

func TestU16AFailedCheckIsAServerErrorAndNotARevokedSession(t *testing.T) {
	env := u16Setup(t)
	sessionID := u16Session(t, env, env.jane)

	// The billing lookup fails: the terminal server tolerates three failed
	// checks, but a refusal kills the PTY at once.
	env.backend.subscribedErr = errors.New("billing database is down: password=hunter2")
	failed := env.client.ActingAs(env.jane).PostJSON("/terminal/session/check", map[string]any{"session_id": sessionID})
	failed.AssertStatus(500)
	if strings.Contains(failed.Body, "hunter2") {
		t.Fatalf("the infrastructure error reached the terminal server: %s", failed.Body)
	}
	env.backend.subscribedErr = nil

	// The cache holds a value that is not a session.
	other := strings.Repeat("c", 64)
	if err := cache.Put(env.client.Context(), "terminal-live-session:"+other, "not a session", time.Minute); err != nil {
		t.Fatalf("store the broken session: %v", err)
	}
	env.client.ActingAs(env.jane).PostJSON("/terminal/session/check", map[string]any{"session_id": other}).AssertStatus(500)

	// Real refusals stay 403: an unknown session and a session of someone else.
	env.client.ActingAs(env.jane).PostJSON("/terminal/session/check", map[string]any{"session_id": strings.Repeat("d", 64)}).AssertForbidden()
	if status := env.check(env.alex, sessionID); status != 403 {
		t.Fatalf("a session of another user = %d", status)
	}
	if status := env.check(env.jane, sessionID); status != 200 {
		t.Fatalf("control: the session should be alive = %d", status)
	}
}

func TestU16ATokenIsLostAfterSixtySeconds(t *testing.T) {
	env := u16Setup(t)

	token, _ := env.token(env.jane, map[string]any{"server": u16Main})
	env.client.Travel(59 * time.Second)
	if _, _, status := env.redeem(env.jane, token); status != 200 {
		t.Fatalf("a token of 59 seconds was refused: %d", status)
	}

	late, _ := env.token(env.jane, map[string]any{"server": u16Main})
	env.client.Travel(61 * time.Second)
	if _, _, status := env.redeem(env.jane, late); status != 403 {
		t.Fatalf("a token of 61 seconds was accepted: %d", status)
	}
}

func TestU16ATokenIsBoundToTheTeamItWasIssuedFor(t *testing.T) {
	env := u16Setup(t)
	ctx := env.client.Context()
	now := time.Now().UTC()
	// Jane is an admin of both teams and switches between them.
	u11Insert(t, ctx, "team_user", db.Values{"team_id": 5, "user_id": 1, "role": "admin", "created_at": now, "updated_at": now})

	// Issued in the root team, redeemed after a switch to the other team.
	token, _ := env.token(env.jane, map[string]any{"server": u16Main})
	switched := env.client.ActingAs(env.jane).WithSession(map[string]any{"currentTeam": map[string]any{"id": 5, "name": "Other Team"}})
	switched.PostJSON("/terminal/session", map[string]any{"token": token}).AssertForbidden()

	// The switch stored team 5 on the user row: go back to the root team.
	if _, err := db.Table("users").WhereEq("id", 1).Update(ctx, db.Values{"current_team_id": 0}); err != nil {
		t.Fatalf("switch back: %v", err)
	}
	env.jane = u16Reload(t, env, 1)

	// The server lookup alone refuses that case, so also forge a token whose team
	// differs from the team of the browser while the server is in the browser's team.
	forged, err := (&terminalsession.Service{Backend: env.backend}).Issue(ctx, terminalsession.Request{
		User: env.jane, TeamID: 5, ServerUUID: u16Main, Mode: terminalsession.ModeShell,
	})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	inRoot := env.client.ActingAs(env.jane).WithSession(map[string]any{"currentTeam": map[string]any{"id": 0, "name": "Root Team"}})
	if status := inRoot.PostJSON("/terminal/session", map[string]any{"token": forged}).Status; status != 403 {
		t.Fatalf("a token of another team was redeemed: %d", status)
	}

	// Control: the same call with the right team works.
	good, err := (&terminalsession.Service{Backend: env.backend}).Issue(ctx, terminalsession.Request{
		User: env.jane, TeamID: 0, ServerUUID: u16Main, Mode: terminalsession.ModeShell,
	})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if status := inRoot.PostJSON("/terminal/session", map[string]any{"token": good}).Status; status != 200 {
		t.Fatalf("control redeem = %d", status)
	}
}

func TestU16RedeemChecksTheRoleItself(t *testing.T) {
	env := u16Setup(t)
	service := &terminalsession.Service{Backend: env.backend}

	// The route middleware keeps a member out, so call the service directly:
	// the check inside Redeem is the last line of defence.
	token, err := service.Issue(env.client.Context(), terminalsession.Request{
		User: env.member, TeamID: 0, ServerUUID: u16Main, Mode: terminalsession.ModeShell,
	})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	request := web.NewRequest(httptest.NewRequest("POST", "/terminal/session", nil)).WithContext(env.client.Context())

	_, err = service.Redeem(request, env.member, 0, token)
	var refused *terminalsession.Denied
	if !errors.As(err, &refused) {
		t.Fatalf("a member redeemed a token directly: %v", err)
	}
	if len(env.keys) != 0 {
		t.Fatalf("a key file was prepared for a member: %v", env.keys)
	}

	// Control: an admin redeems through the same path.
	token, err = service.Issue(env.client.Context(), terminalsession.Request{
		User: env.priya, TeamID: 0, ServerUUID: u16Main, Mode: terminalsession.ModeShell,
	})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, err := service.Redeem(request, env.priya, 0, token); err != nil {
		t.Fatalf("an admin was refused: %v", err)
	}
}

func TestU16TheCheckRouteAnswersJSONForAUserWhoMustResetThePassword(t *testing.T) {
	env := u16Setup(t)
	sessionID := u16Session(t, env, env.jane)

	if _, err := db.Table("users").WhereEq("id", 1).Update(env.client.Context(), db.Values{"force_password_reset": true}); err != nil {
		t.Fatalf("force a reset: %v", err)
	}
	user := u16Reload(t, env, 1)

	// Control: the page middleware does redirect the pages.
	env.client.ActingAs(user).WithoutRedirects().Get("/terminal").AssertFound()

	// The terminal server must read JSON, because a redirect looks like a revoked session.
	env.client.ActingAs(user).WithoutRedirects().PostJSON("/terminal/session/check", map[string]any{"session_id": sessionID}).
		AssertOK().AssertJSONPath("active", true)
}

// u16SeedResource adds an application on the main server for the resource
// terminal tab of U-11.
func u16SeedResource(t *testing.T, env *u16Env) string {
	t.Helper()

	ctx := env.client.Context()
	now := time.Now().UTC()
	u11Insert(t, ctx, "projects", db.Values{"id": 1, "uuid": u11Project, "name": "U16 Project", "team_id": 0, "created_at": now, "updated_at": now})
	u11Insert(t, ctx, "project_settings", db.Values{"id": 1, "project_id": 1})
	u11Insert(t, ctx, "environments", db.Values{"id": 1, "uuid": u11Environment, "name": "production", "project_id": 1})
	u11Insert(t, ctx, "standalone_dockers", db.Values{
		"id": 1, "uuid": "u16-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 0, "created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "applications", db.Values{
		"id": 1, "uuid": u11Application, "name": "u16-app", "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"build_pack": "railpack", "git_repository": "https://github.com/example/repo", "git_branch": "main",
		"status": "running:healthy", "created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "application_settings", db.Values{"id": 1, "application_id": 1})

	remote := &u11Remote{}
	runtimeui.U11RemoteFor = func(context.Context, *models.Server) (runtimeui.U11Remote, error) { return remote, nil }

	return u11Base("application", u11Application) + "/terminal/session"
}

func TestU16TheResourceTerminalTabIssuesATokenTheTerminalServerCanRedeem(t *testing.T) {
	env := u16Setup(t)
	route := u16SeedResource(t, env)
	container := u11Application + "-1001"
	env.backend.running[u16Main+":"+container] = true

	response := env.client.ActingAs(env.jane).PostJSON(route, map[string]any{"container": u16Main + ":" + container}).
		AssertOK().AssertJSONPath("mode", "attach")
	token, _ := response.JSON[map[string]any]()["token"].(string)
	if len(token) != 64 {
		t.Fatalf("the resource tab answered no token: %s", response.Body)
	}

	command, sessionID, status := env.redeem(env.jane, token)
	if status != 200 || len(sessionID) != 64 {
		t.Fatalf("redeem = %d", status)
	}
	if !strings.Contains(command, "docker attach") || !strings.Contains(command, "'"+container+"'") {
		t.Fatalf("the command is not for the container of the tab:\n%s", command)
	}
	env.client.AssertDatabaseHas("audit_events", db.Values{"event": "terminal.session.started"})
}

func TestU16TheResourceTerminalTabShowsTheRefusalOfTheTerminalService(t *testing.T) {
	env := u16Setup(t)
	route := u16SeedResource(t, env)
	container := u11Application + "-1001"

	// The resource page lists the container as running, the terminal service
	// asks the server again and finds it stopped: the user reads that, not a gateway error.
	env.backend.running[u16Main+":"+container] = false
	env.client.ActingAs(env.jane).PostJSON(route, map[string]any{"container": u16Main + ":" + container}).
		AssertStatus(422).AssertJSONPath("error", "The container is not running.")
}
