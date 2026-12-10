package notifications

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"go.laravel.com/httpclient"
	"go.laravel.com/notification"
)

// AllChannels returns every channel a team can turn on: Discord, Slack,
// email, Telegram, Pushover and webhook. bootstrap registers all of them,
// because a message for an unregistered channel panics at send time.
func AllChannels() []notification.Channel {
	return append(DiscordSlackChannels(),
		EmailChannel,
		TelegramChannel(),
		PushoverChannel(),
		WebhookChannel(),
	)
}

// DiscordSlackChannels returns the package channels that post to a team's
// Discord and Slack incoming webhooks, in the shapes Coolify sends them.
func DiscordSlackChannels() []notification.Channel {
	return []notification.Channel{
		DiscordChannel,
		SlackChannel,
	}
}

// n03Delivery records the provider's answer on the settings row that asked for
// the message. A test notification leaves both functions nil, so a broken
// webhook never counts against a team that only tried it.
type n03Delivery struct {
	Channel       string
	RecordSuccess func(context.Context) error
	RecordFailure func(context.Context, string) error
}

// n03FinishDelivery applies the response rules of HandlesNotificationResponse:
// a rate limit or server error is retried by the queue, a configuration error
// counts against the channel, and any other client error is only logged,
// because a payload problem must never disable a team's channel.
func n03FinishDelivery(ctx context.Context, res *httpclient.Response, delivery n03Delivery, configurationError bool) error {
	if res.Successful() {
		if delivery.RecordSuccess == nil {
			return nil
		}

		return delivery.RecordSuccess(ctx)
	}

	if res.Status == http.StatusTooManyRequests || res.ServerError() {
		return fmt.Errorf("%s notification failed with %d status code", delivery.Channel, res.Status)
	}

	reason := fmt.Sprintf("%s returned HTTP %d (%s).", delivery.Channel, res.Status, n03StatusText(res.Status))
	if configurationError {
		if delivery.RecordFailure == nil {
			return nil
		}

		return delivery.RecordFailure(ctx, reason)
	}

	slog.WarnContext(ctx, delivery.Channel+" rejected the notification", "reason", reason)

	return nil
}

// n03StatusText is the reason phrase PHP writes in the failure reason.
func n03StatusText(status int) string {
	if text := http.StatusText(status); text != "" {
		return text
	}

	return "Client Error"
}

// n03RefuseRedirects stops a webhook from redirecting the instance to another
// host, which PHP's allow_redirects = false does for the same message.
func n03RefuseRedirects(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}
