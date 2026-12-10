package commands_test

// J-06: the cleanup commands run against a copy of the Coolify schema, so every
// test sees the rows the PHP application would have.

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/cache"
	laravelconfig "go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"
	"go.laravel.com/str"

	"app/bootstrap"
	"app/commands"
	"app/models"
	"app/tests/dbname"
)

const j06AppKey = "base64:" + "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="

const j06UnreachableNotification = `App\Notifications\Server\Unreachable`

var (
	j06Once   sync.Once
	j06Err    error
	j06DBName = dbname.Name("coolify_j06")
)

func j06Client(t *testing.T, extra ...map[string]string) *laraveltest.Client {
	t.Helper()

	dsn := j06Database(t)

	env := map[string]string{
		"APP_KEY":              j06AppKey,
		"DATABASE_URL":         dsn,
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

func j06Database(t *testing.T) string {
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
	targetURL.Path = "/" + j06DBName
	dsn := targetURL.String()

	j06Once.Do(func() {
		j06Err = j06LoadSchema(adminURL.String(), dsn)
	})
	if j06Err != nil {
		t.Fatalf("prepare the %s database: %v", j06DBName, j06Err)
	}

	j06Truncate(t, dsn)

	return dsn
}

func j06LoadSchema(adminDSN, dsn string) error {
	admin, err := db.Open(db.Config{URL: adminDSN}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open the Postgres server: %w", err)
	}
	defer admin.Close()

	ctx := admin.Context(context.Background())
	existing, err := db.Select[int](ctx, "select 1 from pg_database where datname = ?", j06DBName)
	if err != nil {
		return fmt.Errorf("list databases: %w", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(ctx, "create database "+j06DBName); err != nil {
			return fmt.Errorf("create %s: %w", j06DBName, err)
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
		return fmt.Errorf("open %s: %w", j06DBName, err)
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

func j06Truncate(t *testing.T, dsn string) {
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

func j06Insert(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()

	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("insert into %s: %v", table, err)
	}
}

func j06Count(t *testing.T, ctx context.Context, table string, where string, args ...any) int {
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

func j06Value[T any](t *testing.T, ctx context.Context, query string, args ...any) T {
	t.Helper()

	value, err := db.SelectOne[T](ctx, query, args...)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return value
}

func TestJ06CleanupDatabase(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()
	now := time.Now()
	old := now.AddDate(0, 0, -70)
	recent := now.Add(-time.Minute)

	j06Insert(t, ctx, "failed_jobs", db.Values{
		"uuid": "failed-old", "connection": "redis", "queue": "default", "payload": "{}", "exception": "x", "failed_at": now.AddDate(0, 0, -2),
	})
	j06Insert(t, ctx, "failed_jobs", db.Values{
		"uuid": "failed-recent", "connection": "redis", "queue": "default", "payload": "{}", "exception": "x", "failed_at": now.Add(-time.Hour),
	})
	j06Insert(t, ctx, "sessions", db.Values{"id": "session-old", "payload": "{}", "last_activity": now.Add(-2 * time.Hour).Unix()})
	j06Insert(t, ctx, "sessions", db.Values{"id": "session-recent", "payload": "{}", "last_activity": now.Unix()})
	j06Insert(t, ctx, "activity_log", db.Values{"description": "old", "created_at": old})
	j06Insert(t, ctx, "activity_log", db.Values{"description": "new", "created_at": recent})
	j06Insert(t, ctx, "audit_events", db.Values{
		"event": "old", "source": "system", "action": "test", "actor_type": "system", "description": "old",
		"created_at": now.AddDate(0, 0, -100),
	})
	j06Insert(t, ctx, "audit_events", db.Values{
		"event": "new", "source": "system", "action": "test", "actor_type": "system", "description": "new",
		"created_at": recent,
	})
	j06Insert(t, ctx, "application_deployment_queues", db.Values{
		"application_id": "1", "deployment_uuid": "old", "created_at": old,
	})
	j06Insert(t, ctx, "scheduled_task_executions", db.Values{
		"uuid": "task-old", "status": "success", "scheduled_task_id": 1, "created_at": old,
	})
	j06Insert(t, ctx, "teams", db.Values{"id": 1, "name": "Team"})
	j06Insert(t, ctx, "scheduled_database_backups", db.Values{
		"id": 1, "uuid": "backup-1", "frequency": "daily", "database_type": models.StandalonePostgresqlMorphName,
		"database_id": 1, "team_id": 1,
	})
	j06Insert(t, ctx, "github_apps", db.Values{
		"id": 1, "uuid": "github-app-1", "name": "App", "api_url": "https://api.github.com",
		"html_url": "https://github.com", "team_id": 1,
	})
	j06Insert(t, ctx, "scheduled_database_backup_executions", db.Values{
		"uuid": "backup-failed", "status": "failed", "scheduled_database_backup_id": 1, "created_at": old,
	})
	j06Insert(t, ctx, "scheduled_database_backup_executions", db.Values{
		"uuid": "backup-success", "status": "success", "scheduled_database_backup_id": 1, "created_at": old,
	})
	j06Insert(t, ctx, "github_runner_executions", db.Values{
		"uuid": "runner-completed", "github_app_id": 1, "trigger_workflow_job_id": 1, "status": "completed", "created_at": old,
	})
	j06Insert(t, ctx, "github_runner_executions", db.Values{
		"uuid": "runner-running", "github_app_id": 1, "trigger_workflow_job_id": 2, "status": "running", "created_at": old,
	})

	client.Command("cleanup:database").
		AssertSuccessful().
		AssertErrorOutputContains("Running database cleanup in dry-run mode...").
		AssertErrorOutputContains("Keep days: 60").
		AssertOutputContains("Delete 1 entries from failed_jobs.")

	if count := j06Count(t, ctx, "failed_jobs", ""); count != 2 {
		t.Fatalf("failed jobs = %d after a dry run, want 2", count)
	}

	client.Command("cleanup:database --yes").
		AssertSuccessful().
		AssertOutputContains("Delete 1 entries from failed_jobs.").
		AssertOutputContains("Delete 1 entries from sessions.").
		AssertOutputContains("Delete 1 entries from activity_log.").
		AssertOutputContains("Delete 1 entries from audit_events.").
		AssertOutputContains("Delete 1 entries from application_deployment_queues.").
		AssertOutputContains("Delete 1 entries from scheduled_task_executions.").
		AssertOutputContains("Delete 1 entries from scheduled_database_backup_executions.").
		AssertOutputContains("Delete 1 entries from github_runner_executions.")

	for table, want := range map[string]int{
		"failed_jobs":                          1,
		"sessions":                             1,
		"activity_log":                         1,
		"audit_events":                         1,
		"application_deployment_queues":        0,
		"scheduled_task_executions":            0,
		"scheduled_database_backup_executions": 1,
		"github_runner_executions":             1,
	} {
		if count := j06Count(t, ctx, table, ""); count != want {
			t.Fatalf("%s rows = %d after the cleanup, want %d", table, count, want)
		}
	}

	if name := j06Value[string](t, ctx, "select uuid from scheduled_database_backup_executions"); name != "backup-success" {
		t.Fatalf("kept backup execution %q, want the successful one", name)
	}
	if name := j06Value[string](t, ctx, "select uuid from github_runner_executions"); name != "runner-running" {
		t.Fatalf("kept runner %q, want the running one", name)
	}
}

func TestJ06CleanupNames(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	j06Insert(t, ctx, "projects", db.Values{"uuid": "project-1", "name": "My <Project>!", "team_id": 0})
	j06Insert(t, ctx, "projects", db.Values{"uuid": "project-2", "name": "  Many   Spaces  ", "team_id": 0})
	j06Insert(t, ctx, "projects", db.Values{"uuid": "project-3", "name": "<>!?", "team_id": 0})
	j06Insert(t, ctx, "projects", db.Values{"uuid": "project-4", "name": "Already Fine (v2)", "team_id": 0})

	client.Command("cleanup:names --model=Project --dry-run").
		AssertSuccessful().
		AssertErrorOutputContains("Name cleanup: would sanitize 3 records").
		AssertOutputContains("From: My <Project>!")

	if name := j06Value[string](t, ctx, "select name from projects where id = 1"); name != "My <Project>!" {
		t.Fatalf("name = %q after a dry run, want the original", name)
	}

	client.Command("cleanup:names --model=Project").
		AssertSuccessful().
		AssertErrorOutputContains("Name cleanup: sanitized 3 records")

	for id, want := range map[int64]string{
		1: "My Project",
		2: "Many Spaces",
		3: "sanitized-item",
		4: "Already Fine (v2)",
	} {
		if name := j06Value[string](t, ctx, "select name from projects where id = ?", id); name != want {
			t.Fatalf("project %d name = %q, want %q", id, name, want)
		}
	}

	client.Command("cleanup:names --model=Missing").
		AssertFailed().
		AssertErrorOutputContains("Unknown model: Missing")
}

func TestJ06CleanupUnreachableServers(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	old := time.Now().AddDate(0, 0, -10)
	for _, server := range []struct {
		id          int64
		name        string
		unreachable int
		updatedAt   time.Time
	}{
		{0, "localhost", 5, old},
		{5, "Gone", 4, old},
		{6, "Unreported", 4, old},
		{7, "Recently reported", 4, time.Now()},
	} {
		j06Insert(t, ctx, "servers", db.Values{
			"id": server.id, "uuid": fmt.Sprintf("server-%d", server.id), "name": server.name,
			"ip": "10.0.0.1", "team_id": 1, "private_key_id": 0,
			"unreachable_count": server.unreachable, "updated_at": server.updatedAt, "created_at": old,
		})
		j06Insert(t, ctx, "server_settings", db.Values{"server_id": server.id})
	}
	for _, serverID := range []int64{0, 5, 7} {
		j06Insert(t, ctx, "notification_throttles", db.Values{
			"notifiable_type": models.ServerMorphName,
			"notifiable_id":   serverID,
			"notification":    j06UnreachableNotification,
			"sent_at":         old,
		})
	}

	client.Command("cleanup:unreachable-servers").
		AssertSuccessful().
		AssertOutputContains("Cleanup unreachable server (5) with name Gone")

	if count := j06Count(t, ctx, "server_settings", "server_id = 5 and force_disabled = true"); count != 1 {
		t.Fatal("the server that stayed unreachable was not disabled")
	}
	for _, serverID := range []int64{0, 6, 7} {
		if count := j06Count(t, ctx, "server_settings", "server_id = ? and force_disabled = true", serverID); count != 0 {
			t.Fatalf("server %d was disabled, want it left alone", serverID)
		}
	}
}

func TestJ06CleanupDeploymentQueue(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	j06Insert(t, ctx, "servers", db.Values{"id": 50, "uuid": "server-50", "name": "Server 50", "ip": "10.0.0.1", "team_id": 1, "private_key_id": 0})
	j06Insert(t, ctx, "servers", db.Values{"id": 51, "uuid": "server-51", "name": "Server 51", "ip": "10.0.0.2", "team_id": 2, "private_key_id": 0})

	for _, deployment := range []struct {
		id     int64
		uuid   string
		status string
		server int64
	}{
		{1, "running", "in_progress", 50},
		{2, "queued", "queued", 50},
		{3, "finished", "finished", 50},
		{4, "other-team", "in_progress", 51},
	} {
		j06Insert(t, ctx, "application_deployment_queues", db.Values{
			"id": deployment.id, "application_id": "1", "deployment_uuid": deployment.uuid,
			"status": deployment.status, "server_id": deployment.server,
		})
	}

	removed := []string{}

	var stdout, stderr bytes.Buffer
	con := console.New(nil, &stdout, &stderr)

	command := &commands.CleanupApplicationDeploymentQueue{
		TeamID: "1",
		RemoveContainer: func(_ context.Context, server *models.Server, uuid string) error {
			removed = append(removed, fmt.Sprintf("%d/%s", server.ID, uuid))

			return nil
		},
	}
	if err := command.Run(ctx, con); err != nil {
		t.Fatalf("clean the deployment queue: %v", err)
	}

	if count := j06Count(t, ctx, "application_deployment_queues", "status = 'failed' and server_id = 50"); count != 2 {
		t.Fatalf("failed deployments = %d, want 2", count)
	}
	if status := j06Value[string](t, ctx, "select status from application_deployment_queues where id = 3"); status != "finished" {
		t.Fatalf("the finished deployment changed to %q", status)
	}
	if status := j06Value[string](t, ctx, "select status from application_deployment_queues where id = 4"); status != "in_progress" {
		t.Fatalf("the deployment of another team changed to %q", status)
	}
	if len(removed) != 2 || removed[0] != "50/running" || removed[1] != "50/queued" {
		t.Fatalf("removed containers = %v, want both deployments of server 50", removed)
	}

	var secondStdout, secondStderr bytes.Buffer
	if err := (&commands.CleanupApplicationDeploymentQueue{}).Run(ctx, console.New(nil, &secondStdout, &secondStderr)); err != nil {
		t.Fatalf("clean the deployment queue without a team: %v", err)
	}

	if count := j06Count(t, ctx, "application_deployment_queues", "status = 'failed'"); count != 2 {
		t.Fatal("a run without a team id changed a deployment")
	}
}

func TestJ06CleanupStuckedResources(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	// Teams: one without a member and a server, one with a server, one with a
	// member.
	j06Insert(t, ctx, "teams", db.Values{"id": 10, "name": "Orphan"})
	j06Insert(t, ctx, "teams", db.Values{"id": 11, "name": "Has server"})
	j06Insert(t, ctx, "teams", db.Values{"id": 12, "name": "Has member"})
	j06Insert(t, ctx, "users", db.Values{"id": 1, "name": "Member", "email": "member@example.com"})
	j06Insert(t, ctx, "team_user", db.Values{"team_id": 12, "user_id": 1, "role": "owner"})
	j06Insert(t, ctx, "servers", db.Values{"id": 20, "uuid": "server-20", "name": "Stuck", "ip": "10.0.0.1", "team_id": 11, "private_key_id": 0, "deleted_at": time.Now().AddDate(0, 0, -2)})
	j06Insert(t, ctx, "servers", db.Values{"id": 21, "uuid": "server-21", "name": "Fresh", "ip": "10.0.0.2", "team_id": 11, "private_key_id": 0, "deleted_at": time.Now().Add(-time.Hour)})
	j06Insert(t, ctx, "standalone_dockers", db.Values{"id": 700, "name": "Docker", "uuid": "docker-700", "network": "coolify", "server_id": 20})
	// J-06b: the live service needs a destination on a server that is not being
	// deleted, or cleanup:stucked-resources rightly deletes it as an orphan.
	j06Insert(t, ctx, "standalone_dockers", db.Values{"id": 701, "name": "Docker live", "uuid": "docker-701", "network": "coolify", "server_id": 21})

	j06Insert(t, ctx, "projects", db.Values{"id": 100, "uuid": "project-100", "name": "Project", "team_id": 12})
	j06Insert(t, ctx, "environments", db.Values{"id": 200, "name": "production", "project_id": 100, "uuid": "environment-200"})
	j06Insert(t, ctx, "applications", db.Values{
		"id": 300, "uuid": "application-300", "name": "Live", "environment_id": 200,
		"git_repository": "https://example.com/repo.git", "git_branch": "main", "build_pack": "nixpacks",
		"destination_type": `App\Models\StandaloneDocker`, "destination_id": 700,
	})
	j06Insert(t, ctx, "applications", db.Values{
		"id": 301, "uuid": "application-301", "name": "Deleted", "environment_id": 200, "deleted_at": time.Now(),
		"git_repository": "https://example.com/repo.git", "git_branch": "main", "build_pack": "nixpacks",
	})
	j06Insert(t, ctx, "applications", db.Values{
		"id": 302, "uuid": "application-302", "name": "Without environment", "environment_id": 999,
		"git_repository": "https://example.com/repo.git", "git_branch": "main", "build_pack": "nixpacks",
		"destination_type": `App\Models\StandaloneDocker`, "destination_id": 700,
	})

	j06Insert(t, ctx, "application_deployment_queues", db.Values{"id": 1, "application_id": "999", "deployment_uuid": "orphan"})
	j06Insert(t, ctx, "application_deployment_queues", db.Values{"id": 2, "application_id": "300", "deployment_uuid": "live"})

	j06Insert(t, ctx, "scheduled_tasks", db.Values{"id": 400, "uuid": "task-400", "name": "Nowhere", "command": "true", "frequency": "daily", "team_id": 12})
	j06Insert(t, ctx, "scheduled_tasks", db.Values{"id": 401, "uuid": "task-401", "name": "On app", "command": "true", "frequency": "daily", "team_id": 12, "application_id": 300})
	j06Insert(t, ctx, "scheduled_tasks", db.Values{"id": 402, "uuid": "task-402", "name": "On missing app", "command": "true", "frequency": "daily", "team_id": 12, "application_id": 999})

	j06Insert(t, ctx, "standalone_postgresqls", db.Values{
		"id": 600, "uuid": "database-600", "name": "Database", "postgres_password": "secret",
		"environment_id": 200, "destination_type": `App\Models\StandaloneDocker`, "destination_id": 700,
	})
	j06Insert(t, ctx, "scheduled_database_backups", db.Values{
		"id": 500, "uuid": "backup-500", "frequency": "daily", "database_type": models.StandalonePostgresqlMorphName,
		"database_id": 9999, "team_id": 12,
	})
	j06Insert(t, ctx, "scheduled_database_backups", db.Values{
		"id": 501, "uuid": "backup-501", "frequency": "daily", "database_type": models.StandalonePostgresqlMorphName,
		"database_id": 600, "team_id": 12,
	})

	j06Insert(t, ctx, "services", db.Values{"id": 850, "uuid": "service-850", "name": "Service", "environment_id": 200, "destination_type": `App\Models\StandaloneDocker`, "destination_id": 701, "docker_compose_raw": "services: {}"})
	j06Insert(t, ctx, "service_applications", db.Values{"id": 800, "uuid": "service-app-800", "name": "Orphan", "service_id": 999})
	j06Insert(t, ctx, "service_applications", db.Values{"id": 801, "uuid": "service-app-801", "name": "Owned", "service_id": 850})

	client.Command("cleanup:stucked-resources").AssertSuccessful()

	for _, team := range []int64{11, 12} {
		if count := j06Count(t, ctx, "teams", "id = ?", team); count != 1 {
			t.Fatalf("team %d was deleted, want it kept", team)
		}
	}
	if count := j06Count(t, ctx, "teams", "id = 10"); count != 0 {
		t.Fatal("the team without a member and a server was kept")
	}

	if count := j06Count(t, ctx, "application_deployment_queues", "id = 1"); count != 0 {
		t.Fatal("the deployment without an application was kept")
	}
	if count := j06Count(t, ctx, "application_deployment_queues", "id = 2"); count != 1 {
		t.Fatal("the deployment of a live application was deleted")
	}

	if count := j06Count(t, ctx, "scheduled_tasks", "id in (400, 402)"); count != 0 {
		t.Fatal("the scheduled tasks without an owner were kept")
	}
	if count := j06Count(t, ctx, "scheduled_tasks", "id = 401"); count != 1 {
		t.Fatal("the scheduled task of a live application was deleted")
	}

	if count := j06Count(t, ctx, "scheduled_database_backups", "id = 500"); count != 0 {
		t.Fatal("the backup of a missing database was kept")
	}
	if count := j06Count(t, ctx, "scheduled_database_backups", "id = 501"); count != 1 {
		t.Fatal("the backup of a live database was deleted")
	}

	if count := j06Count(t, ctx, "service_applications", "id = 800"); count != 0 {
		t.Fatal("the service application without a service was kept")
	}
	if count := j06Count(t, ctx, "service_applications", "id = 801"); count != 1 {
		t.Fatal("the service application of a live service was deleted")
	}
}

func TestJ06ServicesDelete(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	j06Insert(t, ctx, "servers", db.Values{"id": 50, "uuid": "server-50", "name": "Alpha", "ip": "10.0.0.1", "team_id": 1, "private_key_id": 0})
	j06Insert(t, ctx, "servers", db.Values{"id": 51, "uuid": "server-51", "name": "Beta", "ip": "10.0.0.2", "team_id": 1, "private_key_id": 0})

	client.Command("services:delete",
		laraveltest.Answer("What service do you want to delete?", "Server"),
		laraveltest.Answer("What server do you want to delete?", "Alpha"),
		laraveltest.Answer("Are you sure you want to delete all selected resources?", "yes"),
	).AssertSuccessful()

	if count := j06Count(t, ctx, "servers", "id = 50 and deleted_at is not null"); count != 1 {
		t.Fatal("the selected server was not soft-deleted")
	}
	if count := j06Count(t, ctx, "servers", "id = 51 and deleted_at is null"); count != 1 {
		t.Fatal("the server that was not selected changed")
	}

	if _, err := db.Table("servers").Delete(ctx); err != nil {
		t.Fatalf("clear the servers: %v", err)
	}

	client.Command("services:delete",
		laraveltest.Answer("What service do you want to delete?", "Server"),
	).AssertSuccessful().AssertErrorOutputContains("There are no applications to delete.")
}

func TestJ06ReleaseOrphanedManagedDnsRecords(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	j06Insert(t, ctx, "teams", db.Values{"id": 1, "name": "Team"})
	j06Insert(t, ctx, "projects", db.Values{"id": 1, "uuid": "project-1", "name": "Project", "team_id": 1})
	j06Insert(t, ctx, "environments", db.Values{"id": 1, "uuid": "environment-1", "name": "production", "project_id": 1})
	j06Insert(t, ctx, "integration_tokens", db.Values{
		"id": 1, "uuid": "token-1", "team_id": 1, "provider": "cloudflare", "name": "Token",
		"token": "secret", "capabilities": "[]",
	})
	j06Insert(t, ctx, "dns_provider_zones", db.Values{
		"id": 1, "uuid": "zone-1", "integration_token_id": 1, "provider_zone_id": "zone-1", "name": "example.com",
	})

	j06Insert(t, ctx, "applications", db.Values{
		"id": 1, "uuid": "application-1", "name": "Kept", "environment_id": 1, "fqdn": "keep.example.com",
		"git_repository": "https://example.com/repo.git", "git_branch": "main", "build_pack": "nixpacks",
	})
	j06Insert(t, ctx, "managed_dns_records", db.Values{
		"id": 1, "uuid": "record-1", "team_id": 1, "integration_token_id": 1, "dns_provider_zone_id": 1,
		"provider_record_id": "rec-1", "type": "A", "name": "orphan.example.com", "content": "203.0.113.1",
		"owned": false, "created_at": time.Now().AddDate(0, 0, -2),
	})
	j06Insert(t, ctx, "managed_dns_records", db.Values{
		"id": 2, "uuid": "record-2", "team_id": 1, "integration_token_id": 1, "dns_provider_zone_id": 1,
		"provider_record_id": "rec-2", "type": "A", "name": "keep.example.com", "content": "203.0.113.2",
		"owned": false, "created_at": time.Now().AddDate(0, 0, -2),
	})
	j06Insert(t, ctx, "managed_dns_record_references", db.Values{
		"id": 1, "managed_dns_record_id": 2, "resource_type": models.ApplicationMorphName, "resource_id": 1,
	})

	client.Command("dns:release-orphaned-records").
		AssertSuccessful().
		AssertErrorOutputContains("Orphaned managed DNS records processed (not_owned: 1).")

	if count := j06Count(t, ctx, "managed_dns_records", "id = 1"); count != 0 {
		t.Fatal("the orphaned record was kept")
	}
	if count := j06Count(t, ctx, "managed_dns_records", "id = 2"); count != 1 {
		t.Fatal("the record a live application uses was deleted")
	}
}

func TestJ06CleanupDatabaseImportUploads(t *testing.T) {
	client := j06Client(t)

	root := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	j06WriteUpload(t, filepath.Join(root, "upload/imports/team-1/db-old/upload-1/restore"), old)
	j06WriteUpload(t, filepath.Join(root, "upload/imports/team-1/db-new/upload-2/restore"), time.Now())
	j06WriteUpload(t, filepath.Join(root, "upload/db-solo/restore"), old)
	lockedDirectory := filepath.Join(root, "upload/imports/team-1/db-locked/upload-3/restore")
	j06WriteUpload(t, lockedDirectory, old)

	lock := cacheLock(t, client.Context(), "database-import:db-locked")

	var stdout, stderr bytes.Buffer
	con := console.New(nil, &stdout, &stderr)

	if err := (&commands.CleanupDatabaseImportUploads{Root: root}).Run(client.Context(), con); err != nil {
		t.Fatalf("cleanup the staged uploads: %v", err)
	}
	if !strings.Contains(stderr.String(), "Deleted 2 staged database import upload(s).") {
		t.Fatalf("output = %q, want the count of 2", stderr.String())
	}

	if _, err := os.Stat(filepath.Join(root, "upload/imports/team-1/db-old")); !os.IsNotExist(err) {
		t.Fatal("the old upload was kept")
	}
	if _, err := os.Stat(filepath.Join(root, "upload/db-solo")); !os.IsNotExist(err) {
		t.Fatal("the old single upload was kept, want it deleted")
	}
	if _, err := os.Stat(filepath.Join(root, "upload/imports/team-1/db-new/upload-2")); err != nil {
		t.Fatal("the recent upload was deleted")
	}
	if _, err := os.Stat(filepath.Join(root, "upload/imports/team-1/db-locked/upload-3")); err != nil {
		t.Fatal("the upload of a running import was deleted")
	}

	if _, err := lock.Release(client.Context()); err != nil {
		t.Fatalf("release the import lock: %v", err)
	}
}

func TestJ06CleanupRedis(t *testing.T) {
	client := j06Client(t)
	ctx := client.Context()

	redisClient := redis.From(ctx)
	if err := redisClient.Ping(ctx).Err(); err != nil {
		t.Skipf("Redis is not reachable: %v", err)
	}
	if err := redisClient.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("clear the test database: %v", err)
	}
	defer func() { _ = redisClient.FlushDB(ctx).Err() }()

	prefix := j06HorizonKeyPrefix()
	old := time.Now().AddDate(0, 0, -8).Unix()

	redisClient.Set(ctx, prefix+"recent_jobs", "list", 0)
	redisClient.Set(ctx, fmt.Sprintf("%s%d", prefix, old), "old", 0)
	redisClient.HSet(ctx, prefix+"job-completed", "status", "completed")
	redisClient.HSet(ctx, prefix+"job-running", "status", "processing", "created_at", time.Now().Unix())
	redisClient.Set(ctx, "queues:default", "keep", 0)

	client.Command("cleanup:redis").AssertSuccessful().
		AssertErrorOutputContains("Redis cleanup: deleted 3 items")

	for _, key := range []string{prefix + "recent_jobs", fmt.Sprintf("%s%d", prefix, old), prefix + "job-completed"} {
		if count, err := redisClient.Exists(ctx, key).Result(); err != nil || count != 0 {
			t.Fatalf("%s still exists: %d, %v", key, count, err)
		}
	}
	for _, key := range []string{prefix + "job-running", "queues:default"} {
		if count, err := redisClient.Exists(ctx, key).Result(); err != nil || count != 1 {
			t.Fatalf("%s = %d, %v; want it kept", key, count, err)
		}
	}
}

// cacheLock holds a cache lock for the test and returns it.
func cacheLock(t *testing.T, ctx context.Context, name string) *cache.AtomicLock {
	t.Helper()

	lock := cache.Lock(name, time.Minute)
	acquired, err := lock.Acquire(ctx)
	if err != nil || !acquired {
		t.Fatalf("hold the lock %s: %v, %v", name, acquired, err)
	}

	return lock
}

// j06HorizonKeyPrefix is the Horizon prefix the command reads.
func j06HorizonKeyPrefix() string {
	env := laravelconfig.ReadEnv(laravelconfig.Root())
	app := str.SlugWith(env.String("APP_NAME", "laravel"), "_")

	return env.String("REDIS_PREFIX", app+"_database_") + env.String("HORIZON_PREFIX", app+"_horizon:")
}

// j06WriteUpload writes a staged upload file with the given modification time.
func j06WriteUpload(t *testing.T, path string, modified time.Time) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte("dump"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatalf("set the time of %s: %v", path, err)
	}
}
