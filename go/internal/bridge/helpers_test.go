package bridge_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"app/internal/bridge"
)

// testAppKey is a valid 32-byte Laravel key in the "base64:" form.
const testAppKey = "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

type reply struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

func newKey(t *testing.T) *bridge.Key {
	t.Helper()

	key, err := bridge.NewKey(testAppKey)
	if err != nil {
		t.Fatalf("new key: %v", err)
	}

	return key
}

func newEnvelope(t *testing.T, job string, payload any, at time.Time) bridge.Envelope {
	t.Helper()

	envelope, err := bridge.NewEnvelope(job, payload, at)
	if err != nil {
		t.Fatalf("new envelope: %v", err)
	}

	return envelope
}

func signedRequest(t *testing.T, key *bridge.Key, envelope bridge.Envelope, at time.Time) *http.Request {
	t.Helper()

	body, err := envelope.Body()
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}

	timestamp := at.Unix()
	request := httptest.NewRequest(http.MethodPost, "/internal/jobs", bytes.NewReader(body))
	request.Header.Set(bridge.TimestampHeader, strconv.FormatInt(timestamp, 10))
	request.Header.Set(bridge.SignatureHeader, key.Sign(timestamp, body))

	return request
}

func deliver(t *testing.T, receiver *bridge.Receiver, key *bridge.Key, envelope bridge.Envelope, at time.Time) (int, reply) {
	t.Helper()

	response := httptest.NewRecorder()
	receiver.ServeHTTP(response, signedRequest(t, key, envelope, at))

	var decoded reply
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode reply %q: %v", response.Body.String(), err)
	}

	return response.Code, decoded
}
