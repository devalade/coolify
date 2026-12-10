package servertransfer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	"app/bootstrap"
	"app/internal/serverops"
	"app/internal/servertransfer"
	"app/models"
)

// e20dScenario is one recorded run of the PHP migrator.
type e20dScenario struct {
	Name       string           `json:"name"`
	Error      *string          `json:"error"`
	Result     any              `json:"result"`
	Dispatched *e20dDispatched  `json:"dispatched"`
	HTTP       []e20dHTTPCall   `json:"http"`
	Migration  any              `json:"migration"`
	Transfer   any              `json:"transfer"`
	Claimer    []map[string]any `json:"claimer_calls"`
}

type e20dDispatched struct {
	Class       string `json:"class"`
	Queue       string `json:"queue"`
	ServerID    int64  `json:"server_id"`
	TargetURL   string `json:"target_url"`
	TargetToken string `json:"target_token"`
}

type e20dHTTPCall struct {
	Method       string            `json:"method"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers"`
	Body         any               `json:"body"`
	Status       int               `json:"status"`
	ResponseBody string            `json:"response_body"`
}

type e20dFixture struct {
	AppKey      string                 `json:"app_key"`
	Now         string                 `json:"now"`
	TargetURL   string                 `json:"target_url"`
	TargetToken string                 `json:"target_token"`
	Rows        map[string][]db.Values `json:"rows"`
	Bundle      map[string]any         `json:"bundle"`
	Scenarios   []e20dScenario         `json:"scenarios"`
}

// TestE20dMigratorMatchesPHP is the gate of E-20d. It replays every recorded
// scenario of the PHP migrator against the Go port and compares the target
// requests, the claimer calls, and the transfer state in
// server_metadata.migration.
//
// Regenerate the fixture with:
//
//	COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
//	php internal/servertransfer/testdata/e20d/record.php
func TestE20dMigratorMatchesPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/e20d/fixture.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture e20dFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	now, err := time.Parse(time.RFC3339, fixture.Now)
	if err != nil {
		t.Fatalf("parse fixture now: %v", err)
	}

	dsn := e20dDatabase(t)
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(map[string]string{
		"APP_KEY":              fixture.AppKey,
		"DATABASE_URL":         dsn,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_URL":              "https://coolify-a.test",
		"BCRYPT_ROUNDS":        "4",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"COOLIFY_VERSION":      "4.0.0-e20d",
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
	ctx := client.Context()
	e20bInsertRows(t, ctx, fixture.Rows)

	for _, scenario := range fixture.Scenarios {
		scenario := scenario
		t.Run(scenario.Name, func(t *testing.T) {
			e20dResetServer(t, ctx)
			if scenario.Name == "stopped-claimed" || scenario.Name == "stopped-absent" || scenario.Name == "stopped-unreachable" {
				e20dSetMigration(t, ctx, map[string]any{"status": "running", "export_id": "e20dexport00000000001"})
			}

			transport := &e20dTransport{replies: scenario.HTTP, fail: scenario.Name == "stopped-unreachable"}
			marker := &e20dMarker{result: map[string]any{"server_uuid": "e20dserver000000000001", "claim": map[string]any{}, "message": "Server transferred."}, calls: []map[string]any{}}
			if scenario.Name == "migrate-claim-fails" {
				marker.failure = errors.New("the claim was refused")
			}
			migrator := servertransfer.NewMigrator(servertransfer.MigratorOptions{
				Exporter:       e20dExporter{bundle: fixture.Bundle},
				Marker:         marker,
				Exec:           e20dExec{},
				HTTPClient:     &http.Client{Transport: transport},
				ResolveHost:    e20dPublicResolver,
				Now:            func() time.Time { return now },
				CoolifyVersion: "4.0.0-e20d",
				Sleep:          func(context.Context, time.Duration) error { return nil },
			})

			server, err := model.Find[models.Server](ctx, 1)
			if err != nil {
				t.Fatalf("load server: %v", err)
			}

			var dispatched *servertransfer.StartResult
			var scenarioErr error
			switch {
			case scenario.Name == "start-success" || scenario.Name == "start-rejected-token":
				dispatched, scenarioErr = migrator.Start(ctx, &server, fixture.TargetURL, fixture.TargetToken)
			case scenario.Name == "stopped-claimed" || scenario.Name == "stopped-absent" || scenario.Name == "stopped-unreachable":
				scenarioErr = migrator.RecordStoppedMigration(ctx, &server, fixture.TargetURL, fixture.TargetToken, "The job timed out.")
			default:
				result, migrateErr := migrator.Migrate(ctx, &server, fixture.TargetURL, fixture.TargetToken)
				if migrateErr != nil {
					if recordErr := migrator.RecordMigration(ctx, &server, "failed", map[string]any{"error": migrateErr.Error()}); recordErr != nil {
						t.Fatalf("record failed migration: %v", recordErr)
					}
				} else if recordErr := migrator.RecordMigration(ctx, &server, "succeeded", map[string]any{
					"export_id":         result.ExportID,
					"warnings":          result.Warnings,
					"checklist":         result.Checklist,
					"target_server_url": result.TargetServerURL,
				}); recordErr != nil {
					t.Fatalf("record succeeded migration: %v", recordErr)
				}
			}

			e20dCompareError(t, scenario.Error, scenarioErr)
			e20dCompareHTTP(t, scenario.HTTP, transport.calls)
			e20dCompareMetadata(t, scenario.Migration, e20dServerMetadata(t, ctx)["migration"])
			e20dCompareMetadata(t, scenario.Transfer, e20dServerMetadata(t, ctx)["transfer"])
			e20dCompareClaims(t, scenario.Claimer, marker.calls)

			if scenario.Dispatched == nil {
				if dispatched != nil {
					t.Fatalf("the transfer was queued, want no job")
				}
			} else if dispatched == nil {
				t.Fatalf("no job was queued, want %s", scenario.Dispatched.Class)
			} else if dispatched.ServerID != scenario.Dispatched.ServerID ||
				dispatched.TargetURL != scenario.Dispatched.TargetURL ||
				dispatched.TargetToken != scenario.Dispatched.TargetToken {
				t.Fatalf("queued %+v, want server %d to %s", dispatched, scenario.Dispatched.ServerID, scenario.Dispatched.TargetURL)
			}

			if scenario.Name == "start-success" && len(marker.calls) != 0 {
				t.Fatalf("the precheck claimed the server")
			}
		})
	}
}

func e20dPublicResolver(context.Context, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
}

type e20dExporter struct {
	bundle map[string]any
}

func (e e20dExporter) Export(context.Context, int64) (map[string]any, error) {
	return e.bundle, nil
}

type e20dExec struct{}

func (e20dExec) Execute(context.Context, []string, serverops.ExecOptions) (string, error) {
	return "", nil
}

type e20dMarker struct {
	result  map[string]any
	failure error
	calls   []map[string]any
}

func (m *e20dMarker) MarkTransferred(_ context.Context, server *models.Server, exportID *string, targetURL *string) (map[string]any, error) {
	call := map[string]any{"server": server.UUID, "export_id": nil, "target_instance_url": nil, "from_owner_marker": false}
	if exportID != nil {
		call["export_id"] = *exportID
	}
	if targetURL != nil {
		call["target_instance_url"] = *targetURL
	}
	m.calls = append(m.calls, call)
	if m.failure != nil {
		return nil, m.failure
	}

	return m.result, nil
}

type e20dRecordedCall struct {
	method string
	url    string
	header http.Header
	body   any
}

type e20dTransport struct {
	replies []e20dHTTPCall
	next    int
	fail    bool
	calls   []e20dRecordedCall
}

func (t *e20dTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body := ""
	if request.Body != nil {
		raw, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		body = string(raw)
	}
	if t.fail {
		return nil, errors.New("Connection refused")
	}
	var decoded any
	if body != "" {
		if err := json.Unmarshal([]byte(body), &decoded); err != nil {
			decoded = body
		}
	}
	t.calls = append(t.calls, e20dRecordedCall{method: request.Method, url: request.URL.String(), header: request.Header.Clone(), body: decoded})
	if t.next >= len(t.replies) {
		return nil, fmt.Errorf("unexpected %s %s", request.Method, request.URL.Path)
	}
	reply := t.replies[t.next]
	t.next++
	expectedURL, err := url.Parse(reply.URL)
	if err != nil {
		return nil, err
	}
	if reply.Method != request.Method || expectedURL.Path != request.URL.Path {
		return nil, fmt.Errorf("request %s %s, want %s %s", request.Method, request.URL.Path, reply.Method, expectedURL.Path)
	}

	return &http.Response{
		StatusCode: reply.Status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(reply.ResponseBody)),
		Request:    request,
	}, nil
}

func e20dCompareError(t *testing.T, want *string, actual error) {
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

func e20dCompareHTTP(t *testing.T, expected []e20dHTTPCall, actual []e20dRecordedCall) {
	t.Helper()
	if len(expected) != len(actual) {
		t.Fatalf("%d target requests, want %d", len(actual), len(expected))
	}
	for index := range expected {
		want := expected[index]
		got := actual[index]
		if want.Method != got.method {
			t.Fatalf("request %d is %s, want %s", index, got.method, want.Method)
		}
		if want.URL != got.url {
			t.Fatalf("request %d is %s, want %s", index, got.url, want.URL)
		}
		for name, value := range want.Headers {
			if got.header.Get(name) != value {
				t.Fatalf("request %d header %s = %q, want %q", index, name, got.header.Get(name), value)
			}
		}
		if !reflect.DeepEqual(e20dJSON(want.Body), e20dJSON(got.body)) {
			t.Fatalf("request %d body = %s, want %s", index, e20dJSONText(got.body), e20dJSONText(want.Body))
		}
	}
}

func e20dCompareMetadata(t *testing.T, want, actual any) {
	t.Helper()
	if !reflect.DeepEqual(e20dJSON(want), e20dJSON(actual)) {
		t.Fatalf("state = %s\nwant %s", e20dJSONText(actual), e20dJSONText(want))
	}
}

func e20dCompareClaims(t *testing.T, want []map[string]any, actual []map[string]any) {
	t.Helper()
	if !reflect.DeepEqual(e20dJSON(want), e20dJSON(actual)) {
		t.Fatalf("claimer calls = %s, want %s", e20dJSONText(actual), e20dJSONText(want))
	}
}

func e20dJSON(value any) any {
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

func e20dJSONText(value any) string {
	encoded, err := json.Marshal(e20dJSON(value))
	if err != nil {
		return fmt.Sprint(value)
	}

	return string(encoded)
}

func e20dServerMetadata(t *testing.T, ctx context.Context) map[string]any {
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

func e20dResetServer(t *testing.T, ctx context.Context) {
	t.Helper()
	if _, err := db.Table("servers").Where("id", "=", 1).Update(ctx, db.Values{"server_metadata": nil}); err != nil {
		t.Fatalf("reset server metadata: %v", err)
	}
}

func e20dSetMigration(t *testing.T, ctx context.Context, migration map[string]any) {
	t.Helper()
	if _, err := db.Table("servers").Where("id", "=", 1).Update(ctx, db.Values{"server_metadata": db.NewJSON(map[string]any{"migration": migration})}); err != nil {
		t.Fatalf("set server migration: %v", err)
	}
}

// e20dDatabase creates coolify_e20d with the tables of the PHP schema.
func e20dDatabase(t *testing.T) string {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the server transfer migrator gate")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}
	const name = "coolify_e20d"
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
