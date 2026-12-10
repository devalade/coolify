package notifications

import "go.laravel.com/notification"

// u21Deliverable hands a team notification to the framework with each message
// in the type its channel sends. The builders return DiscordMessage,
// SlackMessage and WebhookMessage, as the PHP fixtures compare them, while
// DiscordChannel, SlackChannel and the webhook channel send Discord, Slack and
// WebhookPayload. Without this the framework panics: no channel sends the
// builder's type.
type u21Deliverable struct {
	n TeamNotification
}

func (d u21Deliverable) Messages(recipient *Recipient) (notification.Messages, error) {
	messages, err := d.n.Messages(recipient)
	if err != nil {
		return messages, err
	}

	_, test := d.n.(TestNotification)
	for i, message := range messages.Channels {
		messages.Channels[i] = u21ChannelMessage(message, test)
	}

	return messages, nil
}

// u21ChannelMessage wraps one builder message for its channel. A test message
// is marked so a failed delivery never counts against the team's channel.
func u21ChannelMessage(message any, test bool) any {
	switch message := message.(type) {
	case DiscordMessage:
		return Discord{Message: message, Test: test}
	case SlackMessage:
		return Slack{Message: message, Test: test}
	case WebhookMessage:
		return WebhookPayload(message)
	default:
		return message
	}
}
