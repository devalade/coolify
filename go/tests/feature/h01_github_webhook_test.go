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
	"app/jobs"
	"app/models"
	"app/tests/dbname"
)

const (
	h01AppID         = 4242
	h01Installation  = 77
	h01WebhookSecret = "h01-github-webhook-secret"
	h01PushSHA       = "9f8e7d6c5b4a39281706f5e4d3c2b1a09f8e7d6c"
	h01HeadSHA       = "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d"
	h01TargetID      = "4242"
)

type h01Fixture struct {
	Source      models.GithubApp
	Application models.Application
	Server      models.Server
}

func TestH01GithubAppPushQueuesDeployment(t *testing.T) {
	client, ctx := h01App(t)
	queued := queuetest.New(client)
	fixture := h01Seed(t, ctx)

	payload := h01PushPayload("acme/app", "main", h01PushSHA, "Add search")
	res := h01Post(client, "/webhooks/source/github/events", "push", h01TargetID, payload, h01Sign(payload, h01WebhookSecret)).AssertOK()

	var body []map[string]any
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if len(body) != 1 || body[0]["status"] != "queued" || body[0]["application_uuid"] != fixture.Application.UUID {
		t.Fatalf("body = %s", res.Body)
	}
	if body[0]["deployment_uuid"] == nil || body[0]["deployment_uuid"] == "" {
		t.Fatalf("no deployment uuid in %s", res.Body)
	}

	deployments := h01Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].Commit != h01PushSHA || deployments[0].Status != models.DeploymentInProgress || !deployments[0].IsWebhook {
		t.Fatalf("deployments = %+v", deployments)
	}
	queued.AssertPushed(func(job queuetest.Job[jobs.ApplicationDeployment]) bool {
		return job.Job.DeploymentQueueID == deployments[0].ID
	})
}

func TestH01GithubAppWrongSignatureIsRejected(t *testing.T) {
	client, ctx := h01App(t)
	fixture := h01Seed(t, ctx)
	payload := h01PushPayload("acme/app", "main", h01PushSHA, "Add search")
	other := h01PushPayload("acme/app", "main", h01PushSHA, "Other message")

	signatures := []string{
		h01Sign(other, h01WebhookSecret),
		h01Sign(payload, "another-secret"),
		"",
		"sha256=",
	}
	for _, signature := range signatures {
		res := h01Post(client, "/webhooks/source/github/events", "push", h01TargetID, payload, signature)
		if res.Body != "Invalid signature." || res.Status != 200 {
			t.Fatalf("body = %q, status = %d", res.Body, res.Status)
		}
	}

	if count := h01DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("a rejected delivery queued %d deployments", count)
	}
}

func TestH01GithubPingAnswersPong(t *testing.T) {
	client, _ := h01App(t)
	payload := map[string]any{"zen": "Keep it logically awesome."}

	res := h01Post(client, "/webhooks/source/github/events", "ping", h01TargetID, payload, "").AssertOK()
	if res.Body != "pong" {
		t.Fatalf("body = %q", res.Body)
	}
	res = h01Post(client, "/webhooks/source/github/events/manual", "ping", "", payload, "").AssertOK()
	if res.Body != "pong" {
		t.Fatalf("manual body = %q", res.Body)
	}
}

func TestH01GithubAppPushForAnotherBranchQueuesNothing(t *testing.T) {
	client, ctx := h01App(t)
	fixture := h01Seed(t, ctx)

	payload := h01PushPayload("acme/app", "develop", h01PushSHA, "Add search")
	res := h01Post(client, "/webhooks/source/github/events", "push", h01TargetID, payload, h01Sign(payload, h01WebhookSecret)).AssertOK()
	if !strings.Contains(res.Body, "No applications found with branch 'develop'") {
		t.Fatalf("body = %s", res.Body)
	}

	if count := h01DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("another branch queued %d deployments", count)
	}
}

func TestH01GithubAppPushWithSkipMarkerQueuesNothing(t *testing.T) {
	client, ctx := h01App(t)
	fixture := h01Seed(t, ctx)

	payload := h01PushPayload("acme/app", "main", h01PushSHA, "Fix things [skip ci]")
	res := h01Post(client, "/webhooks/source/github/events", "push", h01TargetID, payload, h01Sign(payload, h01WebhookSecret)).AssertOK()
	if !strings.Contains(res.Body, "All commits contain [skip cd] or [skip ci]. Skipping deployment.") {
		t.Fatalf("body = %s", res.Body)
	}

	if count := h01DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("a skip marker queued %d deployments", count)
	}
}

func TestH01GithubPullRequestQueuesPreviewDeployment(t *testing.T) {
	client, ctx := h01App(t)
	queued := queuetest.New(client)
	fixture := h01Seed(t, ctx)

	payload := h01PullRequestPayload("opened")
	res := h01Post(client, "/webhooks/source/github/events", "pull_request", h01TargetID, payload, h01Sign(payload, h01WebhookSecret)).AssertOK()
	if !strings.Contains(res.Body, "PR webhook received, processing queued.") {
		t.Fatalf("body = %s", res.Body)
	}

	pushed := queued.Pushed[jobs.ProcessGithubPullRequestWebhook]()
	if len(pushed) != 1 {
		t.Fatalf("pushed %d pull request jobs", len(pushed))
	}
	job := pushed[0].Job
	if job.ApplicationID != fixture.Application.ID || job.PullRequestID != 1 || job.IsForkPullRequest {
		t.Fatalf("job = %+v", job)
	}
	if job.Action != "opened" || job.FullName != "acme/app" || job.CommitSHA != h01HeadSHA {
		t.Fatalf("job = %+v", job)
	}
	if pushed[0].Queue != "go-high" {
		t.Fatalf("queue = %q", pushed[0].Queue)
	}

	// The queue is faked in the test, so the job runs here.
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("run the pull request job: %v", err)
	}

	previews, err := db.Table("application_previews").
		WhereEq("application_id", fixture.Application.ID).
		Get[models.ApplicationPreview](ctx)
	if err != nil {
		t.Fatalf("read the previews: %v", err)
	}
	if len(previews) != 1 || previews[0].PullRequestID != 1 || previews[0].GitType == nil || *previews[0].GitType != "github" {
		t.Fatalf("previews = %+v", previews)
	}
	if previews[0].FQDN == nil || *previews[0].FQDN != "http://1.h01.example.com" {
		t.Fatalf("preview fqdn = %v", previews[0].FQDN)
	}
	if !previews[0].IsSameRepository {
		t.Fatal("the preview of a same-repository pull request is marked as a fork")
	}

	deployments := h01Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].PullRequestID != 1 || deployments[0].Status != models.DeploymentInProgress {
		t.Fatalf("deployments = %+v", deployments)
	}
	if deployments[0].GitType == nil || *deployments[0].GitType != "github" {
		t.Fatalf("git type = %v", deployments[0].GitType)
	}
}

func TestH01GithubPullRequestFromAForkIsNotDeployed(t *testing.T) {
	client, ctx := h01App(t)
	queued := queuetest.New(client)
	fixture := h01Seed(t, ctx)

	payload := h01PullRequestPayload("opened")
	head := payload["pull_request"].(map[string]any)["head"].(map[string]any)
	head["repo"] = map[string]any{"id": 999, "full_name": "someone/app"}
	h01Post(client, "/webhooks/source/github/events", "pull_request", h01TargetID, payload, h01Sign(payload, h01WebhookSecret)).AssertOK()

	pushed := queued.Pushed[jobs.ProcessGithubPullRequestWebhook]()
	if len(pushed) != 1 || !pushed[0].Job.IsForkPullRequest {
		t.Fatalf("pushed = %+v", pushed)
	}
	if err := pushed[0].Job.Handle(ctx); err != nil {
		t.Fatalf("run the pull request job: %v", err)
	}

	deployments := h01Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].Status != models.DeploymentSkipped {
		t.Fatalf("deployments = %+v", deployments)
	}
	if deployments[0].CommitMessage == nil || !strings.Contains(*deployments[0].CommitMessage, "comes from a fork") {
		t.Fatalf("message = %v", deployments[0].CommitMessage)
	}
}

func TestH01GithubManualWebhookDeploysTheMatchingRepository(t *testing.T) {
	client, ctx := h01App(t)
	fixture := h01Seed(t, ctx)
	secret := h01ManualSecret(t, ctx, fixture.Application.ID)

	payload := h01PushPayload("acme/app", "main", h01PushSHA, "Add search")
	res := h01Post(client, "/webhooks/source/github/events/manual", "push", "", payload, h01Sign(payload, secret)).AssertOK()
	if !strings.Contains(res.Body, "Deployment queued.") {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h01DeploymentCount(t, ctx, fixture.Application.ID); count != 1 {
		t.Fatalf("a valid manual delivery queued %d deployments", count)
	}

	wrong := h01PushPayload("acme/app", "main", h01PushSHA, "Add search")
	res = h01Post(client, "/webhooks/source/github/events/manual", "push", "", wrong, h01Sign(wrong, "wrong-secret")).AssertOK()
	if !strings.Contains(res.Body, "No matching application or invalid signature.") {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h01DeploymentCount(t, ctx, fixture.Application.ID); count != 1 {
		t.Fatalf("an invalid manual secret queued a deployment")
	}
}

func TestH01GithubManualWebhookIgnoresAnotherRepository(t *testing.T) {
	client, ctx := h01App(t)
	fixture := h01Seed(t, ctx)
	secret := h01ManualSecret(t, ctx, fixture.Application.ID)

	payload := h01PushPayload("acme/other", "main", h01PushSHA, "Add search")
	res := h01Post(client, "/webhooks/source/github/events/manual", "push", "", payload, h01Sign(payload, secret)).AssertOK()
	if !strings.Contains(res.Body, "No matching application or invalid signature.") {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h01DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("another repository queued %d deployments", count)
	}
}

func TestH01GithubWorkflowJobQueuesARunner(t *testing.T) {
	client, ctx := h01App(t)
	queued := queuetest.New(client)
	h01Seed(t, ctx)
	h01RunnerConfig(t, ctx)

	payload := h01WorkflowJobPayload()
	res := h01Post(client, "/webhooks/source/github/events", "workflow_job", h01TargetID, payload, h01Sign(payload, h01WebhookSecret)).AssertOK()
	if res.Body != "Runner queued." {
		t.Fatalf("body = %s", res.Body)
	}

	pushed := queued.Pushed[jobs.ProvisionGithubRunner]()
	if len(pushed) != 1 {
		t.Fatalf("pushed %d runners", len(pushed))
	}
	execution, err := model.Find[models.GithubRunnerExecution](ctx, pushed[0].Job.ExecutionID)
	if err != nil {
		t.Fatalf("load the execution: %v", err)
	}
	if execution.TriggerWorkflowJobID != 501 || execution.Status != models.RunnerQueued || execution.IsPullRequest {
		t.Fatalf("execution = %+v", execution)
	}
}

func TestH01GithubPullRequestClosedCancelsThePreview(t *testing.T) {
	client, ctx := h01App(t)
	queued := queuetest.New(client)
	fixture := h01Seed(t, ctx)

	gitType := "github"
	preview := models.ApplicationPreview{
		ApplicationID:      fixture.Application.ID,
		PullRequestID:      1,
		PullRequestHtmlURL: "https://github.com/acme/app/pull/1",
		GitType:            &gitType,
	}
	if err := model.Create(ctx, &preview); err != nil {
		t.Fatalf("create the preview: %v", err)
	}
	deployment := models.ApplicationDeploymentQueue{
		ApplicationID:  fmt.Sprint(fixture.Application.ID),
		DeploymentUUID: "h01-preview-deployment",
		PullRequestID:  1,
		Commit:         h01HeadSHA,
		Status:         models.DeploymentQueued,
		IsWebhook:      true,
	}
	if err := model.Create(ctx, &deployment); err != nil {
		t.Fatalf("create the preview deployment: %v", err)
	}

	payload := h01PullRequestPayload("closed")
	h01Post(client, "/webhooks/source/github/events", "pull_request", h01TargetID, payload, h01Sign(payload, h01WebhookSecret)).AssertOK()

	pushed := queued.Pushed[jobs.ProcessGithubPullRequestWebhook]()
	if len(pushed) != 1 {
		t.Fatalf("pushed %d pull request jobs", len(pushed))
	}
	if err := pushed[0].Job.Handle(ctx); err != nil {
		t.Fatalf("run the pull request job: %v", err)
	}

	stored := h01Deployments(t, ctx, fixture.Application.ID)
	if len(stored) != 1 || stored[0].Status != models.DeploymentCancelledByUser {
		t.Fatalf("deployments = %+v", stored)
	}
	deletions := queued.Pushed[jobs.DeleteResource]()
	if len(deletions) != 1 || deletions[0].Job.Kind != "application-preview" || deletions[0].Job.ID != preview.ID {
		t.Fatalf("deletions = %+v", deletions)
	}
	deactivations := queued.Pushed[jobs.SyncGithubDeployment]()
	if len(deactivations) != 1 || !deactivations[0].Job.Deactivate {
		t.Fatalf("deactivations = %+v", deactivations)
	}
}

func TestH01GithubWorkflowJobMarksTheRunnerRunningAndCleansUp(t *testing.T) {
	client, ctx := h01App(t)
	queued := queuetest.New(client)
	h01Seed(t, ctx)
	h01RunnerConfig(t, ctx)

	source, err := model.Query[models.GithubApp]().First(ctx)
	if err != nil {
		t.Fatalf("load the GitHub App: %v", err)
	}
	runnerName := "coolify-runner-h01exec00000000000001"
	execution := models.GithubRunnerExecution{
		GithubAppID:          source.ID,
		TriggerWorkflowJobID: 700,
		Status:               models.RunnerIdle,
		RunnerName:           &runnerName,
	}
	if err := model.Create(ctx, &execution); err != nil {
		t.Fatalf("create the runner execution: %v", err)
	}

	running := h01WorkflowJobPayload()
	running["action"] = "in_progress"
	running["workflow_job"].(map[string]any)["id"] = 700
	running["workflow_job"].(map[string]any)["runner_name"] = runnerName
	res := h01Post(client, "/webhooks/source/github/events", "workflow_job", h01TargetID, running, h01Sign(running, h01WebhookSecret)).AssertOK()
	if res.Body != "Runner marked running." {
		t.Fatalf("body = %s", res.Body)
	}

	stored, err := model.Find[models.GithubRunnerExecution](ctx, execution.ID)
	if err != nil {
		t.Fatalf("load the execution: %v", err)
	}
	if stored.Status != models.RunnerRunning {
		t.Fatalf("status = %q", stored.Status)
	}

	completed := h01WorkflowJobPayload()
	completed["action"] = "completed"
	completed["workflow_job"].(map[string]any)["id"] = 700
	completed["workflow_job"].(map[string]any)["runner_name"] = runnerName
	completed["workflow_job"].(map[string]any)["conclusion"] = "success"
	res = h01Post(client, "/webhooks/source/github/events", "workflow_job", h01TargetID, completed, h01Sign(completed, h01WebhookSecret)).AssertOK()
	if res.Body != "Runner cleanup queued." {
		t.Fatalf("body = %s", res.Body)
	}

	stored, err = model.Find[models.GithubRunnerExecution](ctx, execution.ID)
	if err != nil {
		t.Fatalf("load the execution: %v", err)
	}
	if stored.Status != models.RunnerCompleted {
		t.Fatalf("status = %q", stored.Status)
	}
	if cleanups := queued.Pushed[jobs.CleanupGithubRunner](); len(cleanups) != 1 {
		t.Fatalf("cleanups = %+v", cleanups)
	}
}

func TestH01GithubManualWebhookAcceptsAFormDelivery(t *testing.T) {
	client, ctx := h01App(t)
	fixture := h01Seed(t, ctx)
	secret := h01ManualSecret(t, ctx, fixture.Application.ID)

	encoded, err := json.Marshal(h01PushPayload("acme/app", "main", h01PushSHA, "Add search"))
	if err != nil {
		t.Fatalf("encode the payload: %v", err)
	}
	form := "payload=" + url.QueryEscape(string(encoded))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(form))

	res := client.WithHeader("X-GitHub-Event", "push").
		WithHeader("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil))).
		PostBody("/webhooks/source/github/events/manual", "application/x-www-form-urlencoded", []byte(form)).AssertOK()
	if !strings.Contains(res.Body, "Deployment queued.") {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h01DeploymentCount(t, ctx, fixture.Application.ID); count != 1 {
		t.Fatalf("a form delivery queued %d deployments", count)
	}
}

// h01App starts the application on its own database, named after this task.
func h01App(t *testing.T) (*laraveltest.Client, context.Context) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_URL":           "http://localhost:8000",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      h01PrepareDatabase(t),
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SELF_HOSTED":       "true",
		"SESSION_DRIVER":    "memory",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}))

	return client, client.Context()
}

func h01PrepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the GitHub webhook tests")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_h01")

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
	for _, table := range h01Tables {
		exists, err := db.Select[int](ctx, "select 1 from pg_tables where schemaname = 'public' and tablename = ?", table)
		if err != nil {
			t.Fatalf("look for %s: %v", table, err)
		}
		if len(exists) == 0 {
			ddl, err := h01CreateTableSQL(string(dump), table)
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

var h01Tables = []string{
	"application_deployment_queues",
	"application_previews",
	"application_settings",
	"applications",
	"audit_events",
	"environments",
	"github_apps",
	"github_runner_configs",
	"github_runner_executions",
	"projects",
	"server_settings",
	"servers",
	"standalone_dockers",
	"teams",
}

func h01CreateTableSQL(dump, table string) (string, error) {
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

// h01Seed seeds one team, project, environment, server, GitHub App, and an
// application that tracks project 4242 on branch main.
func h01Seed(t *testing.T, ctx context.Context) h01Fixture {
	t.Helper()

	team := h01Insert[models.Team](t, ctx, "teams", db.Values{"name": "Team h01"})
	project := h01Insert[models.Project](t, ctx, "projects", db.Values{
		"uuid":    h01PublicID(),
		"name":    "Project h01",
		"team_id": team.ID,
	})
	environment := h01Insert[models.Environment](t, ctx, "environments", db.Values{
		"uuid":       h01PublicID(),
		"name":       "production",
		"project_id": project.ID,
	})
	server := h01Insert[models.Server](t, ctx, "servers", db.Values{
		"uuid":           "h01-server-0000000000001",
		"name":           "Server h01",
		"ip":             "10.0.0.5",
		"team_id":        team.ID,
		"private_key_id": 1,
	})
	h01Insert[models.ServerSetting](t, ctx, "server_settings", db.Values{
		"server_id":              server.ID,
		"is_reachable":           true,
		"is_usable":              true,
		"force_disabled":         false,
		"deployment_queue_limit": 25,
	})
	destination := h01Insert[models.StandaloneDocker](t, ctx, "standalone_dockers", db.Values{
		"uuid":      h01PublicID(),
		"name":      "coolify",
		"network":   "coolify",
		"server_id": server.ID,
	})

	appID := int32(h01AppID)
	installationID := int32(h01Installation)
	secret := crypt.Encrypted[string]{Value: h01WebhookSecret}
	source := models.GithubApp{
		Name:           "GitHub h01",
		APIURL:         "https://api.github.com",
		HTMLURL:        "https://github.com",
		AppID:          &appID,
		InstallationID: &installationID,
		WebhookSecret:  &secret,
		TeamID:         team.ID,
		IsPublic:       false,
	}
	if err := model.Create(ctx, &source); err != nil {
		t.Fatalf("create the GitHub App: %v", err)
	}

	gitBranch := "main"
	gitRepository := "git@github.com:acme/app.git"
	buildPack := models.BuildPackNixpacks
	destinationType := `App\Models\StandaloneDocker`
	sourceType := `App\Models\GithubApp`
	projectID := int32(h01AppID)
	fqdn := "http://h01.example.com"
	application := models.Application{
		Name:                "App h01",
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
	h01Insert[models.ApplicationSetting](t, ctx, "application_settings", db.Values{
		"application_id":                            application.ID,
		"is_auto_deploy_enabled":                    true,
		"is_preview_deployments_enabled":            true,
		"is_auto_cancel_queued_deployments_enabled": true,
	})

	loaded, err := model.Query[models.Application]().With("settings").Find(ctx, application.ID)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}

	return h01Fixture{Source: source, Application: loaded, Server: server}
}

// h01RunnerConfig enables a runner on the seeded server that takes the gpu
// label of the workflow job payload.
func h01RunnerConfig(t *testing.T, ctx context.Context) {
	t.Helper()

	source, err := model.Query[models.GithubApp]().First(ctx)
	if err != nil {
		t.Fatalf("load the GitHub App: %v", err)
	}
	server, err := model.Query[models.Server]().First(ctx)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}

	enabled := true
	allowPullRequests := true
	config := models.GithubRunnerConfig{
		GithubAppID:       source.ID,
		ServerID:          server.ID,
		Labels:            db.JSON[[]string]{V: []string{"gpu"}},
		IsEnabled:         &enabled,
		AllowPullRequests: allowPullRequests,
		MaxRunners:        1,
	}
	if err := model.Create(ctx, &config); err != nil {
		t.Fatalf("create the runner config: %v", err)
	}
}

func h01Insert[T any](t *testing.T, ctx context.Context, table string, values db.Values) T {
	t.Helper()

	row, err := db.Table(table).InsertReturning[T](ctx, values)
	if err != nil {
		t.Fatalf("insert %s: %v", table, err)
	}

	return row
}

func h01Post(client *laraveltest.Client, path, event, targetID string, payload map[string]any, signature string) *webtest.Response {
	body, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}

	request := client.WithHeader("X-GitHub-Event", event)
	if targetID != "" {
		request = request.WithHeader("X-GitHub-Hook-Installation-Target-Id", targetID)
	}
	if signature != "" {
		request = request.WithHeader("X-Hub-Signature-256", signature)
	}

	return request.PostBody(path, "application/json", body)
}

func h01Sign(payload map[string]any, secret string) string {
	body, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)

	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func h01ManualSecret(t *testing.T, ctx context.Context, applicationID int64) string {
	t.Helper()

	application, err := model.Query[models.Application]().Find(ctx, applicationID)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if application.ManualWebhookSecretGithub == nil {
		t.Fatal("the application has no manual webhook secret")
	}

	return application.ManualWebhookSecretGithub.Value
}

func h01DeploymentCount(t *testing.T, ctx context.Context, applicationID int64) int {
	t.Helper()

	count, err := db.Table("application_deployment_queues").WhereEq("application_id", fmt.Sprint(applicationID)).Count(ctx)
	if err != nil {
		t.Fatalf("count the deployments: %v", err)
	}

	return count
}

func h01Deployments(t *testing.T, ctx context.Context, applicationID int64) []models.ApplicationDeploymentQueue {
	t.Helper()

	deployments, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(applicationID)).
		Get[models.ApplicationDeploymentQueue](ctx)
	if err != nil {
		t.Fatalf("read the deployments: %v", err)
	}

	return deployments
}

func h01PushPayload(repository, branch, after, message string) map[string]any {
	return map[string]any{
		"ref":          "refs/heads/" + branch,
		"before":       "1234567890abcdef1234567890abcdef12345678",
		"after":        after,
		"repository":   map[string]any{"id": h01AppID, "full_name": repository},
		"installation": map[string]any{"id": h01Installation},
		"commits": []any{map[string]any{
			"id":       after,
			"message":  message,
			"added":    []any{"app.php"},
			"modified": []any{},
			"removed":  []any{},
		}},
	}
}

func h01PullRequestPayload(action string) map[string]any {
	return map[string]any{
		"action":       action,
		"number":       1,
		"before":       "1234567890abcdef1234567890abcdef12345678",
		"after":        h01HeadSHA,
		"repository":   map[string]any{"id": h01AppID, "full_name": "acme/app"},
		"installation": map[string]any{"id": h01Installation},
		"pull_request": map[string]any{
			"number":   1,
			"html_url": "https://github.com/acme/app/pull/1",
			"title":    "MS-Viewport",
			"head": map[string]any{
				"ref":  "ms-viewport",
				"sha":  h01HeadSHA,
				"repo": map[string]any{"id": h01AppID, "full_name": "acme/app"},
			},
			"base": map[string]any{
				"ref":  "main",
				"repo": map[string]any{"id": h01AppID, "full_name": "acme/app"},
			},
		},
	}
}

func h01WorkflowJobPayload() map[string]any {
	return map[string]any{
		"action":       "queued",
		"installation": map[string]any{"id": h01Installation},
		"repository":   map[string]any{"id": h01AppID, "full_name": "acme/app"},
		"workflow_job": map[string]any{
			"id":            501,
			"run_id":        900,
			"name":          "build",
			"workflow_name": "CI",
			"labels":        []any{"self-hosted", "gpu"},
			"html_url":      "https://github.com/acme/app/actions/runs/900",
		},
	}
}

func h01PublicID() string {
	return strings.ToLower(str.Random(24))
}
