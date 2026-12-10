package servertransfer_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/containerfiles"
	"app/internal/dns"
	"app/internal/servertransfer"
	"app/models"
)

// e20eFixture is the recorded run of the PHP claimer and finish checklist.
type e20eFixture struct {
	AppKey    string                 `json:"app_key"`
	Now       string                 `json:"now"`
	Rows      map[string][]db.Values `json:"rows"`
	Scenarios []e20eScenario         `json:"scenarios"`
}

type e20eScenario struct {
	Name          string                  `json:"name"`
	Error         *string                 `json:"error"`
	Result        any                     `json:"result"`
	Transfer      any                     `json:"transfer"`
	Finish        any                     `json:"finish"`
	Settings      map[string]any          `json:"settings"`
	Marker        any                     `json:"marker"`
	Dispatched    *int                    `json:"dispatched"`
	Notifications []map[string]any        `json:"notifications"`
	HTTP          []e20eHTTP              `json:"http"`
	S3Results     map[string]e20eS3Result `json:"s3_results"`
}

type e20eS3Result struct {
	Usable bool    `json:"usable"`
	Error  *string `json:"error"`
}

type e20eHTTP struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    any               `json:"body"`
	Status  int               `json:"status"`
}

// TestE20eClaimerAndChecklistMatchPHP is the gate of E-20e. It replays every
// recorded scenario of the PHP claimer and the "Finish the transfer" checklist
// and compares the state they leave, the owner marker, the notifications, and
// the HTTP calls they make.
//
// Regenerate the fixture with:
//
//	COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
//	php internal/servertransfer/testdata/e20e/record.php
func TestE20eClaimerAndChecklistMatchPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/e20e/fixture.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture e20eFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	now, err := time.Parse(time.RFC3339, fixture.Now)
	if err != nil {
		t.Fatalf("parse fixture now: %v", err)
	}

	dsn := e20eDatabase(t)
	t.Setenv("SELF_HOSTED", "false")
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              fixture.AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_ID":               "e20e-source",
		"APP_URL":              "https://coolify-a.test",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"COOLIFY_VERSION":      "4.0.0-e20e",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SELF_HOSTED":          "false",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
	client.TravelTo(now)
	ctx := client.Context()
	e20bInsertRows(t, ctx, fixture.Rows)

	for _, scenario := range fixture.Scenarios {
		scenario := scenario
		t.Run(scenario.Name, func(t *testing.T) {
			e20eReset(t, ctx)

			transport := &e20eTransport{}
			httpClient := &http.Client{Transport: transport}
			marker := &e20eMarker{}
			notifications := make([]map[string]any, 0)
			dispatched := 0

			claimer := servertransfer.NewClaimer(servertransfer.ClaimerOptions{
				Remote: func(context.Context, *models.Server) (containerfiles.Remote, error) { return marker, nil },
				Notify: func(_ context.Context, server *models.Server, message string) error {
					notifications = append(notifications, map[string]any{
						"class":   "App\\Notifications\\Internal\\GeneralNotification",
						"message": message,
						"success": false,
					})

					return nil
				},
				ClearLocalSSH: func(context.Context, *models.Server) {},
				DeleteResource: func(context.Context, string, int64) error {
					return nil
				},
				Provider: e20eProvider(httpClient),
			})
			checklist := servertransfer.NewChecklist(servertransfer.ChecklistOptions{
				ValidateConnection: func(context.Context, *models.Server) error { return nil },
				RestartSentinel:    func(context.Context, *models.Server) error { return nil },
				ResolveHost:        func(context.Context, string) []string { return nil },
				GitHubHTTP:         httpClient,
				Provider:           e20eProvider(httpClient),
				QueueCheck: func(context.Context, int64) error {
					dispatched++

					return nil
				},
				CurrentUserName: func(context.Context) string { return "Jane Cooper" },
				S3Test: func(_ context.Context, storage *models.S3Storage) (bool, error) {
					result, ok := scenario.S3Results[storage.UUID]
					if !ok {
						return false, nil
					}
					if result.Error != nil {
						return false, fmt.Errorf("%s", *result.Error)
					}

					return result.Usable, nil
				},
			})

			var result any
			var scenarioErr error
			switch scenario.Name {
			case "checklist-start":
				result, scenarioErr = e20eChecklistStart(t, ctx, checklist)
			case "checklist-check-all":
				result, scenarioErr = e20eChecklistCheckAll(t, ctx, checklist)
			case "checklist-fix-and-finish":
				result, scenarioErr = e20eChecklistFixAndFinish(t, ctx, checklist)
			case "claim-success":
				var server models.Server
				server, scenarioErr = e20eServer(ctx, 1)
				if scenarioErr == nil {
					result, scenarioErr = claimer.Claim(ctx, &server)
				}
			case "claim-host-refused":
				var server models.Server
				server, scenarioErr = e20eServer(ctx, 0)
				if scenarioErr == nil {
					result, scenarioErr = claimer.Claim(ctx, &server)
				}
			case "claim-over-limit":
				if _, err := db.Table("teams").Where("id", "=", 1).Update(ctx, db.Values{"custom_server_limit": 0}); err != nil {
					t.Fatalf("lower the server limit: %v", err)
				}
				var server models.Server
				server, scenarioErr = e20eServer(ctx, 1)
				if scenarioErr == nil {
					result, scenarioErr = claimer.Claim(ctx, &server)
				}
			case "mark-transferred":
				e20eSetMetadata(t, ctx, map[string]any{"transfer": map[string]any{
					"status": "claimed",
					"claim":  map[string]any{"claim_id": "claim-a", "claimed_at": "2025-12-31T23:00:00+00:00", "instance_url": "https://coolify-a.test"},
				}})
				var server models.Server
				server, scenarioErr = e20eServer(ctx, 1)
				if scenarioErr == nil {
					exportID := "export-1"
					target := "https://coolify-b.test"
					var outcome map[string]any
					outcome, scenarioErr = claimer.MarkTransferred(ctx, &server, &exportID, &target)
					result = outcome
				}
				result = e20eRunnerState(t, ctx, result)
			case "release-same-claim":
				e20eSetMetadata(t, ctx, map[string]any{"transfer": map[string]any{
					"status": "claimed",
					"claim":  map[string]any{"claim_id": "claim-a", "claimed_at": "2025-12-31T23:00:00+00:00"},
					"owner_marker_conflict": map[string]any{
						"claim_id": "claim-b", "instance_url": "https://evil.test", "seen_at": "2025-12-31T23:30:00+00:00",
					},
				}})
				result, scenarioErr = e20eRelease(ctx, claimer, `{"claim_id":"claim-a","instance_url":"https://coolify-a.test","claimed_at":"2025-12-31T23:00:00+00:00"}`)
			case "release-newer-valid":
				e20eSetMetadata(t, ctx, map[string]any{"transfer": map[string]any{
					"status": "claimed",
					"claim":  map[string]any{"claim_id": "claim-a", "claimed_at": "2025-12-31T23:00:00+00:00"},
				}})
				result, scenarioErr = e20eRelease(ctx, claimer, `{"claim_id":"claim-b","instance_url":"https://coolify-b.test/","claimed_at":"2026-01-01T00:00:00+00:00"}`)
			case "release-invalid-url":
				e20eSetMetadata(t, ctx, map[string]any{"transfer": map[string]any{
					"status": "claimed",
					"claim":  map[string]any{"claim_id": "claim-a", "claimed_at": "2025-12-31T23:00:00+00:00"},
				}})
				result, scenarioErr = e20eRelease(ctx, claimer, `{"claim_id":"claim-b","instance_url":"ftp://coolify-b.test","claimed_at":"2026-01-01T00:00:00+00:00"}`)
			case "release-older":
				e20eSetMetadata(t, ctx, map[string]any{"transfer": map[string]any{
					"status": "claimed",
					"claim":  map[string]any{"claim_id": "claim-a", "claimed_at": "2026-01-01T00:00:00+00:00"},
				}})
				result, scenarioErr = e20eRelease(ctx, claimer, `{"claim_id":"claim-b","instance_url":"https://coolify-b.test","claimed_at":"2025-12-31T23:00:00+00:00"}`)
			case "restore-take-back":
				e20eSetMetadata(t, ctx, map[string]any{"transfer": map[string]any{
					"status":                "claimed",
					"claim":                 map[string]any{"claim_id": "claim-a", "claimed_at": "2026-01-01T00:00:00+00:00"},
					"parked_dns_record_ids": []any{float64(1)},
				}})
				if _, err := db.Table("managed_dns_records").Where("id", "=", 1).Update(ctx, db.Values{"owned": false}); err != nil {
					t.Fatalf("park the DNS record: %v", err)
				}
				result, scenarioErr = e20eRestore(ctx, claimer)
			default:
				t.Fatalf("unknown scenario %q", scenario.Name)
			}

			e20eCompareError(t, scenario.Error, scenarioErr)
			e20eCompareJSON(t, "result", scenario.Result, e20eNormalized(result))
			metadata := e20eServerMetadata(t, ctx)
			e20eCompareJSON(t, "transfer", scenario.Transfer, e20eNormalized(metadata["transfer"]))
			e20eCompareJSON(t, "finish", scenario.Finish, e20eFinishOf(metadata))
			e20eCompareJSON(t, "settings", scenario.Settings, e20eSettings(t, ctx))
			e20eCompareJSON(t, "marker", scenario.Marker, marker.marker())
			e20eCompareJSON(t, "notifications", scenario.Notifications, notifications)
			e20eCompareHTTP(t, scenario.HTTP, transport.calls)
			if scenario.Dispatched == nil {
				if dispatched != 0 {
					t.Fatalf("%d checks were queued, want none", dispatched)
				}
			} else if dispatched != *scenario.Dispatched {
				t.Fatalf("%d checks were queued, want %d", dispatched, *scenario.Dispatched)
			}
		})
	}
}

func e20eProvider(client *http.Client) *dns.Provider {
	provider := dns.NewProvider()
	provider.HTTP = client
	provider.InstanceID = func(context.Context) string { return "e20e-source" }

	return provider
}

func e20eServer(ctx context.Context, id int64) (models.Server, error) {
	return model.Find[models.Server](ctx, id)
}

func e20eRelease(ctx context.Context, claimer *servertransfer.Claimer, markerJSON string) (bool, error) {
	server, err := e20eServer(ctx, 1)
	if err != nil {
		return false, err
	}

	return claimer.ReleaseIfClaimedElsewhere(ctx, &server, markerJSON)
}

func e20eRestore(ctx context.Context, claimer *servertransfer.Claimer) (map[string]any, error) {
	server, err := e20eServer(ctx, 1)
	if err != nil {
		return nil, err
	}
	steps, err := claimer.RestoreAfterTakeBack(ctx, &server)
	if err != nil {
		return nil, err
	}
	owned, err := db.Table("managed_dns_records").Where("id", "=", 1).Value[bool](ctx, "owned")
	if err != nil {
		return nil, err
	}

	return map[string]any{"steps": steps, "owned": owned}, nil
}

func e20eSetGitSources(t *testing.T, ctx context.Context) {
	t.Helper()
	e20eSetMetadata(t, ctx, map[string]any{"transfer": map[string]any{
		"git_source_applications": []any{"e20eapp0000000000000004"},
	}})
}

func e20eChecklistStart(t *testing.T, ctx context.Context, checklist *servertransfer.Checklist) (map[string]any, error) {
	e20eSetGitSources(t, ctx)
	server, err := e20eServer(ctx, 1)
	if err != nil {
		return nil, err
	}
	items, err := checklist.Start(ctx, &server)
	if err != nil {
		return nil, err
	}

	links := make([]any, 0, len(items))
	fixLabels := make([]any, 0, len(items))
	groups := make([]string, 0, len(items))
	for _, item := range items {
		if target, label, ok := checklist.LinkOf(ctx, item); ok {
			links = append(links, []any{target, label})
		} else {
			links = append(links, nil)
		}
		if label := checklist.FixLabel(item); label != "" {
			fixLabels = append(fixLabels, label)
		} else {
			fixLabels = append(fixLabels, nil)
		}
		groups = append(groups, checklist.GroupOf(item))
	}

	return map[string]any{
		"items":      items,
		"links":      links,
		"fix_labels": fixLabels,
		"groups":     groups,
		"open":       checklist.OpenItems(&server),
		"is_open":    checklist.IsOpen(&server),
	}, nil
}

func e20eChecklistCheckAll(t *testing.T, ctx context.Context, checklist *servertransfer.Checklist) (map[string]any, error) {
	e20eSetGitSources(t, ctx)
	server, err := e20eServer(ctx, 1)
	if err != nil {
		return nil, err
	}
	if _, err := checklist.Start(ctx, &server); err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}
	for _, entry := range []struct{ kind, uuid string }{
		{"gitlab_app", "e20eglapp00000000000001"},
		{"application", "e20eapp0000000000000002"},
	} {
		if err := cache.Put(ctx, "transfer-finish:webhook:"+entry.kind+":"+entry.uuid, "2026-01-01T00:02:00+00:00", 60*24*time.Hour); err != nil {
			return nil, err
		}
	}
	if err := checklist.CheckWhenStale(ctx, &server); err != nil {
		return nil, fmt.Errorf("check when stale: %w", err)
	}
	if err := checklist.CheckAll(ctx, &server); err != nil {
		return nil, fmt.Errorf("check all: %w", err)
	}

	return map[string]any{"finish": checklist.Of(&server)}, nil
}

func e20eChecklistFixAndFinish(t *testing.T, ctx context.Context, checklist *servertransfer.Checklist) (map[string]any, error) {
	e20eSetGitSources(t, ctx)
	server, err := e20eServer(ctx, 1)
	if err != nil {
		return nil, err
	}
	if _, err := checklist.Start(ctx, &server); err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}
	marked, err := checklist.MarkDone(ctx, &server, "github_app_urls:e20eghapp00000000000001")
	if err != nil {
		return nil, fmt.Errorf("mark done: %w", err)
	}
	fixedWebhook, err := checklist.Fix(ctx, &server, "github_app_webhook:e20eghapp00000000000001")
	if err != nil {
		return nil, fmt.Errorf("fix webhook: %w", err)
	}
	fixedSentinel, err := checklist.Fix(ctx, &server, "sentinel:server")
	if err != nil {
		return nil, fmt.Errorf("fix sentinel: %w", err)
	}
	if err := checklist.Finish(ctx, &server, 1); err != nil {
		return nil, fmt.Errorf("finish: %w", err)
	}

	return map[string]any{
		"marked":         marked,
		"fixed_webhook":  fixedWebhook,
		"fixed_sentinel": fixedSentinel,
		"finish":         checklist.Of(&server),
	}, nil
}

func e20eRunnerState(t *testing.T, ctx context.Context, outcome any) any {
	t.Helper()
	if outcome == nil {
		return nil
	}
	execution, err := db.Select[struct {
		Status       string  `db:"status"`
		ErrorMessage *string `db:"error_message"`
		CompletedAt  *string `db:"completed_at"`
	}](ctx, "select status, error_message, to_char(completed_at, 'YYYY-MM-DD HH24:MI:SS') as completed_at from github_runner_executions where id = 1")
	if err != nil || len(execution) == 0 {
		t.Fatalf("read the runner execution: %v", err)
	}
	enabled, err := db.Table("github_runner_configs").Where("id", "=", 1).Value[bool](ctx, "is_enabled")
	if err != nil {
		t.Fatalf("read the runner config: %v", err)
	}

	return map[string]any{
		"outcome": outcome,
		"runner": map[string]any{
			"status":        execution[0].Status,
			"error_message": execution[0].ErrorMessage,
			"completed_at":  execution[0].CompletedAt,
		},
		"runner_enabled": enabled,
	}
}

func e20eSettings(t *testing.T, ctx context.Context) map[string]any {
	t.Helper()
	rows, err := db.Select[struct {
		ForceDisabled     bool    `db:"force_disabled"`
		IsSentinelEnabled bool    `db:"is_sentinel_enabled"`
		SentinelCustomURL *string `db:"sentinel_custom_url"`
	}](ctx, "select force_disabled, is_sentinel_enabled, sentinel_custom_url from server_settings where id = 1")
	if err != nil || len(rows) == 0 {
		t.Fatalf("read the server settings: %v", err)
	}

	return map[string]any{
		"force_disabled":      rows[0].ForceDisabled,
		"is_sentinel_enabled": rows[0].IsSentinelEnabled,
		"sentinel_custom_url": rows[0].SentinelCustomURL,
	}
}

func e20eServerMetadata(t *testing.T, ctx context.Context) map[string]any {
	t.Helper()
	server, err := model.Find[models.Server](ctx, 1)
	if err != nil {
		t.Fatalf("load server: %v", err)
	}
	if server.ServerMetadata == nil || server.ServerMetadata.V == nil {
		return map[string]any{}
	}

	return server.ServerMetadata.V
}

func e20eFinishOf(metadata map[string]any) any {
	transfer, _ := metadata["transfer"].(map[string]any)
	if transfer == nil {
		return nil
	}

	return transfer["finish"]
}

func e20eSetMetadata(t *testing.T, ctx context.Context, metadata map[string]any) {
	t.Helper()
	if _, err := db.Table("servers").Where("id", "=", 1).Update(ctx, db.Values{"server_metadata": db.NewJSON(metadata)}); err != nil {
		t.Fatalf("set server metadata: %v", err)
	}
}

func e20eReset(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := cache.Flush(ctx); err != nil {
		t.Fatalf("clear the cache: %v", err)
	}
	updates := []struct {
		table  string
		id     int64
		values db.Values
	}{
		{"servers", 1, db.Values{"server_metadata": nil, "sentinel_updated_at": time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)}},
		{"server_settings", 1, db.Values{"force_disabled": false, "is_sentinel_enabled": true, "sentinel_custom_url": nil}},
		{"teams", 1, db.Values{"custom_server_limit": 10}},
		{"managed_dns_records", 1, db.Values{"owned": true}},
		{"github_runner_configs", 1, db.Values{"is_enabled": true}},
		{"github_runner_executions", 1, db.Values{"status": "running", "error_message": nil, "completed_at": nil}},
	}
	for _, update := range updates {
		if _, err := db.Table(update.table).Where("id", "=", update.id).Update(ctx, update.values); err != nil {
			t.Fatalf("reset %s: %v", update.table, err)
		}
	}
}

/* --------------------------------------------------------------- transports */

type e20eRecordedCall struct {
	method string
	url    string
	header http.Header
	body   any
}

type e20eTransport struct {
	calls []e20eRecordedCall
}

func (t *e20eTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	var decoded any
	if request.Body != nil {
		raw, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &decoded); err != nil {
				decoded = string(raw)
			}
		}
	}
	t.calls = append(t.calls, e20eRecordedCall{method: request.Method, url: request.URL.String(), header: request.Header.Clone(), body: decoded})

	if strings.Contains(request.URL.Path, "/app/hook/config") {
		return e20eResponse(request, 200, map[string]any{"url": "https://coolify-a.test/webhooks/source/github/events"}), nil
	}
	if strings.Contains(request.URL.Path, "/dns_records/rec1") {
		return e20eResponse(request, 200, map[string]any{
			"success": true,
			"result": map[string]any{
				"id": "rec1", "type": "A", "name": "app-a.invalid", "content": "203.0.113.10",
				"comment": models.OwnershipCommentFor("e20edns0000000000000001", "e20e-source"),
			},
		}), nil
	}

	return e20eResponse(request, 200, map[string]any{"success": true}), nil
}

func e20eResponse(request *http.Request, status int, body map[string]any) *http.Response {
	encoded, _ := json.Marshal(body)

	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(encoded))),
		Request:    request,
	}
}

// e20eMarker is the SSH transport of the claimer. It records the commands and
// the content written to a file, so the owner marker can be compared.
type e20eMarker struct {
	commands []string
	inputs   []string
}

func (m *e20eMarker) RunLines(_ context.Context, lines []string, _ containerfiles.RemoteOptions) (string, error) {
	m.commands = append(m.commands, strings.Join(lines, "\n"))

	return "", nil
}

func (m *e20eMarker) RunCommand(_ context.Context, command, input string, _ containerfiles.RemoteOptions) (string, error) {
	m.commands = append(m.commands, command)
	m.inputs = append(m.inputs, input)

	return "", nil
}

func (m *e20eMarker) Upload(context.Context, string, string) error { return nil }

func (m *e20eMarker) Stream(_ context.Context, lines []string, _ func([]byte) error, _ containerfiles.RemoteOptions) error {
	m.commands = append(m.commands, strings.Join(lines, "\n"))

	return nil
}

// marker is the content the claimer wrote to the owner marker, normalized the
// way the fixture is.
func (m *e20eMarker) marker() any {
	var found any
	for _, input := range m.inputs {
		var decoded map[string]any
		if err := json.Unmarshal([]byte(input), &decoded); err != nil {
			continue
		}
		if _, ok := decoded["claim_id"]; ok {
			found = decoded
		}
	}

	return e20eNormalized(found)
}

/* -------------------------------------------------------------- comparison */

func e20eCompareError(t *testing.T, want *string, actual error) {
	t.Helper()
	if want == nil {
		if actual != nil {
			t.Fatalf("error = %v, want none", actual)
		}

		return
	}
	if actual == nil {
		t.Fatalf("error = nil, want %q", *want)
	}
	if actual.Error() != *want {
		t.Fatalf("error = %q, want %q", actual.Error(), *want)
	}
}

func e20eCompareJSON(t *testing.T, path string, want, got any) {
	t.Helper()
	wantValue := e20eJSONValue(want)
	gotValue := e20eJSONValue(got)
	if difference := e20bFirstDifference(wantValue, gotValue, path); difference != "" {
		t.Fatal(difference)
	}
}

func e20eJSONValue(value any) any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return value
	}

	return decoded
}

// normalized replaces the generated claim id and time with the placeholders of
// the fixture.
func e20eNormalized(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		if typed == nil {
			return nil
		}
		copied := make(map[string]any, len(typed))
		for key, item := range typed {
			if key == "claim_id" || key == "claimed_at" {
				copied[key] = "<" + key + ">"
				continue
			}
			copied[key] = e20eNormalized(item)
		}

		return copied
	case []any:
		if typed == nil {
			return nil
		}
		copied := make([]any, len(typed))
		for index, item := range typed {
			copied[index] = e20eNormalized(item)
		}

		return copied
	}

	return value
}

func e20eCompareHTTP(t *testing.T, want []e20eHTTP, got []e20eRecordedCall) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%d HTTP calls, want %d", len(got), len(want))
	}
	for index := range want {
		expected := want[index]
		actual := got[index]
		if expected.Method != actual.method {
			t.Fatalf("call %d is %s, want %s", index, actual.method, expected.Method)
		}
		if expected.URL != actual.url {
			t.Fatalf("call %d is %s, want %s", index, actual.url, expected.URL)
		}
		for name, value := range expected.Headers {
			if actual.header.Get(name) != value {
				t.Fatalf("call %d header %s = %q, want %q", index, name, actual.header.Get(name), value)
			}
		}
		if !reflect.DeepEqual(e20eJSONValue(expected.Body), e20eJSONValue(actual.body)) {
			t.Fatalf("call %d body = %s, want %s", index, e20bJSON(actual.body), e20bJSON(expected.Body))
		}
	}
}

// e20eDatabase creates coolify_e20e with the tables of the PHP schema.
func e20eDatabase(t *testing.T) string {
	t.Helper()

	return e20eDatabaseNamed(t, "coolify_e20e")
}

func e20eDatabaseNamed(t *testing.T, name string) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the server transfer claimer gate")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	adminURL := *parsed
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()
	adminCtx := admin.Context(context.Background())
	existing, err := db.Select[int](adminCtx, "select 1 from pg_database where datname = ?", name)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
			t.Fatalf("create the %s database: %v", name, err)
		}
	}
	targetURL := *parsed
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the %s database: %v", name, err)
	}
	defer target.Close()
	dump, err := os.ReadFile("../../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}
	ctx := target.Context(context.Background())
	if _, err := db.Exec(ctx, "drop schema public cascade"); err != nil {
		t.Fatalf("drop the schema: %v", err)
	}
	if _, err := db.Exec(ctx, "create schema public"); err != nil {
		t.Fatalf("create the schema: %v", err)
	}
	for _, statement := range e20bStatements(string(dump)) {
		if _, err := db.Exec(ctx, statement); err != nil {
			t.Fatalf("run the schema statement %q: %v", e20bShorten(statement), err)
		}
	}

	return targetURL.String()
}
