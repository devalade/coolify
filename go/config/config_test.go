package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	laravelconfig "go.laravel.com/config"
)

// TestLoadMatchesLaravelConfig is the gate for the config port: for the same
// .env file, every value Load reads equals what the PHP application's config
// repository holds. testdata/config-show.json is written by testdata/gen.php
// from the real Laravel app. gen.php casts each value to the type this package
// uses, so the gate compares contents, not PHP's string-or-int looseness.
// Regenerate it with `php go/config/testdata/gen.php` after changing the
// fixture or a config file.
func TestLoadMatchesLaravelConfig(t *testing.T) {
	env := laravelconfig.NewEnv(readEnvFile(t, "testdata/coolify.env"))

	got, err := Load(env, filepath.Join(laravelconfig.Root(), ".."))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := env.Err(); err != nil {
		t.Fatalf("environment: %v", err)
	}

	var gotValue any
	decodeJSON(t, marshal(t, got), &gotValue)

	var wantValue any
	decodeJSON(t, readFile(t, "testdata/config-show.json"), &wantValue)

	if diffs := diffJSON("config", gotValue, wantValue); len(diffs) > 0 {
		t.Fatalf("Go config differs from the PHP config:\n%s", strings.Join(diffs, "\n"))
	}
}

// TestPgsqlReadWriteSplit covers the branch the fixture cannot: without
// DB_READ_HOST the connection stays single-primary.
func TestPgsqlReadWriteSplit(t *testing.T) {
	single := pgsqlFromEnv(laravelconfig.NewEnv(map[string]string{"DB_HOST": "db"}))
	if single.Read != nil || single.Write != nil {
		t.Fatalf("read/write split without DB_READ_HOST: %+v", single)
	}
	if single.Sticky {
		t.Fatal("sticky is only set with a read/write split")
	}

	split := pgsqlFromEnv(laravelconfig.NewEnv(map[string]string{
		"DB_HOST":      "db",
		"DB_READ_HOST": "replica1, replica2",
	}))
	if split.Read == nil || !reflect.DeepEqual(split.Read.Host, []string{"replica1", "replica2"}) {
		t.Fatalf("read hosts: %+v", split.Read)
	}
	if split.Write == nil || !reflect.DeepEqual(split.Write.Host, []string{"db"}) {
		t.Fatalf("write host falls back to DB_HOST: %+v", split.Write)
	}
	if !split.Sticky {
		t.Fatal("sticky defaults to true with a read/write split")
	}
}

func readEnvFile(t *testing.T, path string) map[string]string {
	t.Helper()

	// The fixture uses plain assignments, comments, quotes, and ${VAR}
	// references, which is the whole syntax a Coolify .env needs. The app
	// itself reads .env through the framework's Env, which uses godotenv.
	vars := map[string]string{}
	for i, line := range strings.Split(string(readFile(t, path)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		name, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("%s:%d: line has no =: %q", path, i+1, line)
		}
		vars[strings.TrimSpace(name)] = os.Expand(strings.TrimSpace(value), func(name string) string {
			if value, ok := vars[name]; ok {
				return value
			}

			return os.Getenv(name)
		})
	}

	return vars
}

// diffJSON lists the paths where got differs from want, so a failing gate names
// the setting instead of printing both documents.
func diffJSON(path string, got, want any) []string {
	switch got := got.(type) {
	case map[string]any:
		wantMap, ok := want.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: Go is an object, PHP is %T", path, want)}
		}

		keys := map[string]bool{}
		for key := range got {
			keys[key] = true
		}
		for key := range wantMap {
			keys[key] = true
		}

		sorted := make([]string, 0, len(keys))
		for key := range keys {
			sorted = append(sorted, key)
		}
		sort.Strings(sorted)

		var diffs []string
		for _, key := range sorted {
			gotValue, gotOK := got[key]
			wantValue, wantOK := wantMap[key]
			switch {
			case !gotOK:
				diffs = append(diffs, fmt.Sprintf("%s.%s: missing in Go", path, key))
			case !wantOK:
				diffs = append(diffs, fmt.Sprintf("%s.%s: missing in PHP", path, key))
			default:
				diffs = append(diffs, diffJSON(path+"."+key, gotValue, wantValue)...)
			}
		}

		return diffs

	case []any:
		wantList, ok := want.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s: Go is a list, PHP is %T", path, want)}
		}
		if len(got) != len(wantList) {
			return []string{fmt.Sprintf("%s: Go has %d items, PHP has %d", path, len(got), len(wantList))}
		}

		var diffs []string
		for i := range got {
			diffs = append(diffs, diffJSON(fmt.Sprintf("%s[%d]", path, i), got[i], wantList[i])...)
		}

		return diffs
	}

	if !reflect.DeepEqual(got, want) {
		return []string{fmt.Sprintf("%s: Go has %v, PHP has %v", path, got, want)}
	}

	return nil
}

func marshal(t *testing.T, value any) []byte {
	t.Helper()

	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal Go config: %v", err)
	}

	return data
}

func decodeJSON(t *testing.T, data []byte, target any) {
	t.Helper()

	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	return data
}
