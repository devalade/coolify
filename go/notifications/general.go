package notifications

import (
	"go.laravel.com/notification"

	"app/models"
)

// GeneralNotification is a message from the instance to a team, on the channels
// it enabled for "general". PHP's GeneralNotification.
type GeneralNotification struct {
	Message string
	Success bool
	AppURL  string
}

// Event is the notification event of the general message.
func (GeneralNotification) Event() string { return "general" }

// QueueName is the queue the notification is sent on.
func (GeneralNotification) QueueName() string { return HighQueue }

// Messages builds the message for every channel the team receives general
// notifications on. Email has no message for this event.
func (n GeneralNotification) Messages(recipient *Recipient) (notification.Messages, error) {
	title := "Coolify: General Notification"
	discordColor := DiscordInfoColor()
	slackColor := SlackInfoColor()
	if !n.Success {
		title = "Coolify: Action required"
		discordColor = DiscordErrorColor()
		slackColor = SlackErrorColor()
	}

	return n08Assemble(recipient.Settings.EnabledChannels(n.Event()), nil, func(channel models.NotificationChannel) any {
		switch channel {
		case models.NotificationChannelDiscord:
			return NewDiscordMessage(title, n.Message, discordColor)
		case models.NotificationChannelTelegram:
			return TelegramMessage{Message: n.Message}
		case models.NotificationChannelSlack:
			return SlackMessage{Title: title, Description: n.Message, Color: slackColor}
		case models.NotificationChannelPushover:
			return PushoverMessage{
				Title:   n08PushoverTitle(n.Success),
				Message: n.Message,
				Level:   n08PushoverLevel(n.Success),
			}
		case models.NotificationChannelWebhook:
			return WebhookMessage{
				"success": n.Success,
				"message": n.Message,
				"event":   "general",
				"url":     n.AppURL,
			}
		default:
			return nil
		}
	}), nil
}

// n08PushoverTitle is the push title of a general message.
func n08PushoverTitle(success bool) string {
	if success {
		return "General Notification"
	}

	return "Action required"
}

// n08PushoverLevel is the push level of a general message.
func n08PushoverLevel(success bool) string {
	if success {
		return "info"
	}

	return "error"
}
