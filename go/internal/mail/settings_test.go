package mail_test

import (
	"reflect"
	"testing"

	"app/internal/mail"
)

func TestSMTPMailerOptions(t *testing.T) {
	scheme := func(value string) *string { return &value }

	for _, test := range []struct {
		name       string
		encryption string
		want       mail.MailerOptions
	}{
		{"none", "none", mail.MailerOptions{Scheme: scheme("smtp"), AutoTLS: "0"}},
		{"starttls", "starttls", mail.MailerOptions{Scheme: scheme("smtp")}},
		{"tls", "tls", mail.MailerOptions{Scheme: scheme("smtps"), Encryption: scheme("tls")}},
		{"mixed case", "TLS", mail.MailerOptions{Scheme: scheme("smtps"), Encryption: scheme("tls")}},
		{"unset", "", mail.MailerOptions{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := mail.SMTPMailerOptions(mail.SMTPConfig{Encryption: test.encryption})
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("options: %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestNormalizeHost(t *testing.T) {
	for _, test := range []struct {
		host string
		want string
	}{
		{"smtp.example.com", "smtp.example.com"},
		{" SMTP.Example.COM ", "smtp.example.com"},
		{"smtp.example.com.", "smtp.example.com"},
		{"2001:db8::25", "2001:db8::25"},
		{"[2001:db8::25]", "2001:db8::25"},
		{"192.0.2.10", "192.0.2.10"},
	} {
		if got := mail.NormalizeHost(test.host); got != test.want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", test.host, got, test.want)
		}
	}
}

func TestFormatHostForURL(t *testing.T) {
	for _, test := range []struct {
		host string
		want string
	}{
		{"2001:db8::25", "[2001:db8::25]"},
		{"[2001:db8::25]", "[2001:db8::25]"},
		{"smtp.example.com", "smtp.example.com"},
		{"192.0.2.10", "192.0.2.10"},
	} {
		if got := mail.FormatHostForURL(test.host); got != test.want {
			t.Errorf("FormatHostForURL(%q) = %q, want %q", test.host, got, test.want)
		}
	}
}

func TestSMTPConfigFromSettings(t *testing.T) {
	settings := mail.Settings{
		SMTPEnabled:    true,
		SMTPHost:       "smtp.example.com",
		SMTPPort:       587,
		SMTPEncryption: "starttls",
		SMTPUsername:   "user",
		SMTPPassword:   "secret",
		SMTPTimeout:    15,
		SMTPEHLODomain: "team.example.com",
	}

	cfg := mail.SMTPConfigFromSettings(settings)
	if cfg.Timeout.Seconds() != 15 || cfg.LocalDomain != "team.example.com" || cfg.Username != "user" {
		t.Fatalf("config: %+v", cfg)
	}
}

func TestNewTransport(t *testing.T) {
	if _, err := mail.NewTransport(mail.Settings{}); err != mail.ErrNoProvider {
		t.Fatalf("no provider error: %v", err)
	}

	resend, err := mail.NewTransport(mail.Settings{ResendEnabled: true, ResendAPIKey: "re_key", SMTPEnabled: true})
	if err != nil {
		t.Fatalf("resend transport: %v", err)
	}
	if _, ok := resend.(*mail.ResendTransport); !ok {
		t.Fatalf("resend wins when both providers are enabled: %T", resend)
	}

	smtp, err := mail.NewTransport(mail.Settings{SMTPEnabled: true, SMTPHost: "smtp.example.com", SMTPPort: 25})
	if err != nil {
		t.Fatalf("smtp transport: %v", err)
	}
	if _, ok := smtp.(*mail.SMTPTransport); !ok {
		t.Fatalf("smtp provider: %T", smtp)
	}
}
