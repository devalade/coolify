package feature_test

import (
	"context"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"go.laravel.com/crypt"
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

// These tests are the U-12 Go gate: the shared resource screens of an
// application, a service, and a standalone database (tags, limits, health
// check, webhooks, scheduled tasks, servers, resource operations, danger zone).

const (
	u12Password     = "Password1!"
	u12Project      = "u12-project-0001"
	u12Environment  = "u12-environment-0001"
	u12Environment2 = "u12-environment-0002"
	u12Application  = "u12-app-0001"
	u12Database     = "u12-db-0001"
	u12Service      = "u12-service-0001"
)

var u12Tables = []string{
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
	"standalone_dockers",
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
	"scheduled_tasks",
	"scheduled_task_executions",
	"scheduled_database_backups",
	"tags",
	"taggables",
	"secret_manager_links",
}

func u12Path(kind, uuid, section string) string {
	return "/project/" + u12Project + "/environment/" + u12Environment + "/" + kind + "/" + uuid + section
}

func TestU12TheScreensRenderForTheThreeKinds(t *testing.T) {
	client, user := u12Client(t)

	for section, component := range map[string]string{
		"/tags":                "Project/Shared/Resource/Tags",
		"/webhooks":            "Project/Shared/Resource/Webhooks",
		"/danger":              "Project/Shared/Resource/Danger",
		"/resource-operations": "Project/Shared/Resource/Operations",
		"/resource-limits":     "Project/Shared/Resource/Limits",
		"/healthcheck":         "Project/Shared/Resource/Health",
		"/scheduled-tasks":     "Project/Shared/Resource/ScheduledTasks",
		"/servers":             "Project/Shared/Resource/Servers",
	} {
		client.ActingAs(user).
			Get(u12Path("application", u12Application, section)).
			AssertOK().
			AssertInertia(component).
			AssertProp("frame.kind", "application").
			AssertProp("frame.screen.application.uuid", u12Application)
	}
	for _, section := range []string{"/tags", "/webhooks", "/danger", "/resource-operations", "/scheduled-tasks"} {
		client.ActingAs(user).
			Get(u12Path("service", u12Service, section)).
			AssertOK().
			AssertProp("frame.kind", "service").
			AssertProp("frame.service.uuid", u12Service)
	}
	for _, section := range []string{"/tags", "/webhooks", "/danger", "/resource-operations", "/resource-limits", "/servers"} {
		client.ActingAs(user).
			Get(u12Path("database", u12Database, section)).
			AssertOK().
			AssertProp("frame.kind", "database").
			AssertProp("frame.resource.typeLabel", "PostgreSQL")
	}

	client.ActingAs(user).Get(u12Path("service", u12Service, "/resource-limits")).AssertNotFound()
	client.ActingAs(user).Get(u12Path("database", u12Database, "/scheduled-tasks")).AssertNotFound()
}

func TestU12TagsAreAddedAttachedAndDetached(t *testing.T) {
	client, user := u12Client(t)
	tags := u12Path("application", u12Application, "/tags")

	client.ActingAs(user).From(tags).Post(tags, url.Values{"new_tags": {"API Prod"}}).AssertRedirect(tags)
	client.AssertDatabaseHas("tags", db.Values{"name": "api", "team_id": 0})
	client.AssertDatabaseHas("tags", db.Values{"name": "prod", "team_id": 0})
	api, err := model.Query[models.Tag]().WhereEq("name", "api").First(client.Context())
	if err != nil {
		t.Fatalf("load the tag that the form created: %v", err)
	}
	tagID := strconv.FormatInt(api.ID, 10)
	client.AssertDatabaseHas("taggables", db.Values{"taggable_type": models.ApplicationMorphName, "taggable_id": 1, "tag_id": api.ID})

	client.ActingAs(user).From(tags).Post(tags, url.Values{"new_tags": {"x"}}).AssertRedirectBackWithErrors("new_tags")

	client.ActingAs(user).
		Get(tags).
		AssertOK().
		AssertProp("tags.assigned.0.name", "api").
		AssertProp("tags.assigned.1.name", "prod")

	client.ActingAs(user).From(tags).Post(tags+"/detach", url.Values{"tag_id": {tagID}}).AssertRedirect(tags)
	client.AssertDatabaseMissing("taggables", db.Values{"tag_id": api.ID, "taggable_id": 1})
	client.AssertDatabaseHas("tags", db.Values{"name": "api"})

	database := u12Path("database", u12Database, "/tags")
	client.ActingAs(user).From(database).Post(database+"/attach", url.Values{"tag_id": {tagID}}).AssertRedirect(database)
	client.AssertDatabaseHas("taggables", db.Values{"taggable_type": `App\Models\StandalonePostgresql`, "taggable_id": 1, "tag_id": api.ID})
}

func TestU12TheLimitsAreValidatedAndSaved(t *testing.T) {
	client, user := u12Client(t)

	for _, target := range []struct{ path, table string }{
		{u12Path("application", u12Application, "/resource-limits"), "applications"},
		{u12Path("database", u12Database, "/resource-limits"), "standalone_postgresqls"},
	} {
		client.ActingAs(user).
			From(target.path).
			Post(target.path, url.Values{"limits_memory": {"lots"}, "limits_memory_swappiness": {"101"}}).
			AssertRedirectBackWithErrors("limits_memory", "limits_memory_swappiness")

		client.ActingAs(user).
			From(target.path).
			Post(target.path, url.Values{
				"limits_memory": {"512m"}, "limits_memory_swap": {"1g"}, "limits_memory_reservation": {"256m"},
				"limits_memory_swappiness": {"30"}, "limits_cpus": {"1.5"}, "limits_cpuset": {"0-1"}, "limits_cpu_shares": {"512"},
			}).
			AssertRedirect(target.path)

		client.AssertDatabaseHas(target.table, db.Values{
			"id": 1, "limits_memory": "512m", "limits_memory_swap": "1g", "limits_memory_reservation": "256m",
			"limits_memory_swappiness": 30, "limits_cpus": "1.5", "limits_cpuset": "0-1", "limits_cpu_shares": 512,
		})
	}

	client.ActingAs(user).
		Get(u12Path("application", u12Application, "/resource-limits")).
		AssertProp("limits.limitsMemory", "512m").
		AssertProp("limits.limitsCpuset", "0-1")
}

func TestU12TheHealthCheckIsValidatedSavedAndToggled(t *testing.T) {
	client, user := u12Client(t)
	health := u12Path("application", u12Application, "/healthcheck")

	client.ActingAs(user).
		From(health).
		Post(health, url.Values{
			"health_check_type": {"http"}, "health_check_method": {"TRACE"}, "health_check_scheme": {"http"},
			"health_check_host": {"local host"}, "health_check_path": {"/"}, "health_check_return_code": {"700"},
			"health_check_interval": {"0"}, "health_check_timeout": {"5"}, "health_check_retries": {"10"}, "health_check_start_period": {"5"},
		}).
		AssertRedirectBackWithErrors("health_check_method", "health_check_host", "health_check_return_code", "health_check_interval")

	client.ActingAs(user).
		From(health).
		Post(health, url.Values{
			"health_check_type": {"http"}, "health_check_method": {"HEAD"}, "health_check_scheme": {"https"},
			"health_check_host": {"localhost"}, "health_check_port": {"8080"}, "health_check_path": {"/up"},
			"health_check_return_code": {"204"}, "health_check_interval": {"20"}, "health_check_timeout": {"4"},
			"health_check_retries": {"3"}, "health_check_start_period": {"10"},
		}).
		AssertRedirect(health)

	client.AssertDatabaseHas("applications", db.Values{
		"id": 1, "health_check_method": "HEAD", "health_check_scheme": "https", "health_check_port": "8080",
		"health_check_path": "/up", "health_check_return_code": 204, "health_check_interval": 20,
	})

	client.ActingAs(user).From(health).Post(health+"/toggle", url.Values{}).AssertRedirect(health)
	client.AssertDatabaseHas("applications", db.Values{"id": 1, "health_check_enabled": true})

	client.ActingAs(user).Get(health).AssertProp("health.healthCheckPath", "/up").AssertProp("health.canUpdate", true)
}

func TestU12TheWebhookSecretsAreValidatedGeneratedAndSaved(t *testing.T) {
	t.Setenv("APP_URL", "https://coolify.example.test")
	client, user := u12Client(t)
	webhooks := u12Path("application", u12Application, "/webhooks")

	client.ActingAs(user).
		Get(webhooks).
		AssertOK().
		AssertProp("webhooks.mode", "manual").
		AssertProp("webhooks.providers.0.key", "github").
		AssertProp("webhooks.deployUrl", "https://coolify.example.test/api/v1/deploy?uuid="+u12Application+"&force=false")

	client.ActingAs(user).From(webhooks).Post(webhooks, url.Values{"github": {"short"}}).AssertRedirectBackWithErrors("github")

	client.ActingAs(user).From(webhooks).Post(webhooks, url.Values{"gitea": {"0123456789abcdef-secret"}}).AssertRedirect(webhooks)
	application, err := model.Query[models.Application]().WhereEq("id", 1).First(client.Context())
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.ManualWebhookSecretGitea == nil || application.ManualWebhookSecretGitea.Value != "0123456789abcdef-secret" {
		t.Fatalf("the gitea secret is %v", application.ManualWebhookSecretGitea)
	}

	client.ActingAs(user).From(webhooks).Post(webhooks+"/generate", url.Values{"provider": {"gitlab"}}).AssertRedirect(webhooks)
	application, err = model.Query[models.Application]().WhereEq("id", 1).First(client.Context())
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.ManualWebhookSecretGitlab == nil || len(application.ManualWebhookSecretGitlab.Value) != 40 {
		t.Fatalf("the generated gitlab secret is %v", application.ManualWebhookSecretGitlab)
	}

	client.ActingAs(user).
		Get(webhooks).
		AssertProp("webhooks.providers.3.secret", "0123456789abcdef-secret")
}

func TestU12ScheduledTasksAreListedCreatedChangedRunAndDeleted(t *testing.T) {
	client, user := u12Client(t)
	queued := queuetest.New(client)
	tasks := u12Path("application", u12Application, "/scheduled-tasks")

	client.ActingAs(user).
		Get(tasks+"?task_uuid=u12-task-0001&execution=u12-run-0001").
		AssertOK().
		AssertProp("tasks.tasks.0.name", "nightly").
		AssertProp("tasks.tasks.0.command", "echo secret-token").
		AssertProp("tasks.selected.uuid", "u12-task-0001").
		AssertProp("tasks.executions.0.status", "success").
		AssertProp("tasks.log.lines.1", "line two")
	client.ActingAs(user).Get(tasks + "?task_uuid=missing").AssertNotFound()

	client.ActingAs(user).
		From(tasks).
		Post(tasks, url.Values{"name": {"x"}, "command": {"ls"}, "frequency": {"not a cron"}, "timeout": {"5"}}).
		AssertRedirectBackWithErrors("frequency", "timeout")

	client.ActingAs(user).
		From(tasks).
		Post(tasks, url.Values{"name": {"cleanup"}, "command": {"rm -rf tmp"}, "frequency": {"*/5 * * * *"}, "timeout": {"120"}, "use_shell": {"0"}}).
		AssertRedirect(tasks)
	client.AssertDatabaseHas("scheduled_tasks", db.Values{
		"name": "cleanup", "frequency": "*/5 * * * *", "timeout": 120, "use_shell": false, "application_id": 1, "team_id": 0,
	})

	client.ActingAs(user).
		From(tasks).
		Post(tasks+"/u12-task-0001/update", url.Values{"name": {"nightly"}, "command": {"echo changed"}, "frequency": {"hourly"}, "timeout": {"300"}, "use_shell": {"1"}, "enabled": {"1"}}).
		AssertRedirect(tasks + "?task_uuid=u12-task-0001")
	client.AssertDatabaseHas("scheduled_tasks", db.Values{"uuid": "u12-task-0001", "command": "echo changed", "frequency": "hourly"})

	client.ActingAs(user).From(tasks).Post(tasks+"/u12-task-0001/toggle", url.Values{}).AssertRedirect(tasks + "?task_uuid=u12-task-0001")
	client.AssertDatabaseHas("scheduled_tasks", db.Values{"uuid": "u12-task-0001", "enabled": false})

	client.ActingAs(user).From(tasks).Post(tasks+"/u12-task-0001/execute", url.Values{}).AssertRedirect(tasks + "?task_uuid=u12-task-0001")
	queued.AssertPushed(func(job queuetest.Job[jobs.ScheduledTask]) bool {
		return job.Job.TaskID == 1
	})

	client.ActingAs(user).From(tasks).Post(tasks+"/u12-task-0001/delete", url.Values{}).AssertRedirect(tasks)
	client.AssertDatabaseMissing("scheduled_tasks", db.Values{"uuid": "u12-task-0001"})
	client.AssertDatabaseHas("audit_events", db.Values{"event": "ui.scheduled_task.deleted"})

	service := u12Path("service", u12Service, "/scheduled-tasks")
	client.ActingAs(user).
		Get(service).
		AssertOK().
		AssertProp("tasks.containerNames.0", "web")
	client.ActingAs(user).
		From(service).
		Post(service, url.Values{"name": {"svc"}, "command": {"ls"}, "frequency": {"daily"}, "container": {"web"}}).
		AssertRedirect(service)
	client.AssertDatabaseHas("scheduled_tasks", db.Values{"name": "svc", "service_id": 1, "container": "web"})
}

func TestU12TheDangerZoneChecksNameAndPasswordThenQueuesTheDelete(t *testing.T) {
	client, user := u12Client(t)
	queued := queuetest.New(client)
	danger := u12Path("application", u12Application, "/danger")

	client.ActingAs(user).
		From(danger).
		Post(danger, url.Values{"confirm_name": {"other"}, "password": {u12Password}}).
		AssertRedirectBackWithErrors("confirm_name")
	client.ActingAs(user).
		From(danger).
		Post(danger, url.Values{"confirm_name": {"u12-app"}, "password": {"wrong"}}).
		AssertRedirectBackWithErrors("password")
	queued.AssertNothingPushed()

	client.ActingAs(user).
		From(danger).
		Post(danger, url.Values{"confirm_name": {"u12-app"}, "password": {u12Password}, "delete_volumes": {"1"}, "delete_configurations": {"0"}}).
		AssertRedirect("/project/" + u12Project + "/environment/" + u12Environment)

	deleted, err := db.Table("applications").WhereEq("id", 1).WhereNotNull("deleted_at").Exists(client.Context())
	if err != nil || !deleted {
		t.Fatalf("the application is soft-deleted: %v, %v", deleted, err)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.DeleteResource]) bool {
		return job.Job.ID == 1 && job.Job.Options != nil && job.Job.Options.DeleteVolumes && !job.Job.Options.DeleteConfigurations
	})
	client.ActingAs(user).Get(danger).AssertNotFound()
}

func TestU12TheServersScreenAddsPromotesAndRemovesDestinations(t *testing.T) {
	client, user := u12Client(t)
	servers := u12Path("application", u12Application, "/servers")

	client.ActingAs(user).
		Get(servers).
		AssertOK().
		AssertProp("servers.primary.serverName", "u12-server").
		AssertProp("servers.available.0.serverName", "u12-second")

	client.ActingAs(user).From(servers).Post(servers, url.Values{"destination_uuid": {"u12-destination-0002"}}).AssertRedirect(servers)
	client.AssertDatabaseHas("additional_destinations", db.Values{"application_id": 1, "standalone_docker_id": 2, "server_id": 2})

	client.ActingAs(user).
		Get(servers).
		AssertProp("servers.additional.0.serverName", "u12-second")

	client.ActingAs(user).From(servers).Post(servers+"/promote", url.Values{"network_id": {"2"}, "server_id": {"2"}}).AssertRedirect(servers)
	client.AssertDatabaseHas("applications", db.Values{"id": 1, "destination_id": 2})
	client.AssertDatabaseHas("additional_destinations", db.Values{"application_id": 1, "standalone_docker_id": 1, "server_id": 1})

	client.ActingAs(user).
		From(servers).
		Post(servers+"/remove", url.Values{"network_id": {"2"}, "server_id": {"2"}, "password": {u12Password}}).
		AssertRedirectBackWithErrors("network_id")
	client.ActingAs(user).
		From(servers).
		Post(servers+"/remove", url.Values{"network_id": {"1"}, "server_id": {"1"}, "password": {"wrong"}}).
		AssertRedirectBackWithErrors("password")
	client.ActingAs(user).
		From(servers).
		Post(servers+"/remove", url.Values{"network_id": {"1"}, "server_id": {"1"}, "password": {u12Password}}).
		AssertRedirect(servers)
	client.AssertDatabaseMissing("additional_destinations", db.Values{"application_id": 1})

	database := u12Path("database", u12Database, "/servers")
	client.ActingAs(user).
		Get(database).
		AssertOK().
		AssertProp("servers.isApplication", false).
		AssertProp("servers.primary.serverName", "u12-server")
}

func TestU12AResourceIsClonedAndMoved(t *testing.T) {
	client, user := u12Client(t)
	operations := u12Path("application", u12Application, "/resource-operations")

	client.ActingAs(user).
		Get(operations).
		AssertOK().
		AssertProp("operations.targets.1.serverName", "u12-server").
		AssertProp("operations.environments.1.name", "staging")

	service := u12Path("service", u12Service, "/resource-operations")
	client.ActingAs(user).
		From(service).
		Post(service+"/clone", url.Values{"destination_uuid": {"u12-destination-0002"}, "environment_uuid": {u12Environment2}, "name": {"svc-copy"}}).
		AssertRedirectContains("/environment/" + u12Environment2 + "/service/")
	client.AssertDatabaseHas("services", db.Values{"name": "svc-copy", "environment_id": 2, "destination_id": 2})

	client.ActingAs(user).
		From(operations).
		Post(operations+"/clone", url.Values{"destination_uuid": {"u12-destination-0002"}, "environment_uuid": {u12Environment2}, "name": {"app-copy"}}).
		AssertRedirectContains("/environment/" + u12Environment2 + "/application/")
	client.AssertDatabaseHas("applications", db.Values{"name": "app-copy", "environment_id": 2, "destination_id": 2})

	databaseOperations := u12Path("database", u12Database, "/resource-operations")
	client.ActingAs(user).
		From(databaseOperations).
		Post(databaseOperations+"/clone", url.Values{"destination_uuid": {"u12-destination-0002"}, "name": {"db-copy"}}).
		AssertRedirectContains("/database/")
	client.AssertDatabaseHas("standalone_postgresqls", db.Values{"name": "db-copy", "destination_id": 2})

	client.ActingAs(user).
		From(databaseOperations).
		Post(databaseOperations+"/clone", url.Values{"destination_uuid": {"u12-destination-9999"}}).
		AssertRedirectBackWithErrors("destination_uuid")

	client.ActingAs(user).
		From(operations).
		Post(operations+"/move", url.Values{"environment_uuid": {u12Environment}}).
		AssertRedirectBackWithErrors("environment_uuid")

	client.ActingAs(user).
		From(operations).
		Post(operations+"/move", url.Values{"environment_uuid": {u12Environment2}}).
		AssertRedirect("/project/" + u12Project + "/environment/" + u12Environment2 + "/application/" + u12Application + "/resource-operations")
	client.AssertDatabaseHas("applications", db.Values{"id": 1, "environment_id": 2})

	client.ActingAs(user).
		From(databaseOperations).
		Post(databaseOperations+"/move", url.Values{"environment_uuid": {u12Environment2}}).
		AssertRedirectContains("/database/" + u12Database + "/resource-operations")
	client.AssertDatabaseHas("standalone_postgresqls", db.Values{"id": 1, "environment_id": 2})
}

func u12Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u12DatabaseURL(t),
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
	u12Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

func u12DatabaseURL(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the shared screen tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u12")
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
	for _, table := range u12Tables {
		identity := table != "taggables"
		if err := u006CreateTable(t, ctx, string(dump), table, identity); err != nil {
			t.Fatal(err)
		}
		if identity {
			if err := u03AddPrimaryKey(t, ctx, table); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func u12Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u12Password), 4)
	if err != nil {
		t.Fatalf("hash the seed password: %v", err)
	}
	hashed := string(hashedBytes)

	insert := func(table string, values db.Values) {
		t.Helper()
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("seed %s: %v", table, err)
		}
	}

	insert("instance_settings", db.Values{"id": 0})
	insert("teams", db.Values{"id": 0, "name": "Root Team", "personal_team": true, "created_at": now, "updated_at": now})
	insert("users", db.Values{
		"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "password": hashed,
		"current_team_id": 0, "email_verified_at": now, "created_at": now, "updated_at": now,
	})
	insert("team_user", db.Values{"team_id": 0, "user_id": 1, "role": "owner", "created_at": now, "updated_at": now})
	insert("users", db.Values{
		"id": 2, "name": "John Smith", "email": "john@example.com", "password": hashed,
		"current_team_id": 0, "email_verified_at": now, "created_at": now, "updated_at": now,
	})
	insert("team_user", db.Values{"team_id": 0, "user_id": 2, "role": "member", "created_at": now, "updated_at": now})
	insert("projects", db.Values{"id": 1, "uuid": u12Project, "name": "U12 Project", "team_id": 0, "created_at": now, "updated_at": now})
	insert("project_settings", db.Values{"id": 1, "project_id": 1})
	insert("environments", db.Values{"id": 1, "uuid": u12Environment, "name": "production", "project_id": 1})
	insert("environments", db.Values{"id": 2, "uuid": u12Environment2, "name": "staging", "project_id": 1})

	for id, name := range map[int]string{1: "u12-server", 2: "u12-second"} {
		insert("servers", db.Values{
			"id": id, "uuid": "u12-server-000" + string(rune('0'+id)), "name": name, "ip": "127.0.0." + string(rune('0'+id)), "team_id": 0,
			"private_key_id": 0, "proxy": `{"type":"TRAEFIK"}`, "created_at": now, "updated_at": now,
		})
		insert("server_settings", db.Values{
			"id": id, "server_id": id, "is_reachable": true, "is_usable": true, "server_role": "both",
		})
		insert("standalone_dockers", db.Values{
			"id": id, "uuid": "u12-destination-000" + string(rune('0'+id)), "name": "coolify-" + name, "network": "coolify",
			"server_id": id, "created_at": now, "updated_at": now,
		})
	}

	insert("applications", db.Values{
		"id": 1, "uuid": u12Application, "name": "u12-app", "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"build_pack": "railpack", "git_repository": "https://github.com/example/repo", "git_branch": "main",
		"status": "running:healthy", "created_at": now, "updated_at": now,
	})
	insert("application_settings", db.Values{"id": 1, "application_id": 1})
	insert("standalone_postgresqls", db.Values{
		"id": 1, "uuid": u12Database, "name": "u12-db", "environment_id": 1,
		"destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"image": "postgres:16-alpine", "status": "running:healthy",
		"postgres_user": "postgres", "postgres_password": crypt.NewEncrypted("secret"), "postgres_db": "postgres",
		"created_at": now, "updated_at": now,
	})
	insert("services", db.Values{
		"id": 1, "uuid": u12Service, "name": "u12-service", "environment_id": 1,
		"server_id": 1, "destination_id": 1, "destination_type": `App\Models\StandaloneDocker`,
		"docker_compose_raw": "services:\n  web:\n    image: nginx:alpine\n",
	})
	insert("service_applications", db.Values{
		"id": 1, "uuid": "u12-service-app-0001", "name": "web", "service_id": 1, "image": "nginx:alpine",
		"created_at": now, "updated_at": now,
	})

	insert("scheduled_tasks", db.Values{
		"id": 1, "uuid": "u12-task-0001", "name": "nightly", "command": "echo secret-token", "frequency": "daily",
		"application_id": 1, "team_id": 0, "created_at": now, "updated_at": now,
	})
	insert("scheduled_task_executions", db.Values{
		"id": 1, "uuid": "u12-run-0001", "status": "success", "message": "line one\nline two", "scheduled_task_id": 1,
		"created_at": now, "updated_at": now, "started_at": now, "finished_at": now,
	})

	for _, table := range u12Tables {
		if table == "taggables" {
			continue
		}
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}

func TestU12AMemberSeesTheScreensButCannotChangeThem(t *testing.T) {
	client, _ := u12Client(t)
	member, err := model.Query[models.User]().WhereEq("email", "john@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	tasks := u12Path("application", u12Application, "/scheduled-tasks")

	client.ActingAs(&member).
		Get(tasks+"?task_uuid=u12-task-0001").
		AssertOK().
		AssertProp("tasks.canUpdate", false).
		AssertProp("tasks.tasks.0.command", "Hidden (only admins can view)")

	client.ActingAs(&member).From(tasks).Post(tasks+"/u12-task-0001/toggle", url.Values{}).AssertForbidden()
	client.AssertDatabaseHas("scheduled_tasks", db.Values{"uuid": "u12-task-0001", "enabled": true})

	limits := u12Path("application", u12Application, "/resource-limits")
	client.ActingAs(&member).From(limits).Post(limits, url.Values{"limits_memory": {"1g"}}).AssertForbidden()
	client.AssertDatabaseHas("applications", db.Values{"id": 1, "limits_memory": "0"})
}
