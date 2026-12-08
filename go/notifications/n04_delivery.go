package notifications

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"go.laravel.com/httpclient"
	"go.laravel.com/model"

	"app/models"
)

// n04DeliverySettings is the settings row that counts a channel's permanent
// delivery failures, as App\Traits\TracksDeliveryFailures does in PHP. A test
// notification has no row, so its failures never turn the channel off.
type n04DeliverySettings interface {
	RecordDeliverySuccess(context.Context) error
	RecordDeliveryFailure(context.Context, string) error
}

// n04TelegramSettings loads the Telegram settings row that a delivery counts on.
func n04TelegramSettings(ctx context.Context, id int64) (n04DeliverySettings, error) {
	if id == 0 {
		return nil, nil
	}

	settings, err := model.Find[models.TelegramNotificationSettings](ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load the telegram notification settings %d: %w", id, err)
	}

	return &settings, nil
}

// n04PushoverSettings loads the Pushover settings row that a delivery counts on.
func n04PushoverSettings(ctx context.Context, id int64) (n04DeliverySettings, error) {
	if id == 0 {
		return nil, nil
	}

	settings, err := model.Find[models.PushoverNotificationSettings](ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load the pushover notification settings %d: %w", id, err)
	}

	return &settings, nil
}

// n04WebhookSettings loads the webhook settings row that a delivery counts on.
func n04WebhookSettings(ctx context.Context, id int64) (n04DeliverySettings, error) {
	if id == 0 {
		return nil, nil
	}

	settings, err := model.Find[models.WebhookNotificationSettings](ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load the webhook notification settings %d: %w", id, err)
	}

	return &settings, nil
}

// n04SendRequest sends one notification request. An HTTP client error, whose
// message holds the URL and with it the bot token or the webhook path, is
// replaced by one that only names the scheme and host, so the secret never
// reaches the logs or the failed jobs.
func n04SendRequest(channel, target string, send func() (*httpclient.Response, error)) (*httpclient.Response, error) {
	response, err := send()
	if err != nil {
		return nil, fmt.Errorf("%s notification request to %s failed (%T).", channel, n04RedactedURL(target), err)
	}

	return response, nil
}

// n04HandleResponse classifies the provider's answer, as
// HandlesNotificationResponse does in PHP. A rate limit or a server error is
// returned, so the queue retries the delivery. A configuration error counts as
// a delivery failure and is not retried. Any other client error comes from our
// own payload, so it is only logged: it must never turn the team's channel off.
func n04HandleResponse(ctx context.Context, response *httpclient.Response, channel string, configurationError bool, settings n04DeliverySettings) error {
	if response.Successful() {
		if settings == nil {
			return nil
		}
		if err := settings.RecordDeliverySuccess(ctx); err != nil {
			return fmt.Errorf("record a %s delivery: %w", channel, err)
		}

		return nil
	}

	if response.Status == http.StatusTooManyRequests || response.ServerError() {
		return fmt.Errorf("%s notification failed with %d status code.", channel, response.Status)
	}

	// The response body is never part of the reason: it can echo tokens or
	// webhook secrets.
	reason := fmt.Sprintf("%s returned HTTP %d (%s).", channel, response.Status, n04StatusText(response.Status))

	if configurationError {
		if settings == nil {
			return nil
		}
		if err := settings.RecordDeliveryFailure(ctx, reason); err != nil {
			return fmt.Errorf("record a %s delivery failure: %w", channel, err)
		}

		return nil
	}

	slog.WarnContext(ctx, channel+" rejected the notification", "reason", reason)

	return nil
}

// n04StatusText is the reason phrase of status, as PHP's
// Response::$statusTexts holds it, and "Client Error" for a code it lacks.
func n04StatusText(status int) string {
	if text := http.StatusText(status); text != "" {
		return text
	}

	return "Client Error"
}

// n04RedactedURL keeps only the scheme, host, and port of target, so a URL
// that holds a bot token or a secret path can be logged.
func n04RedactedURL(target string) string {
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "[invalid-url]"
	}

	return parsed.Scheme + "://" + parsed.Host
}

// n04JSONField reads one top-level string field of a JSON body, or the empty
// string when the body is not JSON or does not hold field.
func n04JSONField(body []byte, field string) string {
	var values map[string]any
	if err := json.Unmarshal(body, &values); err != nil {
		return ""
	}

	value, _ := values[field].(string)

	return value
}

// n04ContainsFold reports whether value holds any of needles, ignoring case, as
// Str::contains($value, $needles, true) does in PHP.
func n04ContainsFold(value string, needles ...string) bool {
	lower := strings.ToLower(value)
	for _, needle := range needles {
		if strings.Contains(lower, strings.ToLower(needle)) {
			return true
		}
	}

	return false
}
