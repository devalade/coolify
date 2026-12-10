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

// TestStandaloneDatabaseModelsRoundTripWithPHP is the gate for M-07. It
// inserts the rows the PHP models write for standalone PostgreSQL, MySQL,
// MariaDB, MongoDB and Redis databases, reads them through the Go models,
// compares every cast value and accessor, updates them, creates a row through
// the Go model, and asks the PHP models to read all of it back.
func TestStandaloneDatabaseModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := m07GenerateRows(t, php, autoload)
	dsn := m07PrepareDatabase(t, baseURL)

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

	m07InsertRows(t, ctx, fixture)
	m07AssertValues(t, ctx, fixture)
	m07AssertAccessors(t, ctx, fixture)
	m07AssertScopes(t, ctx)

	expected := m07UpdateRows(t, ctx, fixture)
	m07AssertConfigurationHash(t, ctx, expected)
	m07AssertCreatedRow(t, ctx, fixture, expected)

	m07VerifyWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

type m07Fixture struct {
	AppKey   string              `json:"app_key"`
	Rows     map[string][]m07Row `json:"rows"`
	ServerIP string              `json:"server_ip"`
}

type m07Row struct {
	ID        int64          `json:"id"`
	Raw       map[string]any `json:"raw,omitempty"`
	Plain     map[string]any `json:"plain,omitempty"`
	Accessors map[string]any `json:"accessors,omitempty"`
}

// m07Tables lists the tables the gate creates, in the order their rows insert.
var m07Tables = []string{
	"teams",
	"projects",
	"environments",
	"private_keys",
	"servers",
	"server_settings",
	"standalone_dockers",
	"standalone_postgresqls",
	"standalone_mysqls",
	"standalone_mariadbs",
	"standalone_mongodbs",
	"standalone_redis",
	// The PHP Redis accessors look up REDIS_PASSWORD here, so the table must
	// exist even though the gate writes no row.
	"environment_variables",
}

// m07DatabaseTables are the tables whose primary row the gate compares,
// updates and verifies.
var m07DatabaseTables = []string{
	"standalone_postgresqls",
	"standalone_mysqls",
	"standalone_mariadbs",
	"standalone_mongodbs",
	"standalone_redis",
}

func m07GenerateRows(t *testing.T, php, autoload string) m07Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m07/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m07Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func m07PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m07")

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
	for i := len(m07Tables) - 1; i >= 0; i-- {
		table := m07Tables[i]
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
	for _, table := range m07Tables {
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

func m07InsertRows(t *testing.T, ctx context.Context, fixture m07Fixture) {
	t.Helper()

	for _, table := range m07Tables {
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

func m07PrimaryRow(t *testing.T, fixture m07Fixture, table string) m07Row {
	t.Helper()

	for _, spec := range fixture.Rows[table] {
		if spec.Plain != nil {
			return spec
		}
	}

	t.Fatalf("the fixture has no primary row for %s", table)

	return m07Row{}
}

func m07AssertValues(t *testing.T, ctx context.Context, fixture m07Fixture) {
	t.Helper()

	postgresSpec := m07PrimaryRow(t, fixture, "standalone_postgresqls")
	postgresql, err := model.Find[models.StandalonePostgresql](ctx, postgresSpec.ID)
	if err != nil {
		t.Fatalf("read the PostgreSQL database: %v", err)
	}
	assertM03Plain(t, "standalone_postgresqls", postgresSpec.Plain, &postgresql)

	mysqlSpec := m07PrimaryRow(t, fixture, "standalone_mysqls")
	mysql, err := model.Find[models.StandaloneMysql](ctx, mysqlSpec.ID)
	if err != nil {
		t.Fatalf("read the MySQL database: %v", err)
	}
	assertM03Plain(t, "standalone_mysqls", mysqlSpec.Plain, &mysql)

	mariadbSpec := m07PrimaryRow(t, fixture, "standalone_mariadbs")
	mariadb, err := model.Find[models.StandaloneMariadb](ctx, mariadbSpec.ID)
	if err != nil {
		t.Fatalf("read the MariaDB database: %v", err)
	}
	assertM03Plain(t, "standalone_mariadbs", mariadbSpec.Plain, &mariadb)

	mongodbSpec := m07PrimaryRow(t, fixture, "standalone_mongodbs")
	mongodb, err := model.Find[models.StandaloneMongodb](ctx, mongodbSpec.ID)
	if err != nil {
		t.Fatalf("read the MongoDB database: %v", err)
	}
	assertM03Plain(t, "standalone_mongodbs", mongodbSpec.Plain, &mongodb)

	redisSpec := m07PrimaryRow(t, fixture, "standalone_redis")
	redis, err := model.Find[models.StandaloneRedis](ctx, redisSpec.ID)
	if err != nil {
		t.Fatalf("read the Redis database: %v", err)
	}
	assertM03Plain(t, "standalone_redis", redisSpec.Plain, &redis)
}

func m07AssertAccessors(t *testing.T, ctx context.Context, fixture m07Fixture) {
	t.Helper()

	server := serverForM07(t, ctx)

	postgresql, err := model.Query[models.StandalonePostgresql]().With("environment.project.team").Find(ctx, 101)
	if err != nil {
		t.Fatalf("load the PostgreSQL database: %v", err)
	}
	if postgresql.Type() != "standalone-postgresql" || postgresql.IsInstanceDatabase() {
		t.Fatalf("the PostgreSQL type is %q, instance %v", postgresql.Type(), postgresql.IsInstanceDatabase())
	}
	if !postgresql.IsRunning() || postgresql.IsExited() {
		t.Fatalf("the PostgreSQL status %q reports running=%v exited=%v", postgresql.Status, postgresql.IsRunning(), postgresql.IsExited())
	}
	if got := postgresql.StatusWithHealth(); got != "running:healthy" {
		t.Fatalf("the PostgreSQL status with health is %q", got)
	}
	if got := postgresql.PortsMappingsArray(); len(got) != 0 {
		t.Fatalf("the PostgreSQL port mappings are %v, want none", got)
	}
	if got, want := postgresql.InternalDBURL(), "postgres://postgres:p%40ss%20word%2Fwith%3Achars@databasepublicid00101:5432/orders"; got != want {
		t.Fatalf("the PostgreSQL internal URL is %q, want %q", got, want)
	}
	if postgresql.ExternalDBURL(&fixture.ServerIP) != nil {
		t.Fatal("a private PostgreSQL database has an external URL")
	}
	if !postgresql.ServerStatus(server) || postgresql.ServerStatus(nil) {
		t.Fatal("the PostgreSQL server status does not follow the server")
	}
	if project := postgresql.Project(); project == nil || project.Name != "Analytics" {
		t.Fatalf("the PostgreSQL project is %+v", project)
	}
	if team := postgresql.Team(); team == nil || team.Name != "Analytical Engines Team" {
		t.Fatalf("the PostgreSQL team is %+v", team)
	}
	if postgresql.HealthCheck() != (models.StandaloneDatabaseHealthCheck{Enabled: false, Interval: 30, Timeout: 10, Retries: 3, StartPeriod: 20}) {
		t.Fatalf("the PostgreSQL health check is %+v", postgresql.HealthCheck())
	}
	if postgresql.IsHealthcheckEnabled() {
		t.Fatal("the disabled PostgreSQL health check reports enabled")
	}
	configuration := postgresql.HealthCheck().Configuration([]string{"CMD", "pg_isready"})
	if configuration["interval"] != "30s" || configuration["timeout"] != "10s" ||
		configuration["retries"] != int32(3) || configuration["start_period"] != "20s" {
		t.Fatalf("the PostgreSQL health check configuration is %+v", configuration)
	}
	if got := postgresql.HealthCheck().PortArguments(m07StringPointer("port = 5433\n"), "-p"); !reflect.DeepEqual(got, []string{"-p", "5433"}) {
		t.Fatalf("the PostgreSQL port arguments are %v", got)
	}
	if postgresql.RedactsAllEnvValuesInLogs() || !postgresql.IsBackupSolutionAvailable() {
		t.Fatal("the PostgreSQL flags do not match the row")
	}

	instance, err := model.Find[models.StandalonePostgresql](ctx, 0)
	if err != nil {
		t.Fatalf("read the instance database: %v", err)
	}
	if !instance.IsInstanceDatabase() || instance.StatusWithHealth() != "running:healthy" {
		t.Fatalf("the instance database is %+v", instance)
	}

	mysql, err := model.Find[models.StandaloneMysql](ctx, 102)
	if err != nil {
		t.Fatalf("read the MySQL database: %v", err)
	}
	if mysql.Type() != "standalone-mysql" || mysql.StatusWithHealth() != "running:healthy" {
		t.Fatalf("the MySQL type is %q and status %q", mysql.Type(), mysql.StatusWithHealth())
	}
	if got, want := mysql.PortsMappingsArray(), []string{"8080:80", "8443:443"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the MySQL port mappings are %v, want %v", got, want)
	}
	if got, want := mysql.InternalDBURL(), "mysql://app%20user:user%20p%40ss@databasepublicid00102:3306/shop"; got != want {
		t.Fatalf("the MySQL internal URL is %q, want %q", got, want)
	}
	if got, want := mysql.ExternalDBURL(&fixture.ServerIP), "mysql://app%20user:user%20p%40ss@203.0.113.21:33061/shop"; got == nil || *got != want {
		t.Fatalf("the MySQL external URL is %v, want %q", got, want)
	}
	if !mysql.IsRunning() || mysql.IsExited() || !mysql.IsBackupSolutionAvailable() {
		t.Fatal("the MySQL flags do not match the row")
	}

	mariadb, err := model.Find[models.StandaloneMariadb](ctx, 103)
	if err != nil {
		t.Fatalf("read the MariaDB database: %v", err)
	}
	if mariadb.Type() != "standalone-mariadb" || mariadb.StatusWithHealth() != "restarting:1" {
		t.Fatalf("the MariaDB type is %q and status %q", mariadb.Type(), mariadb.StatusWithHealth())
	}
	if mariadb.IsRunning() || mariadb.IsExited() {
		t.Fatal("a restarting MariaDB database reports running or exited")
	}
	if got, want := mariadb.InternalDBURL(), "mysql://blog%20user:blog%20p%40ss@databasepublicid00103:3306/blog"; got != want {
		t.Fatalf("the MariaDB internal URL is %q, want %q", got, want)
	}

	mongodb, err := model.Find[models.StandaloneMongodb](ctx, 104)
	if err != nil {
		t.Fatalf("read the MongoDB database: %v", err)
	}
	if mongodb.Type() != "standalone-mongodb" || mongodb.StatusWithHealth() != "running:unhealthy" {
		t.Fatalf("the MongoDB type is %q and status %q", mongodb.Type(), mongodb.StatusWithHealth())
	}
	if got, want := mongodb.InternalDBURL(), "mongodb://root:mongo%20p%40ss@databasepublicid00104:27017/?directConnection=true&tls=true&tlsCAFile=/etc/mongo/certs/ca.pem&tlsCertificateKeyFile=/etc/mongo/certs/server.pem"; got != want {
		t.Fatalf("the MongoDB internal URL is %q, want %q", got, want)
	}

	redis, err := model.Find[models.StandaloneRedis](ctx, 105)
	if err != nil {
		t.Fatalf("read the Redis database: %v", err)
	}
	if redis.Type() != "standalone-redis" || redis.RedisVersion() != "9-alpine" {
		t.Fatalf("the Redis type is %q and version %q", redis.Type(), redis.RedisVersion())
	}
	if !redis.IsExited() || redis.IsRunning() || redis.IsBackupSolutionAvailable() {
		t.Fatal("the Redis flags do not match the row")
	}
	if got, want := redis.InternalDBURL(redis.RedisUsername(), ""), "rediss://default:@databasepublicid00105:6380/0"; got != want {
		t.Fatalf("the Redis internal URL is %q, want %q", got, want)
	}
	if got, want := redis.ExternalDBURL(&fixture.ServerIP, redis.RedisUsername(), ""), "rediss://default:@203.0.113.21:63791/0"; got == nil || *got != want {
		t.Fatalf("the Redis external URL is %v, want %q", got, want)
	}
}

func serverForM07(t *testing.T, ctx context.Context) *models.Server {
	t.Helper()

	server, err := model.Query[models.Server]().With("settings").Find(ctx, 21)
	if err != nil {
		t.Fatalf("load the server: %v", err)
	}

	return &server
}

func m07AssertScopes(t *testing.T, ctx context.Context) {
	t.Helper()

	all, err := model.Query[models.StandalonePostgresql]().Get(ctx)
	if err != nil {
		t.Fatalf("load every PostgreSQL database: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("%d PostgreSQL databases, want 3", len(all))
	}

	live, err := model.Query[models.StandalonePostgresql]().
		Scope(models.StandaloneDatabasesNotDeleted[models.StandalonePostgresql]).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the live PostgreSQL databases: %v", err)
	}
	if len(live) != 2 {
		t.Fatalf("%d live PostgreSQL databases, want 2", len(live))
	}

	team, err := model.Query[models.StandalonePostgresql]().Scope(models.PostgresqlDatabasesOfTeam(9)).Get(ctx)
	if err != nil {
		t.Fatalf("load the team PostgreSQL databases: %v", err)
	}
	if names := m07PostgresNames(team); !reflect.DeepEqual(names, []string{"Orders database"}) {
		t.Fatalf("the team PostgreSQL databases are %v", names)
	}

	teamMysql, err := model.Query[models.StandaloneMysql]().Scope(models.MysqlDatabasesOfTeam(9)).Get(ctx)
	if err != nil {
		t.Fatalf("load the team MySQL databases: %v", err)
	}
	if names := m07MysqlNames(teamMysql); !reflect.DeepEqual(names, []string{"Shop database"}) {
		t.Fatalf("the team MySQL databases are %v", names)
	}

	otherTeamMysql, err := model.Query[models.StandaloneMysql]().Scope(models.MysqlDatabasesOfTeam(10)).Get(ctx)
	if err != nil {
		t.Fatalf("load the other team's MySQL databases: %v", err)
	}
	if names := m07MysqlNames(otherTeamMysql); !reflect.DeepEqual(names, []string{"Other team database"}) {
		t.Fatalf("the other team's MySQL databases are %v", names)
	}
}

func m07PostgresNames(databases []models.StandalonePostgresql) []string {
	names := make([]string, 0, len(databases))
	for _, database := range databases {
		names = append(names, database.Name)
	}

	return names
}

func m07MysqlNames(databases []models.StandaloneMysql) []string {
	names := make([]string, 0, len(databases))
	for _, database := range databases {
		names = append(names, database.Name)
	}

	return names
}

func m07UpdateRows(t *testing.T, ctx context.Context, fixture m07Fixture) map[string][]m07Row {
	t.Helper()

	expected := map[string][]m07Row{}
	for _, table := range m07DatabaseTables {
		spec := m07PrimaryRow(t, fixture, table)
		expected[table] = []m07Row{{ID: spec.ID, Plain: copyMap(spec.Plain)}}
	}

	server := serverForM07(t, ctx)

	postgresql, err := model.Find[models.StandalonePostgresql](ctx, 101)
	if err != nil {
		t.Fatalf("read the PostgreSQL database: %v", err)
	}
	if err := model.Update(ctx, &postgresql, db.Values{
		"name":                      "<b>Renamed Postgres</b>",
		"description":               "<i>Renamed in Go</i>",
		"postgres_password":         "new:s3cret/word p@ss",
		"postgres_initdb_args":      "--auth-local=trust",
		"postgres_host_auth_method": "trust",
		"init_scripts":              db.NewJSON([]any{map[string]any{"name": "go.sql"}}),
		"status":                    "running (unhealthy)",
		"ports_mappings":            "",
		"enable_ssl":                true,
		"ssl_mode":                  "verify-full",
		"is_public":                 true,
		"public_port":               54321,
	}); err != nil {
		t.Fatalf("update the PostgreSQL database: %v", err)
	}
	delete(expected["standalone_postgresqls"][0].Plain, "last_online_at")
	m07SetPlain(t, expected, "standalone_postgresqls", map[string]any{
		"name":                      "Renamed Postgres",
		"description":               "Renamed in Go",
		"postgres_password":         "new:s3cret/word p@ss",
		"postgres_initdb_args":      "--auth-local=trust",
		"postgres_host_auth_method": "trust",
		"init_scripts":              []any{map[string]any{"name": "go.sql"}},
		"status":                    "running:unhealthy",
		"ports_mappings":            nil,
		"enable_ssl":                true,
		"ssl_mode":                  "verify-full",
		"is_public":                 true,
		"public_port":               54321,
	})
	expected["standalone_postgresqls"][0].Accessors = m07Accessors(&postgresql, fixture.ServerIP, server)

	mysql, err := model.Find[models.StandaloneMysql](ctx, 102)
	if err != nil {
		t.Fatalf("read the MySQL database: %v", err)
	}
	if err := model.Update(ctx, &mysql, db.Values{
		"name":                "<b>Renamed MySQL</b>",
		"mysql_root_password": "new root",
		"mysql_password":      "new user p@ss",
		"mysql_conf":          "innodb_buffer_pool_size=256M",
		"status":              "exited (1)",
		"ports_mappings":      "9090:90",
		"enable_ssl":          true,
		"ssl_mode":            "VERIFY_IDENTITY",
		"public_port":         33062,
	}); err != nil {
		t.Fatalf("update the MySQL database: %v", err)
	}
	delete(expected["standalone_mysqls"][0].Plain, "last_online_at")
	m07SetPlain(t, expected, "standalone_mysqls", map[string]any{
		"name":                "Renamed MySQL",
		"mysql_root_password": "new root",
		"mysql_password":      "new user p@ss",
		"mysql_conf":          "innodb_buffer_pool_size=256M",
		"status":              "exited:1",
		"ports_mappings":      "9090:90",
		"enable_ssl":          true,
		"ssl_mode":            "VERIFY_IDENTITY",
		"public_port":         33062,
	})
	expected["standalone_mysqls"][0].Accessors = m07Accessors(&mysql, fixture.ServerIP, server)

	mariadb, err := model.Find[models.StandaloneMariadb](ctx, 103)
	if err != nil {
		t.Fatalf("read the MariaDB database: %v", err)
	}
	if err := model.Update(ctx, &mariadb, db.Values{
		"name":             "<b>Renamed MariaDB</b>",
		"mariadb_password": "new maria p@ss",
		"mariadb_conf":     "max_connections=150",
		"status":           "exited (0)",
		"ports_mappings":   "1234:1234",
		"enable_ssl":       false,
	}); err != nil {
		t.Fatalf("update the MariaDB database: %v", err)
	}
	delete(expected["standalone_mariadbs"][0].Plain, "last_online_at")
	m07SetPlain(t, expected, "standalone_mariadbs", map[string]any{
		"name":             "Renamed MariaDB",
		"mariadb_password": "new maria p@ss",
		"mariadb_conf":     "max_connections=150",
		"status":           "exited:0",
		"ports_mappings":   "1234:1234",
		"enable_ssl":       false,
	})
	expected["standalone_mariadbs"][0].Accessors = m07Accessors(&mariadb, fixture.ServerIP, server)

	mongodb, err := model.Find[models.StandaloneMongodb](ctx, 104)
	if err != nil {
		t.Fatalf("read the MongoDB database: %v", err)
	}
	if err := model.Update(ctx, &mongodb, db.Values{
		"name":                       "<b>Renamed MongoDB</b>",
		"mongo_conf":                 "storage.wiredTiger.engineConfig.cacheSizeGB: 2",
		"mongo_initdb_root_password": "new mongo p@ss",
		"status":                     "restarting (2)",
		"ssl_mode":                   "require",
		"is_public":                  false,
		"public_port":                nil,
	}); err != nil {
		t.Fatalf("update the MongoDB database: %v", err)
	}
	delete(expected["standalone_mongodbs"][0].Plain, "last_online_at")
	m07SetPlain(t, expected, "standalone_mongodbs", map[string]any{
		"name":                       "Renamed MongoDB",
		"mongo_conf":                 "storage.wiredTiger.engineConfig.cacheSizeGB: 2",
		"mongo_initdb_root_password": "new mongo p@ss",
		"status":                     "restarting:2",
		"ssl_mode":                   "require",
		"is_public":                  false,
		"public_port":                nil,
	})
	expected["standalone_mongodbs"][0].Accessors = m07Accessors(&mongodb, fixture.ServerIP, server)

	redis, err := model.Find[models.StandaloneRedis](ctx, 105)
	if err != nil {
		t.Fatalf("read the Redis database: %v", err)
	}
	if err := model.Update(ctx, &redis, db.Values{
		"name":           "<b>Renamed Redis</b>",
		"redis_conf":     "maxmemory-policy volatile-lru",
		"status":         "running (healthy)",
		"image":          "redis:7.2",
		"enable_ssl":     false,
		"is_public":      false,
		"ports_mappings": nil,
	}); err != nil {
		t.Fatalf("update the Redis database: %v", err)
	}
	delete(expected["standalone_redis"][0].Plain, "last_online_at")
	m07SetPlain(t, expected, "standalone_redis", map[string]any{
		"name":           "Renamed Redis",
		"redis_conf":     "maxmemory-policy volatile-lru",
		"status":         "running:healthy",
		"image":          "redis:7.2",
		"enable_ssl":     false,
		"is_public":      false,
		"ports_mappings": nil,
	})
	expected["standalone_redis"][0].Accessors = m07Accessors(&redis, fixture.ServerIP, server)

	return expected
}

// m07Accessors are the values that the PHP accessors report for a row, which
// the verify script compares with its own.
func m07Accessors(database any, serverIP string, server *models.Server) map[string]any {
	switch database := database.(type) {
	case *models.StandalonePostgresql:
		return map[string]any{
			"internal_db_url": database.InternalDBURL(),
			"external_db_url": database.ExternalDBURL(&serverIP),
			"database_type":   database.Type(),
			"server_status":   database.ServerStatus(server),
		}
	case *models.StandaloneMysql:
		return map[string]any{
			"internal_db_url": database.InternalDBURL(),
			"external_db_url": database.ExternalDBURL(&serverIP),
			"database_type":   database.Type(),
			"server_status":   database.ServerStatus(server),
		}
	case *models.StandaloneMariadb:
		return map[string]any{
			"internal_db_url": database.InternalDBURL(),
			"external_db_url": database.ExternalDBURL(&serverIP),
			"database_type":   database.Type(),
			"server_status":   database.ServerStatus(server),
		}
	case *models.StandaloneMongodb:
		return map[string]any{
			"internal_db_url": database.InternalDBURL(),
			"external_db_url": database.ExternalDBURL(&serverIP),
			"database_type":   database.Type(),
			"server_status":   database.ServerStatus(server),
		}
	case *models.StandaloneRedis:
		return map[string]any{
			"internal_db_url": database.InternalDBURL(database.RedisUsername(), ""),
			"external_db_url": database.ExternalDBURL(&serverIP, database.RedisUsername(), ""),
			"database_type":   database.Type(),
			"server_status":   database.ServerStatus(server),
		}
	}

	return nil
}

func m07AssertConfigurationHash(t *testing.T, ctx context.Context, expected map[string][]m07Row) {
	t.Helper()

	postgresql, err := model.Find[models.StandalonePostgresql](ctx, 101)
	if err != nil {
		t.Fatalf("read the PostgreSQL database: %v", err)
	}
	values := []string{"APP_ENV=production", "APP_KEY=secret"}

	changed, err := postgresql.IsConfigurationChanged(ctx, values, true)
	if err != nil {
		t.Fatalf("compare the PostgreSQL configuration: %v", err)
	}
	if !changed || postgresql.ConfigHash == nil {
		t.Fatal("the first configuration comparison did not store a hash")
	}
	stored := *postgresql.ConfigHash

	changed, err = postgresql.IsConfigurationChanged(ctx, []string{"APP_KEY=secret", "APP_ENV=production"}, true)
	if err != nil {
		t.Fatalf("compare the unchanged PostgreSQL configuration: %v", err)
	}
	if changed {
		t.Fatal("the values in another order count as a changed configuration")
	}

	changed, err = postgresql.IsConfigurationChanged(ctx, []string{"APP_ENV=staging"}, false)
	if err != nil {
		t.Fatalf("compare the changed PostgreSQL configuration: %v", err)
	}
	if !changed {
		t.Fatal("a changed environment value does not change the configuration hash")
	}

	m07SetPlain(t, expected, "standalone_postgresqls", map[string]any{"config_hash": stored})
}

func m07AssertCreatedRow(t *testing.T, ctx context.Context, fixture m07Fixture, expected map[string][]m07Row) {
	t.Helper()

	fresh := models.StandaloneRedis{
		Name:            "<b>Fresh</b> cache",
		Image:           "redis:7.4",
		Status:          "running (healthy)",
		PortsMappings:   m07StringPointer(""),
		DestinationType: "App\\Models\\StandaloneDocker",
		DestinationID:   51,
	}
	if err := model.Create(ctx, &fresh); err != nil {
		t.Fatalf("create the Redis database: %v", err)
	}

	if fresh.ID == 0 || fresh.UUID == "" {
		t.Fatalf("the created Redis row has id %d and uuid %q", fresh.ID, fresh.UUID)
	}
	if fresh.Name != "Fresh cache" || fresh.Status != "running:healthy" || fresh.PortsMappings != nil {
		t.Fatalf("the created Redis row is %+v", fresh)
	}
	if fresh.LastOnlineAt.IsZero() {
		t.Fatal("the created Redis row has no last online time")
	}
	if !fresh.HealthCheckEnabled || fresh.HealthCheckInterval != 15 {
		t.Fatalf("the created Redis row health check is %+v", fresh.HealthCheck())
	}

	expected["standalone_redis"] = append(expected["standalone_redis"], m07Row{
		ID: fresh.ID,
		Plain: map[string]any{
			"uuid":                    fresh.UUID,
			"name":                    "Fresh cache",
			"status":                  "running:healthy",
			"image":                   "redis:7.4",
			"ports_mappings":          nil,
			"enable_ssl":              false,
			"is_public":               false,
			"health_check_enabled":    true,
			"health_check_interval":   15,
			"destination_type":        "App\\Models\\StandaloneDocker",
			"destination_id":          51,
			"environment_id":          nil,
			"legacy_password_quoting": false,
		},
		Accessors: m07Accessors(&fresh, fixture.ServerIP, serverForM07(t, ctx)),
	})
}

func m07SetPlain(t *testing.T, expected map[string][]m07Row, table string, values map[string]any) {
	t.Helper()

	for i := range expected[table] {
		for column, value := range values {
			expected[table][i].Plain[column] = value
		}
	}
}

func m07VerifyWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string][]m07Row) {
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

	command := exec.Command(php, "testdata/m07/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(encoded)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}

func m07StringPointer(value string) *string {
	return &value
}

// TestStandaloneDatabaseHelpersM07 covers the accessors that need no database.
func TestStandaloneDatabaseHelpersM07(t *testing.T) {
	for given, want := range map[string]string{
		"running":             "running:unhealthy",
		"running (healthy)":   "running:healthy",
		"running:healthy":     "running:healthy",
		"exited (0)":          "exited:0",
		"restarting (1)":      "restarting:1",
		"paused():":           "paused:",
		"created (unhealthy)": "created:unhealthy",
	} {
		database := models.StandaloneRedis{Status: given}
		if got := database.StatusWithHealth(); got != want {
			t.Errorf("StatusWithHealth(%q) = %q, want %q", given, got, want)
		}
	}

	redis := models.StandaloneRedis{UUID: "databasepublicid1", Image: "valkey/valkey:9-alpine", EnableSSL: true}
	if got, want := redis.InternalDBURL("custom user", "p@ss word"), "rediss://custom%20user:p%40ss%20word@databasepublicid1:6380/0"; got != want {
		t.Fatalf("the Redis internal URL is %q, want %q", got, want)
	}
	old := models.StandaloneRedis{UUID: "databasepublicid1", Image: "redis:5.0"}
	if got, want := old.InternalDBURL("custom", "secret"), "redis://secret@databasepublicid1:6379/0"; got != want {
		t.Fatalf("the Redis 5 internal URL is %q, want %q", got, want)
	}

	port := int32(6379)
	public := models.StandaloneRedis{UUID: "databasepublicid1", Image: "redis:5.0", IsPublic: true, PublicPort: &port}
	if got := public.ExternalDBURL(nil, "custom", "secret"); got != nil {
		t.Fatalf("a Redis database without a host has the external URL %q", *got)
	}

	postgresql := models.StandalonePostgresql{
		UUID:                   "databasepublicid1",
		PostgresUser:           "postgres",
		PostgresDb:             "orders",
		IsPublic:               true,
		PublicPort:             m07Int32Pointer(5433),
		EnableSSL:              true,
		SSLMode:                "verify-full",
		HealthCheckEnabled:     true,
		HealthCheckInterval:    15,
		HealthCheckTimeout:     5,
		HealthCheckRetries:     5,
		HealthCheckStartPeriod: 5,
	}
	postgresql.PostgresPassword.Value = "p@ss"

	if got, want := postgresql.ExternalDBURL(m07StringPointer("2a01:4f8::1")), "postgres://postgres:p%40ss@[2a01:4f8::1]:5433/orders?sslmode=verify-full&sslrootcert=/etc/ssl/certs/coolify-ca.crt"; got == nil || *got != want {
		t.Fatalf("the PostgreSQL external URL is %v, want %q", got, want)
	}
	if got := postgresql.HealthCheck().PortArguments(m07StringPointer("listen = 5432\nport: 6543"), "-p"); !reflect.DeepEqual(got, []string{"-p", "6543"}) {
		t.Fatalf("the port arguments are %v", got)
	}
	if got := postgresql.HealthCheck().PortArguments(nil, "-p"); got != nil {
		t.Fatalf("a configuration without a port has the arguments %v", got)
	}

	first := postgresql.ConfigurationHash([]string{"B=2", "A=1"})
	second := postgresql.ConfigurationHash([]string{"A=1", "B=2"})
	if first != second {
		t.Fatal("the configuration hash depends on the order of the values")
	}
	if first == postgresql.ConfigurationHash([]string{"A=1"}) {
		t.Fatal("a different set of values has the same configuration hash")
	}
}

func m07Int32Pointer(value int32) *int32 {
	return &value
}
