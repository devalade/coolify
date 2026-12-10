package queuefail_test

// J-09: a job that fails permanently through a queue worker lands in the PHP
// failed_jobs table, with the payload a retry needs.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/redis"

	"app/bootstrap"
	"app/internal/queuefail"
)

const j09FailAppKey = "base64:" + "CgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgo="

var (
	j09FailOnce   sync.Once
	j09FailErr    error
	j09FailDBName = "coolify_j09_fail"
)

func j09FailClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              j09FailAppKey,
		"DATABASE_URL":         j09FailDatabase(t),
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
	}))
}

func j09FailDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the queue failure test")
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	adminURL := *parsed
	adminURL.Path = "/postgres"

	targetURL := *parsed
	targetURL.Path = "/" + j09FailDBName
	dsn := targetURL.String()

	j09FailOnce.Do(func() {
		j09FailErr = j09FailPrepare(adminURL.String(), dsn)
	})
	if j09FailErr != nil {
		t.Fatalf("prepare the %s database: %v", j09FailDBName, j09FailErr)
	}

	return dsn
}

// j09FailPrepare creates the test database with the PHP failed_jobs table,
// which is the only table this test writes.
func j09FailPrepare(adminDSN, dsn string) error {
	admin, err := db.Open(db.Config{URL: adminDSN}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open the Postgres server: %w", err)
	}
	defer admin.Close()

	ctx := admin.Context(context.Background())
	existing, err := db.Select[int](ctx, "select 1 from pg_database where datname = ?", j09FailDBName)
	if err != nil {
		return fmt.Errorf("list databases: %w", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(ctx, "create database "+j09FailDBName); err != nil {
			return fmt.Errorf("create %s: %w", j09FailDBName, err)
		}
	}

	target, err := db.Open(db.Config{URL: dsn}, postgres.Driver)
	if err != nil {
		return fmt.Errorf("open %s: %w", j09FailDBName, err)
	}
	defer target.Close()

	targetCtx := target.Context(context.Background())
	if _, err := db.Unprepared(targetCtx, strings.Join([]string{
		"drop schema if exists public cascade",
		"create schema public",
		`create table public.failed_jobs (
			id bigserial primary key,
			uuid varchar(255) not null unique,
			connection text not null,
			queue text not null,
			payload text not null,
			exception text not null,
			failed_at timestamp(0) without time zone default current_timestamp not null
		)`,
	}, "; ")); err != nil {
		return fmt.Errorf("create the failed_jobs table: %w", err)
	}

	return nil
}

// j09FailJob always fails, so the worker ends it permanently.
type j09FailJob struct {
	Reason string
}

func (j09FailJob) JobName() string { return "j09.fail" }

func (j09FailJob) Handle(context.Context) error { return errors.New("boom") }

func TestJ09FailRecordsInThePHPFailedJobsTable(t *testing.T) {
	client := j09FailClient(t)
	ctx := client.Context()

	redisKeys := []string{
		"queues:{j09-fail}", "queues:{j09-fail}:delayed", "queues:{j09-fail}:reserved",
		"queues:{j09-fail}:payloads", "queues:{j09-fail}:attempts", "queues:{j09-fail}:notify",
	}
	if err := redis.From(ctx).Del(ctx, redisKeys...).Err(); err != nil {
		t.Fatalf("clear the test queue: %v", err)
	}
	t.Cleanup(func() {
		_ = redis.From(ctx).Del(ctx, redisKeys...).Err()
	})

	app, err := queue.New(queue.Config{
		Default: "j09-fail",
		Connections: map[string]queue.Connection{
			"j09-fail": {Driver: queuefail.New("j09-fail", "default", 0), Queue: "j09-fail"},
		},
		Jobs: []any{j09FailJob{}},
	})
	if err != nil {
		t.Fatalf("build the queue: %v", err)
	}

	id, err := app.Dispatch(ctx, j09FailJob{Reason: "test"})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	worker, err := app.Worker("j09-fail")
	if err != nil {
		t.Fatalf("worker: %v", err)
	}

	reserved, err := worker.Reserve(ctx, []string{"j09-fail"})
	if err != nil || reserved == nil {
		t.Fatalf("reserve: job = %v, err = %v", reserved, err)
	}

	processed, err := worker.Process(ctx, reserved)
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	if processed.Outcome != queue.Failed {
		t.Fatalf("outcome = %s, want failed", processed.Outcome)
	}

	row, err := db.Table("failed_jobs").
		Select("uuid", "connection", "queue", "payload", "exception").
		WhereEq("uuid", string(id)).
		First[j09FailRow](ctx)
	if err != nil {
		t.Fatalf("read the failed job: %v", err)
	}

	if row.Connection != "j09-fail" || row.Queue != "j09-fail" {
		t.Fatalf("recorded connection:queue = %s:%s", row.Connection, row.Queue)
	}
	if !strings.Contains(row.Payload, `"job":"j09.fail"`) {
		t.Fatalf("payload does not hold the job: %s", row.Payload)
	}
	if !strings.Contains(row.Exception, "boom") {
		t.Fatalf("exception = %q", row.Exception)
	}
}

type j09FailRow struct {
	UUID       string `db:"uuid"`
	Connection string `db:"connection"`
	Queue      string `db:"queue"`
	Payload    string `db:"payload"`
	Exception  string `db:"exception"`
}
