package sentinel_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"app/internal/sentinel"
)

func TestE24TrafficTransportBuildsTheRemoteCommand(t *testing.T) {
	ctx := context.Background()
	executor := &e24Executor{output: `{"requests":1}`}
	transport := sentinel.TrafficTransport{
		Remote: executor,
		Target: sentinel.Target{UUID: "server-e24", Token: "token-abc"},
		Cache:  sentinel.NewMemoryStore(),
	}
	requestURL := "http://localhost:8888/api/app/uuid-app/traffic/overview?from=2026-05-03T12:35:00Z&to=2026-05-04T12:35:00Z"

	body, err := transport.Fetch(ctx, requestURL)
	if err != nil {
		t.Fatal(err)
	}
	if body != `{"requests":1}` {
		t.Fatalf("body = %q", body)
	}
	if !strings.HasPrefix(executor.lastCommand, "docker exec -i coolify-sentinel curl -sS --connect-timeout 3 --max-time 10 -H @- \"") {
		t.Fatalf("command = %q, want the traffic curl prefix", executor.lastCommand)
	}
	if !strings.Contains(executor.lastCommand, "\""+requestURL+"\"") {
		t.Fatalf("command = %q, want the URL double-quoted so the query's & is not a shell operator", executor.lastCommand)
	}
	if !strings.Contains(executor.lastCommand, "<<'COOLIFY_SENTINEL_AUTH'\nAuthorization: Bearer token-abc\nCOOLIFY_SENTINEL_AUTH") {
		t.Fatalf("command = %q, want the token on stdin", executor.lastCommand)
	}
}

func TestE24TrafficTransportSplitsBatchResponses(t *testing.T) {
	ctx := context.Background()
	// The batch script prints the record separator after every response, so the
	// raw output has an empty trailing piece.
	executor := &e24Executor{output: "{\"requests\":1}\x1e{\"requests\":2}\x1e"}
	transport := sentinel.TrafficTransport{
		Remote: executor,
		Target: sentinel.Target{UUID: "server-e24", Token: "token-abc"},
		Cache:  sentinel.NewMemoryStore(),
	}

	responses, err := transport.FetchBatch(ctx, []string{
		"http://localhost:8888/api/traffic/overview",
		"http://localhost:8888/api/traffic/paths",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(responses) != 2 || responses[1] != `{"requests":2}` {
		t.Fatalf("responses = %v", responses)
	}
	if !strings.Contains(executor.lastCommand, "\nprintf '\\036'") {
		t.Fatalf("command = %q, want the record separator between responses", executor.lastCommand)
	}
}

func TestE24TrafficTransportRemembersAnUnavailableServer(t *testing.T) {
	ctx := context.Background()
	executor := &e24Executor{err: errors.New("ssh: connect: Connection refused")}
	transport := sentinel.TrafficTransport{
		Remote: executor,
		Target: sentinel.Target{UUID: "server-e24", Token: "token-abc"},
		Cache:  sentinel.NewMemoryStore(),
	}
	requestURL := "http://localhost:8888/api/traffic/overview"

	if _, err := transport.Fetch(ctx, requestURL); err == nil {
		t.Fatal("a failed fetch must return an error")
	}
	if _, err := transport.Fetch(ctx, requestURL); !errors.Is(err, sentinel.ErrTrafficUnavailable) {
		t.Fatalf("second error = %v, want ErrTrafficUnavailable", err)
	}
	if executor.calls != 1 {
		t.Fatalf("calls = %d, want 1 (the cooldown skips the second read)", executor.calls)
	}

	unreachable := sentinel.TrafficTransport{
		Remote: &e24Executor{output: `{}`},
		Target: sentinel.Target{UUID: "server-e24", Token: "token-abc", Unreachable: true},
		Cache:  sentinel.NewMemoryStore(),
	}
	if _, err := unreachable.Fetch(ctx, requestURL); !errors.Is(err, sentinel.ErrServerUnreachable) {
		t.Fatalf("error = %v, want ErrServerUnreachable", err)
	}
}

func TestE24TrafficTransportNormalizesNull(t *testing.T) {
	ctx := context.Background()
	transport := sentinel.TrafficTransport{
		Remote: &e24Executor{output: "null\n"},
		Target: sentinel.Target{UUID: "server-e24", Token: "token-abc"},
		Cache:  sentinel.NewMemoryStore(),
	}

	body, err := transport.Fetch(ctx, "http://localhost:8888/api/traffic/overview")
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		t.Fatalf("body = %q, want empty for a literal null", body)
	}
}
