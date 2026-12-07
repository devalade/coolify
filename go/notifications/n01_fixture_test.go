package notifications_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"app/models"
	"app/notifications"
)

// n01Fixture is the PHP output that the Go port is compared with: message
// payloads, sender identities, and per-team channel decisions.
type n01Fixture struct {
	Timestamp int64 `json:"timestamp"`
	Discord   struct {
		SelfHosted struct {
			Basic    json.RawMessage `json:"basic"`
			Critical json.RawMessage `json:"critical"`
		} `json:"self_hosted"`
		Cloud  json.RawMessage `json:"cloud"`
		Colors map[string]int  `json:"colors"`
	} `json:"discord"`
	Slack struct {
		Default string            `json:"default"`
		Colors  map[string]string `json:"colors"`
	} `json:"slack"`
	Pushover struct {
		Success json.RawMessage   `json:"success"`
		Warning json.RawMessage   `json:"warning"`
		Levels  map[string]string `json:"levels"`
	} `json:"pushover"`
	Providers []struct {
		Resend   bool    `json:"resend"`
		Smtp     bool    `json:"smtp"`
		Provider *string `json:"provider"`
	} `json:"providers"`
	Identities map[string]struct {
		Settings       map[string]any `json:"settings"`
		AsNotification bool           `json:"as_notification"`
		Identity       *struct {
			Address string `json:"address"`
			Name    string `json:"name"`
		} `json:"identity"`
		Error *string `json:"error"`
	} `json:"identities"`
	Settings        map[string]any             `json:"settings"`
	EnabledChannels map[string][]string        `json:"enabled_channels"`
	ChannelChecks   map[string]map[string]bool `json:"channel_checks"`
}

// TestNotificationFrameworkMatchesPHP is the gate for N-01. It builds every
// payload and every per-team channel decision with the real PHP code once, then
// checks that the Go port produces the same output.
func TestNotificationFrameworkMatchesPHP(t *testing.T) {
	fixture := n01LoadFixture(t)

	t.Run("discord payloads", func(t *testing.T) {
		options := notifications.PayloadOptions{
			Version: "4.0.0",
			AppURL:  "https://coolify.example.com",
			Now:     time.Unix(fixture.Timestamp, 0).UTC(),
		}
		basic := notifications.NewDiscordMessage("Deployment failed", "The deployment of acme failed.", notifications.DiscordErrorColor()).
			AddField("Application", "acme", true).
			AddField("Server", "production", false)
		n01AssertJSON(t, "discord self hosted basic", fixture.Discord.SelfHosted.Basic, basic.Payload(options))

		critical := notifications.DiscordMessage{
			Title:       ":cross_mark: Server unreachable",
			Description: "Your server 'production' is unreachable.",
			Color:       notifications.DiscordErrorColor(),
			Critical:    true,
		}
		n01AssertJSON(t, "discord critical", fixture.Discord.SelfHosted.Critical, critical.Payload(options))

		cloudOptions := options
		cloudOptions.Cloud = true
		cloud := notifications.NewDiscordMessage("Backup succeeded", "The database backup succeeded.", notifications.DiscordSuccessColor())
		n01AssertJSON(t, "discord cloud footer", fixture.Discord.Cloud, cloud.Payload(cloudOptions))

		colors := map[string]int{
			"success": notifications.DiscordSuccessColor(),
			"warning": notifications.DiscordWarningColor(),
			"error":   notifications.DiscordErrorColor(),
			"info":    notifications.DiscordInfoColor(),
		}
		if !reflect.DeepEqual(colors, fixture.Discord.Colors) {
			t.Fatalf("discord colors = %v, want %v", colors, fixture.Discord.Colors)
		}
	})

	t.Run("slack colors", func(t *testing.T) {
		if got := notifications.SlackInfoColor(); got != fixture.Slack.Default {
			t.Fatalf("default Slack color = %s, want %s", got, fixture.Slack.Default)
		}
		colors := map[string]string{
			"info":    notifications.SlackInfoColor(),
			"error":   notifications.SlackErrorColor(),
			"success": notifications.SlackSuccessColor(),
			"warning": notifications.SlackWarningColor(),
		}
		if !reflect.DeepEqual(colors, fixture.Slack.Colors) {
			t.Fatalf("Slack colors = %v, want %v", colors, fixture.Slack.Colors)
		}
	})

	t.Run("pushover payloads", func(t *testing.T) {
		options := notifications.PayloadOptions{
			AppURL: "https://coolify.example.com",
			Now:    time.Unix(fixture.Timestamp, 0).UTC(),
		}
		success := notifications.NewPushoverMessage("Deployment succeeded", "The deployment of acme succeeded.")
		success.Level = "success"
		success.Buttons = []notifications.PushoverButton{
			{Text: "Open application", URL: "http://localhost:8000/project/1"},
			{Text: "Dashboard", URL: "https://coolify.example.com"},
			{URL: "https://coolify.example.com"},
		}
		payload, err := success.Payload(options, "pushover-token", "pushover-user")
		if err != nil {
			t.Fatalf("build the pushover payload: %v", err)
		}
		n01AssertJSON(t, "pushover success", fixture.Pushover.Success, payload)

		warning := notifications.NewPushoverMessage("High disk usage", "The disk is 90% full.")
		warning.Level = "warning"
		payload, err = warning.Payload(options, "pushover-token", "pushover-user")
		if err != nil {
			t.Fatalf("build the warning pushover payload: %v", err)
		}
		n01AssertJSON(t, "pushover warning", fixture.Pushover.Warning, payload)

		levels := map[string]string{}
		for _, level := range []string{"info", "error", "success", "warning"} {
			message := notifications.NewPushoverMessage("a", "b")
			message.Level = level
			icon, err := message.LevelIcon()
			if err != nil {
				t.Fatalf("level %s icon: %v", level, err)
			}
			levels[level] = icon
		}
		if !reflect.DeepEqual(levels, fixture.Pushover.Levels) {
			t.Fatalf("pushover level icons = %v, want %v", levels, fixture.Pushover.Levels)
		}
	})

	t.Run("email provider and sender identity", func(t *testing.T) {
		for _, test := range fixture.Providers {
			got := notifications.EnabledEmailProvider(test.Resend, test.Smtp)
			want := ""
			if test.Provider != nil {
				want = *test.Provider
			}
			if string(got) != want {
				t.Fatalf("provider(resend=%v, smtp=%v) = %q, want %q", test.Resend, test.Smtp, got, want)
			}
		}

		labels := notifications.EmailProviderLabels()
		if len(labels) != 3 || labels[0].Label != "None" || labels[1].Label != "SMTP" || labels[2].Label != "Resend" {
			t.Fatalf("provider labels = %v", labels)
		}

		for name, test := range fixture.Identities {
			settings := n01MailSettings(test.Settings)
			identity, err := notifications.MailIdentityFrom(settings, test.AsNotification)
			switch {
			case test.Error != nil:
				if err == nil || err.Error() != *test.Error {
					t.Fatalf("%s: error = %v, want %q", name, err, *test.Error)
				}
			case err != nil:
				t.Fatalf("%s: unexpected error: %v", name, err)
			default:
				if test.Identity == nil || identity.Address != test.Identity.Address || identity.Name != test.Identity.Name {
					t.Fatalf("%s: identity = %+v, want %+v", name, identity, test.Identity)
				}
			}
		}
	})

	t.Run("per-team channels", func(t *testing.T) {
		settings := n01TeamSettings(fixture.Settings)

		for event, want := range fixture.EnabledChannels {
			if got := n01ChannelNames(settings.EnabledChannels(event)); !reflect.DeepEqual(got, want) {
				t.Fatalf("enabled channels for %s = %v, want %v", event, got, want)
			}
		}

		for channel, events := range fixture.ChannelChecks {
			for event, want := range events {
				if got := settings.IsTypeEnabled(models.NotificationChannel(channel), event); got != want {
					t.Fatalf("%s notifications for %s = %v, want %v", channel, event, got, want)
				}
			}
		}
	})
}

func n01LoadFixture(t *testing.T) n01Fixture {
	t.Helper()

	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	output, err := exec.Command("php", "testdata/n01/payloads.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate the PHP payloads: %v", err)
	}

	var fixture n01Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode the PHP payloads: %v", err)
	}

	return fixture
}

// n01AssertJSON compares a Go value with the JSON the PHP code produced.
func n01AssertJSON(t *testing.T, name string, wantRaw json.RawMessage, got any) {
	t.Helper()

	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: encode the Go value: %v", name, err)
	}

	var want, gotValue any
	if err := json.Unmarshal(wantRaw, &want); err != nil {
		t.Fatalf("%s: decode the PHP value: %v", name, err)
	}
	if err := json.Unmarshal(gotJSON, &gotValue); err != nil {
		t.Fatalf("%s: decode the Go value: %v", name, err)
	}

	if !reflect.DeepEqual(gotValue, want) {
		t.Fatalf("%s:\n Go:  %s\n PHP: %s", name, gotJSON, wantRaw)
	}
}

func n01ChannelNames(channels []models.NotificationChannel) []string {
	names := make([]string, len(channels))
	for i, channel := range channels {
		names[i] = string(channel)
	}

	return names
}

// n01MailSettings reads the fixture's plain settings values into the sender
// fields MailIdentityFrom takes.
func n01MailSettings(values map[string]any) notifications.MailSettings {
	return notifications.MailSettings{
		ResendEnabled:           n01Bool(values, "resend_enabled"),
		ResendFromAddress:       n01String(values, "resend_from_address"),
		ResendFromName:          n01String(values, "resend_from_name"),
		SmtpFromAddress:         n01String(values, "smtp_from_address"),
		SmtpFromName:            n01String(values, "smtp_from_name"),
		NotificationFromAddress: n01String(values, "notification_from_address"),
		NotificationFromName:    n01String(values, "notification_from_name"),
	}
}

// n01TeamSettings fills every channel's settings row from the fixture, the way
// a loaded row holds them.
func n01TeamSettings(values map[string]any) models.TeamNotificationSettings {
	return models.TeamNotificationSettings{
		Email:    n01FillSettings[models.EmailNotificationSettings](values),
		Discord:  n01FillSettings[models.DiscordNotificationSettings](values),
		Slack:    n01FillSettings[models.SlackNotificationSettings](values),
		Telegram: n01FillSettings[models.TelegramNotificationSettings](values),
		Pushover: n01FillSettings[models.PushoverNotificationSettings](values),
		Webhook:  n01FillSettings[models.WebhookNotificationSettings](values),
	}
}

// n01FillSettings sets the bool columns named by the fixture on a settings row.
func n01FillSettings[T any](values map[string]any) *T {
	row := new(T)
	value := reflect.ValueOf(row).Elem()
	typ := value.Type()
	for i := 0; i < typ.NumField(); i++ {
		column := typ.Field(i).Tag.Get("json")
		flag, ok := values[column].(bool)
		if !ok || value.Field(i).Kind() != reflect.Bool {
			continue
		}
		value.Field(i).SetBool(flag)
	}

	return row
}

func n01Bool(values map[string]any, key string) bool {
	value, _ := values[key].(bool)

	return value
}

func n01String(values map[string]any, key string) string {
	value, _ := values[key].(string)

	return value
}
