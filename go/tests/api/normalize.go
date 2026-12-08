package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"testing"
)

// A00Normalizer rewrites the volatile parts of a response before a case is
// compared, so a timestamp or a generated id does not fail a replay. The same
// rules apply to the recorded PHP response and the live Go response, which is
// why cases keep the raw bytes PHP sent and are normalized only at comparison
// time.
type A00Normalizer struct {
	keys     map[string]bool
	patterns []a00Pattern
}

type a00Pattern struct {
	expression  *regexp.Regexp
	replacement string
}

// a00Timestamp matches a serialized timestamp, with or without a timezone and
// microseconds, which PHP and Go format differently.
var a00Timestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?$`)

type a00NormalizeFile struct {
	Keys     []string `json:"keys"`
	Patterns []struct {
		Pattern     string `json:"pattern"`
		Replacement string `json:"replacement"`
	} `json:"patterns"`
}

// A00NormalizerFor loads the default rules of an area plus the optional
// tests/Fixtures/api/<area>/normalize.json:
//
//	{
//	  "keys": ["uuid", "token"],
//	  "patterns": [{"pattern": "^job-[0-9]+$", "replacement": "<job>"}]
//	}
//
// A key in "keys" replaces the whole value with <volatile> wherever it appears.
// A pattern rewrites a string value.
func A00NormalizerFor(t testing.TB, area string) A00Normalizer {
	t.Helper()

	normalizer := A00Normalizer{keys: map[string]bool{}}
	directory, err := A00AreaDir(area)
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(filepath.Join(directory, "normalize.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return normalizer
		}
		t.Fatalf("read the normalizer of %s: %v", area, err)
	}

	var file a00NormalizeFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("%s/normalize.json: %v", area, err)
	}
	for _, key := range file.Keys {
		normalizer.keys[key] = true
	}
	for _, pattern := range file.Patterns {
		expression, err := regexp.Compile(pattern.Pattern)
		if err != nil {
			t.Fatalf("%s/normalize.json: invalid pattern %q: %v", area, pattern.Pattern, err)
		}
		normalizer.patterns = append(normalizer.patterns, a00Pattern{expression: expression, replacement: pattern.Replacement})
	}

	return normalizer
}

// A00Expected normalizes the recorded PHP body.
func (n A00Normalizer) A00Expected(format string, raw json.RawMessage) (any, error) {
	if format == "text" {
		var body string
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, err
		}

		return n.a00Value(body), nil
	}

	value, err := a00DecodeJSON(raw)
	if err != nil {
		return nil, err
	}

	return n.a00Value(value), nil
}

// A00Actual normalizes the body the Go router returned.
func (n A00Normalizer) A00Actual(format string, body []byte) (any, error) {
	if format == "text" {
		return n.a00Value(string(body)), nil
	}
	value, err := a00DecodeJSON(body)
	if err != nil {
		return nil, err
	}

	return n.a00Value(value), nil
}

func (n A00Normalizer) a00Value(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if n.keys[key] {
				typed[key] = "<volatile>"
				continue
			}
			typed[key] = n.a00Value(child)
		}

		return typed
	case []any:
		for index := range typed {
			typed[index] = n.a00Value(typed[index])
		}

		return typed
	case string:
		if a00Timestamp.MatchString(typed) {
			return "<timestamp>"
		}
		for _, pattern := range n.patterns {
			if pattern.expression.MatchString(typed) {
				return pattern.expression.ReplaceAllString(typed, pattern.replacement)
			}
		}

		return typed
	}

	return value
}

func a00DecodeJSON(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("trailing data after the JSON body")
	}

	return value, nil
}

// A00Diff compares the expected and actual bodies and returns one readable line
// per difference, with the path inside the body.
func A00Diff(expected, actual any) []string {
	differ := &a00Differ{}
	differ.compare("body", expected, actual)

	const limit = 20
	if len(differ.problems) > limit {
		extra := len(differ.problems) - limit
		differ.problems = differ.problems[:limit]
		differ.problems = append(differ.problems, fmt.Sprintf("... %d more differences", extra))
	}

	return differ.problems
}

type a00Differ struct {
	problems []string
}

func (d *a00Differ) compare(path string, expected, actual any) {
	switch want := expected.(type) {
	case map[string]any:
		got, ok := actual.(map[string]any)
		if !ok {
			d.mismatch(path, expected, actual)

			return
		}
		keys := make([]string, 0, len(want))
		for key := range want {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			value, found := got[key]
			if !found {
				d.problems = append(d.problems, fmt.Sprintf("%s: missing from the Go response (PHP sent %s)", a00Path(path, key), a00Render(want[key])))
				continue
			}
			d.compare(a00Path(path, key), want[key], value)
		}
		extra := make([]string, 0)
		for key := range got {
			if _, found := want[key]; !found {
				extra = append(extra, key)
			}
		}
		sort.Strings(extra)
		for _, key := range extra {
			d.problems = append(d.problems, fmt.Sprintf("%s: only in the Go response (%s)", a00Path(path, key), a00Render(got[key])))
		}
	case []any:
		got, ok := actual.([]any)
		if !ok {
			d.mismatch(path, expected, actual)

			return
		}
		if len(want) != len(got) {
			d.problems = append(d.problems, fmt.Sprintf("%s: expected %d entries, got %d", path, len(want), len(got)))
		}
		for index := 0; index < len(want) && index < len(got); index++ {
			d.compare(fmt.Sprintf("%s[%d]", path, index), want[index], got[index])
		}
	case nil:
		if actual != nil {
			d.mismatch(path, expected, actual)
		}
	default:
		if !a00EqualScalar(want, actual) {
			d.mismatch(path, expected, actual)
		}
	}
}

func (d *a00Differ) mismatch(path string, expected, actual any) {
	d.problems = append(d.problems, fmt.Sprintf("%s: expected %s, got %s", path, a00Render(expected), a00Render(actual)))
}

func a00EqualScalar(expected, actual any) bool {
	switch want := expected.(type) {
	case json.Number:
		got, ok := actual.(json.Number)

		return ok && want.String() == got.String()
	case string:
		got, ok := actual.(string)

		return ok && want == got
	case bool:
		got, ok := actual.(bool)

		return ok && want == got
	}

	return false
}

func a00Path(parent, key string) string {
	return parent + "." + key
}

func a00Render(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case string:
		return strconv.Quote(typed)
	case json.Number:
		return typed.String()
	case bool:
		return strconv.FormatBool(typed)
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	if len(encoded) > 120 {
		return string(encoded[:117]) + "..."
	}

	return string(encoded)
}
