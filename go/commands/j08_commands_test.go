package commands_test

// J-08: the diagnostics, log, manual-run, dev, generate, and development VM
// commands run against a copy of the Coolify schema, so every test sees the
// rows the PHP application would have.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queuetest"

	"app/bootstrap"
	"app/jobs"
	"app/models"
	"app/tests/dbname"
)

const j08AppKey = "base64:" + "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="

var (
	j08Once   sync.Once
	j08Err    error
	j08DBName = dbname.Name("coolify_j08")
)

func j08Client(t *testing.T, extra ...map[string]string) *laraveltest.Client {
	t.Helper()

	env := map[string]string{
		"APP_KEY":              j08AppKey,
		"DATABASE_URL":         j08Database(t),
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"REDIS_DB":             "15",
		"REDIS_URL":            "redis://127.0.0.1:6379",
		"SESSION_LIFETIME":     "60",
		"SELF_HOSTED":          "true",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}
	for _, layer := range extra {
		for key, value := range layer {
			env[key] = value
		}
	}

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(env))
}

func j08Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the command tests")
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	adminURL := *parsed
	adminURL.Path = "/postgres"

	targetURL := *parsed
	targetURL.Path = "/" + j08DBName
	dsn := targetURL.String()

	j08Once.Do(func() {
		j08Err = j08LoadSchema(adminURL.String(), dsn)
	})
	if j08Err != nil {
		t.Fatalf("prepare the %s database: %v", j08DBName, j08Err)
	}

	j08Truncate(t, dsn)

	return dsn
}

func j08LoadSchema(adminDSN, dsn string) error {
	admin, err := db.Open(db.Config{URL: adminDSN}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open the Postgres server: %w", err)
	}
	defer admin.Close()

	ctx := admin.Context(context.Background())
	existing, err := db.Select[int](ctx, "select 1 from pg_database where datname = ?", j08DBName)
	if err != nil {
		return fmt.Errorf("list databases: %w", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(ctx, "create database "+j08DBName); err != nil {
			return fmt.Errorf("create %s: %w", j08DBName, err)
		}
	}

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		return fmt.Errorf("read the PHP schema: %w", err)
	}

	var script strings.Builder
	for _, line := range strings.Split(string(dump), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "\\") {
			continue
		}
		script.WriteString(line)
		script.WriteString("\n")
	}

	target, err := db.Open(db.Config{URL: dsn}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open %s: %w", j08DBName, err)
	}
	defer target.Close()

	targetCtx := target.Context(context.Background())
	if _, err := db.Unprepared(targetCtx, "drop schema if exists public cascade; create schema public"); err != nil {
		return fmt.Errorf("reset the public schema: %w", err)
	}
	if _, err := db.Unprepared(targetCtx, script.String()); err != nil {
		return fmt.Errorf("load the Coolify schema: %w", err)
	}

	return nil
}

func j08Truncate(t *testing.T, dsn string) {
	t.Helper()

	conn, err := db.Open(db.Config{URL: dsn}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	defer conn.Close()

	ctx := conn.Context(context.Background())
	tables, err := db.Select[string](ctx,
		"select format('%I.%I', schemaname, tablename) from pg_tables where schemaname = 'public'")
	if err != nil {
		t.Fatalf("list the test tables: %v", err)
	}
	if len(tables) == 0 {
		return
	}

	if _, err := db.Unprepared(ctx, "truncate "+strings.Join(tables, ", ")+" restart identity cascade"); err != nil {
		t.Fatalf("truncate the test tables: %v", err)
	}
}

func j08Insert(t *testing.T, ctx context.Context, table string, values ...db.Values) {
	t.Helper()

	for _, row := range values {
		if err := db.Table(table).Insert(ctx, row); err != nil {
			t.Fatalf("insert into %s: %v", table, err)
		}
	}
}

func j08Count(t *testing.T, ctx context.Context, table, where string, args ...any) int {
	t.Helper()

	query := "select count(*) from " + table
	if where != "" {
		query += " where " + where
	}

	count, err := db.SelectOne[int](ctx, query, args...)
	if err != nil {
		t.Fatalf("count %s: %v", table, err)
	}

	return count
}

// j08SeedServer inserts a server with functional settings and its private key.
func j08SeedServer(t *testing.T, ctx context.Context, id int64, name, ip string, extra db.Values) {
	t.Helper()

	j08Insert(t, ctx, "private_keys", db.Values{
		"id": id, "uuid": fmt.Sprintf("key-%d", id), "name": "key", "private_key": "test", "team_id": 1,
	})
	server := db.Values{
		"id": id, "uuid": fmt.Sprintf("server-%d", id), "name": name, "ip": ip,
		"team_id": 1, "private_key_id": id, "proxy": "{}",
	}
	for key, value := range extra {
		server[key] = value
	}
	j08Insert(t, ctx, "servers", server)
	j08Insert(t, ctx, "server_settings", db.Values{
		"id": id, "server_id": id, "is_reachable": true, "is_usable": true,
		"server_timezone": "UTC", "docker_cleanup_frequency": "every_minute",
		"server_disk_usage_check_frequency": "0 23 * * *",
	})
}

// j08SeedApplication inserts an application whose destination is a server.
func j08SeedApplication(t *testing.T, ctx context.Context, id, serverID int64, status string) {
	t.Helper()

	j08Insert(t, ctx, "projects", db.Values{"id": 1, "uuid": "project-1", "name": "Project", "team_id": 1})
	j08Insert(t, ctx, "environments", db.Values{"id": 1, "uuid": "environment-1", "name": "Production", "project_id": 1})
	j08Insert(t, ctx, "standalone_dockers", db.Values{
		"id": serverID, "uuid": fmt.Sprintf("destination-%d", serverID), "name": "docker",
		"network": "coolify", "server_id": serverID,
	})
	j08Insert(t, ctx, "applications", db.Values{
		"id": id, "uuid": fmt.Sprintf("application-%d", id), "name": "Application",
		"git_repository": "https://github.com/example/app", "git_branch": "main",
		"build_pack": "nixpacks", "environment_id": 1, "status": status,
		"destination_type": models.StandaloneDockerMorphName, "destination_id": serverID,
	})
}

func TestJ08DiagnosticsReportsSchedulesWithoutWriting(t *testing.T) {
	client := j08Client(t)
	ctx := client.Context()

	j08SeedServer(t, ctx, 7, "Worker", "10.0.0.7", nil)
	j08Insert(t, ctx, "docker_cleanup_executions", db.Values{
		"uuid": "cleanup-1", "status": "success", "server_id": 7, "created_at": time.Now(),
	})
	j08Insert(t, ctx, "scheduled_job_deliveries",
		db.Values{
			"uuid": "delivery-1", "schedule_key": "scheduled-backup:1", "scheduled_for": time.Now(),
			"job_type": "database-backup", "resource_id": 1, "status": "pending",
		},
		db.Values{
			"uuid": "delivery-2", "schedule_key": "scheduled-backup:2", "scheduled_for": time.Now().Add(-time.Hour),
			"job_type": "database-backup", "resource_id": 2, "status": "pending",
		},
		db.Values{
			"uuid": "delivery-3", "schedule_key": "scheduled-task:3", "scheduled_for": time.Now(),
			"job_type": "scheduled-task", "resource_id": 3, "status": "completed",
		},
	)

	client.Command("scheduled:diagnostics").
		AssertSuccessful().
		AssertErrorOutputContains("Scheduler heartbeat:").
		AssertErrorOutputContains("=== Docker Cleanup Jobs ===").
		AssertOutputContains("docker-cleanup:7").
		AssertOutputContains("success @").
		AssertErrorOutputContains("=== Open and failed deliveries").
		AssertOutputContains("database-backup")

	client.Command("scheduled:diagnostics --type=deliveries").
		AssertSuccessful().
		AssertOutputContains("database-backup").
		AssertErrorOutputMissing("=== Scheduled Backups ===")

	client.Command("scheduled:diagnostics --type=docker-cleanup --server=999").
		AssertSuccessful().
		AssertErrorOutputContains("=== Docker Cleanup Jobs ===").
		AssertOutputMissing("docker-cleanup:7")

	client.Command("scheduled:diagnostics --server=abc").AssertFailed()

	if state := j08Count(t, ctx, "scheduled_job_states", ""); state != 0 {
		t.Fatalf("the diagnostics wrote %d schedule state rows; it must not write", state)
	}
}

func TestJ08ViewScheduledLogsFiltersLines(t *testing.T) {
	base := t.TempDir()
	logs := filepath.Join(base, "storage", "logs")
	if err := os.MkdirAll(logs, 0o777); err != nil {
		t.Fatal(err)
	}
	lines := strings.Join([]string{
		`{"task_name":"Nightly","task_id":5,"frequency":"0 0 * * *"}`,
		`{"task_name":"Hourly","task_id":6,"frequency":"0 * * * *"}`,
		`{"backup_name":"db","backup_id":9,"frequency":"0 0 * * *"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logs, "scheduled-2026-01-31.log"), []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}

	client := j08Client(t, map[string]string{"APP_BASE_PATH": base})

	client.Command("logs:scheduled --date=2026-01-31 --task-id=5").
		AssertSuccessful().
		AssertOutputContains(`"task_id":5`).
		AssertOutputMissing(`"task_id":6`)

	client.Command("logs:scheduled --date=2026-01-31 --hourly").
		AssertSuccessful().
		AssertOutputContains(`"task_id":6`).
		AssertOutputMissing(`"task_id":5`)

	client.Command("logs:scheduled --date=2026-01-31 --errors").
		AssertSuccessful().
		AssertErrorOutputContains("No error logs found for date 2026-01-31")

	client.Command("logs:scheduled --date=31-01-2026").AssertExitCode(2)
}

func TestJ08RunManualDispatchesTasksAndDeletesBrokenSchedules(t *testing.T) {
	client := j08Client(t)
	ctx := client.Context()
	queued := queuetest.New(client)

	j08SeedServer(t, ctx, 3, "Worker", "10.0.0.3", nil)
	j08SeedApplication(t, ctx, 11, 3, "running:healthy")
	j08Insert(t, ctx, "scheduled_tasks", db.Values{
		"id": 21, "uuid": "task-21", "name": "Nightly", "command": "php artisan",
		"frequency": "daily", "team_id": 1, "application_id": 11,
	})
	j08Insert(t, ctx, "scheduled_database_backups",
		db.Values{
			"id": 31, "uuid": "backup-31", "description": "Broken", "frequency": "daily",
			"database_type": models.StandalonePostgresqlMorphName, "database_id": 999, "team_id": 1,
		},
		db.Values{
			"id": 32, "uuid": "backup-32", "description": "Valid", "frequency": "daily",
			"database_type": models.StandalonePostgresqlMorphName, "database_id": 40, "team_id": 1,
		},
	)
	password, err := crypt.EncryptString(ctx, "secret")
	if err != nil {
		t.Fatalf("encrypt the database password: %v", err)
	}
	j08Insert(t, ctx, "standalone_postgresqls", db.Values{
		"id": 40, "uuid": "postgres-40", "name": "db", "postgres_password": password,
		"destination_type": models.StandaloneDockerMorphName, "destination_id": 3,
	})

	client.Command("schedule:run-manual --type=tasks --dry-run").
		AssertSuccessful().
		AssertErrorOutputContains("DRY RUN MODE").
		AssertErrorOutputContains("Would dispatch task job for: Nightly (ID: 21, Frequency: daily)")
	queued.AssertNothingPushed()

	client.Command("schedule:run-manual --type=tasks").
		AssertSuccessful().
		AssertErrorOutputContains("Dispatched task job for: Nightly (ID: 21, Frequency: daily)")
	queued.AssertPushed[jobs.ScheduledTask]()

	client.Command("schedule:run-manual --type=backups").
		AssertSuccessful().
		AssertErrorOutputContains("Deleting backup 31 - missing database").
		AssertErrorOutputContains("Dispatched backup job for: Valid (ID: 32, Frequency: daily)")
	queued.AssertPushed[jobs.DatabaseBackup]()

	if count := j08Count(t, ctx, "scheduled_database_backups", "id = 31"); count != 0 {
		t.Fatalf("the backup with a missing database still exists")
	}
	if count := j08Count(t, ctx, "scheduled_database_backups", "id = 32"); count != 1 {
		t.Fatalf("the valid backup was removed")
	}
}

func TestJ08DevInitCleansUpAndLinksStorage(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "public"), 0o777); err != nil {
		t.Fatal(err)
	}

	client := j08Client(t, map[string]string{
		"APP_BASE_PATH": base,
		"REDIS_URL":     "redis://127.0.0.1:1",
	})
	ctx := client.Context()
	queued := queuetest.New(client)

	j08Insert(t, ctx, "instance_settings", db.Values{"id": 0})
	j08Insert(t, ctx, "scheduled_database_backups", db.Values{
		"id": 1, "uuid": "backup-1", "frequency": "daily",
		"database_type": models.StandalonePostgresqlMorphName, "database_id": 1, "team_id": 1,
	})
	j08Insert(t, ctx, "scheduled_task_executions", db.Values{
		"uuid": "task-run", "status": "running", "scheduled_task_id": 1,
	})
	j08Insert(t, ctx, "scheduled_database_backup_executions", db.Values{
		"uuid": "backup-run", "status": "running", "scheduled_database_backup_id": 1,
	})

	client.Command("dev --init").
		AssertSuccessful().
		AssertErrorOutputContains("Generating storage link.").
		AssertErrorOutputContains("Redis cleanup failed:").
		AssertErrorOutputContains("Marked 1 stuck scheduled task executions as failed.").
		AssertErrorOutputContains("Marked 1 stuck database backup executions as failed.")

	queued.AssertPushed[jobs.CheckHelperImage]()

	if _, err := os.Lstat(filepath.Join(base, "public", "storage")); err != nil {
		t.Fatalf("public/storage was not linked: %v", err)
	}

	for _, table := range []string{"scheduled_task_executions", "scheduled_database_backup_executions"} {
		if count := j08Count(t, ctx, table, "status = 'running'"); count != 0 {
			t.Fatalf("%s still has %d running rows", table, count)
		}
		if count := j08Count(t, ctx, table, "message like 'Marked as failed during Coolify startup%'"); count != 1 {
			t.Fatalf("%s does not record the startup failure", table)
		}
	}
}

func TestJ08SeederHonorsTheFlag(t *testing.T) {
	t.Setenv("SEEDER_ENABLED", "false")

	client := j08Client(t)

	client.Command("start:seeder").
		AssertSuccessful().
		AssertErrorOutputContains("Seeder is disabled on this server.")
}

func TestJ08GenerateServicesBuildsTheBundle(t *testing.T) {
	base := t.TempDir()
	compose := filepath.Join(base, "templates", "compose")
	if err := os.MkdirAll(compose, 0o777); err != nil {
		t.Fatal(err)
	}

	alpha := strings.Join([]string{
		"# documentation: https://coolify.io/docs/alpha",
		"# slogan: Alpha service",
		"# category: tools",
		"# tags: Tools, Alpha",
		"# port: 8080",
		"services:",
		"  alpha:",
		"    image: example/alpha",
		"    environment:",
		"      - SERVICE_URL_ALPHA_8080",
		"      - OTHER=${OTHER:-x}",
		"",
	}, "\n")
	beta := "# ignore: true\nservices:\n  beta:\n    image: example/beta\n"
	gamma := "# env_file: gamma.env\nservices:\n  gamma:\n    image: example/gamma\n"
	for name, content := range map[string]string{"alpha.yaml": alpha, "beta.yml": beta, "gamma.yml": gamma} {
		if err := os.WriteFile(filepath.Join(compose, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(compose, "gamma.env"), []byte("SERVICE_URL_GAMMA_80=\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	client := j08Client(t, map[string]string{"APP_BASE_PATH": base})
	client.Command("generate:services").AssertSuccessful()

	plain := j08ReadBundle(t, filepath.Join(base, "templates", "service-templates-latest.json"))
	if len(plain.order) != 2 || plain.order[0] != "alpha" || plain.order[1] != "gamma" {
		t.Fatalf("bundle order = %v, want [alpha gamma]", plain.order)
	}

	entry := plain.entries["alpha"]
	if entry.Documentation != "https://coolify.io/docs/alpha?utm_source=coolify.io" {
		t.Fatalf("documentation = %q", entry.Documentation)
	}
	if entry.Slogan != "Alpha service" || entry.Category == nil || *entry.Category != "tools" {
		t.Fatalf("slogan/category = %q/%v", entry.Slogan, entry.Category)
	}
	if strings.Join(entry.Tags, ",") != "tools,alpha" {
		t.Fatalf("tags = %v", entry.Tags)
	}
	if entry.Port == nil || *entry.Port != "8080" || entry.Logo != "svgs/default.webp" || entry.MinVersion != "0.0.0" {
		t.Fatalf("port/logo/minversion = %v/%q/%q", entry.Port, entry.Logo, entry.MinVersion)
	}
	decoded, err := base64.StdEncoding.DecodeString(entry.Compose)
	if err != nil {
		t.Fatalf("decode compose: %v", err)
	}
	if !strings.Contains(string(decoded), "SERVICE_URL_ALPHA_8080") {
		t.Fatalf("compose does not keep the service URL variable:\n%s", decoded)
	}

	fqdn := j08ReadBundle(t, filepath.Join(base, "templates", "service-templates.json"))
	fqdnCompose, err := base64.StdEncoding.DecodeString(fqdn.entries["alpha"].Compose)
	if err != nil {
		t.Fatalf("decode the fqdn compose: %v", err)
	}
	if !strings.Contains(string(fqdnCompose), "SERVICE_FQDN_ALPHA_8080") {
		t.Fatalf("the fqdn bundle does not replace SERVICE_URL:\n%s", fqdnCompose)
	}
	gammaEnvs := fqdn.entries["gamma"].Envs
	if gammaEnvs == nil {
		t.Fatal("the fqdn bundle lost the env file")
	}
}

func TestJ08GenerateOpenAPIConvertsTheYAML(t *testing.T) {
	base := t.TempDir()
	yaml := strings.Join([]string{
		"openapi: 3.1.0",
		"info:",
		"  title: Coolify",
		"  version: 1.0.0",
		"paths:",
		"  /api/v1/version:",
		"    get:",
		"      summary: Version",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(base, "openapi.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}

	client := j08Client(t, map[string]string{"APP_BASE_PATH": base})
	client.Command("generate:openapi").
		AssertSuccessful().
		AssertErrorOutputContains("Converted OpenAPI YAML to JSON.")

	raw, err := os.ReadFile(filepath.Join(base, "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		OpenAPI string `json:"openapi"`
		Paths   map[string]any
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatalf("parse the JSON: %v", err)
	}
	if document.OpenAPI != "3.1.0" || document.Paths["/api/v1/version"] == nil {
		t.Fatalf("unexpected JSON document: %s", raw)
	}

	client.Command("generate:openapi").AssertSuccessful()

	empty := j08Client(t, map[string]string{"APP_BASE_PATH": t.TempDir()})
	empty.Command("generate:openapi").AssertFailed()
}

func TestJ08DevelopmentCommandsGuardTheirEnvironment(t *testing.T) {
	production := j08Client(t, map[string]string{"APP_ENV": "production"})
	production.Command("dev:qemu ubuntu-root").
		AssertFailed().
		AssertErrorOutputContains("This command may only run in development mode.")

	local := j08Client(t, map[string]string{"APP_ENV": "local"})

	local.Command("dev:qemu ubuntu-root debian-root --as-localhost").
		AssertFailed().
		AssertErrorOutputContains("Select exactly one QEMU profile for localhost.")

	local.Command("dev:qemu debian-root --gpu").
		AssertFailed().
		AssertErrorOutputContains("GPU passthrough needs exactly one Ubuntu root profile (ubuntu-root).")

	local.Command("dev:qemu ubuntu-root").
		AssertFailed().
		AssertErrorOutputContains("the development QEMU actions are not ported yet (X-06)")

	local.Command("dev:qemu:seed ubuntu-root").
		AssertFailed().
		AssertErrorOutputContains("the development QEMU seed action is not ported yet (X-06)")

	ctx := local.Context()
	j08SeedServer(t, ctx, 1, "Local", "10.0.0.1", nil)
	local.Command("dev:traefik-certificates 1").
		AssertFailed().
		AssertErrorOutputContains("the development Traefik certificate action is not ported yet (X-06)")
}

// j08Bundle is the decoded service template bundle of the generate test.
type j08Bundle struct {
	order   []string
	entries map[string]j08BundleEntry
}

type j08BundleEntry struct {
	Documentation string   `json:"documentation"`
	Slogan        string   `json:"slogan"`
	Compose       string   `json:"compose"`
	Tags          []string `json:"tags"`
	Category      *string  `json:"category"`
	Logo          string   `json:"logo"`
	MinVersion    string   `json:"minversion"`
	Port          *string  `json:"port"`
	Envs          *string  `json:"envs"`
}

func j08ReadBundle(t *testing.T, path string) j08Bundle {
	t.Helper()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	bundle := j08Bundle{entries: map[string]j08BundleEntry{}}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		t.Fatalf("%s is not a JSON object: %v", path, err)
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			t.Fatalf("read a bundle key: %v", err)
		}
		name, ok := key.(string)
		if !ok {
			t.Fatalf("bundle key %v is not a string", key)
		}
		var entry j08BundleEntry
		if err := decoder.Decode(&entry); err != nil {
			t.Fatalf("decode the bundle entry %s: %v", name, err)
		}
		bundle.order = append(bundle.order, name)
		bundle.entries[name] = entry
	}

	return bundle
}
