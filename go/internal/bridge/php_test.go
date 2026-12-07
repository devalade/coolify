package bridge_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/bridge"
)

// requirePHP skips a test that cannot reach the PHP side of the bridge. The
// gate runs against the real App\Support\GoJobBridge, not a copy of it.
func requirePHP(t *testing.T) string {
	t.Helper()

	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not installed, so the PHP side of the bridge cannot run")
	}
	if _, err := os.Stat(filepath.Join("..", "..", "..", "app", "Support", "GoJobBridge.php")); err != nil {
		t.Skipf("the PHP side of the bridge is missing: %v", err)
	}

	return php
}

func runPHP(t *testing.T, php string, args []string, stdin []byte) string {
	t.Helper()

	command := exec.Command(php, args...)
	if stdin != nil {
		command.Stdin = bytes.NewReader(stdin)
	}

	var stderr bytes.Buffer
	command.Stderr = &stderr

	out, err := command.Output()
	if err != nil {
		t.Fatalf("php %v: %v\n%s", args, err, stderr.String())
	}

	return strings.TrimSpace(string(out))
}

// TestPHPDispatchesAJobThatGoRunsOnce is the gate of F-09: the real PHP class
// signs and sends a job, Go verifies and runs it, and the retry that the PHP
// sender makes keeps one run.
func TestPHPDispatchesAJobThatGoRunsOnce(t *testing.T) {
	php := requirePHP(t)
	key := newKey(t)

	var mu sync.Mutex
	var seen []bridge.Envelope

	server := httptest.NewServer(bridge.NewReceiver(key, map[string]bridge.Handler{
		"go-ping": func(_ context.Context, envelope bridge.Envelope) error {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, envelope)

			return nil
		},
	}))
	defer server.Close()

	id := "php-dispatch-0123456789abcdef"
	args := []string{"testdata/dispatch.php", server.URL, testAppKey, id}

	for attempt := 1; attempt <= 2; attempt++ {
		if got := runPHP(t, php, args, nil); got != id {
			t.Fatalf("attempt %d returned %q, want %q", attempt, got, id)
		}
	}

	mu.Lock()
	defer mu.Unlock()

	if len(seen) != 1 {
		t.Fatalf("Go ran the job %d times, want once", len(seen))
	}
	if seen[0].Job != "go-ping" || string(seen[0].Payload) != `{"resource":"app-1"}` {
		t.Fatalf("Go ran %+v, want go-ping with its payload", seen[0])
	}
}

// TestGoSignaturesVerifyInPHP proves the other direction: PHP builds the same
// canonical string as Go, and refuses a body or a timestamp that changed.
func TestGoSignaturesVerifyInPHP(t *testing.T) {
	php := requirePHP(t)
	key := newKey(t)
	now := time.Unix(1_700_000_000, 0)
	body, err := newEnvelope(t, "go-ping", map[string]string{"resource": "app-1"}, now).Body()
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}
	signature := key.Sign(now.Unix(), body)

	verify := func(body []byte, timestamp, at int64, signature string) string {
		args := []string{
			"testdata/verify.php",
			testAppKey,
			strconv.FormatInt(timestamp, 10),
			signature,
			strconv.FormatInt(at, 10),
		}

		return runPHP(t, php, args, body)
	}

	if got := verify(body, now.Unix(), now.Unix(), signature); got != "valid" {
		t.Fatalf("PHP verified the Go signature as %q", got)
	}
	if got := verify([]byte(`{"id":"tampered"}`), now.Unix(), now.Unix(), signature); got != "invalid" {
		t.Fatalf("PHP verified a tampered body as %q", got)
	}
	if got := verify(body, now.Unix(), now.Add(time.Hour).Unix(), signature); got != "invalid" {
		t.Fatalf("PHP verified an old signature as %q", got)
	}
}
