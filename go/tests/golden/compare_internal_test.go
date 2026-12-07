package golden

import (
	"strings"
	"testing"
)

func TestCompareTranscriptInExactModePointsAtTheFirstDifference(t *testing.T) {
	expected := []byte("operation: database.start\ncalls: []\n")
	if differences, err := compareTranscript(expected, string(expected), ""); err != nil || len(differences) > 0 {
		t.Fatalf("identical transcripts must match, got %v (err %v)", differences, err)
	}

	actual := "operation: database.start\ncalls:\n  - via: batch\n"
	differences, err := compareTranscript(expected, actual, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(differences) != 1 || !strings.Contains(differences[0], "first difference at line 2") {
		t.Fatalf("exact mode must report the first differing line, got %v", differences)
	}
}

func TestCompareTranscriptInSemanticModeIgnoresQuotingAndKeyOrder(t *testing.T) {
	expected := []byte("operation: database.start\ncalls:\n  - via: batch\n    host: h\nfiles:\n  'h:/a.yml': \"a: '1'\\n\"\n")
	actual := "calls:\n  - host: h\n    via: batch\nfiles:\n  'h:/a.yml': |\n    a: 1\noperation: database.start\n"

	differences, err := compareTranscript(expected, actual, "semantic")
	if err != nil {
		t.Fatal(err)
	}
	if len(differences) > 0 {
		t.Fatalf("semantic mode must not report quoting or key order, got %v", differences)
	}
}

func TestSemanticDifferencesReportsValuesAndMissingKeys(t *testing.T) {
	expected := Map{
		{Key: "operation", Value: "database.start"},
		{Key: "error", Value: nil},
		{Key: "http", Value: []any{Map{{Key: "method", Value: "GET"}}}},
	}
	actual := Map{
		{Key: "operation", Value: "application.deploy"},
		{Key: "http", Value: []any{Map{{Key: "method", Value: "POST"}}}},
	}

	differences := SemanticDifferences(expected, actual)
	joined := strings.Join(differences, "\n")
	for _, want := range []string{
		`operation: expected "database.start", got "application.deploy"`,
		"error: expected null, got (missing)",
		`http.0.method: expected "GET", got "POST"`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("differences are missing %q:\n%s", want, joined)
		}
	}
}

func TestSemanticDifferencesComparesFilesAsDocuments(t *testing.T) {
	expected := Map{{Key: "files", Value: Map{{Key: "h:/a.yaml", Value: "a: 1\n"}}}}
	actual := Map{{Key: "files", Value: Map{{Key: "h:/a.yaml", Value: "a: 2\n"}}}}

	differences := SemanticDifferences(expected, actual)
	if len(differences) != 1 || !strings.Contains(differences[0], "files[h:/a.yaml].a: expected 1, got 2") {
		t.Fatalf("a nested file value must be reported by its path and key, got %v", differences)
	}
}
