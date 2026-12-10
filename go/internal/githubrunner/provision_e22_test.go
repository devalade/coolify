package githubrunner

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/internal/git"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
	"app/tests/golden"
)

// TestE22ProvisionReservesAServerAndStartsARunner proves the admission rules on
// a real database: the execution moves to the least busy matching server, the
// localhost server is never used, and a job without a matching config stays
// queued.
func TestE22ProvisionReservesAServerAndStartsARunner(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the provisioning test")
	}

	ctx := e22Database(t, baseURL)
	now := time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC)

	remote := &e22GoldenRemote{}
	transport := &e22GoldenTransport{t: t, replies: []golden.HTTPReply{
		{Match: "POST https://api.github.com/app/installations/456/access_tokens", Status: 201, Body: `{"token":"ghs-token"}`},
		{Match: "POST https://api.github.com/orgs/acme/actions/runners/generate-jitconfig", Status: 201, Body: `{"runner":{"id":42},"encoded_jit_config":"SECRET-JIT"}`},
	}}
	service := &Service{
		Remote: remote,
		Now:    func(context.Context) time.Time { return now },
		APIFor: func(ctx context.Context, app *models.GithubApp) (*API, error) {
			key, err := model.Find[models.PrivateKey](ctx, *app.PrivateKeyID)
			if err != nil {
				return nil, err
			}
			client := git.NewClient()
			client.HTTP = &http.Client{Transport: transport}
			client.Now = func() time.Time { return now }

			return &API{Client: client, HTTP: client.HTTP, App: app, Key: &key, Now: now}, nil
		},
	}

	if err := service.Provision(ctx, 1); err != nil {
		t.Fatalf("provision: %v", err)
	}

	execution, err := model.Find[models.GithubRunnerExecution](ctx, 1)
	if err != nil {
		t.Fatalf("reload the execution: %v", err)
	}
	if execution.Status != models.RunnerIdle {
		t.Errorf("status = %q, want idle", execution.Status)
	}
	if execution.ServerID == nil || *execution.ServerID != 1 {
		t.Errorf("server = %v, want the functional server 1", execution.ServerID)
	}
	if execution.GithubRunnerConfigID == nil || *execution.GithubRunnerConfigID != 1 {
		t.Errorf("config = %v, want config 1", execution.GithubRunnerConfigID)
	}
	if execution.RunnerID == nil || *execution.RunnerID != 42 {
		t.Errorf("runner id = %v, want 42", execution.RunnerID)
	}
	if execution.ReadyAt == nil {
		t.Error("ready_at is null")
	}
	if execution.ProvisionAttempts != 1 {
		t.Errorf("provision attempts = %d, want 1", execution.ProvisionAttempts)
	}
	if execution.RunnerName == nil || *execution.RunnerName != "coolify-runner-e22exec000000000000001" {
		t.Errorf("runner name = %v", execution.RunnerName)
	}

	// Prepare and start, each as one batch; the runner mode is "none", so there
	// is no Docker sidecar to wait for.
	if len(remote.processes) != 2 {
		t.Fatalf("remote batches = %d, want 2", len(remote.processes))
	}
	scripts := make([]string, 0, len(remote.processes))
	for _, process := range remote.processes {
		if process.Input != nil {
			scripts = append(scripts, *process.Input)
		}
	}
	if !strings.Contains(scripts[1], "docker run -d --name coolify-runner-e22exec000000000000001") {
		t.Errorf("the start batch is not the runner start:\n%s", scripts[1])
	}

	// A job asking for a label no config registers stays queued.
	if err := db.Table("github_runner_executions").Insert(ctx, db.Values{
		"id":                      2,
		"uuid":                    "e22exec000000000000002",
		"github_app_id":           1,
		"status":                  models.RunnerQueued,
		"trigger_workflow_job_id": 2,
		"labels":                  `["windows"]`,
		"queued_at":               now,
	}); err != nil {
		t.Fatalf("insert the second execution: %v", err)
	}
	if err := service.Provision(ctx, 2); err != nil {
		t.Fatalf("provision the second execution: %v", err)
	}
	second, err := model.Find[models.GithubRunnerExecution](ctx, 2)
	if err != nil {
		t.Fatalf("reload the second execution: %v", err)
	}
	if second.Status != models.RunnerQueued || second.ServerID != nil {
		t.Fatalf("the second execution = %q on server %v, want queued without a server", second.Status, second.ServerID)
	}
}

// e22Database creates coolify_e22 from the PHP schema and returns an
// application context with the rows the provisioning test needs.
func e22Database(t *testing.T, baseURL string) context.Context {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	name := dbname.Name("coolify_e22")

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

	schema, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	ctx := target.Context(context.Background())
	for index := len(e22Tables) - 1; index >= 0; index-- {
		table := e22Tables[index]
		if _, err := db.Exec(ctx, "drop table if exists public."+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		if _, err := db.Exec(ctx, "drop sequence if exists public."+table+"_id_seq"); err != nil {
			t.Fatalf("drop the %s sequence: %v", table, err)
		}
	}
	for _, table := range e22Tables {
		ddl, err := e22TableSQL(string(schema), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"DATABASE_URL":         targetURL.String(),
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
	ctx = client.Context()

	pem, err := os.ReadFile("testdata/e22/key.pem")
	if err != nil {
		t.Fatalf("read the app key: %v", err)
	}
	encryptedKey, err := crypt.EncryptString(ctx, string(pem))
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}

	now := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	rows := map[string][]db.Values{
		"teams": {{"id": 1, "name": "Acme"}},
		"private_keys": {{
			"id": 1, "uuid": "e22key00000000000000001", "name": "Host key",
			"private_key": encryptedKey, "team_id": 1, "is_git_related": false,
		}},
		"servers": {
			{"id": 1, "uuid": "e22server0000000000001", "name": "runner-host", "ip": "203.0.113.10", "user": "root", "port": 22, "team_id": 1, "private_key_id": 1},
			{"id": 2, "uuid": "e22server0000000000002", "name": "localhost", "ip": "host.docker.internal", "user": "root", "port": 22, "team_id": 1, "private_key_id": 1},
		},
		"server_settings": {
			{"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true},
			{"id": 2, "server_id": 2, "is_reachable": true, "is_usable": true},
		},
		"github_apps": {{
			"id": 1, "uuid": "e22app0000000000000001", "name": "Acme Runner", "organization": "acme",
			"api_url": "https://api.github.com", "html_url": "https://github.com", "app_id": 123,
			"installation_id": 456, "private_key_id": 1, "team_id": 1, "runner_group_id": 7,
			"custom_user": "git", "custom_port": 22, "is_public": false,
		}},
		"github_runner_configs": {
			{"id": 1, "uuid": "e22config00000000000001", "server_id": 1, "github_app_id": 1, "labels": `["gpu"]`, "is_enabled": true, "max_runners": 1, "docker_mode": "none", "capacity_wait_timeout": 60, "idle_timeout": 5, "job_timeout": 60},
			{"id": 2, "uuid": "e22config00000000000002", "server_id": 2, "github_app_id": 1, "labels": `["gpu"]`, "is_enabled": true, "max_runners": 1, "docker_mode": "none", "capacity_wait_timeout": 60, "idle_timeout": 5, "job_timeout": 60},
		},
		"github_runner_executions": {{
			"id": 1, "uuid": "e22exec000000000000001", "github_app_id": 1, "status": "queued",
			"trigger_workflow_job_id": 1, "labels": `["gpu"]`, "provision_attempts": 0, "queued_at": now,
		}},
	}

	for table, tableRows := range rows {
		for _, row := range tableRows {
			if err := db.Table(table).Insert(ctx, row); err != nil {
				t.Fatalf("insert into %s: %v", table, err)
			}
		}
	}

	return ctx
}

var e22Tables = []string{
	"github_runner_executions", "github_runner_configs", "github_apps",
	"server_settings", "servers", "private_keys", "teams",
}

// e22TableSQL cuts the CREATE TABLE of one table out of the PHP schema dump.
// A table with storage parameters ends with ") WITH (...);" instead of ");".
func e22TableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]

	plain := strings.Index(rest, "\n);")
	withOptions := -1
	if index := strings.Index(rest, "\n)\nWITH "); index >= 0 {
		if closing := strings.Index(rest[index:], ");"); closing >= 0 {
			withOptions = index + closing + len(");")
		}
	}
	switch {
	case plain < 0 && withOptions < 0:
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	case withOptions < 0 || (plain >= 0 && plain+len("\n);") < withOptions):
		return rest[:plain+len("\n);")], nil
	default:
		return rest[:withOptions], nil
	}
}
