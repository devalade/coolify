package serveractions_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"app/internal/serveractions"
)

func e17TunnelClient(server *httptest.Server) *serveractions.TunnelClient {
	client := serveractions.NewTunnelClient("golden-token")
	client.BaseURL = server.URL
	client.Sleep = func(context.Context, time.Duration) error { return nil }

	return client
}

func e17TunnelResponse(t *testing.T, w http.ResponseWriter, result any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	body, err := json.Marshal(map[string]any{"success": true, "result": result, "errors": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(body)
}

// TestTunnelClientReusesAndCreatesTunnels covers the Cloudflare calls of
// FindOrCreateTunnel, including the token call of an existing tunnel.
func TestTunnelClientReusesAndCreatesTunnels(t *testing.T) {
	existing := true
	calls := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer golden-token" {
			t.Errorf("authorization = %q", r.Header.Get("Authorization"))
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/accounts/acc/cfd_tunnel":
			if r.URL.Query().Get("name") != "coolify-server" || r.URL.Query().Get("is_deleted") != "false" {
				t.Errorf("query = %s", r.URL.RawQuery)
			}
			if existing {
				e17TunnelResponse(t, w, []map[string]any{{"id": "tunnel-1", "name": "coolify-server"}})
			} else {
				e17TunnelResponse(t, w, []map[string]any{})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/accounts/acc/cfd_tunnel/tunnel-1/token":
			e17TunnelResponse(t, w, "tunnel-token-1")
		case r.Method == http.MethodPost && r.URL.Path == "/accounts/acc/cfd_tunnel":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] != "coolify-server" || body["config_src"] != "cloudflare" {
				t.Errorf("create body = %v", body)
			}
			e17TunnelResponse(t, w, map[string]any{"id": "tunnel-2", "token": "tunnel-token-2"})
		default:
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := e17TunnelClient(server)

	id, token, created, err := client.FindOrCreate(context.Background(), "acc", "coolify-server")
	if err != nil {
		t.Fatal(err)
	}
	if id != "tunnel-1" || token != "tunnel-token-1" || created {
		t.Errorf("existing tunnel = %q %q %v", id, token, created)
	}

	existing = false
	id, token, created, err = client.FindOrCreate(context.Background(), "acc", "coolify-server")
	if err != nil {
		t.Fatal(err)
	}
	if id != "tunnel-2" || token != "tunnel-token-2" || !created {
		t.Errorf("created tunnel = %q %q %v", id, token, created)
	}

	want := []string{
		"GET /accounts/acc/cfd_tunnel",
		"GET /accounts/acc/cfd_tunnel/tunnel-1/token",
		"GET /accounts/acc/cfd_tunnel",
		"POST /accounts/acc/cfd_tunnel",
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("calls:\nwant %v\ngot  %v", want, calls)
	}
}

// TestTunnelClientConfiguresSSHIngress covers the configurations call.
func TestTunnelClientConfiguresSSHIngress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/accounts/acc/cfd_tunnel/tunnel-1/configurations" {
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Config struct {
				Ingress []map[string]string `json:"ingress"`
			} `json:"config"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Config.Ingress) != 2 ||
			body.Config.Ingress[0]["hostname"] != "ssh.example.com" ||
			body.Config.Ingress[0]["service"] != "ssh://localhost:22" ||
			body.Config.Ingress[1]["service"] != "http_status:404" {
			t.Errorf("ingress = %v", body.Config.Ingress)
		}
		e17TunnelResponse(t, w, map[string]any{})
	}))
	defer server.Close()

	if err := e17TunnelClient(server).Configure(context.Background(), "acc", "tunnel-1", "ssh.example.com", 22); err != nil {
		t.Fatal(err)
	}
}

// TestTunnelClientDeleteStoppedReportsPermission covers the delete retries and
// the permission warning of a 403.
func TestTunnelClientDeleteStoppedReportsPermission(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		switch {
		case strings.HasSuffix(r.URL.Path, "/connections"):
			e17TunnelResponse(t, w, []any{})
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"message":"denied"}]}`))
		}
	}))
	defer server.Close()

	warning := e17TunnelClient(server).DeleteStopped(context.Background(), "acc", "tunnel-1", "coolify-server")
	if warning == nil || !strings.Contains(*warning, "Account → Cloudflare Tunnel → Edit") {
		t.Fatalf("warning = %v", warning)
	}
	if attempts != 2 {
		t.Errorf("attempts = %d", attempts)
	}
}
