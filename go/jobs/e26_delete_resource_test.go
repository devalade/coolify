package jobs

// TestE26DeleteResourceDatabase checks the local half of DeleteResourceJob
// against the PHP schema: the rows that a resource owns are removed, also when
// the server side is skipped.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/internal/resourceops"
	"app/notifications"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

func TestE26DeleteApplicationRemovesItsRows(t *testing.T) {
	ctx := e26Database(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	destinationID := e17bSeedDestination(t, ctx, serverID, "coolify")
	environmentID := e17bSeedEnvironment(t, ctx)
	e26SeedApplication(t, ctx, environmentID, destinationID)
	e26SeedApplicationOwnedRows(t, ctx)

	job := DeleteResource{Kind: "application", ID: 1, Exec: &e26NoopTransport{}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("DeleteResource.Handle: %v", err)
	}

	for _, table := range []string{
		"applications",
		"application_settings",
		"application_previews",
		"application_deployment_queues",
		"local_persistent_volumes",
		"local_file_volumes",
		"environment_variables",
		"secret_manager_links",
		"scheduled_tasks",
		"taggables",
		"scheduled_volume_backups",
	} {
		count, err := db.Select[int](ctx, "select count(*) from "+table)
		if err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count[0] != 0 {
			t.Fatalf("%s still has %d rows", table, count[0])
		}
	}
}

func TestE26DeleteServiceRemovesTheParts(t *testing.T) {
	ctx := e26Database(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	destinationID := e17bSeedDestination(t, ctx, serverID, "coolify")
	environmentID := e17bSeedEnvironment(t, ctx)
	e26SeedService(t, ctx, environmentID, serverID, destinationID)
	e26SeedServiceOwnedRows(t, ctx)

	job := DeleteResource{Kind: "service", ID: 1, Exec: &e26NoopTransport{}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("DeleteResource.Handle: %v", err)
	}

	for _, table := range []string{
		"services",
		"service_applications",
		"service_databases",
		"local_persistent_volumes",
		"local_file_volumes",
		"scheduled_database_backups",
		"scheduled_volume_backups",
		"environment_variables",
		"scheduled_tasks",
		"taggables",
	} {
		count, err := db.Select[int](ctx, "select count(*) from "+table)
		if err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count[0] != 0 {
			t.Fatalf("%s still has %d rows", table, count[0])
		}
	}
}

func TestE26DeleteFromCoolifyOnlyRunsNoCommand(t *testing.T) {
	ctx := e26Database(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	destinationID := e17bSeedDestination(t, ctx, serverID, "coolify")
	environmentID := e17bSeedEnvironment(t, ctx)
	e26SeedApplication(t, ctx, environmentID, destinationID)
	transport := &e26RecordingTransport{}

	job := DeleteResource{
		Kind:    "application",
		ID:      1,
		Options: &DeleteResourceOptions{DeleteFromCoolifyOnly: true},
		Exec:    transport,
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("DeleteResource.Handle: %v", err)
	}
	if len(transport.lines) != 0 {
		t.Fatalf("a Coolify-only delete sent commands: %v", transport.lines)
	}
}

// e26NoopTransport answers every batch with no output.
type e26NoopTransport struct{}

func (*e26NoopTransport) Run(context.Context, []string) (string, error) { return "", nil }

func (*e26NoopTransport) WriteFile(context.Context, string, string) error { return nil }

// e26RecordingTransport records every batch.
type e26RecordingTransport struct {
	lines []string
}

func (t *e26RecordingTransport) Run(_ context.Context, lines []string) (string, error) {
	t.lines = append(t.lines, strings.Join(lines, "\n"))

	return "", nil
}

func (*e26RecordingTransport) WriteFile(context.Context, string, string) error { return nil }

func e26SeedApplication(t *testing.T, ctx context.Context, environmentID, destinationID int64) {
	t.Helper()

	if err := db.Table("applications").Insert(ctx, db.Values{
		"id":               1,
		"uuid":             "goldenapp0000000000001",
		"name":             "golden-app",
		"git_repository":   "",
		"git_branch":       "",
		"build_pack":       "dockerfile",
		"environment_id":   environmentID,
		"destination_id":   destinationID,
		"destination_type": "App\\Models\\StandaloneDocker",
	}); err != nil {
		t.Fatalf("insert the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{"id": 1, "application_id": 1}); err != nil {
		t.Fatalf("insert the application settings: %v", err)
	}
}

func e26SeedApplicationOwnedRows(t *testing.T, ctx context.Context) {
	t.Helper()

	e26Insert(t, ctx, "local_persistent_volumes", db.Values{
		"id": 1, "uuid": "goldenvolume000000000001", "name": "app-data", "mount_path": "/app/data",
		"resource_type": "App\\Models\\Application", "resource_id": 1,
	})
	e26Insert(t, ctx, "local_file_volumes", db.Values{
		"id": 1, "uuid": "goldenfile00000000000001", "fs_path": "/app/config.yml", "mount_path": "/app/config.yml",
		"resource_type": "App\\Models\\Application", "resource_id": 1, "fs_path_hash": "hash",
	})
	e26Insert(t, ctx, "environment_variables", db.Values{
		"id": 1, "uuid": "goldenvariable0000000001", "key": "APP_ENV", "value": "production",
		"resourceable_type": "App\\Models\\Application", "resourceable_id": 1,
	})
	e26Insert(t, ctx, "secret_manager_links", db.Values{
		"id": 1, "uuid": "goldensecret00000000001", "resourceable_type": "App\\Models\\Application",
		"resourceable_id": 1, "integration_token_id": 1,
	})
	e26Insert(t, ctx, "scheduled_tasks", db.Values{
		"id": 1, "uuid": "goldentask0000000000001", "name": "nightly", "command": "true",
		"frequency": "daily", "application_id": 1, "team_id": 1,
	})
	e26Insert(t, ctx, "taggables", db.Values{"tag_id": 1, "taggable_id": 1, "taggable_type": "App\\Models\\Application"})
	e26Insert(t, ctx, "application_previews", db.Values{
		"id": 1, "uuid": "goldenpreview00000000001", "pull_request_id": 12,
		"pull_request_html_url": "https://example.com/pull/12", "application_id": 1,
	})
	e26Insert(t, ctx, "application_deployment_queues", db.Values{
		"id": 1, "application_id": fmt.Sprintf("%d", 1), "deployment_uuid": "goldendeployment00000001",
		"commit": "HEAD", "pull_request_id": 0, "status": "queued",
	})
	e26Insert(t, ctx, "scheduled_volume_backups", db.Values{
		"id": 1, "uuid": "goldenvolumebackup000001", "backupable_type": "App\\Models\\LocalPersistentVolume",
		"backupable_id": 1, "team_id": 1, "frequency": "daily",
	})
}

func e26SeedService(t *testing.T, ctx context.Context, environmentID, serverID, destinationID int64) {
	t.Helper()

	e26Insert(t, ctx, "services", db.Values{
		"id": 1, "uuid": "goldenservice0000000001", "name": "golden-service",
		"environment_id": environmentID, "server_id": serverID,
		"destination_id": destinationID, "destination_type": "App\\Models\\StandaloneDocker",
		"docker_compose_raw": "services:\n  web:\n    image: nginx\n",
	})
	e26Insert(t, ctx, "service_applications", db.Values{
		"id": 1, "uuid": "goldenserviceapp0000000001", "name": "web", "service_id": 1,
	})
	e26Insert(t, ctx, "service_databases", db.Values{
		"id": 1, "uuid": "goldenservicedb00000000001", "name": "db", "service_id": 1,
	})
}

func e26SeedServiceOwnedRows(t *testing.T, ctx context.Context) {
	t.Helper()

	e26Insert(t, ctx, "local_persistent_volumes", db.Values{
		"id": 1, "uuid": "goldenservicevolume000001", "name": "web-data", "mount_path": "/data",
		"resource_type": "App\\Models\\ServiceApplication", "resource_id": 1,
	})
	e26Insert(t, ctx, "local_file_volumes", db.Values{
		"id": 1, "uuid": "goldenservicefile00000001", "fs_path": "/data/config.yml", "mount_path": "/data/config.yml",
		"resource_type": "App\\Models\\ServiceApplication", "resource_id": 1, "fs_path_hash": "hash",
	})
	e26Insert(t, ctx, "scheduled_database_backups", db.Values{
		"id": 1, "uuid": "goldenservicedbbackup0001", "database_type": "App\\Models\\ServiceDatabase",
		"database_id": 1, "team_id": 1, "frequency": "daily",
	})
	e26Insert(t, ctx, "scheduled_volume_backups", db.Values{
		"id": 1, "uuid": "goldenservicevolbackup001", "backupable_type": "App\\Models\\LocalPersistentVolume",
		"backupable_id": 1, "team_id": 1, "frequency": "daily",
	})
	e26Insert(t, ctx, "environment_variables", db.Values{
		"id": 1, "uuid": "goldenservicevariable0001", "key": "APP_ENV", "value": "production",
		"resourceable_type": "App\\Models\\Service", "resourceable_id": 1,
	})
	e26Insert(t, ctx, "scheduled_tasks", db.Values{
		"id": 1, "uuid": "goldenservicetask0000001", "name": "nightly", "command": "true",
		"frequency": "daily", "service_id": 1, "team_id": 1,
	})
	e26Insert(t, ctx, "taggables", db.Values{"tag_id": 1, "taggable_id": 1, "taggable_type": "App\\Models\\Service"})
}

func e26Insert(t *testing.T, ctx context.Context, table string, values db.Values) {
	t.Helper()

	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("insert into %s: %v", table, err)
	}
}

// e26Tables are created from the PHP schema, parents first.
var e26Tables = []string{
	"teams",
	"instance_settings",
	"private_keys",
	"servers",
	"server_settings",
	"standalone_dockers",
	"projects",
	"environments",
	"applications",
	"application_settings",
	"application_previews",
	"application_deployment_queues",
	"services",
	"service_applications",
	"service_databases",
	"local_persistent_volumes",
	"local_file_volumes",
	"environment_variables",
	"secret_manager_links",
	"scheduled_tasks",
	"scheduled_volume_backups",
	"scheduled_database_backups",
	"taggables",
	"ssl_certificates",
	"standalone_mysqls",
	"swarm_dockers",
	"additional_destinations",
}

func e26Database(t *testing.T) context.Context {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the E-26 database tests")
	}
	dsn := e26PrepareDatabase(t, baseURL)

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Jobs:     All,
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
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))

	return client.Context()
}

func e26PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	name := dbname.Name("coolify_e26")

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

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	ctx := target.Context(context.Background())
	for _, table := range e26Tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range e26Tables {
		ddl, err := e17bCreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
		if table == "taggables" {
			continue
		}
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create the %s sequence: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"'::regclass)"); err != nil {
			t.Fatalf("give %s a generated id: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

func TestE26DeleteDatabaseRemovesItsRows(t *testing.T) {
	ctx := e26Database(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	destinationID := e17bSeedDestination(t, ctx, serverID, "coolify")
	environmentID := e17bSeedEnvironment(t, ctx)
	e26SeedDatabase(t, ctx, environmentID, destinationID)
	e26SeedDatabaseOwnedRows(t, ctx)

	job := DeleteResource{Kind: "standalone-mysql", ID: 1, Exec: &e26NoopTransport{}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("DeleteResource.Handle: %v", err)
	}

	for _, table := range []string{
		"standalone_mysqls",
		"local_persistent_volumes",
		"local_file_volumes",
		"scheduled_database_backups",
		"scheduled_volume_backups",
		"ssl_certificates",
		"environment_variables",
		"taggables",
	} {
		count, err := db.Select[int](ctx, "select count(*) from "+table)
		if err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count[0] != 0 {
			t.Fatalf("%s still has %d rows", table, count[0])
		}
	}
}

func e26SeedDatabase(t *testing.T, ctx context.Context, environmentID, destinationID int64) {
	t.Helper()

	e26Insert(t, ctx, "standalone_mysqls", db.Values{
		"id":                  1,
		"uuid":                "goldenmysql0000000000001",
		"name":                "golden-mysql",
		"image":               "mysql:8.4",
		"status":              "running:healthy",
		"mysql_user":          "mysql",
		"mysql_password":      "fixture",
		"mysql_root_password": "fixture-root",
		"environment_id":      environmentID,
		"destination_id":      destinationID,
		"destination_type":    "App\\Models\\StandaloneDocker",
	})
}

func e26SeedDatabaseOwnedRows(t *testing.T, ctx context.Context) {
	t.Helper()

	e26Insert(t, ctx, "local_persistent_volumes", db.Values{
		"id": 1, "uuid": "goldendbvolume00000000001", "name": "mysql-data", "mount_path": "/var/lib/mysql",
		"resource_type": "App\\Models\\StandaloneMysql", "resource_id": 1,
	})
	e26Insert(t, ctx, "local_file_volumes", db.Values{
		"id": 1, "uuid": "goldendbfile000000000001", "fs_path": "/etc/mysql/my.cnf", "mount_path": "/etc/mysql/my.cnf",
		"resource_type": "App\\Models\\StandaloneMysql", "resource_id": 1, "fs_path_hash": "hash",
	})
	e26Insert(t, ctx, "scheduled_database_backups", db.Values{
		"id": 1, "uuid": "goldendbbackup000000001", "database_type": "App\\Models\\StandaloneMysql",
		"database_id": 1, "team_id": 1, "frequency": "daily",
	})
	e26Insert(t, ctx, "scheduled_volume_backups", db.Values{
		"id": 1, "uuid": "goldendbvolbackup000001", "backupable_type": "App\\Models\\LocalPersistentVolume",
		"backupable_id": 1, "team_id": 1, "frequency": "daily",
	})
	e26Insert(t, ctx, "ssl_certificates", db.Values{
		"id": 1, "ssl_certificate": "cert", "ssl_private_key": "key", "resource_type": "App\\Models\\StandaloneMysql",
		"resource_id": 1, "server_id": 1, "common_name": "db.example.com", "subject_alternative_names": "[]",
		"valid_until": "2027-01-01 00:00:00", "is_ca_certificate": false,
	})
	e26Insert(t, ctx, "environment_variables", db.Values{
		"id": 1, "uuid": "goldendbvariable0000001", "key": "MYSQL_DATABASE", "value": "mysql",
		"resourceable_type": "App\\Models\\StandaloneMysql", "resourceable_id": 1,
	})
	e26Insert(t, ctx, "taggables", db.Values{"tag_id": 1, "taggable_id": 1, "taggable_type": "App\\Models\\StandaloneMysql"})
}

func TestE26NotifyResourceStoppedSkipsACoolifyStop(t *testing.T) {
	ctx := e26Database(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	destinationID := e17bSeedDestination(t, ctx, serverID, "coolify")
	environmentID := e17bSeedEnvironment(t, ctx)
	e26SeedApplication(t, ctx, environmentID, destinationID)
	if _, err := db.Exec(ctx, "update applications set status = 'exited' where id = 1"); err != nil {
		t.Fatalf("stop the application: %v", err)
	}
	if err := resourceops.ExpectStop(ctx, "App\\Models\\Application", 1, 30); err != nil {
		t.Fatalf("ExpectStop: %v", err)
	}

	notified := false
	job := NotifyResourceStopped{Kind: "application", ID: 1, Notify: func(context.Context, notifications.TeamNotification) {
		notified = true
	}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if notified {
		t.Fatal("a stop that Coolify started sent a notification")
	}
}

func TestE26NotifyResourceStoppedSendsForAnUnexpectedStop(t *testing.T) {
	ctx := e26Database(t)

	serverID := e17bSeedServer(t, ctx, "golden-server", "10.0.0.1")
	destinationID := e17bSeedDestination(t, ctx, serverID, "coolify")
	environmentID := e17bSeedEnvironment(t, ctx)
	e26SeedApplication(t, ctx, environmentID, destinationID)
	if _, err := db.Exec(ctx, "update applications set status = 'exited' where id = 1"); err != nil {
		t.Fatalf("stop the application: %v", err)
	}

	var sent notifications.TeamNotification
	job := NotifyResourceStopped{Kind: "application", ID: 1, Notify: func(_ context.Context, n notifications.TeamNotification) {
		sent = n
	}}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if sent == nil {
		t.Fatal("an unexpected stop sent no notification")
	}
	if _, ok := sent.(notifications.StatusChanged); !ok {
		t.Fatalf("notification = %T, want StatusChanged", sent)
	}
}
