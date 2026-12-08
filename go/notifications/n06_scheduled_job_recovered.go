package notifications

import (
	"go.laravel.com/mail"
	"go.laravel.com/notification"
)

// ScheduledJobRecovered tells a team that a scheduled job that had been
// failing succeeded again. It goes to the channels of the failure it follows,
// so everyone who got the failure learns that it works again.
type ScheduledJobRecovered struct {
	// FailureEvent is the notification setting of the failure it follows,
	// such as backup_failure.
	FailureEvent string
	// Title names what recovered, such as "Database backup for postgres
	// succeeded again".
	Title string
	// WebhookEvent is the event value of the webhook payload.
	WebhookEvent string
	// URL is where the reader can open the job in the UI.
	URL string
	// WebhookData holds the extra fields of the webhook payload.
	WebhookData map[string]any
}

func (n ScheduledJobRecovered) Event() string { return n.FailureEvent }

func (n ScheduledJobRecovered) Mail() mail.Message {
	return mail.Message{
		Subject: "Coolify: " + n.Title,
		View:    "emails.scheduled-job-recovered",
		Data: map[string]any{
			"title": n.Title,
			"url":   n06Optional(n.URL),
		},
	}
}

func (n ScheduledJobRecovered) Discord() DiscordMessage {
	message := NewDiscordMessage(
		":white_check_mark: "+n.Title,
		"The last run succeeded after failed runs.",
		DiscordSuccessColor(),
	)
	if n.URL != "" {
		message = message.AddField("Link", "[Open in Coolify]("+n.URL+")", false)
	}

	return message
}

func (n ScheduledJobRecovered) Slack() SlackMessage {
	description := "The last run succeeded after failed runs."
	if n.URL != "" {
		description += "\n\n*Link:* " + n.URL
	}

	return SlackMessage{Title: n.Title, Description: description, Color: SlackSuccessColor()}
}

func (n ScheduledJobRecovered) Telegram() TelegramPayload {
	return TelegramPayload{Message: "Coolify: " + n.Title + "\n\nThe last run succeeded after failed runs."}
}

func (n ScheduledJobRecovered) Pushover() PushoverMessage {
	var buttons []PushoverButton
	if n.URL != "" {
		buttons = []PushoverButton{{Text: "Open in Coolify", URL: n.URL}}
	}

	return PushoverMessage{
		Title:   n.Title,
		Level:   "success",
		Message: "The last run succeeded after failed runs.",
		Buttons: buttons,
	}
}

// Webhook drops the null fields, as PHP's array_filter does, so a payload
// without a URL carries no url key.
func (n ScheduledJobRecovered) Webhook() WebhookPayload {
	payload := WebhookPayload{
		"success": true,
		"message": n.Title,
		"event":   n.WebhookEvent,
	}
	for key, value := range n.WebhookData {
		if value == nil {
			continue
		}
		payload[key] = value
	}
	if n.URL != "" {
		payload["url"] = n.URL
	}

	return payload
}

func (n ScheduledJobRecovered) Messages(*Recipient) (notification.Messages, error) {
	return notification.Messages{
		Mail: n.Mail(),
		Channels: []any{
			n.Discord(),
			n.Telegram(),
			n.Slack(),
			n.Pushover(),
			n.Webhook(),
		},
	}, nil
}
