package mail_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"app/internal/mail"
)

type fakeSMTPOptions struct {
	advertiseSTARTTLS bool
	authModes         string
}

type fakeSMTPServer struct {
	listener net.Listener
	options  fakeSMTPOptions

	mu       sync.Mutex
	commands []string
	data     string
	done     chan struct{}
}

func startFakeSMTP(t *testing.T, options fakeSMTPOptions) *fakeSMTPServer {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := &fakeSMTPServer{listener: listener, options: options, done: make(chan struct{})}
	go server.serve()

	t.Cleanup(func() {
		listener.Close()
		select {
		case <-server.done:
		case <-time.After(2 * time.Second):
			t.Error("fake SMTP server did not stop")
		}
	})

	return server
}

func (s *fakeSMTPServer) hostPort() (string, int) {
	address := s.listener.Addr().(*net.TCPAddr)

	return address.IP.String(), address.Port
}

func (s *fakeSMTPServer) commandsSnapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.commands...)
}

func (s *fakeSMTPServer) messageData() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.data
}

func (s *fakeSMTPServer) record(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commands = append(s.commands, strings.TrimRight(line, "\r\n"))
}

func (s *fakeSMTPServer) serve() {
	defer close(s.done)

	conn, err := s.listener.Accept()
	if err != nil {
		return
	}
	defer conn.Close()

	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	send := func(line string) bool {
		_, err := writer.WriteString(line + "\r\n")
		if err == nil {
			err = writer.Flush()
		}

		return err == nil
	}
	if !send("220 fake ESMTP") {
		return
	}

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		s.record(line)
		command := strings.ToUpper(strings.TrimSpace(line))

		switch {
		case strings.HasPrefix(command, "EHLO"):
			writer.WriteString("250-fake\r\n")
			if s.options.authModes != "" {
				writer.WriteString("250-AUTH " + s.options.authModes + "\r\n")
			}
			if s.options.advertiseSTARTTLS {
				writer.WriteString("250-STARTTLS\r\n")
			}
			writer.WriteString("250 8BITMIME\r\n")
			if writer.Flush() != nil {
				return
			}
		case strings.HasPrefix(command, "HELO"):
			if !send("250 fake") {
				return
			}
		case strings.HasPrefix(command, "AUTH LOGIN"):
			if !send("334 VXNlcm5hbWU6") {
				return
			}
			for _, challenge := range []string{"334 UGFzc3dvcmQ6", "235 2.7.0 Authentication successful"} {
				answer, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				s.record(answer)
				if !send(challenge) {
					return
				}
			}
		case strings.HasPrefix(command, "AUTH PLAIN"):
			if !send("235 2.7.0 Authentication successful") {
				return
			}
		case strings.HasPrefix(command, "MAIL FROM"):
			if !send("250 2.1.0 Ok") {
				return
			}
		case strings.HasPrefix(command, "RCPT TO"):
			if !send("250 2.1.5 Ok") {
				return
			}
		case command == "DATA":
			if !send("354 End data with <CR><LF>.<CR><LF>") {
				return
			}
			var data strings.Builder
			for {
				dataLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if dataLine == ".\r\n" {
					break
				}
				data.WriteString(dataLine)
			}
			s.mu.Lock()
			s.data = data.String()
			s.mu.Unlock()
			if !send("250 2.0.0 Ok: queued") {
				return
			}
		case command == "QUIT":
			send("221 Bye")

			return
		default:
			if !send("250 Ok") {
				return
			}
		}
	}
}

func TestSMTPSendsPlainMessageWithoutStartTLS(t *testing.T) {
	server := startFakeSMTP(t, fakeSMTPOptions{advertiseSTARTTLS: true})
	host, port := server.hostPort()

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

	msg := mail.Message{
		From:    mail.Address{Name: "Coolify", Email: "hello@example.com"},
		To:      []mail.Address{{Email: "user@example.com"}},
		Cc:      []mail.Address{{Email: "cc@example.com"}, {Email: "user@example.com"}},
		Subject: "P-10 plain send",
		Text:    "Body of the P-10 gate.",
	}
	if err := transport.Send(context.Background(), msg); err != nil {
		t.Fatalf("send: %v", err)
	}

	commands := server.commandsSnapshot()
	assertCommandPrefix(t, commands, "EHLO coolify.test")
	assertCommandPrefix(t, commands, "MAIL FROM:<hello@example.com>")
	assertCommandPrefix(t, commands, "RCPT TO:<user@example.com>")
	assertCommandPrefix(t, commands, "RCPT TO:<cc@example.com>")

	for _, command := range commands {
		if strings.HasPrefix(strings.ToUpper(command), "STARTTLS") {
			t.Fatalf("encryption none issued STARTTLS: %v", commands)
		}
	}

	data := server.messageData()
	if !strings.Contains(data, "Subject: P-10 plain send\r\n") {
		t.Fatalf("subject missing from message:\n%s", data)
	}
	if body := decodeMessageBody(t, data); body != "Body of the P-10 gate." {
		t.Fatalf("body: %q", body)
	}
	if strings.Count(strings.Join(commands, "\n"), "RCPT TO:<user@example.com>") != 1 {
		t.Fatalf("duplicate recipient was sent: %v", commands)
	}
}

func TestSMTPAuthenticatesWithPlain(t *testing.T) {
	server := startFakeSMTP(t, fakeSMTPOptions{authModes: "PLAIN LOGIN"})
	host, port := server.hostPort()

	transport, err := mail.NewSMTPTransport(mail.SMTPConfig{
		Host:       host,
		Port:       port,
		Encryption: mail.EncryptionNone,
		Username:   "user",
		Password:   "secret",
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("transport: %v", err)
	}

	if err := transport.Send(context.Background(), basicMessage()); err != nil {
		t.Fatalf("send: %v", err)
	}

	var authLine string
	for _, command := range server.commandsSnapshot() {
		if strings.HasPrefix(strings.ToUpper(command), "AUTH PLAIN ") {
			authLine = command
		}
	}
	if authLine == "" {
		t.Fatalf("no AUTH PLAIN command: %v", server.commandsSnapshot())
	}

	payload, err := base64.StdEncoding.DecodeString(strings.TrimSpace(strings.TrimPrefix(authLine, "AUTH PLAIN ")))
	if err != nil {
		t.Fatalf("decode auth payload: %v", err)
	}
	if string(payload) != "\x00user\x00secret" {
		t.Fatalf("auth payload: %q", payload)
	}
}

func TestSMTPFallsBackToLogin(t *testing.T) {
	server := startFakeSMTP(t, fakeSMTPOptions{authModes: "LOGIN"})
	host, port := server.hostPort()

	transport, err := mail.NewSMTPTransport(mail.SMTPConfig{
		Host:       host,
		Port:       port,
		Encryption: mail.EncryptionNone,
		Username:   "user",
		Password:   "secret",
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("transport: %v", err)
	}

	if err := transport.Send(context.Background(), basicMessage()); err != nil {
		t.Fatalf("send: %v", err)
	}

	commands := server.commandsSnapshot()
	assertCommandPrefix(t, commands, "AUTH LOGIN")
	assertCommandPrefix(t, commands, base64.StdEncoding.EncodeToString([]byte("user")))
	assertCommandPrefix(t, commands, base64.StdEncoding.EncodeToString([]byte("secret")))
}

func TestSMTPConnectAddressOverridesTheHost(t *testing.T) {
	server := startFakeSMTP(t, fakeSMTPOptions{})
	_, port := server.hostPort()

	transport, err := mail.NewSMTPTransport(mail.SMTPConfig{
		Host:           "smtp.example.test",
		Port:           port,
		Encryption:     mail.EncryptionNone,
		ConnectAddress: "127.0.0.1",
		LocalDomain:    "coolify.test",
		Timeout:        5 * time.Second,
	})
	if err != nil {
		t.Fatalf("transport: %v", err)
	}

	if err := transport.Send(context.Background(), basicMessage()); err != nil {
		t.Fatalf("send: %v", err)
	}

	assertCommandPrefix(t, server.commandsSnapshot(), "EHLO coolify.test")
}

func TestNewSMTPTransportRejectsInvalidConnection(t *testing.T) {
	if _, err := mail.NewSMTPTransport(mail.SMTPConfig{Port: 25}); err == nil {
		t.Fatal("empty host accepted")
	}
	if _, err := mail.NewSMTPTransport(mail.SMTPConfig{Host: "smtp.example.com"}); err == nil {
		t.Fatal("port 0 accepted")
	}
	if _, err := mail.NewSMTPTransport(mail.SMTPConfig{Host: "smtp.example.com", Port: 70000}); err == nil {
		t.Fatal("port above 65535 accepted")
	}
}

func basicMessage() mail.Message {
	return mail.Message{
		From:    mail.Address{Email: "hello@example.com"},
		To:      []mail.Address{{Email: "user@example.com"}},
		Subject: "P-10 auth",
		Text:    "Auth test body.",
	}
}

func assertCommandPrefix(t *testing.T, commands []string, prefix string) {
	t.Helper()

	for _, command := range commands {
		if strings.HasPrefix(command, prefix) {
			return
		}
	}

	t.Fatalf("no command with prefix %q in %v", prefix, commands)
}

func decodeMessageBody(t *testing.T, data string) string {
	t.Helper()

	parts := strings.SplitN(data, "\r\n\r\n", 2)
	if len(parts) != 2 {
		t.Fatalf("message has no body:\n%s", data)
	}

	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(parts[1], "\r\n", ""))
	if err != nil {
		t.Fatalf("decode body: %v", err)
	}

	return string(decoded)
}
