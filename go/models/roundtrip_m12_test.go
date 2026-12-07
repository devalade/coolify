package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
)

// TestGithubSourcesRoundTripWithPHP is the gate for M-12. It inserts the rows
// the PHP models write, reads them through the Go models, compares every cast
// value, checks the source and runner behavior, updates the rows, and asks the
// PHP models to read the rows Go wrote back.
func TestGithubSourcesRoundTripWithPHP(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the model round trip")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := phpAutoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	fixture := generateM12Rows(t, php, autoload)
	dsn := prepareM12Database(t, baseURL)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              fixture.AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
	ctx := client.Context()

	insertM12Rows(t, ctx, fixture)
	assertM12Values(t, ctx, fixture)
	assertM12Behavior(t, ctx, fixture)
	expected := updateM12Rows(t, ctx, fixture)

	verifyM12WithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

type m12Fixture struct {
	AppKey         string         `json:"app_key"`
	Rows           map[string]row `json:"rows"`
	WebhookToken   string         `json:"webhook_token"`
	GiteaPayload   string         `json:"gitea_payload"`
	GiteaSignature string         `json:"gitea_signature"`
}

var m12Tables = []string{
	"github_apps",
	"github_runner_configs",
	"github_runner_executions",
	"gitlab_apps",
	"gitea_apps",
	"applications",
	"servers",
	"private_keys",
}

func generateM12Rows(t *testing.T, php, autoload string) m12Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m12/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m12Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareM12Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	const name = "coolify_m12"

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
	for _, table := range m12Tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := createM12TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// createM12TableSQL extracts one CREATE TABLE from the PHP dump. Unlike the
// M-01 helper it also accepts a table whose definition ends with
// ")\nWITH (...);", which is how tables with storage parameters are dumped.
func createM12TableSQL(dump, table string) (string, error) {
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
	end += len("\n)")

	semicolon := strings.Index(rest[end:], ";")
	if semicolon < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no semicolon", table)
	}

	return rest[:end+semicolon+1], nil
}

func insertM12Rows(t *testing.T, ctx context.Context, fixture m12Fixture) {
	t.Helper()

	for _, table := range m12Tables[:5] {
		values := db.Values{}
		for column, value := range fixture.Rows[table].Raw {
			values[column] = sqlValue(value)
		}
		if err := db.Table(table).Insert(ctx, values); err != nil {
			t.Fatalf("insert %s: %v", table, err)
		}
	}
}

func assertM12Values(t *testing.T, ctx context.Context, fixture m12Fixture) {
	t.Helper()

	githubApp, err := model.Find[models.GithubApp](ctx, fixture.Rows["github_apps"].ID)
	if err != nil {
		t.Fatalf("read the GitHub App: %v", err)
	}
	assertPlain(t, "github_apps", m12Plain(fixture.Rows["github_apps"].Plain), &githubApp)

	gitlabApp, err := model.Find[models.GitlabApp](ctx, fixture.Rows["gitlab_apps"].ID)
	if err != nil {
		t.Fatalf("read the GitLab source: %v", err)
	}
	assertPlain(t, "gitlab_apps", m12Plain(fixture.Rows["gitlab_apps"].Plain), &gitlabApp)

	giteaApp, err := model.Find[models.GiteaApp](ctx, fixture.Rows["gitea_apps"].ID)
	if err != nil {
		t.Fatalf("read the Gitea source: %v", err)
	}
	assertPlain(t, "gitea_apps", m12Plain(fixture.Rows["gitea_apps"].Plain), &giteaApp)

	config, err := model.Find[models.GithubRunnerConfig](ctx, fixture.Rows["github_runner_configs"].ID)
	if err != nil {
		t.Fatalf("read the runner config: %v", err)
	}
	assertPlain(t, "github_runner_configs", m12Plain(fixture.Rows["github_runner_configs"].Plain), &config)

	execution, err := model.Find[models.GithubRunnerExecution](ctx, fixture.Rows["github_runner_executions"].ID)
	if err != nil {
		t.Fatalf("read the runner execution: %v", err)
	}
	assertPlain(t, "github_runner_executions", m12Plain(fixture.Rows["github_runner_executions"].Plain), &execution)
}

// m12Plain parses the PHP datetime strings into times, so a column with a
// database time compares equal to the Go field.
func m12Plain(plain map[string]any) map[string]any {
	normalized := copyMap(plain)
	for key, value := range normalized {
		text, ok := value.(string)
		if !ok || !strings.HasSuffix(key, "_at") {
			continue
		}
		parsed, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			continue
		}
		normalized[key] = parsed
	}

	return normalized
}

func assertM12Behavior(t *testing.T, ctx context.Context, fixture m12Fixture) {
	t.Helper()

	githubApp, err := model.Find[models.GithubApp](ctx, 21)
	if err != nil {
		t.Fatalf("read the GitHub App: %v", err)
	}
	if got := githubApp.CanSyncDeployments(); !got {
		t.Fatal("an App with Deployments write cannot sync deployments")
	}
	if missing := githubApp.MissingRunnerRequirements(); len(missing) != 0 {
		t.Fatalf("the App is missing runner requirements: %v", missing)
	}
	if !githubApp.IsConnected() {
		t.Fatal("the installed App is not connected")
	}
	encoded, err := json.Marshal(githubApp)
	if err != nil {
		t.Fatalf("marshal the GitHub App: %v", err)
	}
	if !strings.Contains(string(encoded), `"type":"github"`) {
		t.Fatalf("the GitHub App JSON has no github type: %s", encoded)
	}

	gitlabApp, err := model.Find[models.GitlabApp](ctx, 22)
	if err != nil {
		t.Fatalf("read the GitLab source: %v", err)
	}
	token, err := gitlabApp.WebhookToken(ctx)
	if err != nil {
		t.Fatalf("read the GitLab webhook token: %v", err)
	}
	if token != fixture.WebhookToken {
		t.Fatalf("the GitLab webhook token is %q, want %q", token, fixture.WebhookToken)
	}
	found, err := models.FindGitlabAppByWebhookToken(ctx, fixture.WebhookToken)
	if err != nil || found.ID != 22 {
		t.Fatalf("find the GitLab source by webhook token: %+v, %v", found, err)
	}
	if _, err := models.FindGitlabAppByWebhookToken(ctx, "not-the-token"); !db.IsNotFound(err) {
		t.Fatalf("an unknown webhook token found a source: %v", err)
	}

	giteaApp, err := model.Find[models.GiteaApp](ctx, 23)
	if err != nil {
		t.Fatalf("read the Gitea source: %v", err)
	}
	giteaFound, err := models.FindGiteaAppBySignature(ctx, fixture.GiteaPayload, fixture.GiteaSignature)
	if err != nil || giteaFound.ID != 23 {
		t.Fatalf("find the Gitea source by signature: %+v, %v", giteaFound, err)
	}
	if _, err := models.FindGiteaAppBySignature(ctx, fixture.GiteaPayload, "00"); !db.IsNotFound(err) {
		t.Fatalf("a wrong signature found a source: %v", err)
	}
	if !giteaApp.AllowsRepositoryOwner(stringPointer("analytical-engines")) {
		t.Fatal("the Gitea source does not allow one of its organizations")
	}
	if giteaApp.AllowsRepositoryOwner(stringPointer("other-owner")) {
		t.Fatal("the Gitea source allows an owner it does not list")
	}
	if got := giteaApp.APIURLBase(); got != "https://gitea.example.com/api/v1" {
		t.Fatalf("the Gitea API base is %q", got)
	}

	config, err := model.Find[models.GithubRunnerConfig](ctx, 24)
	if err != nil {
		t.Fatalf("read the runner config: %v", err)
	}
	if got := strings.Join(config.RegisteredLabels(), ","); got != "self-hosted,linux,ubuntu-latest,coolify" {
		t.Fatalf("the registered labels are %q", got)
	}
	if !config.MatchesLabels([]string{"ubuntu-latest"}) {
		t.Fatal("a job asking for a custom label does not match")
	}
	if config.MatchesLabels([]string{"self-hosted"}) {
		t.Fatal("a job asking only for a generic label matches")
	}
	if config.MatchesLabels([]string{"ubuntu-latest", "gpu"}) {
		t.Fatal("a job asking for an unregistered label matches")
	}
	if occupied, err := config.OccupiedRunnerCount(ctx); err != nil || occupied != 1 {
		t.Fatalf("the config has %d occupied runners, %v", occupied, err)
	}
	if got := config.RunnerImageOrDefault(); got != "ghcr.io/actions/actions-runner:2.320.0" {
		t.Fatalf("the runner image is %q", got)
	}

	execution, err := model.Query[models.GithubRunnerExecution]().With("config", "github_app").Find(ctx, 25)
	if err != nil {
		t.Fatalf("read the runner execution: %v", err)
	}
	if execution.Config == nil || execution.Config.ID != 24 {
		t.Fatalf("the execution's config is %+v", execution.Config)
	}
	if execution.GithubApp == nil || execution.GithubApp.ID != 21 {
		t.Fatalf("the execution's App is %+v", execution.GithubApp)
	}
	if !execution.IsActive() || execution.Status.Label() != "Running" {
		t.Fatalf("the execution is %q, active %v", execution.Status, execution.IsActive())
	}
	if got := execution.ContainerName(); got != "coolify-runner-runnerexecutionpublicid0001" {
		t.Fatalf("the container name is %q", got)
	}
	if got := execution.WorkflowJobURL(); got != "https://github.com/analytical-engines/app/actions/runs/1" {
		t.Fatalf("the workflow job URL is %q", got)
	}
	if models.RunnerIdle.Label() != "Waiting for job" || models.RunnerTimedOut.Label() != "Timed out" {
		t.Fatal("the runner status labels differ")
	}

	assertM12Scopes(t, ctx)
	assertM12DeleteGuards(t, ctx)
}

func assertM12Scopes(t *testing.T, ctx context.Context) {
	t.Helper()

	app, err := model.Query[models.GithubApp]().With("runner_configs").Find(ctx, 21)
	if err != nil {
		t.Fatalf("read the GitHub App's runner configs: %v", err)
	}
	if len(app.RunnerConfigs) != 1 || app.RunnerConfigs[0].ID != 24 {
		t.Fatalf("the App's runner configs are %+v", app.RunnerConfigs)
	}

	other := models.GithubApp{ID: 90, Name: "Other team", APIURL: "https://api.github.com", HTMLURL: "https://github.com", TeamID: 12}
	if err := model.Create(ctx, &other); err != nil {
		t.Fatalf("create the other team's App: %v", err)
	}
	defer func() {
		if err := model.Delete(ctx, &other); err != nil {
			t.Fatalf("delete the other team's App: %v", err)
		}
	}()

	teamApps, err := model.Query[models.GithubApp]().Scope(models.GithubAppsOwnedByTeam(9)).Get(ctx)
	if err != nil {
		t.Fatalf("read the team's Apps: %v", err)
	}
	ids := make([]int64, len(teamApps))
	for i, app := range teamApps {
		ids[i] = app.ID
	}
	if !containsID(ids, 21) || containsID(ids, 90) {
		t.Fatalf("the team's Apps are %v", ids)
	}

	otherApps, err := model.Query[models.GithubApp]().Scope(models.GithubAppsOwnedByTeam(12)).Get(ctx)
	if err != nil {
		t.Fatalf("read the other team's Apps: %v", err)
	}
	otherIDs := make([]int64, len(otherApps))
	for i, app := range otherApps {
		otherIDs[i] = app.ID
	}
	if !containsID(otherIDs, 21) || !containsID(otherIDs, 90) {
		t.Fatalf("the other team's Apps are %v, want the system-wide and its own App", otherIDs)
	}
}

func assertM12DeleteGuards(t *testing.T, ctx context.Context) {
	t.Helper()

	app := models.GithubApp{ID: 91, Name: "Guarded App", APIURL: "https://api.github.com", HTMLURL: "https://github.com", TeamID: 9}
	if err := model.Create(ctx, &app); err != nil {
		t.Fatalf("create the guarded App: %v", err)
	}

	application := db.Values{
		"id":             40,
		"uuid":           "applicationpublicid000001",
		"name":           "Deployed",
		"git_repository": "https://github.com/analytical-engines/app",
		"git_branch":     "main",
		"build_pack":     "dockerfile",
		"environment_id": 1,
		"source_type":    models.GithubAppMorphName,
		"source_id":      app.ID,
	}
	if err := db.Table("applications").Insert(ctx, application); err != nil {
		t.Fatalf("insert the application: %v", err)
	}
	if err := model.Delete(ctx, &app); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("an App that an application deploys from was deleted: %v", err)
	}
	if _, err := db.Table("applications").Where("id", "=", 40).Delete(ctx); err != nil {
		t.Fatalf("delete the application: %v", err)
	}

	enabled := true
	config := models.GithubRunnerConfig{ID: 92, ServerID: 5, GithubAppID: app.ID, Labels: db.NewJSON([]string{"gpu"}), IsEnabled: &enabled}
	if err := model.Create(ctx, &config); err != nil {
		t.Fatalf("create the runner config: %v", err)
	}
	if err := model.Delete(ctx, &app); err == nil || !strings.Contains(err.Error(), "GitHub Actions runners") {
		t.Fatalf("an App with enabled runners was deleted: %v", err)
	}

	disabled := false
	if err := model.Update(ctx, &config, db.Values{"is_enabled": disabled}); err != nil {
		t.Fatalf("disable the runner config: %v", err)
	}
	if config.Enabled() {
		t.Fatal("the runner config is still enabled")
	}
	if err := model.Delete(ctx, &app); err != nil {
		t.Fatalf("delete the guarded App: %v", err)
	}
}

func updateM12Rows(t *testing.T, ctx context.Context, fixture m12Fixture) map[string]row {
	t.Helper()

	expected := map[string]row{}
	for table, spec := range fixture.Rows {
		expected[table] = row{ID: spec.ID, Plain: copyMap(spec.Plain)}
	}

	githubApp, err := model.Find[models.GithubApp](ctx, 21)
	if err != nil {
		t.Fatalf("read the GitHub App: %v", err)
	}
	if err := model.Update(ctx, &githubApp, db.Values{
		"name":           "Renamed CI",
		"organization":   "renamed-org",
		"app_id":         54321,
		"is_public":      true,
		"deployments":    "read",
		"webhook_events": db.NewJSON([]string{"push"}),
	}); err != nil {
		t.Fatalf("update the GitHub App: %v", err)
	}
	setPlain(t, expected, "github_apps", map[string]any{
		"name":           "Renamed CI",
		"organization":   "renamed-org",
		"app_id":         54321,
		"is_public":      true,
		"deployments":    "read",
		"webhook_events": []string{"push"},
	})

	gitlabApp, err := model.Find[models.GitlabApp](ctx, 22)
	if err != nil {
		t.Fatalf("read the GitLab source: %v", err)
	}
	if err := model.Update(ctx, &gitlabApp, db.Values{
		"group_name":   "renamed-group",
		"access_token": "new-gitlab-access-token",
		"is_public":    true,
		"expires_at":   7200,
	}); err != nil {
		t.Fatalf("update the GitLab source: %v", err)
	}
	if err := gitlabApp.SetWebhookToken(ctx, "rotated-webhook-token"); err != nil {
		t.Fatalf("set the GitLab webhook token: %v", err)
	}
	if err := model.Save(ctx, &gitlabApp); err != nil {
		t.Fatalf("save the GitLab source: %v", err)
	}
	setPlain(t, expected, "gitlab_apps", map[string]any{
		"group_name":    "renamed-group",
		"access_token":  "new-gitlab-access-token",
		"is_public":     true,
		"expires_at":    7200,
		"webhook_token": "rotated-webhook-token",
	})

	giteaApp, err := model.Find[models.GiteaApp](ctx, 23)
	if err != nil {
		t.Fatalf("read the Gitea source: %v", err)
	}
	if err := model.Update(ctx, &giteaApp, db.Values{
		"organization": "other-org",
		"access_token": "new-gitea-access-token",
		"is_public":    true,
	}); err != nil {
		t.Fatalf("update the Gitea source: %v", err)
	}
	setPlain(t, expected, "gitea_apps", map[string]any{
		"organization": "other-org",
		"access_token": "new-gitea-access-token",
		"is_public":    true,
	})

	config, err := model.Find[models.GithubRunnerConfig](ctx, 24)
	if err != nil {
		t.Fatalf("read the runner config: %v", err)
	}
	disabled := false
	if err := model.Update(ctx, &config, db.Values{
		"is_enabled":  disabled,
		"labels":      db.NewJSON([]string{"gpu"}),
		"max_runners": 8,
		"docker_mode": models.RunnerDockerNone,
		"cpu_limit":   "4",
	}); err != nil {
		t.Fatalf("update the runner config: %v", err)
	}
	setPlain(t, expected, "github_runner_configs", map[string]any{
		"is_enabled":  false,
		"labels":      []string{"gpu"},
		"max_runners": 8,
		"docker_mode": "none",
		"cpu_limit":   "4",
	})

	execution, err := model.Find[models.GithubRunnerExecution](ctx, 25)
	if err != nil {
		t.Fatalf("read the runner execution: %v", err)
	}
	if err := model.Update(ctx, &execution, db.Values{
		"status":        models.RunnerCompleted,
		"conclusion":    "success",
		"runner_id":     100,
		"error_message": nil,
	}); err != nil {
		t.Fatalf("update the runner execution: %v", err)
	}
	setPlain(t, expected, "github_runner_executions", map[string]any{
		"status":        "completed",
		"conclusion":    "success",
		"runner_id":     100,
		"error_message": nil,
	})

	return expected
}

func verifyM12WithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string]row) {
	t.Helper()

	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the test database URL: %v", err)
	}
	password, _ := parsed.User.Password()
	port, _ := strconv.Atoi(parsed.Port())

	input, err := json.Marshal(map[string]any{
		"app_key": appKey,
		"database": map[string]any{
			"host":     parsed.Hostname(),
			"port":     port,
			"database": strings.TrimPrefix(parsed.Path, "/"),
			"username": parsed.User.Username(),
			"password": password,
		},
		"rows": rows,
	})
	if err != nil {
		t.Fatalf("encode the PHP verification input: %v", err)
	}

	command := exec.Command(php, "testdata/m12/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"ok":true`) {
		t.Fatalf("PHP verification output: %s", stdout.String())
	}
}

func stringPointer(value string) *string {
	return &value
}

func containsID(ids []int64, id int64) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}

	return false
}
