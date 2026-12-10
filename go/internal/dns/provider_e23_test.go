package dns_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/dns"
	"app/models"
	"app/tests/dbname"
)

// TestE23ReplaysThePHPCloudflareExchanges is the gate for E-23. The PHP
// CloudflareDnsProvider recorded the requests it sends and the rows it leaves
// for each case (testdata/e23/record.php); the Go port must send the same
// requests and leave the same rows.
func TestE23ReplaysThePHPCloudflareExchanges(t *testing.T) {
	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the DNS gate")
	}

	fixture := e23LoadFixture(t)
	dsn := e23PrepareDatabase(t, baseURL)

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

	for _, testCase := range fixture.Cases {
		t.Run(testCase.Name, func(t *testing.T) {
			e23Reset(t, ctx)
			e23InsertSetup(t, ctx, testCase.Setup)

			replay := &e23Replay{t: t, exchanges: testCase.Exchanges}
			provider := dns.NewProvider()
			provider.HTTP = &http.Client{Transport: replay}
			provider.InstanceID = func(context.Context) string { return "" }
			provider.Now = func() time.Time { return time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC) }

			got := e23Call(t, ctx, provider, testCase.Name)
			replay.assertDone()

			e23AssertEqual(t, "result of "+testCase.Name, testCase.Result, got)
			e23AssertEqual(t, "database rows of "+testCase.Name, testCase.Outcome, e23ReadOutcome(t, ctx))
		})
	}
}

type e23Fixture struct {
	AppKey string           `json:"app_key"`
	Cases  []e23FixtureCase `json:"cases"`
}

type e23FixtureCase struct {
	Name      string                      `json:"name"`
	Setup     map[string][]map[string]any `json:"setup"`
	Exchanges []e23Exchange               `json:"exchanges"`
	Result    map[string]any              `json:"result"`
	Outcome   e23Outcome                  `json:"outcome"`
}

type e23Exchange struct {
	Method       string            `json:"method"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers"`
	Body         string            `json:"body"`
	Status       int               `json:"status"`
	ResponseBody string            `json:"response_body"`
}

type e23Outcome struct {
	Zones       []map[string]any `json:"zones"`
	Records     []map[string]any `json:"records"`
	References  []map[string]any `json:"references"`
	AuditEvents []map[string]any `json:"audit_events"`
}

func e23LoadFixture(t *testing.T) e23Fixture {
	t.Helper()

	payload, err := os.ReadFile("testdata/e23/cloudflare.json")
	if err != nil {
		t.Fatalf("read the recorded fixtures: %v", err)
	}

	var fixture e23Fixture
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode the recorded fixtures: %v", err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("the recorded fixtures have no cases")
	}

	return fixture
}

// e23PrepareDatabase creates the task's own database with the tables the DNS
// rows need, from the PHP schema dump.
func e23PrepareDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_e23")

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
	ctx := target.Context(context.Background())

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	for index := len(e23Tables) - 1; index >= 0; index-- {
		table := e23Tables[index]
		if _, err := db.Exec(ctx, "drop table if exists public."+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		if _, err := db.Exec(ctx, "drop sequence if exists public."+table+"_id_seq"); err != nil {
			t.Fatalf("drop the %s sequence: %v", table, err)
		}
	}
	for _, table := range e23Tables {
		ddl, err := e23TableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		for _, statement := range []string{
			ddl,
			"create sequence public." + table + "_id_seq",
			"alter table public." + table + " alter column id set default nextval('public." + table + "_id_seq'::regclass)",
			"alter table public." + table + " add constraint " + table + "_pkey primary key (id)",
		} {
			if _, err := db.Exec(ctx, statement); err != nil {
				t.Fatalf("%s: %v", statement, err)
			}
		}
	}

	return targetURL.String()
}

// e23Tables are the tables a DNS case writes, in insertion order.
var e23Tables = []string{
	"teams",
	"private_keys",
	"instance_settings",
	"projects",
	"environments",
	"servers",
	"server_settings",
	"integration_tokens",
	"dns_provider_zones",
	"applications",
	"application_settings",
	"application_previews",
	"services",
	"service_applications",
	"managed_dns_records",
	"managed_dns_record_references",
	"audit_events",
}

func e23TableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}
	rest := dump[start:]
	for offset := 0; ; {
		index := strings.Index(rest[offset:], "\n)")
		if index < 0 {
			return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
		}
		position := offset + index
		suffix := rest[position+2:]
		if strings.HasPrefix(suffix, ";") || strings.HasPrefix(suffix, "\nWITH") {
			return rest[:position+2], nil
		}
		offset = position + 2
	}
}

func e23Reset(t *testing.T, ctx context.Context) {
	t.Helper()

	if _, err := db.Exec(ctx, "TRUNCATE TABLE "+strings.Join(e23Tables, ", ")+" CASCADE"); err != nil {
		t.Fatalf("truncate the DNS tables: %v", err)
	}
}

func e23InsertSetup(t *testing.T, ctx context.Context, setup map[string][]map[string]any) {
	t.Helper()

	encrypter, err := crypt.From(ctx)
	if err != nil {
		t.Fatalf("read the app encrypter: %v", err)
	}

	inserted := map[string]bool{}
	for _, table := range e23Tables {
		rows, ok := setup[table]
		if !ok {
			continue
		}
		inserted[table] = true
		for _, row := range rows {
			values := db.Values{}
			for column, value := range row {
				switch {
				case table == "integration_tokens" && column == "token":
					text, _ := value.(string)
					values[column] = encrypter.EncryptString(text)
				case table == "integration_tokens" && (column == "capabilities" || column == "metadata"):
					encoded, err := json.Marshal(value)
					if err != nil {
						t.Fatalf("encode %s.%s: %v", table, column, err)
					}
					values[column] = string(encoded)
				default:
					values[column] = e23SQLValue(value)
				}
			}
			if err := db.Table(table).Insert(ctx, values); err != nil {
				t.Fatalf("insert %s: %v", table, err)
			}
		}
	}
	for table := range setup {
		if !inserted[table] {
			t.Fatalf("the fixture sets up %s, which this test does not insert", table)
		}
	}

	// The setup rows carry fixed ids; move each sequence past them so a
	// provider-created row does not collide with a setup row.
	for _, table := range e23Tables {
		if _, err := db.Exec(ctx, "SELECT setval('"+table+"_id_seq', GREATEST(COALESCE((SELECT MAX(id) FROM "+table+"), 1), 1))"); err != nil {
			t.Fatalf("advance the %s sequence: %v", table, err)
		}
	}
}

func e23SQLValue(value any) any {
	switch value := value.(type) {
	case json.Number:
		if integer, err := value.Int64(); err == nil {
			return integer
		}
		floating, _ := value.Float64()

		return floating
	}

	return value
}

type e23Replay struct {
	t         *testing.T
	exchanges []e23Exchange
	index     int
}

func (r *e23Replay) RoundTrip(request *http.Request) (*http.Response, error) {
	r.t.Helper()

	if r.index >= len(r.exchanges) {
		r.t.Fatalf("request %d is not recorded: %s %s", r.index+1, request.Method, request.URL)
	}
	exchange := r.exchanges[r.index]
	r.index++

	if request.Method != exchange.Method {
		r.t.Fatalf("request %d method = %s, PHP sent %s", r.index, request.Method, exchange.Method)
	}
	if request.URL.String() != exchange.URL {
		r.t.Fatalf("request %d url = %s, PHP sent %s", r.index, request.URL, exchange.URL)
	}
	for header, expected := range exchange.Headers {
		if got := request.Header.Get(header); got != expected {
			r.t.Fatalf("request %d %s = %q, PHP sent %q", r.index, header, got, expected)
		}
	}

	body := ""
	if request.Body != nil {
		payload, err := io.ReadAll(request.Body)
		if err != nil {
			r.t.Fatalf("read request %d body: %v", r.index, err)
		}
		body = string(payload)
	}
	if exchange.Body != "" {
		e23AssertJSON(r.t, fmt.Sprintf("request %d body", r.index), exchange.Body, body)
	}

	return &http.Response{
		StatusCode: exchange.Status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(exchange.ResponseBody)),
		Request:    request,
	}, nil
}

func (r *e23Replay) assertDone() {
	r.t.Helper()

	if r.index != len(r.exchanges) {
		r.t.Fatalf("the port sent %d requests, PHP sent %d", r.index, len(r.exchanges))
	}
}

func e23Call(t *testing.T, ctx context.Context, provider *dns.Provider, name string) any {
	t.Helper()

	zone, err := model.Query[models.DnsProviderZone]().With("integration_token").Find(ctx, 1)
	if err != nil {
		t.Fatalf("load the DNS zone: %v", err)
	}
	token, err := model.Find[models.IntegrationToken](ctx, 1)
	if err != nil {
		t.Fatalf("load the integration token: %v", err)
	}
	application, err := model.Query[models.Application]().Find(ctx, 1)
	if err != nil {
		t.Fatalf("load the application: %v", err)
	}
	resource := &dns.ResourceRef{Type: dns.ApplicationType, ID: application.ID, UUID: &application.UUID, Name: &application.Name}

	switch name {
	case "syncZones":
		count, err := provider.SyncZones(ctx, &token)

		return e23Result(count, err)
	case "findZones":
		zones, err := provider.FindZones(ctx, 1, "App.Apps.Example.com.")

		return e23Result(e23ZoneNames(zones), err)
	case "findRecords":
		records, err := provider.FindRecords(ctx, &zone, "APP.example.com.", nil, 30)

		return e23Result(records, err)
	case "createNewRecord", "createAdoptsMatchingRecord", "createConflict", "createSeveralRecords", "missingPermission":
		record, err := provider.CreateRecord(ctx, &zone, "app.example.com", e23Content(name), resource, nil, nil, false)

		return e23RecordResult(record, err)
	case "replaceRecord":
		record, err := provider.ReplaceRecord(ctx, &zone, "rec-1", "app.example.com", "203.0.113.10", resource, e23StringPtr("198.51.100.7"), nil, false, false)

		return e23RecordResult(record, err)
	case "replaceStaleConflict":
		record, err := provider.ReplaceRecord(ctx, &zone, "rec-1", "app.example.com", "203.0.113.10", resource, e23StringPtr("198.51.100.99"), nil, false, false)

		return e23RecordResult(record, err)
	case "deleteOwnedRecord", "deleteChangedExternally", "deleteAlreadyGone", "deleteNotOwned":
		record, err := model.Find[models.ManagedDnsRecord](ctx, 1)
		if err != nil {
			t.Fatalf("load the managed record: %v", err)
		}
		result, err := provider.DeleteRecord(ctx, &record, resource)

		return e23Result(string(result), err)
	case "adoptRecord":
		record, err := model.Find[models.ManagedDnsRecord](ctx, 1)
		if err != nil {
			t.Fatalf("load the managed record: %v", err)
		}

		return e23Result(provider.AdoptRecord(ctx, &record, "managed-by: coolify instance-2/e23record000000000000001"), nil)
	case "reclaimRecord":
		record, err := model.Find[models.ManagedDnsRecord](ctx, 1)
		if err != nil {
			t.Fatalf("load the managed record: %v", err)
		}

		return e23Result(provider.ReclaimRecord(ctx, &record), nil)
	case "sendsHostnameElsewhere", "sendsHostnameToWildcard", "sendsHostnameIgnored":
		server, err := model.Query[models.Server]().With("settings").Find(ctx, 1)
		if err != nil {
			t.Fatalf("load the server: %v", err)
		}

		return e23Result(provider.SendsHostnameToAnotherServer(ctx, &server, "app.example.com", e23StringPtr("203.0.113.10"), 5), nil)
	}

	t.Fatalf("no Go call for case %s", name)

	return nil
}

func e23Content(name string) string {
	if name == "createConflict" {
		return "198.51.100.7"
	}

	return "203.0.113.10"
}

func e23RecordResult(record *models.ManagedDnsRecord, err error) map[string]any {
	if err == nil {
		return map[string]any{"ok": map[string]any{
			"provider_record_id": record.ProviderRecordID,
			"type":               record.Type,
			"name":               record.Name,
			"content":            record.Content,
			"owned":              record.Owned,
		}}
	}
	if err != nil {
		var conflict *dns.ConflictError
		if ok := e23AsConflict(err, &conflict); ok {
			return map[string]any{
				"error":     "conflict",
				"message":   conflict.Error(),
				"record_id": conflict.ProviderRecordID,
				"current":   conflict.CurrentValue,
				"proposed":  conflict.ProposedValue,
			}
		}

		return map[string]any{"error": fmt.Sprintf("%T", err), "message": err.Error()}
	}

	return map[string]any{}
}

func e23AsConflict(err error, target **dns.ConflictError) bool {
	conflict, ok := err.(*dns.ConflictError)
	if ok {
		*target = conflict
	}

	return ok
}

func e23Result(value any, err error) any {
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("%T", err), "message": err.Error()}
	}

	return map[string]any{"ok": value}
}

func e23ZoneNames(zones []models.DnsProviderZone) []map[string]any {
	names := make([]map[string]any, 0, len(zones))
	for _, zone := range zones {
		names = append(names, map[string]any{"name": zone.Name, "provider_zone_id": zone.ProviderZoneID})
	}

	return names
}

func e23ReadOutcome(t *testing.T, ctx context.Context) e23Outcome {
	t.Helper()

	type zoneRow struct {
		ProviderZoneID string  `db:"provider_zone_id"`
		Name           string  `db:"name"`
		AccountID      *string `db:"account_id"`
		AccountName    *string `db:"account_name"`
	}
	zones, err := db.Table("dns_provider_zones").OrderBy("provider_zone_id").Get[zoneRow](ctx)
	if err != nil {
		t.Fatalf("read the DNS zones: %v", err)
	}
	outcome := e23Outcome{Zones: make([]map[string]any, 0, len(zones))}
	for _, zone := range zones {
		outcome.Zones = append(outcome.Zones, map[string]any{
			"provider_zone_id": zone.ProviderZoneID,
			"name":             zone.Name,
			"account_id":       zone.AccountID,
			"account_name":     zone.AccountName,
		})
	}

	type recordRow struct {
		TeamID             int64  `db:"team_id"`
		IntegrationTokenID int64  `db:"integration_token_id"`
		DNSProviderZoneID  int64  `db:"dns_provider_zone_id"`
		ProviderRecordID   string `db:"provider_record_id"`
		Type               string `db:"type"`
		Name               string `db:"name"`
		Content            string `db:"content"`
		Owned              bool   `db:"owned"`
	}
	records, err := db.Table("managed_dns_records").OrderBy("provider_record_id").Get[recordRow](ctx)
	if err != nil {
		t.Fatalf("read the managed records: %v", err)
	}
	outcome.Records = make([]map[string]any, 0, len(records))
	for _, record := range records {
		outcome.Records = append(outcome.Records, map[string]any{
			"team_id":              record.TeamID,
			"integration_token_id": record.IntegrationTokenID,
			"dns_provider_zone_id": record.DNSProviderZoneID,
			"provider_record_id":   record.ProviderRecordID,
			"type":                 record.Type,
			"name":                 record.Name,
			"content":              record.Content,
			"owned":                record.Owned,
		})
	}

	type referenceRow struct {
		ProviderRecordID string `db:"provider_record_id"`
		ResourceType     string `db:"resource_type"`
		ResourceID       int64  `db:"resource_id"`
	}
	references, err := db.Table("managed_dns_record_references").
		Join("managed_dns_records", "managed_dns_records.id", "=", "managed_dns_record_references.managed_dns_record_id").
		OrderBy("managed_dns_record_references.id").
		Get[referenceRow](ctx)
	if err != nil {
		t.Fatalf("read the DNS references: %v", err)
	}
	outcome.References = make([]map[string]any, 0, len(references))
	for _, reference := range references {
		outcome.References = append(outcome.References, map[string]any{
			"provider_record_id": reference.ProviderRecordID,
			"resource_type":      reference.ResourceType,
			"resource_id":        reference.ResourceID,
		})
	}

	type eventRow struct {
		Event string `db:"event"`
		Level string `db:"level"`
	}
	events, err := db.Table("audit_events").OrderBy("id").Get[eventRow](ctx)
	if err != nil {
		t.Fatalf("read the audit events: %v", err)
	}
	outcome.AuditEvents = make([]map[string]any, 0, len(events))
	for _, event := range events {
		outcome.AuditEvents = append(outcome.AuditEvents, map[string]any{"event": event.Event, "level": event.Level})
	}

	return outcome
}

var e23OwnershipComment = regexp.MustCompile(`managed-by: coolify [^/]+/[0-9a-z]{24}`)

func e23AssertEqual(t *testing.T, label string, expected, got any) {
	t.Helper()

	expectedJSON := e23Normalize(t, expected)
	gotJSON := e23Normalize(t, got)

	if !reflect.DeepEqual(expectedJSON, gotJSON) {
		t.Fatalf("%s:\n PHP: %s\n Go:  %s", label, e23Pretty(expectedJSON), e23Pretty(gotJSON))
	}
}

func e23AssertJSON(t *testing.T, label, expected, got string) {
	t.Helper()

	var expectedValue any
	var gotValue any
	if err := json.Unmarshal([]byte(expected), &expectedValue); err != nil {
		t.Fatalf("%s: PHP body is not JSON: %v (%s)", label, err, expected)
	}
	if err := json.Unmarshal([]byte(got), &gotValue); err != nil {
		t.Fatalf("%s: Go body is not JSON: %v (%s)", label, err, got)
	}
	if !reflect.DeepEqual(e23NormalizeValue(expectedValue), e23NormalizeValue(gotValue)) {
		t.Fatalf("%s:\n PHP: %s\n Go:  %s", label, e23Pretty(expectedValue), e23Pretty(gotValue))
	}
}

// e23Normalize turns a value into the JSON shape the comparison uses, with
// timestamps of generated record ids collapsed: a created record gets a fresh
// uuid on every run, so its ownership comment cannot match byte for byte.
func e23Normalize(t *testing.T, value any) any {
	t.Helper()

	payload, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode the compared value: %v", err)
	}

	var decoded any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("decode the compared value: %v", err)
	}

	return e23NormalizeValue(decoded)
}

func e23NormalizeValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		normalized := make(map[string]any, len(value))
		for key, item := range value {
			if key == "error" && value["error"] != "conflict" && value["error"] != nil {
				continue
			}
			normalized[key] = e23NormalizeValue(item)
		}

		return normalized
	case []any:
		normalized := make([]any, 0, len(value))
		for _, item := range value {
			normalized = append(normalized, e23NormalizeValue(item))
		}

		return normalized
	case string:
		if e23OwnershipComment.MatchString(value) {
			return e23OwnershipComment.ReplaceAllString(value, "managed-by: coolify <instance>/<id>")
		}

		return value
	}

	return value
}

func e23Pretty(value any) string {
	payload, _ := json.MarshalIndent(value, "", "  ")

	return string(payload)
}

func e23StringPtr(value string) *string {
	return &value
}
