package golden

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// AssertMatchesExpected compares the document with expected/<case>.yaml next to the fixtures.
//
// exact (the default): the YAML text of the whole document. semantic: YAML and JSON files parsed,
// one line per difference (for a stack that writes the same files with other quoting or key order).
// Select it with `compare: semantic` in the fixture or GOLDEN_COMPARE=semantic.
//
// UPDATE_GOLDEN_SNAPSHOTS=1 writes the expected file. A missing expected file is written locally and
// fails in CI.
func AssertMatchesExpected(t testing.TB, document Document, area, caseName, mode string) {
	t.Helper()

	actual, err := Dump(document.Value())
	if err != nil {
		t.Fatalf("golden %s/%s: %v", area, caseName, err)
	}
	directory, err := FixtureDir(area)
	if err != nil {
		t.Fatalf("golden %s/%s: %v", area, caseName, err)
	}
	path := filepath.Join(directory, "expected", caseName+".yaml")

	expected, readErr := os.ReadFile(path)
	update := os.Getenv("UPDATE_GOLDEN_SNAPSHOTS") != ""
	switch {
	case update || errors.Is(readErr, fs.ErrNotExist):
		if !update && os.Getenv("CI") != "" {
			t.Fatalf("golden %s/%s: missing %s; run UPDATE_GOLDEN_SNAPSHOTS=1 and commit it", area, caseName, path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("golden %s/%s: %v", area, caseName, err)
		}
		if err := os.WriteFile(path, []byte(actual), 0o644); err != nil {
			t.Fatalf("golden %s/%s: %v", area, caseName, err)
		}
		t.Logf("golden %s/%s: wrote %s", area, caseName, path)
		expected = []byte(actual)
	case readErr != nil:
		t.Fatalf("golden %s/%s: %v", area, caseName, readErr)
	}

	if compare := os.Getenv("GOLDEN_COMPARE"); compare != "" {
		mode = compare
	}
	differences, err := compareTranscript(expected, actual, mode)
	if err != nil {
		t.Fatalf("golden %s/%s: %v", area, caseName, err)
	}
	if len(differences) > 0 {
		t.Fatalf("golden %s/%s: transcript differs from %s\n%s", area, caseName, path, strings.Join(differences, "\n"))
	}
}

// compareTranscript compares the committed transcript (or the document that the PHP app produced)
// with the actual one. An empty result means they match.
func compareTranscript(expected []byte, actual, mode string) ([]string, error) {
	if mode == "semantic" {
		expectedValue, err := Parse(expected)
		if err != nil {
			return nil, fmt.Errorf("parse the expected transcript: %w", err)
		}
		actualValue, err := Parse([]byte(actual))
		if err != nil {
			return nil, fmt.Errorf("parse the transcript: %w", err)
		}

		return SemanticDifferences(expectedValue, actualValue), nil
	}

	if string(expected) == actual {
		return nil, nil
	}

	return []string{describeTextDiff(string(expected), actual)}, nil
}

// SemanticDifferences compares two parsed golden documents. Files that end in .yml, .yaml or .json are
// parsed, so quoting, indentation and key order do not count. Lists keep their order.
func SemanticDifferences(expected, actual any) []string {
	expectedMap, expectedIsMap := expected.(Map)
	actualMap, actualIsMap := actual.(Map)
	if !expectedIsMap || !actualIsMap {
		return compareValues("document", expected, actual)
	}

	differences := []string{}
	for _, key := range unionKeys(expectedMap, actualMap) {
		expectedValue, hasExpected := expectedMap.Get(key)
		if !hasExpected {
			expectedValue = missing
		}
		actualValue, hasActual := actualMap.Get(key)
		if !hasActual {
			actualValue = missing
		}

		if key == "files" {
			expectedFiles, _ := expectedValue.(Map)
			actualFiles, _ := actualValue.(Map)
			for _, path := range unionKeys(expectedFiles, actualFiles) {
				expectedContent, hasExpected := expectedFiles.Get(path)
				if !hasExpected {
					expectedContent = missing
				}
				actualContent, hasActual := actualFiles.Get(path)
				if !hasActual {
					actualContent = missing
				}
				differences = append(differences, compareValues(
					"files["+path+"]",
					parseFileContent(path, expectedContent),
					parseFileContent(path, actualContent),
				)...)
			}

			continue
		}

		differences = append(differences, compareValues(key, expectedValue, actualValue)...)
	}

	return differences
}

// missingValue marks a key that one side does not have.
type missingValue struct{}

var missing = missingValue{}

func unionKeys(expected, actual Map) []string {
	seen := make(map[string]bool, len(expected)+len(actual))
	keys := make([]string, 0, len(expected)+len(actual))
	for _, mapping := range []Map{expected, actual} {
		for _, pair := range mapping {
			if !seen[pair.Key] {
				seen[pair.Key] = true
				keys = append(keys, pair.Key)
			}
		}
	}

	return keys
}

func parseFileContent(path string, content any) any {
	text, isText := content.(string)
	if !isText {
		return content
	}
	switch {
	case strings.HasSuffix(path, ".json"):
		var value any
		if err := json.Unmarshal([]byte(text), &value); err != nil {
			return content
		}

		return value
	case strings.HasSuffix(path, ".yml"), strings.HasSuffix(path, ".yaml"):
		value, err := Parse([]byte(text))
		if err != nil {
			return content
		}

		return value
	}

	return content
}

func compareValues(key string, expected, actual any) []string {
	if expectedMap, expectedIsMap := expected.(Map); expectedIsMap {
		if actualMap, actualIsMap := actual.(Map); actualIsMap {
			differences := []string{}
			for _, child := range unionKeys(expectedMap, actualMap) {
				expectedValue, ok := expectedMap.Get(child)
				if !ok {
					expectedValue = missing
				}
				actualValue, ok := actualMap.Get(child)
				if !ok {
					actualValue = missing
				}
				differences = append(differences, compareValues(key+"."+child, expectedValue, actualValue)...)
			}

			return differences
		}
	}

	if expectedList, expectedIsList := expected.([]any); expectedIsList {
		if actualList, actualIsList := actual.([]any); actualIsList {
			differences := []string{}
			for i := 0; i < len(expectedList) || i < len(actualList); i++ {
				expectedValue := any(missing)
				if i < len(expectedList) {
					expectedValue = expectedList[i]
				}
				actualValue := any(missing)
				if i < len(actualList) {
					actualValue = actualList[i]
				}
				differences = append(differences, compareValues(key+"."+strconv.Itoa(i), expectedValue, actualValue)...)
			}

			return differences
		}
	}

	// Scalars compare by value as text: a new stack may write 5432 or '5432'.
	if isScalar(expected) && isScalar(actual) && scalarText(expected) == scalarText(actual) {
		return nil
	}
	if reflect.DeepEqual(expected, actual) {
		return nil
	}

	return []string{fmt.Sprintf("%s: expected %s, got %s", key, show(expected), show(actual))}
}

func isScalar(value any) bool {
	switch value.(type) {
	case bool, int, int64, float64, string:
		return true
	}

	return false
}

// scalarText mirrors PHP's (string) cast: true is "1" and false is "".
func scalarText(value any) string {
	switch typed := value.(type) {
	case bool:
		if typed {
			return "1"
		}

		return ""
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'g', -1, 64)
	case string:
		return typed
	}

	return fmt.Sprint(value)
}

func show(value any) string {
	if _, isMissing := value.(missingValue); isMissing {
		return "(missing)"
	}

	var builder strings.Builder
	encoder := json.NewEncoder(&builder)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(jsonValue(value)); err != nil {
		return fmt.Sprintf("%v", value)
	}

	return strings.TrimSuffix(builder.String(), "\n")
}

func jsonValue(value any) any {
	switch typed := value.(type) {
	case Map:
		mapping := make(map[string]any, len(typed))
		for _, pair := range typed {
			mapping[pair.Key] = jsonValue(pair.Value)
		}

		return mapping
	case []any:
		list := make([]any, len(typed))
		for i, item := range typed {
			list[i] = jsonValue(item)
		}

		return list
	}

	return value
}

// describeTextDiff points at the first line that differs, with three lines of context.
func describeTextDiff(expected, actual string) string {
	expectedLines := strings.Split(expected, "\n")
	actualLines := strings.Split(actual, "\n")
	differing := 0
	for differing < len(expectedLines) && differing < len(actualLines) && expectedLines[differing] == actualLines[differing] {
		differing++
	}

	var out strings.Builder
	fmt.Fprintf(&out, "first difference at line %d (expected %d lines, got %d)\n", differing+1, len(expectedLines), len(actualLines))
	for i := max(differing-3, 0); i < differing; i++ {
		fmt.Fprintf(&out, "  %s\n", expectedLines[i])
	}
	fmt.Fprintf(&out, "- %s\n", lineAt(expectedLines, differing))
	fmt.Fprintf(&out, "+ %s", lineAt(actualLines, differing))

	return out.String()
}

func lineAt(lines []string, index int) string {
	if index < len(lines) {
		return lines[index]
	}

	return "(end of file)"
}
