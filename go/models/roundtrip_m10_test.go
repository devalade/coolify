package models_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestBackupModelsRoundTripWithPHP is the gate for M-10. It inserts the rows
// the PHP models write for backup storages, database and volume backup
// schedules, their executions and S3 replicas, reads them through the Go
// models, compares every cast, exercises the relationships, scopes and
// accessors, updates the rows, and asks the PHP models to read all of it back.
func TestBackupModelsRoundTripWithPHP(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the model round trip")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := phpAutoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	fixture := m10GenerateRows(t, php, autoload)
	dsn := m10PrepareDatabase(t, baseURL)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              fixture.AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	})).TravelTo(m10FrozenClock).Freeze()
	ctx := client.Context()

	m10InsertRows(t, ctx, fixture)
	m10AssertPlainRows(t, ctx, fixture)
	m10AssertRelationships(t, ctx)
	m10AssertScopes(t, ctx)
	m10AssertSelectedStorages(t, ctx)
	m10AssertStorageAccessors(t, ctx)
	m10AssertScheduleAccessors(t, ctx)
	m10AssertReplicaSummaries(t, ctx)
	m10AssertCreating(t, ctx)
	m10AssertDeleteStorage(t, ctx)
	expected := m10UpdateRows(t, ctx, fixture)

	m10VerifyWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

// m10FrozenClock is the time the Go creating hooks stamp.
var m10FrozenClock = time.Date(2026, time.March, 4, 5, 6, 7, 0, time.UTC)

type m10Fixture struct {
	AppKey string                 `json:"app_key"`
	Rows   map[string][]m10RawRow `json:"rows"`
}

type m10RawRow struct {
	ID    int64          `json:"id"`
	Raw   map[string]any `json:"raw"`
	Plain map[string]any `json:"plain,omitempty"`
}

// m10Tables are the tables the gate creates, parents first.
var m10Tables = []string{
	"teams",
	"private_keys",
	"s3_storages",
	"scheduled_database_backups",
	"scheduled_database_backup_s3_storage",
	"scheduled_database_backup_executions",
	"database_backup_s3_replicas",
	"scheduled_volume_backups",
	"scheduled_volume_backup_s3_storage",
	"scheduled_volume_backup_executions",
	"volume_backup_s3_replicas",
}

func m10GenerateRows(t *testing.T, php, autoload string) m10Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m10/generate_rows.php", autoload).Output()
	if err != nil {
		message := ""
		if exit, ok := err.(*exec.ExitError); ok {
			message = string(exit.Stderr)
		}
		t.Fatalf("generate rows with PHP: %v: %s", err, message)
	}

	var generated m10Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func m10PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	// The PHP app runs every connection in UTC, so a timestampTz column keeps
	// the wall clock that the PHP fixtures write.
	query := base.Query()
	query.Set("timezone", "UTC")
	base.RawQuery = query.Encode()

	name := dbname.Name("coolify_m10")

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
	for i := len(m10Tables) - 1; i >= 0; i-- {
		table := m10Tables[i]
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := createM03TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	// The generated rows hold explicit ids, so new rows start above them.
	for _, table := range m10Tables {
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create %s: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"')"); err != nil {
			t.Fatalf("set the %s default: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

func m10InsertRows(t *testing.T, ctx context.Context, fixture m10Fixture) {
	t.Helper()

	for _, table := range m10Tables {
		for _, spec := range fixture.Rows[table] {
			values := db.Values{}
			for column, value := range spec.Raw {
				values[column] = sqlValue(value)
			}
			if err := db.Table(table).Insert(ctx, values); err != nil {
				t.Fatalf("insert %s %d: %v", table, spec.ID, err)
			}
		}
	}
}

func m10AssertPlainRows(t *testing.T, ctx context.Context, fixture m10Fixture) {
	t.Helper()

	type target struct {
		load func(context.Context, int64) (any, error)
	}
	targets := map[string]target{
		"s3_storages": {
			load: func(ctx context.Context, id int64) (any, error) {
				value, err := model.Find[models.S3Storage](ctx, id)
				return &value, err
			},
		},
		"scheduled_database_backups": {
			load: func(ctx context.Context, id int64) (any, error) {
				value, err := model.Find[models.ScheduledDatabaseBackup](ctx, id)
				return &value, err
			},
		},
		"scheduled_database_backup_executions": {
			load: func(ctx context.Context, id int64) (any, error) {
				value, err := model.Find[models.ScheduledDatabaseBackupExecution](ctx, id)
				return &value, err
			},
		},
		"scheduled_volume_backups": {
			load: func(ctx context.Context, id int64) (any, error) {
				value, err := model.Find[models.ScheduledVolumeBackup](ctx, id)
				return &value, err
			},
		},
		"scheduled_volume_backup_executions": {
			load: func(ctx context.Context, id int64) (any, error) {
				value, err := model.Find[models.ScheduledVolumeBackupExecution](ctx, id)
				return &value, err
			},
		},
	}

	for table, rows := range fixture.Rows {
		spec, ok := targets[table]
		if !ok {
			continue
		}
		for _, fixtureRow := range rows {
			if fixtureRow.Plain == nil {
				continue
			}
			stored, err := spec.load(ctx, fixtureRow.ID)
			if err != nil {
				t.Fatalf("read %s %d: %v", table, fixtureRow.ID, err)
			}
			assertM03Plain(t, table, fixtureRow.Plain, stored)
		}
	}
}

func m10AssertRelationships(t *testing.T, ctx context.Context) {
	t.Helper()

	schedule, err := model.Query[models.ScheduledDatabaseBackup]().
		With("team", "s3", "s3_storages", "executions.s3_replicas.s3", "latest_log").
		Find(ctx, 200)
	if err != nil {
		t.Fatalf("load the database schedule: %v", err)
	}
	if schedule.Team == nil || schedule.Team.Name != "Analytical Engines Team" {
		t.Fatalf("the schedule team is %+v", schedule.Team)
	}
	if schedule.S3 == nil || schedule.S3.Name != "Backups bucket" {
		t.Fatalf("the primary storage is %+v", schedule.S3)
	}
	if len(schedule.S3Storages) != 3 || len(schedule.Executions) != 2 {
		t.Fatalf("the schedule holds %d storages and %d executions", len(schedule.S3Storages), len(schedule.Executions))
	}
	if schedule.Executions[0].ID != 301 || schedule.Executions[1].ID != 300 {
		t.Fatalf("the executions are %d and %d, want 301 and 300",
			schedule.Executions[0].ID, schedule.Executions[1].ID)
	}
	if schedule.LatestLog == nil || schedule.LatestLog.ID != 301 {
		t.Fatalf("the latest log is %+v", schedule.LatestLog)
	}
	if len(schedule.Executions[1].S3Replicas) != 2 || schedule.Executions[1].S3Replicas[0].S3 == nil {
		t.Fatalf("the first execution replicas are %+v", schedule.Executions[1].S3Replicas)
	}

	storage, err := model.Query[models.S3Storage]().
		With("team", "private_key", "scheduled_backups", "scheduled_volume_backups").
		Find(ctx, 100)
	if err != nil {
		t.Fatalf("load the storage: %v", err)
	}
	if storage.Team == nil || storage.Team.Name != "Analytical Engines Team" {
		t.Fatalf("the storage team is %+v", storage.Team)
	}
	if len(storage.ScheduledBackups) != 1 || len(storage.ScheduledVolumeBackups) != 1 {
		t.Fatalf("the storage is used by %d database and %d volume schedules",
			len(storage.ScheduledBackups), len(storage.ScheduledVolumeBackups))
	}

	sftp, err := model.Query[models.S3Storage]().With("private_key").Find(ctx, 101)
	if err != nil {
		t.Fatalf("load the SFTP storage: %v", err)
	}
	if sftp.PrivateKey == nil || sftp.PrivateKey.Name != "Backup key" {
		t.Fatalf("the SFTP private key is %+v", sftp.PrivateKey)
	}

	replica, err := model.Query[models.DatabaseBackupS3Replica]().With("execution", "s3").Find(ctx, 400)
	if err != nil {
		t.Fatalf("load the replica: %v", err)
	}
	if replica.Execution == nil || replica.Execution.ID != 300 || replica.S3 == nil || replica.S3.ID != 100 {
		t.Fatalf("the replica links %+v and %+v", replica.Execution, replica.S3)
	}

	volumeSchedule, err := model.Query[models.ScheduledVolumeBackup]().
		With("team", "s3", "s3_storages", "executions", "latest_execution").
		Find(ctx, 500)
	if err != nil {
		t.Fatalf("load the volume schedule: %v", err)
	}
	if len(volumeSchedule.S3Storages) != 2 || len(volumeSchedule.Executions) != 2 {
		t.Fatalf("the volume schedule holds %d storages and %d executions",
			len(volumeSchedule.S3Storages), len(volumeSchedule.Executions))
	}
	if volumeSchedule.LatestExecution == nil || volumeSchedule.LatestExecution.ID != 601 {
		t.Fatalf("the latest volume execution is %+v", volumeSchedule.LatestExecution)
	}

	volumeExecution, err := model.Query[models.ScheduledVolumeBackupExecution]().
		With("scheduled_volume_backup", "s3", "s3_replicas").
		Find(ctx, 600)
	if err != nil {
		t.Fatalf("load the volume execution: %v", err)
	}
	if volumeExecution.ScheduledVolumeBackup == nil || volumeExecution.S3 == nil || len(volumeExecution.S3Replicas) != 2 {
		t.Fatalf("the volume execution links %+v, %+v and %d replicas",
			volumeExecution.ScheduledVolumeBackup, volumeExecution.S3, len(volumeExecution.S3Replicas))
	}
}

func m10AssertScopes(t *testing.T, ctx context.Context) {
	t.Helper()

	schedules, err := model.Query[models.ScheduledDatabaseBackup]().
		Scope(models.ScheduledDatabaseBackupsOfTeam(9)).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the team schedules: %v", err)
	}
	if ids := m10ScheduleIDs(schedules); !m10EqualIDs(ids, []int64{200, 201, 203}) {
		t.Fatalf("the team schedules are %v", ids)
	}

	using, err := model.Query[models.ScheduledDatabaseBackup]().
		Scope(models.DatabaseBackupsUsingS3Storage(101)).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the schedules of a storage: %v", err)
	}
	if ids := m10ScheduleIDs(using); !m10EqualIDs(ids, []int64{200}) {
		t.Fatalf("the schedules of the SFTP storage are %v", ids)
	}

	withoutCopies, err := model.Query[models.ScheduledDatabaseBackupExecution]().
		Scope(models.DatabaseBackupExecutionsWithoutLiveS3Copies).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the executions without copies: %v", err)
	}
	withoutIDs := make([]int64, 0, len(withoutCopies))
	for _, execution := range withoutCopies {
		withoutIDs = append(withoutIDs, execution.ID)
	}
	if !m10EqualIDs(withoutIDs, []int64{301, 304}) {
		t.Fatalf("the executions without live copies are %v", withoutIDs)
	}

	volumeSchedules, err := model.Query[models.ScheduledVolumeBackup]().
		Scope(models.VolumeBackupsUsingS3Storage(100)).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the volume schedules of a storage: %v", err)
	}
	if len(volumeSchedules) != 1 || volumeSchedules[0].ID != 500 {
		t.Fatalf("the volume schedules of the storage are %+v", volumeSchedules)
	}

	withoutVolumeCopies, err := model.Query[models.ScheduledVolumeBackupExecution]().
		Scope(models.VolumeBackupExecutionsWithoutLiveS3Copies).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the volume executions without copies: %v", err)
	}
	if len(withoutVolumeCopies) != 0 {
		t.Fatalf("the volume executions without live copies are %+v", withoutVolumeCopies)
	}
}

func m10AssertSelectedStorages(t *testing.T, ctx context.Context) {
	t.Helper()

	schedule, err := model.Find[models.ScheduledDatabaseBackup](ctx, 201)
	if err != nil {
		t.Fatalf("read the Mongo schedule: %v", err)
	}
	selected, err := schedule.SelectedS3Storages(ctx)
	if err != nil {
		t.Fatalf("load the selected storages: %v", err)
	}
	if ids := m10StorageIDs(selected); len(ids) != 2 || ids[0] != 103 || ids[1] != 100 {
		t.Fatalf("the selected storages are %v, want the primary cold archive first", ids)
	}

	volumeSchedule, err := model.Find[models.ScheduledVolumeBackup](ctx, 500)
	if err != nil {
		t.Fatalf("read the volume schedule: %v", err)
	}
	volumeSelected, err := volumeSchedule.SelectedS3Storages(ctx)
	if err != nil {
		t.Fatalf("load the selected volume storages: %v", err)
	}
	if ids := m10StorageIDs(volumeSelected); len(ids) != 2 || ids[0] != 100 || ids[1] != 101 {
		t.Fatalf("the selected volume storages are %v", ids)
	}

	storage, err := model.Find[models.S3Storage](ctx, 102)
	if err != nil {
		t.Fatalf("read the foreign storage: %v", err)
	}
	fallbackSchedule := models.ScheduledDatabaseBackup{S3: &storage, S3StorageID: &storage.ID}
	fallback, err := fallbackSchedule.SelectedS3Storages(ctx)
	if err != nil {
		t.Fatalf("load the fallback storage: %v", err)
	}
	if ids := m10StorageIDs(fallback); len(ids) != 1 || ids[0] != 102 {
		t.Fatalf("the fallback storage is %v", ids)
	}
}

func m10AssertStorageAccessors(t *testing.T, ctx context.Context) {
	t.Helper()

	storage, err := model.Find[models.S3Storage](ctx, 100)
	if err != nil {
		t.Fatalf("read the storage: %v", err)
	}
	if !storage.IsS3() || storage.StorageType() != models.BackupStorageS3 || !storage.Usable() {
		t.Fatalf("the S3 storage flags are %+v", storage)
	}
	if got, want := storage.AwsURL(), "https://s3.example.com/coolify-backups"; got != want {
		t.Fatalf("the AWS URL is %q, want %q", got, want)
	}
	if !storage.UsesPathStyleEndpoint() {
		t.Fatal("a storage with path-style URLs reports virtual-hosted style")
	}
	if !models.DetectPathStyleEndpoint(m10StringPointer("https://s3.example.com")) {
		t.Fatal("a plain endpoint does not use path-style URLs")
	}
	if models.DetectPathStyleEndpoint(m10StringPointer("https://bucket.aliyuncs.com")) {
		t.Fatal("Alibaba OSS uses path-style URLs")
	}
	if models.DetectPathStyleEndpoint(m10StringPointer("https://oss-cn-hangzhou.myqcloud.com")) {
		t.Fatal("Tencent COS uses path-style URLs")
	}

	cold, err := model.Find[models.S3Storage](ctx, 103)
	if err != nil {
		t.Fatalf("read the cold storage: %v", err)
	}
	if cold.UsesPathStyleEndpoint() || !cold.SkipTLSVerification || !cold.UnusableEmailSent {
		t.Fatalf("the cold storage flags are %+v", cold)
	}
	if port := cold.EndpointPort(); port != 9443 {
		t.Fatalf("the cold storage port is %d", port)
	}

	sftp, err := model.Find[models.S3Storage](ctx, 101)
	if err != nil {
		t.Fatalf("read the SFTP storage: %v", err)
	}
	if sftp.IsS3() || sftp.StorageType() != models.BackupStorageSftp {
		t.Fatalf("the SFTP storage type is %q", sftp.StorageType())
	}
	if port := sftp.EndpointPort(); port != 2222 {
		t.Fatalf("the SFTP port is %d", port)
	}
	basePath, err := sftp.BasePath()
	if err != nil || basePath != "/backups" {
		t.Fatalf("the SFTP base path is %q (%v)", basePath, err)
	}
	remotePath, err := sftp.RcloneRemotePath("/db/orders.sql.gz")
	if err != nil || remotePath != "storage:/backups/db/orders.sql.gz" {
		t.Fatalf("the rclone path is %q (%v)", remotePath, err)
	}
	key, err := sftp.SftpPrivateKey(ctx)
	if err != nil || key == nil || key.Name != "Backup key" {
		t.Fatalf("the SFTP private key is %+v (%v)", key, err)
	}

	foreignKey, err := model.Find[models.S3Storage](ctx, 104)
	if err != nil {
		t.Fatalf("read the wrong-key storage: %v", err)
	}
	if _, err := foreignKey.SftpPrivateKey(ctx); err == nil {
		t.Fatal("a private key of another team is accepted")
	}
	if key, err := storage.SftpPrivateKey(ctx); err != nil || key != nil {
		t.Fatalf("an S3 storage returned the private key %+v (%v)", key, err)
	}

	if got, want := models.ServerEndpoint(models.BackupStorageSftp, "2001:db8::1", "2222", "/back ups"), "sftp://[2001:db8::1]:2222/back%20ups"; got != want {
		t.Fatalf("the server endpoint is %q, want %q", got, want)
	}
	if got, want := models.ServerEndpoint(models.BackupStorageFtps, "ftp.example.com", "", ""), "ftps://ftp.example.com"; got != want {
		t.Fatalf("the FTPS endpoint is %q, want %q", got, want)
	}
	parts := models.SplitServerEndpoint(m10StringPointer("sftp://backup.example.com:2222/backups/db"))
	if parts["host"] != "backup.example.com" || parts["port"] != "2222" || parts["path"] != "backups/db" {
		t.Fatalf("the split endpoint is %v", parts)
	}
	if parts := models.SplitServerEndpoint(nil); parts["host"] != "" || parts["port"] != "" || parts["path"] != "" {
		t.Fatalf("an empty endpoint splits into %v", parts)
	}

	if got, want := models.MinioClientPartSizeOption(1024*1024), "-e MC_UPLOAD_MULTIPART_SIZE=16777216"; got != want {
		t.Fatalf("the part size of a small file is %q, want %q", got, want)
	}
	if got, want := models.MinioClientPartSizeOption(20*1024*1024*1024), "-e MC_UPLOAD_MULTIPART_SIZE=22020096"; got != want {
		t.Fatalf("the part size of a large file is %q, want %q", got, want)
	}

	obscured := models.RcloneObscure("s3-secret-value")
	if strings.ContainsAny(obscured, "+/=") {
		t.Fatalf("the obscured password is not URL-safe base64: %q", obscured)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(obscured)
	if err != nil || len(decoded) <= aes.BlockSize {
		t.Fatalf("the obscured password does not decode: %q (%v)", obscured, err)
	}
	rcloneKey, err := hex.DecodeString("9c935b48730a554d6bfd7c63c886a92bd390198eb8128afbf4de162b8b95f638")
	if err != nil {
		t.Fatalf("decode the rclone key: %v", err)
	}
	block, err := aes.NewCipher(rcloneKey)
	if err != nil {
		t.Fatalf("build the rclone cipher: %v", err)
	}
	plain := make([]byte, len(decoded)-aes.BlockSize)
	cipher.NewCTR(block, decoded[:aes.BlockSize]).XORKeyStream(plain, decoded[aes.BlockSize:])
	if string(plain) != "s3-secret-value" {
		t.Fatalf("the obscured password decrypts to %q", plain)
	}
}

func m10AssertScheduleAccessors(t *testing.T, ctx context.Context) {
	t.Helper()

	schedule, err := model.Find[models.ScheduledDatabaseBackup](ctx, 200)
	if err != nil {
		t.Fatalf("read the schedule: %v", err)
	}
	names, err := schedule.ActiveDatabaseNames(ctx, &models.StandalonePostgresql{ID: 101})
	if err != nil {
		t.Fatalf("the schedule database names: %v", err)
	}
	if !m10EqualStrings(names, []string{"orders", "analytics"}) {
		t.Fatalf("the database names are %v", names)
	}

	if names, err := schedule.ActiveDatabaseNames(ctx, &models.StandalonePostgresql{ID: 0}); err != nil ||
		!m10EqualStrings(names, []string{"coolify"}) {
		t.Fatalf("the instance database names are %v (%v)", names, err)
	}

	mongo, err := model.Find[models.ScheduledDatabaseBackup](ctx, 201)
	if err != nil {
		t.Fatalf("read the Mongo schedule: %v", err)
	}
	if names, err := mongo.ActiveDatabaseNames(ctx, &models.StandaloneMongodb{ID: 104}); err != nil ||
		!m10EqualStrings(names, []string{"orders", "metrics"}) {
		t.Fatalf("the Mongo database names are %v (%v)", names, err)
	}

	other, err := model.Find[models.ScheduledDatabaseBackup](ctx, 202)
	if err != nil {
		t.Fatalf("read the foreign schedule: %v", err)
	}
	if names, err := other.ActiveDatabaseNames(ctx, &models.StandaloneMysql{ID: 102}); err != nil ||
		!m10EqualStrings(names, []string{"all"}) {
		t.Fatalf("the dump-all database names are %v (%v)", names, err)
	}

	fallback, err := model.Find[models.ScheduledDatabaseBackup](ctx, 203)
	if err != nil {
		t.Fatalf("read the fallback schedule: %v", err)
	}
	if names, err := fallback.ActiveDatabaseNames(ctx, &models.StandaloneMysql{ID: 105}); err != nil ||
		!m10EqualStrings(names, []string{"reports"}) {
		t.Fatalf("the fallback database names are %v (%v)", names, err)
	}

	names, err = schedule.ActiveDatabaseNames(ctx, m10SQLiteTarget{names: m10StringPointer("main,logs")})
	if err != nil || !m10EqualStrings(names, []string{"orders", "analytics"}) {
		t.Fatalf("the SQLite database names replaced the configured ones: %v (%v)", names, err)
	}
	sqliteSchedule := models.ScheduledDatabaseBackup{}
	names, err = sqliteSchedule.ActiveDatabaseNames(ctx, m10SQLiteTarget{names: m10StringPointer("main,logs")})
	if err != nil || !m10EqualStrings(names, []string{"main", "logs"}) {
		t.Fatalf("the SQLite database names are %v (%v)", names, err)
	}

	count, executions, err := schedule.ExecutionsPaginated(ctx, 0, 10)
	if err != nil {
		t.Fatalf("paginate the executions: %v", err)
	}
	if count != 2 || len(executions) != 2 || executions[0].ID != 301 {
		t.Fatalf("the executions page is %d of %d, starting %+v", len(executions), count, executions)
	}
	if count, section, err := schedule.ExecutionsPaginated(ctx, 1, 1); err != nil ||
		count != 2 || len(section) != 1 || section[0].ID != 300 {
		t.Fatalf("the second executions page is %+v (%v, %d)", section, err, count)
	}

	volumeSchedule, err := model.Find[models.ScheduledVolumeBackup](ctx, 500)
	if err != nil {
		t.Fatalf("read the volume schedule: %v", err)
	}
	if volumeSchedule.TargetType() != "Volume" {
		t.Fatalf("the volume target type is %q", volumeSchedule.TargetType())
	}
	directorySchedule, err := model.Find[models.ScheduledVolumeBackup](ctx, 501)
	if err != nil {
		t.Fatalf("read the directory schedule: %v", err)
	}
	if directorySchedule.TargetType() != "Directory" {
		t.Fatalf("the directory target type is %q", directorySchedule.TargetType())
	}
}

// m10SQLiteTarget stands in for StandaloneSqlite until M-08 lands.
type m10SQLiteTarget struct {
	names *string
}

func (m10SQLiteTarget) Type() string { return "standalone-sqlite" }

func (target m10SQLiteTarget) BackupSQLiteDatabases() *string { return target.names }

func m10AssertReplicaSummaries(t *testing.T, ctx context.Context) {
	t.Helper()

	success, err := model.Find[models.ScheduledDatabaseBackupExecution](ctx, 300)
	if err != nil {
		t.Fatalf("read the successful execution: %v", err)
	}
	if live, err := success.HasLiveS3Copies(ctx); err != nil || !live {
		t.Fatalf("the successful execution copies are live=%v (%v)", live, err)
	}
	if downloadable, err := success.IsDownloadable(ctx); err != nil || !downloadable {
		t.Fatalf("the successful execution is downloadable=%v (%v)", downloadable, err)
	}

	failed, err := model.Find[models.ScheduledDatabaseBackupExecution](ctx, 301)
	if err != nil {
		t.Fatalf("read the failed execution: %v", err)
	}
	if live, err := failed.HasLiveS3Copies(ctx); err != nil || live {
		t.Fatalf("the failed execution copies are live=%v (%v)", live, err)
	}

	volumeExecution, err := model.Find[models.ScheduledVolumeBackupExecution](ctx, 600)
	if err != nil {
		t.Fatalf("read the volume execution: %v", err)
	}
	if !volumeExecution.HasPendingRecovery() {
		t.Fatal("a volume execution with a pending recovery reports none")
	}
	if volumeExecution.RecoveryLastAttemptAt == nil ||
		!volumeExecution.RecoveryLastAttemptAt.Equal(time.Date(2026, time.February, 4, 5, 6, 7, 0, time.UTC)) {
		t.Fatalf("the recovery attempt time is %v", volumeExecution.RecoveryLastAttemptAt)
	}
	if live, err := volumeExecution.HasLiveS3Copies(ctx); err != nil || !live {
		t.Fatalf("the volume execution copies are live=%v (%v)", live, err)
	}
	if err := volumeExecution.RefreshS3Summary(ctx); err != nil {
		t.Fatalf("refresh the volume summary: %v", err)
	}
}

func m10AssertCreating(t *testing.T, ctx context.Context) {
	t.Helper()

	execution := models.ScheduledDatabaseBackupExecution{
		ScheduledDatabaseBackupID: 203,
		Status:                    "running",
	}
	if err := model.Create(ctx, &execution); err != nil {
		t.Fatalf("create the execution: %v", err)
	}
	if len(execution.UUID) != 24 {
		t.Fatalf("the generated execution uuid is %q", execution.UUID)
	}
	if execution.WorkerHost == nil || *execution.WorkerHost == "" {
		t.Fatal("the created execution records no worker host")
	}
	schedule, err := model.Find[models.ScheduledDatabaseBackup](ctx, 203)
	if err != nil {
		t.Fatalf("read the stamped schedule: %v", err)
	}
	if schedule.LastExecutionAt == nil || !schedule.LastExecutionAt.Equal(m10FrozenClock) {
		t.Fatalf("the schedule last execution is %v, want %v", schedule.LastExecutionAt, m10FrozenClock)
	}

	storage := models.S3Storage{
		Name:     "New storage",
		TeamID:   9,
		Endpoint: m10StringPointer("  https://new.example.com  "),
		Bucket:   m10StringPointer(" new-bucket "),
		Region:   "  us-east-2 ",
		Key:      crypt.Encrypted[string]{Value: " new-key "},
		Secret:   crypt.Encrypted[string]{Value: " new-secret "},
	}
	if err := model.Create(ctx, &storage); err != nil {
		t.Fatalf("create the storage: %v", err)
	}
	if len(storage.UUID) != 24 || storage.Type != models.BackupStorageS3 {
		t.Fatalf("the created storage is %+v", storage)
	}
	if storage.Endpoint == nil || *storage.Endpoint != "https://new.example.com" ||
		storage.Bucket == nil || *storage.Bucket != "new-bucket" ||
		storage.Region != "us-east-2" ||
		storage.Key.Value != "new-key" || storage.Secret.Value != "new-secret" {
		t.Fatalf("the created storage was not trimmed: %+v", storage)
	}

	volumeExecution := models.ScheduledVolumeBackupExecution{
		ScheduledVolumeBackupID: 500,
		Status:                  "running",
	}
	if err := model.Create(ctx, &volumeExecution); err != nil {
		t.Fatalf("create the volume execution: %v", err)
	}
	if len(volumeExecution.UUID) != 24 || volumeExecution.WorkerHost == nil {
		t.Fatalf("the created volume execution is %+v", volumeExecution)
	}
}

func m10AssertDeleteStorage(t *testing.T, ctx context.Context) {
	t.Helper()

	storage := models.S3Storage{
		Name:   "Temporary storage",
		TeamID: 9,
		Key:    crypt.Encrypted[string]{Value: "temp-key"},
		Secret: crypt.Encrypted[string]{Value: "temp-secret"},
	}
	if err := model.Create(ctx, &storage); err != nil {
		t.Fatalf("create the temporary storage: %v", err)
	}

	schedule, err := model.Find[models.ScheduledDatabaseBackup](ctx, 202)
	if err != nil {
		t.Fatalf("read the foreign schedule: %v", err)
	}
	if err := schedule.SyncS3Storages(ctx, []int64{storage.ID}); err != nil {
		t.Fatalf("attach the temporary storage: %v", err)
	}
	if schedule.S3StorageID == nil || *schedule.S3StorageID != storage.ID {
		t.Fatalf("the schedule primary storage is %v", schedule.S3StorageID)
	}

	execution := models.ScheduledDatabaseBackupExecution{
		ScheduledDatabaseBackupID: 202,
		Status:                    "running",
	}
	if err := model.Create(ctx, &execution); err != nil {
		t.Fatalf("create the schedule execution: %v", err)
	}
	uploaded := true
	replica := models.DatabaseBackupS3Replica{
		ExecutionID: execution.ID,
		S3StorageID: &storage.ID,
		S3Uploaded:  &uploaded,
	}
	if err := model.Create(ctx, &replica); err != nil {
		t.Fatalf("create the replica: %v", err)
	}
	if err := execution.RefreshS3Summary(ctx); err != nil {
		t.Fatalf("refresh the execution summary: %v", err)
	}
	if execution.S3Uploaded == nil || !*execution.S3Uploaded || execution.S3StorageDeleted {
		t.Fatalf("the refreshed execution summary is %+v", execution)
	}

	if err := model.Delete(ctx, &storage); err != nil {
		t.Fatalf("delete the temporary storage: %v", err)
	}

	schedule, err = model.Find[models.ScheduledDatabaseBackup](ctx, 202)
	if err != nil {
		t.Fatalf("read the detached schedule: %v", err)
	}
	if schedule.S3StorageID != nil || schedule.SaveS3 {
		t.Fatalf("the detached schedule still saves to S3: %+v", schedule)
	}
	replica, err = model.Find[models.DatabaseBackupS3Replica](ctx, replica.ID)
	if err != nil {
		t.Fatalf("read the detached replica: %v", err)
	}
	if !replica.S3StorageDeleted {
		t.Fatal("the replica of a deleted storage is not marked deleted")
	}
	execution, err = model.Find[models.ScheduledDatabaseBackupExecution](ctx, execution.ID)
	if err != nil {
		t.Fatalf("read the refreshed execution: %v", err)
	}
	if execution.S3Uploaded == nil || !*execution.S3Uploaded || !execution.S3StorageDeleted {
		t.Fatalf("the execution summary after the storage deletion is %+v", execution)
	}
}

type m10Expectation struct {
	Table string         `json:"table"`
	ID    int64          `json:"id"`
	Plain map[string]any `json:"plain"`
}

func m10UpdateRows(t *testing.T, ctx context.Context, fixture m10Fixture) []m10Expectation {
	t.Helper()

	storage, err := model.Find[models.S3Storage](ctx, 100)
	if err != nil {
		t.Fatalf("read the storage: %v", err)
	}
	if err := model.Update(ctx, &storage, db.Values{
		"endpoint": "  https://s3.example.com  ",
		"bucket":   " coolify-backups-2 ",
		"region":   " us-west-2 ",
		"key":      " AKIAEXAMPLE456 ",
		"secret":   " another-secret ",
	}); err != nil {
		t.Fatalf("update the storage: %v", err)
	}
	if storage.Endpoint == nil || *storage.Endpoint != "https://s3.example.com" {
		t.Fatalf("the storage endpoint is %v", storage.Endpoint)
	}
	if storage.Bucket == nil || *storage.Bucket != "coolify-backups-2" ||
		storage.Region != "us-west-2" ||
		storage.Key.Value != "AKIAEXAMPLE456" || storage.Secret.Value != "another-secret" {
		t.Fatalf("the updated storage is %+v", storage)
	}

	sftp, err := model.Find[models.S3Storage](ctx, 101)
	if err != nil {
		t.Fatalf("read the SFTP storage: %v", err)
	}
	if err := model.Update(ctx, &sftp, db.Values{
		"endpoint": "sftp://new-host.example.com:2222/backups",
	}); err != nil {
		t.Fatalf("move the SFTP storage: %v", err)
	}
	if sftp.Endpoint == nil || *sftp.Endpoint != "sftp://new-host.example.com:2222/backups" ||
		sftp.SftpHostKey != nil || sftp.IsUsable {
		t.Fatalf("the moved SFTP storage is %+v", sftp)
	}

	schedule, err := model.Find[models.ScheduledDatabaseBackup](ctx, 200)
	if err != nil {
		t.Fatalf("read the schedule: %v", err)
	}
	if err := model.Update(ctx, &schedule, db.Values{
		"enabled":             false,
		"timeout":             7200,
		"databases_to_backup": "orders,analytics,reports",
		"dump_all":            true,
	}); err != nil {
		t.Fatalf("update the schedule: %v", err)
	}

	execution, err := model.Find[models.ScheduledDatabaseBackupExecution](ctx, 300)
	if err != nil {
		t.Fatalf("read the execution: %v", err)
	}
	removed := 0
	if err := execution.DeleteS3Copies(ctx, func(storage *models.S3Storage, file string) error {
		removed++
		if storage.ID != 100 || file != "/backups/postgres/orders-2026-02-03.sql.gz" {
			t.Fatalf("delete called with %d and %q", storage.ID, file)
		}
		return nil
	}); err != nil {
		t.Fatalf("delete the S3 copies: %v", err)
	}
	if removed != 1 {
		t.Fatalf("%d copies were deleted, want 1", removed)
	}
	if execution.S3Uploaded == nil || !*execution.S3Uploaded || !execution.S3StorageDeleted {
		t.Fatalf("the deleted execution summary is %+v", execution)
	}

	volumeSchedule, err := model.Find[models.ScheduledVolumeBackup](ctx, 500)
	if err != nil {
		t.Fatalf("read the volume schedule: %v", err)
	}
	if err := model.Update(ctx, &volumeSchedule, db.Values{
		"retention_amount_locally": 9,
		"retention_days_s3":        30,
		"retention_max_storage_s3": 8.5,
	}); err != nil {
		t.Fatalf("update the volume schedule: %v", err)
	}

	expectations := []m10Expectation{
		m10ExpectationFor(t, fixture, "s3_storages", 100),
		m10ExpectationFor(t, fixture, "s3_storages", 101),
		m10ExpectationFor(t, fixture, "s3_storages", 103),
		m10ExpectationFor(t, fixture, "scheduled_database_backups", 200),
		m10ExpectationFor(t, fixture, "scheduled_database_backups", 201),
		m10ExpectationFor(t, fixture, "scheduled_database_backup_executions", 300),
		m10ExpectationFor(t, fixture, "scheduled_database_backup_executions", 301),
		m10ExpectationFor(t, fixture, "database_backup_s3_replicas", 400),
		m10ExpectationFor(t, fixture, "scheduled_volume_backups", 500),
		m10ExpectationFor(t, fixture, "scheduled_volume_backups", 501),
		m10ExpectationFor(t, fixture, "scheduled_volume_backup_executions", 600),
		m10ExpectationFor(t, fixture, "scheduled_volume_backup_executions", 601),
	}

	m10SetPlain(t, expectations, "s3_storages", 100, map[string]any{
		"endpoint": "https://s3.example.com",
		"bucket":   "coolify-backups-2",
		"region":   "us-west-2",
		"key":      "AKIAEXAMPLE456",
		"secret":   "another-secret",
	})
	m10SetPlain(t, expectations, "s3_storages", 101, map[string]any{
		"endpoint":      "sftp://new-host.example.com:2222/backups",
		"sftp_host_key": nil,
		"is_usable":     false,
	})
	m10SetPlain(t, expectations, "scheduled_database_backups", 200, map[string]any{
		"enabled":             false,
		"timeout":             7200,
		"databases_to_backup": "orders,analytics,reports",
		"dump_all":            true,
	})
	m10SetPlain(t, expectations, "scheduled_database_backup_executions", 300, map[string]any{
		"s3_uploaded":        true,
		"s3_storage_deleted": true,
	})
	m10SetPlain(t, expectations, "database_backup_s3_replicas", 400, map[string]any{
		"s3_storage_deleted": true,
	})
	m10SetPlain(t, expectations, "scheduled_volume_backups", 500, map[string]any{
		"retention_amount_locally": 9,
		"retention_days_s3":        30,
		"retention_max_storage_s3": 8.5,
	})

	return expectations
}

func m10ExpectationFor(t *testing.T, fixture m10Fixture, table string, id int64) m10Expectation {
	t.Helper()

	for _, spec := range fixture.Rows[table] {
		if spec.ID == id && spec.Plain != nil {
			return m10Expectation{Table: table, ID: id, Plain: copyMap(spec.Plain)}
		}
	}
	t.Fatalf("the fixture has no plain row %s %d", table, id)

	return m10Expectation{}
}

func m10SetPlain(t *testing.T, expectations []m10Expectation, table string, id int64, values map[string]any) {
	t.Helper()

	for i := range expectations {
		if expectations[i].Table == table && expectations[i].ID == id {
			for column, value := range values {
				expectations[i].Plain[column] = value
			}
			return
		}
	}
	t.Fatalf("no expectation for %s %d", table, id)
}

func m10VerifyWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows []m10Expectation) {
	t.Helper()

	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the test database URL: %v", err)
	}
	password, _ := parsed.User.Password()
	port, _ := strconv.Atoi(parsed.Port())

	input, err := json.Marshal(map[string]any{
		"app_key": appKey,
		"database": map[string]any{
			"host":     parsed.Hostname(),
			"port":     port,
			"database": strings.TrimPrefix(parsed.Path, "/"),
			"username": parsed.User.Username(),
			"password": password,
		},
		"rows": rows,
	})
	if err != nil {
		t.Fatalf("encode the PHP verification input: %v", err)
	}

	command := exec.Command(php, "testdata/m10/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func m10ScheduleIDs(schedules []models.ScheduledDatabaseBackup) []int64 {
	ids := make([]int64, 0, len(schedules))
	for _, schedule := range schedules {
		ids = append(ids, schedule.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	return ids
}

func m10StorageIDs(storages []models.S3Storage) []int64 {
	ids := make([]int64, 0, len(storages))
	for _, storage := range storages {
		ids = append(ids, storage.ID)
	}

	return ids
}

func m10EqualIDs(got, want []int64) bool {
	sort.Slice(got, func(i, j int) bool { return got[i] < got[j] })
	sort.Slice(want, func(i, j int) bool { return want[i] < want[j] })
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}

	return true
}

func m10EqualStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}

	return true
}

func m10StringPointer(value string) *string {
	return &value
}
