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
	"strconv"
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
	h03Path        = "/webhooks/source/bitbucket/events/manual"
	h03Secret      = "h03-bitbucket-manual-secret-0123456789"
	h03PushSha     = "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0"
	h03Repository  = "acme/app"
	h03RepoUUID    = "{h03-repository-uuid}"
	h03NeutralBody = "No matching application or invalid signature."
)

type h03Fixture struct {
	Application models.Application
	Server      models.Server
}

func TestH03BitbucketPushQueuesDeployment(t *testing.T) {
	client, ctx := h03App(t)
	fixture := h03Seed(t, ctx)

	payload := h03Encode(t, h03PushPayload(h03Repository, "main", "Add search"))
	res := h03Post(client, "repo:push", "sha256="+h03Signature(payload, h03Secret), payload).AssertOK()

	var body []map[string]any
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if len(body) != 1 || body[0]["application"] != fixture.Application.Name || body[0]["status"] != "success" || body[0]["message"] != "Deployment queued." {
		t.Fatalf("body = %s", res.Body)
	}

	deployments := h03Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].Commit != h03PushSha || deployments[0].Status != models.DeploymentInProgress || !deployments[0].IsWebhook {
		t.Fatalf("deployments = %+v", deployments)
	}
}

func TestH03BitbucketWrongSignatureIsRejected(t *testing.T) {
	client, ctx := h03App(t)
	fixture := h03Seed(t, ctx)
	body := h03Encode(t, h03PushPayload(h03Repository, "main", "Add search"))

	res := h03Post(client, "repo:push", "sha256="+h03Signature(body, "another-secret"), body).AssertOK()
	if !strings.Contains(res.Body, h03NeutralBody) {
		t.Fatalf("body = %s", res.Body)
	}
	res = h03Post(client, "repo:push", h03Signature(body, h03Secret), body).AssertOK()
	if !strings.Contains(res.Body, h03NeutralBody) {
		t.Fatalf("body without the sha256 prefix = %s", res.Body)
	}

	if count := h03DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("a rejected delivery queued %d deployments", count)
	}
}

func TestH03BitbucketPushForAnotherRepositoryOrEventQueuesNothing(t *testing.T) {
	client, ctx := h03App(t)
	fixture := h03Seed(t, ctx)

	body := h03Encode(t, h03PushPayload("acme/other", "main", "Add search"))
	res := h03Post(client, "repo:push", "sha256="+h03Signature(body, h03Secret), body).AssertOK()
	if !strings.Contains(res.Body, h03NeutralBody) {
		t.Fatalf("body = %s", res.Body)
	}

	body = h03Encode(t, h03PushPayload(h03Repository, "main", "Add search"))
	res = h03Post(client, "repo:fork", "sha256="+h03Signature(body, h03Secret), body).AssertOK()
	if !strings.Contains(res.Body, "Nothing to do. Event not handled.") {
		t.Fatalf("body = %s", res.Body)
	}

	if count := h03DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("an ignored delivery queued %d deployments", count)
	}
}

func TestH03BitbucketPushWithSkipMarkerQueuesNothing(t *testing.T) {
	client, ctx := h03App(t)
	fixture := h03Seed(t, ctx)
	body := h03Encode(t, h03PushPayload(h03Repository, "main", "Fix things [skip ci]"))

	res := h03Post(client, "repo:push", "sha256="+h03Signature(body, h03Secret), body).AssertOK()
	if !strings.Contains(res.Body, "All commits contain [skip cd] or [skip ci]. Skipping deployment.") {
		t.Fatalf("body = %s", res.Body)
	}
	if count := h03DeploymentCount(t, ctx, fixture.Application.ID); count != 0 {
		t.Fatalf("a skip marker queued %d deployments", count)
	}
}

func TestH03BitbucketMultiBranchPushDeploysEachBranch(t *testing.T) {
	client, ctx := h03App(t)
	mainApp := h03SeedBranch(t, ctx, "main")
	developApp := h03SeedBranch(t, ctx, "develop")

	body := h03Encode(t, h03PushPayloadChanges(
		h03BranchChange("main", "aaaaaaa1", "Docs [skip ci]"),
		h03BranchChange("develop", "bbbbbbb2", "Ship it"),
	))
	res := h03Post(client, "repo:push", "sha256="+h03Signature(body, h03Secret), body).AssertOK()

	var answer []map[string]any
	if err := json.Unmarshal([]byte(res.Body), &answer); err != nil {
		t.Fatalf("decode the answer: %v", err)
	}
	if len(answer) != 2 || !strings.Contains(res.Body, "All commits contain [skip cd] or [skip ci]. Skipping deployment.") {
		t.Fatalf("body = %s", res.Body)
	}

	if count := h03DeploymentCount(t, ctx, mainApp.Application.ID); count != 0 {
		t.Fatalf("the skipped branch queued %d deployments", count)
	}
	develop := h03Deployments(t, ctx, developApp.Application.ID)
	if len(develop) != 1 || develop[0].Commit != "bbbbbbb2" {
		t.Fatalf("deployments = %+v", develop)
	}
}

func TestH03BitbucketPullRequestCreatedCreatesPreviewAndQueues(t *testing.T) {
	client, ctx := h03App(t)
	fixture := h03Seed(t, ctx)
	body := h03Encode(t, h03PullRequestPayload(7, "MS-Viewport"))

	res := h03Post(client, "pullrequest:created", "sha256="+h03Signature(body, h03Secret), body).AssertOK()
	if !strings.Contains(res.Body, "Preview deployment queued.") {
		t.Fatalf("body = %s", res.Body)
	}

	previews, err := db.Table("application_previews").
		WhereEq("application_id", fixture.Application.ID).
		Get[models.ApplicationPreview](ctx)
	if err != nil {
		t.Fatalf("read the previews: %v", err)
	}
	if len(previews) != 1 || previews[0].PullRequestID != 7 || previews[0].GitType == nil || *previews[0].GitType != "bitbucket" {
		t.Fatalf("previews = %+v", previews)
	}
	if previews[0].FQDN == nil || *previews[0].FQDN != "http://7.h03.example.com" {
		t.Fatalf("preview fqdn = %v", previews[0].FQDN)
	}

	deployments := h03Deployments(t, ctx, fixture.Application.ID)
	if len(deployments) != 1 || deployments[0].PullRequestID != 7 || deployments[0].GitType == nil || *deployments[0].GitType != "bitbucket" {
		t.Fatalf("deployments = %+v", deployments)
	}
}

func TestH03BitbucketRejectedPullRequestClosesPreview(t *testing.T) {
	client, ctx := h03App(t)
	fixture := h03Seed(t, ctx)
	gitType := "bitbucket"
	preview := models.ApplicationPreview{
		ApplicationID:      fixture.Application.ID,
		PullRequestID:      7,
		PullRequestHtmlURL: "https://bitbucket.org/acme/app/pull-requests/7",
		GitType:            &gitType,
	}
	if err := model.Create(ctx, &preview); err != nil {
		t.Fatalf("create the preview: %v", err)
	}
	deployment := models.ApplicationDeploymentQueue{
		ApplicationID:  fmt.Sprint(fixture.Application.ID),
		DeploymentUUID: "h03-preview-deployment",
		PullRequestID:  7,
		Commit:         h03PushSha,
		Status:         models.DeploymentQueued,
		IsWebhook:      true,
	}
	if err := model.Create(ctx, &deployment); err != nil {
		t.Fatalf("create the preview deployment: %v", err)
	}

	body := h03Encode(t, h03PullRequestPayload(7, "MS-Viewport"))
	res := h03Post(client, "pullrequest:rejected", "sha256="+h03Signature(body, h03Secret), body).AssertOK()
	if !strings.Contains(res.Body, "Preview deployment closed.") {
		t.Fatalf("body = %s", res.Body)
	}

	stored := h03Deployments(t, ctx, fixture.Application.ID)
	if len(stored) != 1 || stored[0].Status != models.DeploymentCancelledByUser {
		t.Fatalf("deployments = %+v", stored)
	}
}

// h03App starts the application on its own database, named after this task.
func h03App(t *testing.T) (*laraveltest.Client, context.Context) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_URL":           "http://localhost:8000",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      h03PrepareDatabase(t),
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

func h03PrepareDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the Bitbucket webhook tests")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_h03")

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
	for _, table := range h03Tables {
		exists, err := db.Select[int](ctx, "select 1 from pg_tables where schemaname = 'public' and tablename = ?", table)
		if err != nil {
			t.Fatalf("look for %s: %v", table, err)
		}
		if len(exists) == 0 {
			ddl, err := h03CreateTableSQL(string(dump), table)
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

var h03Tables = []string{
	"application_deployment_queues",
	"application_previews",
	"application_settings",
	"applications",
	"audit_events",
	"environments",
	"projects",
	"server_settings",
	"servers",
	"standalone_dockers",
	"teams",
}

func h03CreateTableSQL(dump, table string) (string, error) {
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

// h03Seed inserts one application that tracks acme/app on branch main.
func h03Seed(t *testing.T, ctx context.Context) h03Fixture {
	t.Helper()

	return h03SeedBranch(t, ctx, "main")
}

// h03SeedBranch inserts one team, project, environment, server, and
// application that tracks acme/app on the branch, with a known manual webhook
// secret.
func h03SeedBranch(t *testing.T, ctx context.Context, branch string) h03Fixture {
	t.Helper()

	team := h03Insert[models.Team](t, ctx, "teams", db.Values{"name": "Team h03 " + branch})
	project := h03Insert[models.Project](t, ctx, "projects", db.Values{
		"uuid":    h03PublicID(),
		"name":    "Project h03",
		"team_id": team.ID,
	})
	environment := h03Insert[models.Environment](t, ctx, "environments", db.Values{
		"uuid":       h03PublicID(),
		"name":       "production",
		"project_id": project.ID,
	})
	server := h03Insert[models.Server](t, ctx, "servers", db.Values{
		"uuid":           "h03-server-" + branch,
		"name":           "Server h03 " + branch,
		"ip":             "10.0.0.6",
		"team_id":        team.ID,
		"private_key_id": 1,
	})
	h03Insert[models.ServerSetting](t, ctx, "server_settings", db.Values{
		"server_id":              server.ID,
		"is_reachable":           true,
		"is_usable":              true,
		"force_disabled":         false,
		"deployment_queue_limit": 25,
	})
	destination := h03Insert[models.StandaloneDocker](t, ctx, "standalone_dockers", db.Values{
		"uuid":      h03PublicID(),
		"name":      "coolify",
		"network":   "coolify",
		"server_id": server.ID,
	})

	buildPack := models.BuildPackNixpacks
	destinationType := `App\Models\StandaloneDocker`
	fqdn := "http://h03.example.com"
	application := models.Application{
		Name:                         "App h03 " + branch,
		GitRepository:                "https://bitbucket.org/" + h03Repository + ".git",
		GitBranch:                    branch,
		BuildPack:                    buildPack,
		EnvironmentID:                environment.ID,
		DestinationID:                &destination.ID,
		DestinationType:              &destinationType,
		FQDN:                         &fqdn,
		ManualWebhookSecretBitbucket: &crypt.Encrypted[string]{Value: h03Secret},
	}
	if err := model.Create(ctx, &application); err != nil {
		t.Fatalf("create the application: %v", err)
	}
	h03Insert[models.ApplicationSetting](t, ctx, "application_settings", db.Values{
		"application_id":                            application.ID,
		"is_auto_deploy_enabled":                    true,
		"is_preview_deployments_enabled":            true,
		"is_auto_cancel_queued_deployments_enabled": true,
	})

	loaded, err := model.Query[models.Application]().With("settings").With("environment.project").Find(ctx, application.ID)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}

	return h03Fixture{Application: loaded, Server: server}
}

func h03Insert[T any](t *testing.T, ctx context.Context, table string, values db.Values) T {
	t.Helper()

	row, err := db.Table(table).InsertReturning[T](ctx, values)
	if err != nil {
		t.Fatalf("insert %s: %v", table, err)
	}

	return row
}

func h03Post(client *laraveltest.Client, event, signatureHeader string, body []byte) *webtest.Response {
	request := client.WithHeader("X-Event-Key", event)
	if signatureHeader != "" {
		request = request.WithHeader("X-Hub-Signature", signatureHeader)
	}

	return request.PostBody(h03Path, "application/json", body)
}

func h03Signature(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)

	return hex.EncodeToString(mac.Sum(nil))
}

func h03Encode(t *testing.T, payload map[string]any) []byte {
	t.Helper()

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode the payload: %v", err)
	}

	return body
}

func h03DeploymentCount(t *testing.T, ctx context.Context, applicationID int64) int {
	t.Helper()

	count, err := db.Table("application_deployment_queues").WhereEq("application_id", fmt.Sprint(applicationID)).Count(ctx)
	if err != nil {
		t.Fatalf("count the deployments: %v", err)
	}

	return count
}

func h03Deployments(t *testing.T, ctx context.Context, applicationID int64) []models.ApplicationDeploymentQueue {
	t.Helper()

	deployments, err := db.Table("application_deployment_queues").
		WhereEq("application_id", fmt.Sprint(applicationID)).
		Get[models.ApplicationDeploymentQueue](ctx)
	if err != nil {
		t.Fatalf("read the deployments: %v", err)
	}

	return deployments
}

func h03PushPayload(repository, branch string, messages ...string) map[string]any {
	commits := []any{}
	for index, message := range messages {
		commits = append(commits, map[string]any{
			"hash":    h03PushSha,
			"message": message,
			"index":   index,
		})
	}

	return map[string]any{
		"push": map[string]any{
			"changes": []any{map[string]any{
				"new": map[string]any{
					"name":   branch,
					"type":   "branch",
					"target": map[string]any{"hash": h03PushSha},
				},
				"commits": commits,
			}},
		},
		"repository": map[string]any{
			"full_name": repository,
			"uuid":      h03RepoUUID,
		},
	}
}

func h03PushPayloadChanges(changes ...any) map[string]any {
	return map[string]any{
		"push": map[string]any{"changes": changes},
		"repository": map[string]any{
			"full_name": h03Repository,
			"uuid":      h03RepoUUID,
		},
	}
}

func h03BranchChange(branch, hash, message string) map[string]any {
	return map[string]any{
		"new": map[string]any{
			"name":   branch,
			"type":   "branch",
			"target": map[string]any{"hash": hash},
		},
		"commits": []any{map[string]any{"hash": hash, "message": message}},
	}
}

func h03PullRequestPayload(id int, title string) map[string]any {
	return map[string]any{
		"pullrequest": map[string]any{
			"id":    id,
			"title": title,
			"source": map[string]any{
				"branch":     map[string]any{"name": "feature"},
				"commit":     map[string]any{"hash": h03PushSha},
				"repository": map[string]any{"uuid": h03RepoUUID},
			},
			"destination": map[string]any{
				"branch":     map[string]any{"name": "main"},
				"repository": map[string]any{"uuid": h03RepoUUID},
			},
			"links": map[string]any{
				"html": map[string]any{"href": "https://bitbucket.org/acme/app/pull-requests/" + strconv.Itoa(id)},
			},
		},
		"repository": map[string]any{
			"full_name": h03Repository,
			"uuid":      h03RepoUUID,
		},
	}
}

func h03PublicID() string {
	return strings.ToLower(str.Random(24))
}
