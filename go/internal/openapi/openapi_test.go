package openapi_test

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.laravel.com/routing"

	"app/internal/openapi"
	"app/routes"
)

// specPath is the committed PHP document at the repository root.
const specPath = "../../../openapi.json"

func goOperations() []openapi.Operation {
	router := routing.New().Prefix("/api")
	routes.API(router, nil)
	return openapi.FromRoutes(router.Routes())
}

// knownDifferences reads testdata/known_differences.txt: one "kind METHOD
// /path" per line, then " # reason". The file is the list of routes that the
// two sides still disagree on; the gate fails when a difference appears that
// is not listed, and when a listed one is gone.
func knownDifferences(t *testing.T) map[string]string {
	t.Helper()
	file, err := os.Open("testdata/known_differences.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	known := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry, reason, _ := strings.Cut(line, " # ")
		known[strings.TrimSpace(entry)] = reason
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return known
}

// TestRouteParity is the A-21 gate: every Go API route is in the PHP spec,
// every spec operation has a Go route, and path parameters carry the same
// names. OPENAPI_REPORT=1 prints every difference, listed or not.
func TestRouteParity(t *testing.T) {
	spec, err := openapi.LoadSpec(specPath)
	if err != nil {
		t.Fatal(err)
	}
	specOps, err := spec.Operations()
	if err != nil {
		t.Fatal(err)
	}
	diffs := openapi.Compare(goOperations(), specOps)
	known := knownDifferences(t)

	if os.Getenv("OPENAPI_REPORT") != "" {
		for _, d := range diffs {
			t.Logf("%s  # %s", d, d.Detail)
		}
	}

	seen := map[string]bool{}
	for _, d := range diffs {
		seen[d.String()] = true
		if _, ok := known[d.String()]; !ok {
			t.Errorf("new difference: %s (%s). Fix the Go route or the spec, or list it in testdata/known_differences.txt with a reason", d, d.Detail)
		}
	}
	for entry := range known {
		if !seen[entry] {
			t.Errorf("known difference is gone, remove it from testdata/known_differences.txt: %s", entry)
		}
	}
}

// TestWriteDocument writes the document the Go router can state by itself to
// the file named by OPENAPI_OUT, for example
// OPENAPI_OUT=/tmp/openapi.go.json go test ./internal/openapi -run WriteDocument.
func TestWriteDocument(t *testing.T) {
	out := os.Getenv("OPENAPI_OUT")
	if out == "" {
		t.Skip("set OPENAPI_OUT to write the Go document")
	}
	raw, err := json.MarshalIndent(openapi.Document(goOperations()), "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Clean(out), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCompareNamesAndShapes(t *testing.T) {
	goOps := []openapi.Operation{
		{Method: "GET", Path: "/a/{id}", PathParams: []string{"id"}},
		{Method: "GET", Path: "/only-go"},
	}
	specOps := []openapi.Operation{
		{Method: "GET", Path: "/a/{uuid}", PathParams: []string{"uuid"}},
		{Method: "POST", Path: "/only-spec"},
	}
	var got []string
	for _, d := range openapi.Compare(goOps, specOps) {
		got = append(got, d.String())
	}
	want := []string{"go-only GET /only-go", "param-names GET /a/{id}", "spec-only POST /only-spec"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("differences = %v, want %v", got, want)
	}
}
