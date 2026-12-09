package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/tests/api"
)

// a20Case is one recorded canvas request and the response PHP returned.
type a20Case struct {
	Area     string          `json:"area"`
	Sequence int             `json:"sequence"`
	Name     string          `json:"name"`
	Request  api.A00Request  `json:"request"`
	Response api.A00Response `json:"response"`
}

// TestA20CanvasReplaysOnGo is the A-20 gate. The canvas API authenticates with
// the browser session, which the A-00 recorder cannot carry, so its cases live
// under tests/Fixtures/canvas and are replayed here with the PHP session store:
// the same seed writes the sessions rows, and the recorded session cookie
// authenticates the Go request the way the browser does.
func TestA20CanvasReplaysOnGo(t *testing.T) {
	root, err := a20RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "tests", "Fixtures", "canvas", "a20")
	cases := a20Cases(t, directory)
	databaseURL := a20Seed(t, root)
	normalizer := a20Normalizer(t, directory)

	client := laraveltest.New(t, bootstrap.Options(),
		laraveltest.Env(api.A00Env(databaseURL)),
		laraveltest.Env(map[string]string{
			"COOLIFY_VERSION": api.A00Version,
			// The canvas API reads the PHP sessions table, as the browser does.
			"SESSION_DRIVER": "database",
		}),
	)
	httpClient := client.WithoutRedirects()

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			if diff := api.A00Replay(t, httpClient, api.A00Case{
				Area:     testCase.Area,
				Sequence: testCase.Sequence,
				Name:     testCase.Name,
				Request:  testCase.Request,
				Response: testCase.Response,
			}, normalizer); diff != "" {
				t.Fatalf("%s\n%s", filepath.Join("tests", "Fixtures", "canvas", "a20", "cases", fmt.Sprintf("%02d-%s.json", testCase.Sequence, testCase.Name)), diff)
			}
		})
	}
}

func a20RepoRoot() (string, error) {
	// go test runs in the package directory; runtime.Caller breaks under -trimpath.
	if start, err := os.Getwd(); err == nil {
		for candidate := start; ; candidate = filepath.Dir(candidate) {
			if _, err := os.Stat(filepath.Join(candidate, "tests", "Fixtures", "canvas", "seed.php")); err == nil {
				return candidate, nil
			}
			if candidate == filepath.Dir(candidate) {
				break
			}
		}
	}

	return "", fmt.Errorf("api: cannot find the canvas fixtures")
}

func a20Cases(t *testing.T, directory string) []a20Case {
	t.Helper()

	files, err := filepath.Glob(filepath.Join(directory, "cases", "*.json"))
	if err != nil {
		t.Fatalf("list the canvas cases: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("%s has no cases; run `php tests/Fixtures/canvas/record.php` first", directory)
	}

	cases := make([]a20Case, 0, len(files))
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		var testCase a20Case
		if err := json.Unmarshal(data, &testCase); err != nil {
			t.Fatalf("decode %s: %v", file, err)
		}
		cases = append(cases, testCase)
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].Sequence < cases[j].Sequence })

	return cases
}

func a20Seed(t *testing.T, root string) string {
	t.Helper()

	if os.Getenv("DATABASE_URL") == "" {
		t.Skip("skipping the canvas replay: set DATABASE_URL to a Postgres")
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skipf("skipping the canvas replay: php is not installed (%v)", err)
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		autoload = filepath.Join(root, "vendor", "autoload.php")
	}
	if _, err := os.Stat(autoload); err != nil {
		t.Skipf("skipping the canvas replay: the PHP packages are missing (%v)", err)
	}
	psql := os.Getenv("PSQL_BIN")
	if psql == "" {
		psql = "psql"
	}
	if _, err := exec.LookPath(psql); err != nil {
		t.Skipf("skipping the canvas replay: psql is not installed (%v)", err)
	}

	database := api.A00DatabaseName("a20")
	databaseURL, err := api.A00DatabaseURL(database)
	if err != nil {
		t.Fatal(err)
	}

	command := exec.Command(php, filepath.Join(root, "tests", "Fixtures", "canvas", "seed.php"))
	command.Dir = root
	command.Env = a20WithEnv(os.Environ(), map[string]string{
		"A20_DATABASE":         database,
		"COOLIFY_PHP_AUTOLOAD": autoload,
		"DATABASE_URL":         os.Getenv("DATABASE_URL"),
	})

	output, err := command.Output()
	if err != nil {
		var exit *exec.ExitError
		if ok := asExitError(err, &exit); ok {
			t.Fatalf("seed the canvas: %v\n%s", err, exit.Stderr)
		}
		t.Fatalf("seed the canvas: %v", err)
	}
	if !json.Valid(bytes.TrimSpace(output)) {
		t.Fatalf("the canvas seed printed no JSON: %s", output)
	}

	return databaseURL
}

func a20Normalizer(t *testing.T, directory string) api.A00Normalizer {
	t.Helper()

	return api.A20NormalizerFromFile(t, filepath.Join(directory, "normalize.json"))
}

func asExitError(err error, target **exec.ExitError) bool {
	exit, ok := err.(*exec.ExitError)
	if ok {
		*target = exit
	}

	return ok
}

func a20WithEnv(env []string, updates map[string]string) []string {
	merged := make([]string, 0, len(env)+len(updates))
	for _, entry := range env {
		name, _, found := strings.Cut(entry, "=")
		if found {
			if _, replaced := updates[name]; replaced {
				continue
			}
		}
		merged = append(merged, entry)
	}
	for name, value := range updates {
		merged = append(merged, name+"="+value)
	}

	return merged
}
