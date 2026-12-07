package parser

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"testing"

	"go.yaml.in/yaml/v3"
)

// Mismatch is one value that differs between the recorded snapshot and the parser output.
type Mismatch struct {
	// Path locates the value, for example 1_deploy.compose.services.web.image or files[2].content.
	Path string
	// Expected is the recorded value, or <missing> when only the parser output has the key.
	Expected any
	// Actual is the parser output, or <missing> when the snapshot has a key the output lacks.
	Actual any
}

// String renders the mismatch for a test failure.
func (m Mismatch) String() string {
	return fmt.Sprintf("%s: recorded %s, parsed %s", m.Path, formatValue(m.Expected), formatValue(m.Actual))
}

type missing struct{}

func (missing) String() string { return "<missing>" }

// Canonical turns a snapshot built from structs or maps into the plain tree that Load returns,
// so both sides of a comparison have the same Go types.
func Canonical(value any) (any, error) {
	raw, err := yaml.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}

	var tree any
	if err := yaml.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("decode snapshot: %w", err)
	}

	return tree, nil
}

// Compare canonicalizes actual, normalizes it, and diffs it against the recorded snapshot.
// n may be nil when no values need normalizing.
func (f *Fixture) Compare(actual any, n *Normalizer) ([]Mismatch, error) {
	if f.Expected == nil {
		return nil, fmt.Errorf("case %q has no recorded snapshot at %s", f.Name, f.ExpectedPath)
	}

	tree, err := Canonical(actual)
	if err != nil {
		return nil, fmt.Errorf("canonicalize parser output of case %q: %w", f.Name, err)
	}

	return Diff(f.Expected, n.Apply(tree)), nil
}

// AssertMatches fails the test with the first differences when actual does not match the
// recorded snapshot. n may be nil.
func (f *Fixture) AssertMatches(t testing.TB, actual any, n *Normalizer) {
	t.Helper()

	mismatches, err := f.Compare(actual, n)
	if err != nil {
		t.Fatalf("compare case %q: %v", f.Name, err)
	}

	const show = 20
	for i, mismatch := range mismatches {
		if i == show {
			t.Errorf("case %q: %d more differences not shown", f.Name, len(mismatches)-show)
			break
		}
		t.Errorf("case %q: %s", f.Name, mismatch)
	}
}

// Diff returns every value that differs, in a stable order: maps by key, lists by index.
func Diff(expected, actual any) []Mismatch {
	var mismatches []Mismatch
	diff("", expected, actual, &mismatches)

	return mismatches
}

func diff(path string, expected, actual any, mismatches *[]Mismatch) {
	switch want := expected.(type) {
	case map[string]any:
		got, ok := actual.(map[string]any)
		if !ok {
			*mismatches = append(*mismatches, Mismatch{Path: path, Expected: expected, Actual: actual})
			return
		}

		for _, key := range unionKeys(want, got) {
			wantValue, hasWant := want[key]
			gotValue, hasGot := got[key]
			at := join(path, key)
			switch {
			case !hasWant:
				*mismatches = append(*mismatches, Mismatch{Path: at, Expected: missing{}, Actual: gotValue})
			case !hasGot:
				*mismatches = append(*mismatches, Mismatch{Path: at, Expected: wantValue, Actual: missing{}})
			default:
				diff(at, wantValue, gotValue, mismatches)
			}
		}
	case []any:
		got, ok := actual.([]any)
		if !ok {
			*mismatches = append(*mismatches, Mismatch{Path: path, Expected: expected, Actual: actual})
			return
		}

		shared := len(want)
		if len(got) < shared {
			shared = len(got)
		}
		for i := range shared {
			diff(fmt.Sprintf("%s[%d]", path, i), want[i], got[i], mismatches)
		}
		for i := shared; i < len(want); i++ {
			*mismatches = append(*mismatches, Mismatch{Path: fmt.Sprintf("%s[%d]", path, i), Expected: want[i], Actual: missing{}})
		}
		for i := shared; i < len(got); i++ {
			*mismatches = append(*mismatches, Mismatch{Path: fmt.Sprintf("%s[%d]", path, i), Expected: missing{}, Actual: got[i]})
		}
	default:
		if !equalScalar(expected, actual) {
			*mismatches = append(*mismatches, Mismatch{Path: path, Expected: expected, Actual: actual})
		}
	}
}

func unionKeys(a, b map[string]any) []string {
	keys := make([]string, 0, len(a)+len(b))
	for key := range a {
		keys = append(keys, key)
	}
	for key := range b {
		if _, exists := a[key]; !exists {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)

	return keys
}

func join(path, key string) string {
	if path == "" {
		return key
	}

	return path + "." + key
}

// equalScalar treats the number types YAML and Go code produce as equal when their value is.
func equalScalar(expected, actual any) bool {
	if expected == nil || actual == nil {
		return expected == nil && actual == nil
	}

	want, hasWant := number(expected)
	got, hasGot := number(actual)
	if hasWant && hasGot {
		return want == got
	}

	return reflect.DeepEqual(expected, actual)
}

func number(value any) (float64, bool) {
	switch n := value.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	default:
		return 0, false
	}
}

func formatValue(value any) string {
	var text string
	switch v := value.(type) {
	case nil:
		return "null"
	case string:
		text = strconv.Quote(v)
	case missing:
		return v.String()
	default:
		text = fmt.Sprint(v)
	}

	const limit = 160
	if len(text) > limit {
		return text[:limit] + "..."
	}

	return text
}
