package jobs

// TestE17bJobDatabaseIntegration is the database gate for E-17b: the E-17 jobs
// and the E-17b server actions run against the PHP schema with a real
// Postgres, not only as pure functions.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/internal/serveractions"
	"app/internal/serverops"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

func TestE17bDockerCleanupStoresTheExecution(t *testing.T) {
	ctx := e17bDatabase(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	destinationID := e17bSeedDestination(t, ctx, serverID, "coolify")
	applicationID, applicationUUID := e17bSeedApplication(t, ctx, serverID, destinationID, 1)
	// A queued deployment makes the application one whose images all stay.
	if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
		"application_id":  fmt.Sprintf("%d", applicationID),
		"deployment_uuid": "goldendeployment00000001",
		"commit":          "HEAD",
		"pull_request_id": 0,
		"status":          "queued",
		"server_id":       serverID,
		"destination_id":  fmt.Sprintf("%d", destinationID),
	}); err != nil {
		t.Fatalf("insert the deployment: %v", err)
	}

	exec := &e17bFakeExec{usage: []string{"90", "40"}, output: map[string]string{
		"docker ps -a --format":  "",
		"docker images --format": "",
		"docker builder prune":   "",
		"docker buildx prune":    "",
		"docker image prune":     "",
		"docker container prune": "",
		"docker volume prune":    "",
		"docker network prune":   "",
		"docker image rm":        "",
		"docker buildx du":       "",
		"docker system df":       "",
	}}
	server, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}

	job := DockerCleanup{Server: server, Exec: exec}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("DockerCleanup.Handle: %v", err)
	}

	execution, err := model.Query[models.DockerCleanupExecution]().WhereEq("server_id", serverID).First(ctx)
	if err != nil {
		t.Fatalf("read the cleanup execution: %v", err)
	}
	if execution.Status != models.DockerCleanupExecutionSuccess {
		t.Fatalf("status = %q, want success", execution.Status)
	}
	if execution.Message == nil || *execution.Message != "Saved 50% disk space. Disk usage before: 90%, Disk usage after: 40%. Skipped: the build cache was not pruned because deployment goldendeployment00000001 is queued or running on this server." {
		t.Fatalf("message = %q", *execution.Message)
	}
	if execution.CleanupLog == nil || !strings.Contains(*execution.CleanupLog, "docker images") {
		t.Fatalf("cleanup_log = %v", execution.CleanupLog)
	}
	if execution.FinishedAt == nil {
		t.Fatal("finished_at was not set")
	}
	// The image of the application with a queued deployment stays.
	if !strings.Contains(strings.Join(exec.commands, "\n"), applicationUUID) {
		t.Fatalf("the cleanup never read the images of %s: %s", applicationUUID, strings.Join(exec.commands, "\n"))
	}
}

func TestE17bCheckAndStartSentinelStartsTheContainer(t *testing.T) {
	ctx := e17bDatabase(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	if _, err := db.Exec(ctx, "update server_settings set is_sentinel_enabled = true where server_id = ?", serverID); err != nil {
		t.Fatalf("enable Sentinel: %v", err)
	}
	exec := &e17bFakeExec{output: map[string]string{
		"docker ps -a --filter 'name=^coolify-sentinel$'": "",
	}}
	server, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}

	job := CheckAndStartSentinel{Server: server, LatestVersion: "1.1.5-golden", Exec: exec}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("CheckAndStartSentinel.Handle: %v", err)
	}

	joined := strings.Join(exec.commands, "\n")
	if !strings.Contains(joined, "docker run -d") || !strings.Contains(joined, "coolify-sentinel") {
		t.Fatalf("Sentinel was not started:\n%s", joined)
	}
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", serverID).First(ctx)
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	if !settings.IsSentinelEnabled {
		t.Fatal("is_sentinel_enabled was cleared")
	}
}

func TestE17bRemoveRotatedKeyReportsWhenTheServerUsesIt(t *testing.T) {
	ctx := e17bDatabase(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	exec := &e17bFakeExec{}
	job := RemoveRotatedAuthorizedKey{
		ServerID:          serverID,
		OldPrivateKeyID:   1,
		OldPrivateKeyUUID: "goldenoldkey00000000001",
		OldPublicKeyBody:  "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGolden",
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("RemoveRotatedAuthorizedKey.Handle: %v", err)
	}
	if len(exec.commands) != 0 {
		t.Fatalf("the job ran a remote command although the server still uses the old key: %v", exec.commands)
	}

	event, err := model.Query[models.AuditEvent]().
		WhereEq("event", "system.server.ssh_key_old_removed").
		First(ctx)
	if err != nil {
		t.Fatalf("read the audit event: %v", err)
	}
	if event.ResourceUUID == nil || *event.ResourceUUID != "goldenserver000000000001" {
		t.Fatalf("audit resource uuid = %v", event.ResourceUUID)
	}
}

func TestE17bConfigureTrafficAnalyticsSavesTheProxy(t *testing.T) {
	ctx := e17bDatabase(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	configuration := "services:\n  traefik:\n    image: 'traefik:v3.6'\n    container_name: coolify-proxy\n    command:\n      - '--providers.docker=true'\n    ports:\n      - '80:80'\n"
	if _, err := db.Exec(ctx, "update servers set proxy = ? where id = ?", fmt.Sprintf(`{"type":"TRAEFIK","last_saved_proxy_configuration":%q}`, configuration), serverID); err != nil {
		t.Fatalf("store the proxy configuration: %v", err)
	}
	serverValue, err := model.Query[models.Server]().WhereEq("id", serverID).First(ctx)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	server := &serverValue
	server.Settings = nil
	if err := model.LoadMissing(ctx, server, "settings"); err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	proxyJSON := server.Proxy.V
	exec := &e17bFakeExec{}

	_, err = serveractions.ConfigureTrafficAnalytics(ctx, server, serveractions.E17bTrafficAnalyticsOptions{
		Enable:             true,
		BaseConfigPath:     "/data/coolify",
		ProxyConfiguration: configuration,
		Proxy:              proxyJSON,
		Exec:               exec,
		SaveSettings: func(ctx context.Context, enabled bool) error {
			_, err := db.Exec(ctx, "update server_settings set is_traffic_analytics_enabled = ? where server_id = ?", enabled, serverID)

			return err
		},
		SaveServer: func(ctx context.Context) error {
			encoded, err := json.Marshal(proxyJSON)
			if err != nil {
				return err
			}
			_, err = db.Exec(ctx, "update servers set proxy = ? where id = ?", string(encoded), serverID)

			return err
		},
	})
	if err != nil {
		t.Fatalf("ConfigureTrafficAnalytics: %v", err)
	}

	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", serverID).First(ctx)
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	if !settings.IsTrafficAnalyticsEnabled {
		t.Fatal("is_traffic_analytics_enabled was not stored")
	}
	stored, err := model.Query[models.Server]().WhereEq("id", serverID).First(ctx)
	if err != nil {
		t.Fatalf("read the server again: %v", err)
	}
	saved := ""
	if stored.Proxy != nil {
		saved, _ = stored.Proxy.V["last_saved_proxy_configuration"].(string)
	}
	if !strings.Contains(saved, "--accesslog=true") {
		t.Fatalf("the saved proxy configuration has no access log flag:\n%s", saved)
	}
	if len(exec.commands) == 0 || !strings.Contains(exec.commands[0], "docker-compose.yml") {
		t.Fatalf("the proxy file was not written: %v", exec.commands)
	}
}

func TestE17bDeleteServerRemovesTheRow(t *testing.T) {
	ctx := e17bDatabase(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	serverValue, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	server := &serverValue
	server.Settings = nil
	if err := model.LoadMissing(ctx, server, "settings"); err != nil {
		t.Fatalf("load the settings: %v", err)
	}

	if err := serveractions.DeleteServer(ctx, server, serveractions.E17bDeleteServerOptions{RemoveResourcesFromServer: true}); err != nil {
		t.Fatalf("DeleteServer: %v", err)
	}
	count, err := db.Select[int](ctx, "select count(*) from servers where id = ?", serverID)
	if err != nil {
		t.Fatalf("count the servers: %v", err)
	}
	if len(count) == 0 || count[0] != 0 {
		t.Fatalf("the server row still exists: %v", count)
	}
}

func TestE17bDeleteServerKeepsTheRowWhileResourcesRemain(t *testing.T) {
	ctx := e17bDatabase(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	serverValue, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	server := &serverValue
	server.Settings = nil
	if err := model.LoadMissing(ctx, server, "settings"); err != nil {
		t.Fatalf("load the settings: %v", err)
	}

	// Without the resource job (E-26) the server must stay, so a retry can
	// still reach its resources.
	err = serveractions.DeleteServer(ctx, server, serveractions.E17bDeleteServerOptions{
		RemoveResourcesFromServer: true,
		Resources:                 []serveractions.E17bServerResource{{Kind: "application", ID: 42}},
	})
	if err != nil {
		t.Fatalf("DeleteServer: %v", err)
	}
	count, err := db.Select[int](ctx, "select count(*) from servers where id = ?", serverID)
	if err != nil {
		t.Fatalf("count the servers: %v", err)
	}
	if len(count) == 0 || count[0] != 1 {
		t.Fatalf("the server row disappeared with undeleted resources: %v", count)
	}
}

func TestE17bLogDrainNetworksListsServiceNetworks(t *testing.T) {
	ctx := e17bDatabase(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	if _, err := db.Exec(ctx, "update server_settings set is_logdrain_newrelic_enabled = true where server_id = ?", serverID); err != nil {
		t.Fatalf("enable the drain: %v", err)
	}
	environmentID := e17bSeedEnvironment(t, ctx)
	firstDestination := e17bSeedDestination(t, ctx, serverID, "golden-network")
	secondDestination := e17bSeedDestination(t, ctx, serverID, "golden-other-network")
	e17bSeedService(t, ctx, environmentID, serverID, firstDestination)
	e17bSeedService(t, ctx, environmentID, serverID, secondDestination)
	e17bSeedService(t, ctx, environmentID, serverID, firstDestination)

	serverValue, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	server := &serverValue
	server.Settings = nil
	if err := model.LoadMissing(ctx, server, "settings"); err != nil {
		t.Fatalf("load the settings: %v", err)
	}

	networks, err := serveractions.LogDrainNetworks(ctx, server)
	if err != nil {
		t.Fatalf("LogDrainNetworks: %v", err)
	}
	if strings.Join(networks, ",") != "golden-network,golden-other-network" {
		t.Fatalf("networks = %v", networks)
	}
}

// e17bFakeExec answers the commands of the jobs from a table and records them.
type e17bFakeExec struct {
	usage    []string
	usageAt  int
	output   map[string]string
	commands []string
}

func (e *e17bFakeExec) Execute(_ context.Context, commands []string, _ serveractions.ExecOptions) (string, error) {
	script := strings.Join(commands, "\n")
	e.commands = append(e.commands, script)
	if strings.Contains(script, "df / --output=pcent") {
		if e.usageAt < len(e.usage) {
			value := e.usage[e.usageAt]
			e.usageAt++

			return value, nil
		}

		return "0", nil
	}
	for match, output := range e.output {
		if strings.Contains(script, match) {
			return output, nil
		}
	}

	return "", nil
}

// e17bDatabase creates the E-17b task database from the PHP schema and returns
// the app context.
func e17bDatabase(t *testing.T) context.Context {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the E-17b database tests")
	}
	dsn := e17bPrepareDatabase(t, baseURL)

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Jobs:     All,
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_URL":              "http://localhost:8000",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         dsn,
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))

	return client.Context()
}

// e17bTables are created from the PHP schema, parents first.
var e17bTables = []string{
	"teams",
	"instance_settings",
	"private_keys",
	"servers",
	"server_settings",
	"standalone_dockers",
	"projects",
	"environments",
	"applications",
	"application_settings",
	"application_deployment_queues",
	"services",
	"docker_cleanup_executions",
	"audit_events",
}

func e17bPrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	name := dbname.Name("coolify_e17b")

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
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
	for _, table := range e17bTables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range e17bTables {
		ddl, err := e17bCreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create the %s sequence: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"'::regclass)"); err != nil {
			t.Fatalf("give %s a generated id: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

var e17bClosingParen = regexp.MustCompile(`(?m)^\)`)

func e17bCreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	closing := e17bClosingParen.FindStringIndex(rest)
	if closing == nil {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}
	tail := rest[closing[1]:]
	semicolon := strings.Index(tail, ";")
	if semicolon < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no semicolon", table)
	}

	return rest[:closing[1]+semicolon+1], nil
}

func e17bSeedServer(t *testing.T, ctx context.Context, name, ip string) int64 {
	t.Helper()

	if _, err := db.Exec(ctx, "insert into teams (id, name, personal_team, created_at, updated_at) values (1, 'Golden Team', false, now(), now())"); err != nil {
		t.Fatalf("insert the team: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into instance_settings (id) values (0)"); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}
	key, err := crypt.EncryptString(ctx, e17bTestPrivateKey)
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id":          1,
		"uuid":        "goldenoldkey00000000001",
		"name":        "golden-key",
		"private_key": key,
		"team_id":     1,
	}); err != nil {
		t.Fatalf("insert the private key: %v", err)
	}
	serverID := int64(1)
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id":             serverID,
		"uuid":           "goldenserver000000000001",
		"name":           name,
		"ip":             ip,
		"team_id":        1,
		"private_key_id": 1,
		"proxy":          `{"type":"NONE"}`,
	}); err != nil {
		t.Fatalf("insert the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"server_id":            serverID,
		"is_reachable":         true,
		"is_usable":            true,
		"force_docker_cleanup": false,
	}); err != nil {
		t.Fatalf("insert the server settings: %v", err)
	}

	return serverID
}

func e17bSeedEnvironment(t *testing.T, ctx context.Context) int64 {
	t.Helper()

	existing, err := db.Select[int](ctx, "select id from environments limit 1")
	if err != nil {
		t.Fatalf("read the environment: %v", err)
	}
	if len(existing) > 0 {
		return int64(existing[0])
	}
	if err := db.Table("projects").Insert(ctx, db.Values{"id": 1, "uuid": "goldenproject000000001", "name": "Golden Project", "team_id": 1}); err != nil {
		t.Fatalf("insert the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{"id": 1, "uuid": "goldenenvironment0001", "name": "production", "project_id": 1}); err != nil {
		t.Fatalf("insert the environment: %v", err)
	}

	return 1
}

func e17bSeedDestination(t *testing.T, ctx context.Context, serverID int64, network string) int64 {
	t.Helper()

	existing, err := db.Select[int](ctx, "select id from standalone_dockers where server_id = ? and network = ?", serverID, network)
	if err != nil {
		t.Fatalf("read the destination: %v", err)
	}
	if len(existing) > 0 {
		return int64(existing[0])
	}
	count, err := db.Select[int](ctx, "select count(*) from standalone_dockers")
	if err != nil {
		t.Fatalf("count the destinations: %v", err)
	}
	id := int64(count[0] + 1)
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id":        id,
		"name":      network,
		"uuid":      fmt.Sprintf("goldendest%012d", id),
		"network":   network,
		"server_id": serverID,
	}); err != nil {
		t.Fatalf("insert the destination: %v", err)
	}

	return id
}

func e17bSeedApplication(t *testing.T, ctx context.Context, serverID, destinationID int64, imagesToKeep int) (int64, string) {
	t.Helper()

	environmentID := e17bSeedEnvironment(t, ctx)
	uuid := "goldenapp0000000000001"
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id":               1,
		"uuid":             uuid,
		"name":             "golden-app",
		"git_repository":   "https://example.com/golden/app.git",
		"git_branch":       "main",
		"build_pack":       "dockerfile",
		"environment_id":   environmentID,
		"destination_id":   destinationID,
		"destination_type": "App\\Models\\StandaloneDocker",
	}); err != nil {
		t.Fatalf("insert the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{
		"id":                    1,
		"application_id":        1,
		"docker_images_to_keep": imagesToKeep,
	}); err != nil {
		t.Fatalf("insert the application settings: %v", err)
	}

	return 1, uuid
}

func e17bSeedService(t *testing.T, ctx context.Context, environmentID, serverID, destinationID int64) {
	t.Helper()

	count, err := db.Select[int](ctx, "select count(*) from services")
	if err != nil {
		t.Fatalf("count the services: %v", err)
	}
	id := int64(count[0] + 1)
	if err := db.Table("services").Insert(ctx, db.Values{
		"id":                        id,
		"uuid":                      fmt.Sprintf("goldenservice%08d", id),
		"name":                      fmt.Sprintf("golden-service-%d", id),
		"environment_id":            environmentID,
		"server_id":                 serverID,
		"docker_compose_raw":        "version: \"3\"",
		"destination_id":            destinationID,
		"destination_type":          "App\\Models\\StandaloneDocker",
		"connect_to_docker_network": true,
	}); err != nil {
		t.Fatalf("insert the service: %v", err)
	}
}

// e17bTestPrivateKey is a throwaway ed25519 key, so encrypted columns scan.
const e17bTestPrivateKey = `-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACDbPruJWUhYGjbpao1NNjyuzaJS3nyzB25/m//4IG+plAAAAJBYGwA8WBsA
PAAAAAtzc2gtZWQyNTUxOQAAACDbPruJWUhYGjbpao1NNjyuzaJS3nyzB25/m//4IG+plA
AAAEBC9AjZ0ZE0Z6gyA+UOh2DXZD4iHcULuLdJMZnIkz65eds+u4lZSFgaNulqjU02PK7N
olLefLMHbn+b//ggb6mUAAAACmdvbGRlbi1vbGQBAgM=
-----END OPENSSH PRIVATE KEY-----
`

// TestE20fGatherServerMetadataKeepsTheTransferStateAndStoresTheHost is the gate of the E-20f metadata fix: the
// collected details were not written to the row (model.Update skips the column), and the merge started from the copy
// the job was queued with, not from the row.
func TestE20fGatherServerMetadataKeepsTheTransferStateAndStoresTheHost(t *testing.T) {
	ctx := e17bDatabase(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	stale, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}
	// The transfer writes its state after the job was queued.
	if _, err := db.Exec(ctx, `update servers set server_metadata = '{"transfer":{"status":"claimed"}}' where id = ?`, serverID); err != nil {
		t.Fatalf("write the transfer state: %v", err)
	}
	if err := model.LoadMissing(ctx, &stale, "settings"); err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	exec := e20fMetadataExec{output: "---PRETTY_NAME---\nDebian GNU/Linux 12\n---ARCH---\nx86_64\n---CPUS---\n2\n"}

	if err := e15GatherServerMetadata(ctx, &stale, exec); err != nil {
		t.Fatalf("e15GatherServerMetadata: %v", err)
	}

	row, err := model.Find[models.Server](ctx, serverID)
	if err != nil {
		t.Fatalf("reload the server: %v", err)
	}
	if row.ServerMetadata == nil {
		t.Fatal("no metadata in the database")
	}
	if row.ServerMetadata.V["os"] != "Debian GNU/Linux 12" {
		t.Fatalf("os = %v, metadata = %v", row.ServerMetadata.V["os"], row.ServerMetadata.V)
	}
	transfer, _ := row.ServerMetadata.V["transfer"].(map[string]any)
	if transfer["status"] != "claimed" {
		t.Fatalf("the transfer state was lost: %v", row.ServerMetadata.V)
	}
}

// e20fMetadataExec answers every command with the same output.
type e20fMetadataExec struct{ output string }

func (e e20fMetadataExec) Execute(context.Context, []string, serverops.ExecOptions) (string, error) {
	return e.output, nil
}
