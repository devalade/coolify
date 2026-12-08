package notifications

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"go.laravel.com/httpclient"
	"go.laravel.com/model"
	"go.laravel.com/notification"

	"app/models"
)

// Discord is one Discord message on its way to a team's webhook. Test marks a
// notification the team sent from its settings page, whose delivery failure
// does not count against the channel.
type Discord struct {
	Message DiscordMessage `json:"message"`
	Test    bool           `json:"test,omitempty"`
}

// DiscordRoute is where a team's Discord notifications go. Ping is the team's
// ping setting: without it the message never mentions @here.
type DiscordRoute struct {
	WebhookURL string `json:"webhook_url"`
	Ping       bool   `json:"ping"`
	SettingsID int64  `json:"settings_id,omitempty"`
}

// DiscordChannel posts Discord messages to the webhook a team configured. The
// PHP channel dispatches SendMessageToDiscordJob; here the queue dispatch is
// notifications.Queue, which enqueues this channel's send.
var DiscordChannel = notification.NewChannel("discord", (*Recipient).n03DiscordRoute, n03SendDiscord).
	OnQueue("go-high")

// n03DiscordRoute is the team's webhook, or the zero route when Discord is off
// or has no webhook, which skips the channel for that team.
func (r *Recipient) n03DiscordRoute() DiscordRoute {
	webhookURL := r.DiscordWebhookURL()
	if webhookURL == "" || r.Settings.Discord == nil {
		return DiscordRoute{}
	}

	return DiscordRoute{
		WebhookURL: webhookURL,
		Ping:       r.Settings.Discord.IsPingEnabled(),
		SettingsID: r.Settings.Discord.ID,
	}
}

// n03SendDiscord posts the embed the PHP DiscordMessage builds. It refuses an
// unsafe webhook without an error, so the queue does not retry a URL that will
// never be allowed, as the PHP job returns early after logging.
func n03SendDiscord(ctx context.Context, route DiscordRoute, message Discord) error {
	if err := n03CheckWebhookURL(ctx, route.WebhookURL); err != nil {
		slog.WarnContext(ctx, "Discord webhook URL is blocked", "url", n03RedactURL(route.WebhookURL), "error", err)

		return nil
	}

	if !route.Ping {
		message.Message.Critical = false
	}

	res, err := httpclient.JSON(message.Message.Payload(n03PayloadOptions(ctx))).
		CheckRedirect(n03RefuseRedirects).
		Post(ctx, route.WebhookURL)
	if err != nil {
		// The provider error names the full URL, so only the message is kept.
		return fmt.Errorf("Discord notification request to %s failed", n03RedactURL(route.WebhookURL))
	}

	return n03FinishDelivery(ctx, res, n03DiscordDelivery(route, message.Test), n03DiscordConfigurationError(res.Status))
}

// n03DiscordConfigurationError reports the statuses Discord returns for a
// deleted webhook or a missing access token, which disable the channel.
func n03DiscordConfigurationError(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound
}

// n03DiscordDelivery tracks the delivery on the team's Discord settings row.
func n03DiscordDelivery(route DiscordRoute, test bool) n03Delivery {
	delivery := n03Delivery{Channel: "Discord"}
	if test || route.SettingsID == 0 {
		return delivery
	}

	delivery.RecordSuccess = func(ctx context.Context) error {
		settings, err := model.Find[models.DiscordNotificationSettings](ctx, route.SettingsID)
		if err != nil {
			return fmt.Errorf("load the discord settings %d: %w", route.SettingsID, err)
		}

		return settings.RecordDeliverySuccess(ctx)
	}
	delivery.RecordFailure = func(ctx context.Context, reason string) error {
		settings, err := model.Find[models.DiscordNotificationSettings](ctx, route.SettingsID)
		if err != nil {
			return fmt.Errorf("load the discord settings %d: %w", route.SettingsID, err)
		}

		return settings.RecordDeliveryFailure(ctx, reason)
	}

	return delivery
}
