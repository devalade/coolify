package feature_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"golang.org/x/crypto/bcrypt"

	"app/bootstrap"
	"app/handlers/runtimeui"
	"app/handlers/terminalui"
	"app/internal/serverops"
	"app/internal/terminalsession"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-16 Go gate: the routes the terminal server calls, the
// terminal pages, and who may get a shell on which server. Nothing here
// opens a connection: the container check and the key file are fakes, and the
// server answers through a fake transport.

const (
	u16Main      = "u16-server-0000"
	u16Disabled  = "u16-disabled-0001"
	u16Forced    = "u16-forced-0002"
	u16Moved     = "u16-moved-0003"
	u16Foreign   = "u16-foreign-0004"
	u16WrongKey  = "u16-wrongkey-0005"
	u16KeyUUID   = "u16-key-0000"
	u16LeakyText = "ssh: /var/www/html/storage/app/ssh/keys/ssh_key@u16: Permission denied (publickey)"
)

var u16Tables = append(append([]string{}, u11Tables...), "private_keys")

// u16Backend answers the container check and delegates the command to the
// real backend, so the tests read the real ssh line.
type u16Backend struct {
	real       terminalsession.Backend
	mu         sync.Mutex
	running    map[string]bool
	checks     []string
	subscribed bool
	// subscribedErr makes the billing lookup fail.
	subscribedErr error
}

func (b *u16Backend) ContainerRunning(_ context.Context, server *models.Server, container string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checks = append(b.checks, server.UUID+":"+container)

	return b.running[server.UUID+":"+container], nil
}

func (b *u16Backend) SSHCommand(ctx context.Context, server *models.Server, remote string, timeout time.Duration) (string, error) {
	return b.real.SSHCommand(ctx, server, remote, timeout)
}

func (b *u16Backend) TeamHasSubscription(context.Context, *models.Server) (bool, error) {
	return b.subscribed, b.subscribedErr
}

// u16Remote answers the docker commands of the terminal pages.
type u16Remote struct {
	mu       sync.Mutex
	commands []string
	hasShell bool
	stdin    bool
	fail     error
}

func (r *u16Remote) Execute(_ context.Context, commands []string, _ serverops.ExecOptions) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	joined := strings.Join(commands, "\n")
	r.commands = append(r.commands, joined)
	if r.fail != nil {
		return "", r.fail
	}
	switch {
	case strings.Contains(joined, "docker ps"):
		return strings.Join([]string{
			`{"ID":"a1","Names":"web-1","State":"running"}`,
			`{"ID":"a2","Names":"old-2","State":"exited"}`,
			`{"ID":"a3","Names":"bad;name","State":"running"}`,
		}, "\n"), nil
	case strings.Contains(joined, "OpenStdin"):
		if r.stdin {
			return "true", nil
		}

		return "false", nil
	case strings.Contains(joined, "docker exec"):
		if !r.hasShell {
			return "", errors.New("exit status 126")
		}
	}

	return "", nil
}

type u16Env struct {
	client  *laraveltest.Client
	jane    *models.User // owner of team 0
	member  *models.User // member of team 0
	priya   *models.User // admin of team 0
	alex    *models.User // admin of team 5
	backend *u16Backend
	remote  *u16Remote
	keys    []string
}

func u16Setup(t *testing.T) *u16Env {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u16DatabaseURL(t),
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
	u16Seed(t, client.Context())

	load := func(email string) *models.User {
		user, err := model.Query[models.User]().WhereEq("email", email).First(client.Context())
		if err != nil {
			t.Fatalf("load %s: %v", email, err)
		}

		return &user
	}
	env := &u16Env{
		client: client,
		jane:   load("jane@example.com"),
		member: load("member@example.com"),
		priya:  load("priya@example.com"),
		alex:   load("alex@example.com"),
	}

	env.backend = &u16Backend{
		real:       terminalui.U16Backend,
		running:    map[string]bool{u16Main + ":web-1": true},
		subscribed: true,
	}
	env.remote = &u16Remote{hasShell: true, stdin: true}

	previousBackend, previousKeys, previousRemote := terminalui.U16Backend, terminalui.U16WriteKeyFile, runtimeui.U11RemoteFor
	terminalui.U16Backend = env.backend
	terminalui.U16WriteKeyFile = func(path, _ string) error {
		env.keys = append(env.keys, path)

		return nil
	}
	runtimeui.U11RemoteFor = func(context.Context, *models.Server) (runtimeui.U11Remote, error) { return env.remote, nil }
	t.Cleanup(func() {
		terminalui.U16Backend, terminalui.U16WriteKeyFile, runtimeui.U11RemoteFor = previousBackend, previousKeys, previousRemote
		runtimeui.U11IssueTerminalSession = nil
	})

	return env
}

func u16DatabaseURL(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the terminal tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u16")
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
	for _, table := range u16Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if err := u03AddPrimaryKey(t, ctx, table); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u16Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashed, err := bcrypt.GenerateFromPassword([]byte("Password1!"), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}

	u11Insert(t, ctx, "instance_settings", db.Values{"id": 0})
	// Team 0 is the root team and server 0 is the localhost server: rows with id 0.
	u11Insert(t, ctx, "teams", db.Values{"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now})
	u11Insert(t, ctx, "teams", db.Values{"id": 5, "name": "Other Team", "personal_team": false, "created_at": now, "updated_at": now})

	people := []struct {
		id    int64
		name  string
		email string
		team  int64
		role  string
	}{
		{1, "Jane Cooper", "jane@example.com", 0, "owner"},
		{2, "Sam Member", "member@example.com", 0, "member"},
		{3, "Priya Admin", "priya@example.com", 0, "admin"},
		{4, "Alex Other", "alex@example.com", 5, "admin"},
	}
	for _, person := range people {
		u11Insert(t, ctx, "users", db.Values{
			"id": person.id, "name": person.name, "email": person.email, "password": string(hashed),
			"current_team_id": person.team, "email_verified_at": now, "created_at": now, "updated_at": now,
		})
		u11Insert(t, ctx, "team_user", db.Values{
			"team_id": person.team, "user_id": person.id, "role": person.role, "created_at": now, "updated_at": now,
		})
	}

	u11Insert(t, ctx, "private_keys", db.Values{
		"id": 0, "uuid": u16KeyUUID, "name": "localhost key", "team_id": 0,
		"private_key": crypt.NewEncrypted("-----BEGIN OPENSSH PRIVATE KEY-----\nfake\n-----END OPENSSH PRIVATE KEY-----"),
		"created_at":  now, "updated_at": now,
	})
	u11Insert(t, ctx, "private_keys", db.Values{
		"id": 1, "uuid": "u16-key-0001", "name": "other team key", "team_id": 5,
		"private_key": crypt.NewEncrypted("-----BEGIN OPENSSH PRIVATE KEY-----\nfake\n-----END OPENSSH PRIVATE KEY-----"),
		"created_at":  now, "updated_at": now,
	})

	servers := []struct {
		id        int64
		uuid      string
		ip        string
		team, key int64
		terminal  bool
		forced    bool
		moved     bool
	}{
		{0, u16Main, "10.0.0.5", 0, 0, true, false, false},
		{1, u16Disabled, "10.0.0.6", 0, 0, false, false, false},
		{2, u16Forced, "10.0.0.7", 0, 0, true, true, false},
		{3, u16Moved, "10.0.0.8", 0, 0, true, false, true},
		{4, u16Foreign, "10.0.9.9", 5, 1, true, false, false},
		// The key belongs to another team: a shell with it must be refused.
		{5, u16WrongKey, "10.0.0.9", 0, 1, true, false, false},
	}
	for _, server := range servers {
		values := db.Values{
			"id": server.id, "uuid": server.uuid, "name": server.uuid, "ip": server.ip, "team_id": server.team,
			"private_key_id": server.key, "proxy": `{"type":"TRAEFIK"}`, "created_at": now, "updated_at": now,
		}
		if server.moved {
			values["server_metadata"] = `{"transfer":{"status":"transferred"}}`
		}
		u11Insert(t, ctx, "servers", values)
		u11Insert(t, ctx, "server_settings", db.Values{
			"id": server.id, "server_id": server.id, "is_reachable": true, "is_usable": true, "server_role": "both",
			"is_terminal_enabled": server.terminal, "force_disabled": server.forced,
		})
	}

	for _, table := range u16Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}

// token asks the terminal page for a token. The answer is the token or "".
func (e *u16Env) token(user *models.User, body map[string]any) (string, int) {
	response := e.client.ActingAs(user).PostJSON("/terminal/token", body)
	if response.Status != 200 {
		return "", response.Status
	}

	return response.JSON[map[string]any]()["token"].(string), 200
}

func (e *u16Env) redeem(user *models.User, token string) (command, sessionID string, status int) {
	response := e.client.ActingAs(user).PostJSON("/terminal/session", map[string]any{"token": token})
	if response.Status != 200 {
		return "", "", response.Status
	}
	body := response.JSON[map[string]string]()

	return body["command"], body["session_id"], 200
}

func TestU16ALoggedOutUserGetsNothing(t *testing.T) {
	env := u16Setup(t)
	token := strings.Repeat("a", 64)

	env.client.WithoutRedirects().Get("/terminal").AssertFound()
	env.client.WithoutRedirects().Get("/server/" + u16Main + "/terminal").AssertFound()
	for _, path := range []string{"/terminal/auth", "/terminal/auth/ips", "/terminal/token", "/terminal/session", "/terminal/session/check"} {
		env.client.PostJSON(path, map[string]any{"token": token, "session_id": token, "server": u16Main}).AssertUnauthorized()
	}
	env.client.GetJSON("/terminal/targets").AssertUnauthorized()
	env.client.GetJSON("/terminal/config").AssertUnauthorized()
	if len(env.remote.commands) != 0 || len(env.backend.checks) != 0 {
		t.Fatalf("a logged-out request reached a server: %v %v", env.remote.commands, env.backend.checks)
	}
}

func TestU16AMemberAndAnotherTeamCannotGetATerminal(t *testing.T) {
	env := u16Setup(t)

	// A member is not an admin of the team: every terminal route is closed.
	env.client.ActingAs(env.member).Get("/terminal").AssertForbidden()
	env.client.ActingAs(env.member).Get("/server/" + u16Main + "/terminal").AssertForbidden()
	for _, path := range []string{"/terminal/auth", "/terminal/auth/ips", "/terminal/token", "/terminal/session"} {
		env.client.ActingAs(env.member).PostJSON(path, map[string]any{"server": u16Main, "token": strings.Repeat("a", 64)}).AssertForbidden()
	}
	env.client.ActingAs(env.member).GetJSON("/terminal/targets").AssertForbidden()

	// An admin of another team gets the same answer for a missing server and for another team's server.
	foreign := env.client.ActingAs(env.alex).PostJSON("/terminal/token", map[string]any{"server": u16Main})
	foreign.AssertForbidden().AssertJSONPath("error", terminalui.U16NotAllowedMessage)
	missing := env.client.ActingAs(env.alex).PostJSON("/terminal/token", map[string]any{"server": "does-not-exist"})
	missing.AssertForbidden().AssertJSONPath("error", terminalui.U16NotAllowedMessage)
	env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": u16Foreign}).
		AssertForbidden().AssertJSONPath("error", terminalui.U16NotAllowedMessage)
	env.client.ActingAs(env.alex).Get("/server/" + u16Main + "/terminal").AssertNotFound()

	// A container of another team's server is refused before any command runs.
	env.client.ActingAs(env.alex).PostJSON("/terminal/token", map[string]any{"server": u16Main, "container": "web-1"}).AssertForbidden()
	if len(env.remote.commands) != 0 || len(env.backend.checks) != 0 {
		t.Fatalf("a refused request reached a server: %v %v", env.remote.commands, env.backend.checks)
	}
}

func TestU16AnAdminOpensTheHostShellWithAOneTimeToken(t *testing.T) {
	env := u16Setup(t)

	token, status := env.token(env.jane, map[string]any{"server": u16Main})
	if status != 200 || len(token) != 64 {
		t.Fatalf("token = %q (%d)", token, status)
	}
	command, sessionID, status := env.redeem(env.jane, token)
	if status != 200 || len(sessionID) != 64 {
		t.Fatalf("redeem = %d %q", status, sessionID)
	}
	for _, fragment := range []string{
		"ssh -i '/var/www/html/storage/app/ssh/keys/ssh_key@" + u16KeyUUID + "'",
		"-o StrictHostKeyChecking=no",
		"-o RequestTTY=no",
		"-- 'root'@'10.0.0.5' ",
		" << \\COOLIFY",
		"exec $SHELL",
	} {
		if !strings.Contains(command, fragment) {
			t.Fatalf("the command is missing %q:\n%s", fragment, command)
		}
	}
	if strings.Contains(command, "ControlMaster") {
		t.Fatalf("the terminal command multiplexes:\n%s", command)
	}
	if len(env.keys) != 1 || !strings.HasSuffix(env.keys[0], "/ssh_key@"+u16KeyUUID) {
		t.Fatalf("the key file was not prepared: %v", env.keys)
	}

	// A token works once.
	if _, _, replay := env.redeem(env.jane, token); replay != 403 {
		t.Fatalf("a replayed token answered %d", replay)
	}

	env.client.ActingAs(env.jane).PostJSON("/terminal/session/check", map[string]any{"session_id": sessionID}).
		AssertOK().AssertJSONPath("active", true)
	env.client.AssertDatabaseHas("audit_events", db.Values{"event": "terminal.session.started"})

	// The terminal server reports the end without cookies.
	env.client.PostJSON("/terminal/session/end", map[string]any{"session_id": sessionID, "reason": "exited"}).AssertNoContent()
	env.client.AssertDatabaseHas("audit_events", db.Values{"event": "terminal.session.ended"})
	env.client.ActingAs(env.jane).PostJSON("/terminal/session/check", map[string]any{"session_id": sessionID}).AssertForbidden()

	// Rows with id 0 (team 0, server 0, key 0) were only read.
	env.client.AssertDatabaseHas("servers", db.Values{"id": 0, "uuid": u16Main, "name": u16Main})
	env.client.AssertDatabaseHas("teams", db.Values{"id": 0, "name": "Root Team"})
}

func TestU16ATokenBelongsToTheUserAndTheTeamThatAskedForIt(t *testing.T) {
	env := u16Setup(t)

	token, _ := env.token(env.jane, map[string]any{"server": u16Main})
	// Another admin of the same team cannot spend it, and the owner cannot spend it afterwards either:
	// a wrong redeem still uses the token up.
	if _, _, status := env.redeem(env.priya, token); status != 403 {
		t.Fatalf("another user redeemed the token: %d", status)
	}
	if _, _, status := env.redeem(env.jane, token); status != 403 {
		t.Fatalf("a token that was tried by the wrong user still worked: %d", status)
	}
	if _, _, status := env.redeem(env.alex, token); status != 403 {
		t.Fatalf("an admin of another team redeemed the token: %d", status)
	}

	// A made-up token, a short token and a token of the wrong length are refused alike.
	env.client.ActingAs(env.jane).PostJSON("/terminal/session", map[string]any{"token": strings.Repeat("z", 64)}).AssertForbidden()
	env.client.ActingAs(env.jane).PostJSON("/terminal/session", map[string]any{"token": "short"}).AssertUnprocessable()
	env.client.ActingAs(env.jane).PostJSON("/terminal/session", map[string]any{}).AssertUnprocessable()
}

func TestU16ARoleChangeStopsARedeemAndALiveSession(t *testing.T) {
	env := u16Setup(t)
	ctx := env.client.Context()

	token, _ := env.token(env.priya, map[string]any{"server": u16Main})
	if _, err := db.Table("team_user").WhereEq("user_id", 3).Update(ctx, db.Values{"role": "member"}); err != nil {
		t.Fatalf("demote: %v", err)
	}
	if _, _, status := env.redeem(env.priya, token); status != 403 {
		t.Fatalf("a demoted admin redeemed a token: %d", status)
	}

	if _, err := db.Table("team_user").WhereEq("user_id", 3).Update(ctx, db.Values{"role": "admin"}); err != nil {
		t.Fatalf("promote: %v", err)
	}
	token, _ = env.token(env.priya, map[string]any{"server": u16Main})
	_, sessionID, status := env.redeem(env.priya, token)
	if status != 200 {
		t.Fatalf("redeem = %d", status)
	}
	env.client.ActingAs(env.priya).PostJSON("/terminal/session/check", map[string]any{"session_id": sessionID}).AssertOK()

	if _, err := db.Table("team_user").WhereEq("user_id", 3).Update(ctx, db.Values{"role": "member"}); err != nil {
		t.Fatalf("demote: %v", err)
	}
	env.client.ActingAs(env.priya).PostJSON("/terminal/session/check", map[string]any{"session_id": sessionID}).AssertForbidden()

	// Another user cannot keep a session of someone else alive.
	token, _ = env.token(env.jane, map[string]any{"server": u16Main})
	_, janeSession, _ := env.redeem(env.jane, token)
	env.client.ActingAs(env.alex).PostJSON("/terminal/session/check", map[string]any{"session_id": janeSession}).AssertForbidden()
}

func TestU16ATerminalIsRefusedOnADisabledForceDisabledOrTransferredServer(t *testing.T) {
	env := u16Setup(t)

	for _, uuid := range []string{u16Disabled, u16Forced, u16Moved} {
		env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": uuid}).
			AssertForbidden().AssertJSONPath("error", "Terminal access is disabled on this server.")
	}
	// A key of another team does not open a shell, even when the terminal is on.
	token, status := env.token(env.jane, map[string]any{"server": u16WrongKey})
	if status != 200 {
		t.Fatalf("token for the server with a foreign key = %d", status)
	}
	if _, _, status := env.redeem(env.jane, token); status != 403 {
		t.Fatalf("a foreign key was used: %d", status)
	}

	// Turning the terminal off between the token and the redeem closes it.
	token, _ = env.token(env.jane, map[string]any{"server": u16Main})
	if _, err := db.Table("server_settings").WhereEq("server_id", 0).Update(env.client.Context(), db.Values{"is_terminal_enabled": false}); err != nil {
		t.Fatalf("turn the terminal off: %v", err)
	}
	if _, _, status := env.redeem(env.jane, token); status != 403 {
		t.Fatalf("redeem on a server whose terminal was turned off = %d", status)
	}
}

func TestU16TheTerminalNeedsASubscriptionOnCloud(t *testing.T) {
	env := u16Setup(t)

	token, _ := env.token(env.jane, map[string]any{"server": u16Main})
	env.backend.subscribed = false
	if _, _, status := env.redeem(env.jane, token); status != 403 {
		t.Fatalf("redeem without a subscription = %d", status)
	}
}

func TestU16ContainerSessionsCheckTheNameTheStateAndTheShell(t *testing.T) {
	env := u16Setup(t)

	// Names with shell syntax are refused before any command runs.
	for _, name := range []string{"a;rm -rf /", "$(id)", "a b", "-x", "a`id`"} {
		env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": u16Main, "container": name}).
			AssertUnprocessable().AssertJSONPath("error", "The container name is not valid.")
	}
	if len(env.remote.commands) != 0 || len(env.backend.checks) != 0 {
		t.Fatalf("a bad name reached the server: %v %v", env.remote.commands, env.backend.checks)
	}

	env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": u16Main, "container": "stopped-1"}).
		AssertUnprocessable().AssertJSONPath("error", "The container is not running.")

	// A running container with an open stdin starts in the console mode, and
	// the user may choose the shell.
	env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": u16Main, "container": "web-1"}).
		AssertOK().AssertJSONPath("mode", "attach").AssertJSONPath("attachAvailable", true).AssertJSONPath("hasShell", true)
	body := env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": u16Main, "container": "web-1", "mode": "shell"}).
		AssertOK().AssertJSONPath("mode", "shell")
	shellToken := body.JSON[map[string]any]()["token"].(string)

	command, _, status := env.redeem(env.jane, shellToken)
	if status != 200 || !strings.Contains(command, "docker exec -it 'web-1' sh -c ") {
		t.Fatalf("shell command (%d):\n%s", status, command)
	}

	attach := env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": u16Main, "container": "web-1"})
	attachToken := attach.JSON[map[string]any]()["token"].(string)
	command, _, status = env.redeem(env.jane, attachToken)
	if status != 200 || !strings.Contains(command, `docker logs --tail 200 'web-1' 2>&1; exec docker attach --detach-keys="ctrl-p,ctrl-q" --sig-proxy=false 'web-1'`) {
		t.Fatalf("attach command (%d):\n%s", status, command)
	}

	// The container is checked again when the token is redeemed.
	lateToken := env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": u16Main, "container": "web-1"}).
		JSON[map[string]any]()["token"].(string)
	env.backend.running[u16Main+":web-1"] = false
	if _, _, status := env.redeem(env.jane, lateToken); status != 403 {
		t.Fatalf("a stopped container was opened: %d", status)
	}

	// No shell in the image and no open stdin: the user is told, no token is issued.
	env.backend.running[u16Main+":web-1"] = true
	env.remote.hasShell, env.remote.stdin = false, false
	env.client.ActingAs(env.jane).PostJSON("/terminal/token", map[string]any{"server": u16Main, "container": "web-1"}).
		AssertUnprocessable().AssertJSONPath("error", "No shell is available in this container.")
}

func TestU16TheServerListHasOnlyTheTeamsTerminalServers(t *testing.T) {
	env := u16Setup(t)

	env.client.ActingAs(env.jane).PostJSON("/terminal/auth/ips", map[string]any{}).AssertOK().
		AssertJSONPath("ipAddresses.0", "10.0.0.5").
		AssertJSONPath("ipAddresses.1", "10.0.0.7").
		AssertJSONPath("ipAddresses.2", "10.0.0.8").
		AssertJSONPath("ipAddresses.3", "10.0.0.9")
	list := env.client.ActingAs(env.jane).PostJSON("/terminal/auth/ips", map[string]any{}).JSON[map[string][]string]()["ipAddresses"]
	for _, address := range list {
		if address == "10.0.9.9" || address == "10.0.0.6" {
			t.Fatalf("the list holds %s: %v", address, list)
		}
	}
	env.client.ActingAs(env.alex).PostJSON("/terminal/auth/ips", map[string]any{}).AssertOK().
		AssertJSONPath("ipAddresses.0", "10.0.9.9")
	env.client.ActingAs(env.jane).PostJSON("/terminal/auth", map[string]any{}).AssertOK().AssertJSONPath("authenticated", true)
}

func TestU16TheEndRouteTakesNoCookieAndIgnoresUnknownSessions(t *testing.T) {
	env := u16Setup(t)

	env.client.PostJSON("/terminal/session/end", map[string]any{"session_id": strings.Repeat("q", 64), "reason": "exited"}).AssertNoContent()
	env.client.PostJSON("/terminal/session/end", map[string]any{"session_id": strings.Repeat("q", 64), "reason": "because"}).AssertUnprocessable()
	env.client.PostJSON("/terminal/session/end", map[string]any{"session_id": "short", "reason": "exited"}).AssertUnprocessable()
	env.client.AssertDatabaseMissing("audit_events", db.Values{"event": "terminal.session.ended"})
}

func TestU16ThePagesRenderInsideTheirShells(t *testing.T) {
	env := u16Setup(t)

	env.client.ActingAs(env.jane).Get("/terminal").AssertOK().
		AssertInertia("Terminal/Index").
		AssertProp("servers.0.uuid", u16Main).
		AssertProp("servers.1.uuid", u16WrongKey)
	env.client.ActingAs(env.jane).Get("/server/"+u16Main+"/terminal").AssertOK().
		AssertInertia("Server/Terminal").
		AssertProp("server.uuid", u16Main).
		AssertProp("enabled", true)
	env.client.ActingAs(env.jane).Get("/server/"+u16Disabled+"/terminal").AssertOK().AssertProp("enabled", false)
	env.client.ActingAs(env.jane).Get("/server/" + u16Foreign + "/terminal").AssertNotFound()
	env.client.ActingAs(env.alex).Get("/terminal").AssertOK().AssertProp("servers.0.uuid", u16Foreign)
}

func TestU16TheTargetListNamesRunningContainersAndHidesSSHErrors(t *testing.T) {
	env := u16Setup(t)

	list := env.client.ActingAs(env.jane).GetJSON("/terminal/targets").AssertOK().
		AssertJSONPath("containers.0.name", "web-1").
		AssertJSONPath("containers.0.value", u16Main+":web-1")
	if strings.Contains(list.Body, "old-2") || strings.Contains(list.Body, "bad;name") {
		t.Fatalf("the list holds a stopped container or a bad name: %s", list.Body)
	}

	env.remote.fail = errors.New(u16LeakyText)
	failed := env.client.ActingAs(env.jane).GetJSON("/terminal/targets").AssertOK()
	if strings.Contains(failed.Body, "Permission denied") || strings.Contains(failed.Body, "ssh_key@") {
		t.Fatalf("the raw SSH error reached the browser: %s", failed.Body)
	}
	failed.AssertSee("Could not connect to " + u16Main)

	env.client.ActingAs(env.jane).GetJSON("/terminal/config").AssertOK().AssertJSONPath("protocol", "")
}
