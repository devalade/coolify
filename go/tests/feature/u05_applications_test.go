package feature_test

// These tests are the U-05 gate for the Go side: the deployment history, the
// deployment logs and their actions, the preview deployments, and the rollback
// screen. They check the behavior that e2e/ui/application-deployments.spec.ts
// observes in the browser.

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strings"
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

const u05Password = "Password1!"

var u05Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
	"project_settings",
	"environments",
	"applications",
	"application_settings",
	"application_previews",
	"application_deployment_queues",
	"private_keys",
	"standalone_dockers",
	"servers",
	"server_settings",
	"additional_destinations",
	"environment_variables",
	"shared_environment_variables",
	"audit_events",
}

func TestU05TheDeploymentHistoryListsAndFilters(t *testing.T) {
	client, user := u05Client(t)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"

	client.ActingAs(user).
		Get(base+"/deployment").
		AssertOK().
		AssertInertia("Project/Application/Deployments").
		AssertProp("deployments.count", 6).
		AssertProp("deployments.rows.0.uuid", "u05-deployment-blocked").
		AssertProp("deployments.rows.0.statusLabel", "Blocked").
		AssertProp("deployments.lastPage", 1).
		AssertProp("deployments.statuses.0.value", "status:finished")

	client.ActingAs(user).
		Get(base+"/deployment?search=aaaaaaa1").
		AssertOK().
		AssertProp("deployments.count", 1).
		AssertProp("deployments.rows.0.uuid", "u05-deployment-finished").
		AssertProp("deployments.rows.0.statusLabel", "Success").
		AssertProp("deployments.rows.0.sourceLabel", "Manual").
		AssertProp("deployments.rows.0.duration", "00m 12s")

	client.ActingAs(user).
		Get(base+"/deployment?filters=status%3Aqueued").
		AssertOK().
		AssertProp("deployments.count", 1).
		AssertProp("deployments.rows.0.uuid", "u05-deployment-queued")

	client.ActingAs(user).
		Get(base+"/deployment?filters=source%3Apull-request").
		AssertOK().
		AssertProp("deployments.count", 1).
		AssertProp("deployments.rows.0.pullRequestId", 7).
		AssertProp("deployments.rows.0.sourceLabel", "Webhook · PR #7")

	client.ActingAs(user).
		Get(base+"/deployment?sort=oldest&per_page=2&page=2").
		AssertOK().
		AssertProp("deployments.page", 2).
		AssertProp("deployments.perPage", 2).
		AssertProp("deployments.rows.0.uuid", "u05-deployment-queued")
}

func TestU05TheDeploymentLogsHideSecretsAndTheDebugLines(t *testing.T) {
	client, user := u05Client(t)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"

	client.ActingAs(user).
		Get(base+"/deployment/u05-deployment-failed").
		AssertOK().
		AssertInertia("Project/Application/Deployment").
		AssertProp("deployment.statusLabel", "Failed").
		AssertProp("deployment.debugEnabled", false).
		AssertProp("deployment.canDownloadAllLogs", true).
		AssertProp("deployment.lines.0.command", true).
		AssertProp("deployment.lines.0.line", "docker build -t shop .").
		AssertProp("deployment.lines.1.line", "Cloning into 'shop'...").
		AssertProp("deployment.lines.2.line", "a secret [REDACTED]").
		AssertProp("deployment.lines.3.line", "[REDACTED]").
		AssertProp("deployment.lines.4.line", "after the key").
		AssertPropMissing("deployment.lines.5").
		AssertProp("deployment.lines.2.stderr", true)

	client.ActingAs(user).
		Post(base+"/deployment/u05-deployment-failed/debug", url.Values{}).
		AssertRedirect(base + "/deployment/u05-deployment-failed")

	settings, err := model.Query[models.ApplicationSetting]().WhereEq("application_id", 1).First(client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if !settings.IsDebugEnabled {
		t.Fatal("the debug toggle must enable the debug logs")
	}

	client.ActingAs(user).
		Get(base+"/deployment/u05-deployment-failed").
		AssertOK().
		AssertProp("deployment.debugEnabled", true).
		AssertProp("deployment.lines.5.hidden", true).
		AssertProp("deployment.lines.5.line", "a debug line")

	client.ActingAs(user).
		Get(base + "/deployment/u05-deployment-failed/logs").
		AssertOK().
		AssertSee("[DEBUG] a debug line")
}

func TestU05ACancelledAndForcedDeploymentChangeTheirStatus(t *testing.T) {
	client, user := u05Client(t)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"

	client.ActingAs(user).
		From(base+"/deployment/u05-deployment-queued").
		Post(base+"/deployment/u05-deployment-queued/cancel", url.Values{}).
		AssertRedirect(base + "/deployment/u05-deployment-queued")

	deployment, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("deployment_uuid", "u05-deployment-queued").First(client.Context())
	if err != nil {
		t.Fatalf("load the cancelled deployment: %v", err)
	}
	if deployment.Status != models.DeploymentCancelledByUser || deployment.FinishedAt == nil {
		t.Fatalf("deployment = %q / %v, want a cancelled one with an end time", deployment.Status, deployment.FinishedAt)
	}
	if deployment.Logs == nil || !strings.Contains(*deployment.Logs, "Deployment cancelled by user.") {
		t.Fatalf("logs = %v, want the cancel entry", deployment.Logs)
	}

	client.ActingAs(user).
		From(base+"/deployment/u05-deployment-in-progress").
		Post(base+"/deployment/u05-deployment-in-progress/force-start", url.Values{}).
		AssertRedirect(base + "/deployment/u05-deployment-in-progress")

	if _, err := db.Table("application_deployment_queues").WhereEq("deployment_uuid", "u05-deployment-queued").Update(client.Context(), db.Values{
		"status":      string(models.DeploymentQueued),
		"finished_at": nil,
	}); err != nil {
		t.Fatalf("queue the deployment again: %v", err)
	}
	started := queuetest.New(client)
	client.ActingAs(user).
		From(base+"/deployment/u05-deployment-queued").
		Post(base+"/deployment/u05-deployment-queued/force-start", url.Values{}).
		AssertRedirect(base + "/deployment/u05-deployment-queued")
	started.AssertPushed(func(job queuetest.Job[jobs.ApplicationDeployment]) bool {
		return job.Job.DeploymentQueueID == 3
	})
}

func TestU05ThePreviewsScreenSavesTheSettingsAndTheTemplate(t *testing.T) {
	client, user := u05Client(t)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"
	section := base + "/preview-deployments"

	client.ActingAs(user).
		Get(section).
		AssertOK().
		AssertInertia("Project/Application/Previews").
		AssertProp("settings.isPreviewDeploymentsEnabled", false).
		AssertProp("previews.previews.0.pullRequestId", 7).
		AssertProp("previews.generatedTemplate", "{{pr_id}}.shop.example.com").
		AssertProp("previews.canUpdate", true)

	client.ActingAs(user).
		Post(section+"/toggle", url.Values{}).
		AssertRedirect(section)

	client.ActingAs(user).
		From(section).
		Post(section+"/settings", url.Values{
			"is_preview_deployments_enabled":   {"1"},
			"is_pr_deployments_public_enabled": {"1"},
		}).
		AssertRedirect(section)

	settings, err := model.Query[models.ApplicationSetting]().WhereEq("application_id", 1).First(client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if !settings.IsPreviewDeploymentsEnabled || !settings.IsPrDeploymentsPublicEnabled {
		t.Fatalf("settings = %+v, want both preview switches on", settings)
	}

	client.ActingAs(user).
		From(section).
		Post(section+"/template", url.Values{"preview_url_template": {"  {{pr_id}}-preview.{{domain}}  "}}).
		AssertRedirect(section)
	application, err := model.Query[models.Application]().WhereEq("uuid", "u05-application-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.PreviewURLTemplate != "{{pr_id}}-preview.{{domain}}" {
		t.Fatalf("template = %q, want the trimmed one", application.PreviewURLTemplate)
	}

	client.ActingAs(user).
		From(section).
		Post(section+"/template/reset", url.Values{}).
		AssertRedirect(section)
	application, err = model.Query[models.Application]().WhereEq("uuid", "u05-application-0001").First(client.Context())
	if err != nil {
		t.Fatalf("load the application again: %v", err)
	}
	if application.PreviewURLTemplate != "{{pr_id}}.{{domain}}" {
		t.Fatalf("template = %q, want the default one", application.PreviewURLTemplate)
	}
}

func TestU05APreviewDeploysItsPullRequest(t *testing.T) {
	client, user := u05Client(t)
	queued := queuetest.New(client)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"
	section := base + "/preview-deployments"

	client.ActingAs(user).
		From(section).
		Post(section+"/7/deploy", url.Values{"force_rebuild": {"1"}}).
		AssertRedirectContains("/deployment/")

	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", "1").
		WhereEq("pull_request_id", 7).
		WhereEq("force_rebuild", true).
		Get(client.Context())
	if err != nil {
		t.Fatalf("load the preview deployments: %v", err)
	}
	if len(deployments) != 1 {
		t.Fatalf("deployments = %d, want one preview deployment", len(deployments))
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.ApplicationDeployment]) bool { return true })
}

func TestU05AManualPreviewCreatesThePreviewAndDeploysIt(t *testing.T) {
	client, user := u05Client(t)
	queued := queuetest.New(client)
	base := "/project/u05-project-0001/environment/u05-environment-0002/application/u05-docker-application-0001"
	section := base + "/preview-deployments"

	client.ActingAs(user).
		From(section).
		Post(section+"/manual", url.Values{
			"pull_request_id":           {"42"},
			"docker_registry_image_tag": {"pr_42"},
		}).
		AssertRedirectContains("/deployment/")

	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", 2).
		WhereEq("pull_request_id", 42).
		WhereNull("deleted_at").
		First(client.Context())
	if err != nil {
		t.Fatalf("load the created preview: %v", err)
	}
	if preview.DockerRegistryImageTag == nil || *preview.DockerRegistryImageTag != "pr_42" {
		t.Fatalf("tag = %v, want pr_42", preview.DockerRegistryImageTag)
	}
	if preview.FQDN == nil || *preview.FQDN != "http://42.shop.example.com" {
		t.Fatalf("fqdn = %v, want the generated preview domain", preview.FQDN)
	}
	deployment, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", "2").
		WhereEq("pull_request_id", 42).
		First(client.Context())
	if err != nil {
		t.Fatalf("load the preview deployment: %v", err)
	}
	if deployment.DockerRegistryImageTag == nil || *deployment.DockerRegistryImageTag != "pr_42" {
		t.Fatalf("deployment tag = %v, want pr_42", deployment.DockerRegistryImageTag)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.ApplicationDeployment]) bool { return true })
}

func TestU05APreviewStopsAndDeletes(t *testing.T) {
	client, user := u05Client(t)
	queued := queuetest.New(client)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"
	section := base + "/preview-deployments"

	client.ActingAs(user).
		From(section).
		Post(section+"/7/stop", url.Values{}).
		AssertRedirect(section)
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", 1).
		WhereEq("pull_request_id", 7).
		First(client.Context())
	if err != nil {
		t.Fatalf("load the stopped preview: %v", err)
	}
	if preview.Status != "exited" {
		t.Fatalf("status = %q, want exited", preview.Status)
	}
	audits, err := model.Query[models.AuditEvent]().WhereEq("event", "ui.application.preview_stopped").Count(client.Context())
	if err != nil {
		t.Fatalf("count the audit events: %v", err)
	}
	if audits != 1 {
		t.Fatalf("audit events = %d, want one", audits)
	}

	client.ActingAs(user).
		From(section).
		Post(section+"/7/delete", url.Values{}).
		AssertRedirect(section)
	preview, err = model.Query[models.ApplicationPreview]().
		WhereEq("application_id", 1).
		WhereEq("pull_request_id", 7).
		First(client.Context())
	if err != nil {
		t.Fatalf("load the deleted preview: %v", err)
	}
	if preview.DeletedAt == nil {
		t.Fatal("the preview must be soft deleted")
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.DeleteResource]) bool {
		return job.Job.Kind == "application-preview" && job.Job.ID == preview.ID
	})
}

func TestU05TheRollbackScreenListsTheRegistryImagesAndRollsBack(t *testing.T) {
	client, user := u05Client(t)
	queuetest.New(client)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"
	section := base + "/rollback"

	client.ActingAs(user).
		Get(section).
		AssertOK().
		AssertInertia("Project/Application/Rollback").
		AssertProp("rollback.imagesToKeep", 2).
		AssertProp("rollback.images.0.tag", "aaaaaaa1").
		AssertProp("rollback.images.0.source", "registry").
		AssertProp("rollback.images.0.rollbackable", true).
		AssertProp("rollback.canDeploy", true)

	client.ActingAs(user).
		From(section).
		Post(section+"/settings", url.Values{"docker_images_to_keep": {"4"}}).
		AssertRedirect(section)
	settings, err := model.Query[models.ApplicationSetting]().WhereEq("application_id", 1).First(client.Context())
	if err != nil {
		t.Fatalf("load the settings: %v", err)
	}
	if settings.DockerImagesToKeep != 4 {
		t.Fatalf("images to keep = %d, want 4", settings.DockerImagesToKeep)
	}

	client.ActingAs(user).
		From(section).
		Post(section+"/image", url.Values{"tag": {"aaaaaaa1"}}).
		AssertRedirectContains("/deployment/")
	rollback, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", "1").
		WhereEq("commit", "aaaaaaa1").
		WhereEq("rollback", true).
		First(client.Context())
	if err != nil {
		t.Fatalf("load the rollback deployment: %v", err)
	}
	if rollback.DeploymentUUID == "" {
		t.Fatal("the rollback deployment must have a uuid")
	}
}

func TestU05ADeploymentOfAnotherTeamAndAMemberAreRefused(t *testing.T) {
	client, _ := u05Client(t)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}
	client.ActingAs(&member).
		From(base+"/preview-deployments").
		Post(base+"/preview-deployments/template", url.Values{"preview_url_template": {"{{pr_id}}.{{domain}}"}}).
		AssertForbidden()

	owner, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}
	client.ActingAs(&owner).
		Get("/project/u05-other-project-0001/environment/u05-other-environment-0001/application/u05-other-application-0001/deployment").
		AssertNotFound()
}

func TestU05TheDeployAnywayBypassesTheBlockedImage(t *testing.T) {
	client, user := u05Client(t)
	queuetest.New(client)
	base := "/project/u05-project-0001/environment/u05-environment-0001/application/u05-application-0001"

	client.ActingAs(user).
		From(base+"/deployment/u05-deployment-blocked").
		Post(base+"/deployment/u05-deployment-blocked/deploy-anyway", url.Values{}).
		AssertRedirectContains("/deployment/")

	bypassed, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", "1").
		WhereNotNull("scan_gate_bypassed_by").
		Get(client.Context())
	if err != nil {
		t.Fatalf("load the bypassed deployment: %v", err)
	}
	if len(bypassed) != 1 {
		t.Fatalf("bypassed deployments = %d, want one", len(bypassed))
	}
	if bypassed[0].ScanGateBypassedBy == nil || *bypassed[0].ScanGateBypassedBy != user.ID {
		t.Fatalf("bypassed by = %v, want the owner", bypassed[0].ScanGateBypassedBy)
	}
}

func containsText(value, wanted string) bool {
	return strings.Contains(value, wanted)
}

func u05Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u05Database(t),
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
	u05Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u05Database creates the U-05 database from the PHP schema and clears it.
func u05Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the deployment tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u05")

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
	for _, table := range u05Tables {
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

// u05Seed writes the root team with an owner and a member, a Git application,
// a Docker Image application, a second team, the localhost server, six
// deployments, a preview, and a locked environment variable.
func u05Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u05Password), 4)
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
		{"id": 2, "name": "Alex Member", "email": "alex@example.com", "password": hashed, "current_team_id": 0},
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
		{"team_id": 0, "user_id": 2, "role": "member", "created_at": now, "updated_at": now},
	} {
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	for _, project := range []db.Values{
		{"id": 1, "uuid": "u05-project-0001", "name": "Store", "team_id": 0, "created_at": now, "updated_at": now},
		{"id": 2, "uuid": "u05-other-project-0001", "name": "Other Store", "team_id": 1, "created_at": now, "updated_at": now},
	} {
		if err := db.Table("projects").Insert(ctx, project); err != nil {
			t.Fatalf("seed project %v: %v", project["id"], err)
		}
	}
	if err := db.Table("project_settings").Insert(ctx, db.Values{"id": 1, "project_id": 1}); err != nil {
		t.Fatalf("seed the project settings: %v", err)
	}
	for _, environment := range []db.Values{
		{"id": 1, "uuid": "u05-environment-0001", "name": "production", "project_id": 1},
		{"id": 2, "uuid": "u05-environment-0002", "name": "production", "project_id": 1},
		{"id": 3, "uuid": "u05-other-environment-0001", "name": "production", "project_id": 2},
	} {
		if err := db.Table("environments").Insert(ctx, environment); err != nil {
			t.Fatalf("seed environment %v: %v", environment["id"], err)
		}
	}

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u05-server-0001", "name": "localhost", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
	}); err != nil {
		t.Fatalf("seed the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 1, "is_reachable": false, "is_usable": false, "server_timezone": "UTC",
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id": 1, "uuid": "u05-destination-0001", "name": "coolify", "network": "coolify",
		"server_id": 1, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the destination: %v", err)
	}

	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u05-application-0001", "name": "Shop", "git_repository": "coollabsio/shop",
		"git_branch": "main", "git_commit_sha": "HEAD", "build_pack": "railpack",
		"environment_id": 1, "destination_id": 1, "destination_type": models.StandaloneDockerMorphName,
		"status": "running", "fqdn": "http://shop.example.com",
		"docker_registry_image_name": "registry.example.com/team/shop",
		"preview_url_template":       "{{pr_id}}.{{domain}}",
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{
		"id": 1, "application_id": 1, "docker_images_to_keep": 2,
	}); err != nil {
		t.Fatalf("seed the application settings: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 2, "uuid": "u05-docker-application-0001", "name": "Image", "build_pack": "dockerimage",
		"git_repository": "registry.example.com/team/image", "git_branch": "main", "git_commit_sha": "HEAD",
		"environment_id": 2, "destination_id": 1, "destination_type": models.StandaloneDockerMorphName,
		"fqdn": "http://shop.example.com", "docker_registry_image_name": "registry.example.com/team/image",
		"preview_url_template": "{{pr_id}}.{{domain}}",
	}); err != nil {
		t.Fatalf("seed the Docker Image application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{"id": 2, "application_id": 2}); err != nil {
		t.Fatalf("seed the Docker Image settings: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 3, "uuid": "u05-other-application-0001", "name": "Other Shop", "git_repository": "other/shop",
		"git_branch": "main", "git_commit_sha": "HEAD",
		"build_pack": "railpack", "environment_id": 3, "destination_id": 1,
		"destination_type": models.StandaloneDockerMorphName,
	}); err != nil {
		t.Fatalf("seed the other application: %v", err)
	}

	logs := u05FailureLogs(t)
	for _, deployment := range []db.Values{
		{
			"id": 1, "application_id": "1", "deployment_uuid": "u05-deployment-finished", "status": "finished",
			"commit": "aaaaaaa1", "commit_message": "Ship the store\nwith two lines", "server_id": 1, "server_name": "localhost",
			"created_at": now.Add(-3 * time.Hour), "updated_at": now.Add(-3 * time.Hour), "finished_at": now.Add(-3*time.Hour + 12*time.Second),
		},
		{
			"id": 2, "application_id": "1", "deployment_uuid": "u05-deployment-failed", "status": "failed",
			"commit": "bbbbbbb2", "commit_message": "Break the build", "server_id": 1, "server_name": "localhost",
			"created_at": now.Add(-2 * time.Hour), "updated_at": now.Add(-2 * time.Hour), "finished_at": now.Add(-2 * time.Hour),
			"logs": logs,
		},
		{
			"id": 3, "application_id": "1", "deployment_uuid": "u05-deployment-queued", "status": "queued",
			"commit": "ccccccc3", "server_id": nil, "created_at": now.Add(-time.Hour), "updated_at": now.Add(-time.Hour),
		},
		{
			"id": 4, "application_id": "1", "deployment_uuid": "u05-deployment-in-progress", "status": "in_progress",
			"commit": "ddddddd4", "server_id": 1, "server_name": "localhost",
			"created_at": now.Add(-30 * time.Minute), "updated_at": now.Add(-30 * time.Minute),
		},
		{
			"id": 5, "application_id": "1", "deployment_uuid": "u05-deployment-preview", "status": "finished",
			"commit": "eeeeeee5", "pull_request_id": 7, "is_webhook": true, "server_id": 1, "server_name": "localhost",
			"created_at": now.Add(-20 * time.Minute), "updated_at": now.Add(-20 * time.Minute), "finished_at": now.Add(-20 * time.Minute),
		},
		{
			"id": 9, "application_id": "1", "deployment_uuid": "u05-deployment-blocked", "status": "failed",
			"commit": "fffffff6", "server_id": 1, "server_name": "localhost",
			"created_at": now.Add(-10 * time.Minute), "updated_at": now.Add(-10 * time.Minute), "finished_at": now.Add(-10 * time.Minute),
			"scan_gate_result": `{"blocked":true,"repo_digest":"sha256:abc","severity":"critical"}`,
		},
	} {
		if err := db.Table("application_deployment_queues").Insert(ctx, deployment); err != nil {
			t.Fatalf("seed deployment %v: %v", deployment["id"], err)
		}
	}

	preview := models.ApplicationPreview{
		ApplicationID:      1,
		PullRequestID:      7,
		PullRequestHtmlURL: "https://github.com/coollabsio/shop/pull/7",
		FQDN:               u05StringPointer("http://7.shop.example.com"),
		Status:             "running",
	}
	if err := model.Create(ctx, &preview); err != nil {
		t.Fatalf("seed the preview: %v", err)
	}

	applicationType := models.ApplicationMorphName
	applicationID := int64(1)
	secret := models.EnvironmentVariable{
		Key:              "SECRET_TOKEN",
		Value:            &crypt.Encrypted[string]{Value: "supersecretvalue"},
		IsShownOnce:      true,
		ResourceableType: &applicationType,
		ResourceableID:   &applicationID,
	}
	if err := model.Create(ctx, &secret); err != nil {
		t.Fatalf("seed the environment variable: %v", err)
	}

	u05ResetSequences(t, ctx)
}

func u05StringPointer(value string) *string {
	return &value
}

// u05FailureLogs is the stored log of the failed deployment: a command, a
// locked secret, a hidden debug line, and a private key block.
func u05FailureLogs(t *testing.T) string {
	t.Helper()

	timestamp := "2026-01-02T03:04:05.000000Z"
	entries := []map[string]any{
		{"command": "docker build -t shop .", "output": "Cloning into 'shop'...", "type": "stdout", "timestamp": timestamp, "hidden": false, "batch": 1, "order": 1},
		{"command": nil, "output": "a secret supersecretvalue", "type": "stderr", "timestamp": timestamp, "hidden": false, "batch": 1, "order": 2},
		{"command": nil, "output": "-----BEGIN OPENSSH PRIVATE KEY-----\nKEYDATA\n-----END OPENSSH PRIVATE KEY-----\nafter the key", "type": "stdout", "timestamp": timestamp, "hidden": false, "batch": 1, "order": 3},
		{"command": nil, "output": "a debug line", "type": "stdout", "timestamp": timestamp, "hidden": true, "batch": 1, "order": 4},
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		t.Fatalf("encode the logs: %v", err)
	}

	return string(encoded)
}

// u05ResetSequences moves every identity past the explicit ids of the seed.
func u05ResetSequences(t *testing.T, ctx context.Context) {
	t.Helper()

	for _, table := range u05Tables {
		if _, err := db.Select[int](ctx, "select setval(pg_get_serial_sequence('public."+table+"', 'id'), greatest(coalesce((select max(id) from public."+table+"), 1), 1))"); err != nil {
			t.Fatalf("reset the id sequence of %s: %v", table, err)
		}
	}
}
