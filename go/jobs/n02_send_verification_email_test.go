package jobs

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/urls"

	"app/resources"
	"app/services"
	"app/tests/dbname"
)

// TestSendVerificationEmailSendsASignedLink is the N-02 gate for the job: a
// user receives the verification email through the instance email settings,
// with a signed link that carries the hash of their address.
func TestSendVerificationEmailSendsASignedLink(t *testing.T) {
	smtp := n02StartSMTPServer(t)
	ctx := n02JobsDatabase(t, smtp.Address())

	job := SendVerificationEmail{UserID: 7}
	if err := job.Handle(ctx); err != nil {
		t.Fatalf("run the job: %v", err)
	}

	subject, body := n02ReadEmail(t, smtp.message(t))
	if subject != "Coolify: Verify your email." {
		t.Errorf("subject = %q", subject)
	}

	hash := sha256.Sum256([]byte("user@example.com"))
	wantPath := fmt.Sprintf("/email/verify/7/%x", hash)
	if !strings.Contains(body, wantPath) {
		t.Fatalf("the body has no link to %s:\n%s", wantPath, body)
	}

	link := n02LinkIn(t, body, wantPath)
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatalf("parse the link: %v", err)
	}
	if err := urls.Verify(ctx, parsed); err != nil {
		t.Fatalf("the link does not verify: %v", err)
	}
}

// n02SMTPServer accepts one SMTP conversation and keeps the message body, so
// the job test needs no real mail server.
type n02SMTPServer struct {
	listener net.Listener
	messages chan string
}

func n02StartSMTPServer(t *testing.T) *n02SMTPServer {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	server := &n02SMTPServer{listener: listener, messages: make(chan string, 1)}
	t.Cleanup(func() { listener.Close() })

	go server.serve()

	return server
}

func (s *n02SMTPServer) Address() string {
	return s.listener.Addr().String()
}

func (s *n02SMTPServer) message(t *testing.T) string {
	t.Helper()

	select {
	case message := <-s.messages:
		return message
	default:
		t.Fatal("the job sent no email")
	}

	return ""
}

func (s *n02SMTPServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.converse(conn)
	}
}

func (s *n02SMTPServer) converse(conn net.Conn) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	reply := func(line string) {
		_, _ = io.WriteString(conn, line+"\r\n")
	}

	reply("220 n02 ESMTP")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}

		switch command := strings.ToUpper(strings.TrimSpace(line)); {
		case strings.HasPrefix(command, "EHLO"), strings.HasPrefix(command, "HELO"):
			reply("250-n02")
			reply("250 SIZE 10485760")
		case command == "DATA":
			reply("354 End data with <CR><LF>.<CR><LF>")
			body, ok := n02ReadData(reader)
			if !ok {
				return
			}
			s.messages <- body
			reply("250 OK queued")
		case command == "QUIT":
			reply("221 Bye")

			return
		default:
			reply("250 OK")
		}
	}
}

func n02ReadData(reader *bufio.Reader) (string, bool) {
	var body strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return "", false
		}
		if strings.TrimRight(line, "\r\n") == "." {
			return body.String(), true
		}
		body.WriteString(line)
	}
}

func n02ReadEmail(t *testing.T, raw string) (string, string) {
	t.Helper()

	header, rest, _ := strings.Cut(raw, "\r\n\r\n")
	subject := n02Header(header, "subject")
	contentType := n02Header(header, "content-type")

	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatalf("read the content type: %v", err)
	}

	if !strings.HasPrefix(mediaType, "multipart/") {
		return subject, n02DecodePart(t, rest)
	}

	html := ""
	parts := multipart.NewReader(strings.NewReader(rest), params["boundary"])
	for {
		part, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read a part: %v", err)
		}
		payload, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("read a part body: %v", err)
		}
		if strings.HasPrefix(part.Header.Get("Content-Type"), "text/html") {
			html = n02DecodePart(t, string(payload))
		}
	}
	if html == "" {
		t.Fatal("the email has no HTML part")
	}

	return subject, html
}

func n02Header(header, name string) string {
	for _, line := range strings.Split(header, "\r\n") {
		before, after, found := strings.Cut(line, ":")
		if found && strings.EqualFold(before, name) {
			return strings.TrimSpace(after)
		}
	}

	return ""
}

func n02DecodePart(t *testing.T, payload string) string {
	t.Helper()

	payload = strings.ReplaceAll(payload, "\r\n", "")
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return payload
	}

	return string(decoded)
}

func n02LinkIn(t *testing.T, body, path string) string {
	t.Helper()

	index := strings.Index(body, path)
	if index < 0 {
		t.Fatalf("the body has no %s link", path)
	}
	start := strings.LastIndex(body[:index], "http")
	if start < 0 {
		t.Fatalf("the link at %s has no scheme", path)
	}

	link := body[start:]
	if end := strings.IndexAny(link, "\"< \n"); end >= 0 {
		link = link[:end]
	}

	return strings.ReplaceAll(link, "&amp;", "&")
}

func n02JobsDatabase(t *testing.T, smtpAddress string) context.Context {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the verification email test")
	}

	host, port, _ := net.SplitHostPort(smtpAddress)
	dsn := n02JobsCreateDatabase(t, baseURL)

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(map[string]string{
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
		"APP_KEY":              "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=",
		"APP_URL":              "http://localhost:8000",
		"BROADCAST_CONNECTION": "discard",
		"CACHE_STORE":          "memory",
		"DATABASE_URL":         dsn,
		"FEATURE_STORE":        "memory",
		"INERTIA_SSR":          "false",
		"MAIL_MAILER":          "log",
		"OTEL_SDK_DISABLED":    "true",
		"QUEUE_CONNECTION":     "sync",
		"SMS_SENDER":           "log",
		"WORKFLOW_STORE":       "memory",
	}))
	ctx := client.Context()

	if err := db.Table("users").Insert(ctx, db.Values{"id": 7, "name": "User", "email": "user@example.com"}); err != nil {
		t.Fatalf("insert the user: %v", err)
	}

	settings := db.Values{
		"id":                0,
		"smtp_enabled":      true,
		"smtp_host":         n02JobsEncrypt(ctx, t, host),
		"smtp_port":         n02JobsPort(t, port),
		"smtp_encryption":   "none",
		"smtp_from_address": n02JobsEncrypt(ctx, t, "coolify@example.com"),
		"smtp_from_name":    n02JobsEncrypt(ctx, t, "Coolify"),
	}
	if err := db.Table("instance_settings").Insert(ctx, settings); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}

	return ctx
}

func n02JobsCreateDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_n02_jobs")

	adminURL := *base
	adminURL.Path = "/postgres"
	admin, err := db.Open(db.Config{URL: adminURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the Postgres server: %v", err)
	}
	defer admin.Close()

	adminCtx := admin.Context(context.Background())
	existing, err := db.Select[int](adminCtx, "select 1 from pg_database where datname = ?", name)
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(existing) == 0 {
		if _, err := db.Exec(adminCtx, "create database "+name); err != nil {
			t.Fatalf("create the %s database: %v", name, err)
		}
	}

	targetURL := *base
	targetURL.Path = "/" + name
	target, err := db.Open(db.Config{URL: targetURL.String()}, postgres.Driver)
	if err != nil {
		t.Fatalf("open the %s database: %v", name, err)
	}
	defer target.Close()

	dump, err := os.ReadFile("../../tests/Fixtures/schema/pgsql-schema.sql")
	if err != nil {
		t.Fatalf("read the PHP schema: %v", err)
	}

	ctx := target.Context(context.Background())
	for _, table := range []string{"users", "instance_settings"} {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := n02JobsCreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func n02JobsCreateTableSQL(dump, table string) (string, error) {
	marker := "CREATE TABLE public." + table + " ("
	start := strings.Index(dump, marker)
	if start < 0 {
		return "", fmt.Errorf("the PHP schema has no CREATE TABLE for %s", table)
	}

	rest := dump[start:]
	end := strings.Index(rest, "\n);")
	if end < 0 {
		return "", fmt.Errorf("the CREATE TABLE for %s has no end", table)
	}

	return rest[:end+len("\n);")], nil
}

func n02JobsEncrypt(ctx context.Context, t *testing.T, value string) string {
	t.Helper()

	ciphertext, err := crypt.EncryptString(ctx, value)
	if err != nil {
		t.Fatalf("encrypt %q: %v", value, err)
	}

	return ciphertext
}

func n02JobsPort(t *testing.T, port string) int {
	t.Helper()

	var number int
	if _, err := fmt.Sscanf(port, "%d", &number); err != nil {
		t.Fatalf("read the SMTP port %q: %v", port, err)
	}

	return number
}
