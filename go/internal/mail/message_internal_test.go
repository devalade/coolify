package mail

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	netmail "net/mail"
	"strings"
	"testing"
	"time"
)

func testMessage() Message {
	return Message{
		From:    Address{Name: "Coolify", Email: "hello@example.com"},
		To:      []Address{{Name: "User", Email: "user@example.com"}},
		Subject: "Service is running again",
		Text:    "The service is running again.",
	}
}

func TestRenderTextMessage(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	body, err := testMessage().render(now, "message-id@example.com")
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	text := string(body)
	for _, header := range []string{
		"From: Coolify <hello@example.com>\r\n",
		"To: User <user@example.com>\r\n",
		"Subject: Service is running again\r\n",
		"Date: Mon, 07 Dec 2026 10:00:00 +0000\r\n",
		"Message-ID: <message-id@example.com>\r\n",
		"MIME-Version: 1.0\r\n",
		"Content-Transfer-Encoding: base64\r\n",
	} {
		if !strings.Contains(text, header) {
			t.Errorf("missing header %q in\n%s", header, text)
		}
	}

	message, err := netmail.ReadMessage(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	payload, err := io.ReadAll(message.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(payload), "\r\n", ""))
	if err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if string(decoded) != "The service is running again." {
		t.Fatalf("body: %q", decoded)
	}
}

func TestRenderMultipartAlternative(t *testing.T) {
	msg := testMessage()
	msg.HTML = "<p>The service is running again.</p>"

	body, err := msg.render(time.Now(), "id@example.com")
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	message, err := netmail.ReadMessage(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("parse message: %v", err)
	}
	mediaType, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("parse content type: %v", err)
	}
	if mediaType != "multipart/alternative" || params["boundary"] == "" {
		t.Fatalf("content type: %q %v", mediaType, params)
	}

	reader := multipart.NewReader(message.Body, params["boundary"])
	want := []string{"The service is running again.", "<p>The service is running again.</p>"}
	for _, expected := range want {
		part, err := reader.NextPart()
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		payload, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("read part: %v", err)
		}
		decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(payload), "\r\n", ""))
		if err != nil {
			t.Fatalf("decode part: %v", err)
		}
		if string(decoded) != expected {
			t.Fatalf("part: %q, want %q", decoded, expected)
		}
	}
}

func TestRenderStripsNewlinesFromHeaders(t *testing.T) {
	msg := testMessage()
	msg.Subject = "Hello\r\nBcc: evil@example.com"

	body, err := msg.render(time.Now(), "id@example.com")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if strings.Contains(string(body), "\r\nBcc: evil@example.com") {
		t.Fatalf("header injection survived:\n%s", body)
	}
	if !strings.Contains(string(body), "Subject: Hello Bcc: evil@example.com\r\n") {
		t.Fatalf("subject not flattened:\n%s", body)
	}
}

func TestRenderRejectsIncompleteMessages(t *testing.T) {
	msg := testMessage()
	msg.From = Address{}
	if _, err := msg.render(time.Now(), "id"); err == nil {
		t.Fatal("message without sender rendered")
	}

	msg = testMessage()
	msg.To = nil
	if _, err := msg.render(time.Now(), "id"); err == nil {
		t.Fatal("message without recipients rendered")
	}
}
