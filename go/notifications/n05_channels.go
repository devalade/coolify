package notifications

import (
	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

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
