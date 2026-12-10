package feature_test

// E-01b: a deployment queued through POST /api/v1/deploy runs the Go deploy
// engine and reaches "finished" on the e2e SSH target. The test dials the
// target's sshd through a local proxy into the container, so the real SSH
// transport, the real queue dispatch, and the real deployment rows are used.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/webtest"

	"app/bootstrap"
	"app/internal/deploy"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
	"app/tests/dbname"
)

const (
	e01bTargetContainer = "coolify-e2e-ssh-target"
	e01bToken           = "1|e01b-deploy-token-00000000000000000000000000"
	e01bAppKey          = "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	e01bApplicationUUID = "e01b-app-00000000000001"
)

// e01bTables are the tables that the deployment, the API handler, and the
// follow-up jobs touch, parents first.
var e01bTables = []string{
	"teams",
	"users",
	"team_user",
	"instance_settings",
	"personal_access_tokens",
	"private_keys",
	"servers",
	"server_settings",
	"projects",
	"environments",
	"standalone_dockers",
	"applications",
	"application_settings",
	"environment_variables",
	"application_deployment_queues",
	"audit_events",
}

// TestE01bDeployThroughAPIReachesFinished is the gate of E-01b.
func TestE01bDeployThroughAPIReachesFinished(t *testing.T) {
	target := e01bSSHTarget(t)
	e01bEnsureBash(t, target.container)
	proxy := e01bStartProxy(t, target.container)
	t.Cleanup(proxy.stop)

	keyPath := filepath.Join(t.TempDir(), "ssh-target-key")
	if err := os.WriteFile(keyPath, target.privateKey, 0o600); err != nil {
		t.Fatalf("write the target key: %v", err)
	}
	host, portText, err := net.SplitHostPort(proxy.address)
	if err != nil {
		t.Fatalf("split the proxy address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("read the proxy port: %v", err)
	}

	previous := jobs.E01BTransportFactory
	jobs.E01BTransportFactory = func(server *models.Server) (deploy.Transport, error) {
		return deploy.SSHTransport{
			Runner: ssh.NewRunner(ssh.Options{MuxEnabled: false, HostKeyChecking: ssh.ModeOff}),
			Target: ssh.Target{
				UUID:                 server.UUID,
				Host:                 host,
				Port:                 port,
				User:                 "root",
				KeyPath:              keyPath,
				HostKeyCheckDisabled: true,
			},
			Timeout: 10 * time.Minute,
		}, nil
	}
	t.Cleanup(func() { jobs.E01BTransportFactory = previous })

	dsn := e01bPrepareDatabase(t)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           e01bAppKey,
		"APP_URL":           "http://localhost:8000",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      dsn,
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SELF_HOSTED":       "true",
		"SESSION_DRIVER":    "memory",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}))
	ctx := client.Context()

	e01bSeed(t, ctx, host, int32(port), target.privateKey)
	e01bEnsureNetwork(t, target.container, "coolify")
	t.Cleanup(func() { e01bRemoveNetwork(t, target.container, "coolify") })

	response := client.WithHeader("Authorization", "Bearer "+e01bToken).
		WithHeader("Accept", "application/json").
		PostBody("/api/v1/deploy", "application/json", []byte(`{"uuid":"`+e01bApplicationUUID+`"}`))
	if response.Status != 200 {
		t.Fatalf("deploy: status %d, body %s", response.Status, response.Body)
	}
	deploymentUUID := e01bDeploymentUUID(t, response)
	e01bAssertDeploymentRow(t, ctx, deploymentUUID)
	containers := e01bManagedContainers(t, target.container)
	if len(containers) == 0 {
		t.Fatal("the deployment finished but left no running application container")
	}
	t.Cleanup(func() { e01bRemoveContainers(t, target.container, containers) })
}

// e01bDeploymentUUID reads the deployment uuid of the deploy answer.
func e01bDeploymentUUID(t *testing.T, response *webtest.Response) string {
	t.Helper()

	body := map[string]any{}
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		t.Fatalf("decode the deploy answer: %v\n%s", err, response.Body)
	}
	for _, entry := range e01bEntries(body["deployments"]) {
		if uuid, ok := entry.(map[string]any)["deployment_uuid"].(string); ok && uuid != "" {
			return uuid
		}
	}

	t.Fatalf("the deploy answer names no deployment: %s", response.Body)

	return ""
}

func e01bEntries(value any) []any {
	switch typed := value.(type) {
	case []any:
		return typed
	case map[string]any:
		return []any{typed}
	}

	return nil
}

// e01bAssertDeploymentRow proves that the queued deployment finished.
func e01bAssertDeploymentRow(t *testing.T, ctx context.Context, deploymentUUID string) {
	t.Helper()

	candidate, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("deployment_uuid", deploymentUUID).
		First(ctx)
	if err != nil {
		t.Fatalf("read the deployment row: %v", err)
	}
	if candidate.Status != models.DeploymentFinished {
		t.Fatalf("deployment status is %q, want finished; log tail: %s", candidate.Status, e01bLogTail(candidate.Logs))
	}
	if candidate.FinishedAt == nil {
		t.Fatal("the finished deployment has no finished_at")
	}
	if candidate.HorizonJobWorker == nil || *candidate.HorizonJobWorker == "" {
		t.Fatal("the deployment did not record its worker in horizon_job_worker")
	}
	if candidate.DeployStartedAt == nil {
		t.Fatal("the deployment never started its deploy phase")
	}
	if candidate.Logs == nil || !strings.Contains(*candidate.Logs, "Rolling update completed.") {
		t.Fatalf("the deployment log has no successful rolling update: %s", e01bLogTail(candidate.Logs))
	}
}

// e01bLogTail returns the last log lines of a deployment row.
func e01bLogTail(logs *string) string {
	if logs == nil {
		return "(no log)"
	}
	lines := *logs
	if len(lines) > 2000 {
		lines = lines[len(lines)-2000:]
	}

	return lines
}

// e01bSeed writes the team, user, token, server, destination, and Docker image
// application that the deploy request needs, with fixed ids.
func e01bSeed(t *testing.T, ctx context.Context, host string, port int32, targetKey []byte) {
	t.Helper()

	now := time.Now().UTC()
	e01bInsert(t, ctx, "teams", db.Values{"id": 1, "name": "Team E01b", "personal_team": false, "show_boarding": false, "created_at": now, "updated_at": now})
	e01bInsert(t, ctx, "users", db.Values{"id": 1, "name": "Owner E01b", "email": "owner@example.com", "password": "not-used", "current_team_id": 1, "created_at": now, "updated_at": now})
	e01bInsert(t, ctx, "team_user", db.Values{"team_id": 1, "user_id": 1, "role": "owner", "created_at": now, "updated_at": now})
	e01bInsert(t, ctx, "instance_settings", db.Values{"id": 0, "is_api_enabled": true, "helper_version": "1.0.19", "created_at": now, "updated_at": now})

	abilities := db.NewJSON([]string{"*"})
	teamID := "1"
	token := models.PersonalAccessToken{
		ID:            1,
		TokenableType: models.UserMorphName,
		TokenableID:   1,
		Name:          "e01b",
		Token:         models.HashToken(strings.TrimPrefix(e01bToken, "1|")),
		TeamID:        teamID,
		Abilities:     &abilities,
	}
	if err := model.Create(ctx, &token); err != nil {
		t.Fatalf("seed the API token: %v", err)
	}

	privateKey, err := crypt.EncryptString(ctx, string(targetKey))
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}
	e01bInsert(t, ctx, "private_keys", db.Values{
		"id": 1, "uuid": "e01b-key-000000000000001", "name": "key-e01b", "private_key": privateKey, "team_id": 1,
	})
	serverID := int64(1)
	e01bInsert(t, ctx, "servers", db.Values{
		"id": serverID, "uuid": "e01b-server-000000000001", "name": "target-e01b",
		"ip": host, "port": port, "user": "root", "team_id": 1, "private_key_id": 1,
		"proxy": `{"type":"TRAEFIK"}`, "created_at": now, "updated_at": now,
	})
	e01bInsert(t, ctx, "server_settings", db.Values{
		"id": 1, "server_id": serverID, "is_reachable": true, "is_usable": true,
		"is_ssh_host_key_check_disabled": true, "concurrent_builds": 2, "dynamic_timeout": 600,
	})

	e01bInsert(t, ctx, "projects", db.Values{"id": 1, "uuid": "e01b-project-0000000000001", "name": "Project E01b", "team_id": 1, "created_at": now, "updated_at": now})
	e01bInsert(t, ctx, "environments", db.Values{"id": 1, "uuid": "e01b-env-00000000000000001", "name": "production", "project_id": 1, "created_at": now, "updated_at": now})
	e01bInsert(t, ctx, "standalone_dockers", db.Values{"id": 1, "uuid": "e01b-dest-00000000000000001", "name": "coolify", "network": "coolify", "server_id": serverID, "created_at": now, "updated_at": now})

	fqdn := "http://e01b.example.com"
	e01bInsert(t, ctx, "applications", db.Values{
		"id": 1, "uuid": e01bApplicationUUID, "name": "app-e01b",
		"git_repository": "", "git_branch": "main", "build_pack": "dockerimage",
		"docker_registry_image_name": "nginx", "docker_registry_image_tag": "alpine",
		"ports_exposes": "80", "fqdn": fqdn, "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"base_directory": "/", "created_at": now, "updated_at": now,
	})
	e01bInsert(t, ctx, "application_settings", db.Values{"id": 1, "application_id": 1, "created_at": now, "updated_at": now})

}

func e01bInsert(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()

	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("seed %s: %v", table, err)
	}
}

// e01bPrepareDatabase recreates the task database from the PHP schema.
func e01bPrepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the E-01b deployment test")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	name := dbname.Name("coolify_e01b")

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
	for _, table := range e01bTables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range e01bTables {
		ddl, err := e01bCreateTableSQL(string(dump), table)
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
	}

	return targetURL.String()
}

var e01bClosingParen = regexp.MustCompile(`(?m)^\)`)

func e01bCreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	closing := e01bClosingParen.FindStringIndex(rest)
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

// e01bTarget is the SSH target container and its key.
type e01bTarget struct {
	container  string
	privateKey []byte
}

// e01bSSHTarget finds the running e2e target; the test skips without it.
func e01bSSHTarget(t *testing.T) e01bTarget {
	t.Helper()

	container := os.Getenv("SSH_TARGET_CONTAINER")
	if container == "" {
		container = e01bTargetContainer
	}
	if err := exec.Command("docker", "inspect", container).Run(); err != nil {
		t.Skipf("skipping E-01b: the SSH target container %s is not running (see e2e/ssh-target.sh)", container)
	}
	keyPath := os.Getenv("SSH_TARGET_KEY_FILE")
	if keyPath == "" {
		keyPath = filepath.Join("..", "..", "..", "e2e", ".auth", "ssh-target-key")
	}
	privateKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Skipf("skipping E-01b: the target key %s is missing (run e2e/ssh-target.sh start)", keyPath)
	}

	return e01bTarget{container: container, privateKey: privateKey}
}

// e01bProxy forwards a local TCP port into the target's sshd.
type e01bProxy struct {
	address string
	stop    func()
}

// e01bStartProxy starts the forwarder and returns its address.
func e01bStartProxy(t *testing.T, container string) *e01bProxy {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the target: %v", err)
	}

	var mu sync.Mutex
	commands := []*exec.Cmd{}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			command := exec.Command("docker", "exec", "-i", container, "nc", "127.0.0.1", "22")
			stdin, err := command.StdinPipe()
			if err != nil {
				_ = connection.Close()

				continue
			}
			stdout, err := command.StdoutPipe()
			if err != nil {
				_ = connection.Close()

				continue
			}
			if err := command.Start(); err != nil {
				_ = connection.Close()

				continue
			}
			mu.Lock()
			commands = append(commands, command)
			mu.Unlock()
			go func() {
				defer connection.Close()
				go func() {
					_, _ = io.Copy(stdin, connection)
					_ = stdin.Close()
				}()
				_, _ = io.Copy(connection, stdout)
				_ = command.Wait()
			}()
		}
	}()

	stop := func() {
		_ = listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, command := range commands {
			if command.Process != nil {
				_ = command.Process.Kill()
			}
		}
	}

	return &e01bProxy{address: listener.Addr().String(), stop: stop}
}

// e01bEnsureBash installs bash in the target, because the deployment commands
// use `bash -c` like the PHP job and a fresh Docker-in-Docker image is Alpine
// without it.
func e01bEnsureBash(t *testing.T, container string) {
	t.Helper()

	if exec.Command("docker", "exec", container, "sh", "-c", "command -v bash >/dev/null 2>&1").Run() == nil {
		return
	}
	if output, err := exec.Command("docker", "exec", container, "apk", "add", "--no-cache", "bash").CombinedOutput(); err != nil {
		t.Skipf("skipping E-01b: the target has no bash and installing it failed: %v\n%s", err, output)
	}
}

// e01bEnsureNetwork creates the deployment network in the target.
func e01bEnsureNetwork(t *testing.T, container, network string) {
	t.Helper()

	command := exec.Command("docker", "exec", container, "docker", "network", "inspect", network)
	if command.Run() == nil {
		return
	}
	create := exec.Command("docker", "exec", container, "docker", "network", "create", "--attachable", network)
	if output, err := create.CombinedOutput(); err != nil {
		t.Fatalf("create the %s network: %v\n%s", network, err, output)
	}
}

func e01bRemoveNetwork(t *testing.T, container, network string) {
	t.Helper()

	_ = exec.Command("docker", "exec", container, "docker", "network", "rm", network).Run()
}

// e01bManagedContainers lists the containers the deployment started.
func e01bManagedContainers(t *testing.T, container string) []string {
	t.Helper()

	output, err := exec.Command("docker", "exec", container,
		"docker", "ps", "-a", "--filter", "label=coolify.managed=true", "--format", "{{.Names}}").Output()
	if err != nil {
		t.Fatalf("list the deployment containers: %v", err)
	}

	return strings.Fields(string(output))
}

// e01bRemoveContainers removes the containers of the test from the target.
func e01bRemoveContainers(t *testing.T, container string, names []string) {
	t.Helper()

	for _, name := range names {
		_ = exec.Command("docker", "exec", container, "docker", "rm", "-f", name).Run()
	}
}
