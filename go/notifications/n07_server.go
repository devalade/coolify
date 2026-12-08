package notifications

import (
	"fmt"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// DockerCleanupFailed tells a team that the docker cleanup of a server failed.
// It repeats at most once a day while the cleanup keeps failing.
type DockerCleanupFailed struct {
	n07ServerMessage
	message string
}

// NewDockerCleanupFailed builds the notification for a failed cleanup.
func NewDockerCleanupFailed(server *models.Server, message, appURL string) DockerCleanupFailed {
	return DockerCleanupFailed{n07ServerMessage{server: server, appURL: appURL}, message}
}

func (n DockerCleanupFailed) Event() string { return "docker_cleanup_failure" }

func (n DockerCleanupFailed) ThrottleName() string {
	return "App\\Notifications\\Server\\DockerCleanupFailed"
}

func (n DockerCleanupFailed) ThrottleSubject() (Subject, bool) { return n07ServerSubject(n.server) }

func (n DockerCleanupFailed) ThrottleIntervalMinutes() int {
	return models.FailureReminderIntervalMinutes
}

func (n DockerCleanupFailed) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n DockerCleanupFailed) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: [ACTION REQUIRED] Docker cleanup job failed on %s", n.server.Name),
		View:    "emails.docker-cleanup-failed",
		Data: map[string]any{
			"name":     n.server.Name,
			"text":     n.message,
			"reminder": models.FailureReminderText,
		},
	}
}

func (n DockerCleanupFailed) Discord() DiscordMessage {
	return NewDiscordMessage(
		":cross_mark: Coolify: [ACTION REQUIRED] Docker cleanup job failed on "+n.server.Name,
		n.message,
		DiscordErrorColor(),
	)
}

func (n DockerCleanupFailed) Slack() SlackMessage {
	return SlackMessage{
		Title:       "Coolify: [ACTION REQUIRED] Docker cleanup job failed",
		Description: fmt.Sprintf("Docker cleanup job failed on '%s'!\n\n%s", n.server.Name, n.message),
		Color:       SlackErrorColor(),
	}
}

func (n DockerCleanupFailed) Telegram() TelegramMessage {
	return TelegramMessage{
		Message: fmt.Sprintf("Coolify: [ACTION REQUIRED] Docker cleanup job failed on %s!\n\n%s", n.server.Name, n.message),
	}
}

func (n DockerCleanupFailed) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Docker cleanup job failed",
		Level:   "error",
		Message: fmt.Sprintf("[ACTION REQUIRED] Docker cleanup job failed on %s!\n\n%s", n.server.Name, n.message),
	}
}

func (n DockerCleanupFailed) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":       false,
		"message":       "Docker cleanup job failed",
		"event":         "docker_cleanup_failed",
		"server_name":   n.server.Name,
		"server_uuid":   n.server.UUID,
		"error_message": n.message,
		"url":           n.n07ServerURL(""),
	}
}

// DockerCleanupSuccess tells a team that the docker cleanup of a server freed
// disk space.
type DockerCleanupSuccess struct {
	n07ServerMessage
	message string
}

// NewDockerCleanupSuccess builds the notification for a successful cleanup.
func NewDockerCleanupSuccess(server *models.Server, message, appURL string) DockerCleanupSuccess {
	return DockerCleanupSuccess{n07ServerMessage{server: server, appURL: appURL}, message}
}

func (n DockerCleanupSuccess) Event() string { return "docker_cleanup_success" }

func (n DockerCleanupSuccess) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n DockerCleanupSuccess) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Docker cleanup job succeeded on %s", n.server.Name),
		View:    "emails.docker-cleanup-success",
		Data: map[string]any{
			"name": n.server.Name,
			"text": n.message,
		},
	}
}

func (n DockerCleanupSuccess) Discord() DiscordMessage {
	return NewDiscordMessage(
		":white_check_mark: Coolify: Docker cleanup job succeeded on "+n.server.Name,
		n.message,
		DiscordSuccessColor(),
	)
}

func (n DockerCleanupSuccess) Slack() SlackMessage {
	return SlackMessage{
		Title:       "Coolify: Docker cleanup job succeeded",
		Description: fmt.Sprintf("Docker cleanup job succeeded on '%s'!\n\n%s", n.server.Name, n.message),
		Color:       SlackSuccessColor(),
	}
}

func (n DockerCleanupSuccess) Telegram() TelegramMessage {
	return TelegramMessage{
		Message: fmt.Sprintf("Coolify: Docker cleanup job succeeded on %s!\n\n%s", n.server.Name, n.message),
	}
}

func (n DockerCleanupSuccess) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Docker cleanup job succeeded",
		Level:   "success",
		Message: fmt.Sprintf("Docker cleanup job succeeded on %s!\n\n%s", n.server.Name, n.message),
	}
}

func (n DockerCleanupSuccess) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":         true,
		"message":         "Docker cleanup job succeeded",
		"event":           "docker_cleanup_success",
		"server_name":     n.server.Name,
		"server_uuid":     n.server.UUID,
		"cleanup_message": n.message,
		"url":             n.n07ServerURL(""),
	}
}

// ForceDisabled tells a paying team that its unpaid server was turned off.
type ForceDisabled struct {
	n07ServerMessage
}

// NewForceDisabled builds the notification for a server that was force disabled.
func NewForceDisabled(server *models.Server, appURL string) ForceDisabled {
	return ForceDisabled{n07ServerMessage{server: server, appURL: appURL}}
}

func (n ForceDisabled) Event() string { return "server_force_disabled" }

func (n ForceDisabled) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n ForceDisabled) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Server (%s) disabled because it is not paid!", n.server.Name),
		View:    "emails.server-force-disabled",
		Data:    map[string]any{"name": n.server.Name},
	}
}

func (n ForceDisabled) Discord() DiscordMessage {
	return NewDiscordMessage(
		":cross_mark: Server disabled",
		fmt.Sprintf("Server (%s) disabled because it is not paid!", n.server.Name),
		DiscordErrorColor(),
	).AddField("Please update your subscription to enable the server again!", "[Link](https://app.coolify.io/subscription)", false)
}

func (n ForceDisabled) Slack() SlackMessage {
	description := fmt.Sprintf("Server (%s) disabled because it is not paid!\n", n.server.Name)
	description += "All automations and integrations are stopped.\n\n"
	description += "Please update your subscription to enable the server again: https://app.coolify.io/subscription"

	return SlackMessage{Title: "Server disabled", Description: description, Color: SlackErrorColor()}
}

func (n ForceDisabled) Telegram() TelegramMessage {
	return TelegramMessage{
		Message: fmt.Sprintf("Coolify: Server (%s) disabled because it is not paid!\n All automations and integrations are stopped.\nPlease update your subscription to enable the server again [here](https://app.coolify.io/subscription).", n.server.Name),
	}
}

func (n ForceDisabled) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Server disabled",
		Level:   "error",
		Message: fmt.Sprintf("Server (%s) disabled because it is not paid!\n All automations and integrations are stopped.<br/>Please update your subscription to enable the server again [here](https://app.coolify.io/subscription).", n.server.Name),
	}
}

func (n ForceDisabled) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":     false,
		"message":     fmt.Sprintf("Server (%s) disabled because it is not paid! All automations and integrations are stopped.", n.server.Name),
		"event":       "server_force_disabled",
		"server_name": n.server.Name,
		"server_uuid": n.server.UUID,
		"url":         n.n07ServerURL(""),
	}
}

// ForceEnabled tells a team that its server is paid again and runs.
type ForceEnabled struct {
	n07ServerMessage
}

// NewForceEnabled builds the notification for a server that was enabled again.
func NewForceEnabled(server *models.Server, appURL string) ForceEnabled {
	return ForceEnabled{n07ServerMessage{server: server, appURL: appURL}}
}

func (n ForceEnabled) Event() string { return "server_force_enabled" }

func (n ForceEnabled) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n ForceEnabled) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Server (%s) enabled again!", n.server.Name),
		View:    "emails.server-force-enabled",
		Data:    map[string]any{"name": n.server.Name},
	}
}

func (n ForceEnabled) Discord() DiscordMessage {
	return NewDiscordMessage(
		":white_check_mark: Server enabled",
		fmt.Sprintf("Server '%s' enabled again!", n.server.Name),
		DiscordSuccessColor(),
	)
}

func (n ForceEnabled) Slack() SlackMessage {
	return SlackMessage{
		Title:       "Server enabled",
		Description: fmt.Sprintf("Server '%s' enabled again!", n.server.Name),
		Color:       SlackSuccessColor(),
	}
}

func (n ForceEnabled) Telegram() TelegramMessage {
	return TelegramMessage{Message: fmt.Sprintf("Coolify: Server (%s) enabled again!", n.server.Name)}
}

func (n ForceEnabled) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Server enabled",
		Level:   "success",
		Message: fmt.Sprintf("Server (%s) enabled again!", n.server.Name),
	}
}

func (n ForceEnabled) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":     true,
		"message":     fmt.Sprintf("Server (%s) enabled again!", n.server.Name),
		"event":       "server_force_enabled",
		"server_name": n.server.Name,
		"server_uuid": n.server.UUID,
		"url":         n.n07ServerURL(""),
	}
}

// HetznerDeletionFailed tells a team that a removed server may still exist in
// its Hetzner Cloud account.
type HetznerDeletionFailed struct {
	hetznerServerID int64
	teamID          int64
	errorMessage    string
	appURL          string
}

// NewHetznerDeletionFailed builds the notification for a failed Hetzner delete.
func NewHetznerDeletionFailed(hetznerServerID, teamID int64, errorMessage, appURL string) HetznerDeletionFailed {
	return HetznerDeletionFailed{
		hetznerServerID: hetznerServerID,
		teamID:          teamID,
		errorMessage:    errorMessage,
		appURL:          appURL,
	}
}

func (n HetznerDeletionFailed) Event() string { return "hetzner_deletion_failure" }

func (n HetznerDeletionFailed) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n HetznerDeletionFailed) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: [ACTION REQUIRED] Failed to delete Hetzner server #%d", n.hetznerServerID),
		View:    "emails.hetzner-deletion-failed",
		Data: map[string]any{
			"hetznerServerId": n.hetznerServerID,
			"errorMessage":    n.errorMessage,
		},
	}
}

func (n HetznerDeletionFailed) Discord() DiscordMessage {
	return NewDiscordMessage(
		":cross_mark: Coolify: [ACTION REQUIRED] Failed to delete Hetzner server",
		fmt.Sprintf("Failed to delete Hetzner server #%d from Hetzner Cloud.\n\n**Error:** %s\n\nThe server has been removed from Coolify, but may still exist in your Hetzner Cloud account. Please check your Hetzner Cloud console and manually delete the server if needed.", n.hetznerServerID, n.errorMessage),
		DiscordErrorColor(),
	)
}

func (n HetznerDeletionFailed) Slack() SlackMessage {
	return SlackMessage{
		Title:       "Coolify: [ACTION REQUIRED] Hetzner Server Deletion Failed",
		Description: fmt.Sprintf("Failed to delete Hetzner server #%d from Hetzner Cloud.\n\nError: %s\n\nThe server has been removed from Coolify, but may still exist in your Hetzner Cloud account. Please check your Hetzner Cloud console and manually delete the server if needed.", n.hetznerServerID, n.errorMessage),
		Color:       SlackErrorColor(),
	}
}

func (n HetznerDeletionFailed) Telegram() TelegramMessage {
	return TelegramMessage{
		Message: fmt.Sprintf("Coolify: [ACTION REQUIRED] Failed to delete Hetzner server #%d from Hetzner Cloud.\n\nError: %s\n\nThe server has been removed from Coolify, but may still exist in your Hetzner Cloud account. Please check your Hetzner Cloud console and manually delete the server if needed.", n.hetznerServerID, n.errorMessage),
	}
}

func (n HetznerDeletionFailed) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Hetzner Server Deletion Failed",
		Level:   "error",
		Message: fmt.Sprintf("[ACTION REQUIRED] Failed to delete Hetzner server #%d.\n\nError: %s\n\nThe server has been removed from Coolify, but may still exist in your Hetzner Cloud account. Please check and manually delete if needed.", n.hetznerServerID, n.errorMessage),
	}
}

func (n HetznerDeletionFailed) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":           false,
		"message":           fmt.Sprintf("[ACTION REQUIRED] Failed to delete Hetzner server #%d from Hetzner Cloud. The server has been removed from Coolify, but may still exist in your Hetzner Cloud account.", n.hetznerServerID),
		"event":             "hetzner_deletion_failed",
		"hetzner_server_id": n.hetznerServerID,
		"error":             n.errorMessage,
		"url":               n07AbsoluteURL(n.appURL, "/servers"),
	}
}

// HighDiskUsageRecoveryMargin is the percentage points below the threshold that
// disk usage must reach before a new spike alerts again.
const HighDiskUsageRecoveryMargin = 5

// HighDiskUsageHasRecovered reports whether disk usage fell far enough below
// the threshold that the next spike alerts again.
func HighDiskUsageHasRecovered(diskUsage, threshold float64) bool {
	return diskUsage <= threshold-HighDiskUsageRecoveryMargin
}

// HighDiskUsage tells a team that a server is almost out of disk space.
type HighDiskUsage struct {
	n07ServerMessage
	diskUsage int
	threshold int
}

// NewHighDiskUsage builds the notification for a disk usage spike.
func NewHighDiskUsage(server *models.Server, diskUsage, threshold int, appURL string) HighDiskUsage {
	return HighDiskUsage{n07ServerMessage{server: server, appURL: appURL}, diskUsage, threshold}
}

func (n HighDiskUsage) Event() string { return "server_disk_usage" }

func (n HighDiskUsage) ThrottleName() string {
	return "App\\Notifications\\Server\\HighDiskUsage"
}

func (n HighDiskUsage) ThrottleSubject() (Subject, bool) { return n07ServerSubject(n.server) }

func (n HighDiskUsage) ThrottleIntervalMinutes() int {
	hours := 24
	if settings := n.server.Settings; settings != nil {
		hours = max(1, int(settings.ServerDiskUsageNotificationIntervalHours))
	}

	return hours * 60
}

func (n HighDiskUsage) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n HighDiskUsage) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Server (%s) high disk usage detected!", n.server.Name),
		View:    "emails.high-disk-usage",
		Data: map[string]any{
			"name":       n.server.Name,
			"disk_usage": n.diskUsage,
			"threshold":  n.threshold,
		},
	}
}

func (n HighDiskUsage) Discord() DiscordMessage {
	message := NewDiscordMessage(
		":cross_mark: High disk usage detected",
		fmt.Sprintf("Server '%s' high disk usage detected!", n.server.Name),
		DiscordErrorColor(),
	)
	message.Critical = true

	return message.AddField("Disk usage", fmt.Sprintf("%d%%", n.diskUsage), true).
		AddField("Threshold", fmt.Sprintf("%d%%", n.threshold), true).
		AddField("What to do?", "[Link](https://coolify.io/docs/knowledge-base/server/automated-cleanup)", true).
		AddField("Change Settings", fmt.Sprintf("[Threshold](%s) | [Notification](%s)", n.n07ServerURL("#advanced"), n.n07AppURL("/notifications/discord")), false)
}

func (n HighDiskUsage) Slack() SlackMessage {
	description := fmt.Sprintf("Server '%s' high disk usage detected!\n", n.server.Name)
	description += fmt.Sprintf("Disk usage: %d%%\n", n.diskUsage)
	description += fmt.Sprintf("Threshold: %d%%\n\n", n.threshold)
	description += "Please cleanup your disk to prevent data-loss.\n"
	description += "Tips for cleanup: https://coolify.io/docs/knowledge-base/server/automated-cleanup\n"
	description += "Change settings:\n"
	description += "- Threshold: " + n.n07ServerURL("#advanced") + "\n"
	description += "- Notifications: " + n.n07AppURL("/notifications/slack")

	return SlackMessage{Title: "High disk usage detected", Description: description, Color: SlackErrorColor()}
}

func (n HighDiskUsage) Telegram() TelegramMessage {
	return TelegramMessage{
		Message: fmt.Sprintf("Coolify: Server '%s' high disk usage detected!\nDisk usage: %d%%. Threshold: %d%%.\nPlease cleanup your disk to prevent data-loss.\nHere are some tips: https://coolify.io/docs/knowledge-base/server/automated-cleanup.", n.server.Name, n.diskUsage, n.threshold),
	}
}

// PHP passes the two links as an associative array, which
// PushoverMessage::toPayload() cannot read as button text and url, so the
// payload carries the two empty links it renders instead.
func (n HighDiskUsage) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "High disk usage detected",
		Level:   "warning",
		Message: fmt.Sprintf("Server '%s' high disk usage detected!<br/><br/><b>Disk usage:</b> %d%%.<br/><b>Threshold:</b> %d%%.<br/>Please cleanup your disk to prevent data-loss.", n.server.Name, n.diskUsage, n.threshold),
		Buttons: []PushoverButton{{}, {}},
	}
}

func (n HighDiskUsage) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":     false,
		"message":     "High disk usage detected",
		"event":       "high_disk_usage",
		"server_name": n.server.Name,
		"server_uuid": n.server.UUID,
		"disk_usage":  n.diskUsage,
		"threshold":   n.threshold,
		"url":         n.n07ServerURL(""),
	}
}

// HostKeyChanged tells a team that a server presents a different SSH host key.
type HostKeyChanged struct {
	n07ServerMessage
}

// NewHostKeyChanged builds the notification for a changed host key.
func NewHostKeyChanged(server *models.Server, appURL string) HostKeyChanged {
	return HostKeyChanged{n07ServerMessage{server: server, appURL: appURL}}
}

func (n HostKeyChanged) Event() string { return "server_unreachable" }

func (n HostKeyChanged) Messages(recipient *Recipient) (notification.Messages, error) {
	return n07Messages(recipient, n.Event(), n), nil
}

func (n HostKeyChanged) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: The SSH host key of your server (%s) changed.", n.server.Name),
		View:    "emails.server-host-key-changed",
		Data: map[string]any{
			"name": n.server.Name,
			"text": n.n07Text(),
			"url":  n.n07URL(),
		},
	}
}

func (n HostKeyChanged) Discord() DiscordMessage {
	return NewDiscordMessage(
		":warning: SSH host key changed",
		n.n07Text(),
		DiscordErrorColor(),
	).AddField("Check the new key", "[Link]("+n.n07URL()+")", false)
}

func (n HostKeyChanged) Slack() SlackMessage {
	return SlackMessage{
		Title:       "SSH host key changed",
		Description: n.n07Text() + "\n\nCheck the new key: " + n.n07URL(),
		Color:       SlackErrorColor(),
	}
}

func (n HostKeyChanged) Telegram() TelegramMessage {
	return TelegramMessage{
		Message: "Coolify: " + n.n07Text(),
		Buttons: []TelegramButton{{Text: "Check the new key", URL: n.n07URL()}},
	}
}

func (n HostKeyChanged) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "SSH host key changed",
		Level:   "error",
		Message: n.n07Text(),
		Buttons: []PushoverButton{{Text: "Check the new key", URL: n.n07URL()}},
	}
}

func (n HostKeyChanged) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":     false,
		"message":     "SSH host key changed",
		"event":       "server_ssh_host_key_changed",
		"server_name": n.server.Name,
		"server_uuid": n.server.UUID,
		"url":         n.n07URL(),
	}
}

func (n HostKeyChanged) n07Text() string {
	return fmt.Sprintf("The SSH host key of your server '%s' does not match the key that Coolify trusts. ", n.server.Name) +
		"This occurs when the server was reinstalled, or when another machine answers at its address. " +
		"Compare the new key with the key on the server, then trust it or reset it."
}

func (n HostKeyChanged) n07URL() string {
	return n.n07ServerURL("/security#server-host-key-section")
}

// Reachable tells a team that a server is back online.
type Reachable struct {
	n07ServerMessage
	rateLimited bool
}

// NewReachable builds the notification for a revived server. rateLimited skips
// the send when the email rate limiter already sent one for this server.
func NewReachable(server *models.Server, appURL string, rateLimited bool) Reachable {
	return Reachable{n07ServerMessage{server: server, appURL: appURL}, rateLimited}
}

func (n Reachable) Event() string { return "server_reachable" }

func (n Reachable) Messages(recipient *Recipient) (notification.Messages, error) {
	if n.rateLimited {
		return notification.Messages{}, nil
	}

	return n07Messages(recipient, n.Event(), n), nil
}

func (n Reachable) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Server (%s) revived.", n.server.Name),
		View:    "emails.server-revived",
		Data:    map[string]any{"name": n.server.Name},
	}
}

func (n Reachable) Discord() DiscordMessage {
	return NewDiscordMessage(
		fmt.Sprintf(":white_check_mark: Server '%s' revived", n.server.Name),
		"All automations & integrations are turned on again!",
		DiscordSuccessColor(),
	)
}

func (n Reachable) Slack() SlackMessage {
	return SlackMessage{
		Title:       "Server revived",
		Description: fmt.Sprintf("Server '%s' revived.\nAll automations & integrations are turned on again!", n.server.Name),
		Color:       SlackSuccessColor(),
	}
}

func (n Reachable) Telegram() TelegramMessage {
	return TelegramMessage{
		Message: fmt.Sprintf("Coolify: Server '%s' revived. All automations & integrations are turned on again!", n.server.Name),
	}
}

func (n Reachable) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Server revived",
		Level:   "success",
		Message: fmt.Sprintf("Server '%s' revived. All automations & integrations are turned on again!", n.server.Name),
	}
}

func (n Reachable) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":     true,
		"message":     "Server revived",
		"event":       "server_reachable",
		"server_name": n.server.Name,
		"server_uuid": n.server.UUID,
		"url":         n.n07ServerURL(""),
	}
}

// Unreachable tells a team that Coolify lost connection to a server.
type Unreachable struct {
	n07ServerMessage
	rateLimited bool
}

// NewUnreachable builds the notification for an unreachable server. rateLimited
// skips the send when the email rate limiter already sent one for this server.
func NewUnreachable(server *models.Server, appURL string, rateLimited bool) Unreachable {
	return Unreachable{n07ServerMessage{server: server, appURL: appURL}, rateLimited}
}

func (n Unreachable) Event() string { return "server_unreachable" }

func (n Unreachable) Messages(recipient *Recipient) (notification.Messages, error) {
	if n.rateLimited {
		return notification.Messages{}, nil
	}

	return n07Messages(recipient, n.Event(), n), nil
}

func (n Unreachable) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Your server (%s) is unreachable.", n.server.Name),
		View:    "emails.server-lost-connection",
		Data:    map[string]any{"name": n.server.Name},
	}
}

func (n Unreachable) Discord() DiscordMessage {
	return NewDiscordMessage(
		":cross_mark: Server unreachable",
		fmt.Sprintf("Your server '%s' is unreachable.", n.server.Name),
		DiscordErrorColor(),
	).AddField("IMPORTANT", "We automatically try to revive your server and turn on all automations & integrations.", false)
}

func (n Unreachable) Slack() SlackMessage {
	description := fmt.Sprintf("Your server '%s' is unreachable.\n", n.server.Name)
	description += "All automations & integrations are turned off!\n\n"
	description += "*IMPORTANT:* We automatically try to revive your server and turn on all automations & integrations."

	return SlackMessage{Title: "Server unreachable", Description: description, Color: SlackErrorColor()}
}

func (n Unreachable) Telegram() TelegramMessage {
	return TelegramMessage{
		Message: fmt.Sprintf("Coolify: Your server '%s' is unreachable. All automations & integrations are turned off! Please check your server! IMPORTANT: We automatically try to revive your server and turn on all automations & integrations.", n.server.Name),
	}
}

func (n Unreachable) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Server unreachable",
		Level:   "error",
		Message: fmt.Sprintf("Your server '%s' is unreachable.<br/>All automations & integrations are turned off!<br/><br/><b>IMPORTANT:</b> We automatically try to revive your server and turn on all automations & integrations.", n.server.Name),
	}
}

func (n Unreachable) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":     false,
		"message":     "Server unreachable",
		"event":       "server_unreachable",
		"server_name": n.server.Name,
		"server_uuid": n.server.UUID,
		"url":         n.n07ServerURL(""),
	}
}
