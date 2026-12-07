package routing_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/web"
	"go.laravel.com/webtest"

	"app/config/routing"
)

func TestFromEnvReadsTheFlaggedPrefixesAndTheUpstream(t *testing.T) {
	env := config.NewEnv(map[string]string{
		"GO_ROUTE_PREFIXES": "/api/v1, webhooks/ ",
		"GO_ROUTE_UPSTREAM": "http://coolify:8080",
	})

	split := routing.FromEnv(env)

	if err := env.Err(); err != nil {
		t.Fatalf("FromEnv reported %v", err)
	}
	if got := split.Upstream.String(); got != "http://coolify:8080" {
		t.Errorf("upstream is %q, want http://coolify:8080", got)
	}

	for path, want := range map[string]bool{
		"/api/v1":          true,
		"/api/v1/teams":    true,
		"/webhooks":        true,
		"/webhooks/github": true,
		"/api/v10":         false,
		"/api":             false,
		"/dashboard":       false,
	} {
		if got := split.RoutesToGo(path); got != want {
			t.Errorf("RoutesToGo(%q) is %t, want %t", path, got, want)
		}
	}
}

func TestAnInvalidUpstreamLeavesTheProxyOff(t *testing.T) {
	env := config.NewEnv(map[string]string{"GO_ROUTE_UPSTREAM": "coolify:8080"})

	split := routing.FromEnv(env)

	if env.Err() == nil {
		t.Error("an upstream without a scheme is accepted")
	}
	if split.Middleware() != nil {
		t.Error("an invalid upstream still forwards requests")
	}
}

func TestAFlaggedPrefixReachesGoAndTheRestReachesPHP(t *testing.T) {
	php := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/dashboard", http.StatusFound)

			return
		}

		http.SetCookie(w, &http.Cookie{Name: "coolify_session", Value: "from-php", Path: "/"})
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "php %s %s %s", r.Method, r.URL.RequestURI(), body)
	}))
	defer php.Close()

	upstream, err := url.Parse(php.URL)
	if err != nil {
		t.Fatal(err)
	}

	goApp := web.Handler(func(r *web.Request) *web.Response {
		return web.Text("go " + r.URL.Path)
	})
	split := routing.Config{Prefixes: []string{"/api/v1"}, Upstream: upstream}
	front := webtest.New(t, &web.Kernel{Handler: goApp.Through(split.Middleware())})

	front.Get("/api/v1/teams").AssertOK().AssertSee("go /api/v1/teams")
	front.Get("/api/v10").AssertOK().AssertSee("php GET /api/v10")
	front.PostBody("/projects/1/deploy?force=1", "text/plain", []byte("payload")).
		AssertOK().
		AssertSee("php POST /projects/1/deploy?force=1 payload")
	front.Get("/dashboard").AssertOK().AssertCookie("coolify_session", "from-php")
	front.WithoutRedirects().Get("/redirect").AssertStatus(http.StatusFound).AssertHeader("Location", "/dashboard")
}
