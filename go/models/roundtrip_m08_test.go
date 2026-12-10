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
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestEdgeDatabaseModelsRoundTripWithPHP is the gate for M-08. It inserts the
// rows the PHP models write for standalone KeyDB, Dragonfly, ClickHouse and
// SQLite databases, reads them through the Go models, compares every cast
// value and accessor, updates them, creates a row through the Go model, and
// asks the PHP models to read all of it back.
func TestEdgeDatabaseModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := m08GenerateRows(t, php, autoload)
	dsn := m08PrepareDatabase(t, baseURL)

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

	m08InsertRows(t, ctx, fixture)
	m08AssertValues(t, ctx, fixture)
	m08AssertAccessors(t, ctx, fixture)
	m08AssertScopes(t, ctx)

	expected := m08UpdateRows(t, ctx, fixture)
	m08AssertConfigurationHash(t, ctx, expected)
	m08AssertCreatedRow(t, ctx, fixture, expected)

	m08VerifyWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

type m08Fixture struct {
	AppKey   string              `json:"app_key"`
	Rows     map[string][]m08Row `json:"rows"`
	ServerIP string              `json:"server_ip"`
}

type m08Row struct {
	ID        int64          `json:"id"`
	Raw       map[string]any `json:"raw,omitempty"`
	Plain     map[string]any `json:"plain,omitempty"`
	Accessors map[string]any `json:"accessors,omitempty"`
}

// m08Tables lists the tables the gate creates, in the order their rows insert.
var m08Tables = []string{
	"teams",
	"projects",
	"environments",
	"private_keys",
	"servers",
	"server_settings",
	"standalone_dockers",
	"standalone_keydbs",
	"standalone_dragonflies",
	"standalone_clickhouses",
	"standalone_sqlites",
	// The PHP KeyDB and Dragonfly accessors look up REDIS_PASSWORD here, so the
	// table must exist even though the gate writes no row.
	"environment_variables",
}

func m08GenerateRows(t *testing.T, php, autoload string) m08Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m08/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m08Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func m08PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m08")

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
	for i := len(m08Tables) - 1; i >= 0; i-- {
		table := m08Tables[i]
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
	}

	// The generated rows hold explicit ids, so new rows start above them.
	for _, table := range m08Tables {
		sequence := table + "_id_seq"
		if _, err := db.Exec(ctx, "create sequence if not exists "+sequence); err != nil {
			t.Fatalf("create %s: %v", sequence, err)
		}
		if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+sequence+"')"); err != nil {
			t.Fatalf("set the %s default: %v", table, err)
		}
		if _, err := db.Exec(ctx, "select setval('"+sequence+"', 1000)"); err != nil {
			t.Fatalf("start %s above the fixture rows: %v", sequence, err)
		}
	}

	return targetURL.String()
}

func m08InsertRows(t *testing.T, ctx context.Context, fixture m08Fixture) {
	t.Helper()

	for _, table := range m08Tables {
		for _, spec := range fixture.Rows[table] {
			values := db.Values{}
			for column, value := range spec.Raw {
				values[column] = sqlValue(value)
			}
			if err := db.Table(table).Insert(ctx, values); err != nil {
				t.Fatalf("insert %s %d: %v", table, spec.ID, err)
			}
		}
	}
}

func m08PrimaryRow(t *testing.T, fixture m08Fixture, table string) m08Row {
	t.Helper()

	for _, spec := range fixture.Rows[table] {
		if spec.Plain != nil {
			return spec
		}
	}

	t.Fatalf("the fixture has no primary row for %s", table)

	return m08Row{}
}

func m08AssertValues(t *testing.T, ctx context.Context, fixture m08Fixture) {
	t.Helper()

	keydbSpec := m08PrimaryRow(t, fixture, "standalone_keydbs")
	keydb, err := model.Find[models.StandaloneKeydb](ctx, keydbSpec.ID)
	if err != nil {
		t.Fatalf("read the KeyDB database: %v", err)
	}
	assertM03Plain(t, "standalone_keydbs", keydbSpec.Plain, &keydb)

	dragonflySpec := m08PrimaryRow(t, fixture, "standalone_dragonflies")
	dragonfly, err := model.Find[models.StandaloneDragonfly](ctx, dragonflySpec.ID)
	if err != nil {
		t.Fatalf("read the Dragonfly database: %v", err)
	}
	assertM03Plain(t, "standalone_dragonflies", dragonflySpec.Plain, &dragonfly)

	clickhouseSpec := m08PrimaryRow(t, fixture, "standalone_clickhouses")
	clickhouse, err := model.Find[models.StandaloneClickhouse](ctx, clickhouseSpec.ID)
	if err != nil {
		t.Fatalf("read the ClickHouse database: %v", err)
	}
	assertM03Plain(t, "standalone_clickhouses", clickhouseSpec.Plain, &clickhouse)

	sqliteSpec := m08PrimaryRow(t, fixture, "standalone_sqlites")
	sqlite, err := model.Find[models.StandaloneSqlite](ctx, sqliteSpec.ID)
	if err != nil {
		t.Fatalf("read the SQLite database: %v", err)
	}
	assertM03Plain(t, "standalone_sqlites", sqliteSpec.Plain, &sqlite)
}

func m08AssertAccessors(t *testing.T, ctx context.Context, fixture m08Fixture) {
	t.Helper()

	server := serverForM08(t, ctx)

	keydb, err := model.Query[models.StandaloneKeydb]().With("environment.project.team").Find(ctx, 201)
	if err != nil {
		t.Fatalf("load the KeyDB database: %v", err)
	}
	if keydb.Type() != "standalone-keydb" || keydb.StatusWithHealth() != "running:healthy" {
		t.Fatalf("the KeyDB type is %q and status %q", keydb.Type(), keydb.StatusWithHealth())
	}
	if !keydb.IsRunning() || keydb.IsExited() || keydb.IsBackupSolutionAvailable() || keydb.RedactsAllEnvValuesInLogs() {
		t.Fatal("the KeyDB flags do not match the row")
	}
	if got, want := keydb.PortsMappingsArray(), []string{"6380:6379"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the KeyDB port mappings are %v, want %v", got, want)
	}
	if got, want := keydb.InternalDBURL(), "rediss://:keydb%20p%40ss%2Fword%20x@databasepublicid00201:6380/0"; got != want {
		t.Fatalf("the KeyDB internal URL is %q, want %q", got, want)
	}
	if got, want := keydb.ExternalDBURL(&fixture.ServerIP), "rediss://:keydb%20p%40ss%2Fword%20x@203.0.113.23:63792/0"; got == nil || *got != want {
		t.Fatalf("the KeyDB external URL is %v, want %q", got, want)
	}
	if !keydb.ServerStatus(server) || keydb.ServerStatus(nil) {
		t.Fatal("the KeyDB server status does not follow the server")
	}
	if project := keydb.Project(); project == nil || project.Name != "Edge" {
		t.Fatalf("the KeyDB project is %+v", project)
	}
	if team := keydb.Team(); team == nil || team.Name != "Edge Databases Team" {
		t.Fatalf("the KeyDB team is %+v", team)
	}
	if health := keydb.HealthCheck(); health != (models.StandaloneDatabaseHealthCheck{Enabled: true, Interval: 20, Timeout: 6, Retries: 4, StartPeriod: 10}) {
		t.Fatalf("the KeyDB health check is %+v", health)
	}
	if !keydb.IsHealthcheckEnabled() {
		t.Fatal("the KeyDB health check reports disabled")
	}

	dragonfly, err := model.Find[models.StandaloneDragonfly](ctx, 204)
	if err != nil {
		t.Fatalf("read the Dragonfly database: %v", err)
	}
	if dragonfly.Type() != "standalone-dragonfly" || dragonfly.StatusWithHealth() != "exited:0" {
		t.Fatalf("the Dragonfly type is %q and status %q", dragonfly.Type(), dragonfly.StatusWithHealth())
	}
	if !dragonfly.IsExited() || dragonfly.IsRunning() || dragonfly.IsBackupSolutionAvailable() {
		t.Fatal("the Dragonfly flags do not match the row")
	}
	if got, want := dragonfly.InternalDBURL(), "redis://:dragon%20p%40ss@databasepublicid00204:6379/0"; got != want {
		t.Fatalf("the Dragonfly internal URL is %q, want %q", got, want)
	}
	if url := dragonfly.ExternalDBURL(&fixture.ServerIP); url != nil {
		t.Fatalf("a private Dragonfly database has the external URL %q", *url)
	}

	clickhouse, err := model.Find[models.StandaloneClickhouse](ctx, 205)
	if err != nil {
		t.Fatalf("read the ClickHouse database: %v", err)
	}
	if clickhouse.Type() != "standalone-clickhouse" || clickhouse.StatusWithHealth() != "running:unhealthy" {
		t.Fatalf("the ClickHouse type is %q and status %q", clickhouse.Type(), clickhouse.StatusWithHealth())
	}
	if !clickhouse.IsRunning() || clickhouse.IsExited() || !clickhouse.IsBackupSolutionAvailable() {
		t.Fatal("the ClickHouse flags do not match the row")
	}
	if got, want := clickhouse.InternalDBURL(), "clickhouse://admin%20user:click%20p%40ss@databasepublicid00205:9000/analytics"; got != want {
		t.Fatalf("the ClickHouse internal URL is %q, want %q", got, want)
	}
	if got, want := clickhouse.ExternalDBURL(&fixture.ServerIP), "clickhouse://admin%20user:click%20p%40ss@203.0.113.23:8124/analytics"; got == nil || *got != want {
		t.Fatalf("the ClickHouse external URL is %v, want %q", got, want)
	}
	if clickhouse.IsHealthcheckEnabled() {
		t.Fatal("the disabled ClickHouse health check reports enabled")
	}

	sqlite, err := model.Find[models.StandaloneSqlite](ctx, 206)
	if err != nil {
		t.Fatalf("read the SQLite database: %v", err)
	}
	if sqlite.Type() != "standalone-sqlite" || sqlite.StatusWithHealth() != "running:healthy" {
		t.Fatalf("the SQLite type is %q and status %q", sqlite.Type(), sqlite.StatusWithHealth())
	}
	if !sqlite.IsRunning() || sqlite.IsExited() || !sqlite.IsBackupSolutionAvailable() {
		t.Fatal("the SQLite flags do not match the row")
	}
	if got, want := sqlite.DatabaseFiles(), []string{"app.sqlite", "reports.db"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the SQLite files are %v, want %v", got, want)
	}
	if got, err := sqlite.DatabaseFilePath(nil); err != nil || got != "/var/lib/sqlite/app.sqlite" {
		t.Fatalf("the first SQLite file path is %q (%v)", got, err)
	}
	if got, err := sqlite.DatabaseFilePath(m08StringPointer("reports.db")); err != nil || got != "/var/lib/sqlite/reports.db" {
		t.Fatalf("the second SQLite file path is %q (%v)", got, err)
	}
	if got, err := sqlite.DatabaseFilePath(m08StringPointer("missing.sqlite")); err == nil {
		t.Fatalf("a missing SQLite file has the path %q", got)
	}
	if got, want := sqlite.DefaultRestoreFile(m08StringPointer("sqlite-backup-reports.db-2026-01-01.gz")), "reports.db"; got == nil || *got != want {
		t.Fatalf("the SQLite restore file is %v, want %q", got, want)
	}
	if got, want := sqlite.DefaultRestoreFile(nil), "app.sqlite"; got == nil || *got != want {
		t.Fatalf("the default SQLite restore file is %v, want %q", got, want)
	}
}

func serverForM08(t *testing.T, ctx context.Context) *models.Server {
	t.Helper()

	server, err := model.Query[models.Server]().With("settings").Find(ctx, 23)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}

	return &server
}

func m08AssertScopes(t *testing.T, ctx context.Context) {
	t.Helper()

	all, err := model.Query[models.StandaloneKeydb]().Get(ctx)
	if err != nil {
		t.Fatalf("load every KeyDB database: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("%d KeyDB databases, want 3", len(all))
	}

	live, err := model.Query[models.StandaloneKeydb]().
		Scope(models.StandaloneDatabasesNotDeleted[models.StandaloneKeydb]).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the live KeyDB databases: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("%d live KeyDB databases, want 2", len(live))
	}

	team, err := model.Query[models.StandaloneKeydb]().Scope(models.KeydbDatabasesOfTeam(19)).Get(ctx)
	if err != nil {
		t.Fatalf("load the team KeyDB databases: %v", err)
	}
	if names := m08KeydbNames(team); !reflect.DeepEqual(names, []string{"KeyDB cache"}) {
		t.Fatalf("the team KeyDB databases are %v", names)
	}

	otherTeam, err := model.Query[models.StandaloneKeydb]().Scope(models.KeydbDatabasesOfTeam(20)).Get(ctx)
	if err != nil {
		t.Fatalf("load the other team's KeyDB databases: %v", err)
	}
	if names := m08KeydbNames(otherTeam); !reflect.DeepEqual(names, []string{"Other team KeyDB"}) {
		t.Fatalf("the other team's KeyDB databases are %v", names)
	}

	sqlites, err := model.Query[models.StandaloneSqlite]().Scope(models.SqliteDatabasesOfTeam(19)).Get(ctx)
	if err != nil {
		t.Fatalf("load the team SQLite databases: %v", err)
	}
	if len(sqlites) != 1 || sqlites[0].Name != "App SQLite" {
		t.Fatalf("the team SQLite databases are %+v", sqlites)
	}
}

func m08KeydbNames(databases []models.StandaloneKeydb) []string {
	names := make([]string, 0, len(databases))
	for _, database := range databases {
		names = append(names, database.Name)
	}

	return names
}

func m08UpdateRows(t *testing.T, ctx context.Context, fixture m08Fixture) map[string][]m08Row {
	t.Helper()

	expected := map[string][]m08Row{}
	for _, table := range []string{"standalone_keydbs", "standalone_dragonflies", "standalone_clickhouses", "standalone_sqlites"} {
		spec := m08PrimaryRow(t, fixture, table)
		expected[table] = []m08Row{{ID: spec.ID, Plain: copyMap(spec.Plain)}}
	}

	server := serverForM08(t, ctx)

	keydb, err := model.Find[models.StandaloneKeydb](ctx, 201)
	if err != nil {
		t.Fatalf("read the KeyDB database: %v", err)
	}
	if err := model.Update(ctx, &keydb, db.Values{
		"name":           "<b>Renamed KeyDB</b>",
		"description":    "<i>Renamed in Go</i>",
		"keydb_password": "new keydb p@ss",
		"keydb_conf":     "appendonly yes",
		"status":         "running (unhealthy)",
		"ports_mappings": "",
		"enable_ssl":     false,
		"is_public":      false,
		"public_port":    nil,
	}); err != nil {
		t.Fatalf("update the KeyDB database: %v", err)
	}
	delete(expected["standalone_keydbs"][0].Plain, "last_online_at")
	m08SetPlain(t, expected, "standalone_keydbs", map[string]any{
		"name":                    "Renamed KeyDB",
		"description":             "Renamed in Go",
		"keydb_password":          "new keydb p@ss",
		"keydb_conf":              "appendonly yes",
		"status":                  "running:unhealthy",
		"ports_mappings":          nil,
		"enable_ssl":              false,
		"is_public":               false,
		"public_port":             nil,
		"legacy_password_quoting": false,
	})
	expected["standalone_keydbs"][0].Accessors = m08Accessors(&keydb, fixture.ServerIP, server)

	dragonfly, err := model.Find[models.StandaloneDragonfly](ctx, 204)
	if err != nil {
		t.Fatalf("read the Dragonfly database: %v", err)
	}
	if err := model.Update(ctx, &dragonfly, db.Values{
		"name":               "<b>Renamed Dragonfly</b>",
		"dragonfly_password": "new dragon p@ss",
		"status":             "restarting (2)",
		"ports_mappings":     "6381:6379",
		"image":              "docker.dragonflydb.io/dragonflydb/dragonfly:1.35",
	}); err != nil {
		t.Fatalf("update the Dragonfly database: %v", err)
	}
	delete(expected["standalone_dragonflies"][0].Plain, "last_online_at")
	m08SetPlain(t, expected, "standalone_dragonflies", map[string]any{
		"name":                    "Renamed Dragonfly",
		"dragonfly_password":      "new dragon p@ss",
		"status":                  "restarting:2",
		"ports_mappings":          "6381:6379",
		"image":                   "docker.dragonflydb.io/dragonflydb/dragonfly:1.35",
		"legacy_password_quoting": false,
	})
	expected["standalone_dragonflies"][0].Accessors = m08Accessors(&dragonfly, fixture.ServerIP, server)

	clickhouse, err := model.Find[models.StandaloneClickhouse](ctx, 205)
	if err != nil {
		t.Fatalf("read the ClickHouse database: %v", err)
	}
	if err := model.Update(ctx, &clickhouse, db.Values{
		"name":                      "<b>Renamed ClickHouse</b>",
		"clickhouse_admin_password": "new click p@ss",
		"clickhouse_db":             "events",
		"status":                    "exited (1)",
		"ports_mappings":            "9000:9000",
	}); err != nil {
		t.Fatalf("update the ClickHouse database: %v", err)
	}
	delete(expected["standalone_clickhouses"][0].Plain, "last_online_at")
	m08SetPlain(t, expected, "standalone_clickhouses", map[string]any{
		"name":                      "Renamed ClickHouse",
		"clickhouse_admin_password": "new click p@ss",
		"clickhouse_db":             "events",
		"status":                    "exited:1",
		"ports_mappings":            "9000:9000",
	})
	expected["standalone_clickhouses"][0].Accessors = m08Accessors(&clickhouse, fixture.ServerIP, server)

	sqlite, err := model.Find[models.StandaloneSqlite](ctx, 206)
	if err != nil {
		t.Fatalf("read the SQLite database: %v", err)
	}
	if err := model.Update(ctx, &sqlite, db.Values{
		"name":             "<b>Renamed SQLite</b>",
		"sqlite_databases": "main.sqlite, second.db",
		"status":           "exited (0)",
		"image":            "ghcr.io/coollabsio/sqlite:4",
	}); err != nil {
		t.Fatalf("update the SQLite database: %v", err)
	}
	delete(expected["standalone_sqlites"][0].Plain, "last_online_at")
	delete(expected["standalone_sqlites"][0].Plain, "updated_at")
	m08SetPlain(t, expected, "standalone_sqlites", map[string]any{
		"name":             "Renamed SQLite",
		"sqlite_databases": "main.sqlite, second.db",
		"status":           "exited:0",
		"image":            "ghcr.io/coollabsio/sqlite:4",
	})
	expected["standalone_sqlites"][0].Accessors = m08Accessors(&sqlite, fixture.ServerIP, server)

	return expected
}

// m08Accessors are the values that the PHP accessors report for a row, which
// the verify script compares with its own.
func m08Accessors(database any, serverIP string, server *models.Server) map[string]any {
	switch database := database.(type) {
	case *models.StandaloneKeydb:
		return map[string]any{
			"internal_db_url": database.InternalDBURL(),
			"external_db_url": database.ExternalDBURL(&serverIP),
			"database_type":   database.Type(),
			"server_status":   database.ServerStatus(server),
		}
	case *models.StandaloneDragonfly:
		return map[string]any{
			"internal_db_url": database.InternalDBURL(),
			"external_db_url": database.ExternalDBURL(&serverIP),
			"database_type":   database.Type(),
			"server_status":   database.ServerStatus(server),
		}
	case *models.StandaloneClickhouse:
		return map[string]any{
			"internal_db_url": database.InternalDBURL(),
			"external_db_url": database.ExternalDBURL(&serverIP),
			"database_type":   database.Type(),
			"server_status":   database.ServerStatus(server),
		}
	case *models.StandaloneSqlite:
		return map[string]any{
			"databaseFiles": database.DatabaseFiles(),
			"database_type": database.Type(),
			"server_status": database.ServerStatus(server),
		}
	}

	return nil
}

func m08AssertConfigurationHash(t *testing.T, ctx context.Context, expected map[string][]m08Row) {
	t.Helper()

	keydb, err := model.Find[models.StandaloneKeydb](ctx, 201)
	if err != nil {
		t.Fatalf("read the KeyDB database: %v", err)
	}
	values := []string{"APP_ENV=production", "APP_KEY=secret"}

	changed, err := keydb.IsConfigurationChanged(ctx, values, true)
	if err != nil {
		t.Fatalf("compare the KeyDB configuration: %v", err)
	}
	if !changed || keydb.ConfigHash == nil {
		t.Fatal("the first configuration comparison did not store a hash")
	}
	stored := *keydb.ConfigHash

	changed, err = keydb.IsConfigurationChanged(ctx, []string{"APP_KEY=secret", "APP_ENV=production"}, true)
	if err != nil {
		t.Fatalf("compare the unchanged KeyDB configuration: %v", err)
	}
	if changed {
		t.Fatal("the values in another order count as a changed configuration")
	}

	changed, err = keydb.IsConfigurationChanged(ctx, []string{"APP_ENV=staging"}, false)
	if err != nil {
		t.Fatalf("compare the changed KeyDB configuration: %v", err)
	}
	if !changed {
		t.Fatal("a changed environment value does not change the configuration hash")
	}

	m08SetPlain(t, expected, "standalone_keydbs", map[string]any{"config_hash": stored})
}

func m08AssertCreatedRow(t *testing.T, ctx context.Context, fixture m08Fixture, expected map[string][]m08Row) {
	t.Helper()

	environmentID := int64(43)
	fresh := models.StandaloneSqlite{
		Name:            "<b>Fresh</b> files",
		SqliteDatabases: "fresh.sqlite",
		Image:           "ghcr.io/coollabsio/sqlite:4",
		Status:          "running (healthy)",
		DestinationType: "App\\Models\\StandaloneDocker",
		DestinationID:   53,
		EnvironmentID:   &environmentID,
	}
	if err := model.Create(ctx, &fresh); err != nil {
		t.Fatalf("create the SQLite database: %v", err)
	}

	if fresh.ID == 0 || fresh.UUID == "" {
		t.Fatalf("the created SQLite row has id %d and uuid %q", fresh.ID, fresh.UUID)
	}
	if fresh.Name != "Fresh files" || fresh.Status != "running:healthy" {
		t.Fatalf("the created SQLite row is %+v", fresh)
	}
	if fresh.LastOnlineAt.IsZero() {
		t.Fatal("the created SQLite row has no last online time")
	}
	if !fresh.HealthCheckEnabled || fresh.HealthCheckInterval != 15 {
		t.Fatalf("the created SQLite row health check is %+v", fresh.HealthCheck())
	}
	if files := fresh.DatabaseFiles(); !reflect.DeepEqual(files, []string{"fresh.sqlite"}) {
		t.Fatalf("the created SQLite row files are %v", files)
	}

	expected["standalone_sqlites"] = append(expected["standalone_sqlites"], m08Row{
		ID: fresh.ID,
		Plain: map[string]any{
			"uuid":                  fresh.UUID,
			"name":                  "Fresh files",
			"sqlite_databases":      "fresh.sqlite",
			"status":                "running:healthy",
			"image":                 "ghcr.io/coollabsio/sqlite:4",
			"is_public":             false,
			"health_check_enabled":  true,
			"health_check_interval": 15,
			"restart_count":         0,
			"destination_type":      "App\\Models\\StandaloneDocker",
			"destination_id":        53,
			"environment_id":        43,
		},
		Accessors: m08Accessors(&fresh, fixture.ServerIP, serverForM08(t, ctx)),
	})
}

func m08SetPlain(t *testing.T, expected map[string][]m08Row, table string, values map[string]any) {
	t.Helper()

	for i := range expected[table] {
		for column, value := range values {
			expected[table][i].Plain[column] = value
		}
	}
}

func m08VerifyWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string][]m08Row) {
	t.Helper()

	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse the test database URL: %v", err)
	}
	password, _ := parsed.User.Password()
	port, _ := strconv.Atoi(parsed.Port())

	input := map[string]any{
		"app_key": appKey,
		"database": map[string]any{
			"host":     parsed.Hostname(),
			"port":     port,
			"database": parsed.Path[1:],
			"username": parsed.User.Username(),
			"password": password,
		},
		"rows": rows,
	}

	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("encode the PHP verification input: %v", err)
	}

	command := exec.Command(php, "testdata/m08/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(encoded)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func m08StringPointer(value string) *string {
	return &value
}

// TestEdgeDatabaseHelpersM08 covers the accessors that need no database.
func TestEdgeDatabaseHelpersM08(t *testing.T) {
	keydb := models.StandaloneKeydb{UUID: "databasepublicid1", EnableSSL: true}
	keydb.KeydbPassword.Value = "p@ss word"
	if got, want := keydb.InternalDBURL(), "rediss://:p%40ss%20word@databasepublicid1:6380/0"; got != want {
		t.Fatalf("the KeyDB internal URL is %q, want %q", got, want)
	}

	port := int32(6379)
	public := models.StandaloneDragonfly{UUID: "databasepublicid1", IsPublic: true, PublicPort: &port}
	public.DragonflyPassword.Value = "secret"
	if got, want := public.ExternalDBURL(m08StringPointer("2a01:4f8::1")), "redis://:secret@[2a01:4f8::1]:6379/0"; got == nil || *got != want {
		t.Fatalf("the Dragonfly external URL is %v, want %q", got, want)
	}
	if got := public.ExternalDBURL(nil); got != nil {
		t.Fatalf("a Dragonfly database without a host has the external URL %q", *got)
	}

	clickhouse := models.StandaloneClickhouse{UUID: "databasepublicid1", ClickhouseAdminUser: "admin"}
	clickhouse.ClickhouseAdminPassword.Value = "secret"
	if got, want := clickhouse.InternalDBURL(), "clickhouse://admin:secret@databasepublicid1:9000/default"; got != want {
		t.Fatalf("the ClickHouse internal URL is %q, want %q", got, want)
	}

	sqlite := models.StandaloneSqlite{SqliteDatabases: " app.sqlite , bad/name, ,reports.db.1 "}
	if got, want := sqlite.DatabaseFiles(), []string{"app.sqlite", "reports.db.1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the SQLite files are %v, want %v", got, want)
	}
	if got, want := sqlite.DefaultRestoreFile(m08StringPointer("/backups/app.sqlite.2026.gz")), "app.sqlite"; got == nil || *got != want {
		t.Fatalf("the SQLite restore file is %v, want %q", got, want)
	}
	empty := models.StandaloneSqlite{}
	if got, err := empty.DatabaseFilePath(nil); err == nil {
		t.Fatalf("a SQLite database without files has the path %q", got)
	}

	first := clickhouse.ConfigurationHash([]string{"B=2", "A=1"})
	second := clickhouse.ConfigurationHash([]string{"A=1", "B=2"})
	if first != second {
		t.Fatal("the configuration hash depends on the order of the values")
	}
}
