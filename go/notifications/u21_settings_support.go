package notifications

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/httpclient"

	"app/models"
)

// U21BaseURL is base_url(): the address a test notification links to.
func U21BaseURL(ctx context.Context) string {
	return strings.TrimRight(n05BaseURL(ctx), "/")
}

// U21CheckWebhookURL applies the SafeWebhookUrl rule to a webhook address a
// team typed on its notification settings page. It returns the validation
// message, or the empty string when the address is allowed. attribute is the
// field name in the message, such as "discord webhook url".
func U21CheckWebhookURL(ctx context.Context, attribute, rawURL string) string {
	err := n03CheckWebhookURL(ctx, rawURL)
	if err == nil {
		return ""
	}

	reason := err.Error()
	switch {
	case strings.Contains(reason, "must be a valid URL"):
		return "The " + attribute + " must be a valid URL."
	case strings.Contains(reason, "scheme"):
		return "The " + attribute + " must use the http or https scheme."
	case strings.Contains(reason, "must contain a host"):
		return "The " + attribute + " must contain a valid host."
	case strings.Contains(reason, "trailing dot"):
		return "The " + attribute + " host must not end with a trailing dot."
	case strings.Contains(reason, "could not be resolved"):
		return "The " + attribute + " host could not be resolved."
	}

	return "The " + attribute + " points to a local or private address that is not allowed. Configure allowed internal targets in the instance settings (Advanced)."
}

// U21CheckSMTPHost applies the SafeSmtpHost rule to the host of a team's own
// SMTP server. It returns the validation message, or the empty string when the
// host is allowed.
func U21CheckSMTPHost(ctx context.Context, host string) string {
	_, err := n02SMTPConnectAddress(ctx, host)

	switch {
	case err == nil:
		return ""
	case errors.Is(err, errSMTPHostUnresolved):
		return "The SMTP host could not be resolved."
	case strings.Contains(err.Error(), "not a valid hostname"):
		return "The SMTP host must be a valid hostname or IP address."
	case errors.Is(err, errSMTPHostNotAllowed):
		return "The SMTP host points to a local or private address that is not allowed. Ask your Coolify administrator to allow this host."
	}

	return "The SMTP host could not be checked."
}

// U21UseHostLookup replaces the DNS lookup of the webhook and SMTP host checks
// and returns the function that restores the system resolver. Tests use it so
// they never ask DNS.
func U21UseHostLookup(lookup func(ctx context.Context, host string) ([]netip.Addr, error)) (restore func()) {
	oldWebhook, oldSMTP := n03LookupHost, n02LookupIP
	n03LookupHost = lookup
	n02LookupIP = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		addresses, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		result := make([]net.IPAddr, 0, len(addresses))
		for _, address := range addresses {
			result = append(result, net.IPAddr{IP: address.AsSlice()})
		}

		return result, nil
	}

	oldResolver := u21WebhookResolver
	u21WebhookResolver = func(ctx context.Context, host string) ([]string, error) {
		addresses, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		result := make([]string, 0, len(addresses))
		for _, address := range addresses {
			result = append(result, address.String())
		}

		return result, nil
	}

	return func() {
		n03LookupHost, n02LookupIP, u21WebhookResolver = oldWebhook, oldSMTP, oldResolver
	}
}

// U21TelegramTestResult is what Telegram answered a test message with.
type U21TelegramTestResult struct {
	Status      int
	Description string
}

// Rejected reports whether Telegram refused the message.
func (r U21TelegramTestResult) Rejected() bool {
	return r.Status < 200 || r.Status >= 300
}

// U21SendTelegramTest posts the test message to a bot and chat and returns the
// answer without turning the channel off on a failure, as the PHP settings page
// calls SendMessageToTelegramJob::sendMessage() itself so the user sees the
// error Telegram gives.
func U21SendTelegramTest(ctx context.Context, token, chatID string, dev bool) (U21TelegramTestResult, error) {
	appURL := U21BaseURL(ctx)
	dashboard := appURL
	if dev {
		dashboard = TestDevTelegramURL
	}
	message := TelegramMessage{
		Text:    "Coolify: This is a test Telegram notification from Coolify.",
		Buttons: []TelegramButton{{Text: "Go to your dashboard", URL: dashboard}},
	}

	endpoint := n04TelegramEndpoint + strings.TrimSpace(token) + "/sendMessage"
	payload, err := message.Payload(configAppURL(ctx), chatID)
	if err != nil {
		return U21TelegramTestResult{}, err
	}

	response, err := n04SendRequest("Telegram", endpoint, func() (*httpclient.Response, error) {
		return httpclient.JSON(payload).Post(ctx, endpoint)
	})
	if err != nil {
		return U21TelegramTestResult{}, err
	}

	if len(message.Buttons) > 0 && response.Status == http.StatusBadRequest &&
		n04ContainsFold(n04JSONField(response.Body, "description"), "button url", "button_url") {
		fallback := message.LinkFallback(configAppURL(ctx), chatID)
		response, err = n04SendRequest("Telegram", endpoint, func() (*httpclient.Response, error) {
			return httpclient.JSON(fallback).Post(ctx, endpoint)
		})
		if err != nil {
			return U21TelegramTestResult{}, err
		}
	}

	return U21TelegramTestResult{Status: response.Status, Description: n04JSONField(response.Body, "description")}, nil
}

// U21TeamEmailSettings is the team's own email settings row.
func U21TeamEmailSettings(ctx context.Context, team *models.Team) (*models.EmailNotificationSettings, error) {
	settings, err := team.NotificationSettingsFor(ctx, models.NotificationChannelEmail)
	if err != nil {
		return nil, fmt.Errorf("load the email notification settings of team %d: %w", team.ID, err)
	}
	email, ok := settings.(*models.EmailNotificationSettings)
	if !ok || email == nil {
		return nil, fmt.Errorf("team %d has no email notification settings", team.ID)
	}

	return email, nil
}

// configAppURL is config('app.url'), the base of a localhost button link.
func configAppURL(ctx context.Context) string {
	return config.From(ctx).App.URL
}

// u21WebhookResolver resolves the host of a test webhook. Nil asks the system
// resolver; U21UseHostLookup replaces it in tests.
var u21WebhookResolver WebhookResolver

// U21TestRoute is where a test message of the settings page goes: the webhook
// address of Discord, Slack, or a custom webhook, or the token and user key of
// Pushover.
type U21TestRoute struct {
	URL      string
	APIToken string
	UserKey  string
}

// U21SendTest sends the test message of a channel now, with the saved route of
// the team, and returns the error of the sender. As PHP's Test notification
// does, a failed test never counts against the channel.
func U21SendTest(ctx context.Context, channel string, route U21TestRoute) error {
	test := TestNotification{Channel: channel, AppURL: U21BaseURL(ctx)}
	messages, err := test.Messages(&Recipient{})
	if err != nil {
		return err
	}
	if len(messages.Channels) != 1 {
		return fmt.Errorf("no test message for the %s channel", channel)
	}

	switch message := messages.Channels[0].(type) {
	case DiscordMessage:
		return n03SendDiscord(ctx, DiscordRoute{WebhookURL: route.URL}, Discord{Message: message, Test: true})
	case SlackMessage:
		return n03SendSlack(ctx, SlackRoute{WebhookURL: route.URL}, Slack{Message: message, Test: true})
	case PushoverMessage:
		return n04SendPushover(ctx, PushoverDelivery{APIToken: route.APIToken, UserKey: route.UserKey}, message)
	case WebhookMessage:
		return n04SendWebhook(ctx, WebhookDelivery{URL: route.URL}, WebhookPayload(message), u21WebhookResolver)
	}

	return fmt.Errorf("no test sender for the %s channel", channel)
}
