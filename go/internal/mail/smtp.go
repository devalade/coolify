package mail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"
)

// SMTPConfig is the connection of one SMTP server. Encryption is one of
// EncryptionNone, EncryptionSTARTTLS, EncryptionTLS, or empty to use the
// defaults: implicit TLS on port 465, opportunistic STARTTLS otherwise.
type SMTPConfig struct {
	Host           string
	Port           int
	Encryption     string
	Username       string
	Password       string
	Timeout        time.Duration
	LocalDomain    string
	ConnectAddress string
	TLSConfig      *tls.Config
}

// SMTPTransport sends mail over SMTP.
type SMTPTransport struct {
	Config SMTPConfig
}

// NewSMTPTransport validates the connection fields and returns the transport.
func NewSMTPTransport(cfg SMTPConfig) (*SMTPTransport, error) {
	if NormalizeHost(cfg.Host) == "" {
		return nil, errors.New("mail: smtp host is empty")
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return nil, fmt.Errorf("mail: smtp port %d is invalid", cfg.Port)
	}

	return &SMTPTransport{Config: cfg}, nil
}

// Send delivers msg. With encryption "none" the connection never issues
// STARTTLS, even when the server offers it.
func (t *SMTPTransport) Send(ctx context.Context, msg Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	payload, err := msg.Render()
	if err != nil {
		return fmt.Errorf("render mail: %w", err)
	}

	host := NormalizeHost(t.Config.Host)
	conn, err := t.dial(ctx, host)
	if err != nil {
		return fmt.Errorf("connect to smtp host %s: %w", host, err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("start smtp client: %w", err)
	}
	defer client.Close()

	if err := client.Hello(t.localDomain()); err != nil {
		return fmt.Errorf("smtp hello: %w", err)
	}

	if !implicitTLS(t.Config) && encryptionMode(t.Config) != EncryptionNone {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(t.tlsConfig(host)); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		}
	}

	if t.Config.Username != "" {
		if err := client.Auth(t.auth()); err != nil {
			return fmt.Errorf("smtp authenticate: %w", err)
		}
	}

	if err := client.Mail(msg.From.Email); err != nil {
		return fmt.Errorf("smtp mail from %s: %w", msg.From.Email, err)
	}
	for _, recipient := range recipients(msg) {
		if err := client.Rcpt(recipient.Email); err != nil {
			return fmt.Errorf("smtp recipient %s: %w", recipient.Email, err)
		}
	}

	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := writer.Write(payload); err != nil {
		writer.Close()

		return fmt.Errorf("smtp write message: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("smtp finish message: %w", err)
	}

	if err := client.Quit(); err != nil {
		return fmt.Errorf("smtp quit: %w", err)
	}

	return nil
}

func (t *SMTPTransport) dial(ctx context.Context, host string) (net.Conn, error) {
	connectHost := host
	if t.Config.ConnectAddress != "" {
		connectHost = NormalizeIPAddress(t.Config.ConnectAddress)
	}
	address := net.JoinHostPort(connectHost, strconv.Itoa(t.Config.Port))

	dialer := &net.Dialer{Timeout: t.Config.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}

	timeout := t.effectiveTimeout(ctx)
	if implicitTLS(t.Config) {
		tlsConn := tls.Client(conn, t.tlsConfig(host))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			conn.Close()

			return nil, err
		}
		conn = tlsConn
	}

	if timeout > 0 {
		conn = &deadlineConn{Conn: conn, timeout: timeout}
	}

	return conn, nil
}

func (t *SMTPTransport) effectiveTimeout(ctx context.Context) time.Duration {
	timeout := t.Config.Timeout
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if timeout <= 0 || remaining < timeout {
			timeout = remaining
		}
	}

	return timeout
}

func (t *SMTPTransport) tlsConfig(host string) *tls.Config {
	if t.Config.TLSConfig != nil {
		cfg := t.Config.TLSConfig.Clone()
		if cfg.ServerName == "" {
			cfg.ServerName = host
		}

		return cfg
	}

	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
}

func (t *SMTPTransport) localDomain() string {
	if domain := strings.TrimSpace(t.Config.LocalDomain); domain != "" {
		return domain
	}

	if hostname, err := os.Hostname(); err == nil && hostname != "" {
		return hostname
	}

	return "localhost"
}

func (t *SMTPTransport) auth() smtp.Auth {
	return &esmtpAuth{username: t.Config.Username, password: t.Config.Password}
}

func recipients(msg Message) []Address {
	seen := map[string]bool{}
	all := make([]Address, 0, len(msg.To)+len(msg.Cc)+len(msg.Bcc))
	for _, group := range [][]Address{msg.To, msg.Cc, msg.Bcc} {
		for _, address := range group {
			if address.Email == "" || seen[address.Email] {
				continue
			}
			seen[address.Email] = true
			all = append(all, address)
		}
	}

	return all
}

// deadlineConn applies the SMTP timeout to every read and write, as the
// stream timeout of the PHP transport does.
type deadlineConn struct {
	net.Conn
	timeout time.Duration
}

func (c *deadlineConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(c.timeout))

	return c.Conn.Read(p)
}

func (c *deadlineConn) Write(p []byte) (int, error) {
	_ = c.Conn.SetWriteDeadline(time.Now().Add(c.timeout))

	return c.Conn.Write(p)
}

// esmtpAuth picks PLAIN or LOGIN from the mechanisms the server advertises,
// like the Symfony authenticators do.
type esmtpAuth struct {
	username  string
	password  string
	mechanism string
	sent      int
}

func (a *esmtpAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	modes := strings.ToUpper(strings.Join(server.Auth, " "))
	has := func(mode string) bool {
		return strings.Contains(" "+modes+" ", " "+mode+" ")
	}

	switch {
	case has("PLAIN"):
		a.mechanism = "PLAIN"

		return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
	case has("LOGIN"):
		a.mechanism = "LOGIN"

		return "LOGIN", nil, nil
	default:
		return "", nil, fmt.Errorf("no supported SMTP authenticator; server offers %q", modes)
	}
}

func (a *esmtpAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}

	if a.mechanism == "PLAIN" {
		return nil, errors.New("smtp PLAIN authentication asked for another step")
	}

	switch a.sent {
	case 0:
		a.sent = 1

		return []byte(a.username), nil
	default:
		a.sent = 2

		return []byte(a.password), nil
	}
}
