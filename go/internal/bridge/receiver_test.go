package bridge_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"app/internal/bridge"
)

func TestReceiverRunsAJobOnceForARetry(t *testing.T) {
	key := newKey(t)
	now := time.Unix(1_700_000_000, 0)
	var runs atomic.Int32

	receiver := bridge.NewReceiver(key, map[string]bridge.Handler{
		"go-ping": func(context.Context, bridge.Envelope) error {
			runs.Add(1)

			return nil
		},
	})
	receiver.Now = func() time.Time { return now }

	envelope := newEnvelope(t, "go-ping", nil, now)

	if status, reply := deliver(t, receiver, key, envelope, now); status != http.StatusOK || reply.Status != bridge.StatusDone {
		t.Fatalf("first delivery = %d %+v, want 200 done", status, reply)
	}
	if status, reply := deliver(t, receiver, key, envelope, now); status != http.StatusOK || reply.Status != bridge.StatusDuplicate {
		t.Fatalf("retry = %d %+v, want 200 duplicate", status, reply)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("the job ran %d times, want once", got)
	}
}

func TestReceiverRefusesAnUnsignedOrTamperedRequest(t *testing.T) {
	key := newKey(t)
	now := time.Unix(1_700_000_000, 0)
	var runs atomic.Int32

	receiver := bridge.NewReceiver(key, map[string]bridge.Handler{
		"go-ping": func(context.Context, bridge.Envelope) error {
			runs.Add(1)

			return nil
		},
	})
	receiver.Now = func() time.Time { return now }

	envelope := newEnvelope(t, "go-ping", nil, now)
	signed := signedRequest(t, key, envelope, now)

	unsigned := httptest.NewRecorder()
	receiver.ServeHTTP(unsigned, httptest.NewRequest(http.MethodPost, "/internal/jobs", signed.Body))
	if unsigned.Code != http.StatusUnauthorized {
		t.Fatalf("unsigned request = %d, want 401", unsigned.Code)
	}

	// The headers of the signed request over the body of another one.
	otherBody, err := newEnvelope(t, "go-ping", map[string]int{"x": 1}, now).Body()
	if err != nil {
		t.Fatalf("encode the other envelope: %v", err)
	}
	tampered := httptest.NewRequest(http.MethodPost, "/internal/jobs", bytes.NewReader(otherBody))
	tampered.Header = signed.Header.Clone()

	response := httptest.NewRecorder()
	receiver.ServeHTTP(response, tampered)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("tampered request = %d, want 401", response.Code)
	}

	if got := runs.Load(); got != 0 {
		t.Fatalf("the job ran %d times for refused requests", got)
	}
}

func TestReceiverRefusesAStaleSignature(t *testing.T) {
	key := newKey(t)
	signedAt := time.Unix(1_700_000_000, 0)
	now := signedAt.Add(time.Hour)

	receiver := bridge.NewReceiver(key, map[string]bridge.Handler{
		"go-ping": func(context.Context, bridge.Envelope) error {
			t.Fatal("the stale job ran")

			return nil
		},
	})
	receiver.Now = func() time.Time { return now }

	if status, _ := deliver(t, receiver, key, newEnvelope(t, "go-ping", nil, signedAt), signedAt); status != http.StatusUnauthorized {
		t.Fatalf("stale delivery = %d, want 401", status)
	}
}

func TestReceiverRefusesAJobItDoesNotHave(t *testing.T) {
	key := newKey(t)
	now := time.Unix(1_700_000_000, 0)

	receiver := bridge.NewReceiver(key, map[string]bridge.Handler{})
	receiver.Now = func() time.Time { return now }

	if status, reply := deliver(t, receiver, key, newEnvelope(t, "go-ping", nil, now), now); status != http.StatusNotFound || reply.Error == "" {
		t.Fatalf("unknown job = %d %+v, want 404", status, reply)
	}
}

func TestReceiverRunsAgainAfterAJobFailure(t *testing.T) {
	key := newKey(t)
	now := time.Unix(1_700_000_000, 0)
	var runs atomic.Int32

	receiver := bridge.NewReceiver(key, map[string]bridge.Handler{
		"go-ping": func(context.Context, bridge.Envelope) error {
			if runs.Add(1) == 1 {
				return errors.New("the server refused the connection")
			}

			return nil
		},
	})
	receiver.Now = func() time.Time { return now }

	envelope := newEnvelope(t, "go-ping", nil, now)

	if status, _ := deliver(t, receiver, key, envelope, now); status != http.StatusInternalServerError {
		t.Fatalf("failed run = %d, want 500", status)
	}
	if status, reply := deliver(t, receiver, key, envelope, now); status != http.StatusOK || reply.Status != bridge.StatusDone {
		t.Fatalf("retried run = %d %+v, want 200 done", status, reply)
	}
	if got := runs.Load(); got != 2 {
		t.Fatalf("the job ran %d times, want twice", got)
	}
}

func TestReceiverRunsOneDeliveryOfAJobAtATime(t *testing.T) {
	key := newKey(t)
	now := time.Unix(1_700_000_000, 0)
	var runs atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	receiver := bridge.NewReceiver(key, map[string]bridge.Handler{
		"go-ping": func(context.Context, bridge.Envelope) error {
			runs.Add(1)
			close(started)
			<-release

			return nil
		},
	})
	receiver.Now = func() time.Time { return now }

	envelope := newEnvelope(t, "go-ping", nil, now)
	firstRequest := signedRequest(t, key, envelope, now)
	first := make(chan *httptest.ResponseRecorder, 1)

	go func() {
		response := httptest.NewRecorder()
		receiver.ServeHTTP(response, firstRequest)
		first <- response
	}()

	<-started

	if status, reply := deliver(t, receiver, key, envelope, now); status != http.StatusAccepted || reply.Status != bridge.StatusRunning {
		t.Fatalf("concurrent delivery = %d %+v, want 202 running", status, reply)
	}

	close(release)
	response := <-first

	var firstReply reply
	if err := json.Unmarshal(response.Body.Bytes(), &firstReply); err != nil {
		t.Fatalf("decode first reply %q: %v", response.Body.String(), err)
	}
	if response.Code != http.StatusOK || firstReply.Status != bridge.StatusDone {
		t.Fatalf("first delivery = %d %+v, want 200 done", response.Code, firstReply)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("the job ran %d times, want once", got)
	}
}
