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

// TestImageScanModelsRoundTripWithPHP is the gate for M-14. It inserts the rows
// the PHP models write for image scans, their SBOMs, ignores, policies, and
// notification states, reads them through the Go models, compares every cast
// and accessor, exercises the relationships and scopes, updates the rows,
// creates new rows through Go, and asks the PHP models to read all of it back.
func TestImageScanModelsRoundTripWithPHP(t *testing.T) {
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

	fixture := generateM14Rows(t, php, autoload)
	dsn := prepareM14Database(t, baseURL)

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

	insertM14Rows(t, ctx, fixture)
	assertM14Values(t, ctx, fixture)
	assertM14Accessors(t, ctx)
	assertM14Relationships(t, ctx)
	assertM14Scopes(t, ctx)

	expected := updateM14Rows(t, ctx, fixture)
	createM14Rows(t, ctx, expected)

	verifyM14WithPHP(t, php, autoload, dsn, fixture.AppKey, expected)
}

type m14Fixture struct {
	AppKey string              `json:"app_key"`
	Rows   map[string][]m14Row `json:"rows"`
}

type m14Row struct {
	ID    int64          `json:"id"`
	Raw   map[string]any `json:"raw"`
	Plain map[string]any `json:"plain"`
}

var m14Tables = []string{
	"teams",
	"servers",
	"application_deployment_queues",
	"image_sboms",
	"image_scans",
	"image_scan_ignores",
	"image_scan_policies",
	"image_scan_notification_states",
}

func generateM14Rows(t *testing.T, php, autoload string) m14Fixture {
	t.Helper()

	output, err := exec.Command(php, "testdata/m14/generate_rows.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate rows with PHP: %v", err)
	}

	var generated m14Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&generated); err != nil {
		t.Fatalf("decode PHP rows: %v", err)
	}

	return generated
}

func prepareM14Database(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_m14")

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
	for i := len(m14Tables) - 1; i >= 0; i-- {
		table := m14Tables[i]
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}

		ddl, err := m14CreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	for _, table := range m14Tables {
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

// m14CreateTableSQL reads the CREATE TABLE of one table from the PHP dump. Some
// of these tables end in a WITH clause.
func m14CreateTableSQL(dump, table string) (string, error) {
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

func insertM14Rows(t *testing.T, ctx context.Context, fixture m14Fixture) {
	t.Helper()

	for _, table := range m14Tables {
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
}

func assertM14Values(t *testing.T, ctx context.Context, fixture m14Fixture) {
	t.Helper()

	targets := map[string]func() any{
		"image_sboms":                    func() any { return new(models.ImageSbom) },
		"image_scans":                    func() any { return new(models.ImageScan) },
		"image_scan_ignores":             func() any { return new(models.ImageScanIgnore) },
		"image_scan_policies":            func() any { return new(models.ImageScanPolicy) },
		"image_scan_notification_states": func() any { return new(models.ImageScanNotificationState) },
	}
	for table, newRecord := range targets {
		for _, spec := range fixture.Rows[table] {
			record := newRecord()
			if err := m14Find(ctx, record, spec.ID); err != nil {
				t.Fatalf("read %s %d: %v", table, spec.ID, err)
			}
			m14AssertPlain(t, table, spec.Plain, record)
		}
	}
}

// m14Find loads one row into the model that kind points at.
func m14Find(ctx context.Context, record any, id int64) error {
	switch record := record.(type) {
	case *models.ImageSbom:
		found, err := model.Find[models.ImageSbom](ctx, id)
		*record = found

		return err
	case *models.ImageScan:
		found, err := model.Find[models.ImageScan](ctx, id)
		*record = found

		return err
	case *models.ImageScanIgnore:
		found, err := model.Find[models.ImageScanIgnore](ctx, id)
		*record = found

		return err
	case *models.ImageScanPolicy:
		found, err := model.Find[models.ImageScanPolicy](ctx, id)
		*record = found

		return err
	case *models.ImageScanNotificationState:
		found, err := model.Find[models.ImageScanNotificationState](ctx, id)
		*record = found

		return err
	}

	return fmt.Errorf("no finder for %T", record)
}

func m14AssertPlain(t *testing.T, table string, plain map[string]any, stored any) {
	t.Helper()

	value := reflect.ValueOf(stored).Elem()
	for column, want := range plain {
		field, ok := m14FieldForColumn(value.Type(), column)
		if !ok {
			t.Fatalf("%s has no field for column %s", value.Type(), column)
		}
		m14AssertField(t, table+"."+column, value.FieldByIndex(field.Index), want)
	}
}

func m14FieldForColumn(typ reflect.Type, column string) (reflect.StructField, bool) {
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
			name = m14SnakeName(field.Name)
		}
		if name == column {
			return field, true
		}
	}

	return reflect.StructField{}, false
}

func m14AssertField(t *testing.T, label string, got reflect.Value, want any) {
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

	if got.Type() == reflect.TypeFor[time.Time]() {
		value := got.Interface().(time.Time)
		expected, ok := m14ParsePHPTimestamp(fmt.Sprint(want))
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
		integer, ok := m14Int64(want)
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

func m14ParsePHPTimestamp(value string) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.UTC(), true
	}
	if parsed, err := time.Parse("2006-01-02 15:04:05", value); err == nil {
		return parsed, true
	}

	return time.Time{}, false
}

func m14Int64(value any) (int64, bool) {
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

func m14SnakeName(name string) string {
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

func assertM14Accessors(t *testing.T, ctx context.Context) {
	t.Helper()

	scan, err := model.Find[models.ImageScan](ctx, 71)
	if err != nil {
		t.Fatalf("read the scan: %v", err)
	}
	if scan.Status != models.ImageScanCompleted {
		t.Fatalf("the scan status is %q", scan.Status)
	}
	if entries := scan.CandidateEntries(); len(entries) != 6 {
		t.Fatalf("the scan has %d candidate entries, want 6", len(entries))
	}
	status := scan.CandidateStatus()
	if status == nil || *status != "ok" {
		t.Fatalf("the candidate status is %v", status)
	}
	refs := m14CandidateRefs(scan.UpdateCandidates())
	want := []string{"ghcr.io/acme/shop:1.2.4", "ghcr.io/acme/shop:1.2.3"}
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("the update candidates are %v, want %v", refs, want)
	}

	legacy, err := model.Find[models.ImageScan](ctx, 72)
	if err != nil {
		t.Fatalf("read the legacy scan: %v", err)
	}
	if legacy.CandidateStatus() != nil {
		t.Fatalf("a bare candidate list reports the status %v", *legacy.CandidateStatus())
	}
	if entries := legacy.CandidateEntries(); len(entries) != 1 {
		t.Fatalf("the legacy scan has %d candidate entries, want 1", len(entries))
	}
	if refs := m14CandidateRefs(legacy.UpdateCandidates()); !reflect.DeepEqual(refs, []string{"ghcr.io/acme/shop:1.2.0"}) {
		t.Fatalf("the legacy update candidates are %v", refs)
	}
	if legacy.Status != models.ImageScanFailed || legacy.ErrorCode == nil || *legacy.ErrorCode != models.ImageScanErrorTimeout {
		t.Fatalf("the legacy status is %q, error %v", legacy.Status, legacy.ErrorCode)
	}
	context := map[string]string{}
	for key, value := range legacy.ErrorContext.V {
		context[key] = fmt.Sprint(value)
	}
	message := legacy.ErrorCode.Message(context)
	if !strings.Contains(message, "10.0.0.5") || !strings.Contains(message, "Grype") {
		t.Fatalf("the timeout message is %q", message)
	}

	policy, err := model.Find[models.ImageScanPolicy](ctx, 91)
	if err != nil {
		t.Fatalf("read the policy: %v", err)
	}
	if policy.GateMode == nil || policy.GateMode.Label() != "On" || policy.GateMode.Description() == nil {
		t.Fatalf("the instance gate mode is %v", policy.GateMode)
	}
	if policy.OnScanError == nil || policy.OnScanError.Label() != "Block the deploy" {
		t.Fatalf("the instance on-error choice is %v", policy.OnScanError)
	}

	teamPolicy, err := model.Find[models.ImageScanPolicy](ctx, 92)
	if err != nil {
		t.Fatalf("read the team policy: %v", err)
	}
	if teamPolicy.GateMode != nil || teamPolicy.CountMedium != nil {
		t.Fatalf("a null policy field does not inherit: %+v", teamPolicy)
	}
	if teamPolicy.OnScanError == nil || teamPolicy.OnScanError.Label() != "Deploy anyway" {
		t.Fatalf("the team on-error choice is %v", teamPolicy.OnScanError)
	}
	if label := models.ImageScanGateOff.Description(); label != nil {
		t.Fatalf("the off gate mode has the description %q", *label)
	}
}

func m14CandidateRefs(entries []map[string]any) []string {
	refs := make([]string, 0, len(entries))
	for _, entry := range entries {
		ref, _ := entry["ref"].(string)
		refs = append(refs, ref)
	}

	return refs
}

func assertM14Relationships(t *testing.T, ctx context.Context) {
	t.Helper()

	scan, err := model.Query[models.ImageScan]().
		With("server", "sbom", "deployment_queue").
		Find(ctx, 71)
	if err != nil {
		t.Fatalf("load the scan with its relationships: %v", err)
	}
	if scan.Server == nil || scan.Server.Name != "Primary" {
		t.Fatalf("the scan server is %+v", scan.Server)
	}
	if scan.SBOM == nil || scan.SBOM.Platform != "linux/amd64" || len(scan.SBOM.Packages.V) != 2 {
		t.Fatalf("the scan SBOM is %+v", scan.SBOM)
	}
	if scan.DeploymentQueue == nil || scan.DeploymentQueue.DeploymentUUID != "deploy-401" {
		t.Fatalf("the scan deployment is %+v", scan.DeploymentQueue)
	}
	if err := model.Load(ctx, scan.SBOM, "server", "scans"); err != nil {
		t.Fatalf("load the SBOM relationships: %v", err)
	}
	if scan.SBOM.Server == nil || scan.SBOM.Server.ID != 12 {
		t.Fatalf("the SBOM server is %+v", scan.SBOM.Server)
	}
	if len(scan.SBOM.Scans) != 1 || scan.SBOM.Scans[0].ID != 71 {
		t.Fatalf("the SBOM scans are %+v", scan.SBOM.Scans)
	}

	ignore, err := model.Query[models.ImageScanIgnore]().With("team").Find(ctx, 81)
	if err != nil {
		t.Fatalf("load the team ignore: %v", err)
	}
	if ignore.Team == nil || ignore.Team.Name != "Analytical Engines Team" {
		t.Fatalf("the ignore team is %+v", ignore.Team)
	}
	if ignore.VulnerabilityID == nil || *ignore.VulnerabilityID != "CVE-2026-1234" || ignore.Package != nil {
		t.Fatalf("the team ignore is %+v", ignore)
	}

	state, err := model.Query[models.ImageScanNotificationState]().With("team").Find(ctx, 95)
	if err != nil {
		t.Fatalf("load the notification state: %v", err)
	}
	if state.Team == nil || state.Team.ID != 9 {
		t.Fatalf("the notification state team is %+v", state.Team)
	}
	if state.NotifiedIDs == nil || !reflect.DeepEqual(state.NotifiedIDs.V, []string{"CVE-2026-1234"}) {
		t.Fatalf("the notified ids are %+v", state.NotifiedIDs)
	}
	if state.HeldDigests != 2 || !state.CheckReported || state.IsBaseline {
		t.Fatalf("the notification state flags are %+v", state)
	}
}

func assertM14Scopes(t *testing.T, ctx context.Context) {
	t.Helper()

	active, err := model.Query[models.ImageScanIgnore]().
		Scope(models.ImageScanIgnoresActive).
		Get(ctx)
	if err != nil {
		t.Fatalf("list the active ignores: %v", err)
	}
	if len(active) != 1 || active[0].ID != 81 {
		t.Fatalf("the active ignores are %+v", active)
	}
}

func updateM14Rows(t *testing.T, ctx context.Context, fixture m14Fixture) map[string][]m14Row {
	t.Helper()

	expected := map[string][]m14Row{}
	for _, table := range []string{
		"image_sboms",
		"image_scans",
		"image_scan_ignores",
		"image_scan_policies",
		"image_scan_notification_states",
	} {
		for _, spec := range fixture.Rows[table] {
			expected[table] = append(expected[table], m14Row{ID: spec.ID, Plain: m14CopyMap(spec.Plain)})
		}
	}

	scan, err := model.Find[models.ImageScan](ctx, 71)
	if err != nil {
		t.Fatalf("read the scan: %v", err)
	}
	if err := model.Update(ctx, &scan, db.Values{
		"status":         "failed",
		"error_code":     "disk_space",
		"error_context":  db.NewJSON(map[string]any{"n": "12", "server": "10.0.0.5"}),
		"candidates":     nil,
		"base_image_ref": nil,
		"is_baseline":    true,
	}); err != nil {
		t.Fatalf("update the scan: %v", err)
	}
	updatedScan, err := model.Find[models.ImageScan](ctx, 71)
	if err != nil {
		t.Fatalf("read the updated scan: %v", err)
	}
	m14SetPlain(t, expected, "image_scans", 71, map[string]any{
		"status":         "failed",
		"error_code":     "disk_space",
		"error_context":  map[string]any{"n": "12", "server": "10.0.0.5"},
		"candidates":     nil,
		"base_image_ref": nil,
		"is_baseline":    true,
		"updated_at":     m14PHPTime(*updatedScan.UpdatedAt),
	})

	sbom, err := model.Find[models.ImageSbom](ctx, 61)
	if err != nil {
		t.Fatalf("read the SBOM: %v", err)
	}
	if err := model.Update(ctx, &sbom, db.Values{
		"packages":           db.NewJSON([]map[string]any{{"name": "zlib", "version": "1.3"}}),
		"packages_truncated": false,
	}); err != nil {
		t.Fatalf("update the SBOM: %v", err)
	}
	m14SetPlain(t, expected, "image_sboms", 61, map[string]any{
		"packages":           []any{map[string]any{"name": "zlib", "version": "1.3"}},
		"packages_truncated": false,
	})

	expired, err := model.Find[models.ImageScanIgnore](ctx, 82)
	if err != nil {
		t.Fatalf("read the expired ignore: %v", err)
	}
	if err := model.Update(ctx, &expired, db.Values{
		"expires_at": time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("renew the ignore: %v", err)
	}
	renewed, err := model.Find[models.ImageScanIgnore](ctx, 82)
	if err != nil {
		t.Fatalf("read the renewed ignore: %v", err)
	}
	m14SetPlain(t, expected, "image_scan_ignores", 82, map[string]any{
		"expires_at": m14PHPTime(*renewed.ExpiresAt),
		"updated_at": m14PHPTime(*renewed.UpdatedAt),
	})
	active, err := model.Query[models.ImageScanIgnore]().
		Scope(models.ImageScanIgnoresActive).
		Get(ctx)
	if err != nil {
		t.Fatalf("list the active ignores: %v", err)
	}
	if len(active) != 2 {
		t.Fatalf("the active ignores are %+v", active)
	}

	policy, err := model.Find[models.ImageScanPolicy](ctx, 91)
	if err != nil {
		t.Fatalf("read the policy: %v", err)
	}
	if err := model.Update(ctx, &policy, db.Values{
		"gate_mode":    "strict",
		"count_medium": false,
	}); err != nil {
		t.Fatalf("update the policy: %v", err)
	}
	updatedPolicy, err := model.Find[models.ImageScanPolicy](ctx, 91)
	if err != nil {
		t.Fatalf("read the updated policy: %v", err)
	}
	m14SetPlain(t, expected, "image_scan_policies", 91, map[string]any{
		"gate_mode":    "strict",
		"count_medium": false,
		"updated_at":   m14PHPTime(*updatedPolicy.UpdatedAt),
	})

	state, err := model.Find[models.ImageScanNotificationState](ctx, 95)
	if err != nil {
		t.Fatalf("read the notification state: %v", err)
	}
	if err := model.Update(ctx, &state, db.Values{
		"notified_ids":   db.NewJSON([]string{"CVE-2026-9999"}),
		"held_digests":   0,
		"check_reported": false,
	}); err != nil {
		t.Fatalf("update the notification state: %v", err)
	}
	updatedState, err := model.Find[models.ImageScanNotificationState](ctx, 95)
	if err != nil {
		t.Fatalf("read the updated notification state: %v", err)
	}
	m14SetPlain(t, expected, "image_scan_notification_states", 95, map[string]any{
		"notified_ids":   []any{"CVE-2026-9999"},
		"held_digests":   0,
		"check_reported": false,
		"updated_at":     m14PHPTime(*updatedState.UpdatedAt),
	})

	return expected
}

func createM14Rows(t *testing.T, ctx context.Context, expected map[string][]m14Row) {
	t.Helper()

	lastUsedAt := time.Date(2026, time.December, 6, 12, 0, 0, 0, time.UTC)
	sbom := models.ImageSbom{
		ServerID:          12,
		ImageID:           "sha256:dddd",
		Platform:          "linux/arm64",
		Packages:          db.NewJSON([]map[string]any{{"name": "musl", "version": "1.2.4"}}),
		PackagesTruncated: false,
		LastUsedAt:        lastUsedAt,
	}
	if err := model.Create(ctx, &sbom); err != nil {
		t.Fatalf("create the SBOM: %v", err)
	}
	m14AppendPlain(t, expected, "image_sboms", sbom.ID, map[string]any{
		"server_id":          int64(12),
		"image_id":           "sha256:dddd",
		"platform":           "linux/arm64",
		"packages":           []any{map[string]any{"name": "musl", "version": "1.2.4"}},
		"packages_truncated": false,
		"last_used_at":       m14PHPTime(lastUsedAt),
	})

	scan := models.ImageScan{
		ServerID:     12,
		ImageSbomID:  &sbom.ID,
		ImageID:      "sha256:dddd",
		ResourceType: "App\\Models\\Service",
		ResourceID:   55,
		ImageRef:     "docker.io/library/redis:7.4",
		Status:       models.ImageScanCompleted,
	}
	if err := model.Create(ctx, &scan); err != nil {
		t.Fatalf("create the scan: %v", err)
	}
	if scan.UUID == "" {
		t.Fatal("the created scan has no public id")
	}
	m14AppendPlain(t, expected, "image_scans", scan.ID, map[string]any{
		"uuid":          scan.UUID,
		"server_id":     int64(12),
		"image_sbom_id": sbom.ID,
		"image_id":      "sha256:dddd",
		"resource_type": "App\\Models\\Service",
		"resource_id":   int64(55),
		"image_ref":     "docker.io/library/redis:7.4",
		"status":        "completed",
		"is_baseline":   false,
		"created_at":    m14PHPTime(*scan.CreatedAt),
		"updated_at":    m14PHPTime(*scan.UpdatedAt),
	})

	ignore := models.ImageScanIgnore{
		TeamID:          9,
		ResourceType:    m14StringPointer("App\\Models\\Service"),
		ResourceID:      m14Int64Pointer(55),
		VulnerabilityID: m14StringPointer("CVE-2026-9999"),
		Reason:          "Fixed in the next release",
		ExpiresAt:       m14TimePointer(time.Date(2027, time.March, 1, 0, 0, 0, 0, time.UTC)),
	}
	if err := model.Create(ctx, &ignore); err != nil {
		t.Fatalf("create the ignore: %v", err)
	}
	if ignore.UUID == "" {
		t.Fatal("the created ignore has no public id")
	}
	m14AppendPlain(t, expected, "image_scan_ignores", ignore.ID, map[string]any{
		"uuid":             ignore.UUID,
		"team_id":          int64(9),
		"resource_type":    "App\\Models\\Service",
		"resource_id":      int64(55),
		"vulnerability_id": "CVE-2026-9999",
		"reason":           "Fixed in the next release",
		"expires_at":       m14PHPTime(*ignore.ExpiresAt),
		"created_at":       m14PHPTime(*ignore.CreatedAt),
		"updated_at":       m14PHPTime(*ignore.UpdatedAt),
	})

	policy := models.ImageScanPolicy{
		ScopeType:   m14StringPointer("App\\Models\\Server"),
		ScopeID:     m14Int64Pointer(12),
		GateMode:    m14Pointer(models.ImageScanGateStrict),
		OnScanError: m14Pointer(models.ImageScanOnErrorBlock),
		CountMedium: m14BoolPointer(true),
	}
	if err := model.Create(ctx, &policy); err != nil {
		t.Fatalf("create the policy: %v", err)
	}
	if policy.UUID == "" {
		t.Fatal("the created policy has no public id")
	}
	m14AppendPlain(t, expected, "image_scan_policies", policy.ID, map[string]any{
		"uuid":          policy.UUID,
		"scope_type":    "App\\Models\\Server",
		"scope_id":      int64(12),
		"gate_mode":     "strict",
		"on_scan_error": "block",
		"count_medium":  true,
		"created_at":    m14PHPTime(*policy.CreatedAt),
		"updated_at":    m14PHPTime(*policy.UpdatedAt),
	})

	state := models.ImageScanNotificationState{
		ResourceType:       "App\\Models\\Service",
		ResourceID:         55,
		TeamID:             9,
		NotifiedIDs:        m14JSONPointer([]string{"CVE-2026-9999"}),
		NotifiedCandidates: m14JSONPointer([]string{"docker.io/library/redis:7.6"}),
		CheckReported:      true,
		HeldDigests:        1,
		IsBaseline:         false,
	}
	if err := model.Create(ctx, &state); err != nil {
		t.Fatalf("create the notification state: %v", err)
	}
	m14AppendPlain(t, expected, "image_scan_notification_states", state.ID, map[string]any{
		"resource_type":       "App\\Models\\Service",
		"resource_id":         int64(55),
		"team_id":             int64(9),
		"notified_ids":        []any{"CVE-2026-9999"},
		"notified_candidates": []any{"docker.io/library/redis:7.6"},
		"check_reported":      true,
		"held_digests":        1,
		"is_baseline":         false,
		"created_at":          m14PHPTime(*state.CreatedAt),
		"updated_at":          m14PHPTime(*state.UpdatedAt),
	})
}

func m14SetPlain(t *testing.T, expected map[string][]m14Row, table string, id int64, values map[string]any) {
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

func m14AppendPlain(t *testing.T, expected map[string][]m14Row, table string, id int64, values map[string]any) {
	t.Helper()

	for i := range expected[table] {
		if expected[table][i].ID == id {
			for column, value := range values {
				expected[table][i].Plain[column] = value
			}

			return
		}
	}
	expected[table] = append(expected[table], m14Row{ID: id, Plain: values})
}

func m14CopyMap(values map[string]any) map[string]any {
	copied := make(map[string]any, len(values))
	for key, value := range values {
		copied[key] = value
	}

	return copied
}

func m14PHPTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000000Z")
}

func m14StringPointer(value string) *string {
	return &value
}

func m14Int64Pointer(value int64) *int64 {
	return &value
}

func m14BoolPointer(value bool) *bool {
	return &value
}

func m14TimePointer(value time.Time) *time.Time {
	return &value
}

func m14Pointer[T any](value T) *T {
	return &value
}

func m14JSONPointer[T any](value []T) *db.JSON[[]T] {
	column := db.NewJSON(value)

	return &column
}

func verifyM14WithPHP(t *testing.T, php, autoload, dsn, appKey string, rows map[string][]m14Row) {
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

	command := exec.Command(php, "testdata/m14/verify_rows.php", autoload)
	command.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("PHP read the rows Go wrote: %v: %s", err, stderr.String())
	}
}
