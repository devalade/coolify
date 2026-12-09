package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"go.laravel.com/webtest"
)

const (
	// A00Version is the Coolify version the recorded cases pin. The PHP
	// harness sets the same value as COOLIFY_VERSION for the application.
	A00Version = "4.0.0-a00"

	// A00DefaultAppKey matches API_FIXTURE_DEFAULT_APP_KEY in the PHP harness.
	A00DefaultAppKey = "base64:3m8CbK8TXwG7yBLcYRvYnCxT4cOqkZ2mRr9pWj5hS1A="
)

// A00Request is the request a case sends.
type A00Request struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   string            `json:"query"`
	Headers map[string]string `json:"headers"`
	Body    *string           `json:"body"`
}

// A00Response is the response PHP returned, with volatile values still
// unnormalized. Normalization happens when the case is compared, so changing a
// normalization rule does not rewrite the recorded cases.
type A00Response struct {
	Status     int             `json:"status"`
	Body       json.RawMessage `json:"body"`
	BodyFormat string          `json:"body_format"`
}

// A00Case is one recorded request and response.
type A00Case struct {
	Area     string      `json:"area"`
	Sequence int         `json:"sequence"`
	Name     string      `json:"name"`
	Request  A00Request  `json:"request"`
	Response A00Response `json:"response"`
}

// A00RepoRoot returns the repository root that holds tests/Fixtures/api.
// API_FIXTURE_ROOT overrides it.
func A00RepoRoot() (string, error) {
	if root := os.Getenv("API_FIXTURE_ROOT"); root != "" {
		return root, nil
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		if root, ok := a00FindRepoRoot(filepath.Dir(file)); ok {
			return root, nil
		}
	}
	if workingDirectory, err := os.Getwd(); err == nil {
		if root, ok := a00FindRepoRoot(workingDirectory); ok {
			return root, nil
		}
	}

	return "", errors.New("api: cannot find the repository root (set API_FIXTURE_ROOT)")
}

func a00FindRepoRoot(start string) (string, bool) {
	for candidate := start; ; candidate = filepath.Dir(candidate) {
		if _, err := os.Stat(filepath.Join(candidate, "tests", "Fixtures", "api", "support.php")); err == nil {
			return candidate, true
		}
		if candidate == filepath.Dir(candidate) {
			return "", false
		}
	}
}

// A00Areas lists the fixture areas: the directories under tests/Fixtures/api
// that hold a seed script.
func A00Areas() ([]string, error) {
	root, err := A00RepoRoot()
	if err != nil {
		return nil, err
	}
	directory := filepath.Join(root, "tests", "Fixtures", "api")
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", directory, err)
	}

	areas := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, ".") || !a00ValidName(name) {
			continue
		}
		if _, err := os.Stat(filepath.Join(directory, name, "seed.php")); err != nil {
			continue
		}
		areas = append(areas, name)
	}
	sort.Strings(areas)

	return areas, nil
}

// A00AreaDir returns tests/Fixtures/api/<area>.
func A00AreaDir(area string) (string, error) {
	if !a00ValidName(area) {
		return "", fmt.Errorf("api: invalid area %q", area)
	}
	root, err := A00RepoRoot()
	if err != nil {
		return "", err
	}

	return filepath.Join(root, "tests", "Fixtures", "api", area), nil
}

// A00CaseFile returns the case file of a case, for failure messages.
func A00CaseFile(area string, sequence int, name string) string {
	return fmt.Sprintf("tests/Fixtures/api/%s/cases/%02d-%s.json", area, sequence, name)
}

// A00Cases reads and validates the recorded cases of an area, in the order
// they were recorded.
func A00Cases(t testing.TB, area string) []A00Case {
	t.Helper()

	directory, err := A00AreaDir(area)
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(directory, "cases", "*.json"))
	if err != nil {
		t.Fatalf("list the cases of %s: %v", area, err)
	}
	if len(files) == 0 {
		t.Fatalf("%s has no recorded cases; run `php tests/Fixtures/api/record.php %s` first", area, area)
	}

	cases := make([]A00Case, 0, len(files))
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		var testCase A00Case
		if err := json.Unmarshal(data, &testCase); err != nil {
			t.Fatalf("decode %s: %v", file, err)
		}
		if testCase.Area != area {
			t.Fatalf("%s: the area is %q, the directory is %q", file, testCase.Area, area)
		}
		if testCase.Name == "" || testCase.Request.Method == "" || testCase.Request.Path == "" {
			t.Fatalf("%s: the case has no name, method, or path", file)
		}
		if testCase.Response.BodyFormat != "json" && testCase.Response.BodyFormat != "text" {
			t.Fatalf("%s: unknown body_format %q", file, testCase.Response.BodyFormat)
		}
		cases = append(cases, testCase)
	}

	sort.Slice(cases, func(i, j int) bool { return cases[i].Sequence < cases[j].Sequence })
	for index, testCase := range cases {
		if testCase.Sequence != index+1 {
			t.Fatalf("tests/Fixtures/api/%s/cases: the sequence %d is missing or out of order", area, index+1)
		}
	}

	return cases
}

// A00DatabaseName is the area database: coolify_<area>, unless
// API_FIXTURE_DATABASE overrides it.
func A00DatabaseName(area string) string {
	if name := os.Getenv("API_FIXTURE_DATABASE"); name != "" {
		return name
	}

	return "coolify_" + area
}

// A00DatabaseURL is the URL of an area database on the same server as
// DATABASE_URL, which must point at a Postgres.
func A00DatabaseURL(database string) (string, error) {
	base := os.Getenv("DATABASE_URL")
	if base == "" {
		return "", errors.New("api: set DATABASE_URL to the Postgres that runs the fixtures")
	}
	parsed, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("DATABASE_URL %q: %w", base, err)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("DATABASE_URL %q has no host", base)
	}
	parsed.Path = "/" + database

	return parsed.String(), nil
}

// A00Seed recreates the area database from the PHP schema and fills it with the
// area seed script, then returns the database URL for the Go application.
//
// The seed runs in PHP on purpose: the same models and the same fixed ids write
// the rows in both stacks. A machine without php or without the PHP packages
// skips the area instead of failing the Go suite.
func A00Seed(t testing.TB, area string) string {
	t.Helper()

	if os.Getenv("DATABASE_URL") == "" {
		t.Skipf("skipping %s: set DATABASE_URL to a Postgres (see go/tests/api/README.md)", area)
	}
	root, err := A00RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skipf("skipping %s: php is not installed (%v)", area, err)
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		autoload = filepath.Join(root, "vendor", "autoload.php")
	}
	if _, err := os.Stat(autoload); err != nil {
		t.Skipf("skipping %s: the PHP packages are missing, set COOLIFY_PHP_AUTOLOAD (%v)", area, err)
	}
	psql := os.Getenv("PSQL_BIN")
	if psql == "" {
		psql = "psql"
	}
	if _, err := exec.LookPath(psql); err != nil {
		t.Skipf("skipping %s: psql is not installed (%v)", area, err)
	}

	database := A00DatabaseName(area)
	databaseURL, err := A00DatabaseURL(database)
	if err != nil {
		t.Fatal(err)
	}

	command := exec.Command(php, filepath.Join(root, "tests", "Fixtures", "api", "seed.php"), area)
	command.Dir = root
	command.Env = a00WithEnv(os.Environ(), map[string]string{
		"API_FIXTURE_DATABASE": database,
		"COOLIFY_PHP_AUTOLOAD": autoload,
		"DATABASE_URL":         os.Getenv("DATABASE_URL"),
	})

	output, err := command.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("seed %s: %v\n%s", area, err, exit.Stderr)
		}
		t.Fatalf("seed %s: %v", area, err)
	}
	if !json.Valid(bytes.TrimSpace(output)) {
		t.Fatalf("seed %s printed no JSON: %s", area, output)
	}

	return databaseURL
}

// A00Env is the environment the Go application runs the replay with. It mirrors
// tests.New in go/tests, except that the database holds the PHP seed instead of
// Go migrations.
func A00Env(databaseURL string) map[string]string {
	return map[string]string{
		"APP_ENV":                       "testing",
		"APP_URL":                       "http://localhost",
		"APP_DEBUG":                     "true",
		"APP_KEY":                       A00DefaultAppKey,
		"BCRYPT_ROUNDS":                 "4",
		"BROADCAST_CONNECTION":          "discard",
		"CACHE_STORE":                   "memory",
		"COOLIFY_VERSION":               A00Version,
		"DATABASE_URL":                  databaseURL,
		"FEATURE_STORE":                 "memory",
		"INERTIA_SSR":                   "false",
		"MAIL_MAILER":                   "log",
		"OTEL_SDK_DISABLED":             "true",
		"QUEUE_CONNECTION":              "sync",
		"SEARCH_ENGINE":                 "database",
		"SESSION_DRIVER":                "memory",
		"SMS_SENDER":                    "log",
		"WORKFLOW_STORE":                "memory",
		"API_FAILED_REQUEST_RATE_LIMIT": "0",
	}
}

// a00Doer is the part of the test client the replay needs.
type a00Doer interface {
	Do(*http.Request) *webtest.Response
}

// A00Replay sends one recorded request to the Go router and returns a readable
// diff of the response, or "" when it matches PHP.
func A00Replay(t testing.TB, client a00Doer, testCase A00Case, normalizer A00Normalizer) string {
	t.Helper()

	target := testCase.Request.Path
	if testCase.Request.Query != "" {
		target += "?" + testCase.Request.Query
	}

	var body io.Reader
	if testCase.Request.Body != nil {
		body = strings.NewReader(*testCase.Request.Body)
	}
	request := httptest.NewRequest(testCase.Request.Method, target, body)
	for name, value := range testCase.Request.Headers {
		request.Header.Set(name, value)
	}

	response := client.Do(request)

	problems := make([]string, 0, 4)
	if response.Status != testCase.Response.Status {
		problems = append(problems, fmt.Sprintf("status: expected %d, got %d", testCase.Response.Status, response.Status))
	}

	expected, err := normalizer.A00Expected(testCase.Response.BodyFormat, testCase.Response.Body)
	if err != nil {
		t.Fatalf("%s: the recorded response does not decode: %v", A00CaseFile(testCase.Area, testCase.Sequence, testCase.Name), err)
	}
	actual, err := normalizer.A00Actual(testCase.Response.BodyFormat, []byte(response.Body))
	if err != nil {
		t.Fatalf("%s: the Go response does not decode: %v\n%s", A00CaseFile(testCase.Area, testCase.Sequence, testCase.Name), err, response.Body)
	}
	problems = append(problems, A00Diff(expected, actual)...)

	if len(problems) == 0 {
		return ""
	}

	return "response differs from PHP:\n  " + strings.Join(problems, "\n  ")
}

// a00ValidName reports whether name is a safe area, database, or table name.
func a00ValidName(name string) bool {
	if name == "" {
		return false
	}
	for index, char := range name {
		switch {
		case char >= 'a' && char <= 'z', char >= '0' && char <= '9', char == '_':
			continue
		case index > 0 && char == '-':
			continue
		}

		return false
	}

	return true
}

// a00WithEnv returns env with updates applied, replacing a variable that is
// already there instead of adding a second definition with the same name.
func a00WithEnv(env []string, updates map[string]string) []string {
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
