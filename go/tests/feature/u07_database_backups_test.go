package feature_test

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-07 gate on the Go side: the backups page of a
// standalone database, its schedule actions, and the restore form. The browser
// journey is e2e/ui/database-backups.spec.ts.

var u07Tables = []string{
	"scheduled_database_backups",
	"scheduled_database_backup_executions",
	"scheduled_database_backup_s3_storage",
	"database_backup_s3_replicas",
	"s3_storages",
}

func TestU07TheBackupsPageShowsTheSchedulesAndHistory(t *testing.T) {
	client, user := u07Client(t)

	client.ActingAs(user).
		Get("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups").
		AssertOK().
		AssertInertia("Project/Database/Backups").
		AssertProp("database.name", "App Database").
		AssertProp("stats.schedules", 1).
		AssertProp("stats.enabled", 1).
		AssertProp("schedules.0.frequency", "daily").
		AssertProp("schedules.0.executions", 1).
		AssertProp("executions.items.0.status", "success").
		AssertProp("executions.items.0.schedule", "daily").
		AssertProp("executions.items.0.s3Names.0", "Backups").
		AssertProp("executions.items.0.downloadable", true).
		AssertProp("import.supported", true).
		AssertProp("import.running", true).
		AssertProp("canManage", true)
}

func TestU07ThePageOpensTheScheduleEditor(t *testing.T) {
	client, user := u07Client(t)

	client.ActingAs(user).
		Get("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups?schedule=u07-schedule-0001").
		AssertOK().
		AssertInertia("Project/Database/Backups").
		AssertProp("selected.frequency", "daily").
		AssertProp("selected.timeout", 3600).
		AssertProp("storages.0.name", "Backups")
}

func TestU07ThePageCreatesASchedule(t *testing.T) {
	client, user := u07Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups", url.Values{
			"frequency": {"hourly"},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}
	stored, err := model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", models.StandalonePostgresqlMorphName).
		WhereEq("database_id", int64(1)).
		WhereEq("frequency", "hourly").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the new schedule: %v", err)
	}
	if !stored.Enabled || stored.Timeout != 3600 || stored.SaveS3 {
		t.Fatalf("schedule = enabled %v, timeout %d, save_s3 %v", stored.Enabled, stored.Timeout, stored.SaveS3)
	}
	if stored.DatabasesToBackup == nil || *stored.DatabasesToBackup != "appdb" {
		t.Fatalf("databases_to_backup = %v, want appdb", stored.DatabasesToBackup)
	}
}

func TestU07ThePageSavesTheScheduleSettings(t *testing.T) {
	client, user := u07Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups/update", url.Values{
			"backup":                           {"u07-schedule-0001"},
			"frequency":                        {"0 3 * * *"},
			"enabled":                          {"1"},
			"save_s3":                          {"1"},
			"s3_storage_ids_csv":               {"1"},
			"timeout":                          {"1800"},
			"missing_backup_notification_days": {"2"},
			"database_backup_retention_amount_locally":      {"5"},
			"database_backup_retention_days_locally":        {"7"},
			"database_backup_retention_max_storage_locally": {"10"},
			"database_backup_retention_amount_s3":           {"3"},
			"database_backup_retention_days_s3":             {"14"},
			"database_backup_retention_max_storage_s3":      {"20"},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}
	stored, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u07-schedule-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the saved schedule: %v", err)
	}
	if stored.Frequency != "0 3 * * *" || stored.Timeout != 1800 || stored.MissingBackupNotificationDays != 2 {
		t.Fatalf("schedule = %q/%d/%d, want the saved values", stored.Frequency, stored.Timeout, stored.MissingBackupNotificationDays)
	}
	if stored.DatabaseBackupRetentionAmountLocally != 5 || stored.DatabaseBackupRetentionDaysS3 != 14 {
		t.Fatalf("retention = %d/%d, want the saved values", stored.DatabaseBackupRetentionAmountLocally, stored.DatabaseBackupRetentionDaysS3)
	}
	if !stored.SaveS3 {
		t.Fatal("save_s3 is off, want on")
	}
	storages, err := stored.SelectedS3Storages(client.Context())
	if err != nil || len(storages) != 1 || storages[0].ID != 1 {
		t.Fatalf("storages = %v (%v), want storage 1", storages, err)
	}
}

func TestU07ThePageTogglesAndDeletesASchedule(t *testing.T) {
	client, user := u07Client(t)

	toggle := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups/toggle", url.Values{
			"backup": {"u07-schedule-0001"},
		})
	if toggle.Status != 302 {
		t.Fatalf("toggle status = %d: %s", toggle.Status, toggle.Body)
	}
	stored, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u07-schedule-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the toggled schedule: %v", err)
	}
	if stored.Enabled {
		t.Fatal("enabled = true, want false")
	}

	remove := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups/delete", url.Values{
			"backup":   {"u07-schedule-0001"},
			"password": {u06Password},
		})
	if remove.Status != 302 {
		t.Fatalf("delete status = %d: %s", remove.Status, remove.Body)
	}
	if _, err := model.Query[models.ScheduledDatabaseBackup]().WhereEq("uuid", "u07-schedule-0001").First(client.Context()); err == nil {
		t.Fatal("the schedule still exists after delete")
	}
}

func TestU07AnInvalidFrequencyKeepsTheSchedules(t *testing.T) {
	client, user := u07Client(t)

	client.ActingAs(user).
		From("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups").
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups", url.Values{
			"frequency": {"not a cron"},
		}).
		AssertRedirectBackWithErrors("frequency")

	count, err := model.Query[models.ScheduledDatabaseBackup]().Count(client.Context())
	if err != nil {
		t.Fatalf("count the schedules: %v", err)
	}
	if count != 1 {
		t.Fatalf("schedules = %d, want the seeded one", count)
	}
}

func TestU07TheImportFormReportsTheDatabaseState(t *testing.T) {
	client, user := u07Client(t)

	client.ActingAs(user).
		Get("/project/u06-project-0001/environment/u06-environment-0001/database/u06-sqlite-0001/backups").
		AssertOK().
		AssertInertia("Project/Database/Backups").
		AssertProp("import.supported", true).
		AssertProp("import.running", false).
		AssertProp("import.sqliteFiles.0", "app.sqlite")
}

func TestU07AMemberCannotChangeTheBackups(t *testing.T) {
	client, _ := u07Client(t)
	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}

	client.ActingAs(&member).
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups", url.Values{
			"frequency": {"hourly"},
		}).
		AssertForbidden()
}

func TestU07AnUnsafeImportPathIsRefused(t *testing.T) {
	client, user := u07Client(t)

	client.ActingAs(user).
		From("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups").
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups/import", url.Values{
			"source":   {"server"},
			"path":     {"/tmp/backup.sql; rm -rf /"},
			"password": {u06Password},
		}).
		AssertRedirectBackWithErrors("path")
}

func u07Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u07Database(t),
		"FEATURE_STORE":     "memory",
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SEARCH_ENGINE":     "database",
		"SELF_HOSTED":       "true",
		"SESSION_DRIVER":    "memory",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}))
	u06Seed(t, client.Context())
	u07Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u07Database creates the U-07 database from the PHP schema and clears it.
func u07Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the database tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u07")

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

	tables := append(append([]string{}, u06Tables...), u07Tables...)
	ctx := target.Context(context.Background())
	for _, table := range tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if err := u03AddPrimaryKey(t, ctx, table); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u07Seed writes one schedule, its execution, and one S3 storage.
func u07Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	storage := models.S3Storage{
		ID: 1, UUID: "u07-storage-0001", Name: "Backups", TeamID: 0, IsUsable: true,
		Bucket: u07PtrString("u07-bucket"), Region: "us-east-1",
	}
	if err := model.Create(ctx, &storage); err != nil {
		t.Fatalf("seed the S3 storage: %v", err)
	}
	schedule := models.ScheduledDatabaseBackup{
		ID: 1, UUID: "u07-schedule-0001", TeamID: 0,
		DatabaseType: models.StandalonePostgresqlMorphName, DatabaseID: 1,
		Frequency: "daily", Enabled: true, Timeout: 3600,
	}
	if err := model.Create(ctx, &schedule); err != nil {
		t.Fatalf("seed the schedule: %v", err)
	}
	execution := models.ScheduledDatabaseBackupExecution{
		ID: 1, UUID: "u07-execution-0001", Status: "success",
		ScheduledDatabaseBackupID: 1, DatabaseName: u07PtrString("appdb"),
		CreatedAt: &now, FinishedAt: &now,
	}
	if err := model.Create(ctx, &execution); err != nil {
		t.Fatalf("seed the execution: %v", err)
	}
	if err := db.Table("scheduled_database_backup_s3_storage").Insert(ctx, db.Values{
		"scheduled_database_backup_id": 1, "s3_storage_id": 1,
	}); err != nil {
		t.Fatalf("seed the storage link: %v", err)
	}
	uploaded := true
	replica := models.DatabaseBackupS3Replica{
		ID: 1, ExecutionID: 1, S3StorageID: u07Int64Pointer(1), S3Uploaded: &uploaded,
	}
	if err := model.Create(ctx, &replica); err != nil {
		t.Fatalf("seed the S3 replica: %v", err)
	}
	u07ResetSequences(t, ctx)
}

func u07ResetSequences(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, table := range u07Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}

func u07PtrString(value string) *string {
	return &value
}

func u07Int64Pointer(value int64) *int64 {
	return &value
}

func TestU07ThePageDeletesAnExecution(t *testing.T) {
	client, user := u07Client(t)

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups/executions/delete", url.Values{
			"execution": {"u07-execution-0001"},
			"password":  {u06Password},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}
	count, err := model.Query[models.ScheduledDatabaseBackupExecution]().Count(client.Context())
	if err != nil {
		t.Fatalf("count the executions: %v", err)
	}
	if count != 0 {
		t.Fatalf("executions = %d, want none", count)
	}
	replicas, err := model.Query[models.DatabaseBackupS3Replica]().Count(client.Context())
	if err != nil {
		t.Fatalf("count the S3 copies: %v", err)
	}
	if replicas != 0 {
		t.Fatalf("S3 copies = %d, want none", replicas)
	}
}

func TestU07ThePageCleansFailedExecutions(t *testing.T) {
	client, user := u07Client(t)

	execution, err := model.Query[models.ScheduledDatabaseBackupExecution]().WhereEq("uuid", "u07-execution-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the execution: %v", err)
	}
	if err := model.Update(client.Context(), &execution, db.Values{"status": "failed"}); err != nil {
		t.Fatalf("mark the execution failed: %v", err)
	}

	response := client.ActingAs(user).
		WithoutRedirects().
		Post("/project/u06-project-0001/environment/u06-environment-0001/database/u06-postgres-0001/backups/executions/cleanup", url.Values{
			"mode": {"failed"},
		})
	if response.Status != 302 {
		t.Fatalf("status = %d, want a redirect: %s", response.Status, response.Body)
	}
	count, err := model.Query[models.ScheduledDatabaseBackupExecution]().Count(client.Context())
	if err != nil {
		t.Fatalf("count the executions: %v", err)
	}
	if count != 0 {
		t.Fatalf("executions = %d, want none", count)
	}
}

func TestU07ADownloadOfAMissingBackupIs404(t *testing.T) {
	client, user := u07Client(t)

	client.ActingAs(user).Get("/download/backup/1").AssertNotFound()
}
