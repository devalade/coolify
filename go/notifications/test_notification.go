package notifications

import (
	"go.laravel.com/notification"

	"app/models"
)

// TestDevTelegramURL is the dashboard link a test Telegram message carries on a
// development instance, as PHP's isDev() branch does.
const TestDevTelegramURL = "https://staging-but-dev.coolify.io"

// TestNotification is the test message a team sends to check one channel. PHP's
// Test notification.
type TestNotification struct {
	// Channel forces one channel, such as "discord". Empty uses the channels
	// the team enabled for "test".
	Channel string
	// Ping mentions the configured Discord role when the team allows it.
	Ping bool
	// AppURL is base_url(), the dashboard link in the message.
	AppURL string
	// Dev is isDev(): a development instance links its staging dashboard in
	// the Telegram button.
	Dev bool
}

// Event is the notification event of a test message.
func (TestNotification) Event() string { return "test" }

// QueueName is the queue the notification is sent on.
func (TestNotification) QueueName() string { return GoHighQueue }

// Messages builds the test message for the forced channel, or for every channel
// the team receives test notifications on.
func (n TestNotification) Messages(recipient *Recipient) (notification.Messages, error) {
	enabled := n08ForcedChannels(n.Channel)
	if n.Channel == "" {
		enabled = recipient.Settings.EnabledChannels(n.Event())
	}

	// PHP's Test::toMail() sets no view data, so the payload is an empty list.
	mailMessage := n08Mailable{Subject: "Coolify: Test Email", View: "emails.test", Data: []any{}}

	return n08Assemble(enabled, mailMessage, func(channel models.NotificationChannel) any {
		switch channel {
		case models.NotificationChannelDiscord:
			return NewDiscordMessage(
				":white_check_mark: Test Success",
				"This is a test Discord notification from Coolify. :cross_mark: :warning: :information_source:",
				DiscordSuccessColor(),
			).
				n08WithCritical(n.Ping).
				AddField("Dashboard", "[Link]("+n.AppURL+")", true)
		case models.NotificationChannelTelegram:
			url := n.AppURL
			if n.Dev {
				url = TestDevTelegramURL
			}

			return TelegramMessage{
				Text:    "Coolify: This is a test Telegram notification from Coolify.",
				Buttons: []TelegramButton{{Text: "Go to your dashboard", URL: url}},
			}
		case models.NotificationChannelSlack:
			return NewSlackMessage(
				"Test Slack Notification",
				"This is a test Slack notification from Coolify.",
			)
		case models.NotificationChannelPushover:
			return PushoverMessage{
				Title:   "Test Pushover Notification",
				Message: "This is a test Pushover notification from Coolify.",
				Buttons: []PushoverButton{{Text: "Go to your dashboard", URL: n.AppURL}},
				Level:   "info",
			}
		case models.NotificationChannelWebhook:
			return WebhookMessage{
				"success": true,
				"message": "This is a test webhook notification from Coolify.",
				"event":   "test",
				"url":     n.AppURL,
			}
		default:
			return nil
		}
	}), nil
}

// n08WithCritical sets the mention flag of a Discord message.
func (m DiscordMessage) n08WithCritical(critical bool) DiscordMessage {
	m.Critical = critical

	return m
}
