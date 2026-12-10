package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"sort"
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
	"app/tests/dbname"
)

// TestApplicationModelsRoundTripWithPHP is the gate for M-05. It inserts the
// rows the PHP models write for applications, their settings, previews, and
// deployment queue, reads them through the Go models, compares every cast and
// accessor, exercises the relationships and scopes, updates the rows, creates
// new rows through Go, and asks the PHP models to read all of it back.
func TestApplicationModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := generateM05Rows(t, php, autoload)
	dsn := prepareM05Database(t, baseURL)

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

	insertM05Rows(t, ctx, fixture)
	assertM05Values(t, ctx, fixture)
	assertM05Relationships(t, ctx)
	assertM05Scopes(t, ctx)
	assertM05DeploymentHelpers(t, ctx)

	expected := updateM05Rows(t, ctx, fixture)
	createM05Rows(t, ctx, expected)

	verifyM05WithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

type m05Fixture struct {
	AppKey string              `json:"app_key"`
	Rows   map[string][]m05Row `json:"rows"`
}

type m05Row struct {
	ID    int64          `json:"id"`
	Raw   map[string]any `json:"raw"`
	Plain map[string]any `json:"plain"`
}

// m05Tables lists the tables the gate creates, in the order their rows insert.
var m05Tables = []string{
	"teams",
	"projects",
	"environments",
	"servers",
	"server_settings",
	"standalone_dockers",
	"github_apps",
	"applications",
	"application_settings",
	"application_previews",
	"application_deployment_queues",
	"additional_destinations",
}

// m05FixtureTables are the tables whose rows the PHP fixture provides.
var m05FixtureTables = []string{
	"teams",
	"projects",
	"environments",
	"servers",
	"standalone_dockers",
	"github_apps",
	"applications",
	"application_settings",
	"application_previews",
	"application_deployment_queues",
}

func generateM05Rows(t *testing.T, php, autoload string) m05Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m05/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m05Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareM05Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m05")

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
	for i := len(m05Tables) - 1; i >= 0; i-- {
		table := m05Tables[i]
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := createM05TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	// The PHP schema dump leaves the id defaults to its ALTER statements. The
	// Go models create rows, so the test database needs the same sequences.
	for _, table := range m05Tables {
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create %s: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"'::regclass)"); err != nil {
			t.Fatalf("set the %s default: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

// createM05TableSQL reads the CREATE TABLE of one table from the PHP dump. Some
// of these tables end in a WITH clause.
func createM05TableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if with := strings.Index(rest, "\nWITH ("); with >= 0 && (end < 0 || with < end) {
		close := strings.Index(rest[with:], ");")
		if close < 0 {
			return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
		}

		return rest[:with+close+len(");")], nil
	}
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}

func insertM05Rows(t *testing.T, ctx context.Context, fixture m05Fixture) {
	t.Helper()

	for _, table := range m05FixtureTables {
		specs, ok := fixture.Rows[table]
		if !ok {
			t.Fatalf("the fixture has no %s rows", table)
		}
		for _, spec := range specs {
			values := db.Values{}
			for column, value := range spec.Raw {
				values[column] = sqlValue(value)
			}
			if err := db.Table(table).Insert(ctx, values); err != nil {
				t.Fatalf("insert %s %d: %v", table, spec.ID, err)
			}
		}
	}

	for _, settings := range []struct {
		id       int64
		serverID int64
	}{{41, 12}, {42, 13}} {
		if err := db.Table("server_settings").Insert(ctx, db.Values{
			"id":           settings.id,
			"server_id":    settings.serverID,
			"is_reachable": true,
			"is_usable":    true,
		}); err != nil {
			t.Fatalf("insert the server settings of %d: %v", settings.serverID, err)
		}
	}

	if err := db.Table("additional_destinations").Insert(ctx, db.Values{
		"id":                   501,
		"application_id":       103,
		"server_id":            13,
		"standalone_docker_id": 22,
		"status":               "running:healthy",
		"created_at":           time.Date(2026, time.December, 6, 10, 11, 12, 0, time.UTC),
		"updated_at":           time.Date(2026, time.December, 6, 10, 11, 12, 0, time.UTC),
	}); err != nil {
		t.Fatalf("insert the additional destination: %v", err)
	}
}

func assertM05Values(t *testing.T, ctx context.Context, fixture m05Fixture) {
	t.Helper()

	for _, spec := range fixture.Rows["applications"] {
		application, err := model.Find[models.Application](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read application %d: %v", spec.ID, err)
		}
		additional := []string(nil)
		if spec.ID == 103 {
			additional = []string{"running:healthy"}
		}
		assertM05Application(t, spec, &application, additional)
	}

	for _, spec := range fixture.Rows["application_settings"] {
		settings, err := model.Find[models.ApplicationSetting](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read application settings %d: %v", spec.ID, err)
		}
		m05AssertPlain(t, "application_settings", spec.Plain, &settings)
	}

	for _, spec := range fixture.Rows["application_previews"] {
		preview, err := model.Find[models.ApplicationPreview](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read preview %d: %v", spec.ID, err)
		}
		m05AssertPlain(t, "application_previews", spec.Plain, &preview)
	}

	for _, spec := range fixture.Rows["application_deployment_queues"] {
		deployment, err := model.Find[models.ApplicationDeploymentQueue](ctx, spec.ID)
		if err != nil {
			t.Fatalf("read deployment %d: %v", spec.ID, err)
		}
		m05AssertPlain(t, "application_deployment_queues", spec.Plain, &deployment)
	}
}

// assertM05Application compares the columns that hold their DB form and the
// three values that only the PHP accessors produce.
func assertM05Application(t *testing.T, spec m05Row, application *models.Application, additional []string) {
	t.Helper()

	plain := m05CopyMap(spec.Plain)
	status, hasStatus := plain["status"]
	delete(plain, "status")
	nginx, hasNginx := plain["custom_nginx_configuration"]
	delete(plain, "custom_nginx_configuration")
	aliases, hasAliases := plain["custom_network_aliases"]
	delete(plain, "custom_network_aliases")

	m05AssertPlain(t, "applications", plain, application)

	if hasStatus {
		got := application.NormalizedStatus()
		if len(additional) > 0 {
			got = application.NormalizedStatusWith(additional)
		}
		if got != fmt.Sprint(status) {
			t.Fatalf("applications.%d.status is %q, want %v", spec.ID, got, status)
		}
	}
	if hasNginx {
		decoded := ""
		if application.NginxConfiguration() != nil {
			decoded = *application.NginxConfiguration()
		}
		if decoded != fmt.Sprint(nginx) {
			t.Fatalf("applications.%d.custom_nginx_configuration decodes to %q, want %v", spec.ID, decoded, nginx)
		}
	}
	if hasAliases {
		joined := ""
		if application.CustomNetworkAliasesValue() != nil {
			joined = *application.CustomNetworkAliasesValue()
		}
		if joined != fmt.Sprint(aliases) {
			t.Fatalf("applications.%d.custom_network_aliases is %q, want %v", spec.ID, joined, aliases)
		}
	}
}

func m05AssertPlain(t *testing.T, table string, plain map[string]any, stored any) {
	t.Helper()

	value := reflect.ValueOf(stored).Elem()
	for column, want := range plain {
		field, ok := m05FieldForColumn(value.Type(), column)
		if !ok {
			t.Fatalf("%s has no field for column %s", value.Type(), column)
		}
		m05AssertField(t, table+"."+column, value.FieldByIndex(field.Index), want)
	}
}

func m05FieldForColumn(typ reflect.Type, column string) (reflect.StructField, bool) {
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if field.Tag.Get("model") != "" {
			continue
		}
		name := field.Tag.Get("db")
		if comma := strings.Index(name, ","); comma >= 0 {
			name = name[:comma]
		}
		if name == "-" {
			continue
		}
		if name == "" {
			name = m05SnakeName(field.Name)
		}
		if name == column {
			return field, true
		}
	}

	return reflect.StructField{}, false
}

func m05AssertField(t *testing.T, label string, got reflect.Value, want any) {
	t.Helper()

	for got.Kind() == reflect.Pointer {
		if got.IsNil() {
			if want != nil {
				t.Fatalf("%s is NULL, want %v", label, want)
			}
			return
		}
		got = got.Elem()
	}
	if want == nil {
		t.Fatalf("%s is %v, want NULL", label, got.Interface())
	}

	if got.Kind() == reflect.Struct && strings.HasPrefix(got.Type().Name(), "Encrypted[") {
		got = got.FieldByName("Value")
		if got.Kind() == reflect.Interface {
			got = reflect.ValueOf(got.Interface())
		}
	}

	if got.Type() == reflect.TypeFor[time.Time]() {
		value := got.Interface().(time.Time)
		expected, ok := m05ParsePHPTimestamp(fmt.Sprint(want))
		if !ok {
			t.Fatalf("%s: expected value %v is not a timestamp", label, want)
		}
		if value.Format("2006-01-02 15:04:05") != expected.Format("2006-01-02 15:04:05") {
			t.Fatalf("%s is %s, want %v", label, value, want)
		}

		return
	}

	switch got.Kind() {
	case reflect.String:
		if got.String() != fmt.Sprint(want) {
			t.Fatalf("%s is %q, want %v", label, got.String(), want)
		}
	case reflect.Bool:
		boolean, ok := want.(bool)
		if !ok || got.Bool() != boolean {
			t.Fatalf("%s is %v, want %v", label, got.Bool(), want)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		integer, ok := m05Int64(want)
		if !ok || got.Int() != integer {
			t.Fatalf("%s is %d, want %v", label, got.Int(), want)
		}
	default:
		gotJSON, err := json.Marshal(got.Interface())
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		wantJSON, err := json.Marshal(want)
		if err != nil {
			t.Fatalf("%s: %v", label, err)
		}

		var gotValue, wantValue any
		if err := json.Unmarshal(gotJSON, &gotValue); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if err := json.Unmarshal(wantJSON, &wantValue); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if !reflect.DeepEqual(gotValue, wantValue) {
			t.Fatalf("%s is %s, want %s", label, gotJSON, wantJSON)
		}
	}
}

func m05ParsePHPTimestamp(value string) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.UTC(), true
	}
	if parsed, err := time.Parse("2006-01-02 15:04:05", value); err == nil {
		return parsed, true
	}

	return time.Time{}, false
}

func m05Int64(value any) (int64, bool) {
	switch value := value.(type) {
	case int:
		return int64(value), true
	case int32:
		return int64(value), true
	case int64:
		return value, true
	case json.Number:
		integer, err := value.Int64()
		return integer, err == nil
	case float64:
		return int64(value), true
	}

	return 0, false
}

func m05SnakeName(name string) string {
	var builder strings.Builder
	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				builder.WriteByte('_')
			}
			builder.WriteRune(r + 'a' - 'A')
			continue
		}
		builder.WriteRune(r)
	}

	return builder.String()
}

func assertM05Relationships(t *testing.T, ctx context.Context) {
	t.Helper()

	application, err := model.Query[models.Application]().
		With("settings", "environment.project.team", "previews").
		Find(ctx, 101)
	if err != nil {
		t.Fatalf("load the application with its relationships: %v", err)
	}
	if application.Settings == nil || application.Settings.ID != 201 {
		t.Fatalf("the application settings are %+v", application.Settings)
	}
	if application.Environment == nil || application.Environment.Name != "production" {
		t.Fatalf("the environment is %+v", application.Environment)
	}
	if application.Environment.Project == nil || application.Environment.Project.Name != "Storefront" {
		t.Fatalf("the project is %+v", application.Environment.Project)
	}
	if application.Environment.Project.Team == nil || application.Environment.Project.Team.ID != 9 {
		t.Fatalf("the team is %+v", application.Environment.Project)
	}
	if len(application.Previews) != 2 {
		t.Fatalf("the application has %d previews, want 2 (deleted previews are hidden)", len(application.Previews))
	}
	if application.Previews[0].PullRequestID != 8 || application.Previews[1].PullRequestID != 7 {
		t.Fatalf("the previews are %+v", application.Previews)
	}
	deployments, err := application.DeploymentQueueRecords(ctx)
	if err != nil {
		t.Fatalf("load the application deployments: %v", err)
	}
	if len(deployments) != 2 {
		t.Fatalf("the application has %d deployments, want 2", len(deployments))
	}

	if !application.IsRunning() || application.IsExited() {
		t.Fatalf("the running flags are running=%v exited=%v", application.IsRunning(), application.IsExited())
	}
	if application.RealStatus() != "running:healthy" || application.NormalizedStatus() != "running:healthy" {
		t.Fatalf("the status is %q, normalized %q", application.RealStatus(), application.NormalizedStatus())
	}
	if application.IsHealthcheckDisabled() != false || !application.GitBased() || !application.CouldSetBuildCommands() {
		t.Fatalf("the application flags are healthcheck=%v git=%v commands=%v",
			application.IsHealthcheckDisabled(), application.GitBased(), application.CouldSetBuildCommands())
	}
	if !application.SupportsBuildServer() || !application.IsBuildServerEnabled() {
		t.Fatalf("the build server flags are support=%v enabled=%v",
			application.SupportsBuildServer(), application.IsBuildServerEnabled())
	}
	if !application.IsDeployable() || application.IsPRDeployable() {
		t.Fatalf("the deploy flags are auto=%v pr=%v", application.IsDeployable(), application.IsPRDeployable())
	}
	if application.IsForceHTTPSEnabled() || application.IsStripprefixEnabled() || application.IsGzipEnabled() {
		t.Fatalf("the proxy flags are https=%v stripprefix=%v gzip=%v",
			application.IsForceHTTPSEnabled(), application.IsStripprefixEnabled(), application.IsGzipEnabled())
	}
	if !application.IsLogDrainEnabled() || application.RedactsAllEnvValuesInLogs() {
		t.Fatalf("the log flags are drain=%v redactAll=%v",
			application.IsLogDrainEnabled(), application.RedactsAllEnvValuesInLogs())
	}
	if application.DeploymentType() != "source" || !application.IsGithubAppSource() {
		t.Fatalf("the deployment type is %q, github=%v", application.DeploymentType(), application.IsGithubAppSource())
	}
	public, err := application.IsPublicRepository(ctx)
	if err != nil || public {
		t.Fatalf("the public repository flag is %v, %v", public, err)
	}
	supportsWatch, err := application.SupportsWatchPaths(ctx)
	if err != nil || !supportsWatch {
		t.Fatalf("the watch path flag is %v, %v", supportsWatch, err)
	}
	if !application.IsDomainNoindexed("https://shop.example.com") || application.IsDomainNoindexed("https://other.example.com") {
		t.Fatal("the noindex domains are wrong")
	}
	if paths := application.FQDNs(); len(paths) != 2 {
		t.Fatalf("the domains are %v", paths)
	}
	if ports := application.PortsExposesArray(); !reflect.DeepEqual(ports, []string{"3000", "3001"}) {
		t.Fatalf("the exposed ports are %v", ports)
	}
	if mappings := application.PortsMappingsArray(); len(mappings) != 2 {
		t.Fatalf("the port mappings are %v", mappings)
	}
	if aliases := application.CustomNetworkAliasesList(); !reflect.DeepEqual(aliases, []string{"api", "worker"}) {
		t.Fatalf("the network aliases are %v", aliases)
	}
	if application.RestartLimitMaximum() != 4 {
		t.Fatalf("the restart limit is %d", application.RestartLimitMaximum())
	}

	server, err := application.DestinationServer(ctx)
	if err != nil || server == nil || server.Name != "Primary" {
		t.Fatalf("the destination server is %+v, %v", server, err)
	}
	if healthy, err := application.ServerStatus(ctx); err != nil || !healthy {
		t.Fatalf("the application server status is %v, %v", healthy, err)
	}

	worker, err := model.Query[models.Application]().
		With("additional_servers", "additional_networks").
		Find(ctx, 103)
	if err != nil {
		t.Fatalf("load the worker application: %v", err)
	}
	if !worker.IsExited() {
		t.Fatal("an exited application is not exited")
	}
	if got := worker.NormalizedStatusWith([]string{"running:healthy"}); got != "degraded:unhealthy" {
		t.Fatalf("the worker status is %q", got)
	}
	if len(worker.AdditionalServers) != 1 || worker.AdditionalServers[0].Name != "Replica" {
		t.Fatalf("the additional servers are %+v", worker.AdditionalServers)
	}
	if worker.AdditionalServers[0].Join.Status != "running:healthy" || worker.AdditionalServers[0].Join.StandaloneDockerID != 22 {
		t.Fatalf("the additional destination is %+v", worker.AdditionalServers[0].Join)
	}
	if len(worker.AdditionalNetworks) != 1 || worker.AdditionalNetworks[0].Network != "coolify-replica" {
		t.Fatalf("the additional networks are %+v", worker.AdditionalNetworks)
	}
	if worker.AdditionalNetworks[0].Join.ServerID != 13 {
		t.Fatalf("the additional network link is %+v", worker.AdditionalNetworks[0].Join)
	}
	if worker.DeploymentType() != "deploy_key" || worker.GitBased() != false {
		t.Fatalf("the worker deployment type is %q", worker.DeploymentType())
	}
	servers, err := worker.MaintenanceServers(ctx)
	if err != nil || len(servers) != 2 {
		t.Fatalf("the maintenance servers are %+v, %v", servers, err)
	}
	if healthy, err := worker.ServerStatus(ctx); err != nil || !healthy {
		t.Fatalf("the worker server status is %v, %v", healthy, err)
	}

	legacy, err := model.Find[models.Application](ctx, 102)
	if err != nil {
		t.Fatalf("read the deleted application: %v", err)
	}
	if !legacy.Trashed() || !legacy.StoppedAfterRestartLimit() {
		t.Fatalf("the legacy flags are trashed=%v stopped=%v", legacy.Trashed(), legacy.StoppedAfterRestartLimit())
	}

	deletedPreview, err := model.Find[models.ApplicationPreview](ctx, 303)
	if err != nil {
		t.Fatalf("read the deleted preview: %v", err)
	}
	if !deletedPreview.Trashed() {
		t.Fatal("a preview with a deleted_at value is not trashed")
	}
}

func assertM05Scopes(t *testing.T, ctx context.Context) {
	t.Helper()

	owned, err := models.ApplicationsOwnedByTeam(9).Get(ctx)
	if err != nil {
		t.Fatalf("list the team's applications: %v", err)
	}
	if names := m05ApplicationNames(owned); !reflect.DeepEqual(names, []string{"Storefront", "Worker"}) {
		t.Fatalf("the team applications are %v", names)
	}

	environment, err := models.ApplicationsOfEnvironment(31).Get(ctx)
	if err != nil {
		t.Fatalf("list the environment's applications: %v", err)
	}
	if names := m05ApplicationNames(environment); !reflect.DeepEqual(names, []string{"Legacy", "Storefront", "Worker"}) {
		t.Fatalf("the environment applications are %v", names)
	}

	ids, err := models.ApplicationIDsOwnedByTeam(ctx, 9)
	if err != nil {
		t.Fatalf("list the team's application ids: %v", err)
	}
	sort.Strings(ids)
	if !reflect.DeepEqual(ids, []string{"101", "102", "103"}) {
		t.Fatalf("the team application ids are %v", ids)
	}

	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		Scope(models.DeploymentQueuesForApplications(ids)).
		Get(ctx)
	if err != nil {
		t.Fatalf("list the team's deployments: %v", err)
	}
	if len(deployments) != 3 {
		t.Fatalf("the team has %d deployments, want 3", len(deployments))
	}
}

func assertM05DeploymentHelpers(t *testing.T, ctx context.Context) {
	t.Helper()

	application, err := model.Find[models.Application](ctx, 101)
	if err != nil {
		t.Fatalf("read the application: %v", err)
	}
	last, err := application.LastSuccessfulDeployment(ctx)
	if err != nil || last == nil || last.ID != 401 {
		t.Fatalf("the last successful deployment is %+v, %v", last, err)
	}
	if inProgress, err := application.IsDeploymentInProgress(ctx); err != nil || !inProgress {
		t.Fatalf("the in-progress flag is %v, %v", inProgress, err)
	}
	if recent, err := application.HasDeploymentsInLastDays(ctx, 30); err != nil || !recent {
		t.Fatalf("the recent deployment flag is %v, %v", recent, err)
	}

	legacy, err := model.Find[models.Application](ctx, 102)
	if err != nil {
		t.Fatalf("read the legacy application: %v", err)
	}
	if inProgress, err := legacy.IsDeploymentInProgress(ctx); err != nil || inProgress {
		t.Fatalf("the legacy in-progress flag is %v, %v", inProgress, err)
	}

	preview, err := models.FindPreviewByApplicationAndPullID(ctx, 101, 7)
	if err != nil || preview.ID != 301 || !preview.IsRunning() {
		t.Fatalf("the preview is %+v, %v", preview, err)
	}
	if preview.RestartLimitMaximum() != 3 {
		t.Fatalf("the preview restart limit is %d", preview.RestartLimitMaximum())
	}
	if err := model.Load(ctx, preview, "application"); err != nil {
		t.Fatalf("load the preview application: %v", err)
	}
	if preview.RestartLimitMaximum() != 4 {
		t.Fatalf("the preview restart limit with its application is %d", preview.RestartLimitMaximum())
	}
	if err := preview.RecordSameRepository(ctx, false); err != nil {
		t.Fatalf("record the same repository flag: %v", err)
	}
	reloaded, err := model.Find[models.ApplicationPreview](ctx, 301)
	if err != nil || reloaded.IsSameRepository {
		t.Fatalf("the same repository flag is %v, %v", reloaded.IsSameRepository, err)
	}

	blocked, err := model.Find[models.ApplicationDeploymentQueue](ctx, 401)
	if err != nil {
		t.Fatalf("read the blocked deployment: %v", err)
	}
	if !blocked.IsImageScanBlocked() || blocked.IsImageScanSkipped() {
		t.Fatalf("the blocked flags are blocked=%v skipped=%v", blocked.IsImageScanBlocked(), blocked.IsImageScanSkipped())
	}
	if output := blocked.GetOutput("build"); output == nil || *output != "line one" {
		t.Fatalf("the build output is %v", output)
	}
	if message := blocked.CommitMessageValue(); message == nil || *message != "Fix <script> & ship" {
		t.Fatalf("the commit message is %v", message)
	}
	server, err := blocked.Server(ctx)
	if err != nil || server == nil || server.ID != 12 {
		t.Fatalf("the deployment server is %+v, %v", server, err)
	}
	if err := model.Load(ctx, &blocked, "application"); err != nil {
		t.Fatalf("load the deployment application: %v", err)
	}
	if blocked.Application == nil || blocked.Application.ID != 101 {
		t.Fatalf("the deployment application is %+v", blocked.Application)
	}
	deploymentServer, err := application.DeploymentServer(ctx, &blocked)
	if err != nil || deploymentServer == nil || deploymentServer.ID != 12 {
		t.Fatalf("the application deployment server is %+v, %v", deploymentServer, err)
	}

	queued, err := model.Find[models.ApplicationDeploymentQueue](ctx, 402)
	if err != nil {
		t.Fatalf("read the queued deployment: %v", err)
	}
	if queued.IsImageScanBlocked() || !queued.IsImageScanSkipped() {
		t.Fatalf("the queued flags are blocked=%v skipped=%v", queued.IsImageScanBlocked(), queued.IsImageScanSkipped())
	}
	if queued.CommitMessageValue() != nil {
		t.Fatal("a deployment without a commit message returns one")
	}
	if err := queued.SetStatus(ctx, models.DeploymentFinished); err != nil {
		t.Fatalf("finish the queued deployment: %v", err)
	}
	finished, err := model.Find[models.ApplicationDeploymentQueue](ctx, 402)
	if err != nil || finished.FinishedAt == nil {
		t.Fatalf("the finished deployment is %+v, %v", finished, err)
	}
}

func m05ApplicationNames(applications []models.Application) []string {
	names := make([]string, 0, len(applications))
	for _, application := range applications {
		names = append(names, application.Name)
	}

	return names
}

func updateM05Rows(t *testing.T, ctx context.Context, fixture m05Fixture) map[string][]m05Row {
	t.Helper()

	expected := map[string][]m05Row{}
	for _, table := range []string{"applications", "application_settings", "application_previews", "application_deployment_queues"} {
		for _, spec := range fixture.Rows[table] {
			expected[table] = append(expected[table], m05Row{ID: spec.ID, Plain: m05CopyMap(spec.Plain)})
		}
	}

	// The helper test finished deployment 402 before this step.
	m05SetPlain(t, expected, "application_deployment_queues", 402, map[string]any{"status": "finished"})

	application, err := model.Find[models.Application](ctx, 101)
	if err != nil {
		t.Fatalf("read the application: %v", err)
	}
	if err := model.Update(ctx, &application, db.Values{
		"name":                       "Storefront Renamed",
		"fqdn":                       "https://New.Example.com:9443,https://shop.example.com",
		"status":                     "exited (unhealthy)",
		"install_command":            "  echo hi  ",
		"base_directory":             "app",
		"publish_directory":          "dist/",
		"custom_nginx_configuration": "server { listen 8080; }",
		"custom_network_aliases":     "lead dev, api, lead dev",
		"watch_paths":                "/src/\n !/docs/",
		"dockerfile_location":        "/app/Dockerfile/",
		"custom_labels":              "traefik.enable=true",
	}); err != nil {
		t.Fatalf("update the application: %v", err)
	}
	updatedApplication, err := model.Find[models.Application](ctx, 101)
	if err != nil {
		t.Fatalf("read the updated application: %v", err)
	}
	m05SetPlain(t, expected, "applications", 101, map[string]any{
		"name":                       "Storefront Renamed",
		"fqdn":                       "https://New.Example.com,https://shop.example.com",
		"domain_port_overrides":      map[string]int{"https://New.Example.com": 9443},
		"status":                     "exited:unhealthy",
		"install_command":            "echo hi",
		"base_directory":             "/app",
		"publish_directory":          "/dist/",
		"custom_nginx_configuration": "server { listen 8080; }",
		"custom_network_aliases":     "lead-dev,api",
		"watch_paths":                "src/\n!docs/",
		"dockerfile_location":        "/app/Dockerfile",
		"custom_labels":              "traefik.enable=true",
		"noindex_domains":            []string{"https://shop.example.com"},
		"last_online_at":             m05DBTime(updatedApplication.LastOnlineAt),
		"updated_at":                 m05PHPTime(*updatedApplication.UpdatedAt),
	})

	settings, err := model.Find[models.ApplicationSetting](ctx, 201)
	if err != nil {
		t.Fatalf("read the application settings: %v", err)
	}
	if err := model.Update(ctx, &settings, db.Values{
		"is_auto_deploy_enabled":        false,
		"is_force_https_enabled":        true,
		"is_stripprefix_enabled":        true,
		"is_gzip_enabled":               true,
		"redact_all_env_values_in_logs": true,
		"is_image_scan_enabled":         true,
		"docker_images_to_keep":         1,
		"gpu_count":                     "all",
		"gpu_options":                   "driver=opengl",
		"stop_grace_period":             0,
		"rolling_update_drain_seconds":  500,
	}); err != nil {
		t.Fatalf("update the application settings: %v", err)
	}
	updatedSettings, err := model.Find[models.ApplicationSetting](ctx, 201)
	if err != nil {
		t.Fatalf("read the updated settings: %v", err)
	}
	m05SetPlain(t, expected, "application_settings", 201, map[string]any{
		"is_auto_deploy_enabled":        false,
		"is_force_https_enabled":        true,
		"is_stripprefix_enabled":        true,
		"is_gzip_enabled":               true,
		"redact_all_env_values_in_logs": true,
		"is_image_scan_enabled":         true,
		"docker_images_to_keep":         1,
		"gpu_count":                     "all",
		"gpu_options":                   "driver=opengl",
		"stop_grace_period":             0,
		"rolling_update_drain_seconds":  500,
		"updated_at":                    m05PHPTime(*updatedSettings.UpdatedAt),
	})
	if updatedSettings.StopGracePeriodSeconds() != models.DefaultStopGracePeriodSeconds {
		t.Fatalf("an out-of-range stop grace returns %d", updatedSettings.StopGracePeriodSeconds())
	}
	if updatedSettings.RollingUpdateDrain() != models.MaxRollingUpdateDrainSeconds {
		t.Fatalf("an out-of-range drain returns %d", updatedSettings.RollingUpdateDrain())
	}
	device := updatedSettings.GpuDeviceReservation()
	if device.Count != "all" || device.Options["driver"] != "opengl" || len(device.Capabilities) != 1 {
		t.Fatalf("the GPU reservation is %+v", device)
	}

	workerSettings, err := model.Find[models.ApplicationSetting](ctx, 203)
	if err != nil {
		t.Fatalf("read the worker settings: %v", err)
	}
	if err := model.Update(ctx, &workerSettings, db.Values{"is_static": true}); err != nil {
		t.Fatalf("make the worker static: %v", err)
	}
	workerSettings, err = model.Find[models.ApplicationSetting](ctx, 203)
	if err != nil {
		t.Fatalf("read the updated worker settings: %v", err)
	}
	staticWorker, err := model.Find[models.Application](ctx, 103)
	if err != nil {
		t.Fatalf("read the static worker: %v", err)
	}
	if staticWorker.PortsExposes == nil || *staticWorker.PortsExposes != "80" {
		t.Fatalf("a static application exposes %v", staticWorker.PortsExposes)
	}
	m05SetPlain(t, expected, "application_settings", 203, map[string]any{
		"is_static":  true,
		"updated_at": m05PHPTime(*workerSettings.UpdatedAt),
	})

	preview, err := model.Find[models.ApplicationPreview](ctx, 301)
	if err != nil {
		t.Fatalf("read the preview: %v", err)
	}
	if err := model.Update(ctx, &preview, db.Values{
		"status":                  "exited",
		"fqdn":                    "https://8.shop.example.com:8443",
		"keeps_production_values": false,
	}); err != nil {
		t.Fatalf("update the preview: %v", err)
	}
	updatedPreview, err := model.Find[models.ApplicationPreview](ctx, 301)
	if err != nil {
		t.Fatalf("read the updated preview: %v", err)
	}
	m05SetPlain(t, expected, "application_previews", 301, map[string]any{
		"status":                  "exited",
		"fqdn":                    "https://8.shop.example.com",
		"domain_port_overrides":   map[string]int{"https://8.shop.example.com": 8443},
		"keeps_production_values": false,
		"is_same_repository":      false,
		"last_online_at":          m05DBTime(updatedPreview.LastOnlineAt),
		"updated_at":              m05PHPTime(*updatedPreview.UpdatedAt),
	})

	deployment, err := model.Find[models.ApplicationDeploymentQueue](ctx, 401)
	if err != nil {
		t.Fatalf("read the deployment: %v", err)
	}
	if err := model.Update(ctx, &deployment, db.Values{
		"commit_message": nil,
		"is_webhook":     false,
	}); err != nil {
		t.Fatalf("update the deployment: %v", err)
	}
	updatedDeployment, err := model.Find[models.ApplicationDeploymentQueue](ctx, 401)
	if err != nil {
		t.Fatalf("read the updated deployment: %v", err)
	}
	m05SetPlain(t, expected, "application_deployment_queues", 401, map[string]any{
		"commit_message": nil,
		"is_webhook":     false,
		"updated_at":     m05PHPTime(*updatedDeployment.UpdatedAt),
	})

	return expected
}

func createM05Rows(t *testing.T, ctx context.Context, expected map[string][]m05Row) {
	t.Helper()

	destinationID, sourceID := int64(21), int64(3)
	created := models.Application{
		Name:                     "Fresh",
		BuildPack:                models.BuildPackNixpacks,
		GitRepository:            " acme/fresh ",
		GitBranch:                " main ",
		FQDN:                     m05StringPointer("https://Fresh.Example.com:443"),
		Status:                   "running (healthy)",
		InstallCommand:           m05StringPointer("  npm ci  "),
		CustomNginxConfiguration: m05StringPointer("server {}"),
		WatchPaths:               m05StringPointer("/apps/\n! /apps/docs/"),
		CustomNetworkAliases:     m05StringPointer("web, api"),
		HealthCheckEnabled:       true,
		EnvironmentID:            31,
		DestinationType:          m05StringPointer(`App\Models\StandaloneDocker`),
		DestinationID:            &destinationID,
		SourceType:               m05StringPointer(models.GithubAppMorphName),
		SourceID:                 &sourceID,
	}
	if err := model.Create(ctx, &created); err != nil {
		t.Fatalf("create the application: %v", err)
	}
	if created.UUID == "" || created.ManualWebhookSecretGithub == nil || created.ComposeParsingVersion != models.ApplicationParserVersion {
		t.Fatalf("the created application hooks did not run: %+v", created)
	}
	m05AppendPlain(t, expected, "applications", created.ID, map[string]any{
		"uuid":                            created.UUID,
		"name":                            "Fresh",
		"git_repository":                  "acme/fresh",
		"git_branch":                      "main",
		"build_pack":                      "nixpacks",
		"base_directory":                  "/",
		"fqdn":                            "https://Fresh.Example.com",
		"domain_port_overrides":           map[string]int{"https://Fresh.Example.com": 443},
		"status":                          "running:healthy",
		"install_command":                 "npm ci",
		"custom_nginx_configuration":      "server {}",
		"custom_network_aliases":          "web,api",
		"watch_paths":                     "apps/\n!apps/docs/",
		"compose_parsing_version":         models.ApplicationParserVersion,
		"manual_webhook_secret_github":    created.ManualWebhookSecretGithub.Value,
		"manual_webhook_secret_gitlab":    created.ManualWebhookSecretGitlab.Value,
		"manual_webhook_secret_bitbucket": created.ManualWebhookSecretBitbucket.Value,
		"manual_webhook_secret_gitea":     created.ManualWebhookSecretGitea.Value,
		"last_online_at":                  m05DBTime(created.LastOnlineAt),
		"health_check_enabled":            true,
		"environment_id":                  int64(31),
		"destination_type":                `App\Models\StandaloneDocker`,
		"destination_id":                  destinationID,
		"source_type":                     models.GithubAppMorphName,
		"source_id":                       sourceID,
	})

	settings := models.ApplicationSetting{ApplicationID: created.ID}
	if err := model.Create(ctx, &settings); err != nil {
		t.Fatalf("create the application settings: %v", err)
	}
	if !settings.IsImageScanEnabled {
		t.Fatal("a new settings row does not get the image scan default")
	}
	m05AppendPlain(t, expected, "application_settings", settings.ID, map[string]any{
		"application_id":        created.ID,
		"is_image_scan_enabled": true,
		"is_static":             false,
	})

	preview := models.ApplicationPreview{
		ApplicationID:      created.ID,
		PullRequestID:      12,
		PullRequestHtmlURL: "https://github.com/acme/fresh/pull/12",
		Status:             "running (healthy)",
		FQDN:               m05StringPointer("https://12.Fresh.Example.com:8443"),
	}
	if err := model.Create(ctx, &preview); err != nil {
		t.Fatalf("create the preview: %v", err)
	}
	if preview.UUID == "" || preview.LastOnlineAt.IsZero() {
		t.Fatalf("the created preview hooks did not run: %+v", preview)
	}
	m05AppendPlain(t, expected, "application_previews", preview.ID, map[string]any{
		"uuid":                  preview.UUID,
		"application_id":        created.ID,
		"pull_request_id":       int32(12),
		"pull_request_html_url": "https://github.com/acme/fresh/pull/12",
		"fqdn":                  "https://12.Fresh.Example.com",
		"domain_port_overrides": map[string]int{"https://12.Fresh.Example.com": 8443},
		"status":                "running (healthy)",
		"last_online_at":        m05DBTime(preview.LastOnlineAt),
	})

	deployment := models.ApplicationDeploymentQueue{
		ApplicationID:  fmt.Sprint(created.ID),
		DeploymentUUID: "deploy-404",
		Commit:         "cafe",
		Status:         models.DeploymentFinished,
	}
	if err := model.Create(ctx, &deployment); err != nil {
		t.Fatalf("create the deployment: %v", err)
	}
	if deployment.FinishedAt == nil {
		t.Fatal("a deployment created as finished has no end time")
	}
	m05AppendPlain(t, expected, "application_deployment_queues", deployment.ID, map[string]any{
		"application_id":  fmt.Sprint(created.ID),
		"deployment_uuid": "deploy-404",
		"commit":          "cafe",
		"status":          "finished",
		"finished_at":     m05PHPTime(*deployment.FinishedAt),
	})
}

func m05SetPlain(t *testing.T, expected map[string][]m05Row, table string, id int64, values map[string]any) {
	t.Helper()

	for i := range expected[table] {
		if expected[table][i].ID != id {
			continue
		}
		for column, value := range values {
			expected[table][i].Plain[column] = value
		}

		return
	}

	t.Fatalf("no expected row for %s %d", table, id)
}

func m05AppendPlain(t *testing.T, expected map[string][]m05Row, table string, id int64, values map[string]any) {
	t.Helper()

	for i := range expected[table] {
		if expected[table][i].ID == id {
			for column, value := range values {
				expected[table][i].Plain[column] = value
			}

			return
		}
	}
	expected[table] = append(expected[table], m05Row{ID: id, Plain: values})
}

func m05CopyMap(values map[string]any) map[string]any {
	copied := make(map[string]any, len(values))
	for key, value := range values {
		copied[key] = value
	}

	return copied
}

func m05PHPTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000Z")
}

func m05DBTime(value time.Time) string {
	return value.UTC().Format("2006-01-02 15:04:05")
}

func m05StringPointer(value string) *string {
	return &value
}

func verifyM05WithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string][]m05Row) {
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

	command := exec.Command(php, "testdata/m05/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}
