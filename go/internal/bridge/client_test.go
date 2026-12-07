package bridge_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"app/internal/bridge"
)

func TestClientSendsAJobTheReceiverRuns(t *testing.T) {
	key := newKey(t)
	var received bridge.Envelope
	var runs atomic.Int32

	receiver := bridge.NewReceiver(key, map[string]bridge.Handler{
		"go-ping": func(_ context.Context, envelope bridge.Envelope) error {
			received = envelope
			runs.Add(1)

			return nil
		},
	})

	server := httptest.NewServer(receiver)
	defer server.Close()

	client := bridge.NewClient(server.URL, key)
	id, err := client.DispatchJob(context.Background(), "go-ping", map[string]string{"resource": "app-1"})
	if err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	if received.ID != id {
		t.Fatalf("the job saw the id %q, want %q", received.ID, id)
	}
	if string(received.Payload) != `{"resource":"app-1"}` {
		t.Fatalf("the job saw the payload %s", received.Payload)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("the job ran %d times, want once", got)
	}
}

func TestClientKeepsTheIDAcrossRetries(t *testing.T) {
	key := newKey(t)
	var attempts atomic.Int32
	var mu sync.Mutex
	var ids []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read body: %v", err)

			return
		}
		envelope, err := bridge.DecodeEnvelope(body)
		if err != nil {
			t.Errorf("decode envelope: %v", err)

			return
		}

		mu.Lock()
		ids = append(ids, envelope.ID)
		mu.Unlock()

		if attempts.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)

			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := bridge.NewClient(server.URL, key)
	client.Delay = func(int) time.Duration { return 0 }

	envelope := newEnvelope(t, "go-ping", nil, time.Now())
	if err := client.Dispatch(context.Background(), envelope); err != nil {
		t.Fatalf("dispatch: %v", err)
	}

	if got := attempts.Load(); got != 3 {
		t.Fatalf("the client made %d attempts, want 3", got)
	}
	for _, id := range ids {
		if id != envelope.ID {
			t.Fatalf("an attempt used the id %q, want %q: attempts must be idempotent", id, envelope.ID)
		}
	}
}

func TestClientReportsARefusalWithoutRetrying(t *testing.T) {
	key := newKey(t)
	var attempts atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "failed"})
	}))
	defer server.Close()

	client := bridge.NewClient(server.URL, key)
	client.Delay = func(int) time.Duration { return 0 }

	err := client.Dispatch(context.Background(), newEnvelope(t, "go-ping", nil, time.Now()))
	var status *bridge.StatusError
	if !errors.As(err, &status) || status.Status != http.StatusUnauthorized {
		t.Fatalf("dispatch = %v, want a StatusError with 401", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("the client made %d attempts for a refusal, want 1", got)
	}
}

func TestClientNeedsAKeyAndAURL(t *testing.T) {
	envelope := newEnvelope(t, "go-ping", nil, time.Now())

	if err := bridge.NewClient("http://example.test", nil).Dispatch(context.Background(), envelope); err == nil {
		t.Fatal("a client without a key dispatched")
	}
	if err := bridge.NewClient("", newKey(t)).Dispatch(context.Background(), envelope); err == nil {
		t.Fatal("a client without a URL dispatched")
	}
}
