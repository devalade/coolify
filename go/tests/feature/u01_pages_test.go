package feature_test

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"golang.org/x/crypto/bcrypt"

	"app/bootstrap"
	"app/internal/phpcrypt"
	"app/models"
	"app/tests/dbname"
)

// These tests are the U-01 gate: the dashboard content (starred resources,
// invitations, deployments, security callout), the fleet metrics page, the
// analytics page, the activity monitor poll and the two canvas pages.

const u01Password = "Password1!"

var u01Tables = []string{
	"users", "teams", "team_user", "instance_settings", "projects", "environments",
	"applications", "services", "service_applications", "service_databases",
	"standalone_dockers", "swarm_dockers", "application_deployment_queues",
	"servers", "server_settings", "private_keys", "stars", "team_invitations",
	"activity_log", "image_scans",
}

func TestTheDashboardCarriesTheStarredResourcesAndDeployments(t *testing.T) {
	client, user := u01Client(t)

	client.ActingAs(user).
		Get("/").
		AssertOK().
		AssertInertia("Dashboard").
		AssertProp("projects.0.name", "Alpha Project").
		AssertProp("projects.0.environments", 1).
		AssertProp("projects.0.resourceCount", 1).
		AssertProp("servers.0.name", "localhost").
		AssertProp("servers.0.status", "Ready").
		AssertProp("starred.0.name", "Preview App").
		AssertProp("starred.0.context", "Alpha Project / production").
		AssertProp("starred.1.name", "localhost").
		AssertProp("starred.1.context", "Server").
		AssertProp("invitations.0.teamName", "Other Team").
		AssertProp("deployments.active.0.applicationName", "Preview App").
		AssertProp("deployments.active.0.statusLabel", "In progress").
		AssertProp("deployments.recent.0.statusLabel", "Success").
		AssertProp("securityUpdateNow", []any{}).
		AssertProp("trafficEnabled", false)
}

func TestALimitedMemberSeesOnlyTheirProjects(t *testing.T) {
	client, _ := u01Client(t)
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
		AssertProp("starred", []any{})

	// The team-wide widgets are closed to a member with project grants only.
	client.ActingAs(&limited).Get("/dashboard/traffic").AssertForbidden()
	client.ActingAs(&limited).Get("/dashboard/server-metrics/u01-server-0001").AssertForbidden()

	response := client.ActingAs(&limited).Get("/dashboard/deployments")
	response.AssertOK()

	var deployments struct {
		Active []any `json:"active"`
		Recent []any `json:"recent"`
	}
	if err := json.Unmarshal([]byte(response.Body), &deployments); err != nil {
		t.Fatalf("decode the deployments: %v", err)
	}
	if len(deployments.Active) != 0 || len(deployments.Recent) != 0 {
		t.Fatalf("deployments = %+v, want none for a limited member", deployments)
	}
}

func TestTheDeploymentPollListsTheActiveAndRecentRows(t *testing.T) {
	client, user := u01Client(t)

	response := client.ActingAs(user).Get("/dashboard/deployments")
	response.AssertOK()

	var payload struct {
		Active []struct {
			ApplicationName string `json:"applicationName"`
			StatusLabel     string `json:"statusLabel"`
		} `json:"active"`
		Recent []struct {
			StatusLabel string `json:"statusLabel"`
		} `json:"recent"`
	}
	if err := json.Unmarshal([]byte(response.Body), &payload); err != nil {
		t.Fatalf("decode the deployments: %v", err)
	}
	if len(payload.Active) != 1 || payload.Active[0].ApplicationName != "Preview App" || payload.Active[0].StatusLabel != "In progress" {
		t.Fatalf("active = %+v, want the running Preview App", payload.Active)
	}
	if len(payload.Recent) != 1 || payload.Recent[0].StatusLabel != "Success" {
		t.Fatalf("recent = %+v, want the finished deployment", payload.Recent)
	}
}

func TestAUserUnstarsOnlyTheirOwnStar(t *testing.T) {
	client, user := u01Client(t)

	client.ActingAs(user).Post("/dashboard/stars/1", nil).AssertRedirect("/")
	client.AssertDatabaseMissing("stars", db.Values{"id": 1})
	client.AssertDatabaseHas("stars", db.Values{"id": 2, "user_id": user.ID})
}

func TestReorderingStarsKeepsTheGivenOrder(t *testing.T) {
	client, user := u01Client(t)

	client.ActingAs(user).
		PostJSON("/dashboard/stars/order", map[string]any{"starIds": []int64{2, 1}}).
		AssertRedirect("/")

	positions := []int{}
	rows, err := db.Table("stars").WhereEq("user_id", user.ID).OrderBy("position").Pluck[int](client.Context(), "id")
	if err != nil {
		t.Fatalf("load the stars: %v", err)
	}
	for _, id := range rows {
		positions = append(positions, id)
	}
	if len(positions) != 2 || positions[0] != 2 || positions[1] != 1 {
		t.Fatalf("star order = %v, want [2 1]", positions)
	}
}

func TestTheActivityMonitorShowsTheOutputToAnEditor(t *testing.T) {
	client, user := u01Client(t)

	response := client.ActingAs(user).Get("/activity/1")
	response.AssertOK()

	var payload struct {
		Found    bool   `json:"found"`
		Status   string `json:"status"`
		Output   string `json:"output"`
		ExitCode *int   `json:"exitCode"`
	}
	if err := json.Unmarshal([]byte(response.Body), &payload); err != nil {
		t.Fatalf("decode the activity: %v", err)
	}
	if !payload.Found || payload.Status != "finished" || payload.Output != "Cloning...\nDone\n" || payload.ExitCode == nil || *payload.ExitCode != 0 {
		t.Fatalf("activity = %+v, want the finished output", payload)
	}
}

func TestTheActivityMonitorIsClosedToAReadOnlyMember(t *testing.T) {
	client, _ := u01Client(t)
	member, err := model.Query[models.User]().WhereEq("email", "alex@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the member: %v", err)
	}

	response := client.ActingAs(&member).Get("/activity/1")
	response.AssertOK()

	var payload struct {
		Found bool `json:"found"`
	}
	if err := json.Unmarshal([]byte(response.Body), &payload); err != nil {
		t.Fatalf("decode the activity: %v", err)
	}
	if payload.Found {
		t.Fatal("a read-only member must not read the activity output")
	}
}

func TestTheMetricsPageOffersToEnableMetrics(t *testing.T) {
	client, user := u01Client(t)

	client.ActingAs(user).
		Get("/metrics").
		AssertOK().
		AssertInertia("Metrics").
		AssertProp("servers", []any{}).
		AssertProp("enableableServers.0", "localhost")
}

func TestALimitedMemberCannotOpenTheFleetPages(t *testing.T) {
	client, _ := u01Client(t)
	limited, err := model.Query[models.User]().WhereEq("email", "riley@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the limited member: %v", err)
	}

	client.ActingAs(&limited).Get("/metrics").AssertForbidden()
	client.ActingAs(&limited).Get("/analytics").AssertForbidden()
	client.ActingAs(&limited).Get("/canvas").AssertForbidden()
}

func TestTheAnalyticsPageListsTheTrafficServers(t *testing.T) {
	client, user := u01Client(t)

	client.ActingAs(user).
		Get("/analytics").
		AssertOK().
		AssertInertia("Analytics").
		AssertProp("servers", []any{}).
		AssertProp("overview", nil).
		AssertProp("eligibleDisabledServers.0.name", "localhost")
}

func TestTheScopedAnalyticsPageRejectsAForeignServer(t *testing.T) {
	client, user := u01Client(t)

	client.ActingAs(user).Get("/server/missing/analytics").AssertNotFound()
}

func TestTheCanvasPagesRenderTheirShells(t *testing.T) {
	client, user := u01Client(t)

	client.ActingAs(user).
		Get("/dashboard/canvas").
		AssertOK().
		AssertInertia("DashboardCanvas").
		AssertProp("teamId", 0)

	client.ActingAs(user).
		Get("/canvas").
		AssertOK().
		AssertInertia("DeployCanvas").
		AssertProp("canAddProjects", true)
}

func TestTheUI01PagesAreClosedToGuests(t *testing.T) {
	client, _ := u01Client(t)

	client.Get("/metrics").AssertRedirect("/login")
	client.Get("/analytics").AssertRedirect("/login")
	client.Get("/canvas").AssertRedirect("/login")
	client.Get("/activity/1").AssertRedirect("/login")
}

func u01Client(t *testing.T) (*laraveltest.Client, *models.User) {
	t.Helper()

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=",
		"BCRYPT_ROUNDS":     "4",
		"COOLIFY_VERSION":   "4.0.0",
		"CACHE_STORE":       "memory",
		"DATABASE_URL":      u01Database(t),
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
	u01Seed(t, client.Context())

	user, err := model.Query[models.User]().WhereEq("email", "jane@example.com").First(client.Context())
	if err != nil {
		t.Fatalf("load the owner: %v", err)
	}

	return client, &user
}

// u01Database creates the U-01 database from the PHP schema and clears it.
func u01Database(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the U-01 tests")
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_u01")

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
	for _, table := range u01Tables {
		if err := u006CreateTable(t, ctx, string(dump), table, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, "truncate table public."+table+" restart identity cascade"); err != nil {
			t.Fatalf("clear %s: %v", table, err)
		}
	}

	return targetURL.String()
}

// u01Seed writes the team, its project and deployment, its server, the stars,
// an invitation and one finished activity.
func u01Seed(t *testing.T, ctx context.Context) {
	t.Helper()

	now := time.Now().UTC()
	hashedBytes, err := bcrypt.GenerateFromPassword([]byte(u01Password), 4)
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
		{"id": 3, "name": "Riley Limited", "email": "riley@example.com", "password": hashed, "current_team_id": 0},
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
			"access": `[{"scope":"project","uuid":"u01-project-0001","levels":["read"]}]`,
		},
	} {
		if err := db.Table("team_user").Insert(ctx, membership); err != nil {
			t.Fatalf("seed the membership: %v", err)
		}
	}

	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "u01-project-0001", "name": "Alpha Project", "team_id": 0, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "u01-environment-0001", "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("seed the environment: %v", err)
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id": 1, "uuid": "u01-application-0001", "name": "Preview App", "git_repository": "https://example.com/app.git",
		"git_branch": "main", "build_pack": "dockerfile", "environment_id": 1,
	}); err != nil {
		t.Fatalf("seed the application: %v", err)
	}
	if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
		"id": 1, "application_id": "1", "deployment_uuid": "u01-deployment-0001", "status": "in_progress",
		"application_name": "Preview App", "created_at": now,
	}); err != nil {
		t.Fatalf("seed the running deployment: %v", err)
	}
	if err := db.Table("application_deployment_queues").Insert(ctx, db.Values{
		"id": 2, "application_id": "1", "deployment_uuid": "u01-deployment-0002", "status": "finished",
		"application_name": "Preview App", "created_at": now.Add(-time.Hour), "finished_at": now,
	}); err != nil {
		t.Fatalf("seed the finished deployment: %v", err)
	}

	if err := db.Table("servers").Insert(ctx, db.Values{
		"id": 0, "uuid": "u01-server-0001", "name": "localhost", "ip": "127.0.0.1", "team_id": 0, "private_key_id": 0,
		"sentinel_updated_at": now,
	}); err != nil {
		t.Fatalf("seed the localhost server: %v", err)
	}
	if err := db.Table("server_settings").Insert(ctx, db.Values{
		"id": 1, "server_id": 0, "is_reachable": true, "is_usable": true,
		"is_metrics_enabled": false, "is_traffic_analytics_enabled": false,
	}); err != nil {
		t.Fatalf("seed the server settings: %v", err)
	}
	if err := db.Table("private_keys").Insert(ctx, db.Values{
		"id": 0, "uuid": "u01-key-0001", "name": "localhost key", "private_key": "placeholder-key", "team_id": 0,
	}); err != nil {
		t.Fatalf("seed the private key: %v", err)
	}

	for _, star := range []db.Values{
		{"id": 1, "user_id": 1, "starrable_type": models.ApplicationMorphName, "starrable_id": 1, "position": 0},
		{"id": 2, "user_id": 1, "starrable_type": models.ServerMorphName, "starrable_id": 0, "position": 1},
	} {
		if err := db.Table("stars").Insert(ctx, star); err != nil {
			t.Fatalf("seed star %v: %v", star["id"], err)
		}
	}

	encrypter, err := phpcrypt.New("base64:Zm9vYmFyYmF6cXV4Zm9vYmFyYmF6cXV4Zm9vYmFyYmE=", nil, "AES-256-CBC")
	if err != nil {
		t.Fatalf("build the encrypter: %v", err)
	}
	link, err := encrypter.EncryptString("https://example.com/invitation")
	if err != nil {
		t.Fatalf("encrypt the invitation link: %v", err)
	}
	if err := db.Table("team_invitations").Insert(ctx, db.Values{
		"id": 1, "uuid": "u01-invitation-0001", "team_id": 1, "email": "jane@example.com", "role": "member",
		"link": link, "created_at": now,
	}); err != nil {
		t.Fatalf("seed the invitation: %v", err)
	}

	if err := db.Table("activity_log").Insert(ctx, db.Values{
		"id": 1, "description": `[{"order":1,"output":"Cloning...\n"},{"order":2,"output":"Done\n"}]`,
		"subject_type": models.ApplicationMorphName, "subject_id": 1, "causer_id": 1,
		"properties": `{"exitCode":0,"team_id":0}`, "created_at": now, "updated_at": now,
	}); err != nil {
		t.Fatalf("seed the activity: %v", err)
	}
}

// U-27b: a project card of the dashboard shows the icon of the project, and a
// project without an icon has none.
func TestTheDashboardProjectCardsCarryTheProjectIcons(t *testing.T) {
	client, user := u01Client(t)
	ctx := client.Context()

	client.ActingAs(user).Get("/").AssertOK().AssertInertia("Dashboard").AssertProp("projects.0.iconUrl", nil)

	project, err := model.Query[models.Project]().WhereEq("name", "Alpha Project").First(ctx)
	if err != nil {
		t.Fatalf("load the project: %v", err)
	}
	if _, err := db.Exec(ctx, "update projects set icon_path = ?, icon_storage_type = 'local' where id = ?", "project-icons/"+project.UUID+"/icon.jpg", project.ID); err != nil {
		t.Fatalf("give the project an icon: %v", err)
	}
	project, err = model.Query[models.Project]().WhereEq("id", project.ID).First(ctx)
	if err != nil {
		t.Fatalf("reload the project: %v", err)
	}

	address := "/project/" + project.UUID + "/icon?v=" + strconv.FormatInt(project.UpdatedAt.Unix(), 10)
	client.ActingAs(user).Get("/").AssertOK().AssertInertia("Dashboard").AssertProp("projects.0.iconUrl", address)
}
