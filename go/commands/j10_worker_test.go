package commands_test

// J-10: a job that the application dispatches runs on a real worker. The test
// boots the production registry (bootstrap.Options) on the Redis queue and
// runs the same command the compose file starts, with --stop-when-empty.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/queue"
	"go.laravel.com/redis"
	"go.laravel.com/str"

	"app/bootstrap"
	"app/commands"
	"app/jobs"
	"app/tests/dbname"
)

var (
	j10Once   sync.Once
	j10Err    error
	j10DBName = dbname.Name("coolify_j10")
)

// j10Database creates an empty database of its own. The probe job and the
// commands under test read no Coolify table; the schedule only logs a warning
// when the instance settings are missing.
func j10Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the worker tests")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	adminURL := *parsed
	adminURL.Path = "/postgres"
	targetURL := *parsed
	targetURL.Path = "/" + j10DBName

	j10Once.Do(func() {
		j10Err = func() error {
			admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
			if err != nil {
				return fmt.Errorf("open the Postgres server: %w", err)
			}
			defer admin.Close()

			ctx := admin.Context(context.Background())
			existing, err := db.Select[int](ctx, "select 1 from pg_database where datname = ?", j10DBName)
			if err != nil {
				return fmt.Errorf("list databases: %w", err)
			}
			if len(existing) == 0 {
				if _, err := db.Exec(ctx, "create database "+j10DBName); err != nil {
					return fmt.Errorf("create %s: %w", j10DBName, err)
				}
			}

			return nil
		}()
	})
	if j10Err != nil {
		t.Fatalf("prepare the %s database: %v", j10DBName, j10Err)
	}

	return targetURL.String()
}

func j10Client(t *testing.T, extra map[string]string) *laraveltest.Client {
	t.Helper()

	env := map[string]string{
		"APP_KEY":              j08AppKey,
		"DATABASE_URL":         j10Database(t),
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BROADCAST_CONNECTION": "discard",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"REDIS_DB":             "15",
		"REDIS_CACHE_DB":       "15",
		"REDIS_URL":            "redis://127.0.0.1:6379",
		"SELF_HOSTED":          "true",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}
	for key, value := range extra {
		env[key] = value
	}

	return laraveltest.New(t, bootstrap.Options(), laraveltest.Env(env))
}

func j10RedisClient(t *testing.T) *laraveltest.Client {
	t.Helper()

	// Redis database 15 is the one the other tests use.
	client := j10Client(t, map[string]string{
		"QUEUE_CONNECTION": "redis",
		"CACHE_STORE":      "redis",
	})
	t.Setenv("J10_HEARTBEAT_DIR", t.TempDir())

	ctx := context.WithoutCancel(client.Context())
	clear := func() {
		keys := []string{}
		for _, name := range commands.J10Queues() {
			for _, suffix := range []string{"", ":delayed", ":reserved", ":payloads", ":attempts", ":notify"} {
				keys = append(keys, "queues:{"+name+"}"+suffix)
			}
		}
		_ = redis.From(ctx).Del(ctx, keys...).Err()
	}
	clear()
	t.Cleanup(clear)

	return client
}

func TestJ10TheRedisConnectionDefaultsToAQueueWithAWorker(t *testing.T) {
	client := j10RedisClient(t)

	name, ok := queue.From(client.Context()).QueueOf("redis")
	if !ok || name != commands.J10DefaultQueue || !commands.J10HasConsumer(name) {
		t.Fatalf("the redis connection queue = %q (found %v), want %s", name, ok, commands.J10DefaultQueue)
	}
}

func TestJ10ADispatchedJobRunsOnAWorkerOfItsQueue(t *testing.T) {
	client := j10RedisClient(t)
	ctx := client.Context()

	for _, name := range commands.J10Queues() {
		// A token of its own: a proof left in Redis by an earlier run cannot
		// pass for this one.
		token := "j10-" + str.UUID7()
		key := jobs.J10QueueProbeKey(token)
		t.Cleanup(func() { _ = cache.Forget(context.WithoutCancel(ctx), key) })

		if _, err := queue.From(ctx).Connection("redis").OnQueue(name).Dispatch(ctx, jobs.J10QueueProbe{Token: token}); err != nil {
			t.Fatalf("dispatch to %s: %v", name, err)
		}
		if _, found, err := cache.Get[string](ctx, key); err != nil || found {
			t.Fatalf("the probe on %s ran before a worker started (found=%v err=%v)", name, found, err)
		}

		client.Command("queue:work redis --queue=" + name + " --stop-when-empty --sleep=1").
			AssertSuccessful()

		if proof, found, err := cache.Get[string](ctx, key); err != nil || !found || proof == "" {
			t.Fatalf("the worker did not run the probe on %s (proof=%q found=%v err=%v)", name, proof, found, err)
		}
	}
}

func TestJ10QueueCheckFailsWhenNoWorkerReadsTheQueue(t *testing.T) {
	client := j10RedisClient(t)

	result := client.Command("queue:check --queue=go-high --wait=1")
	result.AssertFailed()
	result.AssertErrorOutputContains("not run within 1s")
}

func TestJ10QueueCheckRefusesTheSyncConnection(t *testing.T) {
	client := j10Client(t, map[string]string{"QUEUE_CONNECTION": "sync", "CACHE_STORE": "redis"})

	client.Command("queue:check").AssertFailed()
}

func TestJ10ScheduleLeaderRefusesALocalCache(t *testing.T) {
	client := j10Client(t, map[string]string{"QUEUE_CONNECTION": "sync", "CACHE_STORE": "memory"})

	result := client.Command("schedule:leader")
	result.AssertFailed()
}

func TestJ10TheWorkerHeartbeatWritesTheFileTheHealthCheckReads(t *testing.T) {
	client := j10RedisClient(t)

	if err := commands.J10WorkerHeartbeat(client.Context()); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	client.Command("workers:health --role=worker --max-age=30").AssertSuccessful()
	client.Command("workers:health --role=scheduler").AssertFailed()
	if _, err := commands.J10CheckHeartbeat(commands.J10RoleWorker, time.Minute, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestJ10QueueCheckPassesWhileAWorkerRuns(t *testing.T) {
	client := j10RedisClient(t)

	// The worker of the compose file, for a few seconds.
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		client.Command("queue:work redis --queue=go-webhooks --sleep=1 --max-time=6")
	}()
	t.Cleanup(func() { <-stopped })

	client.Command("queue:check --queue=go-webhooks --wait=5").
		AssertSuccessful().
		AssertErrorOutputContains("ran the probe")
}

func TestJ10TheDefaultSchedulerRunsOnlyTheGoTasks(t *testing.T) {
	t.Setenv(commands.J10FullScheduleEnv, "")
	client := j10Client(t, map[string]string{"QUEUE_CONNECTION": "sync", "CACHE_STORE": "memory"})

	result := client.Command("schedule:list --json")
	result.AssertSuccessful()
	result.AssertOutputContains("uploads:clear")
	result.AssertOutputContains("cleanup:database-import-uploads")
	for _, name := range []string{"ServerManager", "CheckForUpdates", "UpdateCoolify", "cleanup:redis", "scheduled:dispatch"} {
		result.AssertOutputMissing(name)
	}
}

func TestJ10TheFullScheduleNeedsTheSwitch(t *testing.T) {
	t.Setenv(commands.J10FullScheduleEnv, "true")
	client := j10Client(t, map[string]string{"QUEUE_CONNECTION": "sync", "CACHE_STORE": "memory", commands.J10FullScheduleEnv: "true"})

	result := client.Command("schedule:list --json")
	result.AssertSuccessful()
	result.AssertOutputContains("ServerManager")
	result.AssertOutputContains("scheduled:dispatch")
}
