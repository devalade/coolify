package notifications_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"testing"

	"go.laravel.com/notification"

	"app/models"
	"app/notifications"
	"app/tests/dbname"
)

// n08Case is one notification case of the PHP fixture: its input and the
// message PHP builds for every channel the team receives it on.
type n08Case struct {
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	Channels []string        `json:"channels"`
	Mail     *struct {
		Subject string          `json:"subject"`
		View    string          `json:"view"`
		Data    json.RawMessage `json:"data"`
	} `json:"mail"`
	Discord  json.RawMessage `json:"discord"`
	Telegram json.RawMessage `json:"telegram"`
	Slack    json.RawMessage `json:"slack"`
	Pushover json.RawMessage `json:"pushover"`
	Webhook  json.RawMessage `json:"webhook"`
}

// n08Fixture is the PHP output the Go port is compared with.
type n08Fixture struct {
	AppURL      string `json:"app_url"`
	CustomEmail struct {
		Queue         string `json:"queue"`
		Tries         int    `json:"tries"`
		Backoff       []int  `json:"backoff"`
		MaxExceptions int    `json:"max_exceptions"`
	} `json:"custom_email"`
	Cases []n08Case `json:"cases"`
}

// TestNotificationChannelsMatchPHP is the N-08 gate. It builds every
// notification with the real PHP code once, then checks that the Go port builds
// the same message on the same channels.
func TestN08NotificationChannelsMatchPHP(t *testing.T) {
	fixture := n08LoadFixture(t)
	recipient := n08AllChannelsRecipient()

	for _, test := range fixture.Cases {
		test := test
		t.Run(test.Name, func(t *testing.T) {
			n := n08BuildNotification(t, test.Name, test.Input, fixture.AppURL)

			messages, err := n.Messages(recipient)
			if err != nil {
				t.Fatalf("build the messages: %v", err)
			}

			values, channels := n08MessageValues(t, messages)
			if !reflect.DeepEqual(channels, n08Sorted(test.Channels)) {
				t.Fatalf("channels = %v, want %v", channels, n08Sorted(test.Channels))
			}

			if test.Mail != nil {
				got, ok := values["mail"]
				if !ok {
					t.Fatalf("no email was built")
				}
				value := got.(n08MailValue)
				n08AssertJSON(t, "mail subject", mustJSON(t, test.Mail.Subject), value.Subject)
				n08AssertJSON(t, "mail view", mustJSON(t, test.Mail.View), value.View)
				n08AssertJSON(t, "mail data", test.Mail.Data, value.Data)
			}

			for _, channel := range test.Channels {
				if channel == "email" {
					continue
				}

				got, ok := values[channel]
				if !ok {
					t.Fatalf("no %s message was built", channel)
				}
				n08AssertJSON(t, channel, test.raw(t, channel), got)
			}
		})
	}

	t.Run("custom email policy", func(t *testing.T) {
		if notifications.HighQueue != fixture.CustomEmail.Queue {
			t.Fatalf("queue = %q, want %q", notifications.HighQueue, fixture.CustomEmail.Queue)
		}
		if notifications.CustomEmailTries != fixture.CustomEmail.Tries {
			t.Fatalf("tries = %d, want %d", notifications.CustomEmailTries, fixture.CustomEmail.Tries)
		}
		if notifications.CustomEmailMaxExceptions != fixture.CustomEmail.MaxExceptions {
			t.Fatalf("max exceptions = %d, want %d", notifications.CustomEmailMaxExceptions, fixture.CustomEmail.MaxExceptions)
		}

		seconds := make([]int, 0, len(fixture.CustomEmail.Backoff))
		for _, delay := range notifications.CustomEmailBackoff() {
			seconds = append(seconds, int(delay.Seconds()))
		}
		if !reflect.DeepEqual(seconds, fixture.CustomEmail.Backoff) {
			t.Fatalf("backoff = %v, want %v", seconds, fixture.CustomEmail.Backoff)
		}
	})
}

// TestNotificationHonorsTheEnabledChannels checks that a notification leaves out
// a channel the team did not switch on for its event.
func TestNotificationHonorsTheEnabledChannels(t *testing.T) {
	recipient := &notifications.Recipient{
		Team: &models.Team{ID: 1},
		Settings: models.TeamNotificationSettings{
			Email: &models.EmailNotificationSettings{UseInstanceEmailSettings: true},
			Discord: &models.DiscordNotificationSettings{
				DiscordEnabled:                           true,
				ImageVulnerabilitiesDiscordNotifications: true,
			},
			Slack: &models.SlackNotificationSettings{
				SlackEnabled:                           true,
				ImageVulnerabilitiesSlackNotifications: false,
			},
			// Telegram is on, but the team turned the image event off for it.
			Telegram: &models.TelegramNotificationSettings{
				TelegramEnabled: true,
				ImageVulnerabilitiesTelegramNotifications: false,
			},
			Pushover: &models.PushoverNotificationSettings{PushoverEnabled: false},
			Webhook:  &models.WebhookNotificationSettings{WebhookEnabled: false},
		},
	}

	general, err := (notifications.GeneralNotification{Message: "Hello.", Success: true, AppURL: "https://coolify.example.com"}).Messages(recipient)
	if err != nil {
		t.Fatalf("build the general message: %v", err)
	}
	if _, channels := n08MessageValues(t, general); !reflect.DeepEqual(channels, []string{"discord", "slack", "telegram"}) {
		t.Fatalf("general channels = %v, want [discord slack telegram]", channels)
	}

	digest, err := notifications.NewVulnerabilityDigest(notifications.VulnerabilityDigestData{}, "https://coolify.example.com").Messages(recipient)
	if err != nil {
		t.Fatalf("build the digest message: %v", err)
	}
	if _, channels := n08MessageValues(t, digest); !reflect.DeepEqual(channels, []string{"discord"}) {
		t.Fatalf("digest channels = %v, want [discord]", channels)
	}
}

// n08BuildNotification builds the Go notification a fixture case names from the
// fixture's input, the way the PHP constructor takes it.
func n08BuildNotification(t *testing.T, name string, input json.RawMessage, appURL string) notifications.TeamNotification {
	t.Helper()

	switch name {
	case "general_success", "general_failure":
		var in struct {
			Message string `json:"message"`
			Success bool   `json:"success"`
		}
		n08Decode(t, input, &in)

		return notifications.GeneralNotification{Message: in.Message, Success: in.Success, AppURL: appURL}
	case "test_all", "test_forced_discord", "test_forced_email", "test_dev_telegram":
		var in struct {
			Channel string `json:"channel"`
			Ping    bool   `json:"ping"`
			Dev     bool   `json:"dev"`
		}
		n08Decode(t, input, &in)

		return notifications.TestNotification{Channel: in.Channel, Ping: in.Ping, AppURL: appURL, Dev: in.Dev}
	case "api_token_expiring":
		var in struct {
			TokenName string `json:"token_name"`
			ExpiresAt string `json:"expires_at"`
		}
		n08Decode(t, input, &in)

		return notifications.ApiTokenExpiringNotification{
			TokenName: in.TokenName,
			ExpiresAt: in.ExpiresAt,
			ManageURL: appURL + "/security/api-tokens",
		}
	case "api_token_failing":
		var in struct {
			TokenName      string `json:"token_name"`
			FailedRequests int    `json:"failed_requests"`
			LastRequest    string `json:"last_request"`
		}
		n08Decode(t, input, &in)

		return notifications.ApiTokenFailingNotification{
			TokenName:      in.TokenName,
			FailedRequests: in.FailedRequests,
			LastRequest:    in.LastRequest,
			ManageURL:      appURL + "/security/api-tokens",
		}
	case "exploited_problem_action", "exploited_problem_no_fix", "exploited_problem_incomplete", "exploited_problem_long_text":
		var in struct {
			ResourceName    string                           `json:"resource_name"`
			ResourceUUID    string                           `json:"resource_uuid"`
			URL             *string                          `json:"url"`
			Count           int                              `json:"count"`
			Exploited       bool                             `json:"exploited"`
			Action          *string                          `json:"action"`
			CheckIncomplete bool                             `json:"check_incomplete"`
			Why             []notifications.VulnerabilityWhy `json:"why"`
		}
		n08Decode(t, input, &in)

		return notifications.ExploitedProblemFound{
			ResourceName:    in.ResourceName,
			ResourceUUID:    in.ResourceUUID,
			URL:             in.URL,
			Count:           in.Count,
			Exploited:       in.Exploited,
			Action:          in.Action,
			CheckIncomplete: in.CheckIncomplete,
			Why:             in.Why,
			AppURL:          appURL,
		}
	case "vulnerability_digest", "vulnerability_digest_many":
		var in notifications.VulnerabilityDigestData
		n08Decode(t, input, &in)

		return notifications.NewVulnerabilityDigest(in, appURL)
	default:
		t.Fatalf("the fixture has a case %q the test does not build", name)

		return nil
	}
}

// n08MailValue is the email a case expects, in the PHP view shape.
type n08MailValue struct {
	Subject string `json:"subject"`
	View    string `json:"view"`
	Data    any    `json:"data"`
}

// n08DiscordValue is the Discord message a case expects.
type n08DiscordValue struct {
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Color       int               `json:"color"`
	Critical    bool              `json:"isCritical"`
	Fields      []n08DiscordField `json:"fields"`
}

// n08DiscordField is one Discord embed field.
type n08DiscordField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline"`
}

// n08SlackValue is the Slack message a case expects.
type n08SlackValue struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

// n08PushoverValue is the Pushover message a case expects.
type n08PushoverValue struct {
	Title   string              `json:"title"`
	Message string              `json:"message"`
	Buttons []n08PushoverButton `json:"buttons"`
	Level   string              `json:"level"`
}

// n08PushoverButton is one Pushover button.
type n08PushoverButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// n08MessageValues turns the messages a notification built into the PHP shapes
// the fixture holds, and returns the sorted channel names.
func n08MessageValues(t *testing.T, messages notification.Messages) (map[string]any, []string) {
	t.Helper()

	values := map[string]any{}
	channels := []string{}

	if messages.Mail != nil {
		email := messages.Mail.Build()
		values["mail"] = n08MailValue{Subject: email.Subject, View: email.View, Data: email.Data}
		channels = append(channels, "email")
	}

	for _, message := range messages.Channels {
		switch m := message.(type) {
		case notifications.DiscordMessage:
			fields := make([]n08DiscordField, 0, len(m.Fields))
			for _, field := range m.Fields {
				fields = append(fields, n08DiscordField{Name: field.Name, Value: field.Value, Inline: field.Inline})
			}
			values["discord"] = n08DiscordValue{Title: m.Title, Description: m.Description, Color: m.Color, Critical: m.Critical, Fields: fields}
			channels = append(channels, "discord")
		case notifications.TelegramMessage:
			values["telegram"] = m
			channels = append(channels, "telegram")
		case notifications.SlackMessage:
			values["slack"] = n08SlackValue{Title: m.Title, Description: m.Description, Color: m.Color}
			channels = append(channels, "slack")
		case notifications.PushoverMessage:
			buttons := make([]n08PushoverButton, 0, len(m.Buttons))
			for _, button := range m.Buttons {
				buttons = append(buttons, n08PushoverButton{Text: button.Text, URL: button.URL})
			}
			values["pushover"] = n08PushoverValue{Title: m.Title, Message: m.Message, Buttons: buttons, Level: m.Level}
			channels = append(channels, "pushover")
		case notifications.WebhookMessage:
			values["webhook"] = map[string]any(m)
			channels = append(channels, "webhook")
		default:
			t.Fatalf("the notification built a %T message the test does not know", message)
		}
	}

	sort.Strings(channels)

	return values, channels
}

// raw returns the raw JSON of one channel of a case.
func (c n08Case) raw(t *testing.T, channel string) json.RawMessage {
	t.Helper()

	switch channel {
	case "discord":
		return c.Discord
	case "telegram":
		return c.Telegram
	case "slack":
		return c.Slack
	case "pushover":
		return c.Pushover
	case "webhook":
		return c.Webhook
	default:
		t.Fatalf("unknown fixture channel %q", channel)

		return nil
	}
}

// n08AllChannelsRecipient is a team that receives every channel and every event.
func n08AllChannelsRecipient() *notifications.Recipient {
	return &notifications.Recipient{
		Team: &models.Team{ID: 1},
		Settings: models.TeamNotificationSettings{
			Email: &models.EmailNotificationSettings{
				UseInstanceEmailSettings:               true,
				ImageVulnerabilitiesEmailNotifications: true,
			},
			Discord: &models.DiscordNotificationSettings{
				DiscordEnabled:                           true,
				ImageVulnerabilitiesDiscordNotifications: true,
			},
			Slack: &models.SlackNotificationSettings{
				SlackEnabled:                           true,
				ImageVulnerabilitiesSlackNotifications: true,
			},
			Telegram: &models.TelegramNotificationSettings{
				TelegramEnabled: true,
				ImageVulnerabilitiesTelegramNotifications: true,
			},
			Pushover: &models.PushoverNotificationSettings{
				PushoverEnabled: true,
				ImageVulnerabilitiesPushoverNotifications: true,
			},
			Webhook: &models.WebhookNotificationSettings{
				WebhookEnabled:                           true,
				ImageVulnerabilitiesWebhookNotifications: true,
			},
		},
	}
}

// n08LoadFixture runs the PHP generator once and decodes its output.
func n08LoadFixture(t *testing.T) n08Fixture {
	t.Helper()

	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set DATABASE_URL to the Postgres server the PHP fixture creates its database on")
	}

	output, err := exec.Command("php", "testdata/n08/payloads.php", autoload, databaseURL, dbname.Name("coolify_n08")).Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			t.Fatalf("generate the PHP payloads: %v: %s", err, exit.Stderr)
		}
		t.Fatalf("generate the PHP payloads: %v", err)
	}

	var fixture n08Fixture
	if err := json.Unmarshal(output, &fixture); err != nil {
		t.Fatalf("decode the PHP payloads: %v", err)
	}

	return fixture
}

// n08AssertJSON compares a Go value with the JSON PHP produced.
func n08AssertJSON(t *testing.T, name string, wantRaw json.RawMessage, got any) {
	t.Helper()

	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("%s: encode the Go value: %v", name, err)
	}

	var want, value any
	if err := json.Unmarshal(wantRaw, &want); err != nil {
		t.Fatalf("%s: decode the PHP value: %v", name, err)
	}
	if err := json.Unmarshal(gotJSON, &value); err != nil {
		t.Fatalf("%s: decode the Go value: %v", name, err)
	}

	if !reflect.DeepEqual(value, want) {
		t.Fatalf("%s:\n Go:  %s\n PHP: %s", name, gotJSON, wantRaw)
	}
}

// n08Decode decodes a fixture input into a Go value.
func n08Decode(t *testing.T, input json.RawMessage, to any) {
	t.Helper()

	decoder := json.NewDecoder(bytes.NewReader(input))
	if err := decoder.Decode(to); err != nil {
		t.Fatalf("decode the fixture input: %v", err)
	}
}

// n08Sorted returns a sorted copy of the channel names.
func n08Sorted(channels []string) []string {
	sorted := append([]string(nil), channels...)
	sort.Strings(sorted)

	return sorted
}

// mustJSON encodes one fixture value for a per-field comparison.
func mustJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode %v: %v", value, err)
	}

	return encoded
}
