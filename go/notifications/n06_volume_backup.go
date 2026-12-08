package notifications

import (
	"fmt"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

const (
	// n06VolumeBackupSubject is the model class PHP stores in
	// notification_throttles for a storage backup.
	n06VolumeBackupSubject = `App\Models\ScheduledVolumeBackup`

	n06VolumeBackupFailedName  = `App\Notifications\VolumeBackup\BackupFailed`
	n06VolumeBackupSuccessName = `App\Notifications\VolumeBackup\BackupSuccess`

	n06VolumeBackupFailedEvent  = "backup_failure"
	n06VolumeBackupSuccessEvent = "backup_success"

	n06VolumeBackupResultMailView      = "emails.volume-backup-result"
	n06VolumeBackupMissingMailView     = "emails.volume-backup-missing"
	n06VolumeBackupRecoveryMailView    = "emails.volume-backup-recovery-failed"
	n06VolumeBackupResourceButtonLabel = "Open resource in Coolify"
)

// VolumeBackupInfo is what a storage backup notification shows about a backup
// schedule and the directory or volume it copies.
type VolumeBackupInfo struct {
	// ID is the schedule's id, the subject of the failure throttle.
	ID int64
	// UUID identifies the schedule in the UI.
	UUID string
	// Frequency is the cron expression the schedule runs on.
	Frequency string
	// MissingBackupNotificationDays is how long a schedule may stay silent
	// before the missing-backup notification counts it as missing.
	MissingBackupNotificationDays int
	// ResourceName is the application or service the storage belongs to,
	// empty when it has none.
	ResourceName string
	// TargetType is "Volume" or "Directory".
	TargetType string
	// TargetName is the volume name or the directory path.
	TargetName string
	// URL is the resource's page in the UI, empty when it has none.
	URL string
}

// n06ResourceName is the name PHP shows for a storage whose resource is gone.
func (b VolumeBackupInfo) n06ResourceName() string {
	if b.ResourceName == "" {
		return "Unknown resource"
	}

	return b.ResourceName
}

// n06Target names the storage the backup copies.
func (b VolumeBackupInfo) n06Target() string {
	return b.TargetType + " " + b.TargetName
}

// VolumeBackupFailed tells a team that a storage backup run failed. It goes
// out on the failure channels, and at most once a day while the backup keeps
// failing.
type VolumeBackupFailed struct {
	Backup VolumeBackupInfo
	Output string
}

func (n VolumeBackupFailed) Event() string { return n06VolumeBackupFailedEvent }

func (n VolumeBackupFailed) ThrottleSubject() (Subject, bool) {
	return Subject{Type: n06VolumeBackupSubject, ID: n.Backup.ID}, true
}

func (n VolumeBackupFailed) ThrottleIntervalMinutes() int {
	return models.FailureReminderIntervalMinutes
}

func (n VolumeBackupFailed) ThrottleName() string { return n06VolumeBackupFailedName }

// n06Summary is the sentence every channel of the failure repeats.
func (n VolumeBackupFailed) n06Summary() string {
	return fmt.Sprintf(
		"Storage backup of %s (%s) has FAILED.",
		n.Backup.n06Target(),
		n.Backup.n06ResourceName(),
	)
}

func (n VolumeBackupFailed) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: [ACTION REQUIRED] Storage backup FAILED for %s", n.Backup.n06ResourceName()),
		View:    n06VolumeBackupResultMailView,
		Data: map[string]any{
			"summary":   n.n06Summary(),
			"frequency": n.Backup.Frequency,
			"output":    n.Output,
			"url":       n06Optional(n.Backup.URL),
			"reminder":  models.FailureReminderText,
		},
	}
}

func (n VolumeBackupFailed) Discord() DiscordMessage {
	message := NewDiscordMessage(":cross_mark: Storage backup failed", n.n06Summary(), DiscordErrorColor())
	message.Critical = true
	message = message.
		AddField("Frequency", n.Backup.Frequency, true).
		AddField("Output", n.Output, false)
	if n.Backup.URL != "" {
		message = message.AddField("Resource", "[Link]("+n.Backup.URL+")", false)
	}

	return message
}

func (n VolumeBackupFailed) Slack() SlackMessage {
	description := fmt.Sprintf(
		"%s\n\n*Frequency:* %s\n\n*Error Output:* %s",
		n.n06Summary(),
		n.Backup.Frequency,
		n.Output,
	)
	if n.Backup.URL != "" {
		description += "\n\n<" + n.Backup.URL + "|" + n06VolumeBackupResourceButtonLabel + ">"
	}

	return SlackMessage{Title: "Storage backup failed", Description: description, Color: SlackErrorColor()}
}

func (n VolumeBackupFailed) Telegram() TelegramPayload {
	payload := TelegramPayload{Message: fmt.Sprintf(
		"Coolify: %s\n\nFrequency: %s\n\nReason:\n%s",
		n.n06Summary(),
		n.Backup.Frequency,
		n.Output,
	)}
	if n.Backup.URL != "" {
		payload.Buttons = []TelegramButton{{Text: n06VolumeBackupResourceButtonLabel, URL: n.Backup.URL}}
	}

	return payload
}

func (n VolumeBackupFailed) Pushover() PushoverMessage {
	var buttons []PushoverButton
	if n.Backup.URL != "" {
		buttons = []PushoverButton{{Text: n06VolumeBackupResourceButtonLabel, URL: n.Backup.URL}}
	}

	return PushoverMessage{
		Title: "Storage backup failed",
		Level: "error",
		Message: fmt.Sprintf(
			"%s<br/><br/><b>Frequency:</b> %s.<br/><b>Reason:</b> %s",
			n.n06Summary(),
			n.Backup.Frequency,
			n.Output,
		),
		Buttons: buttons,
	}
}

func (n VolumeBackupFailed) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":       false,
		"message":       "Storage backup failed",
		"event":         "volume_backup_failed",
		"resource_name": n.Backup.n06ResourceName(),
		"storage":       n.Backup.n06Target(),
		"frequency":     n.Backup.Frequency,
		"error_output":  n.Output,
		"url":           n06Optional(n.Backup.URL),
	}
}

func (n VolumeBackupFailed) Messages(*Recipient) (notification.Messages, error) {
	return notification.Messages{
		Mail: n.Mail(),
		Channels: []any{
			n.Discord(),
			n.Telegram(),
			n.Slack(),
			n.Pushover(),
			n.Webhook(),
		},
	}, nil
}

// VolumeBackupMissing tells a team that an enabled storage backup schedule
// produced no run in its missing-backup window.
type VolumeBackupMissing struct {
	Backup          VolumeBackupInfo
	LastExecutionAt *time.Time
}

func (n VolumeBackupMissing) Event() string { return n06VolumeBackupFailedEvent }

// n06Summary is the sentence every channel of the missing notification
// repeats.
func (n VolumeBackupMissing) n06Summary() string {
	return fmt.Sprintf(
		"The enabled storage backup schedule for %s (%s) has produced no executions in the last %d day(s).",
		n.Backup.n06Target(),
		n.Backup.n06ResourceName(),
		n.Backup.MissingBackupNotificationDays,
	)
}

func (n VolumeBackupMissing) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: [ACTION REQUIRED] No recent storage backup for %s", n.Backup.n06ResourceName()),
		View:    n06VolumeBackupMissingMailView,
		Data: map[string]any{
			"summary":           n.n06Summary(),
			"last_execution_at": n06DateTime(n.LastExecutionAt),
			"url":               n06Optional(n.Backup.URL),
		},
	}
}

func (n VolumeBackupMissing) Discord() DiscordMessage {
	message := NewDiscordMessage(":warning: Scheduled storage backup missing", n.n06Summary(), DiscordErrorColor())
	message.Critical = true
	if n.Backup.URL != "" {
		message = message.AddField("Resource", "[Link]("+n.Backup.URL+")", false)
	}

	return message
}

func (n VolumeBackupMissing) Slack() SlackMessage {
	description := n.n06Summary()
	if n.Backup.URL != "" {
		description += "\n\n<" + n.Backup.URL + "|" + n06VolumeBackupResourceButtonLabel + ">"
	}

	return SlackMessage{Title: "Scheduled storage backup missing", Description: description, Color: SlackErrorColor()}
}

func (n VolumeBackupMissing) Telegram() TelegramPayload {
	payload := TelegramPayload{Message: "Coolify: " + n.n06Summary()}
	if n.Backup.URL != "" {
		payload.Buttons = []TelegramButton{{Text: n06VolumeBackupResourceButtonLabel, URL: n.Backup.URL}}
	}

	return payload
}

func (n VolumeBackupMissing) Pushover() PushoverMessage {
	var buttons []PushoverButton
	if n.Backup.URL != "" {
		buttons = []PushoverButton{{Text: n06VolumeBackupResourceButtonLabel, URL: n.Backup.URL}}
	}

	return PushoverMessage{
		Title:   "Scheduled storage backup missing",
		Level:   "error",
		Message: n.n06Summary(),
		Buttons: buttons,
	}
}

func (n VolumeBackupMissing) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":           false,
		"message":           "Scheduled storage backup missing",
		"event":             "volume_backup_missing",
		"resource_name":     n.Backup.n06ResourceName(),
		"storage":           n.Backup.n06Target(),
		"backup_uuid":       n.Backup.UUID,
		"days":              n.Backup.MissingBackupNotificationDays,
		"last_execution_at": n06DateTime(n.LastExecutionAt),
		"url":               n06Optional(n.Backup.URL),
	}
}

func (n VolumeBackupMissing) Messages(*Recipient) (notification.Messages, error) {
	return notification.Messages{
		Mail: n.Mail(),
		Channels: []any{
			n.Discord(),
			n.Telegram(),
			n.Slack(),
			n.Pushover(),
			n.Webhook(),
		},
	}, nil
}

// VolumeBackupSucceeded tells a team that a storage backup finished. A warning
// makes it a failure-channel message, throttled daily like a failure; a failed
// upload is a warning too, because the local archive is still a usable backup.
type VolumeBackupSucceeded struct {
	Backup VolumeBackupInfo
	// Warning is what went wrong while the backup itself succeeded.
	Warning string
	// UploadFailed reports that the archive did not reach the backup storage.
	UploadFailed bool
}

func (n VolumeBackupSucceeded) Event() string {
	if n.n06Throttled() {
		return n06VolumeBackupFailedEvent
	}

	return n06VolumeBackupSuccessEvent
}

// ThrottleSubject throttles only the messages that went out as failures.
func (n VolumeBackupSucceeded) ThrottleSubject() (Subject, bool) {
	if !n.n06Throttled() {
		return Subject{}, false
	}

	return Subject{Type: n06VolumeBackupSubject, ID: n.Backup.ID}, true
}

func (n VolumeBackupSucceeded) ThrottleIntervalMinutes() int {
	return models.FailureReminderIntervalMinutes
}

func (n VolumeBackupSucceeded) ThrottleName() string { return n06VolumeBackupSuccessName }

func (n VolumeBackupSucceeded) n06Throttled() bool {
	return n.Warning != ""
}

// n06Level is the severity the notification goes out with.
func (n VolumeBackupSucceeded) n06Level() string {
	switch {
	case n.UploadFailed:
		return "error"
	case n.Warning != "":
		return "warning"
	default:
		return "success"
	}
}

func (n VolumeBackupSucceeded) n06Title() string {
	switch n.n06Level() {
	case "error":
		return "Storage backup upload failed"
	case "warning":
		return "Storage backup succeeded with a warning"
	default:
		return "Storage backup successful"
	}
}

// n06Summary is the sentence every channel repeats.
func (n VolumeBackupSucceeded) n06Summary() string {
	if n.UploadFailed {
		return fmt.Sprintf(
			"Storage backup of %s (%s) was created on the server, but the upload to the backup storage failed. The local archive is kept. %s",
			n.Backup.n06Target(),
			n.Backup.n06ResourceName(),
			n.Warning,
		)
	}

	summary := fmt.Sprintf(
		"Storage backup of %s (%s) was successful.",
		n.Backup.n06Target(),
		n.Backup.n06ResourceName(),
	)
	if n.Warning != "" {
		return summary + " Warning: " + n.Warning
	}

	return summary
}

func (n VolumeBackupSucceeded) Mail() mail.Message {
	var subject string
	switch n.n06Level() {
	case "error":
		subject = fmt.Sprintf("Coolify: Storage backup upload failed for %s", n.Backup.n06ResourceName())
	case "warning":
		subject = fmt.Sprintf("Coolify: Storage backup succeeded with a warning for %s", n.Backup.n06ResourceName())
	default:
		subject = fmt.Sprintf("Coolify: Storage backup successfully done for %s", n.Backup.n06ResourceName())
	}

	return mail.Message{
		Subject: subject,
		View:    n06VolumeBackupResultMailView,
		Data: map[string]any{
			"summary":   n.n06Summary(),
			"frequency": n.Backup.Frequency,
			"url":       n06Optional(n.Backup.URL),
		},
	}
}

func (n VolumeBackupSucceeded) Discord() DiscordMessage {
	var title string
	var color int
	switch n.n06Level() {
	case "error":
		title = ":cross_mark: "
		color = DiscordErrorColor()
	case "warning":
		title = ":warning: "
		color = DiscordWarningColor()
	default:
		title = ":white_check_mark: "
		color = DiscordSuccessColor()
	}

	message := NewDiscordMessage(title+n.n06Title(), n.n06Summary(), color).
		AddField("Frequency", n.Backup.Frequency, true)
	if n.Backup.URL != "" {
		message = message.AddField("Resource", "[Link]("+n.Backup.URL+")", false)
	}

	return message
}

func (n VolumeBackupSucceeded) Slack() SlackMessage {
	description := n.n06Summary() + "\n\n*Frequency:* " + n.Backup.Frequency
	if n.Backup.URL != "" {
		description += "\n\n<" + n.Backup.URL + "|" + n06VolumeBackupResourceButtonLabel + ">"
	}

	color := SlackSuccessColor()
	switch n.n06Level() {
	case "error":
		color = SlackErrorColor()
	case "warning":
		color = SlackWarningColor()
	}

	return SlackMessage{Title: n.n06Title(), Description: description, Color: color}
}

func (n VolumeBackupSucceeded) Telegram() TelegramPayload {
	payload := TelegramPayload{Message: fmt.Sprintf(
		"Coolify: %s\n\nFrequency: %s",
		n.n06Summary(),
		n.Backup.Frequency,
	)}
	if n.Backup.URL != "" {
		payload.Buttons = []TelegramButton{{Text: n06VolumeBackupResourceButtonLabel, URL: n.Backup.URL}}
	}

	return payload
}

func (n VolumeBackupSucceeded) Pushover() PushoverMessage {
	var buttons []PushoverButton
	if n.Backup.URL != "" {
		buttons = []PushoverButton{{Text: n06VolumeBackupResourceButtonLabel, URL: n.Backup.URL}}
	}

	return PushoverMessage{
		Title:   n.n06Title(),
		Level:   n.n06Level(),
		Message: fmt.Sprintf("%s<br/><br/><b>Frequency:</b> %s.", n.n06Summary(), n.Backup.Frequency),
		Buttons: buttons,
	}
}

func (n VolumeBackupSucceeded) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":       true,
		"message":       n.n06Title(),
		"event":         "volume_backup_success",
		"resource_name": n.Backup.n06ResourceName(),
		"storage":       n.Backup.n06Target(),
		"frequency":     n.Backup.Frequency,
		"warning":       n06Optional(n.Warning),
		"upload_failed": n.UploadFailed,
		"url":           n06Optional(n.Backup.URL),
	}
}

func (n VolumeBackupSucceeded) Messages(*Recipient) (notification.Messages, error) {
	return notification.Messages{
		Mail: n.Mail(),
		Channels: []any{
			n.Discord(),
			n.Telegram(),
			n.Slack(),
			n.Pushover(),
			n.Webhook(),
		},
	}, nil
}

// VolumeBackupRecoveryFailed tells a team that the recovery after a storage
// backup failed, so the storage may be left without its containers.
type VolumeBackupRecoveryFailed struct {
	// ExecutionUUID identifies the failed recovery run.
	ExecutionUUID string
	// Reason is the category the recovery job recorded, such as s3_auth.
	Reason       string
	ResourceName string
	TargetType   string
	TargetName   string
	URL          string
	// ContainersStopped reports that the containers stopped for the backup
	// are still stopped.
	ContainersStopped bool
}

func (n VolumeBackupRecoveryFailed) Event() string { return n06VolumeBackupFailedEvent }

// n06Summary is the sentence every channel of the recovery failure repeats.
func (n VolumeBackupRecoveryFailed) n06Summary() string {
	summary := fmt.Sprintf(
		"Recovery after the storage backup of %s %s (%s) failed: %s.",
		n.TargetType,
		n.TargetName,
		n.n06ResourceName(),
		VolumeBackupRecoveryFailureReason(n.Reason),
	)
	if n.ContainersStopped {
		return summary + " The containers stopped for the backup are still stopped, and new backups of this storage are skipped until you retry the recovery."
	}

	return summary + " The partial S3 upload was not removed. Retry the recovery after fixing the S3 storage."
}

func (n VolumeBackupRecoveryFailed) n06ResourceName() string {
	if n.ResourceName == "" {
		return "Unknown resource"
	}

	return n.ResourceName
}

func (n VolumeBackupRecoveryFailed) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: [ACTION REQUIRED] Storage backup recovery FAILED for %s", n.n06ResourceName()),
		View:    n06VolumeBackupRecoveryMailView,
		Data: map[string]any{
			"summary": n.n06Summary(),
			"url":     n06Optional(n.URL),
		},
	}
}

func (n VolumeBackupRecoveryFailed) Discord() DiscordMessage {
	message := NewDiscordMessage(":cross_mark: Storage backup recovery failed", n.n06Summary(), DiscordErrorColor())
	message.Critical = n.ContainersStopped
	if n.URL != "" {
		message = message.AddField("Resource", "[Link]("+n.URL+")", false)
	}

	return message
}

func (n VolumeBackupRecoveryFailed) Slack() SlackMessage {
	description := n.n06Summary()
	if n.URL != "" {
		description += "\n\n<" + n.URL + "|" + n06VolumeBackupResourceButtonLabel + ">"
	}

	return SlackMessage{
		Title:       "Coolify: [ACTION REQUIRED] Storage backup recovery failed",
		Description: description,
		Color:       SlackErrorColor(),
	}
}

func (n VolumeBackupRecoveryFailed) Telegram() TelegramPayload {
	payload := TelegramPayload{Message: "Coolify: [ACTION REQUIRED] " + n.n06Summary()}
	if n.URL != "" {
		payload.Buttons = []TelegramButton{{Text: n06VolumeBackupResourceButtonLabel, URL: n.URL}}
	}

	return payload
}

func (n VolumeBackupRecoveryFailed) Pushover() PushoverMessage {
	var buttons []PushoverButton
	if n.URL != "" {
		buttons = []PushoverButton{{Text: n06VolumeBackupResourceButtonLabel, URL: n.URL}}
	}

	return PushoverMessage{
		Title:   "Storage backup recovery failed",
		Level:   "error",
		Message: "[ACTION REQUIRED] " + n.n06Summary(),
		Buttons: buttons,
	}
}

func (n VolumeBackupRecoveryFailed) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":            false,
		"message":            "Storage backup recovery failed",
		"event":              "volume_backup_recovery_failed",
		"resource_name":      n.n06ResourceName(),
		"storage":            n.TargetType + " " + n.TargetName,
		"execution_uuid":     n.ExecutionUUID,
		"reason":             n.Reason,
		"containers_stopped": n.ContainersStopped,
		"url":                n06Optional(n.URL),
	}
}

func (n VolumeBackupRecoveryFailed) Messages(*Recipient) (notification.Messages, error) {
	return notification.Messages{
		Mail: n.Mail(),
		Channels: []any{
			n.Discord(),
			n.Telegram(),
			n.Slack(),
			n.Pushover(),
			n.Webhook(),
		},
	}, nil
}
