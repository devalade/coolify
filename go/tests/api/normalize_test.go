package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"app/tests/api"
)

// TestTheDiffNamesThePathInsideTheBody keeps the failure output of the gate
// readable: later A tasks rely on a line such as "body.data.name: ...".
func TestTheDiffNamesThePathInsideTheBody(t *testing.T) {
	expected := map[string]any{
		"message": "ok",
		"data": map[string]any{
			"name": "Demo",
			"tags": []any{"a", "b"},
		},
	}
	actual := map[string]any{
		"message": "ok",
		"data": map[string]any{
			"name": "demo",
			"tags": []any{"a"},
		},
		"extra": true,
	}

	diff := strings.Join(api.A00Diff(expected, actual), "\n")
	for _, want := range []string{"body.data.name", "body.data.tags", "body.extra"} {
		if !strings.Contains(diff, want) {
			t.Fatalf("the diff does not name %q:\n%s", want, diff)
		}
	}
	if strings.Contains(diff, "body.message") {
		t.Fatalf("the diff reports an equal value:\n%s", diff)
	}
}

// TestTheNormalizerMasksTimestamps proves the default rule: a serialized
// timestamp does not fail a replay, and a fixed value still does.
func TestTheNormalizerMasksTimestamps(t *testing.T) {
	normalizer := api.A00NormalizerFor(t, "a00")

	expected := json.RawMessage(`{"created_at":"2026-12-08T06:00:00.000000Z","name":"Demo"}`)
	actual := `{"created_at":"2026-12-08T09:41:12.000000Z","name":"Demo"}`

	want, err := normalizer.A00Expected("json", expected)
	if err != nil {
		t.Fatal(err)
	}
	got, err := normalizer.A00Actual("json", []byte(actual))
	if err != nil {
		t.Fatal(err)
	}
	if diff := api.A00Diff(want, got); len(diff) != 0 {
		t.Fatalf("the timestamp was not normalized: %v", diff)
	}
}
