package scheduledjobs_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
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

// TestJ02RecordAndPublishDeliversOneOccurrence is the delivery gate: one
// schedule occurrence is published once, claimed by its job, and removed when
// the job completes.
func TestJ02RecordAndPublishDeliversOneOccurrence(t *testing.T) {
	ctx := j02DeliveryDatabase(t)
	published := []models.ScheduledJobDelivery{}
	service := scheduledjobs.New(func(_ context.Context, occurrence models.ScheduledJobDelivery) error {
		published = append(published, occurrence)

		return nil
	}, nil)

	at := time.Date(2026, 1, 1, 0, 0, 30, 0, time.UTC)
	ok, err := service.RecordAndPublish(ctx, "scheduled-task:5", "daily", "UTC", scheduledjobs.JobTypeScheduledTask, 5, nil, &at)
	if err != nil || !ok {
		t.Fatalf("RecordAndPublish = %t, %v", ok, err)
	}
	if len(published) != 1 {
		t.Fatalf("published %d occurrences, want 1", len(published))
	}
	occurrence, err := model.Query[models.ScheduledJobDelivery]().
		WhereEq("uuid", published[0].UUID).
		First(ctx)
	if err != nil {
		t.Fatalf("read the occurrence: %v", err)
	}
	if occurrence.Status != models.ScheduledJobDeliveryEnqueued {
		t.Fatalf("status = %q, want enqueued", occurrence.Status)
	}
	if !occurrence.ScheduledFor.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("scheduled_for = %s", occurrence.ScheduledFor)
	}

	again, err := service.RecordAndPublish(ctx, "scheduled-task:5", "daily", "UTC", scheduledjobs.JobTypeScheduledTask, 5, nil, &at)
	if err != nil || again {
		t.Fatalf("the same occurrence was published twice: %t, %v", again, err)
	}
	if len(published) != 1 {
		t.Fatalf("published %d occurrences after the duplicate, want 1", len(published))
	}

	claimed, err := service.Claim(ctx, occurrence.UUID, "claim-1")
	if err != nil || !claimed {
		t.Fatalf("Claim = %t, %v", claimed, err)
	}
	if claimed, err := service.Claim(ctx, occurrence.UUID, "claim-1"); err != nil || !claimed {
		t.Fatalf("the retry of Claim = %t, %v", claimed, err)
	}
	if claimed, err := service.Claim(ctx, occurrence.UUID, "claim-2"); err != nil || claimed {
		t.Fatalf("another claim token took the occurrence: %t, %v", claimed, err)
	}

	if err := service.Complete(ctx, occurrence.UUID, "claim-1"); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	exists, err := model.Query[models.ScheduledJobDelivery]().WhereEq("uuid", occurrence.UUID).Exists(ctx)
	if err != nil {
		t.Fatalf("read the occurrence: %v", err)
	}
	if exists {
		t.Fatal("the completed occurrence was not removed")
	}
}

// TestJ02RecordSkippedMarksTheOccurrence proves that a schedule that was due
// but skipped is not published again.
func TestJ02RecordSkippedMarksTheOccurrence(t *testing.T) {
	ctx := j02DeliveryDatabase(t)
	service := scheduledjobs.New(nil, nil)
	at := time.Date(2026, 1, 1, 0, 0, 30, 0, time.UTC)

	ok, err := service.RecordSkipped(ctx, "scheduled-task:6", "daily", "UTC", &at)
	if err != nil || !ok {
		t.Fatalf("RecordSkipped = %t, %v", ok, err)
	}
	if again, err := service.RecordSkipped(ctx, "scheduled-task:6", "daily", "UTC", &at); err != nil || again {
		t.Fatalf("the skipped occurrence was recorded twice: %t, %v", again, err)
	}
}

// TestJ02RecoverStaleEnqueuedReportsAMissedTask proves the lost-job path: a
// task occurrence whose queued job never started is failed and reported once,
// instead of running late.
func TestJ02RecoverStaleEnqueuedReportsAMissedTask(t *testing.T) {
	ctx := j02DeliveryDatabase(t)
	missed := []models.ScheduledJobDelivery{}
	service := scheduledjobs.New(nil, func(_ context.Context, occurrence models.ScheduledJobDelivery) error {
		missed = append(missed, occurrence)

		return nil
	})

	stale := time.Now().UTC().Add(-90 * time.Minute)
	if err := db.Table("scheduled_job_deliveries").Insert(ctx, db.Values{
		"uuid":          "goldenlosttask00000001",
		"schedule_key":  "scheduled-task:9",
		"scheduled_for": stale,
		"job_type":      scheduledjobs.JobTypeScheduledTask,
		"resource_id":   9,
		"status":        string(models.ScheduledJobDeliveryEnqueued),
		"enqueued_at":   stale,
		"created_at":    stale,
		"updated_at":    stale,
	}); err != nil {
		t.Fatalf("insert the occurrence: %v", err)
	}

	if err := service.RecoverStaleEnqueued(ctx, []string{scheduledjobs.JobTypeScheduledTask}); err != nil {
		t.Fatalf("RecoverStaleEnqueued: %v", err)
	}
	occurrence, err := model.Query[models.ScheduledJobDelivery]().WhereEq("uuid", "goldenlosttask00000001").First(ctx)
	if err != nil {
		t.Fatalf("read the occurrence: %v", err)
	}
	if occurrence.Status != models.ScheduledJobDeliveryFailed {
		t.Fatalf("status = %q, want failed", occurrence.Status)
	}
	if len(missed) != 1 {
		t.Fatalf("reported %d missed occurrences, want 1", len(missed))
	}
}

// TestJ02RecoverStaleEnqueuedPublishesALostBackupLate proves the late-run
// policy: a lost backup occurrence without a newer one is published again.
func TestJ02RecoverStaleEnqueuedPublishesALostBackupLate(t *testing.T) {
	ctx := j02DeliveryDatabase(t)
	published := 0
	service := scheduledjobs.New(func(context.Context, models.ScheduledJobDelivery) error {
		published++

		return nil
	}, nil)

	stale := time.Now().UTC().Add(-90 * time.Minute)
	if err := db.Table("scheduled_job_deliveries").Insert(ctx, db.Values{
		"uuid":          "goldenlostbackup0000001",
		"schedule_key":  "scheduled-backup:9",
		"scheduled_for": stale,
		"job_type":      scheduledjobs.JobTypeDatabaseBackup,
		"resource_id":   9,
		"status":        string(models.ScheduledJobDeliveryEnqueued),
		"enqueued_at":   stale,
		"created_at":    stale,
		"updated_at":    stale,
	}); err != nil {
		t.Fatalf("insert the occurrence: %v", err)
	}

	if err := service.RecoverStaleEnqueued(ctx, []string{scheduledjobs.JobTypeDatabaseBackup}); err != nil {
		t.Fatalf("RecoverStaleEnqueued: %v", err)
	}
	occurrence, err := model.Query[models.ScheduledJobDelivery]().WhereEq("uuid", "goldenlostbackup0000001").First(ctx)
	if err != nil {
		t.Fatalf("read the occurrence: %v", err)
	}
	if occurrence.Status != models.ScheduledJobDeliveryEnqueued {
		t.Fatalf("status = %q, want enqueued again", occurrence.Status)
	}
	if published != 1 {
		t.Fatalf("published %d times, want 1", published)
	}
}

func j02DeliveryDatabase(t *testing.T) context.Context {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the J-02 delivery tests")
	}
	dsn := j02PrepareDeliveryDatabase(t, baseURL)

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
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
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"WORKFLOW_STORE":       "memory",
	}))

	return client.Context()
}

var j02DeliveryTables = []string{"scheduled_job_states", "scheduled_job_deliveries"}

func j02PrepareDeliveryDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	name := dbname.Name("coolify_j02_delivery")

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

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	ctx := target.Context(context.Background())
	for _, table := range j02DeliveryTables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range j02DeliveryTables {
		ddl, err := j02DeliveryCreateTableSQL(string(dump), table)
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

var j02DeliveryClosingParen = regexp.MustCompile(`(?m)^\)`)

func j02DeliveryCreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	closing := j02DeliveryClosingParen.FindStringIndex(rest)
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
