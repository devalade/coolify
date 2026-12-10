package models_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/numeric"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestServerModelsRoundTripWithPHP is the gate for M-03. It inserts the rows
// the PHP models write for servers and their settings, keys, destinations,
// host scans and certificates, reads them through the Go models, compares
// every cast value, updates them, and asks the PHP models to read the rows Go
// wrote back.
func TestServerModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := generateM03Rows(t, php, autoload)
	dsn := prepareM03Database(t, baseURL)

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

	insertM03Rows(t, ctx, fixture)
	assertM03Values(t, ctx, fixture)
	assertM03Relationships(t, ctx)
	assertM03Scopes(t, ctx)
	assertM03PrivateKeyFingerprint(t, ctx, fixture)
	assertM03SettingsCreating(t, ctx)
	expected := updateM03Rows(t, ctx, fixture)

	verifyM03RowsWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

type m03Fixture struct {
	AppKey string           `json:"app_key"`
	Rows   map[string]row   `json:"rows"`
	Extra  map[string][]row `json:"extra"`
	Keys   map[string]struct {
		Private     string `json:"private"`
		Fingerprint string `json:"fingerprint"`
	} `json:"keys"`
}

// m03ServerTables lists the tables the gate creates, in the order their rows
// insert. The instance settings row is inserted by the test itself.
var m03ServerTables = []string{
	"instance_settings",
	"teams",
	"private_keys",
	"servers",
	"server_settings",
	"standalone_dockers",
	"swarm_dockers",
	"server_host_scans",
	"ssl_certificates",
}

// m03ServerRowTables are the tables whose rows the PHP fixture provides.
var m03ServerRowTables = m03ServerTables[1:]

func generateM03Rows(t *testing.T, php, autoload string) m03Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m03/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m03Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareM03Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m03")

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
	for i := len(m03ServerTables) - 1; i >= 0; i-- {
		table := m03ServerTables[i]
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
		if table != "instance_settings" {
			seq := table + "_id_seq"
			if _, err := db.Exec(ctx, "create sequence if not exists "+seq); err != nil {
				t.Fatalf("create the %s sequence: %v", table, err)
			}
			if _, err := db.Exec(ctx, "alter table "+table+" alter column id set default nextval('"+seq+"'::regclass)"); err != nil {
				t.Fatalf("give %s a generated id: %v", table, err)
			}
		}
	}

	return targetURL.String()
}

// createServerTableSQL reads the CREATE TABLE of one table from the PHP dump.
// These tables may end in a WITH clause, which the plain M-01 helper does not
// expect.
func createM03TableSQL(dump, table string) (string, error) {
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

func insertM03Rows(t *testing.T, ctx context.Context, fixture m03Fixture) {
	t.Helper()

	if err := db.Table("instance_settings").Insert(ctx, db.Values{
		"id":   0,
		"fqdn": "https://coolify.example.com",
	}); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}

	for _, table := range m03ServerRowTables {
		spec, ok := fixture.Rows[table]
		if !ok {
			t.Fatalf("the fixture has no %s row", table)
		}
		insertServerRow(t, ctx, table, spec)

		for _, extra := range fixture.Extra[table] {
			insertServerRow(t, ctx, table, extra)
		}
	}
}

func insertServerRow(t *testing.T, ctx context.Context, table string, spec row) {
	t.Helper()

	values := db.Values{}
	for column, value := range spec.Raw {
		values[column] = sqlValue(value)
	}
	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("insert %s %d: %v", table, spec.ID, err)
	}
}

func assertM03Values(t *testing.T, ctx context.Context, fixture m03Fixture) {
	t.Helper()

	server, err := model.Find[models.Server](ctx, fixture.Rows["servers"].ID)
	if err != nil {
		t.Fatalf("read the server: %v", err)
	}
	assertM03Plain(t, "servers", fixture.Rows["servers"].Plain, &server)

	settings, err := model.Find[models.ServerSetting](ctx, fixture.Rows["server_settings"].ID)
	if err != nil {
		t.Fatalf("read the server settings: %v", err)
	}
	assertM03Plain(t, "server_settings", fixture.Rows["server_settings"].Plain, &settings)

	key, err := model.Find[models.PrivateKey](ctx, fixture.Rows["private_keys"].ID)
	if err != nil {
		t.Fatalf("read the private key: %v", err)
	}
	assertM03Plain(t, "private_keys", fixture.Rows["private_keys"].Plain, &key)

	standalone, err := model.Find[models.StandaloneDocker](ctx, fixture.Rows["standalone_dockers"].ID)
	if err != nil {
		t.Fatalf("read the standalone destination: %v", err)
	}
	assertM03Plain(t, "standalone_dockers", fixture.Rows["standalone_dockers"].Plain, &standalone)

	swarm, err := model.Find[models.SwarmDocker](ctx, fixture.Rows["swarm_dockers"].ID)
	if err != nil {
		t.Fatalf("read the swarm destination: %v", err)
	}
	assertM03Plain(t, "swarm_dockers", fixture.Rows["swarm_dockers"].Plain, &swarm)

	scan, err := model.Find[models.ServerHostScan](ctx, fixture.Rows["server_host_scans"].ID)
	if err != nil {
		t.Fatalf("read the host scan: %v", err)
	}
	assertM03Plain(t, "server_host_scans", fixture.Rows["server_host_scans"].Plain, &scan)

	certificate, err := model.Find[models.SslCertificate](ctx, fixture.Rows["ssl_certificates"].ID)
	if err != nil {
		t.Fatalf("read the certificate: %v", err)
	}
	assertM03Plain(t, "ssl_certificates", fixture.Rows["ssl_certificates"].Plain, &certificate)

	team, err := model.Find[models.Team](ctx, fixture.Rows["teams"].ID)
	if err != nil {
		t.Fatalf("read the team: %v", err)
	}
	assertM03Plain(t, "teams", fixture.Rows["teams"].Plain, &team)
}

// assertM03Plain compares every cast value of the row. It extends the M-01
// comparison with the calendar, decimal, and encrypted values of these
// models, and compares timestamps by their wall clock, because the columns
// hold a timestamp without a time zone.
func assertM03Plain(t *testing.T, table string, plain map[string]any, stored any) {
	t.Helper()

	value := reflect.ValueOf(stored).Elem()
	for column, want := range plain {
		field, ok := fieldForColumn(value.Type(), column)
		if !ok {
			t.Fatalf("%s has no field for column %s", value.Type(), column)
		}
		assertM03Field(t, table+"."+column, value.FieldByIndex(field.Index), want)
	}
}

func assertM03Field(t *testing.T, label string, got reflect.Value, want any) {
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

	switch value := got.Interface().(type) {
	case crypt.Encrypted[string]:
		if value.Value != fmt.Sprint(want) {
			t.Fatalf("%s decrypts to %q, want %v", label, value.Value, want)
		}
		return
	case numeric.Decimal:
		expected, err := numeric.Parse(fmt.Sprint(want))
		if err != nil {
			t.Fatalf("%s: expected value %v is not a decimal", label, want)
		}
		if !value.Equal(expected) {
			t.Fatalf("%s is %s, want %v", label, value, want)
		}
		return
	case date.Date:
		if text := fmt.Sprint(want); value.String() != text[:min(len(text), 10)] {
			t.Fatalf("%s is %s, want %v", label, value, want)
		}
		return
	case time.Time:
		expected, ok := m03ParsePHPTimestamp(fmt.Sprint(want))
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
		integer, ok := asInt64(want)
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

func m03ParsePHPTimestamp(value string) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.UTC(), true
	}
	if parsed, err := time.Parse("2006-01-02 15:04:05", value); err == nil {
		return parsed, true
	}

	return time.Time{}, false
}

func assertM03Relationships(t *testing.T, ctx context.Context) {
	t.Helper()

	server, err := model.Query[models.Server]().
		With("settings", "host_scan", "private_key", "team", "standalone_dockers", "ssl_certificates").
		Find(ctx, 12)
	if err != nil {
		t.Fatalf("load the server with its relationships: %v", err)
	}
	if server.Settings == nil || server.Settings.ID != 41 {
		t.Fatalf("the server settings are %+v", server.Settings)
	}
	if server.HostScan == nil || server.HostScan.ID != 61 {
		t.Fatalf("the host scan is %+v", server.HostScan)
	}
	if server.PrivateKey == nil || server.PrivateKey.Name != "Production key" || server.PrivateKey.PublicKey() == "" {
		t.Fatalf("the private key is %+v", server.PrivateKey)
	}
	if server.Team == nil || server.Team.Name != "Analytical Engines Team" {
		t.Fatalf("the team is %+v", server.Team)
	}
	if len(server.StandaloneDockers) != 1 || server.StandaloneDockers[0].Network != "coolify" {
		t.Fatalf("the standalone destinations are %+v", server.StandaloneDockers)
	}
	if len(server.SSLCertificates) != 2 {
		t.Fatalf("the server has %d certificates, want 2", len(server.SSLCertificates))
	}
	if server.IsLocalhost() || server.IsTransferredAway() || !server.IsFunctional() {
		t.Fatalf("the server flags are localhost=%v transferred=%v functional=%v",
			server.IsLocalhost(), server.IsTransferredAway(), server.IsFunctional())
	}
	if server.ProxyType() != models.ProxyTraefik || server.ProxyRedirectEnabled() {
		t.Fatalf("the proxy is %q with redirect %v", server.ProxyType(), server.ProxyRedirectEnabled())
	}
	if server.TraefikCertificateResolver(nil) == nil || *server.TraefikCertificateResolver(nil) != "letsencrypt" {
		t.Fatalf("the certificate resolver is %v", server.TraefikCertificateResolver(nil))
	}

	swarmServer, err := model.Query[models.Server]().With("settings", "swarm_dockers").Find(ctx, 13)
	if err != nil {
		t.Fatalf("load the transferred server: %v", err)
	}
	if !swarmServer.IsSwarmManager() || !swarmServer.IsSwarm() || !swarmServer.IsTransferredAway() {
		t.Fatalf("the transferred server flags are manager=%v swarm=%v transferred=%v",
			swarmServer.IsSwarmManager(), swarmServer.IsSwarm(), swarmServer.IsTransferredAway())
	}
	if len(swarmServer.SwarmDockers) != 1 || swarmServer.SwarmDockers[0].Network != "coolify-overlay" {
		t.Fatalf("the swarm destinations are %+v", swarmServer.SwarmDockers)
	}
	if swarmServer.CanBeValidated() {
		t.Fatal("a transferred server can be validated")
	}
	if err := swarmServer.AssertNotTransferredAway(); !errors.Is(err, models.ErrServerTransferredAway) {
		t.Fatalf("a transferred server allows an action: %v", err)
	}

	localhost, err := model.Find[models.Server](ctx, models.LocalhostServerID)
	if err != nil {
		t.Fatalf("read the localhost server: %v", err)
	}
	if !localhost.IsCoolifyHost() || !localhost.IsLocalhost() {
		t.Fatal("the row at id 0 is not the Coolify host")
	}

	key, err := model.Query[models.PrivateKey]().With("servers").Find(ctx, 4)
	if err != nil {
		t.Fatalf("load the private key with its servers: %v", err)
	}
	if len(key.Servers) != 3 {
		t.Fatalf("the key is used by %d servers, want 3", len(key.Servers))
	}

	builder, err := model.Query[models.Server]().With("settings").Find(ctx, 15)
	if err != nil {
		t.Fatalf("read the build server: %v", err)
	}
	if !builder.IsBuildServer() || builder.CanHostResources() || !builder.CanBuildApplications() {
		t.Fatalf("the build server flags are build=%v host=%v canBuild=%v",
			builder.IsBuildServer(), builder.CanHostResources(), builder.CanBuildApplications())
	}
	if builder.Settings.EffectiveServerRole() != models.ServerRoleBuild {
		t.Fatalf("the build server role is %q", builder.Settings.EffectiveServerRole())
	}

	settings, err := model.Find[models.ServerSetting](ctx, 41)
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	if status := settings.PatchStatus(); status == nil || status.Updates != 7 || status.Security != 2 || status.RebootRequired {
		t.Fatalf("the patch status is %+v", status)
	}
	if !settings.HasValidSentinelToken() {
		t.Fatalf("the sentinel token %v is not valid", settings.SentinelToken)
	}
}

func assertM03Scopes(t *testing.T, ctx context.Context) {
	t.Helper()

	live, err := model.Query[models.Server]().
		Scope(models.ServersOwnedByTeam(9)).
		Scope(models.ServersNotDeleted).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the team servers: %v", err)
	}
	if names := m03ServerNames(live); !reflect.DeepEqual(names, []string{"Builder", "Production", "Transferred host"}) {
		t.Fatalf("the live team servers are %v", names)
	}

	managed, err := model.Query[models.Server]().
		Scope(models.ServersOwnedByTeam(9)).
		Scope(models.ServersNotDeleted).
		Scope(models.ServersNotTransferredAway).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the managed servers: %v", err)
	}
	if names := m03ServerNames(managed); !reflect.DeepEqual(names, []string{"Builder", "Production"}) {
		t.Fatalf("the managed team servers are %v", names)
	}

	usable, err := model.Query[models.Server]().Scope(models.ServersOwnedByTeam(9)).Scope(models.UsableServers).Get(ctx)
	if err != nil {
		t.Fatalf("load the usable servers: %v", err)
	}
	if names := m03ServerNames(usable); !reflect.DeepEqual(names, []string{"Builder", "Production"}) {
		t.Fatalf("the usable team servers are %v", names)
	}

	builders, err := model.Query[models.Server]().Scope(models.BuildServers(9)).Get(ctx)
	if err != nil {
		t.Fatalf("load the build servers: %v", err)
	}
	if names := m03ServerNames(builders); !reflect.DeepEqual(names, []string{"Builder"}) {
		t.Fatalf("the build servers are %v", names)
	}

	traefik, err := model.Query[models.Server]().
		Scope(models.ServersOwnedByTeam(9)).
		Scope(models.ServersNotDeleted).
		Scope(models.ServersWhereProxyType(models.ProxyTraefik)).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the Traefik servers: %v", err)
	}
	if names := m03ServerNames(traefik); !reflect.DeepEqual(names, []string{"Production"}) {
		t.Fatalf("the Traefik servers are %v", names)
	}

	configured, err := model.Query[models.Server]().Scope(models.ServersWithProxyConfiguration).Get(ctx)
	if err != nil {
		t.Fatalf("load the servers with a proxy: %v", err)
	}
	for _, server := range configured {
		if server.ID == 14 {
			t.Fatal("a server without a proxy configuration was returned")
		}
	}
	if len(configured) != 4 {
		t.Fatalf("%d servers have a proxy configuration, want 4", len(configured))
	}

	deleted, err := model.Find[models.Server](ctx, 14)
	if err != nil {
		t.Fatalf("read the deleted server: %v", err)
	}
	if !deleted.Trashed() {
		t.Fatal("a server with a deleted_at value is not trashed")
	}
}

func assertM03PrivateKeyFingerprint(t *testing.T, ctx context.Context, fixture m03Fixture) {
	t.Helper()

	key, err := model.Find[models.PrivateKey](ctx, 4)
	if err != nil {
		t.Fatalf("read the private key: %v", err)
	}
	if key.Fingerprint == nil || *key.Fingerprint != fixture.Keys["a"].Fingerprint {
		t.Fatalf("the fingerprint is %v, want %s", key.Fingerprint, fixture.Keys["a"].Fingerprint)
	}
	if public := key.PublicKey(); !strings.HasPrefix(public, "ssh-ed25519 ") {
		t.Fatalf("the public key is %q", public)
	}
	if info := models.KeyInfo(fixture.Keys["a"].Private); info == nil || info.Type != "ed25519" || info.Bits != 256 {
		t.Fatalf("the key info is %+v", info)
	}
	if key.IsWeak() {
		t.Fatal("an ed25519 key is weak")
	}
	if message := models.PrivateKeyValidationError("not a key", true); message == "" {
		t.Fatal("an invalid key passes validation")
	}
	if message := models.PrivateKeyValidationError(fixture.Keys["a"].Private, true); message != "" {
		t.Fatalf("a valid key fails validation: %s", message)
	}

	err = model.Update(ctx, &key, db.Values{"private_key": fixture.Keys["b"].Private})
	if !errors.Is(err, models.ErrDuplicatePrivateKey) {
		t.Fatalf("a duplicate key was not refused: %v", err)
	}
}

// assertSettingsCreating proves the creating hook gives a new settings row the
// token that Sentinel presents.
func assertM03SettingsCreating(t *testing.T, ctx context.Context) {
	t.Helper()

	settings := models.ServerSetting{ServerID: 12}
	if err := model.Create(ctx, &settings); err != nil {
		t.Fatalf("create the server settings: %v", err)
	}
	if !settings.HasValidSentinelToken() {
		t.Fatalf("the generated sentinel token is %v", settings.SentinelToken)
	}
	if settings.SentinelCustomURL == nil || *settings.SentinelCustomURL != "https://coolify.example.com" {
		t.Fatalf("the sentinel URL is %v", settings.SentinelCustomURL)
	}
}

func m03ServerNames(servers []models.Server) []string {
	names := make([]string, 0, len(servers))
	for _, server := range servers {
		names = append(names, server.Name)
	}

	return names
}

func updateM03Rows(t *testing.T, ctx context.Context, fixture m03Fixture) map[string]row {
	t.Helper()

	expected := map[string]row{}
	for table, spec := range fixture.Rows {
		expected[table] = row{ID: spec.ID, Plain: copyMap(spec.Plain)}
	}

	waitingSince := time.Date(2026, time.March, 4, 5, 6, 7, 0, time.UTC)
	scannedAt := time.Date(2026, time.April, 5, 6, 7, 8, 0, time.UTC)
	validUntil := time.Date(2028, time.June, 7, 8, 9, 10, 0, time.UTC)
	scanDate := date.Date{Year: 2026, Month: time.December, Day: 7}

	server, err := model.Find[models.Server](ctx, 12)
	if err != nil {
		t.Fatalf("read the server: %v", err)
	}
	if err := model.Update(ctx, &server, db.Values{
		"name":                   "Renamed Server",
		"description":            "Renamed in Go",
		"ip":                     "198.51.100.7",
		"port":                   "2222",
		"user":                   "deploy user!",
		"proxy":                  db.NewJSON(map[string]any{"type": "CADDY", "redirect_enabled": true, "status": "running"}),
		"unreachable_count":      0,
		"is_validating":          false,
		"sentinel_waiting_since": waitingSince,
		"server_metadata":        db.NewJSON(map[string]any{"os": "debian", "transfer": map[string]any{"status": "none"}}),
		"canvas_position":        db.NewJSON(map[string]any{"x": 11, "y": 22}),
		"proxy_error_page":       "<h1>Down</h1>",
	}); err != nil {
		t.Fatalf("update the server: %v", err)
	}
	setPlain(t, expected, "servers", map[string]any{
		"name":                   "Renamed Server",
		"description":            "Renamed in Go",
		"ip":                     "198.51.100.7",
		"ip_previous":            "2a01:4f8::1",
		"port":                   2222,
		"user":                   "deployuser",
		"proxy":                  map[string]any{"type": "CADDY", "redirect_enabled": true, "status": "running"},
		"unreachable_count":      0,
		"is_validating":          false,
		"sentinel_waiting_since": "2026-03-04T05:06:07.000000Z",
		"server_metadata":        map[string]any{"os": "debian", "transfer": map[string]any{"status": "none"}},
		"canvas_position":        map[string]any{"x": 11, "y": 22},
		"proxy_error_page":       "<h1>Down</h1>",
	})

	settings, err := model.Find[models.ServerSetting](ctx, 41)
	if err != nil {
		t.Fatalf("read the settings: %v", err)
	}
	if err := model.Update(ctx, &settings, db.Values{
		"wildcard_domain":                          "*.renamed.example.com",
		"is_reachable":                             false,
		"server_role":                              models.ServerRoleBuild,
		"traffic_ip_mode":                          models.TrafficIPModeAnonymized,
		"sentinel_token":                           "new-sentinel-secret",
		"geoip_maxmind_license_key":                "new-maxmind-key",
		"logdrain_custom_config":                   "new custom config",
		"image_scan_cpus":                          numeric.MustParse("2.00"),
		"image_candidate_scans_date":               scanDate,
		"patch_check_result":                       db.NewJSON(map[string]any{"total_updates": 3, "security_updates": 1, "reboot_required": true}),
		"patch_checked_at":                         waitingSince,
		"public_ipv4":                              "203.0.113.77",
		"public_ipv6":                              "2A01:04F8::0077",
		"server_disk_usage_notification_threshold": 90,
	}); err != nil {
		t.Fatalf("update the settings: %v", err)
	}
	setPlain(t, expected, "server_settings", map[string]any{
		"wildcard_domain":                          "*.renamed.example.com",
		"is_reachable":                             false,
		"server_role":                              "build",
		"traffic_ip_mode":                          "anonymized",
		"sentinel_token":                           "new-sentinel-secret",
		"geoip_maxmind_license_key":                "new-maxmind-key",
		"logdrain_custom_config":                   "new custom config",
		"image_scan_cpus":                          2.0,
		"image_candidate_scans_date":               "2026-12-07T00:00:00.000000Z",
		"patch_check_result":                       map[string]any{"total_updates": 3, "security_updates": 1, "reboot_required": true},
		"patch_checked_at":                         "2026-03-04T05:06:07.000000Z",
		"public_ipv4":                              "203.0.113.77",
		"public_ipv6":                              "2a01:4f8::77",
		"server_disk_usage_notification_threshold": 90,
	})

	key, err := model.Find[models.PrivateKey](ctx, 4)
	if err != nil {
		t.Fatalf("read the private key: %v", err)
	}
	if err := model.Update(ctx, &key, db.Values{
		"name":        "Renamed key",
		"private_key": fixture.Keys["c"].Private,
	}); err != nil {
		t.Fatalf("update the private key: %v", err)
	}
	setPlain(t, expected, "private_keys", map[string]any{
		"name":        "Renamed key",
		"private_key": models.FormatPrivateKey(fixture.Keys["c"].Private),
		"fingerprint": fixture.Keys["c"].Fingerprint,
	})

	standalone, err := model.Find[models.StandaloneDocker](ctx, 21)
	if err != nil {
		t.Fatalf("read the standalone destination: %v", err)
	}
	if err := model.Update(ctx, &standalone, db.Values{"name": "coolify-renamed", "network": "coolify-net"}); err != nil {
		t.Fatalf("update the standalone destination: %v", err)
	}
	setPlain(t, expected, "standalone_dockers", map[string]any{"name": "coolify-renamed", "network": "coolify-net"})

	swarm, err := model.Find[models.SwarmDocker](ctx, 31)
	if err != nil {
		t.Fatalf("read the swarm destination: %v", err)
	}
	if err := model.Update(ctx, &swarm, db.Values{"network": "coolify-overlay-2"}); err != nil {
		t.Fatalf("update the swarm destination: %v", err)
	}
	setPlain(t, expected, "swarm_dockers", map[string]any{"network": "coolify-overlay-2"})

	scan, err := model.Find[models.ServerHostScan](ctx, 61)
	if err != nil {
		t.Fatalf("read the host scan: %v", err)
	}
	if err := model.Update(ctx, &scan, db.Values{
		"error_code":         nil,
		"summary":            db.NewJSON(map[string]any{"critical": 0, "high": 0, "medium": 0, "low": 0, "unknown": 0, "fixable": 0, "exploited": 0, "likely": 0, "total": 0}),
		"findings":           nil,
		"findings_truncated": false,
		"scanned_at":         scannedAt,
	}); err != nil {
		t.Fatalf("update the host scan: %v", err)
	}
	setPlain(t, expected, "server_host_scans", map[string]any{
		"error_code":         nil,
		"summary":            map[string]any{"critical": 0, "high": 0, "medium": 0, "low": 0, "unknown": 0, "fixable": 0, "exploited": 0, "likely": 0, "total": 0},
		"findings":           nil,
		"findings_truncated": false,
		"scanned_at":         "2026-04-05T06:07:08.000000Z",
	})

	certificate, err := model.Find[models.SslCertificate](ctx, 51)
	if err != nil {
		t.Fatalf("read the certificate: %v", err)
	}
	if err := model.Update(ctx, &certificate, db.Values{
		"ssl_certificate":           "-----BEGIN CERTIFICATE-----\nMIIBnew\n-----END CERTIFICATE-----",
		"ssl_private_key":           "-----BEGIN PRIVATE KEY-----\nMIIBnewkey\n-----END PRIVATE KEY-----",
		"configuration_dir":         nil,
		"subject_alternative_names": db.NewJSON([]string{"api.example.com"}),
		"valid_until":               validUntil,
		"is_ca_certificate":         true,
	}); err != nil {
		t.Fatalf("update the certificate: %v", err)
	}
	setPlain(t, expected, "ssl_certificates", map[string]any{
		"ssl_certificate":           "-----BEGIN CERTIFICATE-----\nMIIBnew\n-----END CERTIFICATE-----",
		"ssl_private_key":           "-----BEGIN PRIVATE KEY-----\nMIIBnewkey\n-----END PRIVATE KEY-----",
		"configuration_dir":         nil,
		"subject_alternative_names": []string{"api.example.com"},
		"valid_until":               "2028-06-07T08:09:10.000000Z",
		"is_ca_certificate":         true,
	})

	team, err := model.Find[models.Team](ctx, 9)
	if err != nil {
		t.Fatalf("read the team: %v", err)
	}
	if err := model.Update(ctx, &team, db.Values{"name": "Renamed Team"}); err != nil {
		t.Fatalf("update the team: %v", err)
	}
	setPlain(t, expected, "teams", map[string]any{"name": "Renamed Team"})

	return expected
}

func verifyM03RowsWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string]row) {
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

	command := exec.Command(php, "testdata/m03/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}
