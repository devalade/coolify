package mail_test

import (
	"reflect"
	"testing"

	"app/internal/mail"
)

func TestPresetsMatchTheSelector(t *testing.T) {
	presets := mail.Presets()
	if len(presets) != 12 {
		t.Fatalf("preset count: %d", len(presets))
	}
	if presets[0].Key != "postshiba" || presets[len(presets)-1].Key != "zoho" {
		t.Fatalf("preset order: %s .. %s", presets[0].Key, presets[len(presets)-1].Key)
	}

	resend, ok := mail.PresetByKey("resend")
	if !ok {
		t.Fatal("resend preset missing")
	}
	if resend.Host != "smtp.resend.com" || resend.Port != 465 || resend.Encryption != mail.EncryptionTLS || resend.Username != "resend" {
		t.Fatalf("resend preset: %+v", resend)
	}

	sendgrid, _ := mail.PresetByKey("sendgrid")
	if sendgrid.Username != "apikey" {
		t.Fatalf("sendgrid username: %q", sendgrid.Username)
	}

	if _, ok := mail.PresetByKey("missing"); ok {
		t.Fatal("unknown preset found")
	}
}

func TestRequiresLogin(t *testing.T) {
	for _, test := range []struct {
		host string
		want bool
	}{
		{"smtp.gmail.com", true},
		{" SMTP.GMAIL.COM ", true},
		{"smtp.resend.com", true},
		{"smtp.example.com", false},
		{"", false},
		{"   ", false},
	} {
		if got := mail.RequiresLogin(test.host); got != test.want {
			t.Errorf("RequiresLogin(%q) = %v, want %v", test.host, got, test.want)
		}
	}
}

func TestPresetOptions(t *testing.T) {
	options := mail.PresetOptions()
	if len(options) != len(mail.Presets()) {
		t.Fatalf("option count: %d", len(options))
	}

	want := []mail.PresetOption{
		{Value: "postshiba", Label: "PostShiba"},
		{Value: "amazon-ses", Label: "Amazon SES (us-east-1)"},
	}
	if !reflect.DeepEqual(options[:2], want) {
		t.Fatalf("options start: %+v", options[:2])
	}
}
