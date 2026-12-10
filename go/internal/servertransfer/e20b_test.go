package servertransfer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/internal/servertransfer"
	"app/tests/dbname"
)

// e20bFixture is the file that testdata/e20b/record.php writes: the seed rows
// and the bundle that the PHP exporter produced from them.
type e20bFixture struct {
	AppKey string                 `json:"app_key"`
	Rows   map[string][]db.Values `json:"rows"`
	Bundle map[string]any         `json:"bundle"`
}

// TestE20bExportMatchesPHP is the gate of E-20b. It seeds the same rows as the
// PHP recorder, runs the Go exporter, and compares the two bundles.
//
// Regenerate the fixture with:
//
//	COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
//	php internal/servertransfer/testdata/e20b/record.php
func TestE20bExportMatchesPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/e20b/fixture.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture e20bFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	dsn := e20bDatabase(t)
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

	e20bInsertRows(t, ctx, fixture.Rows)

	exporter := servertransfer.NewExporter(servertransfer.ExporterOptions{
		CoolifyVersion:   fixtureString(t, fixture.Bundle, "coolify_version"),
		AppName:          "Acme Cloud",
		AppURL:           "https://app.example.com",
		InstanceFQDN:     "https://source.example.com",
		InstanceID:       "e20b-instance",
		ExportedAt:       time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC),
		ExportID:         "e20b-fixture",
		IncludeSensitive: true,
	})

	got, err := exporter.Export(ctx, 1)
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	// The bundle that the exporter writes must pass the importer's contract.
	version := fixtureString(t, fixture.Bundle, "coolify_version")
	validation := servertransfer.ValidateBundle(got, servertransfer.BundleOptions{
		InstanceVersion: version,
		SettingsURL:     "https://app.example.com/settings",
		ResolveHost:     func(string) []string { return []string{"93.184.216.34"} },
	})
	if !validation.Valid {
		t.Fatalf("the exported bundle is not valid: %v", validation.Errors)
	}

	e20bCompareBundles(t, e20bNormalize(t, fixture.Bundle), e20bNormalize(t, got))
}

// TestE20bRefusesWhatPHPRefuses keeps the two guards of the exporter.
func TestE20bRefusesWhatPHPRefuses(t *testing.T) {
	exporter := servertransfer.NewExporter(servertransfer.ExporterOptions{IncludeSensitive: true})
	if _, err := exporter.Export(context.Background(), 0); err == nil ||
		err.Error() != "The Coolify host (localhost) cannot be transferred between instances." {
		t.Fatalf("export of the localhost server returned %v", err)
	}

	exporter = servertransfer.NewExporter(servertransfer.ExporterOptions{})
	if _, err := exporter.Export(context.Background(), 1); err == nil ||
		err.Error() != "Server transfer export requires sensitive data access (read:sensitive)." {
		t.Fatalf("export without sensitive data returned %v", err)
	}
}

func fixtureString(t *testing.T, object map[string]any, key string) string {
	t.Helper()
	value, ok := object[key].(string)
	if !ok {
		t.Fatalf("the fixture has no %s", key)
	}

	return value
}

// e20bDatabase creates coolify_e20b with the tables of the PHP schema and
// returns its URL. The fixture inserts every id, so the sequences and the
// foreign keys of the dump are not needed.
func e20bDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the server transfer export gate")
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_e20b")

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

	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	if _, err := db.Exec(ctx, "drop schema public cascade"); err != nil {
		t.Fatalf("drop the schema: %v", err)
	}
	if _, err := db.Exec(ctx, "create schema public"); err != nil {
		t.Fatalf("create the schema: %v", err)
	}
	// The Go test runs the same database as PHP: every table, sequence,
	// constraint and index, so an unordered query returns the same rows in the
	// same order in both stacks.
	for _, statement := range e20bStatements(string(dump)) {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatalf("run the schema statement %q: %v", e20bShorten(statement), err)
		}
	}

	return targetURL.String()
}

// e20bStatements returns the statements of the pg_dump output. The dump has no
// dollar-quoted body, so a semicolon ends a statement.
func e20bStatements(dump string) []string {
	lines := []string{}
	for _, line := range strings.Split(dump, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "--") || strings.HasPrefix(trimmed, "\\") {
			continue
		}
		if strings.HasPrefix(trimmed, "SELECT pg_catalog.set_config") {
			continue
		}
		lines = append(lines, line)
	}

	out := []string{}
	for _, statement := range strings.Split(strings.Join(lines, "\n"), ";") {
		if statement = strings.TrimSpace(statement); statement != "" {
			out = append(out, statement)
		}
	}

	return out
}

func e20bShorten(statement string) string {
	statement = strings.Join(strings.Fields(statement), " ")
	if len(statement) > 80 {
		return statement[:80] + "..."
	}

	return statement
}

// e20bInsertRows inserts the seed rows that the PHP recorder wrote. Parents go
// before their children: a row whose foreign key is missing waits for the next
// pass.
func e20bInsertRows(t *testing.T, ctx context.Context, rows map[string][]db.Values) {
	t.Helper()
	type pendingRow struct {
		table  string
		values db.Values
	}
	pending := []pendingRow{}
	for table, tableRows := range rows {
		for _, row := range tableRows {
			values := db.Values{}
			for column, value := range row {
				values[column] = e20bSeedValue(value)
			}
			pending = append(pending, pendingRow{table: table, values: values})
		}
	}
	for len(pending) > 0 {
		next := []pendingRow{}
		progress := false
		for _, row := range pending {
			err := db.Table(row.table).Insert(ctx, row.values)
			switch {
			case err == nil:
				progress = true
			case e20bForeignKeyViolation(err):
				next = append(next, row)
			default:
				t.Fatalf("insert into %s: %v", row.table, err)
			}
		}
		if !progress {
			t.Fatalf("the seed rows have a foreign key that no table provides: %d rows left", len(next))
		}
		pending = next
	}
}

// e20bForeignKeyViolation reports whether the error is the 23503 of Postgres.
func e20bForeignKeyViolation(err error) bool {
	var state interface{ SQLState() string }
	if !errors.As(err, &state) {
		return false
	}

	return state.SQLState() == "23503"
}

// e20bSeedValue turns a JSON number into the Go number the column expects.
func e20bSeedValue(value any) any {
	number, ok := value.(float64)
	if !ok {
		return value
	}
	if number == math.Trunc(number) && math.Abs(number) < 1<<53 {
		return int64(number)
	}

	return number
}

// e20bNormalize returns the JSON round trip of a bundle, so that an int and a
// float compare equal and key order does not matter.
func e20bNormalize(t *testing.T, bundle map[string]any) any {
	t.Helper()
	raw, err := json.Marshal(bundle)
	if err != nil {
		t.Fatalf("encode bundle: %v", err)
	}
	var normalized any
	if err := json.Unmarshal(raw, &normalized); err != nil {
		t.Fatalf("decode bundle: %v", err)
	}

	return normalized
}

// e20bCompareBundles compares two normalized bundles and names the first path
// that differs.
func e20bCompareBundles(t *testing.T, want, got any) {
	t.Helper()
	if difference := e20bFirstDifference(want, got, "bundle"); difference != "" {
		t.Fatal(difference)
	}
}

// e20bFirstDifference walks two JSON values and describes the first difference.
func e20bFirstDifference(want, got any, path string) string {
	if reflect.DeepEqual(want, got) {
		return ""
	}
	wantObject, wantIsObject := want.(map[string]any)
	gotObject, gotIsObject := got.(map[string]any)
	if wantIsObject && gotIsObject {
		keys := map[string]bool{}
		for key := range wantObject {
			keys[key] = true
		}
		for key := range gotObject {
			keys[key] = true
		}
		for _, key := range sortedStringKeys(keys) {
			wantValue, wantPresent := wantObject[key]
			gotValue, gotPresent := gotObject[key]
			if !gotPresent {
				return fmt.Sprintf("%s.%s is missing in Go: %s", path, key, e20bJSON(wantValue))
			}
			if !wantPresent {
				return fmt.Sprintf("%s.%s is only in Go: %s", path, key, e20bJSON(gotValue))
			}
			if difference := e20bFirstDifference(wantValue, gotValue, path+"."+key); difference != "" {
				return difference
			}
		}

		return ""
	}
	wantList, wantIsList := want.([]any)
	gotList, gotIsList := got.([]any)
	if wantIsList && gotIsList {
		if len(wantList) != len(gotList) {
			return fmt.Sprintf("%s has %d entries in PHP and %d in Go", path, len(wantList), len(gotList))
		}
		for i := range wantList {
			if difference := e20bFirstDifference(wantList[i], gotList[i], fmt.Sprintf("%s.%d", path, i)); difference != "" {
				return difference
			}
		}

		return ""
	}

	return fmt.Sprintf("%s is %s in PHP and %s in Go", path, e20bJSON(want), e20bJSON(got))
}

func e20bJSON(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}

	return string(raw)
}

func sortedStringKeys(keys map[string]bool) []string {
	out := make([]string, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Strings(out)

	return out
}
