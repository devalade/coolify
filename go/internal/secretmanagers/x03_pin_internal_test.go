package secretmanagers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"
)

// TestX03PinnedClient proves that a self-hosted client reaches the address the
// URL check approved, not the address the hostname resolves to now, and that it
// refuses a redirect.
func TestX03PinnedClient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "https://elsewhere.example/", http.StatusFound)

			return
		}
		_, _ = io.WriteString(w, "pinned")
	}))
	defer server.Close()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse the test server URL: %v", err)
	}

	client := newPinnedHTTPClient(2*time.Second, 2*time.Second, &Pin{
		Host:      "infisical.acme.test",
		Addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
	})
	base := "http://infisical.acme.test:" + parsed.Port()

	response, err := client.Get(base + "/")
	if err != nil {
		t.Fatalf("pinned request: %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if string(body) != "pinned" {
		t.Fatalf("body = %q", body)
	}

	redirect, err := client.Get(base + "/redirect")
	if err != nil {
		t.Fatalf("redirect request: %v", err)
	}
	defer redirect.Body.Close()
	if redirect.StatusCode != http.StatusFound {
		t.Fatalf("redirect status = %d, want %d", redirect.StatusCode, http.StatusFound)
	}
}
