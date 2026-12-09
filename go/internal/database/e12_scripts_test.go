package database_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"app/internal/database"
)

// e12Scripts is the output of the real PHP DatabaseImportCommandBuilder, written
// by testdata/e12/generate_scripts.php.
type e12Scripts struct {
	Restore []struct {
		Name              string `json:"name"`
		Resource          string `json:"resource"`
		Path              string `json:"path"`
		DumpAll           bool   `json:"dump_all"`
		ReplaceExisting   bool   `json:"replace_existing"`
		KeepOwners        bool   `json:"keep_owners"`
		RestoreMySQLUsers bool   `json:"restore_mysql_users"`
		Script            string `json:"script"`
	} `json:"restore"`
	Scan []struct {
		Name     string  `json:"name"`
		Resource string  `json:"resource"`
		Script   *string `json:"script"`
		Safety   *string `json:"safety"`
	} `json:"scan"`
	Normalize []struct {
		Name   string `json:"name"`
		Source string `json:"source"`
		Target string `json:"target"`
		Script string `json:"script"`
	} `json:"normalize"`
	Supports []struct {
		Name     string `json:"name"`
		Supports bool   `json:"supports"`
		Type     string `json:"type"`
	} `json:"supports"`
}

var e12RandomDatabaseSuffix = regexp.MustCompile(`coolify_restore_(new|old)_[0-9a-f]{32}`)

// TestImportScriptsMatchThePHPBuilder is the gate for the restore scripts: the
// Go builder must produce the exact text that the PHP builder produced for every
// engine and option.
func TestImportScriptsMatchThePHPBuilder(t *testing.T) {
	payload, err := os.ReadFile("testdata/e12/scripts.json")
	if err != nil {
		t.Fatalf("read the PHP scripts: %v", err)
	}
	var scripts e12Scripts
	if err := json.Unmarshal(payload, &scripts); err != nil {
		t.Fatalf("decode the PHP scripts: %v", err)
	}
	if len(scripts.Restore) == 0 {
		t.Fatal("no restore script fixture")
	}

	resources := map[string]database.ImportResource{
		"postgresql": {Type: "standalone-postgresql", Image: "postgres:18-alpine"},
		"mysql":      {Type: "standalone-mysql", Image: "mysql:8.4"},
		"mariadb":    {Type: "standalone-mariadb", Image: "mariadb:11"},
		"mongodb":    {Type: "standalone-mongodb", Image: "mongo:8.0"},
		"sqlite":     {Type: "standalone-sqlite", Image: "sqlite:3"},
	}

	for _, testCase := range scripts.Restore {
		testCase := testCase
		t.Run("restore/"+testCase.Name, func(t *testing.T) {
			resource, ok := resources[testCase.Resource]
			if !ok {
				t.Fatalf("unknown resource %q", testCase.Resource)
			}
			script, err := database.BuildRestoreCommand(resource, testCase.Path, database.ImportRestoreOptions{
				DumpAll:           testCase.DumpAll,
				ReplaceExisting:   testCase.ReplaceExisting,
				KeepOwners:        testCase.KeepOwners,
				SQLiteDatabase:    "database.sqlite",
				RestoreMySQLUsers: testCase.RestoreMySQLUsers,
			})
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			if normalized := e12RandomDatabaseSuffix.ReplaceAllString(script, "coolify_restore_${1}_<suffix>"); normalized != testCase.Script {
				index := 0
				for index < len(normalized) && index < len(testCase.Script) && normalized[index] == testCase.Script[index] {
					index++
				}
				start := max(index-40, 0)
				phpEnd := min(index+40, len(testCase.Script))
				goEnd := min(index+40, len(normalized))
				t.Fatalf("restore script %s differs at byte %d of %d/%d\nphp: %q\ngo:  %q", testCase.Name, index, len(testCase.Script), len(normalized), testCase.Script[start:phpEnd], normalized[start:goEnd])
			}
		})
	}

	for _, testCase := range scripts.Scan {
		testCase := testCase
		t.Run("scan/"+testCase.Name, func(t *testing.T) {
			resource := resources[testCase.Resource]
			script := database.BuildPostgresRestoreScanScript(resource, "/tmp/restore_11111111-1111-4111-8111-111111111111")
			safety := database.BuildPostgresSafetyCommand(resource, "goldenpostgres0000000001", "/tmp/restore_11111111-1111-4111-8111-111111111111")
			if !e12PtrEqual(script, testCase.Script) || !e12PtrEqual(safety, testCase.Safety) {
				t.Fatalf("scan script %s differs from PHP\n--- php ---\n%s\n--- go ---\n%s", testCase.Name, e12PtrText(testCase.Script), e12PtrText(script))
			}
		})
	}

	// A Supabase image logs in over the loopback: its socket accepts only the two
	// users of the image. The PHP fixture cannot set the image accessor of a model
	// that is not saved, so this part stays a Go check.
	supabaseScript, err := database.BuildRestoreCommand(
		database.ImportResource{Type: "standalone-postgresql", Image: "supabase/postgres:15.8.1.060"},
		"/tmp/restore_11111111-1111-4111-8111-111111111111",
		database.ImportRestoreOptions{},
	)
	if err != nil {
		t.Fatalf("build the Supabase restore: %v", err)
	}
	if !strings.Contains(supabaseScript, "\nfi\nexport PGHOST='127.0.0.1'\npg_user=") {
		t.Fatalf("the Supabase restore does not pin the loopback host:\n%s", supabaseScript)
	}

	for _, testCase := range scripts.Normalize {
		script := database.BuildNormalizeScript(testCase.Source, testCase.Target)
		if script != testCase.Script {
			t.Fatalf("normalize script %s differs from PHP\n--- php ---\n%s\n--- go ---\n%s", testCase.Name, testCase.Script, script)
		}
	}

	for _, testCase := range scripts.Supports {
		resource := resources[testCase.Name]
		if got := database.DatabaseImportType(resource); got != testCase.Type {
			t.Fatalf("%s: type %q, want %q", testCase.Name, got, testCase.Type)
		}
		if got := database.SupportsDatabaseImport(resource); got != testCase.Supports {
			t.Fatalf("%s: supports %v, want %v", testCase.Name, got, testCase.Supports)
		}
	}
}

func e12PtrEqual(left, right *string) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}

	return *left == *right
}

func e12PtrText(value *string) string {
	if value == nil {
		return "(nil)"
	}

	return *value
}
