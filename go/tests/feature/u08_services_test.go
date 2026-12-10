package feature_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"golang.org/x/crypto/bcrypt"

	"app/bootstrap"
	"app/jobs"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-08 gate for the Go side: the service configuration,
// the settings of each container, the domains, the compose editor, the volume
// list, the backups, and the one-click service of the new-resource wizard.
// They check the behavior that the service screens show in the browser.

const u08Password = "Password1!"

var u08Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
	"project_settings",
	"environments",
	"applications",
	"application_settings",
	"application_deployment_queues",
	"services",
	"service_applications",
	"service_databases",
	"environment_variables",
	"local_persistent_volumes",
	"local_file_volumes",
	"scheduled_volume_backups",
	"scheduled_volume_backup_executions",
	"scheduled_database_backups",
	"scheduled_database_backup_executions",
	"s3_storages",
	"standalone_dockers",
	"swarm_dockers",
	"servers",
	"server_settings",
	"shared_environment_variables",
	"user_changelog_reads",
	"email_notification_settings",
	"discord_notification_settings",
	"slack_notification_settings",
	"telegram_notification_settings",
	"pushover_notification_settings",
	"webhook_notification_settings",
	"audit_events",
	"activity_log",
}

const u08Compose = `services:
  web:
    image: nginx:alpine
    environment:
      - SERVICE_FQDN_WEB
  db:
    image: postgres:16-alpine
`

func TestU08TheServiceConfigurationListsItsContainers(t *testing.T) {
	client, user := u08Client(t)

	client.ActingAs(user).
		Get("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001").
		AssertOK().
		AssertInertia("Service/Configuration").
		AssertProp("service.name", "u08-stack").
		AssertProp("service.canUpdate", true).
		AssertProp("service.canDeploy", true).
		AssertProp("service.statusType", "success").
		AssertProp("parts.0.name", "web").
		AssertProp("parts.0.kind", "application").
		AssertProp("parts.0.displayName", "Web Frontend").
		AssertProp("parts.0.statusLabel", "Running (healthy)").
		AssertProp("parts.1.name", "db").
		AssertProp("parts.1.kind", "database")
}

func TestU08TheServiceDetailsAreSaved(t *testing.T) {
	client, user := u08Client(t)

	client.ActingAs(user).
		From("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001").
		Post("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001", url.Values{
			"name":                      {"u08-renamed"},
			"description":               {"Renamed in the UI"},
			"connect_to_docker_network": {"true"},
		}).
		AssertRedirect("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001")

	client.AssertDatabaseHas("services", db.Values{
		"uuid":                      "u08-service-0001",
		"name":                      "u08-renamed",
		"description":               "Renamed in the UI",
		"connect_to_docker_network": true,
	})
}

func TestU08TheComposeFileIsSavedAndParsed(t *testing.T) {
	client, user := u08Client(t)

	compose := `services:
  web:
    image: nginx:alpine
  worker:
    image: busybox:1.36
`
	client.ActingAs(user).
		From("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/compose").
		Post("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/compose", url.Values{
			"docker_compose_raw": {compose},
		}).
		AssertRedirect("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/compose")

	worker, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", 1).
		WhereEq("name", "worker").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the worker that the parse created: %v", err)
	}
	if worker.Image == nil || *worker.Image != "busybox:1.36" {
		t.Fatalf("worker image = %v, want busybox:1.36", worker.Image)
	}
	service, err := model.Find[models.Service](client.Context(), 1)
	if err != nil {
		t.Fatalf("load the service: %v", err)
	}
	if !strings.Contains(service.DockerComposeRaw, "worker") {
		t.Fatalf("the saved compose has no worker: %q", service.DockerComposeRaw)
	}
}

func TestU08AContainerSettingIsSaved(t *testing.T) {
	client, user := u08Client(t)

	client.ActingAs(user).
		From("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/u08-web-0001").
		Post("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/u08-web-0001", url.Values{
			"human_name":             {"Front end"},
			"description":            {"The public site"},
			"image":                  {"nginx:alpine"},
			"exclude_from_status":    {"false"},
			"is_gzip_enabled":        {"false"},
			"is_stripprefix_enabled": {"true"},
			"is_log_drain_enabled":   {"false"},
			"max_restart_count":      {"5"},
		}).
		AssertRedirect("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/u08-web-0001")

	application, err := model.Find[models.ServiceApplication](client.Context(), 1)
	if err != nil {
		t.Fatalf("load the service application: %v", err)
	}
	if application.HumanName == nil || *application.HumanName != "Front end" {
		t.Fatalf("human name = %v, want Front end", application.HumanName)
	}
	if application.IsGzipEnabled {
		t.Fatal("gzip stayed enabled")
	}
	if application.MaxRestartCount != 5 {
		t.Fatalf("max restart count = %d, want 5", application.MaxRestartCount)
	}

	client.ActingAs(user).
		From("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/u08-db-0001").
		Post("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/u08-db-0001", url.Values{
			"human_name":           {"Main database"},
			"description":          {""},
			"image":                {"postgres:16-alpine"},
			"exclude_from_status":  {"false"},
			"is_log_drain_enabled": {"false"},
			"public_port":          {"5433"},
			"is_public":            {"true"},
		}).
		AssertRedirect("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/u08-db-0001")

	database, err := model.Find[models.ServiceDatabase](client.Context(), 1)
	if err != nil {
		t.Fatalf("load the service database: %v", err)
	}
	if !database.IsPublic || database.PublicPort == nil || *database.PublicPort != 5433 {
		t.Fatalf("public access = %v port = %v, want public on 5433", database.IsPublic, database.PublicPort)
	}
}

func TestU08ADomainIsAddedAndRemoved(t *testing.T) {
	client, user := u08Client(t)
	base := "/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001/domains"

	client.ActingAs(user).
		From(base).
		Post(base, url.Values{
			"application": {"u08-web-0001"},
			"domain":      {"https://new.example.com"},
		}).
		AssertRedirect(base)

	application, err := model.Find[models.ServiceApplication](client.Context(), 1)
	if err != nil {
		t.Fatalf("load the service application: %v", err)
	}
	if application.FQDN == nil || !strings.Contains(*application.FQDN, "new.example.com") {
		t.Fatalf("fqdn = %v, want the added domain", application.FQDN)
	}
	variable, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", int64(1)).
		WhereEq("key", "SERVICE_FQDN_WEB").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the generated host variable: %v", err)
	}
	if variable.PlainValue() != "old.example.com" {
		t.Fatalf("SERVICE_FQDN_WEB = %q, want the first domain old.example.com", variable.PlainValue())
	}

	client.ActingAs(user).
		Get(base).
		AssertOK().
		AssertInertia("Service/Domains").
		AssertProp("rows.0.host", "old.example.com").
		AssertProp("rows.1.host", "new.example.com")

	client.ActingAs(user).
		From(base).
		Post(base+"/remove", url.Values{
			"application": {"u08-web-0001"},
			"domain":      {"https://new.example.com"},
		}).
		AssertRedirect(base)

	application, err = model.Find[models.ServiceApplication](client.Context(), 1)
	if err != nil {
		t.Fatalf("load the service application: %v", err)
	}
	if application.FQDN == nil || strings.Contains(*application.FQDN, "new.example.com") {
		t.Fatalf("fqdn = %v, want the removed domain", application.FQDN)
	}
}

func TestU08TheStorageAndBackupScreensListTheSchedule(t *testing.T) {
	client, user := u08Client(t)
	base := "/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001"

	client.ActingAs(user).
		Get(base+"/storages").
		AssertOK().
		AssertInertia("Service/Storages").
		AssertProp("groups.0.volumes.0.name", "u08-service-0001_web-data").
		AssertProp("groups.0.volumes.0.mountPath", "/data")

	client.ActingAs(user).
		Get(base+"/backups").
		AssertOK().
		AssertInertia("Service/Backups").
		AssertProp("volumeBackups.0.target", "web-data").
		AssertProp("volumeBackups.0.frequency", "daily").
		AssertProp("scheduleCount", 2).
		AssertProp("databaseBackups.0.database", "Database")
}

func TestU08LifecycleAndBackupActionsQueueTheirJobs(t *testing.T) {
	client, user := u08Client(t)
	queued := queuetest.New(client)
	base := "/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001"

	client.ActingAs(user).From(base).Post(base+"/restart", url.Values{"pull_latest": {"true"}}).AssertRedirect(base)
	queued.AssertPushed(func(job queuetest.Job[jobs.A12bServiceLifecycle]) bool {
		return job.Job.ServiceID == 1 && job.Job.Action == "restart" && job.Job.PullLatest
	})

	client.ActingAs(user).From(base+"/backups").Post(base+"/backups/run", url.Values{"backup": {"u08-backup-0001"}}).AssertRedirect(base + "/backups")
	queued.AssertPushed(func(job queuetest.Job[jobs.VolumeBackup]) bool {
		return job.Job.BackupID == 1
	})

	client.ActingAs(user).From(base+"/backups").Post(base+"/backups/database-run", url.Values{"backup": {"u08-db-backup-0001"}}).AssertRedirect(base + "/backups")
	queued.AssertPushed(func(job queuetest.Job[jobs.DatabaseBackup]) bool {
		return job.Job.BackupID == 1
	})
}

func TestU08TheWizardCreatesAOneClickService(t *testing.T) {
	client, user := u08Client(t)

	client.ActingAs(user).
		Get("/project/u08-project-0001/environment/u08-environment-0001/new").
		AssertOK().
		AssertInertia("Project/New").
		AssertProp("services.0.id", "docker-compose-empty")

	client.ActingAs(user).
		Post("/project/u08-project-0001/environment/u08-environment-0001/new/store", url.Values{
			"type":        {"one-click-service-uptime-kuma"},
			"server_id":   {"1"},
			"destination": {"u08-destination-0001"},
		}).
		AssertRedirectContains("/service/")

	service, err := model.Query[models.Service]().
		WhereEq("service_type", "uptime-kuma").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the service that the wizard created: %v", err)
	}
	if service.EnvironmentID != 1 || service.ServerID == nil || *service.ServerID != 1 {
		t.Fatalf("created service = %+v, want the wizard server and environment", service)
	}
	parts, err := model.Query[models.ServiceApplication]().WhereEq("service_id", service.ID).Count(client.Context())
	if err != nil {
		t.Fatalf("count the parts of the created service: %v", err)
	}
	if parts == 0 {
		t.Fatal("the created service has no parsed application")
	}
}

func TestU08AServiceOfAnotherTeamIsNotFound(t *testing.T) {
	client, _ := u08Client(t)

	client.ActingAs(u08OtherUser(t, client)).
		Get("/project/u08-project-0001/environment/u08-environment-0001/service/u08-service-0001").
		AssertNotFound()
}

func TestU08TheWizardCreatesAnEmptyComposeStack(t *testing.T) {
	client, user := u08Client(t)

	client.ActingAs(user).
		Post("/project/u08-project-0001/environment/u08-environment-0001/new/store", url.Values{
			"type":               {"docker-compose-empty"},
			"server_id":          {"1"},
			"destination":        {"u08-destination-0001"},
			"name":               {"u08-compose-stack"},
			"docker_compose_raw": {"services:\n  app:\n    image: nginx:alpine\n"},
		}).
		AssertRedirectContains("/service/")

	client.AssertDatabaseHas("services", db.Values{"name": "u08-compose-stack", "environment_id": int64(1)})
}

func u08OtherUser(t *testing.T, client *laraveltest.Client) *models.User {
	t.Helper()

	user, err := model.Query[models.User]().WhereEq("email", "other@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the other owner: %v", err)
	}

	return &user
}

func u08Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u08Database(t),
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
	u08Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

func u08Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the service screen tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u08")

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
	for _, table := range u08Tables {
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

func u08Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u08Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)

	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	for _, team := range []db.Values{
		{"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now},
		{"id": 1, "name": "Other Team", "personal_team": false, "created_at": now, "updated_at": now},
	} {
		if err := db.Table("teams").Insert(ctx, team); err != nil {
			t.Fatalf("seed team %v: %v", team["id"], err)
		}
	}
	for _, user := range []db.Values{
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "password": hashed, "current_team_id": 0},
		{"id": 2, "name": "Other Owner", "email": "other@example.com", "password": hashed, "current_team_id": 1},
	} {
		user["email_verified_at"] = now
		user["created_at"] = now
		user["updated_at"] = now
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("seed user %v: %v", user["id"], err)
		}
	}
	for _, membership := range []db.Values{
		{"team_id": 0, "user_id": 1, "role": "owner", "created_at": now, "updated_at": now},
		{"team_id": 1, "user_id": 2, "role": "owner", "created_at": now, "updated_at": now},
	} {
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-project-0001", "name": "U08 Project", "team_id": 0,
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("project_settings").Insert(ctx, db.Values{"id": 1, "project_id": 1}); err != nil {
		t.Fatalf("seed the project settings: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-environment-0001", "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-server-0001", "name": "u08-server", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true, "server_role": "both",
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}

	if err := db.Table("services").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-service-0001", "name": "u08-stack", "environment_id": 1,
		"server_id": 1, "destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"docker_compose_raw": u08Compose,
	}); err != nil {
		t.Fatalf("seed the service: %v", err)
	}
	if err := db.Table("service_applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-web-0001", "name": "web", "human_name": "Web Frontend", "service_id": 1,
		"image": "nginx:alpine", "status": "running:healthy", "fqdn": "https://old.example.com",
		"is_gzip_enabled": true, "is_stripprefix_enabled": true,
	}); err != nil {
		t.Fatalf("seed the service application: %v", err)
	}
	if err := db.Table("service_databases").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-db-0001", "name": "db", "human_name": "Database", "service_id": 1,
		"image": "postgres:16-alpine", "status": "running:healthy",
	}); err != nil {
		t.Fatalf("seed the service database: %v", err)
	}
	if err := db.Table("local_persistent_volumes").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-volume-0001", "name": "u08-service-0001_web-data", "mount_path": "/data",
		"resource_type": models.ServiceApplicationMorphName, "resource_id": 1,
	}); err != nil {
		t.Fatalf("seed the service volume: %v", err)
	}
	if err := db.Table("local_file_volumes").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-file-0001", "fs_path": "/data/coolify/services/u08-service-0001/config", "mount_path": "/config",
		"fs_path_hash":  "u08-path-hash",
		"resource_type": models.ServiceApplicationMorphName, "resource_id": 1, "is_directory": true,
	}); err != nil {
		t.Fatalf("seed the service directory: %v", err)
	}
	if err := db.Table("scheduled_volume_backups").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-backup-0001", "backupable_type": models.LocalPersistentVolumeMorphName,
		"backupable_id": 1, "team_id": 0, "frequency": "daily", "enabled": true,
	}); err != nil {
		t.Fatalf("seed the volume backup: %v", err)
	}
	if err := db.Table("scheduled_volume_backup_executions").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-backup-run-0001", "scheduled_volume_backup_id": 1,
		"status": "success", "finished_at": now,
	}); err != nil {
		t.Fatalf("seed the volume backup execution: %v", err)
	}
	if err := db.Table("scheduled_database_backups").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-db-backup-0001", "database_type": models.ServiceDatabaseMorphName,
		"database_id": 1, "team_id": 0, "frequency": "daily", "enabled": true,
	}); err != nil {
		t.Fatalf("seed the database backup: %v", err)
	}
	if err := db.Table("scheduled_database_backup_executions").Insert(ctx, db.Values{
		"id": 1, "uuid": "u08-db-run-0001", "scheduled_database_backup_id": 1,
		"status": "success", "finished_at": now,
	}); err != nil {
		t.Fatalf("seed the database backup execution: %v", err)
	}

	u08ResetSequences(t, ctx)
}

// u08ResetSequences moves every identity past the explicit ids of the seed.
func u08ResetSequences(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, table := range u08Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}
