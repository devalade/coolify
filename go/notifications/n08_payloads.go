package notifications

import (
	"encoding/json"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// TelegramButton is one button under a Telegram message.
type TelegramButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// TelegramMessage is a message for the Telegram channel: the text and the
// buttons below it, as PHP's toTelegram() returns them. A notification without
// buttons leaves them nil, so the payload has no buttons key as PHP's array has
// none.
type TelegramMessage struct {
	Message string           `json:"message"`
	Buttons []TelegramButton `json:"buttons"`
}

// MarshalJSON writes the message without a buttons key when the notification
// named no buttons, and with an empty list when it named none on purpose.
func (m TelegramMessage) MarshalJSON() ([]byte, error) {
	if m.Buttons == nil {
		return json.Marshal(struct {
			Message string `json:"message"`
		}{Message: m.Message})
	}

	return json.Marshal(struct {
		Message string           `json:"message"`
		Buttons []TelegramButton `json:"buttons"`
	}{Message: m.Message, Buttons: m.Buttons})
}

// WebhookMessage is the JSON body of a custom webhook notification, as PHP's
// toWebhook() returns it. Each notification decides its own keys.
type WebhookMessage map[string]any

// n08ChannelOrder is the order PHP's getEnabledChannels lists the channels in.
func n08ChannelOrder() []models.NotificationChannel {
	return []models.NotificationChannel{
		models.NotificationChannelEmail,
		models.NotificationChannelDiscord,
		models.NotificationChannelTelegram,
		models.NotificationChannelSlack,
		models.NotificationChannelPushover,
		models.NotificationChannelWebhook,
	}
}

// n08Assemble builds the per-channel messages for the channels PHP would send
// the notification on. build returns the message for a channel, or nil to skip
// it; mailMessage is the email, or nil when the notification has none.
func n08Assemble(enabled []models.NotificationChannel, mailMessage mail.Mailable, build func(models.NotificationChannel) any) notification.Messages {
	on := make(map[models.NotificationChannel]bool, len(enabled))
	for _, channel := range enabled {
		on[channel] = true
	}

	messages := notification.Messages{}
	if on[models.NotificationChannelEmail] && mailMessage != nil {
		messages.Mail = mailMessage
	}

	for _, channel := range n08ChannelOrder() {
		if channel == models.NotificationChannelEmail || !on[channel] {
			continue
		}
		if message := build(channel); message != nil {
			messages.Channels = append(messages.Channels, message)
		}
	}

	return messages
}

// n08ForcedChannels turns the channel named by a test notification into the
// list PHP's Test::via() returns: that one channel, whatever the team settings.
func n08ForcedChannels(channel string) []models.NotificationChannel {
	switch models.NotificationChannel(channel) {
	case models.NotificationChannelEmail,
		models.NotificationChannelDiscord,
		models.NotificationChannelTelegram,
		models.NotificationChannelSlack,
		models.NotificationChannelPushover,
		models.NotificationChannelWebhook:
		return []models.NotificationChannel{models.NotificationChannel(channel)}
	default:
		return nil
	}
}
