package notifications

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/httpclient"
	"go.laravel.com/model"
	"go.laravel.com/notification"

	"app/models"
)

// Slack is one Slack message on its way to a team's webhook. Test marks a
// notification the team sent from its settings page, whose delivery failure
// does not count against the channel.
type Slack struct {
	Message SlackMessage `json:"message"`
	Test    bool         `json:"test,omitempty"`
}

// SlackRoute is where a team's Slack notifications go.
type SlackRoute struct {
	WebhookURL string `json:"webhook_url"`
	SettingsID int64  `json:"settings_id,omitempty"`
}

// SlackChannel posts Slack messages to the webhook a team configured. The PHP
// channel dispatches SendMessageToSlackJob; here the queue dispatch is
// notifications.Queue, which enqueues this channel's send. The name differs
// from the framework's "slack" channel, which posts to the Slack API with a
// bot token rather than to an incoming webhook.
var SlackChannel = notification.NewChannel("slack-webhook", (*Recipient).n03SlackRoute, n03SendSlack).
	OnQueue("go-high")

// n03SlackRoute is the team's webhook, or the zero route when Slack is off or
// has no webhook, which skips the channel for that team.
func (r *Recipient) n03SlackRoute() SlackRoute {
	webhookURL := r.SlackWebhookURL()
	if webhookURL == "" || r.Settings.Slack == nil {
		return SlackRoute{}
	}

	return SlackRoute{WebhookURL: webhookURL, SettingsID: r.Settings.Slack.ID}
}

// n03SendSlack posts the body PHP builds: Block Kit for a Slack incoming
// webhook, and the simpler Mattermost body for every other host, which also
// works as a fallback for Slack.
func n03SendSlack(ctx context.Context, route SlackRoute, message Slack) error {
	if err := n03CheckWebhookURL(ctx, route.WebhookURL); err != nil {
		slog.WarnContext(ctx, "Slack webhook URL is blocked", "url", n03RedactURL(route.WebhookURL), "error", err)

		return nil
	}

	res, err := httpclient.JSON(n03SlackPayload(route.WebhookURL, message.Message, config.From(ctx).App.Name)).
		CheckRedirect(n03RefuseRedirects).
		Post(ctx, route.WebhookURL)
	if err != nil {
		// The provider error names the full URL, so only the message is kept.
		return fmt.Errorf("Slack notification request to %s failed", n03RedactURL(route.WebhookURL))
	}

	return n03FinishDelivery(ctx, res, n03SlackDelivery(route, message.Test), n03SlackConfigurationError(res.Status))
}

// n03SlackConfigurationError reports the statuses Slack and Mattermost return
// for a deleted or archived webhook, which disable the channel.
func n03SlackConfigurationError(status int) bool {
	return status == http.StatusForbidden || status == http.StatusNotFound || status == http.StatusGone
}

// n03SlackDelivery tracks the delivery on the team's Slack settings row.
func n03SlackDelivery(route SlackRoute, test bool) n03Delivery {
	delivery := n03Delivery{Channel: "Slack"}
	if test || route.SettingsID == 0 {
		return delivery
	}

	delivery.RecordSuccess = func(ctx context.Context) error {
		settings, err := model.Find[models.SlackNotificationSettings](ctx, route.SettingsID)
		if err != nil {
			return fmt.Errorf("load the slack settings %d: %w", route.SettingsID, err)
		}

		return settings.RecordDeliverySuccess(ctx)
	}
	delivery.RecordFailure = func(ctx context.Context, reason string) error {
		settings, err := model.Find[models.SlackNotificationSettings](ctx, route.SettingsID)
		if err != nil {
			return fmt.Errorf("load the slack settings %d: %w", route.SettingsID, err)
		}

		return settings.RecordDeliveryFailure(ctx, reason)
	}

	return delivery
}

// n03IsSlackWebhook reports whether the URL is a Slack incoming webhook rather
// than a Mattermost one, as SendMessageToSlackJob decides the body.
func n03IsSlackWebhook(webhookURL string) bool {
	parsed, err := url.Parse(webhookURL)
	if err != nil {
		return false
	}

	return strings.EqualFold(parsed.Scheme, "https") && strings.EqualFold(parsed.Host, "hooks.slack.com")
}

// n03SlackPayload is the JSON body posted to the webhook.
func n03SlackPayload(webhookURL string, message SlackMessage, username string) any {
	if n03IsSlackWebhook(webhookURL) {
		return n03SlackBody{
			Text: message.Title,
			Blocks: []n03SlackBlock{{
				Type: "section",
				Text: n03SlackText{Type: "plain_text", Text: "Coolify Notification"},
			}},
			Attachments: []n03SlackAttachment{{
				Color: message.Color,
				Blocks: []n03SlackBlock{
					{Type: "header", Text: n03SlackText{Type: "plain_text", Text: message.Title}},
					{Type: "section", Text: n03SlackText{Type: "mrkdwn", Text: message.Description}},
				},
			}},
		}
	}

	return n03MattermostBody{
		Username: username,
		Attachments: []n03MattermostAttachment{{
			Title:  message.Title,
			Color:  message.Color,
			Text:   message.Description,
			Footer: username,
		}},
	}
}

type n03SlackBody struct {
	Text        string               `json:"text"`
	Blocks      []n03SlackBlock      `json:"blocks"`
	Attachments []n03SlackAttachment `json:"attachments"`
}

type n03SlackBlock struct {
	Type string       `json:"type"`
	Text n03SlackText `json:"text"`
}

type n03SlackText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type n03SlackAttachment struct {
	Color  string          `json:"color"`
	Blocks []n03SlackBlock `json:"blocks"`
}

type n03MattermostBody struct {
	Username    string                    `json:"username"`
	Attachments []n03MattermostAttachment `json:"attachments"`
}

type n03MattermostAttachment struct {
	Title  string `json:"title"`
	Color  string `json:"color"`
	Text   string `json:"text"`
	Footer string `json:"footer"`
}
