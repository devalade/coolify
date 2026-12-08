package notifications

import (
	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// TelegramMessage is the text and inline buttons of a Telegram notification.
// Buttons holds TelegramButton values; ContainerRestarted nests them one level
// deeper in PHP, so its value is [][]TelegramButton.
type TelegramMessage struct {
	Message string `json:"message"`
	Buttons any    `json:"buttons,omitempty"`
}

// TelegramButton is one inline button under a Telegram message.
type TelegramButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// WebhookPayload is the JSON body of a custom webhook. Its keys differ per
// notification, as PHP's toWebhook() arrays do.
type WebhookPayload map[string]any

// n05ChannelMessage is one channel's message of a notification.
type n05ChannelMessage struct {
	Channel models.NotificationChannel
	Message any
}

// n05Messages keeps the messages of the channels the team turned on for event,
// in the order PHP's getEnabledChannels lists them.
func n05Messages(recipient *Recipient, event string, messages ...n05ChannelMessage) notification.Messages {
	result := notification.Messages{}
	if recipient == nil {
		return result
	}

	for _, message := range messages {
		if !recipient.Settings.IsTypeEnabled(message.Channel, event) {
			continue
		}

		if message.Channel == models.NotificationChannelEmail {
			if mailable, ok := message.Message.(mail.Message); ok {
				result.Mail = mailable
			}

			continue
		}

		result.Channels = append(result.Channels, message.Message)
	}

	return result
}
