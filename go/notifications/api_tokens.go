package notifications

import (
	"fmt"

	"go.laravel.com/notification"

	"app/models"
)

// ApiTokenExpiringNotification warns a team that one of its API tokens expires
// soon. PHP's ApiTokenExpiringNotification.
type ApiTokenExpiringNotification struct {
	CustomEmailNotification

	TokenName string
	ExpiresAt string
	ManageURL string
}

// Event is the notification event of an expiring API token.
func (ApiTokenExpiringNotification) Event() string { return "api_token_expiring" }

// Messages builds the message for every channel the team receives
// api_token_expiring notifications on.
func (n ApiTokenExpiringNotification) Messages(recipient *Recipient) (notification.Messages, error) {
	title := "🔑 API token expiring soon"
	description := fmt.Sprintf(
		"API token **%s** expires on %s.\n\n**Action Required:** Rotate this token before it expires to avoid API outages.",
		n.TokenName, n.ExpiresAt,
	)
	telegram := fmt.Sprintf(
		"Coolify: API token '%s' expires on %s.\n\nAction Required: Rotate this token before it expires to avoid API outages.",
		n.TokenName, n.ExpiresAt,
	)
	pushover := fmt.Sprintf(
		"API token <b>%s</b> expires on %s.<br/><br/><b>Action Required:</b> Rotate this token before it expires to avoid API outages.",
		n.TokenName, n.ExpiresAt,
	)
	slack := fmt.Sprintf(
		"API token *%s* expires on %s.\n\n*Action Required:* Rotate this token before it expires to avoid API outages.\n\nManage tokens: %s",
		n.TokenName, n.ExpiresAt, n.ManageURL,
	)

	mailMessage := n08Mailable{
		Subject: fmt.Sprintf("Coolify: API token '%s' expires on %s", n.TokenName, n.ExpiresAt),
		View:    "emails.api-token-expiring",
		Data: n08ApiTokenExpiringMail{
			TokenName: n.TokenName,
			ExpiresAt: n.ExpiresAt,
			ManageURL: n.ManageURL,
		},
	}

	return n08Assemble(recipient.Settings.EnabledChannels(n.Event()), mailMessage, func(channel models.NotificationChannel) any {
		switch channel {
		case models.NotificationChannelDiscord:
			return NewDiscordMessage(title, description, DiscordWarningColor()).
				AddField("Manage tokens", fmt.Sprintf("[Open API Tokens](%s)", n.ManageURL), false)
		case models.NotificationChannelTelegram:
			return TelegramMessage{
				Message: telegram,
				Buttons: []TelegramButton{{Text: "Manage API tokens", URL: n.ManageURL}},
			}
		case models.NotificationChannelSlack:
			return SlackMessage{Title: title, Description: slack, Color: SlackWarningColor()}
		case models.NotificationChannelPushover:
			return PushoverMessage{
				Title:   "API token expiring soon",
				Message: pushover,
				Level:   "warning",
				Buttons: []PushoverButton{{Text: "Manage API tokens", URL: n.ManageURL}},
			}
		case models.NotificationChannelWebhook:
			return WebhookMessage{
				"success":    false,
				"message":    fmt.Sprintf("API token '%s' expires on %s. Rotate this token before it expires to avoid API outages.", n.TokenName, n.ExpiresAt),
				"event":      "api_token_expiring",
				"token_name": n.TokenName,
				"expires_at": n.ExpiresAt,
				"url":        n.ManageURL,
			}
		default:
			return nil
		}
	}), nil
}

// n08ApiTokenExpiringMail is the data of the expiring-token email view.
type n08ApiTokenExpiringMail struct {
	TokenName string `json:"tokenName"`
	ExpiresAt string `json:"expiresAt"`
	ManageURL string `json:"manageUrl"`
}

// ApiTokenFailingNotification tells a team that one of its API tokens keeps
// sending failed requests, so Coolify answers them with 429. PHP's
// ApiTokenFailingNotification.
type ApiTokenFailingNotification struct {
	CustomEmailNotification

	TokenName      string
	FailedRequests int
	LastRequest    string
	ManageURL      string
}

// Event is the notification event of a failing API token.
func (ApiTokenFailingNotification) Event() string { return "api_token_failing" }

// Messages builds the message for every channel the team receives
// api_token_failing notifications on.
func (n ApiTokenFailingNotification) Messages(recipient *Recipient) (notification.Messages, error) {
	summary := n.summary()
	action := n.action()

	discordDescription := summary + "\n\n**Action Required:** " + action
	telegram := fmt.Sprintf(
		"Coolify: %s\n\nLast failed request: %s\n\nAction Required: %s",
		summary, n.LastRequest, action,
	)
	pushover := n08HTMLText(summary) + "<br/><br/>" +
		"Last failed request: " + n08HTMLText(n.LastRequest) + "<br/><br/>" +
		"<b>Action Required:</b> " + n08HTMLText(action)
	slack := summary + "\n\n" +
		"Last failed request: " + n.LastRequest + "\n\n" +
		"*Action Required:* " + action + "\n\n" +
		"Manage tokens: " + n.ManageURL

	mailMessage := n08Mailable{
		Subject: fmt.Sprintf("Coolify: API token '%s' sends many failed requests", n.TokenName),
		View:    "emails.api-token-failing",
		Data: n08ApiTokenFailingMail{
			Summary:     summary,
			Action:      action,
			LastRequest: n.LastRequest,
			ManageURL:   n.ManageURL,
		},
	}

	return n08Assemble(recipient.Settings.EnabledChannels(n.Event()), mailMessage, func(channel models.NotificationChannel) any {
		switch channel {
		case models.NotificationChannelDiscord:
			return NewDiscordMessage("🔑 API token sends many failed requests", discordDescription, DiscordWarningColor()).
				AddField("Last failed request", n.LastRequest, false).
				AddField("Manage tokens", fmt.Sprintf("[Open API Tokens](%s)", n.ManageURL), false)
		case models.NotificationChannelTelegram:
			return TelegramMessage{
				Message: telegram,
				Buttons: []TelegramButton{{Text: "Manage API tokens", URL: n.ManageURL}},
			}
		case models.NotificationChannelSlack:
			return SlackMessage{
				Title:       "🔑 API token sends many failed requests",
				Description: slack,
				Color:       SlackWarningColor(),
			}
		case models.NotificationChannelPushover:
			return PushoverMessage{
				Title:   "API token sends many failed requests",
				Message: pushover,
				Level:   "warning",
				Buttons: []PushoverButton{{Text: "Manage API tokens", URL: n.ManageURL}},
			}
		case models.NotificationChannelWebhook:
			return WebhookMessage{
				"success":         false,
				"message":         summary,
				"event":           "api_token_failing",
				"token_name":      n.TokenName,
				"failed_requests": n.FailedRequests,
				"last_request":    n.LastRequest,
				"url":             n.ManageURL,
			}
		default:
			return nil
		}
	}), nil
}

// summary is the sentence that states what the token did.
func (n ApiTokenFailingNotification) summary() string {
	return fmt.Sprintf(
		"API token '%s' sent %d failed requests in one minute. Coolify now answers its requests with 429 (Too Many Requests) until the failures stop.",
		n.TokenName, n.FailedRequests,
	)
}

// action is the sentence that says what the team should do.
func (n ApiTokenFailingNotification) action() string {
	return "Find the client that uses this token and fix its requests, give the token the permissions it needs, or revoke the token."
}

// n08ApiTokenFailingMail is the data of the failing-token email view.
type n08ApiTokenFailingMail struct {
	Summary     string `json:"summary"`
	Action      string `json:"action"`
	LastRequest string `json:"lastRequest"`
	ManageURL   string `json:"manageUrl"`
}
