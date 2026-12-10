package policies_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/policies"
	"app/tests/dbname"
)

// m17Case is one recorded PHP policy decision.
type m17Case struct {
	Name     string            `json:"name"`
	User     int64             `json:"user"`
	Team     int64             `json:"team"`
	Token    *int64            `json:"token"`
	Ability  string            `json:"ability"`
	Args     map[string]string `json:"args"`
	Expected m17Decision       `json:"expected"`
}

type m17Decision struct {
	Allow   bool    `json:"allow"`
	Message *string `json:"message"`
}

type m17Fixture struct {
	IDs   map[string]any `json:"ids"`
	Cases []m17Case      `json:"cases"`
}

// TestM17PoliciesMatchPHP is the M-17 gate. The PHP recorder seeds a database
// with real PHP models and records what App\Policies decides for 235 cases.
// This test seeds the same database with the same script, boots the Go
// application on it, and requires every Go policy to decide the same.
func TestM17PoliciesMatchPHP(t *testing.T) {
	directory := m17FixtureDirectory(t)
	fixture := m17ReadFixture(t, directory)
	databaseURL, ids := m17Seed(t, directory)

	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_ENV":           "testing",
		"APP_DEBUG":         "true",
		"APP_KEY":           "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"BCRYPT_ROUNDS":     "4",
		"DATABASE_URL":      databaseURL,
		"CACHE_STORE":       "memory",
		"COOLIFY_VERSION":   "4.0.0-m17",
		"FEATURE_STORE":     "memory",
		"INERTIA_SSR":       "false",
		"MAIL_MAILER":       "log",
		"OTEL_SDK_DISABLED": "true",
		"QUEUE_CONNECTION":  "sync",
		"SEARCH_ENGINE":     "database",
		"SESSION_DRIVER":    "memory",
		"SELF_HOSTED":       "true",
		"SMS_SENDER":        "log",
		"WORKFLOW_STORE":    "memory",
	}))

	if len(fixture.Cases) == 0 {
		t.Fatal("the fixture has no cases; run `php go/policies/testdata/m17/record.php` first")
	}

	for _, testCase := range fixture.Cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			ctx := client.Context()

			user := m17Find[models.User](t, ctx, testCase.User)
			if testCase.Token != nil {
				ctx = policies.WithToken(ctx, m17Find[models.PersonalAccessToken](t, ctx, *testCase.Token))
			}

			ability := m17Ability(t, ctx, testCase, ids)
			allow, message := m17Evaluate(ability, ctx, user)

			if allow != testCase.Expected.Allow {
				t.Fatalf("allowed = %v, PHP says %v", allow, testCase.Expected.Allow)
			}
			if testCase.Expected.Message != nil && message != *testCase.Expected.Message {
				t.Fatalf("message = %q, PHP says %q", message, *testCase.Expected.Message)
			}
		})
	}
}

// m17Evaluate runs an ability and turns its result into the recorded shape.
func m17Evaluate(ability auth.Ability[models.User], ctx context.Context, user *models.User) (bool, string) {
	err := ability(ctx, user)
	if err == nil {
		return true, ""
	}

	var denial *auth.Denial
	if errors.As(err, &denial) {
		return false, denial.Message
	}

	return false, err.Error()
}

// m17Ability builds the Go policy of a recorded ability.
func m17Ability(t *testing.T, ctx context.Context, testCase m17Case, ids map[string]any) auth.Ability[models.User] {
	t.Helper()

	id := func(name string) int64 {
		return m17ID(t, ids, testCase.Args[name])
	}

	switch testCase.Ability {
	case "team.view":
		return policies.ViewTeam(m17Find[models.Team](t, ctx, testCase.Team))
	case "team.viewSharedVariables":
		return policies.ViewTeamSharedVariables(m17Find[models.Team](t, ctx, testCase.Team))
	case "team.update":
		return policies.UpdateTeam(m17Find[models.Team](t, ctx, testCase.Team))
	case "team.delete":
		return policies.DeleteTeam(m17Find[models.Team](t, ctx, testCase.Team))
	case "team.manageMembers":
		return policies.ManageTeamMembers(m17Find[models.Team](t, ctx, testCase.Team))
	case "team.viewAdmin":
		return policies.ViewTeamAdmin(m17Find[models.Team](t, ctx, testCase.Team))
	case "project.view":
		return policies.ViewProject(m17Find[models.Project](t, ctx, id("project")))
	case "project.viewSharedVariables":
		return policies.ViewProjectSharedVariables(m17Find[models.Project](t, ctx, id("project")))
	case "project.create":
		return policies.CreateProject(testCase.Team)
	case "project.update":
		return policies.UpdateProject(m17Find[models.Project](t, ctx, id("project")))
	case "project.delete":
		return policies.DeleteProject(m17Find[models.Project](t, ctx, id("project")))
	case "environment.view":
		return policies.ViewEnvironment(m17Find[models.Environment](t, ctx, id("environment")))
	case "environment.viewSharedVariables":
		return policies.ViewEnvironmentSharedVariables(m17Find[models.Environment](t, ctx, id("environment")))
	case "environment.createInProject":
		return policies.CreateEnvironmentInProject(m17Find[models.Project](t, ctx, id("project")))
	case "environment.update":
		return policies.UpdateEnvironment(m17Find[models.Environment](t, ctx, id("environment")))
	case "environment.delete":
		return policies.DeleteEnvironment(m17Find[models.Environment](t, ctx, id("environment")))
	case "application.view":
		return policies.ViewApplication(m17Find[models.Application](t, ctx, id("application")))
	case "application.createInEnvironment":
		return policies.CreateApplicationInEnvironment(m17Find[models.Environment](t, ctx, id("environment")))
	case "application.update":
		return policies.UpdateApplication(m17Find[models.Application](t, ctx, id("application")))
	case "application.delete":
		return policies.DeleteApplication(m17Find[models.Application](t, ctx, id("application")))
	case "application.uploadBackup":
		return policies.UploadApplicationBackup(m17Find[models.Application](t, ctx, id("application")))
	case "application.deploy":
		return policies.DeployApplication(m17Find[models.Application](t, ctx, id("application")))
	case "application.viewSensitive":
		return policies.ViewApplicationSensitive(m17Find[models.Application](t, ctx, id("application")))
	case "application.manageEnvironment":
		return policies.ManageApplicationEnvironment(m17Find[models.Application](t, ctx, id("application")))
	case "applicationPreview.view":
		return policies.ViewApplicationPreview(m17Find[models.ApplicationPreview](t, ctx, id("application_preview")))
	case "applicationPreview.create":
		return policies.CreateApplicationPreview(testCase.Team)
	case "applicationPreview.update":
		return policies.UpdateApplicationPreview(m17Find[models.ApplicationPreview](t, ctx, id("application_preview")))
	case "applicationPreview.delete":
		return policies.DeleteApplicationPreview(m17Find[models.ApplicationPreview](t, ctx, id("application_preview")))
	case "applicationPreview.deploy":
		return policies.DeployApplicationPreview(m17Find[models.ApplicationPreview](t, ctx, id("application_preview")))
	case "applicationSetting.view":
		return policies.ViewApplicationSetting(m17Find[models.ApplicationSetting](t, ctx, id("application_setting")))
	case "applicationSetting.update":
		return policies.UpdateApplicationSetting(m17Find[models.ApplicationSetting](t, ctx, id("application_setting")))
	case "database.view":
		return policies.ViewDatabase(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "database.createInEnvironment":
		return policies.CreateDatabaseInEnvironment(m17Find[models.Environment](t, ctx, id("environment")))
	case "database.update":
		return policies.UpdateDatabase(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "database.delete":
		return policies.DeleteDatabase(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "database.deploy":
		return policies.DeployDatabase(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "database.manage":
		return policies.ManageDatabase(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "database.uploadBackup":
		return policies.UploadDatabaseBackup(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "database.manageBackups":
		return policies.ManageDatabaseBackups(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "database.viewSensitive":
		return policies.ViewDatabaseSensitive(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "database.manageEnvironment":
		return policies.ManageDatabaseEnvironment(m17Find[models.StandalonePostgresql](t, ctx, id("database")))
	case "service.view":
		return policies.ViewService(m17Find[models.Service](t, ctx, id("service")))
	case "service.update":
		return policies.UpdateService(m17Find[models.Service](t, ctx, id("service")))
	case "service.delete":
		return policies.DeleteService(m17Find[models.Service](t, ctx, id("service")))
	case "service.stop":
		return policies.StopService(m17Find[models.Service](t, ctx, id("service")))
	case "service.viewSensitive":
		return policies.ViewServiceSensitive(m17Find[models.Service](t, ctx, id("service")))
	case "service.manageEnvironment":
		return policies.ManageServiceEnvironment(m17Find[models.Service](t, ctx, id("service")))
	case "service.uploadBackup":
		return policies.UploadServiceBackup(m17Find[models.Service](t, ctx, id("service")))
	case "service.deploy":
		return policies.DeployService(m17Find[models.Service](t, ctx, id("service")))
	case "serviceApplication.view":
		return policies.ViewServiceApplication(m17Find[models.ServiceApplication](t, ctx, id("service_application")))
	case "serviceApplication.update":
		return policies.UpdateServiceApplication(m17Find[models.ServiceApplication](t, ctx, id("service_application")))
	case "serviceApplication.deploy":
		return policies.DeployServiceApplication(m17Find[models.ServiceApplication](t, ctx, id("service_application")))
	case "serviceApplication.delete":
		return policies.DeleteServiceApplication(m17Find[models.ServiceApplication](t, ctx, id("service_application")))
	case "serviceDatabase.view":
		return policies.ViewServiceDatabase(m17Find[models.ServiceDatabase](t, ctx, id("service_database")))
	case "serviceDatabase.update":
		return policies.UpdateServiceDatabase(m17Find[models.ServiceDatabase](t, ctx, id("service_database")))
	case "serviceDatabase.deploy":
		return policies.DeployServiceDatabase(m17Find[models.ServiceDatabase](t, ctx, id("service_database")))
	case "serviceDatabase.delete":
		return policies.DeleteServiceDatabase(m17Find[models.ServiceDatabase](t, ctx, id("service_database")))
	case "serviceDatabase.manageBackups":
		return policies.ManageServiceDatabaseBackups(m17Find[models.ServiceDatabase](t, ctx, id("service_database")))
	case "serviceDatabase.uploadBackup":
		return policies.UploadServiceDatabaseBackup(m17Find[models.ServiceDatabase](t, ctx, id("service_database")))
	case "environmentVariable.view":
		return policies.ViewEnvironmentVariable(m17Find[models.EnvironmentVariable](t, ctx, id("environment_variable")))
	case "environmentVariable.viewSensitive":
		return policies.ViewEnvironmentVariableSensitive(m17Find[models.EnvironmentVariable](t, ctx, id("environment_variable")))
	case "environmentVariable.update":
		return policies.UpdateEnvironmentVariable(m17Find[models.EnvironmentVariable](t, ctx, id("environment_variable")))
	case "environmentVariable.delete":
		return policies.DeleteEnvironmentVariable(m17Find[models.EnvironmentVariable](t, ctx, id("environment_variable")))
	case "environmentVariable.manageEnvironment":
		return policies.ManageEnvironmentVariable(m17Find[models.EnvironmentVariable](t, ctx, id("environment_variable")))
	case "sharedEnvironmentVariable.view":
		return policies.ViewSharedEnvironmentVariable(m17Find[models.SharedEnvironmentVariable](t, ctx, id("shared_variable")))
	case "sharedEnvironmentVariable.viewSensitive":
		return policies.ViewSharedEnvironmentVariableSensitive(m17Find[models.SharedEnvironmentVariable](t, ctx, id("shared_variable")))
	case "sharedEnvironmentVariable.update":
		return policies.UpdateSharedEnvironmentVariable(m17Find[models.SharedEnvironmentVariable](t, ctx, id("shared_variable")))
	case "sharedEnvironmentVariable.delete":
		return policies.DeleteSharedEnvironmentVariable(m17Find[models.SharedEnvironmentVariable](t, ctx, id("shared_variable")))
	case "resourceCreate.useTeamCredentials":
		return policies.UseTeamCredentials(testCase.Team)
	case "resourceCreate.useBuildServers":
		return policies.UseBuildServers(testCase.Team)
	case "scheduledTask.view":
		return policies.ViewScheduledTask(m17Find[models.ScheduledTask](t, ctx, id("scheduled_task")))
	case "scheduledTask.update":
		return policies.UpdateScheduledTask(m17Find[models.ScheduledTask](t, ctx, id("scheduled_task")))
	case "scheduledTask.delete":
		return policies.DeleteScheduledTask(m17Find[models.ScheduledTask](t, ctx, id("scheduled_task")))
	case "server.view":
		return policies.ViewServer(m17Find[models.Server](t, ctx, id("server")))
	case "server.viewSharedVariables":
		return policies.ViewServerSharedVariables(m17Find[models.Server](t, ctx, id("server")))
	case "server.create":
		return policies.CreateServer(testCase.Team)
	case "server.placeResource":
		return policies.PlaceResource(m17Find[models.Server](t, ctx, id("server")))
	case "server.update":
		return policies.UpdateServer(m17Find[models.Server](t, ctx, id("server")))
	case "server.transfer":
		return policies.TransferServer(m17Find[models.Server](t, ctx, id("server")))
	case "server.delete":
		return policies.DeleteServer(m17Find[models.Server](t, ctx, id("server")))
	case "server.manageProxy":
		return policies.ManageServerProxy(m17Find[models.Server](t, ctx, id("server")))
	case "privateKey.view":
		return policies.ViewPrivateKey(m17Find[models.PrivateKey](t, ctx, id("private_key")))
	case "privateKey.create":
		return policies.CreatePrivateKey(testCase.Team)
	case "privateKey.update":
		return policies.UpdatePrivateKey(m17Find[models.PrivateKey](t, ctx, id("private_key")))
	case "privateKey.delete":
		return policies.DeletePrivateKey(m17Find[models.PrivateKey](t, ctx, id("private_key")))
	case "s3Storage.view":
		return policies.ViewS3Storage(m17Find[models.S3Storage](t, ctx, id("s3_storage")))
	case "s3Storage.update":
		return policies.UpdateS3Storage(m17Find[models.S3Storage](t, ctx, id("s3_storage")))
	case "s3Storage.delete":
		return policies.DeleteS3Storage(m17Find[models.S3Storage](t, ctx, id("s3_storage")))
	case "integrationToken.view":
		return policies.ViewIntegrationToken(m17Find[models.IntegrationToken](t, ctx, id("integration_token")))
	case "integrationToken.viewAny":
		return policies.ViewAnyIntegrationToken(testCase.Team)
	case "integrationToken.update":
		return policies.UpdateIntegrationToken(m17Find[models.IntegrationToken](t, ctx, id("integration_token")))
	case "apiToken.view":
		return policies.ViewAPIToken(testCase.Team, m17Find[models.PersonalAccessToken](t, ctx, id("api_token")))
	case "apiToken.update":
		return policies.UpdateAPIToken(testCase.Team, m17Find[models.PersonalAccessToken](t, ctx, id("api_token")))
	case "apiToken.delete":
		return policies.DeleteAPIToken(testCase.Team, m17Find[models.PersonalAccessToken](t, ctx, id("api_token")))
	case "apiToken.useRoot":
		return policies.UseRootPermissions(testCase.Team)
	case "apiToken.useWrite":
		return policies.UseWritePermissions(testCase.Team)
	case "apiToken.useDeploy":
		return policies.UseDeployPermissions(testCase.Team)
	case "gitApp.view", "gitApp.update", "gitApp.delete":
		ability := map[string]string{"view": "view", "update": "update", "delete": "delete"}[lastSegment(testCase.Ability)]
		return m17GitAppAbility(t, ctx, id("git_app"), ability)
	case "gitApp.create":
		return policies.CreateGitApp(testCase.Team)
	case "gitApp.makeSystemWide":
		return policies.MakeGitAppSystemWide()
	case "cloudProviderToken.view":
		return policies.ViewCloudProviderToken(m17Find[models.CloudProviderToken](t, ctx, id("cloud_provider_token")))
	case "cloudProviderToken.viewAny":
		return policies.ViewAnyCloudProviderToken(testCase.Team)
	case "cloudProviderToken.update":
		return policies.UpdateCloudProviderToken(m17Find[models.CloudProviderToken](t, ctx, id("cloud_provider_token")))
	case "cloudInitScript.view":
		return policies.ViewCloudInitScript(m17Find[models.CloudInitScript](t, ctx, id("cloud_init_script")))
	case "cloudInitScript.update":
		return policies.UpdateCloudInitScript(m17Find[models.CloudInitScript](t, ctx, id("cloud_init_script")))
	case "tag.view":
		return policies.ViewTag(m17Find[models.Tag](t, ctx, id("tag")))
	case "tag.create":
		return policies.CreateTag(testCase.Team)
	case "tag.update":
		return policies.UpdateTag(m17Find[models.Tag](t, ctx, id("tag")))
	case "tag.delete":
		return policies.DeleteTag(m17Find[models.Tag](t, ctx, id("tag")))
	case "notification.view":
		return policies.ViewNotificationSettings(m17Find[models.DiscordNotificationSettings](t, ctx, m17ID(t, ids, "discord_notification")).TeamID)
	case "notification.update":
		return policies.UpdateNotificationSettings(m17Find[models.DiscordNotificationSettings](t, ctx, m17ID(t, ids, "discord_notification")).TeamID)
	case "instanceSettings.view":
		return policies.ViewInstanceSettings(m17Find[models.InstanceSettings](t, ctx, 0))
	case "instanceSettings.update":
		return policies.UpdateInstanceSettings(m17Find[models.InstanceSettings](t, ctx, 0))
	case "docker.view":
		return policies.ViewStandaloneDocker(m17Find[models.StandaloneDocker](t, ctx, id("destination")))
	case "docker.update":
		return policies.UpdateStandaloneDocker(m17Find[models.StandaloneDocker](t, ctx, id("destination")))
	}

	t.Fatalf("the Go policies have no case for %q", testCase.Ability)

	return nil
}

// m17GitAppAbility picks the policy of the git source the id names.
func m17GitAppAbility(t *testing.T, ctx context.Context, id int64, ability string) auth.Ability[models.User] {
	t.Helper()

	if github, found, err := m17Optional[models.GithubApp](ctx, id); err != nil {
		t.Fatal(err)
	} else if found {
		switch ability {
		case "view":
			return policies.ViewGithubApp(github)
		case "update":
			return policies.UpdateGithubApp(github)
		default:
			return policies.DeleteGithubApp(github)
		}
	}

	if gitlab, found, err := m17Optional[models.GitlabApp](ctx, id); err != nil {
		t.Fatal(err)
	} else if found {
		switch ability {
		case "view":
			return policies.ViewGitlabApp(gitlab)
		case "update":
			return policies.UpdateGitlabApp(gitlab)
		default:
			return policies.DeleteGitlabApp(gitlab)
		}
	}

	gitea, found, err := m17Optional[models.GiteaApp](ctx, id)
	if err != nil || !found {
		t.Fatalf("no git source has id %d", id)
	}

	switch ability {
	case "view":
		return policies.ViewGiteaApp(gitea)
	case "update":
		return policies.UpdateGiteaApp(gitea)
	default:
		return policies.DeleteGiteaApp(gitea)
	}
}

func lastSegment(name string) string {
	for index := len(name) - 1; index >= 0; index-- {
		if name[index] == '.' {
			return name[index+1:]
		}
	}

	return name
}

func m17Find[M any](t *testing.T, ctx context.Context, id int64) *M {
	t.Helper()

	row, err := model.Find[M](ctx, id)
	if err != nil {
		t.Fatalf("load %T row %d: %v", row, id, err)
	}

	return &row
}

func m17Optional[M any](ctx context.Context, id int64) (*M, bool, error) {
	row, err := model.Find[M](ctx, id)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, false, nil
		}

		return nil, false, err
	}

	return &row, true, nil
}

// m17ID resolves "projects.a" in the seed id map.
func m17ID(t *testing.T, ids map[string]any, path string) int64 {
	t.Helper()

	if path == "" {
		t.Fatalf("the case names no id")
	}

	var current any = ids
	for _, segment := range splitDots(path) {
		object, ok := current.(map[string]any)
		if !ok {
			t.Fatalf("the seed has no id for %q (missing %q)", path, segment)
		}
		current, ok = object[segment]
		if !ok {
			t.Fatalf("the seed has no id for %q (missing %q)", path, segment)
		}
	}

	switch value := current.(type) {
	case float64:
		return int64(value)
	case int64:
		return value
	case string:
		var id int64
		if _, err := fmt.Sscan(value, &id); err == nil {
			return id
		}
	}

	t.Fatalf("the seed id for %q is not a number: %v", path, current)

	return 0
}

func splitDots(value string) []string {
	parts := make([]string, 0, 4)
	start := 0
	for index := 0; index < len(value); index++ {
		if value[index] == '.' {
			parts = append(parts, value[start:index])
			start = index + 1
		}
	}

	return append(parts, value[start:])
}

// m17FixtureDirectory returns go/policies/testdata/m17.
func m17FixtureDirectory(t *testing.T) string {
	t.Helper()

	// go test runs in the package directory; runtime.Caller breaks under -trimpath.
	directory, err := filepath.Abs(filepath.Join("testdata", "m17"))
	if err != nil {
		t.Fatal(err)
	}

	return directory
}

func m17ReadFixture(t *testing.T, directory string) m17Fixture {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(directory, "cases.json"))
	if err != nil {
		t.Fatalf("read cases.json: %v", err)
	}

	var fixture m17Fixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode cases.json: %v", err)
	}

	return fixture
}

// m17Seed recreates the M-17 database from the PHP schema and fills it with
// seed.php. It returns the database URL for the Go application and the id map
// the seed printed, so the cases address the rows by name. A machine without
// php, psql, or the PHP packages skips the gate instead of failing the Go
// suite.
func m17Seed(t *testing.T, directory string) (string, map[string]any) {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to a Postgres to run the policy parity gate")
	}

	php, err := exec.LookPath("php")
	if err != nil {
		t.Skipf("php is not installed: %v", err)
	}
	if _, err := exec.LookPath("psql"); err != nil {
		t.Skipf("psql is not installed: %v", err)
	}

	root, err := m17RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		autoload = filepath.Join(root, "vendor", "autoload.php")
	}
	if _, err := os.Stat(autoload); err != nil {
		t.Skipf("the PHP packages are missing, set COOLIFY_PHP_AUTOLOAD: %v", err)
	}

	command := exec.Command(php, filepath.Join(directory, "seed.php"))
	command.Env = append(os.Environ(),
		"COOLIFY_PHP_AUTOLOAD="+autoload,
		"M17_DATABASE="+dbname.Name("coolify_m17"),
	)

	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("seed the policy fixture: %v\n%s", err, stderr.String())
	}
	if !json.Valid(bytes.TrimSpace(output)) {
		t.Fatalf("seed.php printed no JSON: %s", output)
	}

	var ids map[string]any
	if err := json.Unmarshal(output, &ids); err != nil {
		t.Fatalf("decode the seed ids: %v", err)
	}

	// seed.php prints the id map, not the URL. The database name is fixed.
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	parsed.Path = "/" + dbname.Name("coolify_m17")

	return parsed.String(), ids
}

// m17RepoRoot finds the repository that holds tests/Fixtures/schema.
func m17RepoRoot() (string, error) {
	directory, err := os.Getwd()
	if err != nil {
		return "", err
	}

	for candidate := directory; ; candidate = filepath.Dir(candidate) {
		if _, err := os.Stat(filepath.Join(candidate, "tests", "Fixtures", "schema", "pgsql-schema.sql")); err == nil {
			return candidate, nil
		}
		if candidate == filepath.Dir(candidate) {
			return "", errors.New("cannot find the repository root from the current directory")
		}
	}
}
