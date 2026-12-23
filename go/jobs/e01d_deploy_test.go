package jobs

// E-01d: the deployment job gaps. These tests build a database of this task's
// own from the PHP schema and check the claim of a redelivered job, the
// deployments of additional destinations, and the configuration snapshot.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"

	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

func TestE01DClaimDeploymentKeepsTheFirstWorker(t *testing.T) {
	ctx, _, _ := e01dDatabase(t)
	row := e01dSeedDeployment(t, ctx, "parent-deployment-uuid", models.DeploymentInProgress)

	now := time.Now().UTC()
	claimed, err := e01dClaimDeploymentFor(ctx, &row, "attempt-a", "worker-a", now)
	if err != nil || !claimed {
		t.Fatalf("the first worker did not claim the row: claimed=%v err=%v", claimed, err)
	}
	claimed, err = e01dClaimDeploymentFor(ctx, &row, "attempt-b", "worker-b", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if claimed {
		t.Fatal("another live attempt claimed a row that the first worker owns")
	}

	if _, err := db.Table("application_deployment_queues").WhereEq("id", row.ID).
		Update(ctx, db.Values{"updated_at": now.Add(-2 * e01dClaimStaleAfter)}); err != nil {
		t.Fatalf("age the row: %v", err)
	}
	claimed, err = e01dClaimDeploymentFor(ctx, &row, "attempt-b", "worker-b", now)
	if err != nil || !claimed {
		t.Fatalf("a stale row was not claimed by the redelivered job: claimed=%v err=%v", claimed, err)
	}
}

func TestE01DAdditionalDestinationsQueueOneChild(t *testing.T) {
	ctx, client, _ := e01dDatabase(t)
	fake := queuetest.New(client)

	e01dSeedApplication(t, ctx)
	parent := e01dSeedDeployment(t, ctx, "parent-deployment-uuid", models.DeploymentInProgress)

	application, err := model.Query[models.Application]().
		With("settings", "environment.project", "additional_networks").
		Find(ctx, 1)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	view := e01bNewDeploymentQueue(ctx, &parent)
	queued, err := e01dDeployToAdditionalDestinations(ctx, view, &application)
	if err != nil {
		t.Fatalf("deploy to the additional destinations: %v", err)
	}
	if queued != 1 {
		t.Fatalf("queued %d deployments, want 1: %+v", queued, e01bStringValue(view.row.Logs))
	}

	children, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("parent_deployment_uuid", parent.DeploymentUUID).
		Get(ctx)
	if err != nil {
		t.Fatalf("read the child deployments: %v", err)
	}
	if len(children) != 1 {
		t.Fatalf("got %d child deployments, want 1", len(children))
	}
	child := children[0]
	if child.Status != models.DeploymentInProgress {
		t.Errorf("child status = %q, want in_progress", child.Status)
	}
	if child.ServerID == nil || *child.ServerID != 2 {
		t.Errorf("child server = %v, want the second server", child.ServerID)
	}
	if child.DestinationID == nil || *child.DestinationID != "2" {
		t.Errorf("child destination = %v, want the second destination", child.DestinationID)
	}
	if child.Commit != parent.Commit {
		t.Errorf("child commit = %q, want the parent commit %q", child.Commit, parent.Commit)
	}
	fake.AssertPushed[ApplicationDeployment](func(job queuetest.Job[ApplicationDeployment]) bool {
		return job.Job.DeploymentQueueID == child.ID
	})
}

func TestE01DConfigurationSnapshotIsStoredAndDiffed(t *testing.T) {
	ctx, _, _ := e01dDatabase(t)
	e01dSeedApplication(t, ctx)
	e01dSeedVariable(t, ctx, "BUILD_TOKEN", "first", true)
	e01dSeedVariable(t, ctx, "RUNTIME_ONLY", "value", false)

	first := e01dSeedDeployment(t, ctx, "config-deployment-1", models.DeploymentFinished)
	application, err := model.Query[models.Application]().Find(ctx, 1)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	if err := e01dMarkConfigurationApplied(ctx, &application, &first); err != nil {
		t.Fatalf("store the first configuration: %v", err)
	}

	stored, err := model.Find[models.ApplicationDeploymentQueue](ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ConfigurationHash == nil || *stored.ConfigurationHash == "" {
		t.Fatal("the deployment stores no configuration hash")
	}
	if stored.ConfigurationSnapshot == nil {
		t.Fatal("the deployment stores no configuration snapshot")
	}
	snapshot, ok := stored.ConfigurationSnapshot.Value.(map[string]any)
	if !ok {
		t.Fatalf("the snapshot is a %T, want an object", stored.ConfigurationSnapshot.Value)
	}
	if snapshot["schema_version"] != float64(1) && snapshot["schema_version"] != 1 {
		t.Errorf("schema_version = %v, want 1", snapshot["schema_version"])
	}
	reloaded, err := model.Find[models.Application](ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.ConfigHash == nil || *reloaded.ConfigHash != *stored.ConfigurationHash {
		t.Errorf("application config_hash = %v, want %q", reloaded.ConfigHash, *stored.ConfigurationHash)
	}

	if _, err := db.Table("environment_variables").WhereEq("key", "BUILD_TOKEN").
		Update(ctx, db.Values{"value": e01dEncryptedValue(t, ctx, "second")}); err != nil {
		t.Fatalf("change the build variable: %v", err)
	}
	second := e01dSeedDeployment(t, ctx, "config-deployment-2", models.DeploymentFinished)
	application, err = model.Query[models.Application]().Find(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := e01dMarkConfigurationApplied(ctx, &application, &second); err != nil {
		t.Fatalf("store the second configuration: %v", err)
	}
	stored, err = model.Find[models.ApplicationDeploymentQueue](ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ConfigurationDiff == nil {
		t.Fatal("the second deployment stores no configuration diff")
	}
	diff, ok := stored.ConfigurationDiff.Value.(map[string]any)
	if !ok {
		t.Fatalf("the diff is a %T, want an object", stored.ConfigurationDiff.Value)
	}
	if requires, _ := diff["requires_build"].(bool); !requires {
		t.Errorf("the diff does not require a build: %+v", diff)
	}
	if count, _ := diff["count"].(float64); count == 0 {
		t.Errorf("the diff has no changes: %+v", diff)
	}

	requiresBuild, err := e01dRequiresBuild(ctx, &application)
	if err != nil {
		t.Fatalf("read the pending configuration: %v", err)
	}
	if requiresBuild {
		t.Fatal("an unchanged configuration asked for a build")
	}
	if _, err := db.Table("environment_variables").WhereEq("key", "BUILD_TOKEN").
		Update(ctx, db.Values{"value": e01dEncryptedValue(t, ctx, "third")}); err != nil {
		t.Fatalf("change the build variable again: %v", err)
	}
	requiresBuild, err = e01dRequiresBuild(ctx, &application)
	if err != nil {
		t.Fatalf("read the pending configuration: %v", err)
	}
	if !requiresBuild {
		t.Fatal("a changed build-time variable did not ask for a build")
	}
}

func TestE01DMultiServerTarget(t *testing.T) {
	running := []models.ApplicationDeploymentQueue{
		{DeploymentUUID: "child-1", Status: models.DeploymentFinished},
		{DeploymentUUID: "child-2", Status: models.DeploymentInProgress},
	}
	if _, _, done := e01dMultiServerTarget("parent", running); done {
		t.Fatal("a running child ended the multi-server notification")
	}

	succeeded := []models.ApplicationDeploymentQueue{
		{DeploymentUUID: "child-1", Status: models.DeploymentFinished},
		{DeploymentUUID: "child-2", Status: models.DeploymentFinished},
	}
	uuid, success, done := e01dMultiServerTarget("parent", succeeded)
	if !done || !success || uuid != "parent" {
		t.Fatalf("all-finished target = %q %v %v, want parent true true", uuid, success, done)
	}

	failed := []models.ApplicationDeploymentQueue{
		{DeploymentUUID: "child-1", Status: models.DeploymentFinished},
		{DeploymentUUID: "child-2", Status: models.DeploymentFailed},
	}
	uuid, success, done = e01dMultiServerTarget("parent", failed)
	if !done || success || uuid != "child-2" {
		t.Fatalf("failed target = %q %v %v, want child-2 false true", uuid, success, done)
	}
}

var e01dTables = []string{
	"teams",
	"projects",
	"environments",
	"private_keys",
	"servers",
	"server_settings",
	"standalone_dockers",
	"swarm_dockers",
	"ssl_certificates",
	"applications",
	"application_settings",
	"environment_variables",
	"local_persistent_volumes",
	"local_file_volumes",
	"application_deployment_queues",
	"additional_destinations",
}

func e01dDatabase(t *testing.T) (context.Context, *laraveltest.Client, string) {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the E-01d database tests")
	}
	dsn := e01dPrepareDatabase(t, baseURL)

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Jobs:     All,
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_URL":              "http://localhost:8000",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         dsn,
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))

	return client.Context(), client, dsn
}

func e01dPrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	name := dbname.Name("coolify_e01d")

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
	for _, table := range e01dTables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
	}
	for _, table := range e01dTables {
		ddl, err := e01dCreateTableSQL(string(dump), table)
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

func e01dCreateTableSQL(dump, table string) (string, error) {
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
	tail := rest[end+2:]
	if strings.HasPrefix(tail, ";") {
		return rest[:end+3], nil
	}
	if strings.HasPrefix(tail, "\nWITH") {
		semicolon := strings.Index(tail, ";")
		if semicolon < 0 {
			return "", fmt.Errorf("the CREATE TABLE for %s has no statement end", table)
		}

		return rest[:end+2+semicolon+1], nil
	}

	return "", fmt.Errorf("the CREATE TABLE for %s has an unknown end", table)
}

func e01dSeedApplication(t *testing.T, ctx context.Context) {
	t.Helper()

	if err := db.Table("teams").Insert(ctx, db.Values{
		"id":                    1,
		"name":                  "Golden Team",
		"personal_team":         false,
		"show_boarding":         false,
		"is_mcp_server_enabled": true,
	}); err != nil {
		t.Fatalf("insert the team: %v", err)
	}
	if err := db.Table("projects").Insert(ctx, db.Values{
		"id": 1, "uuid": "goldenproject000000001", "name": "Golden Project", "team_id": 1,
	}); err != nil {
		t.Fatalf("insert the project: %v", err)
	}
	if err := db.Table("environments").Insert(ctx, db.Values{
		"id": 1, "uuid": "goldenenvironment0001", "name": "production", "project_id": 1,
	}); err != nil {
		t.Fatalf("insert the environment: %v", err)
	}
	for _, server := range []struct {
		id   int64
		name string
		ip   string
		uuid string
	}{
		{1, "golden-server", "10.0.0.1", "goldenserver000000000001"},
		{2, "replica-server", "10.0.0.2", "goldenserver000000000002"},
	} {
		if err := db.Table("servers").Insert(ctx, db.Values{
			"id":             server.id,
			"uuid":           server.uuid,
			"name":           server.name,
			"ip":             server.ip,
			"team_id":        1,
			"private_key_id": 0,
			"proxy":          `{"type":"NONE"}`,
		}); err != nil {
			t.Fatalf("insert server %d: %v", server.id, err)
		}
		if err := db.Table("standalone_dockers").Insert(ctx, db.Values{
			"id":        server.id,
			"uuid":      fmt.Sprintf("goldendest%012d", server.id),
			"name":      "coolify",
			"network":   "coolify",
			"server_id": server.id,
		}); err != nil {
			t.Fatalf("insert the destination of server %d: %v", server.id, err)
		}
	}
	if err := db.Table("applications").Insert(ctx, db.Values{
		"id":               1,
		"uuid":             "goldenapp0000000000001",
		"name":             "golden-app",
		"git_repository":   "https://example.com/golden/app.git",
		"git_branch":       "main",
		"build_pack":       "dockerfile",
		"environment_id":   1,
		"destination_id":   1,
		"destination_type": `App\Models\StandaloneDocker`,
	}); err != nil {
		t.Fatalf("insert the application: %v", err)
	}
	if err := db.Table("application_settings").Insert(ctx, db.Values{
		"id":             1,
		"application_id": 1,
	}); err != nil {
		t.Fatalf("insert the application settings: %v", err)
	}
	if err := db.Table("additional_destinations").Insert(ctx, db.Values{
		"id":                   1,
		"application_id":       1,
		"server_id":            2,
		"standalone_docker_id": 2,
		"status":               "exited",
	}); err != nil {
		t.Fatalf("insert the additional destination: %v", err)
	}
}

func e01dSeedDeployment(t *testing.T, ctx context.Context, uuid string, status models.ApplicationDeploymentStatus) models.ApplicationDeploymentQueue {
	t.Helper()

	serverID := int32(1)
	destinationID := "1"
	row := models.ApplicationDeploymentQueue{
		ApplicationID:  "1",
		DeploymentUUID: uuid,
		PullRequestID:  0,
		Commit:         "abc123",
		Status:         status,
		ServerID:       &serverID,
		DestinationID:  &destinationID,
	}
	if err := model.Create(ctx, &row); err != nil {
		t.Fatalf("insert deployment %s: %v", uuid, err)
	}

	return row
}

func e01dSeedVariable(t *testing.T, ctx context.Context, key, value string, buildtime bool) {
	t.Helper()

	variable := models.EnvironmentVariable{
		Key:              key,
		Value:            &crypt.Encrypted[string]{Value: e01dSerializedValue(value)},
		ResourceableType: e01dStringPointer(models.ApplicationMorphName),
		ResourceableID:   e01dInt64Pointer(1),
		IsRuntime:        true,
		IsBuildtime:      buildtime,
		IsPreview:        false,
	}
	if err := model.Create(ctx, &variable); err != nil {
		t.Fatalf("insert environment variable %s: %v", key, err)
	}
}

func e01dEncryptedValue(t *testing.T, ctx context.Context, value string) any {
	t.Helper()

	encrypted, err := crypt.EncryptString(ctx, e01dSerializedValue(value))
	if err != nil {
		t.Fatalf("encrypt the value: %v", err)
	}

	return encrypted
}

// e01dSerializedValue is the PHP serialized string that an environment variable
// column holds.
func e01dSerializedValue(value string) string {
	return fmt.Sprintf(`s:%d:"%s";`, len(value), value)
}

func e01dInt64Pointer(value int64) *int64 {
	return &value
}
