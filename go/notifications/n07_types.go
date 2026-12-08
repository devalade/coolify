package notifications

import (
	"strings"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// TelegramMessage is the text and the inline buttons of a Telegram
// notification, as the array a PHP notification returns from toTelegram().
type TelegramMessage struct {
	Message string           `json:"message"`
	Buttons []TelegramButton `json:"buttons,omitempty"`
}

// TelegramButton is one inline button of a Telegram message.
type TelegramButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// WebhookPayload is the JSON body Coolify posts to a team's custom webhook.
type WebhookPayload map[string]any

// n07ServerMessage is the server a notification reports and the instance base
// URL its links use, so building a message never queries the database.
type n07ServerMessage struct {
	server *models.Server
	appURL string
}

// n07ServerURL is base_url().'/server/'.$uuid.$path, as the PHP notifications
// build their links, with a single slash between the host and the path.
func (m n07ServerMessage) n07ServerURL(path string) string {
	return strings.TrimSuffix(m.appURL, "/") + "/server/" + m.server.UUID + path
}

// n07AppURL is base_url() with an absolute path, such as the notifications page.
func (m n07ServerMessage) n07AppURL(path string) string {
	return n07AbsoluteURL(m.appURL, path)
}

// n07AbsoluteURL joins the instance base URL and an absolute path.
func n07AbsoluteURL(appURL, path string) string {
	return strings.TrimSuffix(appURL, "/") + path
}

// n07ServerSubject is the throttle subject of a notification about a server.
func n07ServerSubject(server *models.Server) (Subject, bool) {
	if server == nil {
		return Subject{}, false
	}

	return Subject{Type: "App\\Models\\Server", ID: server.ID}, true
}

// n07Renderer builds the message a server notification sends on each channel.
type n07Renderer interface {
	Mail() mail.Message
	Discord() DiscordMessage
	Slack() SlackMessage
	Telegram() TelegramMessage
	Pushover() PushoverMessage
	Webhook() WebhookPayload
}

// n07Messages returns the messages of the channels the team enabled for event,
// as PHP's via() picks the channels before a message is built.
func n07Messages(recipient *Recipient, event string, n n07Renderer) notification.Messages {
	messages := notification.Messages{}

	for _, channel := range recipient.Settings.EnabledChannels(event) {
		switch channel {
		case models.NotificationChannelEmail:
			messages.Mail = n.Mail()
		case models.NotificationChannelDiscord:
			messages.Channels = append(messages.Channels, n.Discord())
		case models.NotificationChannelSlack:
			messages.Channels = append(messages.Channels, n.Slack())
		case models.NotificationChannelTelegram:
			messages.Channels = append(messages.Channels, n.Telegram())
		case models.NotificationChannelPushover:
			messages.Channels = append(messages.Channels, n.Pushover())
		case models.NotificationChannelWebhook:
			messages.Channels = append(messages.Channels, n.Webhook())
		}
	}

	return messages
}

// n07Ucfirst upper-cases the first byte of value, as PHP's ucfirst does.
func n07Ucfirst(value string) string {
	if value == "" {
		return ""
	}

	return strings.ToUpper(value[:1]) + value[1:]
}

// n07Filled reports whether value is set, as PHP's filled() decides which
// patch updates can restart Docker or the server.
func n07Filled(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case bool:
		return v
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		return true
	}
}

// n07MapString reads a string value of a JSON object, or fallback when the key
// is missing.
func n07MapString(values map[string]any, key, fallback string) string {
	if value, ok := values[key].(string); ok {
		return value
	}

	return fallback
}

// n07MapHas reports whether a JSON object has key with a value other than null.
func n07MapHas(values map[string]any, key string) bool {
	value, ok := values[key]

	return ok && value != nil
}
