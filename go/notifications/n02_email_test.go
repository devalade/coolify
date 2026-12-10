package notifications

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"net/url"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/postgres"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"

	transport "app/internal/mail"
	"app/models"
	"app/resources"
	"app/services"
	"app/tests/dbname"
)

// TestEmailChannelDeliversByTeamSettings is the N-02 gate for the channel: the
// team's own provider or the instance provider sends, only team members
// receive, a test email skips the member check, and a rejection that will not
// change turns the channel off after three failures.
func TestEmailChannelDeliversByTeamSettings(t *testing.T) {
	ctx := n02PrepareDatabase(t)
	team := &models.Team{ID: 1, Name: "Acme"}
	recorder := n02UseTransport(t)

	message := EmailMessage{Subject: "Coolify: Deployment failed", HTML: "<p>It failed.</p>", Text: "It failed."}

	t.Run("members receive the email from the team sender", func(t *testing.T) {
		recorder.reset(nil)

		if err := SendTeamEmail(ctx, team, message, EmailOptions{}); err != nil {
			t.Fatalf("send: %v", err)
		}

		sent := recorder.only(t)
		if got := sent.From.Email; got != "team@example.com" {
			t.Errorf("from = %q, want team@example.com", got)
		}
		if got := sent.From.Name; got != "Team" {
			t.Errorf("from name = %q, want Team", got)
		}
		want := []string{"alice@example.com", "carol@example.com"}
		if got := n02RecipientEmails(sent); !n02EqualStrings(got, want) {
			t.Errorf("recipients = %v, want %v", got, want)
		}
		if sent.Subject != message.Subject || sent.HTML != message.HTML || sent.Text != message.Text {
			t.Errorf("message = %+v", sent)
		}
	})

	t.Run("a recipient outside the team is refused", func(t *testing.T) {
		recorder.reset(nil)

		err := SendTeamEmail(ctx, team, message, EmailOptions{CustomEmail: "stranger@example.com"})
		if err == nil {
			t.Fatal("a stranger received the email")
		}
		if len(recorder.messages) != 0 {
			t.Fatalf("%d emails went out", len(recorder.messages))
		}
	})

	t.Run("a test email uses the instance settings and skips the member check", func(t *testing.T) {
		recorder.reset(nil)

		options := EmailOptions{Test: true, Transactional: true, CustomEmail: "stranger@example.com"}
		if err := SendTeamEmail(ctx, team, message, options); err != nil {
			t.Fatalf("send: %v", err)
		}
		sent := recorder.only(t)
		if got := n02RecipientEmails(sent); !n02EqualStrings(got, []string{"stranger@example.com"}) {
			t.Errorf("recipients = %v", got)
		}
		if got := sent.From.Email; got != "instance@example.com" {
			t.Errorf("from = %q, want instance@example.com", got)
		}
	})

	t.Run("the instance settings deliver a transactional email from the instance sender", func(t *testing.T) {
		recorder.reset(nil)

		if err := SendTeamEmail(ctx, team, message, EmailOptions{Transactional: true}); err != nil {
			t.Fatalf("send: %v", err)
		}
		sent := recorder.only(t)
		if got := sent.From.Email; got != "instance@example.com" {
			t.Errorf("from = %q, want instance@example.com", got)
		}
		if got := sent.From.Name; got != "Instance" {
			t.Errorf("from name = %q, want Instance", got)
		}
	})

	t.Run("a team on instance settings uses the notification sender", func(t *testing.T) {
		recorder.reset(nil)

		settings := n02LoadEmailSettings(t, ctx)
		if err := model.Update(ctx, settings, db.Values{"use_instance_email_settings": true}); err != nil {
			t.Fatalf("update the settings: %v", err)
		}
		t.Cleanup(func() {
			if err := model.Update(ctx, settings, db.Values{"use_instance_email_settings": false}); err != nil {
				t.Fatalf("restore the settings: %v", err)
			}
		})

		if err := SendTeamEmail(ctx, team, message, EmailOptions{}); err != nil {
			t.Fatalf("send: %v", err)
		}
		if got := recorder.only(t).From.Email; got != "alerts@example.com" {
			t.Errorf("from = %q, want alerts@example.com", got)
		}
	})

	t.Run("a success clears the failure streak", func(t *testing.T) {
		recorder.reset(nil)

		settings := n02LoadEmailSettings(t, ctx)
		if err := model.Update(ctx, settings, db.Values{"failure_count": 2}); err != nil {
			t.Fatalf("seed the failure count: %v", err)
		}

		if err := SendTeamEmail(ctx, team, message, EmailOptions{}); err != nil {
			t.Fatalf("send: %v", err)
		}
		if got := n02LoadEmailSettings(t, ctx).FailureCount; got != 0 {
			t.Errorf("failure count = %d, want 0", got)
		}
	})

	t.Run("three rejected keys turn the provider off", func(t *testing.T) {
		recorder.reset(&transport.ResendError{StatusCode: 401, Message: "API key is invalid"})

		for i := 0; i < models.DeliveryFailureThreshold; i++ {
			if err := SendTeamEmail(ctx, team, message, EmailOptions{}); err != nil {
				t.Fatalf("send %d: %v", i+1, err)
			}
		}

		// The disable goes through the settings hook, which starts a new
		// failure streak after any settings change, so the count is back to 0
		// once the provider is off.
		settings := n02LoadEmailSettings(t, ctx)
		if settings.ResendEnabled {
			t.Error("Resend stayed on after repeated rejections")
		}
		if settings.FailureCount != 0 {
			t.Errorf("failure count = %d, want 0 after the settings change", settings.FailureCount)
		}
		recorder.reset(nil)
		if err := model.Update(ctx, settings, db.Values{"resend_enabled": true, "failure_count": 0}); err != nil {
			t.Fatalf("restore the provider: %v", err)
		}
	})

	t.Run("an SMTP authentication failure is recorded", func(t *testing.T) {
		settings := n02LoadEmailSettings(t, ctx)
		if err := model.Update(ctx, settings, db.Values{
			"resend_enabled":    false,
			"smtp_enabled":      true,
			"smtp_host":         "93.184.216.34",
			"smtp_port":         587,
			"smtp_from_address": n02Encrypt(ctx, t, "team@example.com"),
			"smtp_from_name":    "Team",
			"failure_count":     0,
		}); err != nil {
			t.Fatalf("switch to SMTP: %v", err)
		}
		t.Cleanup(func() {
			if err := model.Update(ctx, settings, db.Values{"resend_enabled": true, "smtp_enabled": false, "failure_count": 0}); err != nil {
				t.Fatalf("restore the provider: %v", err)
			}
		})

		recorder.reset(&textproto.Error{Code: 535, Msg: "authentication failed"})

		if err := SendTeamEmail(ctx, team, message, EmailOptions{}); err != nil {
			t.Fatalf("send: %v", err)
		}
		if got := n02LoadEmailSettings(t, ctx).FailureCount; got != 1 {
			t.Errorf("failure count = %d, want 1", got)
		}
	})
}

// TestSMTPConnectAddressBlocksUnsafeTargets proves the send-time host check:
// loopback and link-local addresses stay blocked, a self-hosted instance may
// reach a private network, and the allowlist opens one host.
func TestSMTPConnectAddressBlocksUnsafeTargets(t *testing.T) {
	ctx, dsn := n02PrepareDatabaseDSN(t)

	n02LookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "smtp.example.com":
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}, {IP: net.ParseIP("2606:2800:220:1:248:1893:25c8:1946")}}, nil
		case "internal.example.com":
			return []net.IPAddr{{IP: net.ParseIP("10.1.2.3")}}, nil
		default:
			return nil, errors.New("no such host")
		}
	}
	t.Cleanup(func() { n02LookupIP = net.DefaultResolver.LookupIPAddr })

	t.Run("a public host connects to its first IPv4 address", func(t *testing.T) {
		address, err := n02SMTPConnectAddress(ctx, "smtp.example.com")
		if err != nil || address != "93.184.216.34" {
			t.Fatalf("address = %q, %v", address, err)
		}
	})

	t.Run("loopback and link-local addresses stay blocked", func(t *testing.T) {
		for _, host := range []string{"localhost", "127.0.0.1", "169.254.169.254", "::1"} {
			if _, err := n02SMTPConnectAddress(ctx, host); !errors.Is(err, errSMTPHostNotAllowed) {
				t.Errorf("%s was not blocked: %v", host, err)
			}
		}
	})

	t.Run("a self-hosted instance may reach a private network", func(t *testing.T) {
		address, err := n02SMTPConnectAddress(ctx, "internal.example.com")
		if err != nil || address != "10.1.2.3" {
			t.Fatalf("address = %q, %v", address, err)
		}
	})

	t.Run("an allowlisted internal host stays reachable on a cloud instance", func(t *testing.T) {
		cloud := n02Client(t, dsn, map[string]string{"SELF_HOSTED": "false"})
		settings := n02LoadInstanceSettings(t, cloud)
		if err := settings.Update(cloud, db.Values{"webhook_allowed_internal_hosts": db.NewJSON([]string{"internal.example.com"})}); err != nil {
			t.Fatalf("allow the host: %v", err)
		}

		address, err := n02SMTPConnectAddress(cloud, "internal.example.com")
		if err != nil || address != "10.1.2.3" {
			t.Fatalf("address = %q, %v", address, err)
		}
	})

	t.Run("a cloud instance blocks a private network", func(t *testing.T) {
		cloud := n02Client(t, dsn, map[string]string{"SELF_HOSTED": "false"})
		settings := n02LoadInstanceSettings(t, cloud)
		if err := settings.Update(cloud, db.Values{"webhook_allowed_internal_hosts": nil}); err != nil {
			t.Fatalf("clear the allowlist: %v", err)
		}

		if _, err := n02SMTPConnectAddress(cloud, "internal.example.com"); !errors.Is(err, errSMTPHostNotAllowed) {
			t.Fatalf("err = %v, want not allowed", err)
		}
	})

	t.Run("a host that does not resolve is retried", func(t *testing.T) {
		if _, err := n02SMTPConnectAddress(ctx, "missing.example.com"); !errors.Is(err, errSMTPHostUnresolved) {
			t.Fatalf("err = %v, want unresolved", err)
		}
	})
}

// TestResendErrorMessages pins the wording PHP shows for each Resend
// rejection, so a user sees the same advice on either application.
func TestResendErrorMessages(t *testing.T) {
	cases := []struct {
		name string
		err  *transport.ResendError
		want string
	}{
		{
			name: "restricted key",
			err:  &transport.ResendError{StatusCode: 401, Name: "restricted_api_key", Message: "restricted"},
			want: "Your Resend API key has restricted permissions. Please use an API key with Full Access permissions.",
		},
		{
			name: "401 without a name",
			err:  &transport.ResendError{StatusCode: 401, Message: "invalid"},
			want: "Your Resend API key has restricted permissions. Please use an API key with Full Access permissions.",
		},
		{
			name: "invalid key",
			err:  &transport.ResendError{StatusCode: 401, Name: "validation_error", Message: "API key is invalid"},
			want: "Invalid Resend API key. Please verify your API key in the Resend dashboard and update it in settings.",
		},
		{
			name: "unverified domain",
			err:  &transport.ResendError{StatusCode: 403, Name: "invalid_domain", Message: "domain is not verified"},
			want: "Invalid Resend API key. Please verify your API key in the Resend dashboard and update it in settings.",
		},
		{
			name: "validation error",
			err:  &transport.ResendError{StatusCode: 403, Name: "validation_error", Message: "bad address"},
			want: "Email validation failed: bad address",
		},
		{
			name: "rate limit",
			err:  &transport.ResendError{StatusCode: 429, Message: "slow down"},
			want: "Resend rate limit exceeded. Please try again in a few minutes.",
		},
		{
			name: "other",
			err:  &transport.ResendError{StatusCode: 500, Message: "boom"},
			want: "Failed to send email via Resend: boom",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := n02ResendErrorMessage(c.err); got != c.want {
				t.Errorf("message = %q, want %q", got, c.want)
			}
		})
	}
}

type n02Recorder struct {
	messages []transport.Message
	err      error
}

func (r *n02Recorder) Send(_ context.Context, message transport.Message) error {
	r.messages = append(r.messages, message)

	return r.err
}

func (r *n02Recorder) reset(err error) {
	r.messages = nil
	r.err = err
}

func (r *n02Recorder) only(t *testing.T) transport.Message {
	t.Helper()

	if len(r.messages) != 1 {
		t.Fatalf("%d emails went out, want 1", len(r.messages))
	}

	return r.messages[0]
}

func n02UseTransport(t *testing.T) *n02Recorder {
	t.Helper()

	recorder := &n02Recorder{}
	previous := n02Transport
	n02Transport = func(transport.Settings) (transport.Transport, error) {
		return recorder, nil
	}
	t.Cleanup(func() { n02Transport = previous })

	return recorder
}

func n02RecipientEmails(message transport.Message) []string {
	emails := make([]string, 0, len(message.To))
	for _, to := range message.To {
		emails = append(emails, to.Email)
	}

	return emails
}

func n02EqualStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}

	return true
}

// n02TestAppKey is the same key for every test application, so a row encrypted
// by one of them reads in another.
const n02TestAppKey = "base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func n02PrepareDatabase(t *testing.T) context.Context {
	t.Helper()

	ctx, _ := n02PrepareDatabaseDSN(t)

	return ctx
}

func n02PrepareDatabaseDSN(t *testing.T) (context.Context, string) {
	t.Helper()

	baseURL := os.Getenv("DATABASE_URL")
	if baseURL == "" {
		t.Skip("set DATABASE_URL to run the email channel tests")
	}

	dsn := n02CreateDatabase(t, baseURL)
	ctx := n02Client(t, dsn, nil)
	n02InsertFixture(ctx, t)

	return ctx, dsn
}

func n02Client(t *testing.T, dsn string, env map[string]string) context.Context {
	t.Helper()

	vars := map[string]string{
		"APP_KEY":              n02TestAppKey,
		"APP_ENV":              "testing",
		"APP_DEBUG":            "true",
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
	}
	for name, value := range env {
		vars[name] = value
	}

	client := laraveltest.New(t, laravel.Options{
		Views:    resources.Views,
		Drivers:  []db.Driver{postgres.Driver},
		Services: laravel.BuildServices(services.New),
	}, laraveltest.Env(vars))

	return client.Context()
}

func n02CreateDatabase(t *testing.T, baseURL string) string {
	t.Helper()

	base, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("DATABASE_URL: %v", err)
	}

	name := dbname.Name("coolify_n02")

	baseURL = strings.TrimSpace(baseURL)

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
	tables := []string{"users", "teams", "team_user", "email_notification_settings", "instance_settings"}
	for _, table := range tables {
		if _, err := db.Exec(ctx, "drop table if exists "+table+" cascade"); err != nil {
			t.Fatalf("drop %s: %v", table, err)
		}
		ddl, err := n02CreateTableSQL(string(dump), table)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, ddl); err != nil {
			t.Fatalf("create %s: %v", table, err)
		}
	}

	return targetURL.String()
}

func n02InsertFixture(ctx context.Context, t *testing.T) {
	t.Helper()

	if err := db.Table("teams").Insert(ctx, db.Values{"id": 1, "name": "Acme"}); err != nil {
		t.Fatalf("insert the team: %v", err)
	}

	users := []db.Values{
		{"id": 1, "name": "Alice", "email": "alice@example.com"},
		{"id": 2, "name": "Carol", "email": "carol@example.com"},
		{"id": 3, "name": "Dana", "email": "dana@example.com"},
	}
	for _, user := range users {
		if err := db.Table("users").Insert(ctx, user); err != nil {
			t.Fatalf("insert user %v: %v", user["email"], err)
		}
	}
	for i, userID := range []int64{1, 2} {
		if err := db.Table("team_user").Insert(ctx, db.Values{"id": i + 1, "team_id": 1, "user_id": userID, "role": "member"}); err != nil {
			t.Fatalf("add member %d: %v", userID, err)
		}
	}

	instance := db.Values{
		"id":                        0,
		"resend_enabled":            true,
		"resend_api_key":            n02Encrypt(ctx, t, "re_instance_key"),
		"resend_from_address":       n02Encrypt(ctx, t, "instance@example.com"),
		"resend_from_name":          n02Encrypt(ctx, t, "Instance"),
		"notification_from_address": n02Encrypt(ctx, t, "alerts@example.com"),
		"notification_from_name":    n02Encrypt(ctx, t, "Alerts"),
	}
	if err := db.Table("instance_settings").Insert(ctx, instance); err != nil {
		t.Fatalf("insert the instance settings: %v", err)
	}

	teamSettings := db.Values{
		"id":                  1,
		"team_id":             1,
		"resend_enabled":      true,
		"resend_api_key":      n02Encrypt(ctx, t, "re_team_key"),
		"resend_from_address": n02Encrypt(ctx, t, "team@example.com"),
		"resend_from_name":    n02Encrypt(ctx, t, "Team"),
	}
	if err := db.Table("email_notification_settings").Insert(ctx, teamSettings); err != nil {
		t.Fatalf("insert the team email settings: %v", err)
	}
}

func n02LoadEmailSettings(t *testing.T, ctx context.Context) *models.EmailNotificationSettings {
	t.Helper()

	settings, err := model.Query[models.EmailNotificationSettings]().WhereEq("team_id", 1).First(ctx)
	if err != nil {
		t.Fatalf("load the team email settings: %v", err)
	}

	return &settings
}

func n02LoadInstanceSettings(t *testing.T, ctx context.Context) *models.InstanceSettings {
	t.Helper()

	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil {
		t.Fatalf("load the instance settings: %v", err)
	}

	return settings
}

func n02Encrypt(ctx context.Context, t *testing.T, value string) string {
	t.Helper()

	ciphertext, err := crypt.EncryptString(ctx, value)
	if err != nil {
		t.Fatalf("encrypt %q: %v", value, err)
	}

	return ciphertext
}

func n02CreateTableSQL(dump, table string) (string, error) {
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
