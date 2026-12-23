package feature_test

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"golang.org/x/crypto/bcrypt"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-00 gate for the Go side: the signed-in shell carries
// the account, the teams, the deployment counter and the upgrade state, the
// dashboard lists the team's projects and servers, the search palette finds
// them, and the shell actions (team switch, feedback, upgrade) answer as the
// PHP page does.

const u00Password = "Password1!"

var u00Tables = []string{
	"users",
	"teams",
	"team_user",
	"instance_settings",
	"projects",
	"environments",
	"applications",
	"application_deployment_queues",
	"servers",
	"server_settings",
	"user_changelog_reads",
	"email_notification_settings",
	"discord_notification_settings",
	"slack_notification_settings",
	"telegram_notification_settings",
	"pushover_notification_settings",
	"webhook_notification_settings",
}

func TestTheShellCarriesTheTeamAndItsResources(t *testing.T) {
	client, user := u00Client(t)

	client.ActingAs(user).
		Get("/").
		AssertOK().
		AssertInertia("Dashboard").
		AssertProp("shell.user.name", "Jane Cooper").
		AssertProp("shell.user.initial", "J").
		AssertProp("shell.team.name", "Root Team").
		AssertProp("shell.teams.0.name", "Root Team").
		AssertProp("shell.instanceAdmin", true).
		AssertProp("projects.0.name", "Alpha Project").
		AssertProp("projects.0.environments", 1).
		AssertProp("servers.0.name", "localhost").
		AssertProp("servers.0.status", "Ready").
		AssertProp("shell.deployments.0.applicationName", "Preview App").
		AssertProp("shell.upgrade.available", false)
}

func TestTheShellIsClosedToGuests(t *testing.T) {
	client, _ := u00Client(t)

	client.Get("/").AssertRedirect("/login")
}

func TestTheSearchPaletteFindsAProject(t *testing.T) {
	client, user := u00Client(t)

	response := client.ActingAs(user).Get("/search?q=alpha")
	response.AssertOK()

	var results []struct {
		Label string `json:"label"`
		Href  string `json:"href"`
	}
	if err := json.Unmarshal([]byte(response.Body), &results); err != nil {
		t.Fatalf("decode the search results: %v", err)
	}
	if len(results) != 1 || results[0].Label != "Alpha Project" || results[0].Href != "/project/u00-project-0001" {
		t.Fatalf("search results = %+v, want the Alpha Project", results)
	}
}

func TestTheDeploymentIndicatorAnswersItsPoll(t *testing.T) {
	client, user := u00Client(t)

	response := client.ActingAs(user).Get("/deployments")
	response.AssertOK()

	var deployments []struct {
		ApplicationName string `json:"applicationName"`
		Status          string `json:"status"`
	}
	if err := json.Unmarshal([]byte(response.Body), &deployments); err != nil {
		t.Fatalf("decode the deployments: %v", err)
	}
	if len(deployments) != 1 || deployments[0].ApplicationName != "Preview App" || deployments[0].Status != "in_progress" {
		t.Fatalf("deployments = %+v, want the running Preview App", deployments)
	}
}

func TestANewTeamBecomesTheActiveTeam(t *testing.T) {
	client, user := u00Client(t)

	client.ActingAs(user).
		Post("/team", url.Values{"name": {"Beta Team"}}).
		AssertRedirect("/team").
		AssertInertia("Team/General").
		AssertProp("shell.team.name", "Beta Team").
		AssertProp("shell.teams.1.name", "Beta Team")

	client.AssertDatabaseHas("teams", db.Values{"name": "Beta Team"})
	client.AssertDatabaseHas("team_user", db.Values{"user_id": user.ID, "role": "owner"})
}

func TestFeedbackWithAShortSubjectIsRejected(t *testing.T) {
	client, user := u00Client(t)

	client.ActingAs(user).
		From("/").
		Post("/help", url.Values{"subject": {"hi"}, "description": {"Something is broken."}}).
		AssertRedirectBackWithErrors("subject")
}

func TestATeamMemberCannotStartAnUpgrade(t *testing.T) {
	client, _ := u00Client(t)

	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}

	client.ActingAs(&member).Post("/upgrade", nil).AssertForbidden()
}

func TestALimitedMemberSeesNoTeamWideResources(t *testing.T) {
	client, _ := u00Client(t)

	limited, err := model.Query[models.User]().WhereEq("email", "riley@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the limited member: %v", err)
	}

	client.ActingAs(&limited).
		Get("/").
		AssertOK().
		AssertInertia("Dashboard").
		AssertProp("restricted", true).
		AssertProp("projects", []any{}).
		AssertProp("shell.teamWide", false)

	response := client.ActingAs(&limited).Get("/search?q=alpha")
	response.AssertOK()

	var results []map[string]any
	if err := json.Unmarshal([]byte(response.Body), &results); err != nil {
		t.Fatalf("decode the search results: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("search results = %+v, want no team-wide resources", results)
	}
}

func TestWhatsNewIsEmptyWithoutChangelogFiles(t *testing.T) {
	client, user := u00Client(t)

	response := client.ActingAs(user).Get("/whats-new")
	response.AssertOK()

	var body struct {
		Entries []any `json:"entries"`
		Unread  int   `json:"unread"`
	}
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		t.Fatalf("decode the changelog: %v", err)
	}
	if len(body.Entries) != 0 || body.Unread != 0 {
		t.Fatalf("changelog = %+v, want no entries", body)
	}
}

func u00Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u00Database(t),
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
	u00Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u00Database creates the U-00 database from the PHP schema and clears it.
func u00Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the app shell tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u00")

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
	for _, table := range u00Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u00Seed writes one root team with an owner and a member, one project with an
// environment and an application, a running deployment, and the localhost
// server.
func u00Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u00Password), 4)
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

	for _, user := range []db.Values{
		{"id": 1, "name": "Jane Cooper", "email": "jane@example.com", "password": hashed, "current_team_id": 0},
		{"id": 2, "name": "Alex Member", "email": "alex@example.com", "password": hashed},
		{"id": 3, "name": "Riley Limited", "email": "riley@example.com", "password": hashed},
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
		{
			"team_id": 0, "user_id": 3, "role": "member", "created_at": now, "updated_at": now,
			"access": `[{"scope":"project","uuid":"u00-project-0001","levels":["read"]}]`,
		},
	} {
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "u00-project-0001", "name": "Alpha Project", "team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u00-environment-0001", "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u00-application-0001", "name": "Preview App", "git_repository": "https://example.com/app.git",
		"git_branch": "main", "build_pack": "dockerfile", "environment_id": 1,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
		"id": 1, "application_id": "1", "deployment_uuid": "u00-deployment-0001", "status": "in_progress",
		"application_name": "Preview App",
	}); err != nil {
		t.Fatalf("seed the deployment: %v", err)
	}

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 0, "uuid": "u00-server-0001", "name": "localhost", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
		"sentinel_updated_at": now,
	}); err != nil {
		t.Fatalf("seed the localhost server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 0, "is_reachable": true, "is_usable": true,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
}
