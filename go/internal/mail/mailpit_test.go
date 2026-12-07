package mail_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"app/internal/mail"
)

// TestSendsToMailpit is the P-10 gate: a real SMTP send to the Mailpit dev
// server. It skips when Mailpit is not running, so the suite stays runnable
// without the dev services.
func TestSendsToMailpit(t *testing.T) {
	address := os.Getenv("MAILPIT_SMTP_ADDR")
	if address == "" {
		address = "127.0.0.1:1025"
	}

	probe, err := net.DialTimeout("tcp", address, 500*time.Millisecond)
	if err != nil {
		t.Skipf("Mailpit is not listening on %s: %v", address, err)
	}
	probe.Close()

	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatalf("split Mailpit address %q: %v", address, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("Mailpit port %q: %v", portText, err)
	}

	transport, err := mail.NewSMTPTransport(mail.SMTPConfig{
		Host:        host,
		Port:        port,
		Encryption:  mail.EncryptionNone,
		LocalDomain: "coolify.test",
		Timeout:     5 * time.Second,
	})
	if err != nil {
		t.Fatalf("transport: %v", err)
	}

	subject := fmt.Sprintf("P-10 mail gate %d", time.Now().UnixNano())
	message := mail.Message{
		From:    mail.Address{Name: "Coolify", Email: "hello@example.com"},
		To:      []mail.Address{{Email: "gate@example.com"}},
		Subject: subject,
		Text:    "Port P-10 delivers mail to Mailpit.",
	}
	if err := transport.Send(context.Background(), message); err != nil {
		t.Fatalf("send to Mailpit: %v", err)
	}

	apiURL := os.Getenv("MAILPIT_API_URL")
	if apiURL == "" {
		apiURL = "http://127.0.0.1:8025"
	}

	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if mailpitHasSubject(t, client, apiURL, subject) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("Mailpit did not show the message %q", subject)
}

func mailpitHasSubject(t *testing.T, client *http.Client, apiURL, subject string) bool {
	t.Helper()

	response, err := client.Get(apiURL + "/api/v1/messages?limit=100")
	if err != nil {
		t.Fatalf("read Mailpit messages: %v", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		t.Fatalf("Mailpit messages status: %d", response.StatusCode)
	}

	var payload struct {
		Messages []struct {
			Subject string `json:"Subject"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode Mailpit messages: %v", err)
	}

	for _, message := range payload.Messages {
		if message.Subject == subject {
			return true
		}
	}

	return false
}
