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

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/models"
	"app/tests/dbname"
)

// TestM04ModelsRoundTripWithPHP is the gate for M-04. It inserts the rows the
// PHP models write for cloud provider tokens, cloud-init scripts, DNS zones,
// managed DNS records and their references, reads them through the Go models,
// compares every cast value, updates them, and asks the PHP models to read the
// rows Go wrote back.
func TestM04ModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := m04GenerateRows(t, php, autoload)
	dsn := m04PrepareDatabase(t, baseURL)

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

	m04InsertRows(t, ctx, fixture)
	m04AssertValues(t, ctx, fixture)
	m04AssertRelationships(t, ctx)
	m04AssertScopes(t, ctx)
	expected := m04UpdateRows(t, ctx, fixture)

	m04VerifyWithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

// m04Tables lists the tables the gate creates. No foreign keys are restored
// from the dump, so the order only matters for the fixtures.
var m04Tables = []string{
	"teams",
	"integration_tokens",
	"cloud_provider_tokens",
	"cloud_init_scripts",
	"servers",
	"dns_provider_zones",
	"managed_dns_records",
	"managed_dns_record_references",
}

// m04VerifiedTables are the tables whose PHP models read the rows Go wrote.
var m04VerifiedTables = []string{
	"cloud_provider_tokens",
	"cloud_init_scripts",
	"dns_provider_zones",
	"managed_dns_records",
	"managed_dns_record_references",
}

type m04Fixture struct {
	AppKey string           `json:"app_key"`
	Rows   map[string]row   `json:"rows"`
	Extra  map[string][]row `json:"extra"`
}

func m04GenerateRows(t *testing.T, php, autoload string) m04Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m04/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m04Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func m04PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m04")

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
	for i := len(m04Tables) - 1; i >= 0; i-- {
		table := m04Tables[i]
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := m04CreateTableSQL(string(dump), table)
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

// m04CreateTableSQL reads the CREATE TABLE of one table from the PHP dump. The
// servers table ends in a WITH clause, which the plain M-01 helper does not
// expect.
func m04CreateTableSQL(dump, table string) (string, error) {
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

func m04InsertRows(t *testing.T, ctx context.Context, fixture m04Fixture) {
	t.Helper()

	for _, table := range m04Tables {
		if spec, ok := fixture.Rows[table]; ok {
			m04InsertRow(t, ctx, table, spec)
		}
		for _, extra := range fixture.Extra[table] {
			m04InsertRow(t, ctx, table, extra)
		}
	}
}

func m04InsertRow(t *testing.T, ctx context.Context, table string, spec row) {
	t.Helper()

	values := db.Values{}
	for column, value := range spec.Raw {
		values[column] = sqlValue(value)
	}
	if err := db.Table(table).Insert(ctx, values); err != nil {
		t.Fatalf("insert %s %d: %v", table, spec.ID, err)
	}
}

func m04AssertValues(t *testing.T, ctx context.Context, fixture m04Fixture) {
	t.Helper()

	token, err := model.Find[models.CloudProviderToken](ctx, fixture.Rows["cloud_provider_tokens"].ID)
	if err != nil {
		t.Fatalf("read the cloud provider token: %v", err)
	}
	assertM03Plain(t, "cloud_provider_tokens", fixture.Rows["cloud_provider_tokens"].Plain, &token)
	if token.Token.Value != "hetzner-secret" {
		t.Fatalf("the token decrypts to %q", token.Token.Value)
	}

	script, err := model.Find[models.CloudInitScript](ctx, fixture.Rows["cloud_init_scripts"].ID)
	if err != nil {
		t.Fatalf("read the cloud-init script: %v", err)
	}
	assertM03Plain(t, "cloud_init_scripts", fixture.Rows["cloud_init_scripts"].Plain, &script)
	if !strings.Contains(script.Script.Value, "docker.io") {
		t.Fatalf("the script decrypts to %q", script.Script.Value)
	}

	zone, err := model.Find[models.DnsProviderZone](ctx, fixture.Rows["dns_provider_zones"].ID)
	if err != nil {
		t.Fatalf("read the DNS zone: %v", err)
	}
	assertM03Plain(t, "dns_provider_zones", fixture.Rows["dns_provider_zones"].Plain, &zone)

	record, err := model.Find[models.ManagedDnsRecord](ctx, fixture.Rows["managed_dns_records"].ID)
	if err != nil {
		t.Fatalf("read the managed DNS record: %v", err)
	}
	assertM03Plain(t, "managed_dns_records", fixture.Rows["managed_dns_records"].Plain, &record)
	if !record.Owned {
		t.Fatal("the owned record is not owned")
	}

	reference, err := model.Find[models.ManagedDnsRecordReference](ctx, fixture.Rows["managed_dns_record_references"].ID)
	if err != nil {
		t.Fatalf("read the DNS record reference: %v", err)
	}
	assertM03Plain(t, "managed_dns_record_references", fixture.Rows["managed_dns_record_references"].Plain, &reference)
}

func m04AssertRelationships(t *testing.T, ctx context.Context) {
	t.Helper()

	token, err := model.Query[models.CloudProviderToken]().With("team", "servers").Find(ctx, 31)
	if err != nil {
		t.Fatalf("load the cloud provider token with its relations: %v", err)
	}
	if token.Team == nil || token.Team.Name != "Analytical Engines Team" {
		t.Fatalf("the token's team is %+v", token.Team)
	}
	// Go has no soft-delete filter, so the servers include the deleted one, as
	// PHP's serverCount() with withTrashed() does.
	if len(token.Servers) != 2 {
		t.Fatalf("the token is used by %d servers, want 2", len(token.Servers))
	}
	count, err := token.ServerCount(ctx)
	if err != nil || count != 2 {
		t.Fatalf("the token's server count is %d, %v", count, err)
	}
	if has, err := token.HasServers(ctx); err != nil || !has {
		t.Fatalf("a token in use reports servers=%v, %v", has, err)
	}

	unused, err := model.Find[models.CloudProviderToken](ctx, 32)
	if err != nil {
		t.Fatalf("read the unused token: %v", err)
	}
	if count, err := unused.ServerCount(ctx); err != nil || count != 0 {
		t.Fatalf("the unused token's server count is %d, %v", count, err)
	}
	if has, err := unused.HasServers(ctx); err != nil || has {
		t.Fatalf("an unused token reports servers=%v, %v", has, err)
	}

	script, err := model.Query[models.CloudInitScript]().With("team").Find(ctx, 41)
	if err != nil {
		t.Fatalf("load the cloud-init script with its team: %v", err)
	}
	if script.Team == nil || script.Team.ID != 9 {
		t.Fatalf("the script's team is %+v", script.Team)
	}

	zone, err := model.Query[models.DnsProviderZone]().With("integration_token", "managed_records").Find(ctx, 51)
	if err != nil {
		t.Fatalf("load the DNS zone with its relations: %v", err)
	}
	if zone.IntegrationToken == nil || zone.IntegrationToken.Provider != "cloudflare" {
		t.Fatalf("the zone's token is %+v", zone.IntegrationToken)
	}
	if len(zone.ManagedRecords) != 2 {
		t.Fatalf("the zone has %d managed records, want 2", len(zone.ManagedRecords))
	}

	record, err := model.Query[models.ManagedDnsRecord]().
		With("zone", "integration_token", "references").
		Find(ctx, 61)
	if err != nil {
		t.Fatalf("load the managed DNS record with its relations: %v", err)
	}
	if record.Zone == nil || record.Zone.Name != "example.com" {
		t.Fatalf("the record's zone is %+v", record.Zone)
	}
	if record.IntegrationToken == nil || record.IntegrationToken.ID != 21 {
		t.Fatalf("the record's token is %+v", record.IntegrationToken)
	}
	if len(record.References) != 2 {
		t.Fatalf("the record has %d references, want 2", len(record.References))
	}
	if comment := record.OwnershipComment("instance-01"); comment != "managed-by: coolify instance-01/dnsrecordpublicid0061" {
		t.Fatalf("the ownership comment is %q", comment)
	}
	if comment := record.OwnershipComment(""); comment != "managed-by: coolify default/dnsrecordpublicid0061" {
		t.Fatalf("the default ownership comment is %q", comment)
	}

	reference, err := model.Query[models.ManagedDnsRecordReference]().With("record").Find(ctx, 71)
	if err != nil {
		t.Fatalf("load the reference with its record: %v", err)
	}
	if reference.Record == nil || reference.Record.UUID != "dnsrecordpublicid0061" {
		t.Fatalf("the reference's record is %+v", reference.Record)
	}

	existing, err := record.AddReference(ctx, `App\Models\Application`, 5)
	if err != nil {
		t.Fatalf("add an existing reference: %v", err)
	}
	if existing.ID != 71 {
		t.Fatalf("the existing reference was created again as %d", existing.ID)
	}
	created, err := record.AddReference(ctx, `App\Models\ApplicationPreview`, 9)
	if err != nil {
		t.Fatalf("add a new reference: %v", err)
	}
	if created.ID == 0 || created.ID == 71 {
		t.Fatalf("the new reference is %d", created.ID)
	}
	again, err := record.AddReference(ctx, `App\Models\ApplicationPreview`, 9)
	if err != nil || again.ID != created.ID {
		t.Fatalf("adding the same reference twice gives %d, %v", again.ID, err)
	}

	references, err := model.Query[models.ManagedDnsRecordReference]().
		WhereEq("managed_dns_record_id", 61).
		Count(ctx)
	if err != nil || references != 3 {
		t.Fatalf("the record has %d references, %v, want 3", references, err)
	}
}

func m04AssertScopes(t *testing.T, ctx context.Context) {
	t.Helper()

	tokens, err := model.Query[models.CloudProviderToken]().Scope(models.CloudProviderTokensOwnedByTeam(9)).Get(ctx)
	if err != nil {
		t.Fatalf("load the team tokens: %v", err)
	}
	if len(tokens) != 2 {
		t.Fatalf("the team has %d cloud provider tokens, want 2", len(tokens))
	}

	hetzner, err := model.Query[models.CloudProviderToken]().
		Scope(models.CloudProviderTokensForProvider("hetzner")).
		Get(ctx)
	if err != nil {
		t.Fatalf("load the Hetzner tokens: %v", err)
	}
	if len(hetzner) != 1 || hetzner[0].ID != 31 {
		t.Fatalf("the Hetzner tokens are %+v", hetzner)
	}

	scripts, err := model.Query[models.CloudInitScript]().Scope(models.CloudInitScriptsOwnedByTeam(9)).Get(ctx)
	if err != nil {
		t.Fatalf("load the team scripts: %v", err)
	}
	if len(scripts) != 2 {
		t.Fatalf("the team has %d cloud-init scripts, want 2", len(scripts))
	}
	other, err := model.Query[models.CloudInitScript]().Scope(models.CloudInitScriptsOwnedByTeam(12)).Count(ctx)
	if err != nil || other != 0 {
		t.Fatalf("another team has %d scripts, %v, want 0", other, err)
	}
}

func m04UpdateRows(t *testing.T, ctx context.Context, fixture m04Fixture) map[string]row {
	t.Helper()

	expected := map[string]row{}
	for _, table := range m04VerifiedTables {
		spec := fixture.Rows[table]
		expected[table] = row{ID: spec.ID, Plain: copyMap(spec.Plain)}
	}

	token, err := model.Find[models.CloudProviderToken](ctx, 31)
	if err != nil {
		t.Fatalf("read the managed token: %v", err)
	}
	if err := model.Update(ctx, &token, db.Values{
		"provider":    "vultr",
		"token":       "vultr-secret",
		"name":        "Renamed token",
		"description": "Added in Go",
	}); err != nil {
		t.Fatalf("update the cloud provider token: %v", err)
	}
	setPlain(t, expected, "cloud_provider_tokens", map[string]any{
		"provider":    "vultr",
		"token":       "vultr-secret",
		"name":        "Renamed token",
		"description": "Added in Go",
	})

	script, err := model.Find[models.CloudInitScript](ctx, 41)
	if err != nil {
		t.Fatalf("read the docker script: %v", err)
	}
	if err := model.Update(ctx, &script, db.Values{
		"name":   "Renamed script",
		"script": "#!/bin/bash\necho hello\n",
	}); err != nil {
		t.Fatalf("update the cloud-init script: %v", err)
	}
	setPlain(t, expected, "cloud_init_scripts", map[string]any{
		"name":   "Renamed script",
		"script": "#!/bin/bash\necho hello\n",
	})

	zone, err := model.Find[models.DnsProviderZone](ctx, 51)
	if err != nil {
		t.Fatalf("read the primary zone: %v", err)
	}
	if err := model.Update(ctx, &zone, db.Values{
		"name":         "renamed.example.org",
		"account_id":   "acct-2",
		"account_name": "Second account",
	}); err != nil {
		t.Fatalf("update the DNS zone: %v", err)
	}
	setPlain(t, expected, "dns_provider_zones", map[string]any{
		"name":         "renamed.example.org",
		"account_id":   "acct-2",
		"account_name": "Second account",
	})

	record, err := model.Find[models.ManagedDnsRecord](ctx, 61)
	if err != nil {
		t.Fatalf("read the application record: %v", err)
	}
	if err := model.Update(ctx, &record, db.Values{
		"name":    "cdn.example.com",
		"content": "cdn.example.com",
		"owned":   true,
	}); err != nil {
		t.Fatalf("update the managed DNS record: %v", err)
	}
	record, err = model.Find[models.ManagedDnsRecord](ctx, 61)
	if err != nil {
		t.Fatalf("read the updated record: %v", err)
	}
	if !record.Owned || record.Name != "cdn.example.com" {
		t.Fatalf("the updated record is %+v", record)
	}
	setPlain(t, expected, "managed_dns_records", map[string]any{
		"name":    "cdn.example.com",
		"content": "cdn.example.com",
		"owned":   true,
	})

	reference, err := model.Find[models.ManagedDnsRecordReference](ctx, 71)
	if err != nil {
		t.Fatalf("read the application reference: %v", err)
	}
	if err := model.Update(ctx, &reference, db.Values{"resource_id": 9}); err != nil {
		t.Fatalf("update the DNS record reference: %v", err)
	}
	setPlain(t, expected, "managed_dns_record_references", map[string]any{"resource_id": 9})

	return expected
}

func m04VerifyWithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string]row) {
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

	command := exec.Command(php, "testdata/m04/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}
