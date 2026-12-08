package githubrunner

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/crypt"

	"app/internal/git"
	"app/models"
)

// e22Exchange is one GitHub request that PHP sent and the answer it got.
type e22Exchange struct {
	Method       string `json:"method"`
	URL          string `json:"url"`
	Body         string `json:"body"`
	Status       int    `json:"status"`
	ResponseBody string `json:"response_body"`
}

// e22APICase is one recorded GithubRunnerApi scenario.
type e22APICase struct {
	Name      string          `json:"name"`
	Exchanges []e22Exchange   `json:"exchanges"`
	Result    json.RawMessage `json:"result"`
	Error     *string         `json:"error"`
}

// e22Transport serves the recorded answers and fails on a request the fixture
// does not hold, so the port cannot send fewer or more calls than PHP.
type e22Transport struct {
	t         *testing.T
	exchanges []e22Exchange
	index     int
}

func (r *e22Transport) RoundTrip(request *http.Request) (*http.Response, error) {
	r.t.Helper()

	if r.index >= len(r.exchanges) {
		r.t.Fatalf("request %d is not recorded: %s %s", r.index+1, request.Method, request.URL)
	}
	exchange := r.exchanges[r.index]
	r.index++

	if request.Method != exchange.Method {
		r.t.Fatalf("request %d method = %s, PHP sent %s", r.index, request.Method, exchange.Method)
	}
	if request.URL.String() != exchange.URL {
		r.t.Fatalf("request %d url = %s, PHP sent %s", r.index, request.URL, exchange.URL)
	}

	body := ""
	if request.Body != nil {
		payload, err := io.ReadAll(request.Body)
		if err != nil {
			r.t.Fatalf("read request %d body: %v", r.index, err)
		}
		body = string(payload)
	}
	if body != exchange.Body {
		r.t.Fatalf("request %d body = %q, PHP sent %q", r.index, body, exchange.Body)
	}

	return &http.Response{
		StatusCode: exchange.Status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(exchange.ResponseBody)),
		Request:    request,
	}, nil
}

func (r *e22Transport) assertDone() {
	r.t.Helper()

	if r.index != len(r.exchanges) {
		r.t.Fatalf("the port sent %d requests, PHP sent %d", r.index, len(r.exchanges))
	}
}

// TestE22GitHubAPIMatchesPhp is the gate for the runner API: the same requests,
// the same results, and the same errors as the PHP GithubRunnerApi.
func TestE22GitHubAPIMatchesPhp(t *testing.T) {
	contents, err := os.ReadFile(filepath.Join("testdata", "e22", "api.json"))
	if err != nil {
		t.Fatalf("read the recorded API: %v", err)
	}
	var cases []e22APICase
	if err := json.Unmarshal(contents, &cases); err != nil {
		t.Fatalf("decode the recorded API: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("the fixture has no case")
	}

	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.Name, func(t *testing.T) {
			transport := &e22Transport{t: t, exchanges: testCase.Exchanges}
			api := e22API(t, transport)

			result, callErr := e22Call(t, api, testCase.Name)
			transport.assertDone()

			e22AssertResult(t, testCase.Name, testCase.Result, result)
			e22AssertError(t, testCase.Error, callErr)
		})
	}
}

func e22API(t *testing.T, transport http.RoundTripper) *API {
	t.Helper()

	app := &models.GithubApp{
		UUID:           "e22app0000000000000001",
		Name:           "Acme Runner",
		Organization:   e22String("acme"),
		APIURL:         "https://api.github.com",
		HTMLURL:        "https://github.com",
		AppID:          e22Int32(123),
		InstallationID: e22Int32(456),
		PrivateKeyID:   e22Int64(1),
		TeamID:         1,
	}
	key := &models.PrivateKey{ID: 1, TeamID: 1}
	if pem, err := os.ReadFile(filepath.Join("testdata", "e22", "key.pem")); err == nil {
		key.PrivateKey = &crypt.Encrypted[string]{Value: string(pem)}
	}

	client := git.NewClient()
	client.HTTP = &http.Client{Transport: transport}
	client.Now = func() time.Time { return time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC) }

	return &API{
		Client: client,
		HTTP:   client.HTTP,
		App:    app,
		Key:    key,
		Now:    time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC),
	}
}

// e22Call runs the scenario, choosing the API method by the recorded case name.
func e22Call(t *testing.T, api *API, name string) (any, error) {
	t.Helper()

	ctx := context.Background()
	switch {
	case strings.HasPrefix(name, "ensureGroupReuses"), strings.HasPrefix(name, "ensureGroupRecreates"), strings.HasPrefix(name, "ensureGroupRead"):
		api.App.RunnerGroupID = e22Int64(7)
		group, err := api.EnsureRunnerGroup(ctx)
		if err != nil {
			return nil, err
		}

		return map[string]any{"id": group.ID, "is_default": group.IsDefault}, nil
	case name == "ensureGroupCreates", name == "ensureGroupCreateFails":
		group, err := api.EnsureRunnerGroup(ctx)
		if err != nil {
			return nil, err
		}

		return map[string]any{"id": group.ID, "is_default": group.IsDefault}, nil
	case strings.HasPrefix(name, "generateJitConfig"):
		jit, err := api.GenerateJITConfig(ctx, "coolify-runner-abc123", []string{"self-hosted", "linux", "gpu"}, 7)
		if err != nil {
			return nil, err
		}

		return map[string]any{"runner_id": jit.RunnerID, "encoded_jit_config": jit.EncodedJITConfig}, nil
	case name == "workflowRunEvent":
		return api.WorkflowRunEvent(ctx, "acme/web", 99)
	case strings.HasPrefix(name, "cancel"):
		asked, err := api.CancelUnfinishedWorkflowRun(ctx, "acme/web", 41234)
		if err != nil {
			return nil, err
		}

		return asked, nil
	case strings.HasPrefix(name, "delete"):
		if err := api.DeleteRunner(ctx, 42); err != nil {
			return nil, err
		}

		return nil, nil
	default:
		t.Fatalf("unknown scenario %q", name)

		return nil, nil
	}
}

func e22AssertResult(t *testing.T, name string, want json.RawMessage, got any) {
	t.Helper()

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("encode the result: %v", err)
	}

	var gotValue, wantValue any
	if err := json.Unmarshal(encoded, &gotValue); err != nil {
		t.Fatalf("decode the result: %v", err)
	}
	if err := json.Unmarshal(want, &wantValue); err != nil {
		t.Fatalf("%s: decode the recorded result %s: %v", name, want, err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("%s: result = %s, PHP gave %s", name, encoded, want)
	}
}

func e22AssertError(t *testing.T, want *string, got error) {
	t.Helper()

	if want == nil || *want == "" {
		if got != nil {
			t.Fatalf("unexpected error: %v", got)
		}

		return
	}
	message := *want
	message = strings.TrimPrefix(message, "RuntimeException: ")
	if got == nil {
		t.Fatalf("error = nil, PHP failed with %q", message)
	}
	if got.Error() != message {
		t.Fatalf("error = %q, PHP failed with %q", got.Error(), message)
	}
}

func e22String(value string) *string { return &value }

func e22Int32(value int32) *int32 { return &value }

func e22Int64(value int64) *int64 { return &value }
