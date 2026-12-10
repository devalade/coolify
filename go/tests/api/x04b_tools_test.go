package api_test

// X-04b: the MCP tool cases recorded from PHP replay on Go. The MCP transport
// wraps each tool answer in a JSON string, so this replay decodes that string
// and compares the payload structurally: the key order of a JSON object is not
// part of the contract, its content is.

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/tests/api"
)

var x04bTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?$`)

var x04bGeneratedID = regexp.MustCompile(`^[a-z0-9]{24}$`)

var x04bAbsoluteURL = regexp.MustCompile(`^https?://[^/]+(/.*)$`)

// TestX04bMcpCasesReplayOnGo is the X-04b gate: every tool recorded through
// POST /mcp on PHP answers the same payload on Go.
func TestX04bMcpCasesReplayOnGo(t *testing.T) {
	cases := x04bCases(t)
	if len(cases) == 0 {
		t.Fatal("the X-04b cases are missing")
	}

	databaseURL := api.A00Seed(t, "x04b")
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(api.A00Env(databaseURL)))

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			request := httptest.NewRequest(testCase.Request.Method, testCase.Request.Path, strings.NewReader(x04bBody(testCase.Request.Body)))
			for name, value := range testCase.Request.Headers {
				request.Header.Set(name, value)
			}

			response := client.Do(request)
			if response.Status != testCase.Response.Status {
				t.Fatalf("status: expected %d, got %d\n%s", testCase.Response.Status, response.Status, response.Body)
			}

			expected, err := x04bPayload(testCase.Response.Body)
			if err != nil {
				t.Fatalf("the recorded answer does not decode: %v", err)
			}
			actual, err := x04bPayload(json.RawMessage(response.Body))
			if err != nil {
				t.Fatalf("the Go answer does not decode: %v\n%s", err, response.Body)
			}

			if expected.IsError != actual.IsError {
				t.Fatalf("isError: expected %t, got %t\nexpected text: %s\nactual text: %s", expected.IsError, actual.IsError, expected.Text, actual.Text)
			}
			if expected.Payload == nil || actual.Payload == nil {
				if expected.Text != actual.Text {
					t.Fatalf("text: expected %q, got %q", expected.Text, actual.Text)
				}

				return
			}

			expectedPayload := x04bNormalize(expected.Payload)
			actualPayload := x04bNormalize(actual.Payload)
			if diff := api.A00Diff(expectedPayload, actualPayload); len(diff) > 0 {
				t.Fatalf("the tool payload differs from PHP:\n  %s", strings.Join(diff, "\n  "))
			}
		})
	}
}

type x04bAnswer struct {
	IsError bool
	Text    string
	Payload any
}

// x04bPayload reads the MCP result text of one JSON-RPC answer and decodes it
// when the tool returned data.
func x04bPayload(body json.RawMessage) (x04bAnswer, error) {
	answer := x04bAnswer{}
	envelope := struct {
		Result struct {
			IsError *bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}{}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return answer, err
	}
	if len(envelope.Result.Content) == 0 {
		return answer, fmt.Errorf("the answer has no content")
	}

	answer.Text = envelope.Result.Content[0].Text
	answer.IsError = envelope.Result.IsError != nil && *envelope.Result.IsError
	if answer.IsError {
		return answer, nil
	}

	var payload any
	decoder := json.NewDecoder(strings.NewReader(answer.Text))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		return answer, nil
	}
	answer.Payload = payload

	return answer, nil
}

// x04bNormalize replaces the timestamps of a payload with a marker.
func x04bNormalize(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, inner := range typed {
			out[key] = x04bNormalize(inner)
		}

		return out
	case []any:
		out := make([]any, len(typed))
		for index, inner := range typed {
			out[index] = x04bNormalize(inner)
		}

		return out
	case string:
		if x04bTimestamp.MatchString(typed) {
			return "<timestamp>"
		}
		if x04bGeneratedID.MatchString(typed) {
			return "<generated-id>"
		}
		if match := x04bAbsoluteURL.FindStringSubmatch(typed); match != nil {
			return "<host>" + match[1]
		}

		return typed
	}

	return value
}

func x04bBody(body *string) string {
	if body == nil {
		return ""
	}

	return *body
}

// x04bCases reads the recorded cases of task X-04b in sequence order.
func x04bCases(t *testing.T) []api.A00Case {
	t.Helper()

	directory := filepath.Join("testdata", "x04b", "cases")
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Skipf("the X-04b cases are missing: %v", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	cases := make([]api.A00Case, 0, len(names))
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			t.Fatal(err)
		}
		var testCase api.A00Case
		if err := json.Unmarshal(raw, &testCase); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		cases = append(cases, testCase)
	}

	return cases
}
