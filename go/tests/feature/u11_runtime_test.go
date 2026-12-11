package feature_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/web"
	"golang.org/x/crypto/bcrypt"

	"app/bootstrap"
	"app/handlers/runtimeui"
	"app/internal/serverops"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-11 Go gate: the logs, terminal, metrics and traffic
// screens of an application, a standalone database and a service, with the
// server answering through a fake transport instead of SSH.

const (
	u11Project     = "u11-project-0001"
	u11Environment = "u11-environment-0001"
	u11Application = "u11-app-0001"
	u11Database    = "u11-db-0001"
	u11Service     = "u11-service-0001"
	u11Secret      = "hunter2-very-secret-value"
)

var u11Tables = []string{
	"users", "teams", "team_user", "instance_settings", "projects", "project_settings", "environments",
	"applications", "application_settings", "application_previews", "servers", "server_settings",
	"standalone_dockers", "standalone_postgresqls", "services", "service_applications", "service_databases",
	"activity_log", "audit_events", "environment_variables", "additional_destinations",
}

// u11Remote answers the commands of the runtime screens.
type u11Remote struct {
	commands []string
}

func (r *u11Remote) Execute(_ context.Context, commands []string, _ serverops.ExecOptions) (string, error) {
	joined := strings.Join(commands, "\n")
	r.commands = append(r.commands, joined)
	switch {
	case strings.Contains(joined, "coolify-sentinel"):
		return `[{"time":1000,"percent":1.5,"used":2097152}]` + "\x1e" + `[{"time":1000,"percent":1.5,"used":2097152}]`, nil
	case strings.Contains(joined, "docker ps"):
		return strings.Join([]string{
			`{"ID":"a1","Names":"` + u11Application + `-1001","State":"running","Labels":"coolify.applicationUuid=` + u11Application + `,coolify.pullRequestId=0,com.docker.compose.service=web"}`,
			`{"ID":"a2","Names":"` + u11Application + `-pr-7-2002","State":"running","Labels":"coolify.applicationUuid=` + u11Application + `,coolify.pullRequestId=7"}`,
		}, "\n"), nil
	case strings.Contains(joined, "docker logs"):
		return "2026-12-10T10:00:02.000000000Z second line " + u11Secret + "\n2026-12-10T10:00:01.000000000Z first line", nil
	case strings.Contains(joined, "OpenStdin"):
		return "true", nil
	case strings.Contains(joined, "docker exec"):
		return "", nil
	}

	return "", nil
}

func u11UseRemote(t *testing.T) *u11Remote {
	t.Helper()
	remote := &u11Remote{}
	previous := runtimeui.U11RemoteFor
	runtimeui.U11RemoteFor = func(context.Context, *models.Server) (runtimeui.U11Remote, error) { return remote, nil }
	t.Cleanup(func() {
		runtimeui.U11RemoteFor = previous
		runtimeui.U11IssueTerminalSession = nil
	})

	return remote
}

func u11Base(kind, uuid string) string {
	return "/project/" + u11Project + "/environment/" + u11Environment + "/" + kind + "/" + uuid
}

func TestU11TheScreensRenderInsideTheResourceFrame(t *testing.T) {
	client, user := u11Client(t)
	app := u11Base("application", u11Application)

	client.ActingAs(user).Get(app+"/logs").AssertOK().
		AssertInertia("Project/Application/Logs").
		AssertProp("screen.application.uuid", u11Application).
		AssertProp("logs.base", app)
	client.ActingAs(user).Get(app + "/terminal").AssertOK().AssertInertia("Project/Application/Terminal")
	client.ActingAs(user).Get(app+"/metrics?interval=60").AssertOK().
		AssertInertia("Project/Application/Metrics").
		AssertProp("metrics.interval", 60).
		AssertProp("metrics.availability", "").
		AssertProp("metrics.live", true)
	client.ActingAs(user).Get(app+"/metrics?interval=720").AssertOK().AssertProp("metrics.live", false)
	client.ActingAs(user).Get(app+"/analytics?range=bogus").AssertOK().
		AssertInertia("Project/Application/Analytics").
		AssertProp("traffic.range", "24h").
		AssertProp("traffic.enabled", false)

	database := u11Base("database", u11Database)
	client.ActingAs(user).Get(database+"/logs").AssertOK().
		AssertInertia("Project/Database/Logs").
		AssertProp("page.resource.kind", "database")
	client.ActingAs(user).Get(database + "/terminal").AssertOK().AssertInertia("Project/Database/Terminal")
	client.ActingAs(user).Get(database + "/metrics").AssertOK().AssertInertia("Project/Database/Metrics")

	service := u11Base("service", u11Service)
	client.ActingAs(user).Get(service+"/logs").AssertOK().
		AssertInertia("Service/Logs").
		AssertProp("service.uuid", u11Service)
	client.ActingAs(user).Get(service + "/terminal").AssertOK().AssertInertia("Service/Terminal")
	client.ActingAs(user).Get(service + "/analytics").AssertOK().AssertInertia("Service/Analytics")

	client.ActingAs(user).Get(u11Base("application", "missing") + "/logs").AssertNotFound()
}

func TestU11TheLogsListTheContainersByDeploymentAndStreamTheirOutput(t *testing.T) {
	client, user := u11Client(t)
	remote := u11UseRemote(t)
	app := u11Base("application", u11Application)

	client.ActingAs(user).GetJSON(app+"/logs/containers").AssertOK().
		AssertJSONPath("canReadLogs", true).
		AssertJSONPath("selection.deployment", "0").
		AssertJSONPath("selection.deployments.0.label", "Production").
		AssertJSONPath("selection.deployments.1.label", "PR #7").
		AssertJSONPath("selection.sources.0.container", u11Application+"-1001")
	client.ActingAs(user).GetJSON(app+"/logs/containers?pull_request_id=7").AssertOK().
		AssertJSONPath("selection.deployment", "7").
		AssertJSONPath("selection.sources.0.container", u11Application+"-pr-7-2002")

	sources := `[{"server":"u11-server-0001","container":"` + u11Application + `-1001","label":"web"}]`
	query := "?sources=" + url.QueryEscape(sources)
	view := client.ActingAs(user).GetJSON(app + "/logs/data" + query).AssertOK()
	view.AssertSee("first line")
	if !strings.Contains(strings.Join(remote.commands, "\n"), "docker logs -n 100 -t "+u11Application+"-1001") {
		t.Fatalf("the log command was not the expected tail: %v", remote.commands)
	}

	client.ActingAs(user).GetJSON(app + "/logs/data" + query + "&mode=copy").AssertOK().
		AssertSee("[REDACTED]").
		AssertSee("first line")
	client.ActingAs(user).Get(app+"/logs/data"+query+"&mode=download").AssertOK().
		AssertHeader("Content-Disposition", `attachment; filename="`+u11Application+`-1001-logs.txt"`)
}

func TestU11ALogReadOfAForeignContainerIsRefusedBeforeAnyCommandRuns(t *testing.T) {
	client, user := u11Client(t)
	remote := u11UseRemote(t)
	app := u11Base("application", u11Application)

	for _, sources := range []string{
		`[{"server":"u11-server-0001","container":"coolify-proxy","label":"proxy"}]`,
		`[{"server":"u11-server-0001","container":"a b; rm -rf /","label":"bad"}]`,
		`[{"server":"another-server","container":"` + u11Application + `-1","label":"web"}]`,
		`[{"server":"u11-server-0001","container":"` + u11Application + `-1","label":"a\tb"}]`,
	} {
		client.ActingAs(user).Get(app + "/logs/data?mode=copy&sources=" + url.QueryEscape(sources)).AssertForbidden()
	}
	if len(remote.commands) != 0 {
		t.Fatalf("a refused read ran commands: %v", remote.commands)
	}
}

func TestU11TheTimestampFlagIsSavedForAnApplicationADatabaseAndAService(t *testing.T) {
	client, user := u11Client(t)

	client.ActingAs(user).
		PostJSON(u11Base("application", u11Application)+"/logs/timestamps", map[string]any{"container": u11Application + "-1001", "value": true}).
		AssertOK()
	client.AssertDatabaseHas("application_settings", db.Values{"application_id": 1, "is_include_timestamps": true})

	// The seeded database is row 0, which the model writes refuse.
	client.ActingAs(user).
		PostJSON(u11Base("database", u11Database)+"/logs/timestamps", map[string]any{"container": u11Database, "value": true}).
		AssertOK()
	client.AssertDatabaseHas("standalone_postgresqls", db.Values{"id": 0, "is_include_timestamps": true})

	client.ActingAs(user).
		PostJSON(u11Base("service", u11Service)+"/logs/timestamps", map[string]any{"container": "web-" + u11Service, "value": true}).
		AssertOK()
	client.AssertDatabaseHas("service_applications", db.Values{"name": "web", "is_include_timestamps": true})

	client.ActingAs(user).
		PostJSON(u11Base("service", u11Service)+"/logs/timestamps", map[string]any{"container": "ghost-" + u11Service, "value": true}).
		AssertStatus(422)
}

func TestU11TheTerminalChecksTheTargetBeforeItIssuesASession(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)
	app := u11Base("application", u11Application)

	client.ActingAs(user).GetJSON(app+"/terminal/containers").AssertOK().
		AssertJSONPath("containers.0.value", "u11-server-0001:"+u11Application+"-1001").
		AssertJSONPath("servers.0.terminalEnabled", true)

	target := "u11-server-0001:" + u11Application + "-1001"
	// U-16 wires the hook when the routes register; this test checks the
	// answer of a page whose terminal service is missing.
	runtimeui.U11IssueTerminalSession = nil
	client.ActingAs(user).PostJSON(app+"/terminal/session", map[string]any{"container": target}).
		AssertStatus(501)

	var issued string
	runtimeui.U11IssueTerminalSession = func(_ *web.Request, _ *models.Server, container, mode string) (string, error) {
		issued = container + "/" + mode
		return "token-123", nil
	}
	client.ActingAs(user).PostJSON(app+"/terminal/session", map[string]any{"container": target}).
		AssertOK().
		AssertJSONPath("token", "token-123").
		AssertJSONPath("mode", "attach")
	if issued != u11Application+"-1001/attach" {
		t.Fatalf("issued = %q", issued)
	}
	client.ActingAs(user).PostJSON(app+"/terminal/session", map[string]any{"container": target, "mode": "shell"}).
		AssertJSONPath("mode", "shell")

	for _, bad := range []string{"u11-server-0001:coolify-proxy", "other:" + u11Application + "-1001"} {
		client.ActingAs(user).PostJSON(app+"/terminal/session", map[string]any{"container": bad}).AssertStatus(403)
	}
	client.ActingAs(user).PostJSON(app+"/terminal/session", map[string]any{"container": "u11-server-0001:bad name"}).AssertStatus(422)
	client.ActingAs(user).PostJSON(app+"/terminal/session", map[string]any{"container": "default"}).AssertStatus(422)
}

func TestU11OnlyAnAdminReachesTheTerminal(t *testing.T) {
	client, _ := u11Client(t)
	u11UseRemote(t)
	member, err := model.Query[models.User]().WhereEq("email", "member@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	app := u11Base("application", u11Application)

	client.ActingAs(&member).Get(app + "/terminal").AssertForbidden()
	client.ActingAs(&member).GetJSON(app + "/terminal/containers").AssertForbidden()
	client.ActingAs(&member).Get(app + "/logs").AssertOK()
	// A member who cannot update the resource does not read its logs.
	client.ActingAs(&member).GetJSON(app+"/logs/containers").AssertOK().AssertJSONPath("canReadLogs", false)
}

func TestU11TheMetricsReadTheContainerHistoryFromSentinel(t *testing.T) {
	client, user := u11Client(t)
	remote := u11UseRemote(t)
	app := u11Base("application", u11Application)

	client.ActingAs(user).GetJSON(app+"/metrics/data?interval=5").AssertOK().
		AssertJSONPath("state", "ok").
		AssertJSONPath("cpu.0.1", 1.5).
		AssertJSONPath("memory.0.1", 2)
	if !strings.Contains(strings.Join(remote.commands, "\n"), "/api/container/"+u11Application+"/cpu/history?from=") {
		t.Fatalf("the Sentinel container endpoint was not read: %v", remote.commands)
	}

	client.ActingAs(user).GetJSON(u11Base("database", u11Database)+"/metrics/data").AssertOK().
		AssertJSONPath("state", "ok")

	if _, err := db.Table("server_settings").WhereEq("server_id", 1).Update(client.Context(), db.Values{"is_metrics_enabled": false}); err != nil {
		t.Fatalf("turn metrics off: %v", err)
	}
	client.ActingAs(user).GetJSON(app+"/metrics/data").AssertOK().AssertJSONPath("state", "disabled")
	client.ActingAs(user).Get(app+"/metrics").AssertOK().AssertProp("metrics.availability", "disabled")
}

func TestU11TheTrafficScreenNamesAServerWithoutAnalytics(t *testing.T) {
	client, user := u11Client(t)
	u11UseRemote(t)

	client.ActingAs(user).GetJSON(u11Base("application", u11Application)+"/analytics/data").AssertOK().
		AssertJSONPath("enabled", false).
		AssertJSONPath("serverUuid", "u11-server-0001")
	client.ActingAs(user).GetJSON(u11Base("service", u11Service)+"/analytics/data?range=7d").AssertOK().
		AssertJSONPath("range", "7d")
}

func TestU11ASelectionGroupsTheContainersByDeploymentAndService(t *testing.T) {
	containers := []runtimeui.U11Container{
		{Server: "s1", ServerName: "one", Name: "web-abc-1", State: "running", Service: "web", Deployment: "0"},
		{Server: "s1", ServerName: "one", Name: "web-abc-2", State: "exited", Service: "web", Deployment: "0"},
		{Server: "s1", ServerName: "one", Name: "db-abc-1", State: "exited", Service: "db", Deployment: "0"},
		{Server: "s1", ServerName: "one", Name: "web-abc-pr-3", State: "running", Service: "web", Deployment: "3"},
	}
	selection := runtimeui.U11SelectTargets(containers, "", "", true)
	if selection.Deployment != "0" || selection.Service != "web" || len(selection.Sources) != 2 {
		t.Fatalf("selection = %+v", selection)
	}
	if selection.Services[0].Label != "db" || selection.Services[0].Dot != "error" || selection.Services[1].Description != "2 containers" {
		t.Fatalf("services = %+v", selection.Services)
	}
	if selection.Deployments[1].Label != "PR #3" {
		t.Fatalf("deployments = %+v", selection.Deployments)
	}
	if got := runtimeui.U11SelectTargets(containers, "3", "", true); got.Deployment != "3" || got.Service != "" {
		t.Fatalf("pull request selection = %+v", got)
	}
}

func u11Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u11DatabaseURL(t),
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
	u11Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

func u11DatabaseURL(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the runtime screen tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u11")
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
	for _, table := range u11Tables {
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

func u11Insert(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()
	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("seed %s: %v", table, err)
	}
}

func u11Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte("Password1!"), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)

	u11Insert(t, ctx, "instance_settings", db.Values{"id": 0})
	u11Insert(t, ctx, "teams", db.Values{"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now})
	u11Insert(t, ctx, "users", db.Values{
		"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "password": hashed,
		"current_team_id": 0, "email_verified_at": now, "created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "users", db.Values{
		"id": 2, "name": "Sam Member", "email": "member@example.com", "password": hashed,
		"current_team_id": 0, "email_verified_at": now, "created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "team_user", db.Values{"team_id": 0, "user_id": 1, "role": "owner", "created_at": now, "updated_at": now})
	u11Insert(t, ctx, "team_user", db.Values{"team_id": 0, "user_id": 2, "role": "member", "created_at": now, "updated_at": now})
	u11Insert(t, ctx, "projects", db.Values{"id": 1, "uuid": u11Project, "name": "U11 Project", "team_id": 0, "created_at": now, "updated_at": now})
	u11Insert(t, ctx, "project_settings", db.Values{"id": 1, "project_id": 1})
	u11Insert(t, ctx, "environments", db.Values{"id": 1, "uuid": u11Environment, "name": "production", "project_id": 1})
	u11Insert(t, ctx, "servers", db.Values{
		"id": 1, "uuid": "u11-server-0001", "name": "u11-server", "ip": "127.0.0.1", "team_id": 0,
		"private_key_id": 0, "proxy": `{"type":"TRAEFIK"}`, "created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "server_settings", db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true, "server_role": "both",
		"is_terminal_enabled": true, "is_metrics_enabled": true, "sentinel_token": crypt.NewEncrypted("sentinel-token-1"),
	})
	u11Insert(t, ctx, "standalone_dockers", db.Values{
		"id": 1, "uuid": "u11-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 1, "created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "applications", db.Values{
		"id": 1, "uuid": u11Application, "name": "u11-app", "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"build_pack": "railpack", "git_repository": "https://github.com/example/repo", "git_branch": "main",
		"status": "running:healthy", "created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "application_settings", db.Values{"id": 1, "application_id": 1})
	u11Insert(t, ctx, "standalone_postgresqls", db.Values{
		"id": 0, "uuid": u11Database, "name": "u11-db", "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"image": "postgres:16-alpine", "status": "running:healthy",
		"postgres_user": "postgres", "postgres_password": crypt.NewEncrypted(u11Secret), "postgres_db": "postgres",
		"created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "services", db.Values{
		"id": 1, "uuid": u11Service, "name": "u11-service", "environment_id": 1,
		"server_id": 1, "destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"docker_compose_raw": "services:\n  web:\n    image: nginx:alpine\n",
	})
	u11Insert(t, ctx, "service_applications", db.Values{
		"id": 1, "uuid": "u11-service-web", "name": "web", "service_id": 1, "status": "running:healthy",
		"created_at": now, "updated_at": now,
	})
	u11Insert(t, ctx, "environment_variables", db.Values{
		"id": 1, "uuid": "u11-variable-0001", "key": "API_SECRET", "value": crypt.NewEncrypted(u11Secret),
		"is_shown_once": true, "resourceable_type": models.ApplicationMorphName, "resourceable_id": 1,
		"created_at": now, "updated_at": now,
	})

	for _, table := range u11Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}

// u11cLeakyError is what a failed SSH call looks like: it names the key file.
const u11cLeakyError = "ssh: /var/www/html/storage/app/ssh/keys/ssh_key@u11: Permission denied (publickey)"

const u11cPublicMessage = "Could not connect to u11-server. Check that the server is reachable and its SSH key is valid."

// u11cFailingRemote fails every command with the raw SSH error.
type u11cFailingRemote struct{}

func (u11cFailingRemote) Execute(context.Context, []string, serverops.ExecOptions) (string, error) {
	return "", errors.New(u11cLeakyError)
}

func TestU11CTheRuntimeScreensNeverShowTheRawSSHError(t *testing.T) {
	client, user := u11Client(t)
	previous := runtimeui.U11RemoteFor
	t.Cleanup(func() { runtimeui.U11RemoteFor = previous })
	app := u11Base("application", u11Application)

	runtimeui.U11RemoteFor = func(context.Context, *models.Server) (runtimeui.U11Remote, error) {
		return u11cFailingRemote{}, nil
	}
	client.ActingAs(user).GetJSON(app+"/logs/containers").AssertOK().
		AssertJSONPath("serverErrors.u11-server-0001", u11cPublicMessage)
	client.ActingAs(user).GetJSON(app+"/terminal/containers").AssertOK().
		AssertJSONPath("errors.u11-server-0001", u11cPublicMessage)

	runtimeui.U11RemoteFor = func(context.Context, *models.Server) (runtimeui.U11Remote, error) {
		return nil, errors.New(u11cLeakyError)
	}
	client.ActingAs(user).GetJSON(app+"/metrics/data?interval=5").AssertOK().
		AssertJSONPath("state", "unavailable").
		AssertJSONPath("error", u11cPublicMessage)
}
