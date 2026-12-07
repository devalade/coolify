package bridge_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"app/internal/bridge"
)

func TestEnvelopeRoundTripsThroughItsBody(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	envelope := newEnvelope(t, "go-ping", map[string]string{"resource": "app-1"}, at)

	body, err := envelope.Body()
	if err != nil {
		t.Fatalf("body: %v", err)
	}

	decoded, err := bridge.DecodeEnvelope(body)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	if decoded.ID != envelope.ID || decoded.Job != "go-ping" || decoded.CreatedAt != at.Unix() {
		t.Fatalf("decoded = %+v, want %+v", decoded, envelope)
	}
	if string(decoded.Payload) != `{"resource":"app-1"}` {
		t.Fatalf("payload = %s, want the JSON object", decoded.Payload)
	}
}

func TestEnvelopeGivesEveryJobItsOwnID(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)

	first := newEnvelope(t, "go-ping", nil, at)
	second := newEnvelope(t, "go-ping", nil, at)

	if first.ID == second.ID {
		t.Fatalf("both envelopes have the id %q", first.ID)
	}
	if string(first.Payload) != `{}` {
		t.Fatalf("nil payload = %s, want an empty object", first.Payload)
	}
}

func TestDecodeEnvelopeRejectsAMalformedDocument(t *testing.T) {
	cases := map[string]string{
		"not json":     `{`,
		"no id":        `{"job":"go-ping","payload":{},"created_at":1}`,
		"bad job":      `{"id":"0123456789abcdef","job":"Go Ping","payload":{},"created_at":1}`,
		"bad payload":  `{"id":"0123456789abcdef","job":"go-ping","payload":nope,"created_at":1}`,
		"no timestamp": `{"id":"0123456789abcdef","job":"go-ping","payload":{}}`,
	}

	for name, body := range cases {
		if _, err := bridge.DecodeEnvelope([]byte(body)); err == nil {
			t.Fatalf("%s: DecodeEnvelope accepted %s", name, body)
		}
	}
}

func TestNewEnvelopeRejectsAJobNameTheReceiverWouldRefuse(t *testing.T) {
	if _, err := bridge.NewEnvelope("Go Ping", nil, time.Now()); err == nil {
		t.Fatal("NewEnvelope accepted a job name with a space")
	}
}

func TestEnvelopeBodyIsStable(t *testing.T) {
	envelope := newEnvelope(t, "go-ping", map[string]any{"b": 2, "a": 1}, time.Unix(1_700_000_000, 0))

	first, err := envelope.Body()
	if err != nil {
		t.Fatalf("first body: %v", err)
	}
	second, err := envelope.Body()
	if err != nil {
		t.Fatalf("second body: %v", err)
	}

	if string(first) != string(second) {
		t.Fatalf("bodies differ: %s vs %s", first, second)
	}
	if !json.Valid(first) || !strings.Contains(string(first), `"created_at":1700000000`) {
		t.Fatalf("body = %s", first)
	}
}
