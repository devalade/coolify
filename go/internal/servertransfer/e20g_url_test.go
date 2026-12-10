package servertransfer

import (
	"context"
	"testing"
)

// TestE20gNormalizeTargetURLKeepsThePortOfALoopbackHost is the gate of the
// first E-20g fix: rewriting localhost to host.docker.internal used to read the
// port after it replaced the host, so the reachable target lost its port.
func TestE20gNormalizeTargetURLKeepsThePortOfALoopbackHost(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	previous := e20gInsideContainer
	e20gInsideContainer = func() bool { return true }
	t.Cleanup(func() { e20gInsideContainer = previous })

	cases := []struct{ target, want string }{
		{"http://localhost:8000", "http://host.docker.internal:8000"},
		{"http://localhost:8000/", "http://host.docker.internal:8000"},
		{"http://127.0.0.1:8080/coolify", "http://host.docker.internal:8080/coolify"},
		{"http://localhost", "http://host.docker.internal"},
	}
	for _, testCase := range cases {
		got, err := e20dNormalizeTargetURL(context.Background(), testCase.target, nil)
		if err != nil {
			t.Fatalf("normalize %q: %v", testCase.target, err)
		}
		if got != testCase.want {
			t.Errorf("normalize %q = %q, want %q", testCase.target, got, testCase.want)
		}
	}
}

// TestE20gLoopbackHostStaysOutsideAContainer proves the rewrite only happens
// when a container reaches the host.
func TestE20gLoopbackHostStaysOutsideAContainer(t *testing.T) {
	if got, ok := e20gRewriteLoopbackHost("http://localhost:8000/coolify", false); ok || got != "http://localhost:8000/coolify" {
		t.Fatalf("outside a container the URL changed to %q (rewritten %v)", got, ok)
	}
	if got, ok := e20gRewriteLoopbackHost("https://coolify.example.com", true); ok || got != "https://coolify.example.com" {
		t.Fatalf("a public URL changed to %q (rewritten %v)", got, ok)
	}
}
