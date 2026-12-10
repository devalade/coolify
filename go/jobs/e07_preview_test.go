package jobs

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/internal/git"
	"app/internal/resourceops"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

// The E-07 gate for the two jobs: the preview status comment is written and
// updated through the GitHub API, and the cleanup removes only the containers
// whose preview row is gone.

const e07PreviewTable = "application_previews"

func TestE07PullRequestUpdateWritesTheComment(t *testing.T) {
	ctx := e07Database(t)
	e07SeedApplication(t, ctx)
	e07SeedPreview(t, ctx, 7, nil)
	if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
		"application_id":   "1",
		"deployment_uuid":  "goldendeploy000000000001",
		"commit":           "HEAD",
		"pull_request_id":  7,
		"status":           "finished",
		"scan_gate_result": db.NewJSON(map[string]any{"scan_ran": true}),
	}); err != nil {
		t.Fatalf("insert the deployment: %v", err)
	}

	var endpoint, method string
	var body string
	job := ApplicationPullRequestUpdate{
		ApplicationID:  1,
		PreviewID:      7,
		Status:         "finished",
		DeploymentUUID: "goldendeploy000000000001",
		Caller: func(_ context.Context, _ *models.GithubApp, _ *models.PrivateKey, calledEndpoint, calledMethod string, data map[string]any, _ bool) (*git.GithubResult, error) {
			endpoint = calledEndpoint
			method = calledMethod
			if value, ok := data["body"].(string); ok {
				body = value
			}

			return &git.GithubResult{Data: map[string]any{"id": float64(42)}}, nil
		},
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("ApplicationPullRequestUpdate.Handle: %v", err)
	}

	if method != "post" || endpoint != "/repos/acme/app/issues/7/comments" {
		t.Fatalf("called %s %s, want post /repos/acme/app/issues/7/comments", method, endpoint)
	}
	for _, want := range []string{
		"The preview deployment for **golden-preview** is ready. 🟢",
		"[Open Preview](https://7.preview.example.com) | ",
		"Image scan: passed.",
		"[Open Build Logs](http://localhost/project/goldenproject000000001/environment/goldenenvironment0001/application/goldenpreview00000000001/deployment/goldendeploy000000000001)",
		"[Open Application Logs](http://localhost/project/goldenproject000000001/environment/goldenenvironment0001/application/goldenpreview00000000001/logs)",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the comment body does not contain %q:\n%s", want, body)
		}
	}

	preview, err := model.Find[models.ApplicationPreview](ctx, 7)
	if err != nil {
		t.Fatalf("read the preview: %v", err)
	}
	if preview.PullRequestIssueCommentID == nil || *preview.PullRequestIssueCommentID != "42" {
		t.Fatalf("pull_request_issue_comment_id = %v, want 42", preview.PullRequestIssueCommentID)
	}
}

func TestE07CleanupRemovesOnlyOrphans(t *testing.T) {
	ctx := e07Database(t)
	e07SeedApplication(t, ctx)
	e07SeedPreview(t, ctx, 1, nil)
	// A soft deleted preview still owns its container.
	deleted := "2026-01-01 00:00:00"
	e07SeedPreview(t, ctx, 3, &deleted)

	output := strings.Join([]string{
		`{"Names":"/goldenpreview00000000001-pr-1","Labels":"coolify.applicationUuid=goldenpreview00000000001,coolify.pullRequestId=1"}`,
		`{"Names":"/goldenpreview00000000001-pr-2","Labels":"coolify.applicationUuid=goldenpreview00000000001,coolify.pullRequestId=2"}`,
		`{"Names":"/goldenpreview00000000001-pr-3","Labels":"coolify.applicationUuid=goldenpreview00000000001,coolify.pullRequestId=3"}`,
		`{"Names":"/goldenpreview00000000001","Labels":"coolify.applicationUuid=goldenpreview00000000001,coolify.pullRequestId=0"}`,
	}, "\n")
	exec := &e07FakeTransport{output: output}

	job := CleanupOrphanedPreviewContainers{
		Exec: func(context.Context, *models.Server) (resourceops.Transport, error) {
			return exec, nil
		},
	}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("CleanupOrphanedPreviewContainers.Handle: %v", err)
	}

	joined := strings.Join(exec.commands, "\n")
	if !strings.Contains(joined, "docker rm -f 'goldenpreview00000000001-pr-2'") {
		t.Fatalf("the orphaned container was not removed:\n%s", joined)
	}
	for _, kept := range []string{
		"docker rm -f 'goldenpreview00000000001-pr-1'",
		"docker rm -f 'goldenpreview00000000001-pr-3'",
		"docker rm -f 'goldenpreview00000000001'",
	} {
		if strings.Contains(joined, kept) {
			t.Fatalf("the cleanup removed a container it must keep (%s):\n%s", kept, joined)
		}
	}
}

type e07FakeTransport struct {
	output   string
	commands []string
}

func (t *e07FakeTransport) Run(_ context.Context, lines []string) (string, error) {
	command := strings.Join(lines, "\n")
	t.commands = append(t.commands, command)
	if strings.Contains(command, "docker ps -a") {
		return t.output, nil
	}

	return "", nil
}

func (t *e07FakeTransport) WriteFile(context.Context, string, string) error { return nil }

func e07Database(t *testing.T) context.Context {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the E-07 database tests")
	}
	dsn := e07PrepareDatabase(t, baseURL)

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Jobs:     All,
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_URL":              "http://localhost",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         dsn,
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SELF_HOSTED":          "true",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))

	return client.Context()
}

var e07Tables = []string{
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
	"github_apps",
	"additional_destinations",
	"swarm_dockers",
}

func e07PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	name := dbname.Name("coolify_e07")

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
	for _, table := range e07Tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range e07Tables {
		ddl, err := e17bCreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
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

func e07SeedApplication(t *testing.T, ctx context.Context) {
	t.Helper()

	if _, err := db.Exec(ctx, "insert into teams (id, name, personal_team, created_at, updated_at) values (1, 'Golden Team', false, now(), now())"); err != nil {
		t.Fatalf("insert the team: %v", err)
	}
	if _, err := db.Exec(ctx, "insert into instance_settings (id) values (0)"); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}
	key, err := crypt.EncryptString(ctx, "-----BEGIN OPENSSH PRIVATE KEY-----\ngolden\n-----END OPENSSH PRIVATE KEY-----")
	if err != nil {
		t.Fatalf("encrypt the private key: %v", err)
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id":          1,
		"uuid":        "goldenoldkey00000000001",
		"name":        "golden-key",
		"private_key": key,
		"team_id":     1,
	}); err != nil {
		t.Fatalf("insert the private key: %v", err)
	}
	if err := db.Table("servers").Insert(ctx, db.Values{
		"id":             1,
		"uuid":           "goldenserver000000000001",
		"name":           "golden-server",
		"ip":             "10.0.0.1",
		"team_id":        1,
		"private_key_id": 1,
		"proxy":          `{"type":"NONE"}`,
	}); err != nil {
		t.Fatalf("insert the server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"server_id":    1,
		"is_reachable": true,
		"is_usable":    true,
	}); err != nil {
		t.Fatalf("insert the server settings: %v", err)
	}
	if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
		"id":        1,
		"uuid":      "goldendest000000000001",
		"name":      "coolify",
		"network":   "coolify",
		"server_id": 1,
	}); err != nil {
		t.Fatalf("insert the destination: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id":      1,
		"uuid":    "goldenproject000000001",
		"name":    "Golden Project",
		"team_id": 1,
	}); err != nil {
		t.Fatalf("insert the project: %v", err)
	}
	environmentID := int64(1)
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id":         1,
		"uuid":       "goldenenvironment0001",
		"name":       "production",
		"project_id": 1,
	}); err != nil {
		t.Fatalf("insert the environment: %v", err)
	}
	if err := db.Table("github_apps").Insert(ctx, db.Values{
		"id":              1,
		"uuid":            "goldengithubapp0000001",
		"name":            "golden-github-app",
		"api_url":         "https://api.github.com",
		"html_url":        "https://github.com",
		"team_id":         1,
		"is_public":       false,
		"installation_id": 9,
	}); err != nil {
		t.Fatalf("insert the GitHub App: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id":                   1,
		"uuid":                 "goldenpreview00000000001",
		"name":                 "golden-preview",
		"git_repository":       "https://github.com/acme/app",
		"git_branch":           "main",
		"build_pack":           "dockerfile",
		"environment_id":       environmentID,
		"source_type":          models.GithubAppMorphName,
		"source_id":            1,
		"preview_url_template": "{{pr_id}}.{{domain}}",
		"destination_type":     models.StandaloneDockerMorphName,
		"destination_id":       1,
	}); err != nil {
		t.Fatalf("insert the application: %v", err)
	}
}

func e07SeedPreview(t *testing.T, ctx context.Context, pullRequestID int32, deletedAt *string) {
	t.Helper()

	values := db.Values{
		"id":                    pullRequestID,
		"uuid":                  fmt.Sprintf("goldenpreviewpr%08d", pullRequestID),
		"pull_request_id":       pullRequestID,
		"pull_request_html_url": fmt.Sprintf("https://github.com/acme/app/pull/%d", pullRequestID),
		"fqdn":                  fmt.Sprintf("https://%d.preview.example.com", pullRequestID),
		"status":                "running",
		"application_id":        1,
		"last_online_at":        "2026-01-01 00:00:00",
	}
	if deletedAt != nil {
		values["deleted_at"] = *deletedAt
	}
	if err := db.Table(e07PreviewTable).Insert(ctx, values); err != nil {
		t.Fatalf("insert the preview %d: %v", pullRequestID, err)
	}
}
