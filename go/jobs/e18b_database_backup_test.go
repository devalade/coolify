package jobs

// E-18b gate: a dispatched DatabaseBackup runs internal/backup.RunDatabaseBackup
// and writes the execution row that the database page shows.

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
	"go.laravel.com/queue"

	backupops "app/internal/backup"
	"app/models"
	"app/resources"
	"app/services"
)

// TestE18bDispatchWritesTheExecutionRow is the gate of E-18b: the job is
// dispatched as the scheduler dispatches it, it runs the engine, and one
// execution row holds the dump.
func TestE18bDispatchWritesTheExecutionRow(t *testing.T) {
	client := e18bDatabase(t)
	ctx := client.Context()
	e18bSeedPostgresBackup(t, ctx)

	fake := &e18bFakeTransport{size: "1048576"}
	e18bUseTransport(t, fake)

	backup, err := model.Find[models.ScheduledDatabaseBackup](ctx, 1)
	if err != nil {
		t.Fatalf("load the backup: %v", err)
	}
	if _, err := queue.Dispatch(ctx, NewDatabaseBackup(&backup, "")); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	execution := e18bLatestExecution(t, ctx)
	if execution.Status != "success" {
		t.Fatalf("status = %q, want success (%v)", execution.Status, execution.Message)
	}
	if execution.DatabaseName == nil || *execution.DatabaseName != "postgres" {
		t.Fatalf("database_name = %v, want postgres", execution.DatabaseName)
	}
	if execution.Size == nil || *execution.Size != 1048576 {
		t.Fatalf("size = %v, want 1048576", execution.Size)
	}
	if execution.Filename == nil || !strings.Contains(*execution.Filename, "/pg-dump-postgres-") {
		t.Fatalf("filename = %v", execution.Filename)
	}
	if execution.FinishedAt == nil {
		t.Fatal("finished_at was not recorded")
	}
	if !strings.Contains(strings.Join(fake.commands, "\n"), "pg_dump --format=custom") {
		t.Fatalf("the dump never ran: %v", fake.commands)
	}
}

// TestE18bFailedDumpIsRecorded proves that a dump error still writes its row.
func TestE18bFailedDumpIsRecorded(t *testing.T) {
	client := e18bDatabase(t)
	ctx := client.Context()
	e18bSeedPostgresBackup(t, ctx)

	e18bUseTransport(t, &e18bFakeTransport{failDump: true})

	backup, err := model.Find[models.ScheduledDatabaseBackup](ctx, 1)
	if err != nil {
		t.Fatalf("load the backup: %v", err)
	}
	if _, err := queue.Dispatch(ctx, NewDatabaseBackup(&backup, "")); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	execution := e18bLatestExecution(t, ctx)
	if execution.Status != "failed" {
		t.Fatalf("status = %q, want failed", execution.Status)
	}
	if execution.Message == nil || !strings.Contains(*execution.Message, "pg_dump") {
		t.Fatalf("message = %v", execution.Message)
	}
	if execution.Filename != nil {
		t.Fatalf("filename = %v, want null", *execution.Filename)
	}
}

// TestE18bClaimedOccurrenceIsCompleted proves the scheduler handshake: a
// claimed occurrence is removed when the run succeeds.
func TestE18bClaimedOccurrenceIsCompleted(t *testing.T) {
	client := e18bDatabase(t)
	ctx := client.Context()
	e18bSeedPostgresBackup(t, ctx)

	if err := db.Table("scheduled_job_deliveries").Insert(ctx, db.Values{
		"uuid":          "e18boccurrence000000001",
		"schedule_key":  "scheduled-backup:1",
		"scheduled_for": time.Now().UTC(),
		"job_type":      "database-backup",
		"resource_id":   1,
		"status":        string(models.ScheduledJobDeliveryPending),
	}); err != nil {
		t.Fatalf("insert the occurrence: %v", err)
	}
	e18bUseTransport(t, &e18bFakeTransport{size: "2048"})

	backup, err := model.Find[models.ScheduledDatabaseBackup](ctx, 1)
	if err != nil {
		t.Fatalf("load the backup: %v", err)
	}
	if _, err := queue.Dispatch(ctx, NewDatabaseBackup(&backup, "e18boccurrence000000001")); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	exists, err := model.Query[models.ScheduledJobDelivery]().
		WhereEq("uuid", "e18boccurrence000000001").
		Exists(ctx)
	if err != nil {
		t.Fatalf("read the occurrence: %v", err)
	}
	if exists {
		t.Fatal("the completed occurrence was not removed")
	}
}

// e18bFakeTransport answers the backup commands without a server.
type e18bFakeTransport struct {
	size     string
	failDump bool
	commands []string
}

func (f *e18bFakeTransport) Run(_ context.Context, lines []string) (string, error) {
	script := strings.Join(lines, "\n")
	f.commands = append(f.commands, script)
	if strings.Contains(script, "du -b") {
		return f.size, nil
	}
	if f.failDump && strings.Contains(script, "pg_dump") {
		return "", errors.New("pg_dump: error: connection to server failed")
	}

	return "", nil
}

// e18bUseTransport replaces the SSH transport of the job for one test.
func e18bUseTransport(t *testing.T, transport backupops.E18Transport) {
	t.Helper()

	original := e18bTransport
	e18bTransport = func(*models.Server, time.Duration) (backupops.E18Transport, error) {
		return transport, nil
	}
	t.Cleanup(func() { e18bTransport = original })
}

// e18bLatestExecution reads the newest execution of the schedule.
func e18bLatestExecution(t *testing.T, ctx context.Context) models.ScheduledDatabaseBackupExecution {
	t.Helper()

	execution, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		WhereEq("scheduled_database_backup_id", 1).
		OrderByDesc("id").
		First(ctx)
	if err != nil {
		t.Fatalf("read the execution: %v", err)
	}

	return execution
}

// e18bDatabase prepares the E-18b database from the PHP schema.
func e18bDatabase(t *testing.T) *laraveltest.Client {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the E-18b database tests")
	}
	dsn := e18bPrepareDatabase(t, baseURL)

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

// e18bTables are created from the PHP schema, parents first.
var e18bTables = []string{
	"teams",
	"instance_settings",
	"private_keys",
	"servers",
	"server_settings",
	"standalone_dockers",
	"projects",
	"environments",
	"standalone_postgresqls",
	"s3_storages",
	"scheduled_database_backup_s3_storage",
	"scheduled_database_backups",
	"scheduled_database_backup_executions",
	"database_backup_s3_replicas",
	"scheduled_job_deliveries",
	"notification_throttles",
	"email_notification_settings",
	"discord_notification_settings",
	"slack_notification_settings",
	"telegram_notification_settings",
	"pushover_notification_settings",
	"webhook_notification_settings",
}

func e18bPrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	const name = "coolify_e18b"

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
	for _, table := range e18bTables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range e18bTables {
		ddl, err := e18bCreateTableSQL(string(dump), table)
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

var e18bClosingParen = regexp.MustCompile(`(?m)^\)`)

func e18bCreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	closing := e18bClosingParen.FindStringIndex(rest)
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

// e18bSeedPostgresBackup seeds a standalone PostgreSQL database and its daily
// backup schedule.
func e18bSeedPostgresBackup(t *testing.T, ctx context.Context) {
	t.Helper()

	if _, err := db.Exec(ctx, "insert into teams (id, name, personal_team, created_at, updated_at) values (1, 'Golden Team', false, now(), now())"); err != nil {
		t.Fatalf("insert the team: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into instance_settings (id) values (0)"); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}
	key, err := crypt.EncryptString(ctx, e18bTestPrivateKey)
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id":          1,
		"uuid":        "e18bkey000000000000001",
		"name":        "golden-key",
		"private_key": key,
		"team_id":     1,
	}); err != nil {
		t.Fatalf("insert the private key: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id":             1,
		"uuid":           "e18bserver000000000001",
		"name":           "golden-server",
		"ip":             "10.0.0.1",
		"user":           "root",
		"port":           22,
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
		"uuid":      "e18bdestination000001",
		"network":   "coolify",
		"server_id": 1,
	}); err != nil {
		t.Fatalf("insert the destination: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id":      1,
		"uuid":    "e18bproject0000000001",
		"name":    "Golden Project",
		"team_id": 1,
	}); err != nil {
		t.Fatalf("insert the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id":         1,
		"uuid":       "e18benvironment0001",
		"name":       "production",
		"project_id": 1,
	}); err != nil {
		t.Fatalf("insert the environment: %v", err)
	}
	password, err := crypt.EncryptString(ctx, "fixture-postgres-password")
	if err != nil {
		t.Fatalf("encrypt the database password: %v", err)
	}
	if err := db.Table("standalone_postgresqls").Insert(ctx, db.Values{
		"id":                1,
		"uuid":              "e18bpostgres000000001",
		"name":              "golden-postgres",
		"postgres_user":     "postgres",
		"postgres_password": password,
		"postgres_db":       "postgres",
		"image":             "postgres:18-alpine",
		"status":            "running:healthy",
		"destination_type":  models.StandaloneDockerMorphName,
		"destination_id":    1,
		"environment_id":    1,
	}); err != nil {
		t.Fatalf("insert the database: %v", err)
	}
	if err := db.Table("scheduled_database_backups").Insert(ctx, db.Values{
		"id":            1,
		"uuid":          "e18bbackup00000000001",
		"enabled":       true,
		"save_s3":       false,
		"frequency":     "daily",
		"database_type": models.StandalonePostgresqlMorphName,
		"database_id":   1,
		"team_id":       1,
		"timeout":       3600,
		"dump_all":      false,
	}); err != nil {
		t.Fatalf("insert the backup schedule: %v", err)
	}
}

// e18bTestPrivateKey is a throwaway ed25519 key, so encrypted columns scan.
const e18bTestPrivateKey = `-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACDbPruJWUhYGjbpao1NNjyuzaJS3nyzB25/m//4IG+plAAAAJBYGwA8WBsA
PAAAAAtzc2gtZWQyNTUxOQAAACDbPruJWUhYGjbpao1NNjyuzaJS3nyzB25/m//4IG+plA
AAAEBBC9AjZ0ZE0Z6gyA+UOh2DXZD4iHcULuLdJMZnIkz65eds+u4lZSFgaNulqjU02PK7N
olLefLMHbn+b//ggb6mUAAAACmdvbGRlbi1vbGQBAgM=
-----END OPENSSH PRIVATE KEY-----
`
