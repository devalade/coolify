package commands_test

// J-09: the failed job list and the retry path run against the PHP schema, so
// a failure the Go worker writes is a row the PHP application reads too.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/redis"

	"app/bootstrap"
	"app/models"
)

const j09AppKey = "base64:" + "CQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQk="

var (
	j09Once   sync.Once
	j09Err    error
	j09DBName = "coolify_j09"
)

func j09Client(t *testing.T, extra ...map[string]string) *laraveltest.Client {
	t.Helper()

	env := map[string]string{
		"APP_KEY":              j09AppKey,
		"DATABASE_URL":         j09Database(t),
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

func j09Database(t *testing.T) string {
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
	targetURL.Path = "/" + j09DBName
	dsn := targetURL.String()

	j09Once.Do(func() {
		j09Err = j09LoadSchema(adminURL.String(), dsn)
	})
	if j09Err != nil {
		t.Fatalf("prepare the %s database: %v", j09DBName, j09Err)
	}

	j09Truncate(t, dsn)

	return dsn
}

func j09LoadSchema(adminDSN, dsn string) error {
	admin, err := db.Open(db.Config{URL: adminDSN}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open the Postgres server: %w", err)
	}
	defer admin.Close()

	ctx := admin.Context(context.Background())
	existing, err := db.Select[int](ctx, "select 1 from pg_database where datname = ?", j09DBName)
	if err != nil {
		return fmt.Errorf("list databases: %w", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(ctx, "create database "+j09DBName); err != nil {
			return fmt.Errorf("create %s: %w", j09DBName, err)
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
		return fmt.Errorf("open %s: %w", j09DBName, err)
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

func j09Truncate(t *testing.T, dsn string) {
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

func j09Insert(t *testing.T, ctx context.Context, table string, rows ...db.Values) {
	t.Helper()

	for _, row := range rows {
		if err := db.Table(table).Insert(ctx, row); err != nil {
			t.Fatalf("insert into %s: %v", table, err)
		}
	}
}

func j09Count(t *testing.T, ctx context.Context, table, where string, args ...any) int {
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

// j09Payload is a Go job payload, as the queue stores it.
func j09Payload(id, name string) string {
	return fmt.Sprintf(`{"version":1,"id":%q,"job":%q,"data":{},"dispatched_at":1700000000}`, id, name)
}

// j09RedisKey is the Redis key of a queue's available job list.
func j09RedisKey(name string) string {
	return "queues:{" + name + "}"
}

// j09ClearRedis removes every key a test put on a queue.
func j09ClearRedis(t *testing.T, ctx context.Context, names ...string) {
	t.Helper()

	client := redis.From(ctx)
	for _, name := range names {
		keys := []string{
			j09RedisKey(name),
			j09RedisKey(name) + ":delayed",
			j09RedisKey(name) + ":reserved",
			j09RedisKey(name) + ":payloads",
			j09RedisKey(name) + ":attempts",
			j09RedisKey(name) + ":notify",
		}
		if err := client.Del(ctx, keys...).Err(); err != nil {
			t.Fatalf("clear the Redis queue %s: %v", name, err)
		}
	}
}

func TestJ09FailedJobsAreVisibleAndRetryable(t *testing.T) {
	client := j09Client(t)
	ctx := client.Context()
	j09ClearRedis(t, ctx, "j09-retry")

	j09Insert(t, ctx, "failed_jobs",
		db.Values{
			"uuid": "0199-0000-0000-0000-0000000000a1", "connection": "redis", "queue": "j09-retry",
			"payload":   j09Payload("0199-0000-0000-0000-0000000000a1", "app/jobs.ServerManager"),
			"exception": "the queue job failed\nstack line two", "failed_at": time.Now().Add(-time.Hour),
		},
		db.Values{
			"uuid": "0199-0000-0000-0000-0000000000a2", "connection": "redis", "queue": "go-high",
			"payload":   j09Payload("0199-0000-0000-0000-0000000000a2", "app/jobs.DeleteResource"),
			"exception": "boom", "failed_at": time.Now().Add(-time.Minute),
		},
		db.Values{
			"uuid": "0199-0000-0000-0000-0000000000a3", "connection": "redis", "queue": "high",
			"payload":   `O:32:"App\\Jobs\\ApplicationDeploymentJob":1:{s:3:"foo";}`,
			"exception": "recorded by PHP", "failed_at": time.Now(),
		},
	)

	client.Command("horizon:manage --action=failed").
		AssertSuccessful().
		AssertOutputContains("0199-0000-0000-0000-0000000000a1").
		AssertOutputContains("app/jobs.ServerManager").
		AssertOutputContains("0199-0000-0000-0000-0000000000a3").
		AssertOutputContains("unknown (PHP payload)").
		AssertOutputContains("the queue job failed")

	client.Command("horizon:manage --action=failed-retry --ids=0199-0000-0000-0000-0000000000a1").
		AssertSuccessful().
		AssertErrorOutputContains("Job 0199-0000-0000-0000-0000000000a1 retried on redis:j09-retry.")

	if count := j09Count(t, ctx, "failed_jobs", "uuid = '0199-0000-0000-0000-0000000000a1'"); count != 0 {
		t.Fatalf("the retried row is still in failed_jobs")
	}
	if count := j09Count(t, ctx, "failed_jobs", ""); count != 2 {
		t.Fatalf("failed_jobs holds %d rows, want the other two", count)
	}

	// The retried payload is on the queue, so a worker can run it again.
	if length, err := redis.From(ctx).LLen(ctx, j09RedisKey("j09-retry")).Result(); err != nil || length != 1 {
		t.Fatalf("the retried job is not on the queue: len = %d, err = %v", length, err)
	}

	client.Command("horizon:manage --action=failed-retry --ids=0199-0000-0000-0000-0000000000a3").
		AssertFailed().
		AssertErrorOutputContains("recorded by PHP, retry it with the PHP application")

	j09ClearRedis(t, ctx, "j09-retry")
}

func TestJ09FailedJobsDeleteHonorsTheSelection(t *testing.T) {
	client := j09Client(t)
	ctx := client.Context()

	j09Insert(t, ctx, "failed_jobs",
		db.Values{
			"uuid": "0199-0000-0000-0000-0000000000b1", "connection": "redis", "queue": "go-high",
			"payload":   j09Payload("0199-0000-0000-0000-0000000000b1", "app/jobs.ServerManager"),
			"exception": "one", "failed_at": time.Now(),
		},
		db.Values{
			"uuid": "0199-0000-0000-0000-0000000000b2", "connection": "redis", "queue": "go-high",
			"payload":   j09Payload("0199-0000-0000-0000-0000000000b2", "app/jobs.ServerManager"),
			"exception": "two", "failed_at": time.Now(),
		},
	)

	client.Command("horizon:manage --action=failed-delete --ids=0199-0000-0000-0000-0000000000b1").
		AssertSuccessful().
		AssertErrorOutputContains("Deleted 1 failed job(s).")

	if count := j09Count(t, ctx, "failed_jobs", ""); count != 1 {
		t.Fatalf("failed_jobs holds %d rows, want 1", count)
	}

	client.Command("horizon:manage --action=failed-delete --ids=does-not-exist").
		AssertFailed().
		AssertErrorOutputContains(`no failed job has the ID "does-not-exist"`)
}

func TestJ09CanIRestartThisWorkerReadsTheDeployments(t *testing.T) {
	client := j09Client(t)
	ctx := client.Context()

	host, err := os.Hostname()
	if err != nil {
		t.Fatalf("hostname: %v", err)
	}

	j09Insert(t, ctx, "application_deployment_queues", db.Values{
		"application_id": "1", "deployment_uuid": "deploy-1", "status": string(models.DeploymentInProgress),
		"horizon_job_worker": host, "deploy_started_at": time.Now(),
	})

	client.Command("horizon:manage --can-i-restart-this-worker").
		AssertExitCode(1).
		AssertErrorOutputContains("a deployment is still in progress on " + host)

	client.Command("horizon:manage --action=can-i-restart-this-worker --worker=other-host").
		AssertSuccessful().
		AssertErrorOutputContains("no deployment is in progress on other-host")
}

func TestJ09QueueCountsAndPurgeUseTheQueueDriver(t *testing.T) {
	client := j09Client(t)
	ctx := client.Context()
	j09ClearRedis(t, ctx, "j09-counts")

	id := "0199-0000-0000-0000-0000000000c1"
	redisClient := redis.From(ctx)
	if err := redisClient.HSet(ctx, j09RedisKey("j09-counts")+":payloads", id, j09Payload(id, "app/jobs.ServerManager")).Err(); err != nil {
		t.Fatalf("seed the queue payload: %v", err)
	}
	if err := redisClient.RPush(ctx, j09RedisKey("j09-counts"), id).Err(); err != nil {
		t.Fatalf("seed the queue list: %v", err)
	}

	client.Command("horizon:manage --action=pending --connection=redis --queue=j09-counts").
		AssertSuccessful().
		AssertOutputContains("j09-counts").
		AssertOutputContains("1")

	client.Command("horizon:manage --action=purge-queues --connection=redis --queue=j09-counts --force").
		AssertSuccessful().
		AssertErrorOutputContains("Deleted 1 job(s) from redis:j09-counts.")

	if length, err := redisClient.LLen(ctx, j09RedisKey("j09-counts")).Result(); err != nil || length != 0 {
		t.Fatalf("the purged queue still holds jobs: len = %d, err = %v", length, err)
	}

	// The sync connection of a test cannot count jobs, and the command says so
	// instead of reporting an empty queue.
	client.Command("horizon:manage --action=running --queue=j09-counts").
		AssertSuccessful().
		AssertErrorOutputContains("keeps no queue counts")

	j09ClearRedis(t, ctx, "j09-counts")
}

func TestJ09JobStatusReadsTheDeploymentAndFailedRows(t *testing.T) {
	client := j09Client(t)
	ctx := client.Context()

	j09Insert(t, ctx, "application_deployment_queues", db.Values{
		"application_id": "1", "deployment_uuid": "deploy-status", "status": string(models.DeploymentInProgress),
	})
	j09Insert(t, ctx, "failed_jobs", db.Values{
		"uuid": "0199-0000-0000-0000-0000000000d1", "connection": "redis", "queue": "go-high",
		"payload":   j09Payload("0199-0000-0000-0000-0000000000d1", "app/jobs.ServerManager"),
		"exception": "boom", "failed_at": time.Now(),
	})

	client.Command("horizon:manage --job-status=deploy-status").
		AssertSuccessful().
		AssertOutputContains("in_progress")

	client.Command("horizon:manage --job-status=0199-0000-0000-0000-0000000000d1").
		AssertSuccessful().
		AssertOutputContains("failed")

	client.Command("horizon:manage --job-status=missing").
		AssertSuccessful().
		AssertOutputContains("unknown")
}
