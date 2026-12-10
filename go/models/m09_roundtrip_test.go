package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"reflect"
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

// TestServiceModelsRoundTripWithPHP is the gate for M-09. It inserts the rows
// the PHP models write for services, their applications and their databases,
// reads them through the Go models, compares every cast value, checks the
// relationships and scopes, updates them, and asks the PHP models to read the
// rows Go wrote back.
func TestServiceModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := generateM09Rows(t, php, autoload)
	dsn := prepareM09Database(t, baseURL)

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
	})).TravelTo(m09LastOnlineAt).Freeze()
	ctx := client.Context()

	insertM09Rows(t, ctx, fixture)
	assertM09Values(t, ctx, fixture)
	assertM09Relationships(t, ctx)
	assertM09Scopes(t, ctx)
	assertM09ApplicationDomains(t)
	assertM09DatabaseTypes(t)
	assertM09Creating(t, ctx)
	expected := updateM09Rows(t, ctx, fixture)

	verifyM09RowsWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

// m09LastOnlineAt is the frozen clock the status hook stamps last_online_at
// with.
var m09LastOnlineAt = time.Date(2026, time.May, 6, 7, 8, 9, 0, time.UTC)

type m09Fixture struct {
	AppKey  string                      `json:"app_key"`
	Parents map[string][]map[string]any `json:"parents"`
	Rows    map[string]row              `json:"rows"`
	Extra   map[string][]row            `json:"extra"`
}

// m09Tables are the tables the gate creates, parents first.
var m09Tables = []string{
	"teams",
	"projects",
	"environments",
	"servers",
	"services",
	"service_applications",
	"service_databases",
}

// m09ChildTables are the tables whose fixture rows the PHP generator provides.
var m09ChildTables = []string{"services", "service_applications", "service_databases"}

func generateM09Rows(t *testing.T, php, autoload string) m09Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m09/generate_rows.php", autoload).Output()
	if err != nil {
		message := ""
		if exit, ok := err.(*exec.ExitError); ok {
			message = string(exit.Stderr)
		}
		t.Fatalf("generate rows with PHP: %v: %s", err, message)
	}

	var generated m09Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareM09Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m09")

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
	for i := len(m09Tables) - 1; i >= 0; i-- {
		table := m09Tables[i]
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := createM03TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}

		seq := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+seq); err != nil {
			t.Fatalf("create the %s sequence: %v", table, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+seq+"'::regclass)"); err != nil {
			t.Fatalf("give %s a generated id: %v", table, err)
		}
	}

	return targetURL.String()
}

func insertM09Rows(t *testing.T, ctx context.Context, fixture m09Fixture) {
	t.Helper()

	for _, table := range []string{"teams", "projects", "environments", "servers"} {
		for _, spec := range fixture.Parents[table] {
			values := db.Values{}
			for column, value := range spec {
				values[column] = sqlValue(value)
			}
			if err := db.Table(table).Insert(ctx, values); err != nil {
				t.Fatalf("insert %s: %v", table, err)
			}
		}
	}

	for _, table := range m09ChildTables {
		spec, ok := fixture.Rows[table]
		if !ok {
			t.Fatalf("the fixture has no %s row", table)
		}
		insertM09Row(t, ctx, table, spec)

		for _, extra := range fixture.Extra[table] {
			insertM09Row(t, ctx, table, extra)
		}
	}
}

func insertM09Row(t *testing.T, ctx context.Context, table string, spec row) {
	t.Helper()

	values := db.Values{}
	for column, value := range spec.Raw {
		values[column] = sqlValue(value)
	}
	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("insert %s %d: %v", table, spec.ID, err)
	}
}

func assertM09Values(t *testing.T, ctx context.Context, fixture m09Fixture) {
	t.Helper()

	service, err := model.Find[models.Service](ctx, fixture.Rows["services"].ID)
	if err != nil {
		t.Fatalf("read the service: %v", err)
	}
	assertM03Plain(t, "services", fixture.Rows["services"].Plain, &service)

	application, err := model.Find[models.ServiceApplication](ctx, fixture.Rows["service_applications"].ID)
	if err != nil {
		t.Fatalf("read the service application: %v", err)
	}
	assertM03Plain(t, "service_applications", fixture.Rows["service_applications"].Plain, &application)

	database, err := model.Find[models.ServiceDatabase](ctx, fixture.Rows["service_databases"].ID)
	if err != nil {
		t.Fatalf("read the service database: %v", err)
	}
	assertM03Plain(t, "service_databases", fixture.Rows["service_databases"].Plain, &database)
}

func assertM09Relationships(t *testing.T, ctx context.Context) {
	t.Helper()

	service, err := model.Query[models.Service]().
		With("environment.project.team", "server", "applications", "databases").
		Find(ctx, 101)
	if err != nil {
		t.Fatalf("load the service with its relationships: %v", err)
	}
	if service.Environment == nil || service.Environment.Name != "production" {
		t.Fatalf("the environment is %+v", service.Environment)
	}
	if team := service.Team(); team == nil || team.Name != "Analytical Engines Team" {
		t.Fatalf("the owner team is %+v", team)
	}
	if service.Project() == nil || service.Project().Name != "Blog" {
		t.Fatalf("the project is %+v", service.Project())
	}
	if service.Server == nil || service.Server.Name != "Production" {
		t.Fatalf("the server is %+v", service.Server)
	}
	if len(service.Applications) != 2 || len(service.Databases) != 2 {
		t.Fatalf("the service holds %d applications and %d databases",
			len(service.Applications), len(service.Databases))
	}
	if service.Trashed() || service.Type() != "service" {
		t.Fatalf("the service flags are trashed=%v type=%q", service.Trashed(), service.Type())
	}
	if service.RedactsAllEnvValuesInLogs() {
		t.Fatal("a service with redact_all_env_values_in_logs false redacts every value")
	}

	application, err := model.Query[models.ServiceApplication]().With("service").Find(ctx, 201)
	if err != nil {
		t.Fatalf("load the service application: %v", err)
	}
	if application.Service == nil || application.Service.Name != "WordPress stack" {
		t.Fatalf("the application service is %+v", application.Service)
	}
	if !application.IsRunning() || application.IsExited() {
		t.Fatalf("the running application reports running=%v exited=%v",
			application.IsRunning(), application.IsExited())
	}
	if !application.ForceHTTPSEnabled() || !application.PermanentRedirectEnabled() {
		t.Fatal("a redirecting application reports its proxy flags as off")
	}

	database, err := model.Query[models.ServiceDatabase]().
		With("service.environment.project.team").
		Find(ctx, 301)
	if err != nil {
		t.Fatalf("load the service database: %v", err)
	}
	if database.Service == nil || database.Service.Name != "WordPress stack" {
		t.Fatalf("the database service is %+v", database.Service)
	}
	if team := database.Team(); team == nil || team.Name != "Analytical Engines Team" {
		t.Fatalf("the database owner team is %+v", team)
	}
	if !database.IsRunning() || database.IsExited() {
		t.Fatalf("the running database reports running=%v exited=%v",
			database.IsRunning(), database.IsExited())
	}
	if !database.LogDrainEnabled() || !database.GzipEnabled() || !database.StripprefixEnabled() {
		t.Fatal("a database reports its proxy flags as off")
	}

	empty, err := model.Find[models.Service](ctx, 104)
	if err != nil {
		t.Fatalf("read the analytics service: %v", err)
	}
	if empty.Project() != nil || empty.Team() != nil {
		t.Fatal("an unloaded relationship reports a project or team")
	}
}

func assertM09Scopes(t *testing.T, ctx context.Context) {
	t.Helper()

	services, err := model.Query[models.Service]().Scope(models.ServicesOfTeam(9)).Get(ctx)
	if err != nil {
		t.Fatalf("load the team services: %v", err)
	}
	if names := m09ServiceNames(services); !reflect.DeepEqual(names, []string{"Analytics stack", "WordPress stack"}) {
		t.Fatalf("the team services are %v", names)
	}

	applications, err := model.Query[models.ServiceApplication]().
		Scope(models.ServiceApplicationsOfTeam(9)).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the team applications: %v", err)
	}
	applicationNames := make([]string, 0, len(applications))
	for _, application := range applications {
		applicationNames = append(applicationNames, application.Name)
	}
	if !reflect.DeepEqual(applicationNames, []string{"adminer", "wordpress"}) {
		t.Fatalf("the team applications are %v", applicationNames)
	}

	databases, err := model.Query[models.ServiceDatabase]().
		Scope(models.ServiceDatabasesOfTeam(9)).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the team databases: %v", err)
	}
	databaseNames := make([]string, 0, len(databases))
	for _, database := range databases {
		databaseNames = append(databaseNames, database.Name)
	}
	if !reflect.DeepEqual(databaseNames, []string{"mysql", "timescale"}) {
		t.Fatalf("the team databases are %v", databaseNames)
	}

	deleted, err := model.Query[models.Service]().Find(ctx, 102)
	if err != nil {
		t.Fatalf("read the deleted service: %v", err)
	}
	if !deleted.Trashed() {
		t.Fatal("a service with a deleted_at value is not trashed")
	}
	live, err := model.Query[models.Service]().
		Scope(models.ServicesNotDeleted).
		WhereEq("environment_id", 5).
		OrderBy("name").
		Get(ctx)
	if err != nil {
		t.Fatalf("load the live services: %v", err)
	}
	if names := m09ServiceNames(live); !reflect.DeepEqual(names, []string{"Analytics stack", "WordPress stack"}) {
		t.Fatalf("the live services are %v", names)
	}
}

func m09ServiceNames(services []models.Service) []string {
	names := make([]string, 0, len(services))
	for _, service := range services {
		names = append(names, service.Name)
	}

	return names
}

func assertM09ApplicationDomains(t *testing.T) {
	t.Helper()

	application := models.ServiceApplication{
		FQDN:                m09StringPointer("https://blog.example.com,https://www.example.com"),
		DomainPortOverrides: m09Overrides(map[string]any{"https://blog.example.com": float64(8443)}),
	}
	if fqdns := application.FQDNs(); !reflect.DeepEqual(fqdns, []string{"https://blog.example.com", "https://www.example.com"}) {
		t.Fatalf("the domains are %v", fqdns)
	}
	if url := application.URL(); url == nil || *url != "https://blog.example.com:8443,https://www.example.com" {
		t.Fatalf("the editable URL is %v", url)
	}
	if application.AllFQDNsHavePort() {
		t.Fatal("a domain list without a port on every domain reports all ports set")
	}

	withPorts := models.ServiceApplication{FQDN: m09StringPointer("https://a.example.com:3000,https://b.example.com:4000")}
	if !withPorts.AllFQDNsHavePort() {
		t.Fatal("a domain list with a port on every domain reports a missing port")
	}
	if withPorts.URL() == nil || *withPorts.URL() != "https://a.example.com:3000,https://b.example.com:4000" {
		t.Fatalf("a domain list without overrides changed: %v", withPorts.URL())
	}

	empty := models.ServiceApplication{}
	if empty.FQDNs() != nil || empty.URL() != nil || empty.AllFQDNsHavePort() {
		t.Fatal("an application without domains reports domains")
	}

	port := models.ServiceApplicationPortFromURL("blog.example.com:8443")
	if port == nil || *port != 8443 {
		t.Fatalf("the port of a bare host is %v", port)
	}
	if port := models.ServiceApplicationPortFromURL("https://blog.example.com"); port != nil {
		t.Fatalf("a URL without a port reports %d", *port)
	}
	if port := models.ServiceApplicationPortFromURL("https://blog.example.com:0"); port != nil {
		t.Fatalf("port zero reports %d", *port)
	}
	if got := models.WithoutServiceDomainPort("https://blog.example.com:8443/path"); got != "https://blog.example.com/path" {
		t.Fatalf("the portless URL is %q", got)
	}

	required := 8443
	if application.PortRequiresConfirmation("https://blog.example.com:8443", &required) {
		t.Fatal("a domain on the required port asks for confirmation")
	}
	if !application.PortRequiresConfirmation("https://blog.example.com:9443", &required) {
		t.Fatal("a domain on another port does not ask for confirmation")
	}
	if application.PortRequiresConfirmation("https://blog.example.com", &required) {
		t.Fatal("a domain without a port asks for confirmation")
	}
	if application.PortRequiresConfirmation("https://blog.example.com:9443", nil) {
		t.Fatal("a domain without a required port asks for confirmation")
	}

	application.SetEditableURLs(m09StringPointer("https://shop.example.com:9443"))
	if application.FQDN == nil || *application.FQDN != "https://shop.example.com" {
		t.Fatalf("the stored domain list is %v", application.FQDN)
	}
	if overrides := application.DomainPortOverrideMap(); !reflect.DeepEqual(overrides, map[string]int{"https://shop.example.com": 9443}) {
		t.Fatalf("the stored overrides are %v", overrides)
	}
	application.SetEditableURLs(nil)
	if application.FQDN != nil || application.DomainPortOverrides != nil {
		t.Fatalf("clearing the domains left %v and %v", application.FQDN, application.DomainPortOverrides)
	}
}

func assertM09DatabaseTypes(t *testing.T) {
	t.Helper()

	cases := []struct {
		image  *string
		custom *string
		want   string
	}{
		{m09StringPointer("mysql:8.4"), nil, "standalone-mysql"},
		{m09StringPointer("timescale/timescaledb:latest-pg17"), nil, "standalone-postgresql"},
		{m09StringPointer("pgvector/pgvector:pg17"), nil, "standalone-postgresql"},
		{m09StringPointer("supabase/postgres:15"), nil, "standalone-supabase/postgres"},
		{m09StringPointer("postgis/postgis:16"), nil, "standalone-postgresql"},
		{m09StringPointer("mongo:7"), nil, "standalone-mongo"},
		{m09StringPointer("redis:7"), m09StringPointer("keydb"), "standalone-keydb"},
		{nil, nil, "standalone-"},
	}
	for _, testCase := range cases {
		database := models.ServiceDatabase{Image: testCase.image, CustomType: testCase.custom}
		if got := database.DatabaseType(); got != testCase.want {
			t.Fatalf("the database type of %v is %q, want %q", testCase.image, got, testCase.want)
		}
	}

	if !(&models.ServiceDatabase{Image: m09StringPointer("mariadb:11")}).IsBackupSolutionAvailable() {
		t.Fatal("MariaDB has no backup solution")
	}
	if (&models.ServiceDatabase{Image: m09StringPointer("redis:7")}).IsBackupSolutionAvailable() {
		t.Fatal("Redis reports a backup solution")
	}
	if !(&models.ServiceDatabase{Image: m09StringPointer("redis:7"), CustomType: m09StringPointer("clickhouse")}).IsBackupSolutionAvailable() {
		t.Fatal("a custom database type has no backup solution")
	}
	if database := (&models.ServiceDatabase{}); database.ServiceType() != nil || database.Type() != "service" {
		t.Fatal("a service database reports a template type")
	}
}

func assertM09Creating(t *testing.T, ctx context.Context) {
	t.Helper()

	service := models.Service{EnvironmentID: 5, DockerComposeRaw: "services: {}"}
	if err := model.Create(ctx, &service); err != nil {
		t.Fatalf("create the service: %v", err)
	}
	if len(service.UUID) != 24 {
		t.Fatalf("the generated service uuid is %q", service.UUID)
	}
	if !strings.HasPrefix(service.Name, "service-") || len(service.Name) != len("service-")+24 {
		t.Fatalf("the generated service name is %q", service.Name)
	}
	if service.ComposeParsingVersion != models.ServiceParserVersion {
		t.Fatalf("the compose parsing version is %q", service.ComposeParsingVersion)
	}

	application := models.ServiceApplication{ServiceID: 101, Name: "created-app", Status: "exited"}
	if err := model.Create(ctx, &application); err != nil {
		t.Fatalf("create the service application: %v", err)
	}
	created, err := model.Find[models.ServiceApplication](ctx, application.ID)
	if err != nil {
		t.Fatalf("read the created application: %v", err)
	}
	if len(created.UUID) != 24 || !created.ForceHTTPSEnabled() || created.Redirect != "both" || created.Status != "exited" {
		t.Fatalf("the created application is %+v", created)
	}

	database := models.ServiceDatabase{ServiceID: 101, Name: "created-db", Image: m09StringPointer("redis:7")}
	if err := model.Create(ctx, &database); err != nil {
		t.Fatalf("create the service database: %v", err)
	}
	createdDatabase, err := model.Find[models.ServiceDatabase](ctx, database.ID)
	if err != nil {
		t.Fatalf("read the created database: %v", err)
	}
	if len(createdDatabase.UUID) != 24 || createdDatabase.Status != "exited" ||
		createdDatabase.PublicPortTimeout == nil || *createdDatabase.PublicPortTimeout != 3600 {
		t.Fatalf("the created database is %+v", createdDatabase)
	}
}

func updateM09Rows(t *testing.T, ctx context.Context, fixture m09Fixture) map[string]row {
	t.Helper()

	expected := map[string]row{}
	for _, table := range m09ChildTables {
		spec := fixture.Rows[table]
		expected[table] = row{ID: spec.ID, Plain: copyMap(spec.Plain)}
	}

	service, err := model.Find[models.Service](ctx, 101)
	if err != nil {
		t.Fatalf("read the service: %v", err)
	}
	if err := model.Update(ctx, &service, db.Values{
		"name":                              "WordPress renamed",
		"description":                       "Renamed in Go",
		"docker_compose":                    "services:\n  wordpress:\n    image: wordpress:7\n",
		"connect_to_docker_network":         false,
		"redact_all_env_values_in_logs":     true,
		"is_maintenance_enabled":            false,
		"maintenance_page":                  nil,
		"service_type":                      "wordpress",
		"config_hash":                       "hash-after-update",
		"include_coolify_default_variables": true,
	}); err != nil {
		t.Fatalf("update the service: %v", err)
	}
	setPlain(t, expected, "services", map[string]any{
		"name":                              "WordPress renamed",
		"description":                       "Renamed in Go",
		"docker_compose":                    "services:\n  wordpress:\n    image: wordpress:7\n",
		"connect_to_docker_network":         false,
		"redact_all_env_values_in_logs":     true,
		"is_maintenance_enabled":            false,
		"maintenance_page":                  nil,
		"service_type":                      "wordpress",
		"config_hash":                       "hash-after-update",
		"include_coolify_default_variables": true,
	})

	application, err := model.Find[models.ServiceApplication](ctx, 201)
	if err != nil {
		t.Fatalf("read the application: %v", err)
	}
	if err := model.Update(ctx, &application, db.Values{
		"fqdn":                          "https://shop.example.com:9443,https://www.shop.example.com",
		"status":                        "exited:unhealthy",
		"is_force_https_enabled":        false,
		"is_gzip_enabled":               false,
		"required_fqdn":                 true,
		"exclude_from_status":           true,
		"is_permanent_redirect_enabled": false,
	}); err != nil {
		t.Fatalf("update the application: %v", err)
	}
	if application.LastOnlineAt.Format("2006-01-02 15:04:05") != m09LastOnlineAt.Format("2006-01-02 15:04:05") {
		t.Fatalf("the status change did not stamp the online time: %s", application.LastOnlineAt)
	}
	setPlain(t, expected, "service_applications", map[string]any{
		"fqdn":                          "https://shop.example.com,https://www.shop.example.com",
		"domain_port_overrides":         map[string]any{"https://shop.example.com": 9443, "https://www.shop.example.com": 9443},
		"status":                        "exited:unhealthy",
		"is_force_https_enabled":        false,
		"is_gzip_enabled":               false,
		"required_fqdn":                 true,
		"exclude_from_status":           true,
		"is_permanent_redirect_enabled": false,
		"last_online_at":                "2026-05-06 07:08:09",
	})

	database, err := model.Find[models.ServiceDatabase](ctx, 301)
	if err != nil {
		t.Fatalf("read the database: %v", err)
	}
	if err := model.Update(ctx, &database, db.Values{
		"status":              "exited:unhealthy",
		"custom_type":         "postgresql",
		"public_port":         6543,
		"is_public":           true,
		"public_port_timeout": 900,
		"image":               "postgres:17",
	}); err != nil {
		t.Fatalf("update the database: %v", err)
	}
	if database.LastOnlineAt.Format("2006-01-02 15:04:05") != m09LastOnlineAt.Format("2006-01-02 15:04:05") {
		t.Fatalf("the status change did not stamp the online time: %s", database.LastOnlineAt)
	}
	setPlain(t, expected, "service_databases", map[string]any{
		"status":              "exited:unhealthy",
		"custom_type":         "postgresql",
		"public_port":         6543,
		"is_public":           true,
		"public_port_timeout": 900,
		"image":               "postgres:17",
		"last_online_at":      "2026-05-06 07:08:09",
	})

	return expected
}

func verifyM09RowsWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string]row) {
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

	command := exec.Command(php, "testdata/m09/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func m09StringPointer(value string) *string {
	return &value
}

func m09Overrides(values map[string]any) *db.JSON[map[string]any] {
	overrides := db.NewJSON(values)

	return &overrides
}
