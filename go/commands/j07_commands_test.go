package commands

// J-07 gate: app:init boots on a fresh schema and repairs the state a restart
// interrupted, and the instance commands change only what they own.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/cache"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/internal/serveractions"
	"app/jobs"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

var j07DBName = dbname.Name("coolify_j07")

var (
	j07Once sync.Once
	j07Err  error
)

// j07Client returns the command application on a fresh copy of the Coolify
// schema. The schema is loaded once and the tables are truncated per test.
func j07Client(t *testing.T) *laraveltest.Client {
	t.Helper()

	// The commands read the release constants from the environment, as the
	// container does. laraveltest.Env configures the framework, not os.Environ.
	t.Setenv("COOLIFY_VERSION", "4.6.0")

	dsn := j07Database(t)

	return laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Commands: All,
		Jobs:     jobs.All,
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_URL":              "http://localhost:8000",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"COOLIFY_VERSION":      "4.6.0",
		"DATABASE_URL":         dsn,
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SELF_HOSTED":          "true",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
}

func j07Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the J-07 command tests")
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	adminURL := *parsed
	adminURL.Path = "/postgres"

	targetURL := *parsed
	targetURL.Path = "/" + j07DBName
	dsn := targetURL.String()

	j07Once.Do(func() {
		j07Err = j07LoadSchema(adminURL.String(), dsn)
	})
	if j07Err != nil {
		t.Fatalf("prepare the %s database: %v", j07DBName, j07Err)
	}

	j07Truncate(t, dsn)

	return dsn
}

func j07LoadSchema(adminDSN, dsn string) error {
	admin, err := db.Open(db.Config{URL: adminDSN}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open the Postgres server: %w", err)
	}
	defer admin.Close()

	ctx := admin.Context(context.Background())
	existing, err := db.Select[int](ctx, "select 1 from pg_database where datname = ?", j07DBName)
	if err != nil {
		return fmt.Errorf("list databases: %w", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(ctx, "create database "+j07DBName); err != nil {
			return fmt.Errorf("create %s: %w", j07DBName, err)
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
		return fmt.Errorf("open %s: %w", j07DBName, err)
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

func j07Truncate(t *testing.T, dsn string) {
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

	// Rows the tests insert with an explicit id must not collide with the ids
	// that the models generate.
	sequences, err := db.Select[string](ctx, "select sequencename from pg_sequences where schemaname = 'public'")
	if err != nil {
		t.Fatalf("list the test sequences: %v", err)
	}
	for _, sequence := range sequences {
		if _, err := db.Unprepared(ctx, "select setval('public."+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}
}

func j07Insert(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()

	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("insert into %s: %v", table, err)
	}
}

func j07Count(t *testing.T, ctx context.Context, table, where string, args ...any) int {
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

func j07Value[T any](t *testing.T, ctx context.Context, query string, args ...any) T {
	t.Helper()

	value, err := db.SelectOne[T](ctx, query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return value
}

// j07Offline replaces every seam of app:init that reaches the network, Redis,
// or a server, and records the deployments that the startup tried to sync.
type j07Offline struct {
	synced       []int64
	templates    int
	changelog    int
	helperImage  int
	publicIPs    int
	aliveSignals int
	// dynamicProxy is the setup that app:init runs outside of a test.
	dynamicProxy func(context.Context, *models.Server) error
}

func j07UseOfflineSeams(t *testing.T) *j07Offline {
	t.Helper()

	offline := &j07Offline{}

	originalTemplates, originalChangelog, originalHelper := j07DispatchPullTemplates, j07DispatchPullChangelog, j07DispatchPullHelperImage
	originalAlive, originalDetect := j07SendAliveSignal, j07DetectPublicIPs
	originalSync, originalDynamic, originalImport := j07SyncGithubDeployment, j07SetupDynamicProxyConfiguration, j07QueueImportStop
	offline.dynamicProxy = j07SetupDynamicProxyConfiguration
	originalRedis, originalNames, originalStucked := j07CleanupRedis, j07CleanupNames, j07CleanupStuckedResources

	j07DispatchPullTemplates = func(context.Context) error { offline.templates++; return nil }
	j07DispatchPullChangelog = func(context.Context) error { offline.changelog++; return nil }
	j07DispatchPullHelperImage = func(context.Context) error { offline.helperImage++; return nil }
	j07SendAliveSignal = func(context.Context) error { offline.aliveSignals++; return nil }
	j07DetectPublicIPs = func(context.Context, []string) map[string]string { offline.publicIPs++; return nil }
	j07SyncGithubDeployment = func(_ context.Context, deployment models.ApplicationDeploymentQueue) error {
		offline.synced = append(offline.synced, deployment.ID)

		return nil
	}
	j07SetupDynamicProxyConfiguration = func(context.Context, *models.Server) error { return nil }
	j07QueueImportStop = func(context.Context, j07Activity) error { return nil }
	j07CleanupRedis = func(context.Context, *console.Console) error { return nil }
	j07CleanupNames = func(context.Context, *console.Console) error { return nil }
	j07CleanupStuckedResources = func(context.Context, *console.Console) error { return nil }

	t.Cleanup(func() {
		j07DispatchPullTemplates, j07DispatchPullChangelog, j07DispatchPullHelperImage = originalTemplates, originalChangelog, originalHelper
		j07SendAliveSignal, j07DetectPublicIPs = originalAlive, originalDetect
		j07SyncGithubDeployment, j07SetupDynamicProxyConfiguration, j07QueueImportStop = originalSync, originalDynamic, originalImport
		j07CleanupRedis, j07CleanupNames, j07CleanupStuckedResources = originalRedis, originalNames, originalStucked
	})

	return offline
}

func TestJ07InitBootsOnAFreshInstall(t *testing.T) {
	client := j07Client(t)
	offline := j07UseOfflineSeams(t)
	ctx := client.Context()

	client.Command("app:init").AssertSuccessful()

	if offline.templates != 1 || offline.changelog != 1 || offline.helperImage != 1 {
		t.Fatalf("startup pulls = %d/%d/%d, want each job once", offline.templates, offline.changelog, offline.helperImage)
	}

	closesAt, found, err := cache.From(ctx).Get[int64](ctx, j07RootSetupCacheKey)
	if err != nil {
		t.Fatalf("read the root setup window: %v", err)
	}
	if !found || closesAt <= time.Now().Unix() {
		t.Fatalf("root setup window = %d (%v), want a future timestamp", closesAt, found)
	}
}

func TestJ07InitRepairsInterruptedWork(t *testing.T) {
	client := j07Client(t)
	offline := j07UseOfflineSeams(t)
	ctx := client.Context()

	j07Insert(t, ctx, "instance_settings", db.Values{
		"id": 0, "do_not_track": true, "update_channel": "stable",
	})
	j07Insert(t, ctx, "teams", db.Values{"id": 1, "name": "Team"})
	j07Insert(t, ctx, "projects", db.Values{"id": 1, "uuid": "project-1", "name": "Project", "team_id": 1})
	j07Insert(t, ctx, "environments", db.Values{"id": 1, "uuid": "env-1", "name": "feature/login", "project_id": 1})
	j07Insert(t, ctx, "users", db.Values{
		"id": 1, "name": "Jane Cooper", "email": "Jane.Cooper@Example.com",
	})

	j07Insert(t, ctx, "servers", db.Values{
		"id": 1, "uuid": "server-1", "name": "Server", "ip": "203.0.113.10",
		"team_id": 1, "private_key_id": 1,
	})
	if _, err := db.Exec(ctx, `update servers set proxy = '{"type":"TRAEFIK_V2"}'::json where id = 1`); err != nil {
		t.Fatalf("set the old proxy type: %v", err)
	}

	j07Insert(t, ctx, "services", db.Values{
		"id": 1, "uuid": "service-running", "name": "Service", "environment_id": 1,
		"docker_compose_raw": "services: {}",
	})

	j07Insert(t, ctx, "scheduled_tasks", db.Values{
		"id": 1, "uuid": "task-1", "name": "Task", "command": "true", "frequency": "0 0 * * *", "team_id": 1,
	})
	j07Insert(t, ctx, "scheduled_task_executions", db.Values{"id": 1, "uuid": "exec-1", "status": "running", "scheduled_task_id": 1})
	j07Insert(t, ctx, "scheduled_task_executions", db.Values{"id": 2, "uuid": "exec-2", "status": "success", "scheduled_task_id": 1})

	j07Insert(t, ctx, "scheduled_database_backups", db.Values{
		"id": 1, "uuid": "backup-1", "enabled": true, "save_s3": false, "frequency": "0 0 * * *",
		"database_type": models.StandalonePostgresqlMorphName, "database_id": 1, "team_id": 1,
	})
	j07Insert(t, ctx, "scheduled_database_backup_executions", db.Values{
		"id": 1, "uuid": "backup-exec-1", "status": "running", "scheduled_database_backup_id": 1,
	})
	j07Insert(t, ctx, "scheduled_database_backup_executions", db.Values{
		"id": 2, "uuid": "backup-exec-2", "status": "success", "scheduled_database_backup_id": 1,
	})

	j07Insert(t, ctx, "application_deployment_queues", db.Values{
		"id": 1, "application_id": "1", "deployment_uuid": "deploy-1", "status": "in_progress",
	})
	j07Insert(t, ctx, "application_deployment_queues", db.Values{
		"id": 2, "application_id": "1", "deployment_uuid": "deploy-2", "status": "queued",
	})
	j07Insert(t, ctx, "application_deployment_queues", db.Values{
		"id": 3, "application_id": "1", "deployment_uuid": "deploy-3", "status": "finished",
	})

	j07Insert(t, ctx, "standalone_postgresqls", db.Values{
		"id": 0, "uuid": "instance-db", "name": "coolify-db", "postgres_password": "secret",
		"destination_type": models.StandaloneDockerMorphName, "destination_id": 0,
		"deleted_at": time.Now().UTC(),
	})

	j07InsertActivity(t, ctx, 1, `{"status":"queued","operation":"database-start","type_uuid":"db-1"}`)
	j07InsertActivity(t, ctx, 2, `{"status":"queued","operation":"deploy","type_uuid":"app-1"}`)
	j07InsertActivity(t, ctx, 3, `{"status":"in_progress","operation":"database_import","type_uuid":"db-1"}`)
	j07InsertActivity(t, ctx, 4, `{"status":"in_progress","operation":"service-start","type_uuid":"service-running"}`)
	j07InsertActivity(t, ctx, 5, `{"status":"in_progress","operation":"service-start","type_uuid":"service-gone"}`)
	j07InsertActivity(t, ctx, 6, `{"status":"success","operation":"database-start","type_uuid":"db-1"}`)

	client.Command("app:init").AssertSuccessful()

	if status, message, finished := j07Execution(t, ctx, "scheduled_task_executions", 1); status != "failed" ||
		message != j07InterruptedReason || finished == nil {
		t.Fatalf("task execution = %q %q %v, want the interrupted failure", status, message, finished)
	}
	if status, _, _ := j07Execution(t, ctx, "scheduled_task_executions", 2); status != "success" {
		t.Fatalf("successful task execution = %q, want success", status)
	}
	if status, message, finished := j07Execution(t, ctx, "scheduled_database_backup_executions", 1); status != "failed" ||
		message != j07InterruptedReason || finished == nil {
		t.Fatalf("backup execution = %q %q %v, want the interrupted failure", status, message, finished)
	}

	if status := j07Value[string](t, ctx, "select status from application_deployment_queues where id = 1"); status != "failed" {
		t.Fatalf("in-progress deployment = %q, want failed", status)
	}
	if status := j07Value[string](t, ctx, "select status from application_deployment_queues where id = 2"); status != "failed" {
		t.Fatalf("queued deployment = %q, want failed", status)
	}
	if status := j07Value[string](t, ctx, "select status from application_deployment_queues where id = 3"); status != "finished" {
		t.Fatalf("finished deployment = %q, want unchanged", status)
	}
	if len(offline.synced) != 2 || offline.synced[0] != 1 || offline.synced[1] != 2 {
		t.Fatalf("synced deployments = %v, want the two interrupted ones", offline.synced)
	}

	if name := j07Value[string](t, ctx, "select name from environments where id = 1"); name != "feature-login" {
		t.Fatalf("environment name = %q, want the slash replaced", name)
	}
	if email := j07Value[string](t, ctx, "select email from users where id = 1"); email != "jane.cooper@example.com" {
		t.Fatalf("email = %q, want the lowercased address", email)
	}
	if kind := j07Value[string](t, ctx, `select proxy->>'type' from servers where id = 1`); kind != "TRAEFIK" {
		t.Fatalf("proxy type = %q, want TRAEFIK", kind)
	}

	if status := j07Value[string](t, ctx, `select properties->>'status' from activity_log where id = 1`); status != "error" {
		t.Fatalf("started database activity = %q, want error", status)
	}
	if status := j07Value[string](t, ctx, `select properties->>'status' from activity_log where id = 2`); status != "queued" {
		t.Fatalf("deployment activity = %q, want it untouched", status)
	}
	if status := j07Value[string](t, ctx, `select properties->>'status' from activity_log where id = 3`); status != "error" {
		t.Fatalf("import activity = %q, want error", status)
	}
	if status := j07Value[string](t, ctx, `select properties->>'status' from activity_log where id = 4`); status != "error" {
		t.Fatalf("service activity = %q, want error", status)
	}
	if status := j07Value[string](t, ctx, `select properties->>'status' from activity_log where id = 5`); status != "in_progress" {
		t.Fatalf("unknown service activity = %q, want it untouched", status)
	}
	if status := j07Value[string](t, ctx, `select properties->>'status' from activity_log where id = 6`); status != "success" {
		t.Fatalf("successful activity = %q, want it untouched", status)
	}
	if stored := j07Value[string](t, ctx, `select properties->>'error' from activity_log where id = 3`); !strings.Contains(stored, "partly restored") {
		t.Fatalf("import error = %q, want the partly restored warning", stored)
	}
	if description := j07Value[string](t, ctx, "select description from activity_log where id = 1"); !strings.Contains(description, "Interrupted by a Coolify restart.") {
		t.Fatalf("activity description = %q, want the failure appended", description)
	}

	if trashed := j07Value[bool](t, ctx, `select deleted_at is not null from standalone_postgresqls where id = 0`); trashed {
		t.Fatal("the instance database is still soft-deleted")
	}
	if count := j07Count(t, ctx, "scheduled_database_backups", "database_id = 0 and database_type = ?", models.StandalonePostgresqlMorphName); count != 1 {
		t.Fatalf("instance database backups = %d, want one nightly backup", count)
	}
}

// j07InsertActivity writes a log row with its JSON properties.
func j07InsertActivity(t *testing.T, ctx context.Context, id int64, properties string) {
	t.Helper()

	if _, err := db.Exec(ctx, `insert into activity_log (id, description, properties, created_at, updated_at) values (?, '[]', ?::jsonb, now(), now())`, id, properties); err != nil {
		t.Fatalf("insert activity %d: %v", id, err)
	}
}

func j07Execution(t *testing.T, ctx context.Context, table string, id int64) (string, string, *time.Time) {
	t.Helper()

	row := j07Value[struct {
		Status     string     `db:"status"`
		Message    *string    `db:"message"`
		FinishedAt *time.Time `db:"finished_at"`
	}](t, ctx, "select status, message, finished_at from "+table+" where id = ?", id)

	message := ""
	if row.Message != nil {
		message = *row.Message
	}

	return row.Status, message, row.FinishedAt
}

func TestJ07UpdateChannel(t *testing.T) {
	client := j07Client(t)
	ctx := client.Context()

	j07Insert(t, ctx, "instance_settings", db.Values{"id": 0, "update_channel": "stable"})

	client.Command("app:update-channel nightly").AssertSuccessful()

	var settings struct {
		UpdateChannel         string  `db:"update_channel"`
		PreviousUpdateChannel *string `db:"previous_update_channel"`
	}
	if err := db.Table("instance_settings").Select("update_channel", "previous_update_channel").WhereEq("id", 0).FirstInto(ctx, &settings); err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	if settings.UpdateChannel != "nightly" || settings.PreviousUpdateChannel != nil {
		t.Fatalf("channel = %q previous = %v, want nightly with no previous channel", settings.UpdateChannel, settings.PreviousUpdateChannel)
	}

	client.Command("app:update-channel preview").AssertSuccessful()
	if previous := j07Value[*string](t, ctx, "select previous_update_channel from instance_settings where id = 0"); previous == nil || *previous != "nightly" {
		t.Fatalf("previous channel = %v, want nightly", previous)
	}

	client.Command("app:update-channel custom").AssertFailed()
	if channel := j07Value[string](t, ctx, "select update_channel from instance_settings where id = 0"); channel != "preview" {
		t.Fatalf("channel = %q after a refused switch, want preview", channel)
	}
}

func TestJ07CheckDeploymentQueueCancelsOldDeployments(t *testing.T) {
	client := j07Client(t)
	ctx := client.Context()

	old := time.Now().UTC().Add(-2 * time.Hour)
	j07Insert(t, ctx, "application_deployment_queues", db.Values{
		"id": 1, "application_id": "1", "deployment_uuid": "old-deploy", "status": "queued", "created_at": old,
	})
	j07Insert(t, ctx, "application_deployment_queues", db.Values{
		"id": 2, "application_id": "1", "deployment_uuid": "fresh-deploy", "status": "queued", "created_at": time.Now().UTC(),
	})

	client.Command("check:deployment-queue --force --seconds=3600").AssertSuccessful()

	if status := j07Value[string](t, ctx, "select status from application_deployment_queues where id = 1"); status != "failed" {
		t.Fatalf("old deployment = %q, want failed", status)
	}
	if finished := j07Value[bool](t, ctx, "select finished_at is not null from application_deployment_queues where id = 1"); !finished {
		t.Fatal("the cancelled deployment has no end time")
	}
	if status := j07Value[string](t, ctx, "select status from application_deployment_queues where id = 2"); status != "queued" {
		t.Fatalf("fresh deployment = %q, want queued", status)
	}
}

func TestJ07MigrationHonoursTheEnabledFlag(t *testing.T) {
	client := j07Client(t)

	t.Setenv("MIGRATION_ENABLED", "false")
	client.Command("start:migration").AssertSuccessful().AssertErrorOutputContains("Migration is disabled on this server.")

	t.Setenv("MIGRATION_ENABLED", "true")
	client.Command("start:migration").AssertSuccessful().AssertErrorOutputContains("Migration is enabled on this server.")
}

func TestJ07ClearGlobalSearchCache(t *testing.T) {
	client := j07Client(t)
	ctx := client.Context()

	j07Insert(t, ctx, "teams", db.Values{"id": 1, "name": "One"})
	j07Insert(t, ctx, "teams", db.Values{"id": 2, "name": "Two"})
	for _, teamID := range []int64{1, 2} {
		if err := cache.From(ctx).Put(ctx, "global_search_items_"+fmt.Sprint(teamID), []string{"item"}, time.Hour); err != nil {
			t.Fatalf("seed the search cache: %v", err)
		}
	}

	client.Command("search:clear --all").AssertSuccessful()

	for _, teamID := range []int64{1, 2} {
		if found, err := cache.From(ctx).Has(ctx, "global_search_items_"+fmt.Sprint(teamID)); err != nil || found {
			t.Fatalf("team %d cache = %v (%v), want it cleared", teamID, found, err)
		}
	}

	client.Command("search:clear --team=99").AssertFailed().AssertErrorOutputContains("Team with ID 99 not found.")
	client.Command("search:clear").AssertFailed().AssertErrorOutputContains("No authenticated user found")
}

func TestJ07TraefikJobClearsStaleVersions(t *testing.T) {
	client := j07Client(t)
	ctx := client.Context()

	j07Insert(t, ctx, "teams", db.Values{"id": 1, "name": "Team"})
	j07Insert(t, ctx, "servers", db.Values{
		"id": 1, "uuid": "server-1", "name": "Plain", "ip": "203.0.113.10", "team_id": 1, "private_key_id": 1,
	})
	j07Insert(t, ctx, "servers", db.Values{
		"id": 2, "uuid": "server-2", "name": "Caddy", "ip": "203.0.113.11", "team_id": 1, "private_key_id": 1,
	})
	j07Insert(t, ctx, "servers", db.Values{
		"id": 3, "uuid": "server-3", "name": "Traefik", "ip": "203.0.113.12", "team_id": 1, "private_key_id": 1,
	})

	if _, err := db.Exec(ctx, `update servers set detected_traefik_version = 'v3.6.0', traefik_outdated_info = '{"type":"patch_update"}'::json where id in (1, 2, 3)`); err != nil {
		t.Fatalf("seed the versions: %v", err)
	}
	if _, err := db.Exec(ctx, `update servers set proxy = '{"type":"CADDY","status":"running"}'::json where id = 2`); err != nil {
		t.Fatalf("set the Caddy proxy: %v", err)
	}
	if _, err := db.Exec(ctx, `update servers set proxy = '{"type":"TRAEFIK","status":"running"}'::json where id = 3`); err != nil {
		t.Fatalf("set the Traefik proxy: %v", err)
	}

	// An empty Traefik table still clears the rows of servers that are not on
	// Traefik, then stops before it reads any server.
	job := jobs.J07CheckTraefikVersion{Versions: map[string]string{}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("run the Traefik check: %v", err)
	}

	for _, id := range []int64{1, 2} {
		if detected := j07Value[*string](t, ctx, "select detected_traefik_version from servers where id = ?", id); detected != nil {
			t.Fatalf("server %d still reports %q", id, *detected)
		}
		if outdated := j07Value[*string](t, ctx, "select traefik_outdated_info::text from servers where id = ?", id); outdated != nil {
			t.Fatalf("server %d still stores %q", id, *outdated)
		}
	}
	if detected := j07Value[*string](t, ctx, "select detected_traefik_version from servers where id = 3"); detected == nil || *detected != "v3.6.0" {
		t.Fatalf("the Traefik server = %v, want its detected version kept", detected)
	}
}

func TestJ07CompressLegacyLogFile(t *testing.T) {
	directory := t.TempDir()
	legacy := directory + "/laravel.log"
	if err := os.WriteFile(legacy, []byte("old line\n"), 0o644); err != nil {
		t.Fatalf("write the log: %v", err)
	}

	archive, err := j07CompressLegacyLogFile(directory, time.Date(2026, 12, 9, 12, 30, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if archive != directory+"/laravel-legacy-20261209-123000.log.gz" {
		t.Fatalf("archive = %q", archive)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("the legacy log still exists: %v", err)
	}
	if info, err := os.Stat(archive); err != nil || info.Size() == 0 {
		t.Fatalf("archive = %v, %v", info, err)
	}

	// A directory without a legacy log has nothing to compress.
	if archive, err := j07CompressLegacyLogFile(t.TempDir(), time.Now()); err != nil || archive != "" {
		t.Fatalf("empty directory = %q, %v", archive, err)
	}
}

func TestJ07ServiceVersionHelpers(t *testing.T) {
	images, err := j07ServiceImages("services:\n  web:\n    image: ghcr.io/acme/web:1.4.2\n  db:\n    image: postgres:16\n")
	if err != nil {
		t.Fatalf("parse the template: %v", err)
	}
	if len(images) != 2 || images[0].Name != "web" || images[0].Image != "ghcr.io/acme/web:1.4.2" || images[1].Name != "db" {
		t.Fatalf("images = %+v", images)
	}

	if repository, tag := j07ParseImage("ghcr.io/acme/web:1.4.2"); repository != "ghcr.io/acme/web" || tag != "1.4.2" {
		t.Fatalf("parsed %q:%q", repository, tag)
	}
	if _, tag := j07ParseImage("postgres:${PG_VERSION}"); tag != "latest" {
		t.Fatalf("variable tag = %q, want latest", tag)
	}

	if best := j07PreferShorterVersion([]string{"1.8.1", "1.8", "1"}); best != "1.8" {
		t.Fatalf("shorter version = %q, want major.minor before major", best)
	}
	if best := j07PreferShorterVersion([]string{"1.8.1", "1.8"}); best != "1.8" {
		t.Fatalf("shorter version = %q, want major.minor", best)
	}

	sorted := j07SortSemanticVersions([]string{"2025.01.02", "2025.10.01", "1.9.0", "1.10.0"})
	if sorted[0] != "2025.10.01" || sorted[1] != "2025.01.02" {
		t.Fatalf("date order = %v", sorted)
	}
}

func TestJ07UpdateServiceVersionsFromRegistry(t *testing.T) {
	directory := t.TempDir()
	template := directory + "/web.yaml"
	content := "# keep this comment\nservices:\n  web:\n    image: acme/web:1.4.1\n"
	if err := os.WriteFile(template, []byte(content), 0o644); err != nil {
		t.Fatalf("write the template: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/repositories/acme/web/tags" {
			w.WriteHeader(http.StatusNotFound)

			return
		}
		_, _ = w.Write([]byte(`{"results":[{"name":"1.4.2","digest":"sha-142"},{"name":"1.4.3","digest":"sha-143"}]}`))
	}))
	t.Cleanup(server.Close)

	original := j07DockerHubBase
	j07DockerHubBase = server.URL + "/v2/repositories/"
	t.Cleanup(func() { j07DockerHubBase = original })

	command := &UpdateServiceVersions{service: "web"}
	command.client = server.Client()
	command.registryCache = map[string][]j07Tag{}
	command.processTemplate(context.Background(), console.New(nil, io.Discard, io.Discard), template)

	updated, err := os.ReadFile(template)
	if err != nil {
		t.Fatalf("read the template: %v", err)
	}
	if !strings.Contains(string(updated), "# keep this comment") {
		t.Fatalf("the comment was lost:\n%s", updated)
	}
	if !strings.Contains(string(updated), "image: acme/web:1.4.3") {
		t.Fatalf("the image was not updated:\n%s", updated)
	}
	if command.stats.failed != 0 || command.stats.updated != 1 {
		t.Fatalf("stats = %+v, want one updated template", command.stats)
	}
}

func TestJ07UpdateChannelRefusesUnknownChannel(t *testing.T) {
	client := j07Client(t)
	ctx := client.Context()
	j07Insert(t, ctx, "instance_settings", db.Values{"id": 0, "update_channel": "stable"})

	client.Command("app:update-channel beta").AssertFailed().AssertErrorOutputContains("is not an update channel")

	if channel := j07Value[string](t, ctx, "select update_channel from instance_settings where id = 0"); channel != "stable" {
		t.Fatalf("channel = %q, want stable", channel)
	}
}

type j07ProxyRecorder struct {
	commands [][]string
}

func (r *j07ProxyRecorder) Execute(_ context.Context, commands []string, _ serveractions.ExecOptions) (string, error) {
	r.commands = append(r.commands, commands)

	return "", nil
}

func TestJ07InitWritesTheDashboardRoutesOfTheCoolifyHost(t *testing.T) {
	client := j07Client(t)
	offline := j07UseOfflineSeams(t)
	ctx := client.Context()

	j07SetupDynamicProxyConfiguration = offline.dynamicProxy
	recorder := &j07ProxyRecorder{}
	jobs.ProxyFilesExecutorOverride = func(context.Context, *models.Server) (serveractions.Executor, error) { return recorder, nil }
	t.Cleanup(func() { jobs.ProxyFilesExecutorOverride = nil })

	j07Insert(t, ctx, "instance_settings", db.Values{
		"id": 0, "update_channel": "stable", "fqdn": "https://coolify.example.com",
	})
	j07Insert(t, ctx, "teams", db.Values{"id": 0, "name": "Root"})
	j07Insert(t, ctx, "servers", db.Values{
		"id": 0, "uuid": "localhost", "name": "localhost", "ip": "host.docker.internal", "team_id": 0, "private_key_id": 1,
	})
	if _, err := db.Exec(ctx, `update servers set proxy = '{"type":"TRAEFIK"}'::json`); err != nil {
		t.Fatalf("set the proxy type: %v", err)
	}
	j07Insert(t, ctx, "servers", db.Values{
		"id": 7, "uuid": "remote", "name": "remote", "ip": "203.0.113.7", "team_id": 0, "private_key_id": 1,
	})

	client.Command("app:init").AssertSuccessful()

	if len(recorder.commands) != 1 {
		t.Fatalf("batches = %v, want one for the Coolify host only", recorder.commands)
	}
	joined := strings.Join(recorder.commands[0], "\n")
	for _, want := range []string{"mkdir -p /data/coolify/proxy//dynamic", "tee /data/coolify/proxy//dynamic/coolify.yaml"} {
		if !strings.Contains(joined, want) {
			t.Errorf("commands = %q, want %q", joined, want)
		}
	}
}
