package api

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

// A20NormalizerFromFile loads normalization rules from path, in the same
// format as tests/Fixtures/api/<area>/normalize.json. The canvas area keeps its
// fixtures under tests/Fixtures/canvas, so it cannot use A00NormalizerFor, which
// resolves paths under tests/Fixtures/api.
func A20NormalizerFromFile(t testing.TB, path string) A00Normalizer {
	t.Helper()

	normalizer := A00Normalizer{keys: map[string]bool{}}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	var file a00NormalizeFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	for _, key := range file.Keys {
		normalizer.keys[key] = true
	}
	for _, pattern := range file.Patterns {
		expression, err := regexp.Compile(pattern.Pattern)
		if err != nil {
			t.Fatalf("%s: invalid pattern %q: %v", path, pattern.Pattern, err)
		}
		normalizer.patterns = append(normalizer.patterns, a00Pattern{expression: expression, replacement: pattern.Replacement})
	}

	return normalizer
}
