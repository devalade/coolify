package feature_test

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"golang.org/x/crypto/bcrypt"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-10 Go gate: the persistent storage screen of an
// application and a standalone database, and the maintenance screen of an
// application and a service.

const u10Password = "Password1!"

const u10Project = "u10-project-0001"
const u10Environment = "u10-environment-0001"
const u10Application = "u10-app-0001"
const u10Database = "u10-db-0001"
const u10Service = "u10-service-0001"

var u10Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
	"project_settings",
	"environments",
	"applications",
	"application_settings",
	"servers",
	"server_settings",
	"private_keys",
	"standalone_dockers",
	"swarm_dockers",
	"standalone_postgresqls",
	"services",
	"service_applications",
	"service_databases",
	"activity_log",
	"audit_events",
	"environment_variables",
	"local_persistent_volumes",
	"local_file_volumes",
	"scheduled_volume_backups",
	"additional_destinations",
}

func TestU10TheStorageScreenListsTheVolumesAndMounts(t *testing.T) {
	client, user := u10Client(t)

	client.ActingAs(user).
		Get("/project/"+u10Project+"/environment/"+u10Environment+"/application/"+u10Application+"/persistent-storage").
		AssertOK().
		AssertInertia("Project/Application/Storages").
		AssertProp("screen.application.uuid", u10Application).
		AssertProp("page.resource.name", "u10-app").
		AssertProp("page.resource.kind", "application").
		AssertProp("page.canUpdate", true).
		AssertProp("page.supportsPreviewSuffix", true).
		AssertProp("page.volumes.0.name", "u10-app-0001-data").
		AssertProp("page.volumes.0.mountPath", "/data").
		AssertProp("page.files.0.mountPath", "/config.yml").
		AssertProp("page.files.0.content", "name: example").
		AssertProp("page.directories.0.isDirectory", true)

	client.ActingAs(user).
		Get("/project/"+u10Project+"/environment/"+u10Environment+"/database/"+u10Database+"/persistent-storage").
		AssertOK().
		AssertInertia("Project/Database/Storages").
		AssertProp("page.resource.kind", "database").
		AssertProp("page.resource.typeLabel", "PostgreSQL").
		AssertProp("page.volumes.0.name", "u10-db-0001-data")
}

func TestU10TheVolumesAreAddedChangedAndDeleted(t *testing.T) {
	client, user := u10Client(t)
	storages := "/project/" + u10Project + "/environment/" + u10Environment + "/application/" + u10Application + "/persistent-storage"

	client.ActingAs(user).
		From(storages).
		Post(storages+"/volumes", url.Values{
			"name":       {"logs"},
			"mount_path": {"/app/logs"},
		}).
		AssertRedirect(storages)

	client.AssertDatabaseHas("local_persistent_volumes", db.Values{
		"name":       "u10-app-0001-logs",
		"mount_path": "/app/logs",
	})
	client.AssertDatabaseHas("audit_events", db.Values{"event": "ui.application.storage_created"})

	client.ActingAs(user).
		From(storages).
		Post(storages+"/volumes", url.Values{
			"name":       {"logs"},
			"mount_path": {"/app/logs-again"},
		}).
		AssertRedirectBackWithErrors("name")

	client.ActingAs(user).
		From(storages).
		Post(storages+"/volumes/u10-volume-0001", url.Values{
			"name":                      {"u10-app-0001-renamed"},
			"mount_path":                {"/renamed"},
			"is_preview_suffix_enabled": {"on"},
		}).
		AssertRedirect(storages)

	client.AssertDatabaseHas("local_persistent_volumes", db.Values{
		"uuid":                      "u10-volume-0001",
		"name":                      "u10-app-0001-renamed",
		"mount_path":                "/renamed",
		"is_preview_suffix_enabled": true,
	})

	newVolume, err := model.Query[models.LocalPersistentVolume]().WhereEq("name", "u10-app-0001-logs").First(client.Context())
	if err != nil {
		t.Fatalf("load the volume that the form created: %v", err)
	}
	client.ActingAs(user).
		From(storages).
		Post(storages+"/volumes/"+newVolume.UUID+"/delete", url.Values{}).
		AssertRedirect(storages)

	client.AssertDatabaseMissing("local_persistent_volumes", db.Values{"uuid": newVolume.UUID})

	client.AssertDatabaseHas("scheduled_volume_backups", db.Values{"backupable_id": 1})

	client.ActingAs(user).
		From(storages).
		Post(storages+"/volumes/u10-volume-0001/delete", url.Values{}).
		AssertRedirectBackWithErrors("storage")

	client.AssertDatabaseHas("local_persistent_volumes", db.Values{"uuid": "u10-volume-0001"})
}

func TestU10TheFileAndDirectoryMountsAreCreated(t *testing.T) {
	client, user := u10Client(t)
	storages := "/project/" + u10Project + "/environment/" + u10Environment + "/application/" + u10Application + "/persistent-storage"

	client.ActingAs(user).
		From(storages).
		Post(storages+"/files", url.Values{
			"mount_path": {"/app/new.conf"},
			"content":    {"key=value"},
		}).
		AssertRedirect(storages)

	created, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", 1).
		WhereEq("mount_path", "/app/new.conf").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the file mount that the form created: %v", err)
	}
	if created.Content == nil || created.Content.Value != "key=value" {
		t.Fatalf("the file content is %v, want the saved text", created.Content)
	}
	if created.FsPath != "/data/coolify/applications/u10-app-0001/app/new.conf" {
		t.Fatalf("the host path is %q", created.FsPath)
	}

	client.ActingAs(user).
		From(storages).
		Post(storages+"/directories", url.Values{
			"source":     {"/data/coolify/applications/u10-app-0001/plugins"},
			"mount_path": {"/app/plugins"},
		}).
		AssertRedirect(storages)

	client.AssertDatabaseHas("local_file_volumes", db.Values{
		"resource_type": models.ApplicationMorphName,
		"resource_id":   1,
		"fs_path":       "/data/coolify/applications/u10-app-0001/plugins",
		"mount_path":    "/app/plugins",
		"is_directory":  true,
	})

	client.ActingAs(user).
		From(storages).
		Post(storages+"/files/u10-file-0001", url.Values{
			"mount_path":       {"/config.yml"},
			"content":          {"name: changed"},
			"content_editable": {"1"},
		}).
		AssertRedirect(storages)

	updated, err := model.Query[models.LocalFileVolume]().WhereEq("uuid", "u10-file-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the file mount that the form changed: %v", err)
	}
	if updated.Content == nil || updated.Content.Value != "name: changed" {
		t.Fatalf("the changed file content is %v", updated.Content)
	}

	client.ActingAs(user).
		From(storages).
		Post(storages+"/host-files", url.Values{
			"source":     {"/etc/localtime"},
			"mount_path": {"/etc/localtime"},
		}).
		AssertRedirect(storages)

	client.AssertDatabaseHas("local_file_volumes", db.Values{
		"resource_type": models.ApplicationMorphName,
		"resource_id":   1,
		"fs_path":       "/etc/localtime",
		"is_host_file":  true,
	})

	client.ActingAs(user).
		From(storages).
		Post(storages+"/directories", url.Values{
			"source":     {"/etc"},
			"mount_path": {"/app/etc"},
		}).
		AssertRedirectBackWithErrors("source")
}

func TestU10TheMaintenanceScreenWritesTheResourceRow(t *testing.T) {
	client, user := u10Client(t)
	maintenance := "/project/" + u10Project + "/environment/" + u10Environment + "/application/" + u10Application + "/maintenance"

	client.ActingAs(user).
		Get(maintenance).
		AssertOK().
		AssertInertia("Project/Application/Maintenance").
		AssertProp("maintenance.isSupported", true).
		AssertProp("maintenance.isEnabled", false).
		AssertProp("maintenance.canUpdate", true)

	client.ActingAs(user).
		From(maintenance).
		Post(maintenance+"/toggle", url.Values{}).
		AssertRedirect(maintenance)

	client.AssertDatabaseHas("applications", db.Values{
		"uuid":                   u10Application,
		"is_maintenance_enabled": true,
	})

	client.ActingAs(user).
		From(maintenance).
		Post(maintenance+"/page", url.Values{
			"maintenance_page": {"<h1>Back soon</h1>"},
		}).
		AssertRedirect(maintenance)

	client.AssertDatabaseHas("applications", db.Values{
		"uuid":             u10Application,
		"maintenance_page": "<h1>Back soon</h1>",
	})

	client.ActingAs(user).
		From(maintenance).
		Post(maintenance+"/page/reset", url.Values{}).
		AssertRedirect(maintenance)

	client.AssertDatabaseHas("applications", db.Values{
		"uuid":             u10Application,
		"maintenance_page": nil,
	})

	serviceMaintenance := "/project/" + u10Project + "/environment/" + u10Environment + "/service/" + u10Service + "/maintenance"
	client.ActingAs(user).
		Get(serviceMaintenance).
		AssertOK().
		AssertInertia("Service/Maintenance").
		AssertProp("maintenance.isSupported", true)

	client.ActingAs(user).
		From(serviceMaintenance).
		Post(serviceMaintenance+"/toggle", url.Values{}).
		AssertRedirect(serviceMaintenance)

	client.AssertDatabaseHas("services", db.Values{
		"uuid":                   u10Service,
		"is_maintenance_enabled": true,
	})
}

func u10Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u10DatabaseURL(t),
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
	u10Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

func u10DatabaseURL(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the shared screen tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u10")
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
	for _, table := range u10Tables {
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

func u10Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u10Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)

	if err := db.Table("instance_settings").Insert(ctx, db.Values{"id": 0}); err != nil {
		t.Fatalf("seed the instance settings: %v", err)
	}
	if err := db.Table("teams").Insert(ctx, db.Values{
		"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the root team: %v", err)
	}
	if err := db.Table("users").Insert(ctx, db.Values{
		"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "password": hashed,
		"current_team_id": 0, "email_verified_at": now, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the owner: %v", err)
	}
	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id": 0, "user_id": 1, "role": "owner", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the membership: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": u10Project, "name": "U10 Project", "team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("project_settings").Insert(ctx, db.Values{"id": 1, "project_id": 1}); err != nil {
		t.Fatalf("seed the project settings: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": u10Environment, "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u10-server-0001", "name": "u10-server", "ip": "127.0.0.1", "team_id": 0,
		"private_key_id": 0, "proxy": `{"type":"TRAEFIK"}`, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": true, "is_usable": true, "server_role": "both",
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u10-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}

	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": u10Application, "name": "u10-app", "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"build_pack": "railpack", "git_repository": "https://github.com/example/repo", "git_branch": "main",
		"status": "running:healthy", "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{"id": 1, "application_id": 1}); err != nil {
		t.Fatalf("seed the application settings: %v", err)
	}
	if err := db.Table("standalone_postgresqls").Insert(ctx, db.Values{
		"id": 1, "uuid": u10Database, "name": "u10-db", "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"image": "postgres:16-alpine", "status": "running:healthy",
		"postgres_user": "postgres", "postgres_password": crypt.NewEncrypted("secret"), "postgres_db": "postgres",
		"created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the database: %v", err)
	}
	if err := db.Table("services").Insert(ctx, db.Values{
		"id": 1, "uuid": u10Service, "name": "u10-service", "environment_id": 1,
		"server_id": 1, "destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"docker_compose_raw": "services:\n  web:\n    image: nginx:alpine\n",
	}); err != nil {
		t.Fatalf("seed the service: %v", err)
	}

	if err := db.Table("local_persistent_volumes").Insert(ctx, db.Values{
		"id": 1, "uuid": "u10-volume-0001", "name": "u10-app-0001-data", "mount_path": "/data",
		"resource_type": models.ApplicationMorphName, "resource_id": 1,
	}); err != nil {
		t.Fatalf("seed the application volume: %v", err)
	}
	if err := db.Table("local_persistent_volumes").Insert(ctx, db.Values{
		"id": 2, "uuid": "u10-db-volume-0001", "name": "u10-db-0001-data", "mount_path": "/var/lib/postgresql/data",
		"resource_type": `App\Models\StandalonePostgresql`, "resource_id": 1,
	}); err != nil {
		t.Fatalf("seed the database volume: %v", err)
	}
	if err := db.Table("local_file_volumes").Insert(ctx, db.Values{
		"id": 1, "uuid": "u10-file-0001", "fs_path": "/data/coolify/applications/u10-app-0001/config.yml",
		"mount_path": "/config.yml", "fs_path_hash": "u10-file-hash",
		"resource_type": models.ApplicationMorphName, "resource_id": 1,
	}); err != nil {
		t.Fatalf("seed the application file: %v", err)
	}
	if err := db.Table("local_file_volumes").Insert(ctx, db.Values{
		"id": 2, "uuid": "u10-directory-0001", "fs_path": "/data/coolify/applications/u10-app-0001/data",
		"mount_path": "/data", "fs_path_hash": "u10-directory-hash", "is_directory": true,
		"resource_type": models.ApplicationMorphName, "resource_id": 1,
	}); err != nil {
		t.Fatalf("seed the application directory: %v", err)
	}
	if err := db.Table("local_file_volumes").Insert(ctx, db.Values{
		"id": 3, "uuid": "u10-db-file-0001", "fs_path": "/data/coolify/databases/u10-db-0001/init.sql",
		"mount_path": "/docker-entrypoint-initdb.d/init.sql", "fs_path_hash": "u10-db-file-hash",
		"resource_type": `App\Models\StandalonePostgresql`, "resource_id": 1,
	}); err != nil {
		t.Fatalf("seed the database file: %v", err)
	}

	// The content of the seeded file is written through the model so it is
	// encrypted with the app key of the test, as the screen reads it.
	file, err := model.Query[models.LocalFileVolume]().WhereEq("id", 1).First(ctx)
	if err != nil {
		t.Fatalf("load the seeded file: %v", err)
	}
	encrypted := crypt.NewEncrypted("name: example")
	if err := model.Update(ctx, &file, db.Values{"content": encrypted}); err != nil {
		t.Fatalf("write the seeded content: %v", err)
	}

	if err := db.Table("scheduled_volume_backups").Insert(ctx, db.Values{
		"id": 1, "uuid": "u10-backup-0001", "backupable_type": models.LocalPersistentVolumeMorphName,
		"backupable_id": 1, "team_id": 0, "frequency": "daily", "enabled": true,
	}); err != nil {
		t.Fatalf("seed the volume backup: %v", err)
	}

	for _, table := range u10Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}
