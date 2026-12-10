package api_test

// X-04c: the MCP actions whose REST route the port was missing. Each call must
// reach the controller's own check, not answer "not available over this port
// yet". The seed is the X-04b seed: its team, application, service, and
// database exist, so a call with another uuid must answer the controller 404.

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/tests/api"
)

func TestX04cActionsRunTheirRoutes(t *testing.T) {
	databaseURL := api.A00Seed(t, "x04b")
	client := laraveltest.New(t, bootstrap.Options(), laraveltest.Env(api.A00Env(databaseURL)))

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "application delete",
			body: `{"name":"manage_application","arguments":{"action":"delete","uuid":"x04cmissing","confirm":true}}`,
			want: "Application not found.",
		},
		{
			name: "application clone",
			body: `{"name":"manage_application","arguments":{"action":"clone","uuid":"x04cmissing","confirm":true,"data":{"destination_uuid":"x04cmissing"}}}`,
			want: "Application not found.",
		},
		{
			name: "application move",
			body: `{"name":"manage_application","arguments":{"action":"move","uuid":"x04cmissing","confirm":true,"data":{"environment_uuid":"x04cmissing"}}}`,
			want: "Application not found.",
		},
		{
			name: "application add server",
			body: `{"name":"manage_application","arguments":{"action":"add_server","uuid":"x04cmissing","data":{"destination_uuid":"x04cmissing"}}}`,
			want: "Application not found.",
		},
		{
			name: "application remove server",
			body: `{"name":"manage_application","arguments":{"action":"remove_server","uuid":"x04cmissing","destination_uuid":"x04cmissing","confirm":true}}`,
			want: "Application not found.",
		},
		{
			name: "service clone",
			body: `{"name":"manage_service","arguments":{"action":"clone","uuid":"x04cmissing","confirm":true,"data":{"destination_uuid":"x04cmissing"}}}`,
			want: "Service not found.",
		},
		{
			name: "service move",
			body: `{"name":"manage_service","arguments":{"action":"move","uuid":"x04cmissing","confirm":true,"data":{"environment_uuid":"x04cmissing"}}}`,
			want: "Service not found.",
		},
		{
			name: "service import",
			body: `{"name":"manage_service","arguments":{"action":"import_database","uuid":"x04cmissing","database_uuid":"x04cmissing","confirm":true,"data":{"source":"server","path":"/tmp/x04c.sql"}}}`,
			want: "Service not found.",
		},
		{
			name: "service env create",
			body: `{"name":"manage_env","arguments":{"action":"create","resource":"service","uuid":"x04cmissing","data":{"key":"X04C","value":"1"}}}`,
			want: "Service not found.",
		},
		{
			name: "service env values",
			body: `{"name":"get_env_values","arguments":{"action":"list","resource":"service","uuid":"x04cmissing"}}`,
			want: "Service not found.",
		},
		{
			name: "application storage create",
			body: `{"name":"manage_storage","arguments":{"action":"create","resource":"application","uuid":"x04cmissing","data":{"type":"file","mount_path":"/data","content":"x"}}}`,
			want: "Application not found.",
		},
		{
			name: "application tag attach",
			body: `{"name":"manage_tags","arguments":{"action":"attach","resource":"application","uuid":"x04cmissing","data":{"tag_name":"x04c"}}}`,
			want: "Application not found.",
		},
		{
			name: "preview logs",
			body: `{"name":"get_application_preview","arguments":{"action":"logs","uuid":"x04cmissing","pull_request_id":"1"}}`,
			want: "Application not found.",
		},
		{
			name: "preview update",
			body: `{"name":"manage_preview","arguments":{"action":"update","uuid":"x04cmissing","pull_request_id":"1","data":{"domains":"https://x04c.example.com"}}}`,
			want: "Application not found.",
		},
		{
			name: "preview delete",
			body: `{"name":"manage_preview","arguments":{"action":"delete","uuid":"x04cmissing","pull_request_id":"1","confirm":true}}`,
			want: "Application not found.",
		},
		{
			name: "rollback images",
			body: `{"name":"list_rollback_images","arguments":{"action":"list","uuid":"x04cmissing"}}`,
			want: "Application not found.",
		},
		{
			name: "rollback",
			body: `{"name":"rollback_application","arguments":{"action":"rollback","uuid":"x04cmissing","confirm":true,"data":{"commit":"abc123"}}}`,
			want: "Application not found.",
		},
		{
			name: "database import",
			body: `{"name":"manage_database","arguments":{"action":"import","uuid":"x04cmissing","confirm":true,"data":{"source":"server","path":"/tmp/x04c.sql"}}}`,
			want: "Database not found.",
		},
		{
			name: "database import status",
			body: `{"name":"get_database_import","arguments":{"action":"get","resource":"database","uuid":"x04bdatabase0000000010","activity_id":"999999"}}`,
			want: "Database import not found.",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest("POST", "/mcp", strings.NewReader(
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+testCase.body+`}`,
			))
			request.Header.Set("Accept", "application/json, text/event-stream")
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer 100|x04b-full-secret-0000000000000000000000")

			response := client.Do(request)
			if response.Status != 200 {
				t.Fatalf("status %d: %s", response.Status, response.Body)
			}
			answer, err := x04bPayload(json.RawMessage(response.Body))
			if err != nil {
				t.Fatal(err)
			}
			if !answer.IsError {
				t.Fatalf("expected an error, got %s", answer.Text)
			}
			if strings.Contains(answer.Text, "not available over this port yet") {
				t.Fatalf("the action still names a missing route: %s", answer.Text)
			}
			if answer.Text != testCase.want {
				t.Fatalf("expected %q, got %q", testCase.want, answer.Text)
			}
		})
	}
}
