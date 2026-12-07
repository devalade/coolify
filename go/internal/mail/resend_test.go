package mail_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"app/internal/mail"
)

func TestResendSendsMessage(t *testing.T) {
	var gotRequest struct {
		From    string   `json:"from"`
		To      []string `json:"to"`
		Cc      []string `json:"cc"`
		Subject string   `json:"subject"`
		HTML    string   `json:"html"`
		Text    string   `json:"text"`
	}
	var gotAuth, gotMethod, gotPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotMethod = r.Method
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotRequest); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"email-123"}`))
	}))
	defer server.Close()

	transport, err := mail.NewResendTransport(mail.ResendConfig{APIKey: "re_test", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("transport: %v", err)
	}

	message := mail.Message{
		From:    mail.Address{Name: "Coolify", Email: "hello@example.com"},
		To:      []mail.Address{{Email: "user@example.com"}},
		Cc:      []mail.Address{{Email: "cc@example.com"}},
		Subject: "Deployment failed",
		HTML:    "<p>Deployment failed.</p>",
		Text:    "Deployment failed.",
	}
	if err := transport.Send(context.Background(), message); err != nil {
		t.Fatalf("send: %v", err)
	}

	if gotMethod != http.MethodPost || gotPath != "/emails" {
		t.Fatalf("request: %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer re_test" {
		t.Fatalf("authorization: %q", gotAuth)
	}
	if gotRequest.From != "Coolify <hello@example.com>" {
		t.Fatalf("from: %q", gotRequest.From)
	}
	if len(gotRequest.To) != 1 || gotRequest.To[0] != "user@example.com" {
		t.Fatalf("to: %v", gotRequest.To)
	}
	if len(gotRequest.Cc) != 1 || gotRequest.Cc[0] != "cc@example.com" {
		t.Fatalf("cc: %v", gotRequest.Cc)
	}
	if gotRequest.Subject != "Deployment failed" || gotRequest.HTML != "<p>Deployment failed.</p>" || gotRequest.Text != "Deployment failed." {
		t.Fatalf("payload: %+v", gotRequest)
	}
}

func TestResendReturnsTheAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"name":"validation_error","message":"Invalid from address"}`))
	}))
	defer server.Close()

	transport, err := mail.NewResendTransport(mail.ResendConfig{APIKey: "re_test", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("transport: %v", err)
	}

	err = transport.Send(context.Background(), basicMessage())

	var apiError *mail.ResendError
	if !errors.As(err, &apiError) {
		t.Fatalf("error type: %v", err)
	}
	if apiError.StatusCode != http.StatusUnprocessableEntity || apiError.Name != "validation_error" || apiError.Message != "Invalid from address" {
		t.Fatalf("error: %+v", apiError)
	}
}

func TestResendRejectsAnAnswerWithoutID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	transport, err := mail.NewResendTransport(mail.ResendConfig{APIKey: "re_test", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("transport: %v", err)
	}

	if err := transport.Send(context.Background(), basicMessage()); err == nil {
		t.Fatal("empty response accepted")
	}
}

func TestNewResendTransportRequiresAPIKey(t *testing.T) {
	if _, err := mail.NewResendTransport(mail.ResendConfig{}); err == nil {
		t.Fatal("empty API key accepted")
	}
}
