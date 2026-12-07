package notifications

import "context"

// TelegramRoute is where a team's Telegram notifications go: the bot token and
// the chat (or channel) id.
type TelegramRoute struct {
	Token  string
	ChatID string
}

// PushoverRoute is where a team's Pushover notifications go.
type PushoverRoute struct {
	APIToken string
	UserKey  string
}

// DiscordWebhookURL is the team's Discord webhook, or the empty string when
// Discord is off or has no webhook. An empty route skips the channel.
func (r *Recipient) DiscordWebhookURL() string {
	settings := r.Settings.Discord
	if settings == nil || !settings.IsEnabled() || settings.DiscordWebhookURL == nil {
		return ""
	}

	return settings.DiscordWebhookURL.Value
}

// SlackWebhookURL is the team's Slack webhook, or the empty string when Slack
// is off or has no webhook.
func (r *Recipient) SlackWebhookURL() string {
	settings := r.Settings.Slack
	if settings == nil || !settings.IsEnabled() || settings.SlackWebhookURL == nil {
		return ""
	}

	return settings.SlackWebhookURL.Value
}

// TelegramRoute is the team's Telegram bot and chat, or the zero route when
// either is missing, as the PHP channel skips the message then.
func (r *Recipient) TelegramRoute() TelegramRoute {
	settings := r.Settings.Telegram
	if settings == nil || settings.TelegramToken == nil || settings.TelegramChatID == nil {
		return TelegramRoute{}
	}

	return TelegramRoute{
		Token:  settings.TelegramToken.Value,
		ChatID: settings.TelegramChatID.Value,
	}
}

// PushoverRoute is the team's Pushover token and user key, or the zero route
// when Pushover is off or either is missing.
func (r *Recipient) PushoverRoute() PushoverRoute {
	settings := r.Settings.Pushover
	if settings == nil || !settings.IsEnabled() || settings.PushoverAPIToken == nil || settings.PushoverUserKey == nil {
		return PushoverRoute{}
	}

	return PushoverRoute{
		APIToken: settings.PushoverAPIToken.Value,
		UserKey:  settings.PushoverUserKey.Value,
	}
}

// WebhookURL is the team's custom webhook, or the empty string when the webhook
// channel is off or has no URL.
func (r *Recipient) WebhookURL() string {
	settings := r.Settings.Webhook
	if settings == nil || !settings.IsEnabled() || settings.WebhookURL == nil {
		return ""
	}

	return settings.WebhookURL.Value
}

// Recipients returns the team members' email addresses that notifications may
// go to.
func (r *Recipient) Recipients(ctx context.Context) ([]string, error) {
	return r.Team.NotificationRecipients(ctx)
}
