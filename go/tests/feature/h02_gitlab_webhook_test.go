package feature_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/str"
	"go.laravel.com/webtest"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

const (
	h02GitlabToken = "h02-gitlab-token"
	h02SystemSha   = "da1560886d4f094c3e6c9ef40349f7d38b5d27d7"
)

type h02ApplicationFixture struct {
	Source      models.GitlabApp
	Application models.Application
	Server      models.Server
}

func TestH02GitlabSystemHookPushQueuesDeployment(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)

	payload := h02DocumentedSystemHookPush(15)
	res := h02Post(client, "/webhooks/source/gitlab/events", "System Hook", h02GitlabToken, payload).AssertOK()

	var body []map[string]any
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if len(body) != 1 || body[0]["application"] != fixture.Application.Name || body[0]["status"] != "queued" {
		t.Fatalf("body = %s", res.Body)
	}

	deployments, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(fixture.Application.ID)).
		Get[models.ApplicationDeploymentQueue](ctx)
	if err != nil {
		t.Fatalf("read the deployments: %v", err)
	}
	if len(deployments) != 1 || deployments[0].Commit != h02SystemSha || deployments[0].Status != models.DeploymentInProgress || !deployments[0].IsWebhook {
		t.Fatalf("deployments = %+v", deployments)
	}
}

func TestH02GitlabPushIgnoresAnotherBranchOrProject(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)

	h02Post(client, "/webhooks/source/gitlab/events", "System Hook", h02GitlabToken, h02DocumentedSystemHookPush(15, "refs/heads/develop")).AssertOK()
	h02Post(client, "/webhooks/source/gitlab/events", "System Hook", h02GitlabToken, h02DocumentedSystemHookPush(99)).AssertOK()

	count := h02DeploymentCount(t, ctx, fixture.Application.ID)
	if count != 0 {
		t.Fatalf("queued %d deployments", count)
	}
}

func TestH02GitlabWebhookTokenOnlyDeploysItsOwnSource(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)
	other := h02FixtureWith(t, ctx, "other-gitlab-token", "Acme", "Other")

	h02Post(client, "/webhooks/source/gitlab/events", "System Hook", h02GitlabToken, h02DocumentedSystemHookPush(15)).AssertOK()

	if h02DeploymentCount(t, ctx, fixture.Application.ID) != 1 {
		t.Fatal("the source did not deploy its application")
	}
	if h02DeploymentCount(t, ctx, other.Application.ID) != 0 {
		t.Fatal("the token deployed another source's application")
	}
}

func TestH02GitlabWebhookRejectsMissingOrInvalidToken(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)
	payload := h02DocumentedSystemHookPush(15)

	h02Post(client, "/webhooks/source/gitlab/events", "System Hook", "", payload).AssertUnauthorized()
	h02Post(client, "/webhooks/source/gitlab/events", "System Hook", "wrong-token", payload).AssertUnauthorized()

	if h02DeploymentCount(t, ctx, fixture.Application.ID) != 0 {
		t.Fatal("a rejected delivery queued a deployment")
	}
}

func TestH02GitlabMergeRequestCreatesPreviewAndQueues(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)

	h02Post(client, "/webhooks/source/gitlab/events", "System Hook", h02GitlabToken, h02MergeRequestPayload("open")).AssertOK()

	previews, err := db.Table("application_previews").
		WhereEq("application_id", fixture.Application.ID).
		Get[models.ApplicationPreview](ctx)
	if err != nil {
		t.Fatalf("read the previews: %v", err)
	}
	if len(previews) != 1 || previews[0].PullRequestID != 1 || previews[0].GitType == nil || *previews[0].GitType != "gitlab" {
		t.Fatalf("previews = %+v", previews)
	}
	if previews[0].FQDN == nil || *previews[0].FQDN != "http://1.h02.example.com" {
		t.Fatalf("preview fqdn = %v", previews[0].FQDN)
	}

	deployments := h02Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].PullRequestID != 1 {
		t.Fatalf("deployments = %+v", deployments)
	}
}

func TestH02GitlabClosedMergeRequestCancelsPreviewDeployments(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)
	gitType := "gitlab"
	preview := models.ApplicationPreview{
		ApplicationID:      fixture.Application.ID,
		PullRequestID:      1,
		PullRequestHtmlURL: "https://gitlab.example.com/acme/app/-/merge_requests/1",
		GitType:            &gitType,
	}
	if err := model.Create(ctx, &preview); err != nil {
		t.Fatalf("create the preview: %v", err)
	}
	deployment := models.ApplicationDeploymentQueue{
		ApplicationID:  fmt.Sprint(fixture.Application.ID),
		DeploymentUUID: "h02-preview-deployment",
		PullRequestID:  1,
		Commit:         h02SystemSha,
		Status:         models.DeploymentQueued,
		IsWebhook:      true,
	}
	if err := model.Create(ctx, &deployment); err != nil {
		t.Fatalf("create the preview deployment: %v", err)
	}

	res := h02Post(client, "/webhooks/source/gitlab/events", "System Hook", h02GitlabToken, h02MergeRequestPayload("close")).AssertOK()
	if !strings.Contains(res.Body, "Preview deployment closed.") {
		t.Fatalf("body = %s", res.Body)
	}

	stored := h02Deployments(t, ctx, fixture.Application.ID)
	if len(stored) != 1 || stored[0].Status != models.DeploymentCancelledByUser {
		t.Fatalf("deployments = %+v", stored)
	}
}

func TestH02GitlabIgnoresAnEventItDoesNotHandle(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)

	payload := map[string]any{"event_name": "project_create", "project_id": 15}
	res := h02Post(client, "/webhooks/source/gitlab/events", "System Hook", h02GitlabToken, payload).AssertOK()

	var body map[string]any
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if body["status"] != "failed" || body["message"] != "Event not allowed. Only push and merge_request events are allowed." {
		t.Fatalf("body = %s", res.Body)
	}
	if h02DeploymentCount(t, ctx, fixture.Application.ID) != 0 {
		t.Fatal("an ignored event queued a deployment")
	}
}

func TestH02GitlabManualWebhookDeploysTheMatchingRepository(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)
	secret := h02ManualSecret(t, ctx, fixture.Application.ID)

	payload := h02ManualPushPayload("acme/app", "main")
	h02Post(client, "/webhooks/source/gitlab/events/manual", "Push Hook", secret, payload).AssertOK()
	if h02DeploymentCount(t, ctx, fixture.Application.ID) != 1 {
		t.Fatal("a valid manual delivery did not deploy")
	}

	client, ctx = h02App(t)
	fixture = h02Fixture(t, ctx)
	secret = h02ManualSecret(t, ctx, fixture.Application.ID)
	res := h02Post(client, "/webhooks/source/gitlab/events/manual", "Push Hook", "wrong-secret", h02ManualPushPayload("acme/app", "main")).AssertOK()
	if !strings.Contains(res.Body, "No matching application or invalid signature.") {
		t.Fatalf("body = %s", res.Body)
	}
	if h02DeploymentCount(t, ctx, fixture.Application.ID) != 0 {
		t.Fatal("an invalid manual secret deployed")
	}
}

func TestH02GitlabPushWithSkipMarkerQueuesNothing(t *testing.T) {
	client, ctx := h02App(t)
	fixture := h02Fixture(t, ctx)
	payload := h02DocumentedSystemHookPush(15)
	commits := payload["commits"].([]any)
	commits[0].(map[string]any)["message"] = "Fix things [skip ci]"

	res := h02Post(client, "/webhooks/source/gitlab/events", "System Hook", h02GitlabToken, payload).AssertOK()
	if !strings.Contains(res.Body, "All commits contain [skip cd] or [skip ci].") {
		t.Fatalf("body = %s", res.Body)
	}
	if h02DeploymentCount(t, ctx, fixture.Application.ID) != 0 {
		t.Fatal("a skip marker still queued a deployment")
	}
}

// h02App starts the application on its own database, named after this task.
func h02App(t *testing.T) (*laraveltest.Client, context.Context) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_URL":           "http://localhost:8000",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      h02PrepareDatabase(t),
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SELF_HOSTED":       "true",
		"SESSION_DRIVER":    "memory",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}))

	// The admission dispatches the deployment job; E-01b runs it on the queue
	// instead of inside the webhook request.
	queuetest.New(client)

	return client, client.Context()
}

func h02PrepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the GitLab webhook tests")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_h02")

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
	for _, table := range h02Tables {
		exists, err := db.Select[int](ctx, "select 1 from pg_tables where schemaname = 'public' and tablename = ?", table)
		if err != nil {
			t.Fatalf("look for %s: %v", table, err)
		}
		if len(exists) == 0 {
			ddl, err := h02CreateTableSQL(string(dump), table)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, ddl); err != nil {
				t.Fatalf("create %s: %v", table, err)
			}
			if _, err := db.Exec(ctx, "alter table public."+table+" alter column id add generated by default as identity"); err != nil {
				t.Fatalf("add the identity of %s: %v", table, err)
			}
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

var h02Tables = []string{
	"application_deployment_queues",
	"application_previews",
	"application_settings",
	"applications",
	"audit_events",
	"environments",
	"gitlab_apps",
	"projects",
	"server_settings",
	"servers",
	"standalone_dockers",
	"teams",
}

func h02CreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n)")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}
	semicolon := strings.Index(rest[end:], ";")
	if semicolon < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no terminator", table)
	}

	return rest[:end+semicolon+1], nil
}

// h02Fixture seeds one team, project, environment, server, source, and
// application that tracks project 15 on branch main.
func h02Fixture(t *testing.T, ctx context.Context) h02ApplicationFixture {
	t.Helper()

	return h02FixtureWith(t, ctx, h02GitlabToken, "Acme", "App")
}

func h02FixtureWith(t *testing.T, ctx context.Context, token, owner, repository string) h02ApplicationFixture {
	t.Helper()

	team := h02Insert[models.Team](t, ctx, "teams", db.Values{"name": "Team h02 " + token})
	project := h02Insert[models.Project](t, ctx, "projects", db.Values{
		"uuid":    h02PublicID(),
		"name":    "Project h02",
		"team_id": team.ID,
	})
	environment := h02Insert[models.Environment](t, ctx, "environments", db.Values{
		"uuid":       h02PublicID(),
		"name":       "production",
		"project_id": project.ID,
	})
	server := h02Insert[models.Server](t, ctx, "servers", db.Values{
		"uuid":           "h02-server-" + token,
		"name":           "Server h02",
		"ip":             "10.0.0.5",
		"team_id":        team.ID,
		"private_key_id": 1,
	})
	h02Insert[models.ServerSetting](t, ctx, "server_settings", db.Values{
		"server_id":              server.ID,
		"is_reachable":           true,
		"is_usable":              true,
		"force_disabled":         false,
		"deployment_queue_limit": 25,
	})
	destination := h02Insert[models.StandaloneDocker](t, ctx, "standalone_dockers", db.Values{
		"uuid":      h02PublicID(),
		"name":      "coolify",
		"network":   "coolify",
		"server_id": server.ID,
	})

	source := models.GitlabApp{
		Name:     "GitLab h02 " + token,
		APIURL:   "https://gitlab.example.com/api/v4",
		HTMLURL:  "https://gitlab.example.com",
		TeamID:   team.ID,
		IsPublic: false,
	}
	source.WebhookTokenRaw = &token
	if err := model.Create(ctx, &source); err != nil {
		t.Fatalf("create the GitLab source: %v", err)
	}

	gitBranch := "main"
	gitRepository := "git@gitlab.example.com:" + owner + "/" + strings.ToLower(repository) + ".git"
	buildPack := models.BuildPackNixpacks
	destinationType := `App\Models\StandaloneDocker`
	sourceType := `App\Models\GitlabApp`
	projectID := int32(15)
	fqdn := "http://h02.example.com"
	application := models.Application{
		Name:                "App h02 " + repository,
		GitRepository:       gitRepository,
		GitBranch:           gitBranch,
		BuildPack:           buildPack,
		EnvironmentID:       environment.ID,
		DestinationID:       &destination.ID,
		DestinationType:     &destinationType,
		SourceID:            &source.ID,
		SourceType:          &sourceType,
		RepositoryProjectID: &projectID,
		FQDN:                &fqdn,
	}
	if err := model.Create(ctx, &application); err != nil {
		t.Fatalf("create the application: %v", err)
	}
	h02Insert[models.ApplicationSetting](t, ctx, "application_settings", db.Values{
		"application_id":                            application.ID,
		"is_auto_deploy_enabled":                    true,
		"is_preview_deployments_enabled":            true,
		"is_auto_cancel_queued_deployments_enabled": true,
	})

	loaded, err := model.Query[models.Application]().With("settings").Find(ctx, application.ID)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}

	return h02ApplicationFixture{Source: source, Application: loaded, Server: server}
}

func h02Insert[T any](t *testing.T, ctx context.Context, table string, values db.Values) T {
	t.Helper()

	row, err := db.Table(table).InsertReturning[T](ctx, values)
	if err != nil {
		t.Fatalf("insert %s: %v", table, err)
	}

	return row
}

func h02Post(client *laraveltest.Client, path, event, token string, payload map[string]any) *webtest.Response {
	body, _ := json.Marshal(payload)
	request := client.WithHeader("X-Gitlab-Event", event)
	if token != "" {
		request = request.WithHeader("X-Gitlab-Token", token)
	}

	return request.PostBody(path, "application/json", body)
}

func h02ManualSecret(t *testing.T, ctx context.Context, applicationID int64) string {
	t.Helper()

	application, err := model.Query[models.Application]().Find(ctx, applicationID)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.ManualWebhookSecretGitlab == nil {
		t.Fatal("the application has no manual webhook secret")
	}

	return application.ManualWebhookSecretGitlab.Value
}

func h02DeploymentCount(t *testing.T, ctx context.Context, applicationID int64) int {
	t.Helper()

	count, err := db.Table("application_deployment_queues").WhereEq("application_id", fmt.Sprint(applicationID)).Count(ctx)
	if err != nil {
		t.Fatalf("count the deployments: %v", err)
	}

	return count
}

func h02Deployments(t *testing.T, ctx context.Context, applicationID int64) []models.ApplicationDeploymentQueue {
	t.Helper()

	deployments, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(applicationID)).
		Get[models.ApplicationDeploymentQueue](ctx)
	if err != nil {
		t.Fatalf("read the deployments: %v", err)
	}

	return deployments
}

func h02DocumentedSystemHookPush(projectID int32, ref ...string) map[string]any {
	branch := "refs/heads/main"
	if len(ref) > 0 {
		branch = ref[0]
	}

	return map[string]any{
		"event_name": "push",
		"before":     "95790bf891e76fee5e1747ab589903a6a1f80f22",
		"after":      h02SystemSha,
		"ref":        branch,
		"project_id": projectID,
		"project": map[string]any{
			"name":                "App",
			"path_with_namespace": "acme/app",
			"default_branch":      "main",
		},
		"commits": []any{map[string]any{
			"id":       h02SystemSha,
			"message":  "Add simple search to projects in public area",
			"added":    []any{"app.php"},
			"modified": []any{},
			"removed":  []any{},
		}},
		"total_commits_count": 1,
	}
}

func h02MergeRequestPayload(action string) map[string]any {
	return map[string]any{
		"object_kind": "merge_request",
		"project": map[string]any{
			"id":                  15,
			"path_with_namespace": "acme/app",
		},
		"object_attributes": map[string]any{
			"action":            action,
			"iid":               1,
			"url":               "https://gitlab.example.com/acme/app/-/merge_requests/1",
			"title":             "MS-Viewport",
			"source_branch":     "ms-viewport",
			"target_branch":     "main",
			"source_project_id": 15,
			"target_project_id": 15,
			"last_commit": map[string]any{
				"id":      h02SystemSha,
				"message": "Fix viewport",
			},
		},
	}
}

func h02ManualPushPayload(repository, branch string) map[string]any {
	return map[string]any{
		"object_kind": "push",
		"ref":         "refs/heads/" + branch,
		"project": map[string]any{
			"path_with_namespace": repository,
		},
		"after":   h02SystemSha,
		"commits": []any{},
	}
}

func h02PublicID() string {
	return strings.ToLower(str.Random(24))
}
