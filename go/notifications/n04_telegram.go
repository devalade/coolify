package notifications

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/httpclient"
	"go.laravel.com/notification"
)

// n04TelegramEndpoint is the Telegram Bot API base URL. The bot token follows
// it, and one method closes the path.
const n04TelegramEndpoint = "https://api.telegram.org/bot"

// TelegramThread names the settings column that holds the message thread a
// notification goes to.
type TelegramThread string

const (
	TelegramThreadNone                 TelegramThread = ""
	TelegramThreadDeploymentSuccess    TelegramThread = "deployment_success"
	TelegramThreadDeploymentFailure    TelegramThread = "deployment_failure"
	TelegramThreadStatusChange         TelegramThread = "status_change"
	TelegramThreadRestartLimitReached  TelegramThread = "restart_limit_reached"
	TelegramThreadBackupSuccess        TelegramThread = "backup_success"
	TelegramThreadBackupFailure        TelegramThread = "backup_failure"
	TelegramThreadScheduledTaskSuccess TelegramThread = "scheduled_task_success"
	TelegramThreadScheduledTaskFailure TelegramThread = "scheduled_task_failure"
	TelegramThreadDockerCleanupSuccess TelegramThread = "docker_cleanup_success"
	TelegramThreadDockerCleanupFailure TelegramThread = "docker_cleanup_failure"
	TelegramThreadServerDiskUsage      TelegramThread = "server_disk_usage"
	TelegramThreadServerReachable      TelegramThread = "server_reachable"
	TelegramThreadServerUnreachable    TelegramThread = "server_unreachable"
	TelegramThreadServerPatch          TelegramThread = "server_patch"
	TelegramThreadTraefikOutdated      TelegramThread = "traefik_outdated"
	TelegramThreadImageVulnerabilities TelegramThread = "image_vulnerabilities"
)

// TelegramButton is one inline button under a Telegram message.
type TelegramButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// TelegramMessage is a message for a team's Telegram chat. ThreadID is the
// topic it goes to, which the notification takes from
// Recipient.TelegramThread.
type TelegramMessage struct {
	Text     string
	Buttons  []TelegramButton
	ThreadID string
}

// TelegramPayload is the body of a Telegram sendMessage request. PHP always
// sends reply_markup, even with no button, and leaves it out of the retry that
// carries the links inline.
type TelegramPayload struct {
	ChatID          string `json:"chat_id"`
	Text            string `json:"text"`
	MessageThreadID string `json:"message_thread_id,omitempty"`
	ReplyMarkup     string `json:"reply_markup,omitempty"`
}

// TelegramDelivery is where a team's Telegram message goes, and the settings
// row that counts a permanent delivery failure. SettingsID is 0 for a test
// notification, whose failures never turn the channel off.
type TelegramDelivery struct {
	Token      string
	ChatID     string
	SettingsID int64
}

// TelegramDelivery returns the team's bot and chat, or the zero target when
// either is missing, as the PHP channel skips the message then. The channel
// itself has no per-team switch: the token and chat are the switch.
func (r *Recipient) TelegramDelivery() TelegramDelivery {
	settings := r.Settings.Telegram
	if settings == nil || settings.TelegramToken == nil || settings.TelegramChatID == nil {
		return TelegramDelivery{}
	}

	return TelegramDelivery{
		Token:      settings.TelegramToken.Value,
		ChatID:     settings.TelegramChatID.Value,
		SettingsID: settings.ID,
	}
}

// TelegramThread returns the thread id stored in column, or the empty string
// when the team leaves that notification in the chat's main thread.
func (r *Recipient) TelegramThread(column TelegramThread) string {
	settings := r.Settings.Telegram
	if settings == nil {
		return ""
	}

	var thread *crypt.Encrypted[string]

	switch column {
	case TelegramThreadDeploymentSuccess:
		thread = settings.TelegramNotificationsDeploymentSuccessThreadID
	case TelegramThreadDeploymentFailure:
		thread = settings.TelegramNotificationsDeploymentFailureThreadID
	case TelegramThreadStatusChange:
		thread = settings.TelegramNotificationsStatusChangeThreadID
	case TelegramThreadRestartLimitReached:
		thread = settings.TelegramNotificationsRestartLimitReachedThreadID
	case TelegramThreadBackupSuccess:
		thread = settings.TelegramNotificationsBackupSuccessThreadID
	case TelegramThreadBackupFailure:
		thread = settings.TelegramNotificationsBackupFailureThreadID
	case TelegramThreadScheduledTaskSuccess:
		thread = settings.TelegramNotificationsScheduledTaskSuccessThreadID
	case TelegramThreadScheduledTaskFailure:
		thread = settings.TelegramNotificationsScheduledTaskFailureThreadID
	case TelegramThreadDockerCleanupSuccess:
		thread = settings.TelegramNotificationsDockerCleanupSuccessThreadID
	case TelegramThreadDockerCleanupFailure:
		thread = settings.TelegramNotificationsDockerCleanupFailureThreadID
	case TelegramThreadServerDiskUsage:
		thread = settings.TelegramNotificationsServerDiskUsageThreadID
	case TelegramThreadServerReachable:
		thread = settings.TelegramNotificationsServerReachableThreadID
	case TelegramThreadServerUnreachable:
		thread = settings.TelegramNotificationsServerUnreachableThreadID
	case TelegramThreadServerPatch:
		thread = settings.TelegramNotificationsServerPatchThreadID
	case TelegramThreadTraefikOutdated:
		thread = settings.TelegramNotificationsTraefikOutdatedThreadID
	case TelegramThreadImageVulnerabilities:
		thread = settings.TelegramNotificationsImageVulnerabilitiesThreadID
	}

	if thread == nil {
		return ""
	}

	return thread.Value
}

// TelegramThreadColumn returns the settings column that holds the thread of a
// notification, named by its PHP class, exactly as TelegramChannel matches on
// get_class in PHP. A volume backup success with a warning goes to the failure
// thread, because it needs attention.
func TelegramThreadColumn(notification string, warning bool) TelegramThread {
	switch notification {
	case "App\\Notifications\\Application\\DeploymentSuccess":
		return TelegramThreadDeploymentSuccess
	case "App\\Notifications\\Application\\DeploymentFailed":
		return TelegramThreadDeploymentFailure
	case "App\\Notifications\\Application\\StatusChanged",
		"App\\Notifications\\Container\\ContainerRestarted":
		return TelegramThreadStatusChange
	case "App\\Notifications\\Application\\RestartLimitReached":
		return TelegramThreadRestartLimitReached
	case "App\\Notifications\\Database\\BackupSuccess":
		return TelegramThreadBackupSuccess
	case "App\\Notifications\\VolumeBackup\\BackupSuccess":
		if warning {
			return TelegramThreadBackupFailure
		}

		return TelegramThreadBackupSuccess
	case "App\\Notifications\\Database\\BackupFailed",
		"App\\Notifications\\Database\\BackupMissing",
		"App\\Notifications\\Database\\BackupSuccessWithS3Warning",
		"App\\Notifications\\VolumeBackup\\BackupFailed",
		"App\\Notifications\\VolumeBackup\\BackupMissing",
		"App\\Notifications\\VolumeBackup\\RecoveryFailed":
		return TelegramThreadBackupFailure
	case "App\\Notifications\\ScheduledTask\\TaskSuccess":
		return TelegramThreadScheduledTaskSuccess
	case "App\\Notifications\\ScheduledTask\\TaskFailed":
		return TelegramThreadScheduledTaskFailure
	case "App\\Notifications\\Server\\DockerCleanupSuccess":
		return TelegramThreadDockerCleanupSuccess
	case "App\\Notifications\\Server\\DockerCleanupFailed":
		return TelegramThreadDockerCleanupFailure
	case "App\\Notifications\\Server\\HighDiskUsage":
		return TelegramThreadServerDiskUsage
	case "App\\Notifications\\Server\\Unreachable":
		return TelegramThreadServerUnreachable
	case "App\\Notifications\\Server\\Reachable":
		return TelegramThreadServerReachable
	case "App\\Notifications\\Server\\ServerPatchCheck":
		return TelegramThreadServerPatch
	case "App\\Notifications\\Server\\TraefikVersionOutdated":
		return TelegramThreadTraefikOutdated
	case "App\\Notifications\\ImageScan\\VulnerabilityDigest",
		"App\\Notifications\\ImageScan\\ExploitedProblemFound":
		return TelegramThreadImageVulnerabilities
	}

	return TelegramThreadNone
}

// TelegramChannel delivers team notifications to Telegram. A message that
// Telegram rejects for an unopenable button URL is sent again with the links
// in the text, because Telegram refuses the whole message otherwise.
func TelegramChannel() notification.Channel {
	return notification.NewChannel("telegram", func(r *Recipient) TelegramDelivery {
		return r.TelegramDelivery()
	}, n04SendTelegram)
}

// Payload builds the sendMessage body with the inline keyboard. A button that
// points at localhost is rewritten to the instance URL, so a phone can open it.
func (m TelegramMessage) Payload(appURL, chatID string) (TelegramPayload, error) {
	buttons := m.n04Buttons(appURL)

	keyboard, err := json.Marshal(struct {
		InlineKeyboard [][]TelegramButton `json:"inline_keyboard"`
	}{InlineKeyboard: [][]TelegramButton{buttons}})
	if err != nil {
		return TelegramPayload{}, fmt.Errorf("encode the telegram buttons: %w", err)
	}

	return TelegramPayload{
		ChatID:          strings.TrimSpace(chatID),
		Text:            m.Text,
		MessageThreadID: m.ThreadID,
		// PHP encodes the markup with json_encode, which escapes every slash.
		ReplyMarkup: strings.ReplaceAll(string(keyboard), "/", `\/`),
	}, nil
}

// LinkFallback is the body Telegram accepts when it refuses a button URL: the
// same text with every button link on its own line, and no reply markup.
func (m TelegramMessage) LinkFallback(appURL, chatID string) TelegramPayload {
	links := make([]string, 0, len(m.Buttons))
	for _, button := range m.n04Buttons(appURL) {
		links = append(links, button.Text+": "+button.URL)
	}

	return TelegramPayload{
		ChatID:          strings.TrimSpace(chatID),
		Text:            m.Text + "\n\n" + strings.Join(links, "\n"),
		MessageThreadID: m.ThreadID,
	}
}

// n04Buttons returns the inline buttons with their links ready to open from a
// phone: a missing text becomes "Click here", and localhost becomes the
// instance URL.
func (m TelegramMessage) n04Buttons(appURL string) []TelegramButton {
	buttons := make([]TelegramButton, 0, len(m.Buttons))
	for _, button := range m.Buttons {
		text := button.Text
		if text == "" {
			text = "Click here"
		}
		buttons = append(buttons, TelegramButton{
			Text: text,
			URL:  strings.ReplaceAll(button.URL, "http://localhost", appURL),
		})
	}

	return buttons
}

// n04SendTelegram posts one message. A pasted token or chat id often keeps a
// space or new line, which makes the URL malformed, so both are trimmed.
func n04SendTelegram(ctx context.Context, target TelegramDelivery, message TelegramMessage) error {
	// The PHP channel drops a notification that has no text at all.
	if message.Text == "" {
		return nil
	}

	settings, err := n04TelegramSettings(ctx, target.SettingsID)
	if err != nil {
		return err
	}

	appURL := config.From(ctx).App.URL
	url := n04TelegramEndpoint + strings.TrimSpace(target.Token) + "/sendMessage"

	payload, err := message.Payload(appURL, target.ChatID)
	if err != nil {
		return err
	}

	response, err := n04SendRequest("Telegram", url, func() (*httpclient.Response, error) {
		return httpclient.JSON(payload).Post(ctx, url)
	})
	if err != nil {
		return err
	}

	// Telegram rejects the whole message when it cannot open a button URL, for
	// example localhost or an IP address without a domain.
	if len(message.Buttons) > 0 && response.Status == http.StatusBadRequest &&
		n04ContainsFold(n04JSONField(response.Body, "description"), "button url", "button_url") {
		fallback := message.LinkFallback(appURL, target.ChatID)

		response, err = n04SendRequest("Telegram", url, func() (*httpclient.Response, error) {
			return httpclient.JSON(fallback).Post(ctx, url)
		})
		if err != nil {
			return err
		}
	}

	return n04HandleResponse(ctx, response, "Telegram", n04TelegramConfigurationError(response), settings)
}

// n04TelegramConfigurationError reports whether the answer names a problem
// with the bot or the chat, which retrying cannot fix: 401 an invalid token,
// 403 a blocked or removed bot, 404 a malformed token, and 400 a chat that does
// not exist.
func n04TelegramConfigurationError(response *httpclient.Response) bool {
	switch response.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	case http.StatusBadRequest:
		return n04ContainsFold(n04JSONField(response.Body, "description"), "chat not found")
	}

	return false
}
