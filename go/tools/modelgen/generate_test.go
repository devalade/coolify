package main

import (
	"bytes"
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite testdata/models.golden.go")

func dumpPath(t *testing.T) string {
	t.Helper()

	return filepath.Join("..", "..", "..", "tests", "Fixtures", "schema", "pgsql-schema.sql")
}

func generateFromDump(t *testing.T) []byte {
	t.Helper()

	tables, err := LoadSQLDump(dumpPath(t))
	if err != nil {
		t.Fatal(err)
	}

	if len(tables) != 90 {
		t.Fatalf("load dump: want 90 tables, got %d", len(tables))
	}

	generated, err := Generate(tables, "models", "tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatal(err)
	}

	return generated
}

func TestGenerateMatchesGolden(t *testing.T) {
	generated := generateFromDump(t)
	golden := filepath.Join("testdata", "models.golden.go")

	if *update {
		if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, generated, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test -run TestGenerateMatchesGolden -update)", err)
	}

	if string(generated) != string(want) {
		t.Fatalf("generated file differs from %s (run go test -run TestGenerateMatchesGolden -update)", golden)
	}
}

// TestGeneratedPackageCompiles is the task gate: every table in the schema
// becomes a struct that the module builds.
func TestGeneratedPackageCompiles(t *testing.T) {
	generated := generateFromDump(t)

	dir, err := os.MkdirTemp(".", "gencheck-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	if err := os.WriteFile(filepath.Join(dir, "models.go"), generated, 0o644); err != nil {
		t.Fatal(err)
	}

	build := exec.Command("go", "build", ".")
	build.Dir = dir
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build generated models: %v\n%s", err, output)
	}
}

func TestColumnGoType(t *testing.T) {
	cases := []struct {
		name   string
		column Column
		want   string
	}{
		{"integer key", Column{Name: "id", Type: "int8"}, "int64"},
		{"nullable text", Column{Name: "name", Type: "varchar", Nullable: true}, "*string"},
		{"json object", Column{Name: "settings", Type: "jsonb", Nullable: true}, "*db.JSON[any]"},
		{"binary stays a slice", Column{Name: "icon", Type: "bytea", Nullable: true}, "[]byte"},
		{"money", Column{Name: "amount", Type: "numeric"}, "numeric.Decimal"},
		{"calendar date", Column{Name: "due_on", Type: "date", Nullable: true}, "*date.Date"},
		{"timestamp with zone", Column{Name: "created_at", Type: "timestamptz"}, "time.Time"},
		{"ip address", Column{Name: "ip", Type: "inet", Nullable: true}, "*netip.Addr"},
		{"uuid", Column{Name: "uuid", Type: "uuid"}, "uuid.UUID"},
		{"small integer", Column{Name: "port", Type: "int2", Nullable: true}, "*int16"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := columnGoType("table", test.column)
			if err != nil {
				t.Fatal(err)
			}
			if got.Name != test.want {
				t.Fatalf("want %s, got %s", test.want, got.Name)
			}
		})
	}

	if _, err := columnGoType("table", Column{Name: "geom", Type: "point"}); err == nil {
		t.Fatal("want an error for a type without a Go mapping")
	}
}

func TestStructTag(t *testing.T) {
	cases := []struct {
		column Column
		want   string
	}{
		{Column{Name: "id", Default: true}, `json:"id" db:"id"`},
		{Column{Name: "status", Default: true}, `json:"status" db:"status,default"`},
		{Column{Name: "name"}, `json:"name" db:"name"`},
	}

	for _, test := range cases {
		if got := structTag(test.column); got != test.want {
			t.Fatalf("column %s: want %s, got %s", test.column.Name, test.want, got)
		}
	}
}

func TestNames(t *testing.T) {
	types := []struct {
		table         string
		want          string
		wantTableName bool
	}{
		{"users", "User", false},
		{"s3_storages", "S3Storage", false},
		{"standalone_redis", "StandaloneRedis", false},
		{"standalone_dragonflies", "StandaloneDragonfly", false},
		{"activity_log", "ActivityLog", true},
		{"team_user", "TeamUser", true},
		{"scheduled_database_backup_s3_storage", "ScheduledDatabaseBackupS3Storage", true},
		{"scheduled_database_backup_s3_storages", "ScheduledDatabaseBackupS3Storage", false},
	}

	for _, test := range types {
		if got := typeName(test.table); got != test.want {
			t.Fatalf("typeName(%s): want %s, got %s", test.table, test.want, got)
		}
		if got := needsTableName(test.table); got != test.wantTableName {
			t.Fatalf("needsTableName(%s): want %t, got %t", test.table, test.wantTableName, got)
		}
	}

	fields := map[string]string{
		"id":                    "ID",
		"application_id":        "ApplicationID",
		"uuid":                  "UUID",
		"s3_storage_id":         "S3StorageID",
		"docker_registry_image": "DockerRegistryImage",
		"is_http_basic_auth":    "IsHTTPBasicAuth",
		"fqdn":                  "FQDN",
	}

	for column, want := range fields {
		if got := fieldName(column); got != want {
			t.Fatalf("fieldName(%s): want %s, got %s", column, want, got)
		}
	}
}

func TestRunWritesStdout(t *testing.T) {
	var stdout, stderr bytes.Buffer

	if err := run([]string{"-sql", dumpPath(t), "-out", "-"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(stdout.String(), "type Application struct") {
		t.Fatalf("stdout has no generated struct:\n%s", stdout.String())
	}
	if strings.Contains(stderr.String(), "wrote") {
		t.Fatalf("stdout output should not report a write, got %q", stderr.String())
	}

	if err := run([]string{"-sql", dumpPath(t)}, &stdout, &stderr); err == nil {
		t.Fatal("want an error when -out is missing")
	}
}

// TestLoadFromDSN checks the live reader against the dumped schema when a
// database is reachable, and skips otherwise.
func TestLoadFromDSN(t *testing.T) {
	dsn := os.Getenv("MODELGEN_TEST_DSN")
	if dsn == "" {
		dsn = "postgres://postgres:pg@127.0.0.1:55432/coolify?sslmode=disable"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	live, err := LoadFromDSN(ctx, dsn, "public")
	if err != nil {
		t.Skipf("no live schema: %v", err)
	}

	dumped := make(map[string]Table)
	tables, err := LoadSQLDump(dumpPath(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		dumped[table.Name] = table
	}

	liveTables := make(map[string]Table, len(live))
	for _, table := range live {
		liveTables[table.Name] = table
	}

	for name, want := range dumped {
		got, ok := liveTables[name]
		if !ok {
			t.Fatalf("table %s is in the dump but not in the live schema", name)
		}
		if len(got.Columns) != len(want.Columns) {
			t.Fatalf("table %s: dump has %d columns, live has %d", name, len(want.Columns), len(got.Columns))
		}
		for i, column := range want.Columns {
			liveColumn := got.Columns[i]
			if liveColumn.Name != column.Name || liveColumn.Type != column.Type || liveColumn.Nullable != column.Nullable {
				t.Fatalf("table %s column %d: dump %+v, live %+v", name, i, column, liveColumn)
			}
		}
	}
}
