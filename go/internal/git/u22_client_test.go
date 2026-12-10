package git

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"app/internal/netpolicy"
)

func u22Get(c *Client, url string) (*Response, error) {
	return c.do(context.Background(), callSpec{}, http.MethodGet, url, nil, nil)
}

// u22Reached counts the requests a server answers.
func u22Reached(handler http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		handler(w, r)
	}))

	return server, &count
}

func TestU22ClientRefusesLoopbackAndMetadataAtRequestTime(t *testing.T) {
	server, reached := u22Reached(func(http.ResponseWriter, *http.Request) {})
	defer server.Close()

	if _, err := u22Get(NewClient(), server.URL); !errors.Is(err, netpolicy.ErrPrivate) {
		t.Fatalf("loopback provider = %v, want refused", err)
	}
	if reached.Load() != 0 {
		t.Fatal("the loopback server was reached")
	}

	if _, err := u22Get(NewClient(), "http://169.254.169.254/latest/meta-data"); !errors.Is(err, netpolicy.ErrLinkLocal) {
		t.Fatalf("metadata provider = %v, want link-local", err)
	}
}

func TestU22ClientChecksTheAnswerOfEveryRequest(t *testing.T) {
	server, reached := u22Reached(func(http.ResponseWriter, *http.Request) {})
	defer server.Close()

	// The host was public when the source was saved. It resolves to loopback
	// now, which is what DNS rebinding does.
	rebound := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]

	if _, err := u22Get(newClient(rebound), "http://git.example.com:"+port+"/"); !errors.Is(err, netpolicy.ErrPrivate) {
		t.Fatalf("rebound host = %v, want refused", err)
	}
	if reached.Load() != 0 {
		t.Fatal("the rebound target was reached")
	}
}

// u22PlainClient is a client that keeps the redirect rule but reaches
// loopback, so a test server can play the provider.
func u22PlainClient() *Client {
	client := NewClient()
	client.HTTP.Transport = http.DefaultTransport

	return client
}

func TestU22ClientRefusesARedirectToAnotherOrigin(t *testing.T) {
	elsewhere, reached := u22Reached(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "secret") })
	defer elsewhere.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer provider.Close()

	_, err := u22Get(u22PlainClient(), provider.URL)
	if err == nil || !strings.Contains(err.Error(), "refused a redirect to another host") {
		t.Fatalf("cross-origin redirect = %v, want refused", err)
	}
	if reached.Load() != 0 {
		t.Fatal("the redirect target was reached")
	}
}

func TestU22ClientFollowsFiveSameOriginRedirects(t *testing.T) {
	hops := 5
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var step int
		if _, err := fmt.Sscanf(r.URL.Path, "/hop/%d", &step); err == nil && step < hops {
			http.Redirect(w, r, fmt.Sprintf("/hop/%d", step+1), http.StatusFound)

			return
		}
		fmt.Fprint(w, "done")
	}))
	defer provider.Close()

	response, err := u22Get(u22PlainClient(), provider.URL+"/hop/0")
	if err != nil || string(response.Body) != "done" {
		t.Fatalf("five redirects = %v, %v", response, err)
	}

	hops = 6
	if _, err := u22Get(u22PlainClient(), provider.URL+"/hop/0"); err == nil || !strings.Contains(err.Error(), "stopped after 5 redirects") {
		t.Fatalf("six redirects = %v, want stopped", err)
	}
}
