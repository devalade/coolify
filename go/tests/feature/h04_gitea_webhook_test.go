package feature_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	"go.laravel.com/crypt"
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
	h04Path         = "/webhooks/source/gitea/events"
	h04ManualPath   = "/webhooks/source/gitea/events/manual"
	h04SourceSecret = "h04-gitea-source-secret-0123456789abcdef"
	h04ManualSecret = "h04-gitea-manual-secret-0123456789abcdef"
	h04PushSha      = "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"
	h04Repository   = "acme/app"
	h04RepositoryID = 42
	h04NeutralBody  = "No matching application or invalid signature."
)

type h04Fixture struct {
	Application models.Application
}

func TestH04GiteaPushQueuesDeployment(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)

	body := h04Encode(t, h04PushPayload(h04Repository, h04RepositoryID, "main", "Add search"))
	res := h04PostNormal(client, "push", h04Signature(body, h04SourceSecret), body).AssertOK()

	var answer []map[string]any
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if len(answer) != 1 || answer[0]["application"] != fixture.Application.Name || answer[0]["status"] != "queued" || answer[0]["message"] != "Deployment queued." {
		t.Fatalf("body = %s", res.Body)
	}

	deployments := h04Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].Commit != h04PushSha || deployments[0].Status != models.DeploymentInProgress || !deployments[0].IsWebhook {
		t.Fatalf("deployments = %+v", deployments)
	}
}

func TestH04GiteaWrongSignatureIsRejected(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)
	body := h04Encode(t, h04PushPayload(h04Repository, h04RepositoryID, "main", "Add search"))

	res := h04PostNormal(client, "push", "", body).AssertUnauthorized()
	if !strings.Contains(res.Body, "Missing webhook signature.") {
		t.Fatalf("body without a signature = %s", res.Body)
	}

	res = h04PostNormal(client, "push", h04Signature(body, "another-secret"), body).AssertUnauthorized()
	if !strings.Contains(res.Body, "Invalid webhook signature.") {
		t.Fatalf("body with a wrong signature = %s", res.Body)
	}

	if count := h04DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("a rejected delivery queued %d deployments", count)
	}
}

func TestH04GiteaPingAnswersPongWithoutADeployment(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)

	// Forgejo sends X-Forgejo-Event instead of X-Gitea-Event.
	res := client.WithHeader("X-Forgejo-Event", "ping").PostBody(h04Path, "application/json", []byte("{}")).AssertOK()
	if strings.TrimSpace(res.Body) != "pong" {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h04DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("a ping queued %d deployments", count)
	}
}

func TestH04GiteaPushForAnotherEventRepositoryOrBranchQueuesNothing(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)

	res := h04PostNormal(client, "issues", "", h04Encode(t, map[string]any{})).AssertOK()
	if !strings.Contains(res.Body, "Event not allowed. Only push and pull_request events are allowed.") {
		t.Fatalf("body = %s", res.Body)
	}

	body := h04Encode(t, h04PushPayload(h04Repository, 99, "main", "Add search"))
	h04PostNormal(client, "push", h04Signature(body, h04SourceSecret), body).AssertOK()

	body = h04Encode(t, h04PushPayload(h04Repository, h04RepositoryID, "develop", "Add search"))
	if res := h04PostNormal(client, "push", h04Signature(body, h04SourceSecret), body).AssertOK(); strings.TrimSpace(res.Body) != "[]" {
		t.Fatalf("body of another branch = %s", res.Body)
	}

	if count := h04DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("an ignored delivery queued %d deployments", count)
	}
}

func TestH04GiteaPullRequestCreatedCreatesPreviewAndQueues(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)
	body := h04Encode(t, h04PullRequestPayload("opened", 7))

	res := h04PostNormal(client, "pull_request", h04Signature(body, h04SourceSecret), body).AssertOK()
	if !strings.Contains(res.Body, "Deployment queued.") {
		t.Fatalf("body = %s", res.Body)
	}

	previews, err := db.Table("application_previews").
		WhereEq("application_id", fixture.Application.ID).
		Get[models.ApplicationPreview](ctx)
	if err != nil {
		t.Fatalf("read the previews: %v", err)
	}
	if len(previews) != 1 || previews[0].PullRequestID != 7 || previews[0].GitType == nil || *previews[0].GitType != "gitea" {
		t.Fatalf("previews = %+v", previews)
	}
	if previews[0].FQDN == nil || *previews[0].FQDN != "http://7.h04.example.com" {
		t.Fatalf("preview fqdn = %v", previews[0].FQDN)
	}

	deployments := h04Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].PullRequestID != 7 || deployments[0].GitType == nil || *deployments[0].GitType != "gitea" {
		t.Fatalf("deployments = %+v", deployments)
	}
}

func TestH04GiteaClosedPullRequestClosesPreview(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)
	gitType := "gitea"
	preview := models.ApplicationPreview{
		ApplicationID:      fixture.Application.ID,
		PullRequestID:      7,
		PullRequestHtmlURL: "https://gitea.example.com/acme/app/pulls/7",
		GitType:            &gitType,
	}
	if err := model.Create(ctx, &preview); err != nil {
		t.Fatalf("create the preview: %v", err)
	}
	deployment := models.ApplicationDeploymentQueue{
		ApplicationID:  fmt.Sprint(fixture.Application.ID),
		DeploymentUUID: "h04-preview-deployment",
		PullRequestID:  7,
		Commit:         h04PushSha,
		Status:         models.DeploymentQueued,
		IsWebhook:      true,
	}
	if err := model.Create(ctx, &deployment); err != nil {
		t.Fatalf("create the preview deployment: %v", err)
	}

	body := h04Encode(t, h04PullRequestPayload("closed", 7))
	res := h04PostNormal(client, "pull_request", h04Signature(body, h04SourceSecret), body).AssertOK()
	if !strings.Contains(res.Body, "Preview deployment closed.") {
		t.Fatalf("body = %s", res.Body)
	}

	stored := h04Deployments(t, ctx, fixture.Application.ID)
	if len(stored) != 1 || stored[0].Status != models.DeploymentCancelledByUser {
		t.Fatalf("deployments = %+v", stored)
	}
}

func TestH04GiteaManualPushDeploysTheMatchingRepository(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)
	body := h04Encode(t, h04PushPayload(h04Repository, h04RepositoryID, "main", "Add search"))

	res := h04PostManual(client, "push", "sha256="+h04Signature(body, h04ManualSecret), body).AssertOK()
	if !strings.Contains(res.Body, "Deployment queued.") || !strings.Contains(res.Body, fixture.Application.UUID) {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h04DeploymentCount(t, ctx, fixture.Application.ID); count != 1 {
		t.Fatalf("a valid manual delivery queued %d deployments", count)
	}
}

func TestH04GiteaManualWrongSignatureIsRefused(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)
	body := h04Encode(t, h04PushPayload(h04Repository, h04RepositoryID, "main", "Add search"))

	res := h04PostManual(client, "push", "sha256="+h04Signature(body, "another-secret"), body).AssertOK()
	if !strings.Contains(res.Body, h04NeutralBody) {
		t.Fatalf("body = %s", res.Body)
	}

	res = h04PostManual(client, "push", "", body).AssertOK()
	if !strings.Contains(res.Body, h04NeutralBody) {
		t.Fatalf("body without a signature = %s", res.Body)
	}

	if count := h04DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("a refused delivery queued %d deployments", count)
	}
}

func TestH04GiteaManualPullRequestQueuesPreview(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)
	body := h04Encode(t, h04PullRequestPayload("opened", 7))

	res := h04PostManual(client, "pull_request", "sha256="+h04Signature(body, h04ManualSecret), body).AssertOK()
	if !strings.Contains(res.Body, "Preview deployment queued.") {
		t.Fatalf("body = %s", res.Body)
	}

	previews, err := db.Table("application_previews").
		WhereEq("application_id", fixture.Application.ID).
		Get[models.ApplicationPreview](ctx)
	if err != nil {
		t.Fatalf("read the previews: %v", err)
	}
	if len(previews) != 1 || previews[0].PullRequestID != 7 || previews[0].GitType == nil || *previews[0].GitType != "gitea" {
		t.Fatalf("previews = %+v", previews)
	}

	deployments := h04Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].PullRequestID != 7 || deployments[0].GitType == nil || *deployments[0].GitType != "gitea" {
		t.Fatalf("deployments = %+v", deployments)
	}
}

func TestH04GiteaManualPushWithASkipMarkerQueuesNothing(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)
	body := h04Encode(t, h04PushPayload(h04Repository, h04RepositoryID, "main", "Fix things [skip ci]"))

	res := h04PostManual(client, "push", "sha256="+h04Signature(body, h04ManualSecret), body).AssertOK()
	if !strings.Contains(res.Body, "All commits contain [skip cd] or [skip ci]. Skipping deployment.") {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h04DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("a skip marker queued %d deployments", count)
	}
}

func TestH04GiteaManualPushReadsAFormPayload(t *testing.T) {
	client, ctx := h04App(t)
	fixture := h04Seed(t, ctx)
	payload := h04Encode(t, h04PushPayload(h04Repository, h04RepositoryID, "main", "Add search"))
	body := []byte("payload=" + url.QueryEscape(string(payload)))

	res := client.
		WithHeader("X-Gitea-Event", "push").
		WithHeader("X-Hub-Signature-256", "sha256="+h04Signature(body, h04ManualSecret)).
		PostBody(h04ManualPath, "application/x-www-form-urlencoded", body).
		AssertOK()
	if !strings.Contains(res.Body, "Deployment queued.") {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h04DeploymentCount(t, ctx, fixture.Application.ID); count != 1 {
		t.Fatalf("a form delivery queued %d deployments", count)
	}
}

// h04App starts the application on its own database, named after this task.
func h04App(t *testing.T) (*laraveltest.Client, context.Context) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_URL":           "http://localhost:8000",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      h04PrepareDatabase(t),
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

func h04PrepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the Gitea webhook tests")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_h04")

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
	for _, table := range h04Tables {
		exists, err := db.Select[int](ctx, "select 1 from pg_tables where schemaname = 'public' and tablename = ?", table)
		if err != nil {
			t.Fatalf("look for %s: %v", table, err)
		}
		if len(exists) == 0 {
			ddl, err := h04CreateTableSQL(string(dump), table)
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

var h04Tables = []string{
	"application_deployment_queues",
	"application_previews",
	"application_settings",
	"applications",
	"audit_events",
	"environments",
	"gitea_apps",
	"projects",
	"server_settings",
	"servers",
	"standalone_dockers",
	"teams",
}

func h04CreateTableSQL(dump, table string) (string, error) {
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

// h04Seed inserts one Gitea source and an application that tracks acme/app
// (repository 42) on branch main, with known webhook secrets.
func h04Seed(t *testing.T, ctx context.Context) h04Fixture {
	t.Helper()

	team := h04Insert[models.Team](t, ctx, "teams", db.Values{"name": "Team h04"})
	project := h04Insert[models.Project](t, ctx, "projects", db.Values{
		"uuid":    h04PublicID(),
		"name":    "Project h04",
		"team_id": team.ID,
	})
	environment := h04Insert[models.Environment](t, ctx, "environments", db.Values{
		"uuid":       h04PublicID(),
		"name":       "production",
		"project_id": project.ID,
	})
	server := h04Insert[models.Server](t, ctx, "servers", db.Values{
		"uuid":           "h04-server",
		"name":           "Server h04",
		"ip":             "10.0.0.4",
		"team_id":        team.ID,
		"private_key_id": 1,
	})
	h04Insert[models.ServerSetting](t, ctx, "server_settings", db.Values{
		"server_id":              server.ID,
		"is_reachable":           true,
		"is_usable":              true,
		"force_disabled":         false,
		"deployment_queue_limit": 25,
	})
	destination := h04Insert[models.StandaloneDocker](t, ctx, "standalone_dockers", db.Values{
		"uuid":      h04PublicID(),
		"name":      "coolify",
		"network":   "coolify",
		"server_id": server.ID,
	})

	source := models.GiteaApp{
		Name:          "Gitea h04",
		APIURL:        "https://gitea.example.com/api/v1",
		HTMLURL:       "https://gitea.example.com",
		TeamID:        team.ID,
		WebhookSecret: &crypt.Encrypted[string]{Value: h04SourceSecret},
	}
	if err := model.Create(ctx, &source); err != nil {
		t.Fatalf("create the Gitea source: %v", err)
	}

	buildPack := models.BuildPackNixpacks
	destinationType := `App\Models\StandaloneDocker`
	sourceType := `App\Models\GiteaApp`
	repositoryID := int32(h04RepositoryID)
	fqdn := "http://h04.example.com"
	application := models.Application{
		Name:                     "App h04",
		GitRepository:            "https://gitea.example.com/" + h04Repository + ".git",
		GitBranch:                "main",
		BuildPack:                buildPack,
		EnvironmentID:            environment.ID,
		DestinationID:            &destination.ID,
		DestinationType:          &destinationType,
		SourceID:                 &source.ID,
		SourceType:               &sourceType,
		RepositoryProjectID:      &repositoryID,
		FQDN:                     &fqdn,
		ManualWebhookSecretGitea: &crypt.Encrypted[string]{Value: h04ManualSecret},
	}
	if err := model.Create(ctx, &application); err != nil {
		t.Fatalf("create the application: %v", err)
	}
	h04Insert[models.ApplicationSetting](t, ctx, "application_settings", db.Values{
		"application_id":                            application.ID,
		"is_auto_deploy_enabled":                    true,
		"is_preview_deployments_enabled":            true,
		"is_auto_cancel_queued_deployments_enabled": true,
	})

	loaded, err := model.Query[models.Application]().With("settings").With("environment.project").Find(ctx, application.ID)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}

	return h04Fixture{Application: loaded}
}

func h04Insert[T any](t *testing.T, ctx context.Context, table string, values db.Values) T {
	t.Helper()

	row, err := db.Table(table).InsertReturning[T](ctx, values)
	if err != nil {
		t.Fatalf("insert %s: %v", table, err)
	}

	return row
}

func h04PostNormal(client *laraveltest.Client, event, signature string, body []byte) *webtest.Response {
	request := client.WithHeader("X-Gitea-Event", event)
	if signature != "" {
		request = request.WithHeader("X-Gitea-Signature", signature)
	}

	return request.PostBody(h04Path, "application/json", body)
}

func h04PostManual(client *laraveltest.Client, event, signature string, body []byte) *webtest.Response {
	request := client.WithHeader("X-Gitea-Event", event)
	if signature != "" {
		request = request.WithHeader("X-Hub-Signature-256", signature)
	}

	return request.PostBody(h04ManualPath, "application/json", body)
}

func h04Signature(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)

	return hex.EncodeToString(mac.Sum(nil))
}

func h04Encode(t *testing.T, payload map[string]any) []byte {
	t.Helper()

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode the payload: %v", err)
	}

	return body
}

func h04DeploymentCount(t *testing.T, ctx context.Context, applicationID int64) int {
	t.Helper()

	count, err := db.Table("application_deployment_queues").WhereEq("application_id", fmt.Sprint(applicationID)).Count(ctx)
	if err != nil {
		t.Fatalf("count the deployments: %v", err)
	}

	return count
}

func h04Deployments(t *testing.T, ctx context.Context, applicationID int64) []models.ApplicationDeploymentQueue {
	t.Helper()

	deployments, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(applicationID)).
		Get[models.ApplicationDeploymentQueue](ctx)
	if err != nil {
		t.Fatalf("read the deployments: %v", err)
	}

	return deployments
}

func h04PushPayload(repository string, repositoryID int, branch string, messages ...string) map[string]any {
	commits := []any{}
	for _, message := range messages {
		commits = append(commits, map[string]any{
			"message":  message,
			"added":    []any{"src/app.ts"},
			"modified": []any{},
			"removed":  []any{},
		})
	}

	return map[string]any{
		"ref":        "refs/heads/" + branch,
		"after":      h04PushSha,
		"deleted":    false,
		"repository": map[string]any{"id": repositoryID, "full_name": repository},
		"commits":    commits,
	}
}

func h04PullRequestPayload(action string, id int) map[string]any {
	return map[string]any{
		"action": action,
		"number": id,
		"pull_request": map[string]any{
			"number":   id,
			"title":    "MS-Viewport",
			"html_url": fmt.Sprintf("https://gitea.example.com/acme/app/pulls/%d", id),
			"head": map[string]any{
				"ref":  "feature",
				"sha":  h04PushSha,
				"repo": map[string]any{"id": h04RepositoryID},
			},
			"base": map[string]any{
				"ref":  "main",
				"repo": map[string]any{"id": h04RepositoryID},
			},
		},
		"repository": map[string]any{"id": h04RepositoryID, "full_name": h04Repository},
	}
}

func h04PublicID() string {
	return strings.ToLower(str.Random(24))
}
