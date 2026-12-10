package jobs

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/internal/scheduledjobs"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

// TestJ02ScheduledTaskStoresTheExecution is the database gate of J-02: the job
// reads the task with the PHP schema, runs the command through its transport,
// and records the execution row that the UI shows.
func TestJ02ScheduledTaskStoresTheExecution(t *testing.T) {
	client := j02Database(t)
	ctx := client.Context()
	taskID := j02SeedTask(t, ctx)

	exec := &j02FakeExec{
		output:     `{"ID":"abc123","Names":"/goldenapp-abc123","State":"running","Status":"Up 2 hours","CreatedAt":"2025-12-31 22:00:00 +0000 UTC"}`,
		execOutput: "super-secret-token cleared",
	}
	job := NewScheduledTask(j02LoadTaskRow(t, ctx, taskID), "")
	job.Exec = exec

	if err := job.Handle(ctx); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	execution := j02LatestExecution(t, ctx, taskID)
	if execution.Status != models.ScheduledTaskExecutionSuccess {
		t.Fatalf("status = %q, want success (%v)", execution.Status, execution.Message)
	}
	if execution.Message == nil || *execution.Message != "[REDACTED] cleared" {
		t.Fatalf("message = %v", execution.Message)
	}
	if execution.StartedAt == nil || execution.FinishedAt == nil {
		t.Fatalf("started_at = %v, finished_at = %v", execution.StartedAt, execution.FinishedAt)
	}
	if execution.Duration == nil {
		t.Fatal("duration was not recorded")
	}
	if !strings.Contains(strings.Join(exec.commands, "\n"), "docker exec 'goldenapp-abc123'") {
		t.Fatalf("the command never reached the container: %v", exec.commands)
	}
}

// TestJ02ScheduledTaskSkipsAStoppedResource proves that no running container is
// a skip: the command does not run and the execution says why.
func TestJ02ScheduledTaskSkipsAStoppedResource(t *testing.T) {
	client := j02Database(t)
	ctx := client.Context()
	taskID := j02SeedTask(t, ctx)

	exec := &j02FakeExec{
		output: `{"ID":"abc123","Names":"/goldenapp-abc123","State":"exited","CreatedAt":"2025-12-31 22:00:00 +0000 UTC"}`,
	}
	job := NewScheduledTask(j02LoadTaskRow(t, ctx, taskID), "")
	job.Exec = exec

	if err := job.Handle(ctx); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	execution := j02LatestExecution(t, ctx, taskID)
	if execution.Status != models.ScheduledTaskExecutionSkipped {
		t.Fatalf("status = %q, want skipped", execution.Status)
	}
	if execution.Message == nil || *execution.Message != "Skipped: the resource has no running container." {
		t.Fatalf("message = %v", execution.Message)
	}
	if len(exec.commands) != 1 {
		t.Fatalf("the command ran after the skip: %v", exec.commands)
	}
}

// TestJ02ScheduledTaskRecordsAFailure proves that a failed command is stored
// with its redacted error.
func TestJ02ScheduledTaskRecordsAFailure(t *testing.T) {
	client := j02Database(t)
	ctx := client.Context()
	taskID := j02SeedTask(t, ctx)

	exec := &j02FakeExec{
		output:  `{"ID":"abc123","Names":"/goldenapp-abc123","State":"running","CreatedAt":"2025-12-31 22:00:00 +0000 UTC"}`,
		execErr: errors.New("the upload used super-secret-token and was refused"),
	}
	job := NewScheduledTask(j02LoadTaskRow(t, ctx, taskID), "")
	job.Exec = exec

	if err := job.Handle(ctx); err == nil {
		t.Fatal("Handle returned no error for a failed command")
	}

	execution := j02LatestExecution(t, ctx, taskID)
	if execution.Status != models.ScheduledTaskExecutionFailed {
		t.Fatalf("status = %q, want failed", execution.Status)
	}
	if execution.Message == nil || strings.Contains(*execution.Message, "super-secret-token") {
		t.Fatalf("message was not redacted: %v", execution.Message)
	}
}

// TestJ02ScheduledTaskClaimsAndCompletesAnOccurrence proves the scheduler
// handshake: a pending occurrence is claimed by the run and removed when it
// succeeds.
func TestJ02ScheduledTaskClaimsAndCompletesAnOccurrence(t *testing.T) {
	client := j02Database(t)
	ctx := client.Context()
	taskID := j02SeedTask(t, ctx)

	if err := db.Table("scheduled_job_deliveries").Insert(ctx, db.Values{
		"uuid":          "goldenoccurrence0000001",
		"schedule_key":  fmt.Sprintf("scheduled-task:%d", taskID),
		"scheduled_for": time.Now().UTC(),
		"job_type":      scheduledjobs.JobTypeScheduledTask,
		"resource_id":   taskID,
		"status":        string(models.ScheduledJobDeliveryPending),
	}); err != nil {
		t.Fatalf("insert the occurrence: %v", err)
	}

	exec := &j02FakeExec{
		output:     `{"ID":"abc123","Names":"/goldenapp-abc123","State":"running","CreatedAt":"2025-12-31 22:00:00 +0000 UTC"}`,
		execOutput: "done",
	}
	job := NewScheduledTask(j02LoadTaskRow(t, ctx, taskID), "goldenoccurrence0000001")
	job.Exec = exec

	if err := job.Handle(ctx); err != nil {
		t.Fatalf("Handle: %v", err)
	}

	exists, err := model.Query[models.ScheduledJobDelivery]().
		WhereEq("uuid", "goldenoccurrence0000001").
		Exists(ctx)
	if err != nil {
		t.Fatalf("read the occurrence: %v", err)
	}
	if exists {
		t.Fatal("the completed occurrence was not removed")
	}
}

// j02FakeExec answers the run engine from a fixed output and records the
// scripts.
type j02FakeExec struct {
	output     string
	execOutput string
	execErr    error
	commands   []string
}

func (f *j02FakeExec) Run(_ context.Context, lines []string, _ scheduledjobs.ExecOptions) (string, error) {
	script := strings.Join(lines, "\n")
	f.commands = append(f.commands, script)
	if strings.Contains(script, "docker ps") {
		return f.output, nil
	}

	return f.execOutput, f.execErr
}

// j02Database creates the J-02 task database from the PHP schema and returns
// the test client.
func j02Database(t *testing.T) *laraveltest.Client {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the J-02 database tests")
	}
	dsn := j02PrepareDatabase(t, baseURL)

	return laraveltest.New(t, laravel.Options{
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
}

// j02Tables are created from the PHP schema, parents first.
var j02Tables = []string{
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
	"environment_variables",
	"scheduled_tasks",
	"scheduled_task_executions",
	"scheduled_job_states",
	"scheduled_job_deliveries",
	"notification_throttles",
	"email_notification_settings",
	"discord_notification_settings",
	"slack_notification_settings",
	"telegram_notification_settings",
	"pushover_notification_settings",
	"webhook_notification_settings",
}

func j02PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	name := dbname.Name("coolify_j02")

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
	for _, table := range j02Tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range j02Tables {
		ddl, err := j02CreateTableSQL(string(dump), table)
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

var j02ClosingParen = regexp.MustCompile(`(?m)^\)`)

func j02CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	closing := j02ClosingParen.FindStringIndex(rest)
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

// j02SeedTask seeds one application task with a secret in its environment.
func j02SeedTask(t *testing.T, ctx context.Context) int64 {
	t.Helper()

	if _, err := db.Exec(ctx, "insert into teams (id, name, personal_team, created_at, updated_at) values (1, 'Golden Team', false, now(), now())"); err != nil {
		t.Fatalf("insert the team: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into instance_settings (id) values (0)"); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}
	key, err := crypt.EncryptString(ctx, j02TestPrivateKey)
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id":          1,
		"uuid":        "goldenkey00000000000001",
		"name":        "golden-key",
		"private_key": key,
		"team_id":     1,
	}); err != nil {
		t.Fatalf("insert the private key: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id":             1,
		"uuid":           "goldenserver000000000001",
		"name":           "golden-server",
		"ip":             "10.0.0.1",
		"team_id":        1,
		"private_key_id": 1,
		"proxy":          `{"type":"NONE"}`,
	}); err != nil {
		t.Fatalf("insert the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"server_id":    1,
		"is_reachable": true,
		"is_usable":    true,
	}); err != nil {
		t.Fatalf("insert the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id":        1,
		"name":      "coolify",
		"uuid":      "goldendestination00001",
		"network":   "coolify",
		"server_id": 1,
	}); err != nil {
		t.Fatalf("insert the destination: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id":      1,
		"uuid":    "goldenproject000000001",
		"name":    "Golden Project",
		"team_id": 1,
	}); err != nil {
		t.Fatalf("insert the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id":         1,
		"uuid":       "goldenenvironment0001",
		"name":       "production",
		"project_id": 1,
	}); err != nil {
		t.Fatalf("insert the environment: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id":               1,
		"uuid":             "goldenapp0000000000001",
		"name":             "golden-app",
		"git_repository":   "https://example.com/golden/app.git",
		"git_branch":       "main",
		"build_pack":       "nixpacks",
		"environment_id":   1,
		"destination_id":   1,
		"destination_type": `App\Models\StandaloneDocker`,
	}); err != nil {
		t.Fatalf("insert the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{
		"id":             1,
		"application_id": 1,
	}); err != nil {
		t.Fatalf("insert the application settings: %v", err)
	}
	value, err := crypt.EncryptString(ctx, "super-secret-token")
	if err != nil {
		t.Fatalf("encrypt the environment value: %v", err)
	}
	if err := db.Table("environment_variables").Insert(ctx, db.Values{
		"id":                1,
		"uuid":              "goldenvariable000000001",
		"key":               "API_TOKEN",
		"value":             value,
		"resourceable_type": `App\Models\Application`,
		"resourceable_id":   1,
	}); err != nil {
		t.Fatalf("insert the environment variable: %v", err)
	}
	if err := db.Table("scheduled_tasks").Insert(ctx, db.Values{
		"id":             1,
		"uuid":           "goldentask0000000000001",
		"name":           "nightly-cache",
		"command":        "php artisan cache:clear",
		"frequency":      "daily",
		"use_shell":      true,
		"timeout":        300,
		"enabled":        true,
		"team_id":        1,
		"application_id": 1,
	}); err != nil {
		t.Fatalf("insert the scheduled task: %v", err)
	}

	return 1
}

func j02LoadTaskRow(t *testing.T, ctx context.Context, id int64) *models.ScheduledTask {
	t.Helper()

	task, err := model.Find[models.ScheduledTask](ctx, id)
	if err != nil {
		t.Fatalf("load the task: %v", err)
	}

	return &task
}

func j02LatestExecution(t *testing.T, ctx context.Context, taskID int64) models.ScheduledTaskExecution {
	t.Helper()

	execution, err := model.Query[models.ScheduledTaskExecution]().
		WhereEq("scheduled_task_id", taskID).
		OrderByDesc("id").
		First(ctx)
	if err != nil {
		t.Fatalf("read the execution: %v", err)
	}

	return execution
}

// j02TestPrivateKey is a throwaway ed25519 key, so encrypted columns scan.
const j02TestPrivateKey = `-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACDbPruJWUhYGjbpao1NNjyuzaJS3nyzB25/m//4IG+plAAAAJBYGwA8WBsA
PAAAAAtzc2gtZWQyNTUxOQAAACDbPruJWUhYGjbpao1NNjyuzaJS3nyzB25/m//4IG+plA
AAAEBC9AjZ0ZE0Z6gyA+UOh2DXZD4iHcULuLdJMZnIkz65eds+u4lZSFgaNulqjU02PK7N
olLefLMHbn+b//ggb6mUAAAACmdvbGRlbi1vbGQBAgM=
-----END OPENSSH PRIVATE KEY-----
`
