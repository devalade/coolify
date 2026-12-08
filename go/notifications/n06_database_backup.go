package notifications

import (
	"fmt"
	"time"

	"go.laravel.com/mail"
	"go.laravel.com/notification"

	"app/models"
)

// DatabaseBackupInfo is what a database backup notification shows about a
// backup schedule and the database it backs up.
type DatabaseBackupInfo struct {
	// ID is the schedule's id, the subject of the failure throttle.
	ID int64
	// UUID identifies the schedule in the UI.
	UUID string
	// Frequency is the cron expression the schedule runs on.
	Frequency string
	// MissingBackupNotificationDays is how long a schedule may stay silent
	// before the missing-backup notification counts it as missing.
	MissingBackupNotificationDays int
	// Description is the schedule's own name, used only when it has no
	// database to name.
	Description string
	// StorageUUID is the S3 storage the archive uploads to, empty when the
	// backup keeps local archives only.
	StorageUUID string
	// Database is the database being backed up.
	Database DatabaseInfo
	// BaseURL is the Coolify base URL, the link used when the database has no
	// page of its own.
	BaseURL string
}

// DatabaseInfo is the database a backup belongs to.
type DatabaseInfo struct {
	Name string
	UUID string
	// Link is the database's page in the UI, empty when it has none. PHP
	// falls back to the instance URL there.
	Link string
}

// n06DatabaseName is the name PHP shows for a backup that has no database.
func (b DatabaseBackupInfo) n06DatabaseName() string {
	switch {
	case b.Database.Name != "":
		return b.Database.Name
	case b.Description != "":
		return b.Description
	default:
		return b.UUID
	}
}

// n06URL is the database page, or the instance URL when the database has none.
func (b DatabaseBackupInfo) n06URL() string {
	if b.Database.Link != "" {
		return b.Database.Link
	}

	return b.BaseURL
}

const (
	// n06DatabaseBackupSubject is the model class PHP stores in
	// notification_throttles for a database backup.
	n06DatabaseBackupSubject = `App\Models\ScheduledDatabaseBackup`

	n06DatabaseBackupFailedName              = `App\Notifications\Database\BackupFailed`
	n06DatabaseBackupS3WarningName           = `App\Notifications\Database\BackupSuccessWithS3Warning`
	n06DatabaseBackupFailedEvent             = "backup_failure"
	n06DatabaseBackupSuccessEvent            = "backup_success"
	n06DatabaseBackupFailedMailView          = "emails.backup-failed"
	n06DatabaseBackupSuccessMailView         = "emails.backup-success"
	n06DatabaseBackupMissingMailView         = "emails.backup-missing"
	n06DatabaseBackupS3WarningMailView       = "emails.backup-success-with-s3-warning"
	n06DatabaseBackupS3WarningMailSubjectFmt = "Coolify: Backup succeeded locally but the storage upload failed for %s"
)

// DatabaseBackupFailed tells a team that a database backup run failed. It
// goes out on the failure channels, and at most once a day while the backup
// keeps failing.
type DatabaseBackupFailed struct {
	Backup DatabaseBackupInfo
	// DatabaseType is the engine, such as postgresql.
	DatabaseType string
	// Output is what the backup command wrote before it failed.
	Output  string
	Trigger BackupTrigger
}

func (n DatabaseBackupFailed) Event() string { return n06DatabaseBackupFailedEvent }

func (n DatabaseBackupFailed) ThrottleSubject() (Subject, bool) {
	return Subject{Type: n06DatabaseBackupSubject, ID: n.Backup.ID}, true
}

func (n DatabaseBackupFailed) ThrottleIntervalMinutes() int {
	return models.FailureReminderIntervalMinutes
}

func (n DatabaseBackupFailed) ThrottleName() string { return n06DatabaseBackupFailedName }

func (n DatabaseBackupFailed) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: [ACTION REQUIRED] Database Backup FAILED for %s", n.Backup.Database.Name),
		View:    n06DatabaseBackupFailedMailView,
		Data: map[string]any{
			"name":          n.Backup.Database.Name,
			"database_name": n.DatabaseType,
			"frequency":     n.Backup.Frequency,
			"trigger":       n.Trigger.Label(),
			"output":        n.Output,
			"reminder":      models.FailureReminderText,
		},
	}
}

func (n DatabaseBackupFailed) Discord() DiscordMessage {
	message := NewDiscordMessage(
		":cross_mark: Database backup failed",
		fmt.Sprintf("Database backup for %s (db:%s) has FAILED.", n.Backup.Database.Name, n.DatabaseType),
		DiscordErrorColor(),
	)
	message.Critical = true

	return message.
		AddField("Frequency", n.Backup.Frequency, true).
		AddField("Trigger", n.Trigger.Label(), true).
		AddField("Output", n.Output, false)
}

func (n DatabaseBackupFailed) Slack() SlackMessage {
	return SlackMessage{
		Title: "Database backup failed",
		Description: fmt.Sprintf(
			"Database backup for %s (db:%s) has FAILED.\n\n*Frequency:* %s\n\n*Trigger:* %s\n\n*Error Output:* %s",
			n.Backup.Database.Name,
			n.DatabaseType,
			n.Backup.Frequency,
			n.Trigger.Label(),
			n.Output,
		),
		Color: SlackErrorColor(),
	}
}

func (n DatabaseBackupFailed) Telegram() TelegramPayload {
	return TelegramPayload{Message: fmt.Sprintf(
		"Coolify: Database backup for %s (db:%s) with frequency of %s was FAILED.\nTrigger: %s\n\nReason:\n%s",
		n.Backup.Database.Name,
		n.DatabaseType,
		n.Backup.Frequency,
		n.Trigger.Label(),
		n.Output,
	)}
}

func (n DatabaseBackupFailed) Pushover() PushoverMessage {
	return PushoverMessage{
		Title: "Database backup failed",
		Level: "error",
		Message: fmt.Sprintf(
			"Database backup for %s (db:%s) was FAILED<br/><br/><b>Frequency:</b> %s.<br/><b>Trigger:</b> %s<br/><b>Reason:</b> %s",
			n.Backup.Database.Name,
			n.DatabaseType,
			n.Backup.Frequency,
			n.Trigger.Label(),
			n.Output,
		),
	}
}

func (n DatabaseBackupFailed) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":       false,
		"message":       "Database backup failed",
		"event":         "backup_failed",
		"database_name": n.Backup.Database.Name,
		"database_uuid": n.Backup.Database.UUID,
		"database_type": n.DatabaseType,
		"frequency":     n.Backup.Frequency,
		"trigger":       string(n.Trigger.n06Value()),
		"error_output":  n.Output,
		"url":           n.Backup.n06URL(),
	}
}

func (n DatabaseBackupFailed) Messages(*Recipient) (notification.Messages, error) {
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

// n06Value is the trigger's stored value, with the zero value stored as the
// scheduled trigger so a webhook reports it explicitly.
func (t BackupTrigger) n06Value() BackupTrigger {
	if t == "" {
		return BackupTriggerScheduled
	}

	return t
}

// DatabaseBackupMissing tells a team that an enabled backup schedule produced
// no run in its missing-backup window.
type DatabaseBackupMissing struct {
	Backup          DatabaseBackupInfo
	LastExecutionAt *time.Time
}

func (n DatabaseBackupMissing) Event() string { return n06DatabaseBackupFailedEvent }

func (n DatabaseBackupMissing) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: [ACTION REQUIRED] No recent backup for %s", n.Backup.n06DatabaseName()),
		View:    n06DatabaseBackupMissingMailView,
		Data: map[string]any{
			"database_name":     n.Backup.n06DatabaseName(),
			"days":              n.Backup.MissingBackupNotificationDays,
			"last_execution_at": n06DateTime(n.LastExecutionAt),
		},
	}
}

// n06Description is the sentence every channel of the missing notification
// repeats.
func (n DatabaseBackupMissing) n06Description() string {
	return fmt.Sprintf(
		"The enabled backup schedule for %s has produced no executions in the last %d day(s).",
		n.Backup.n06DatabaseName(),
		n.Backup.MissingBackupNotificationDays,
	)
}

func (n DatabaseBackupMissing) Discord() DiscordMessage {
	message := NewDiscordMessage(
		":warning: Scheduled database backup missing",
		n.n06Description(),
		DiscordErrorColor(),
	)
	message.Critical = true

	return message
}

func (n DatabaseBackupMissing) Slack() SlackMessage {
	return SlackMessage{
		Title:       "Scheduled database backup missing",
		Description: n.n06Description(),
		Color:       SlackErrorColor(),
	}
}

func (n DatabaseBackupMissing) Telegram() TelegramPayload {
	return TelegramPayload{Message: "Coolify: " + n.n06Description()}
}

func (n DatabaseBackupMissing) Pushover() PushoverMessage {
	return PushoverMessage{
		Title:   "Scheduled database backup missing",
		Level:   "error",
		Message: n.n06Description(),
	}
}

func (n DatabaseBackupMissing) Webhook() WebhookPayload {
	return WebhookPayload{
		"database_name":     n.Backup.n06DatabaseName(),
		"days":              n.Backup.MissingBackupNotificationDays,
		"last_execution_at": n06DateTime(n.LastExecutionAt),
		"success":           false,
		"message":           "Scheduled database backup missing",
		"event":             "backup_missing",
		"backup_uuid":       n.Backup.UUID,
	}
}

func (n DatabaseBackupMissing) Messages(*Recipient) (notification.Messages, error) {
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

// DatabaseBackupSucceeded tells a team that a database backup succeeded and
// uploaded to its storage.
type DatabaseBackupSucceeded struct {
	Backup       DatabaseBackupInfo
	DatabaseType string
	Trigger      BackupTrigger
}

func (n DatabaseBackupSucceeded) Event() string { return n06DatabaseBackupSuccessEvent }

func (n DatabaseBackupSucceeded) Mail() mail.Message {
	return mail.Message{
		Subject: fmt.Sprintf("Coolify: Backup successfully done for %s", n.Backup.Database.Name),
		View:    n06DatabaseBackupSuccessMailView,
		Data: map[string]any{
			"name":          n.Backup.Database.Name,
			"database_name": n.DatabaseType,
			"frequency":     n.Backup.Frequency,
			"trigger":       n.Trigger.Label(),
		},
	}
}

func (n DatabaseBackupSucceeded) Discord() DiscordMessage {
	message := NewDiscordMessage(
		":white_check_mark: Database backup successful",
		fmt.Sprintf("Database backup for %s (db:%s) was successful.", n.Backup.Database.Name, n.DatabaseType),
		DiscordSuccessColor(),
	)

	return message.
		AddField("Frequency", n.Backup.Frequency, true).
		AddField("Trigger", n.Trigger.Label(), true)
}

func (n DatabaseBackupSucceeded) Slack() SlackMessage {
	return SlackMessage{
		Title: "Database backup successful",
		Description: fmt.Sprintf(
			"Database backup for %s (db:%s) was successful.\n\n*Frequency:* %s\n\n*Trigger:* %s",
			n.Backup.Database.Name,
			n.DatabaseType,
			n.Backup.Frequency,
			n.Trigger.Label(),
		),
		Color: SlackSuccessColor(),
	}
}

func (n DatabaseBackupSucceeded) Telegram() TelegramPayload {
	return TelegramPayload{Message: fmt.Sprintf(
		"Coolify: Database backup for %s (db:%s) with frequency of %s was successful.\nTrigger: %s",
		n.Backup.Database.Name,
		n.DatabaseType,
		n.Backup.Frequency,
		n.Trigger.Label(),
	)}
}

func (n DatabaseBackupSucceeded) Pushover() PushoverMessage {
	return PushoverMessage{
		Title: "Database backup successful",
		Level: "success",
		Message: fmt.Sprintf(
			"Database backup for %s (db:%s) was successful.<br/><br/><b>Frequency:</b> %s.<br/><b>Trigger:</b> %s",
			n.Backup.Database.Name,
			n.DatabaseType,
			n.Backup.Frequency,
			n.Trigger.Label(),
		),
	}
}

func (n DatabaseBackupSucceeded) Webhook() WebhookPayload {
	return WebhookPayload{
		"success":       true,
		"message":       "Database backup successful",
		"event":         "backup_success",
		"database_name": n.Backup.Database.Name,
		"database_uuid": n.Backup.Database.UUID,
		"database_type": n.DatabaseType,
		"frequency":     n.Backup.Frequency,
		"trigger":       string(n.Trigger.n06Value()),
		"url":           n.Backup.n06URL(),
	}
}

func (n DatabaseBackupSucceeded) Messages(*Recipient) (notification.Messages, error) {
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

// DatabaseBackupS3Warning tells a team that a backup was created locally but
// did not reach its storage. It goes out on the failure channels, and at most
// once a day while the upload keeps failing.
type DatabaseBackupS3Warning struct {
	Backup       DatabaseBackupInfo
	DatabaseType string
	S3Error      string
	Trigger      BackupTrigger
}

func (n DatabaseBackupS3Warning) Event() string { return n06DatabaseBackupFailedEvent }

func (n DatabaseBackupS3Warning) ThrottleSubject() (Subject, bool) {
	return Subject{Type: n06DatabaseBackupSubject, ID: n.Backup.ID}, true
}

func (n DatabaseBackupS3Warning) ThrottleIntervalMinutes() int {
	return models.FailureReminderIntervalMinutes
}

func (n DatabaseBackupS3Warning) ThrottleName() string { return n06DatabaseBackupS3WarningName }

// n06StorageURL is the storage page the message links to, empty when the
// backup has no storage.
func (n DatabaseBackupS3Warning) n06StorageURL() string {
	if n.Backup.StorageUUID == "" {
		return ""
	}

	return n.Backup.BaseURL + "/storages/" + n.Backup.StorageUUID
}

func (n DatabaseBackupS3Warning) Mail() mail.Message {
	data := map[string]any{
		"name":          n.Backup.Database.Name,
		"database_name": n.DatabaseType,
		"frequency":     n.Backup.Frequency,
		"trigger":       n.Trigger.Label(),
		"s3_error":      n.S3Error,
	}
	if url := n.n06StorageURL(); url != "" {
		data["s3_storage_url"] = url
	} else {
		data["s3_storage_url"] = nil
	}

	return mail.Message{
		Subject: fmt.Sprintf(n06DatabaseBackupS3WarningMailSubjectFmt, n.Backup.Database.Name),
		View:    n06DatabaseBackupS3WarningMailView,
		Data:    data,
	}
}

func (n DatabaseBackupS3Warning) Discord() DiscordMessage {
	message := NewDiscordMessage(
		":warning: Database backup succeeded locally, storage upload failed",
		fmt.Sprintf(
			"Database backup for %s (db:%s) was created successfully on local storage, but failed to upload to the backup storage.",
			n.Backup.Database.Name,
			n.DatabaseType,
		),
		DiscordWarningColor(),
	)
	message = message.
		AddField("Frequency", n.Backup.Frequency, true).
		AddField("Trigger", n.Trigger.Label(), true).
		AddField("Storage Error", n.S3Error, false)
	if url := n.n06StorageURL(); url != "" {
		message = message.AddField("Storage", "[Check Configuration]("+url+")", false)
	}

	return message
}

func (n DatabaseBackupS3Warning) Slack() SlackMessage {
	description := fmt.Sprintf(
		"Database backup for %s (db:%s) was created successfully on local storage, but failed to upload to the backup storage.\n\n*Frequency:* %s\n\n*Trigger:* %s\n\n*Storage Error:* %s",
		n.Backup.Database.Name,
		n.DatabaseType,
		n.Backup.Frequency,
		n.Trigger.Label(),
		n.S3Error,
	)
	if url := n.n06StorageURL(); url != "" {
		description += "\n\n*Storage:* <" + url + "|Check Configuration>"
	}

	return SlackMessage{
		Title:       "Database backup succeeded locally, storage upload failed",
		Description: description,
		Color:       SlackWarningColor(),
	}
}

func (n DatabaseBackupS3Warning) Telegram() TelegramPayload {
	message := fmt.Sprintf(
		"Coolify: Database backup for %s (db:%s) with frequency of %s succeeded locally but failed to upload to the backup storage.\nTrigger: %s\n\nStorage Error:\n%s",
		n.Backup.Database.Name,
		n.DatabaseType,
		n.Backup.Frequency,
		n.Trigger.Label(),
		n.S3Error,
	)
	if url := n.n06StorageURL(); url != "" {
		message += "\n\nCheck Storage Configuration: " + url
	}

	return TelegramPayload{Message: message}
}

func (n DatabaseBackupS3Warning) Pushover() PushoverMessage {
	message := fmt.Sprintf(
		"Database backup for %s (db:%s) was created successfully on local storage, but failed to upload to the backup storage.<br/><br/><b>Frequency:</b> %s.<br/><b>Trigger:</b> %s<br/><b>Storage Error:</b> %s",
		n.Backup.Database.Name,
		n.DatabaseType,
		n.Backup.Frequency,
		n.Trigger.Label(),
		n.S3Error,
	)
	if url := n.n06StorageURL(); url != "" {
		message += `<br/><br/><a href="` + url + `">Check Storage Configuration</a>`
	}

	return PushoverMessage{
		Title:   "Database backup succeeded locally, storage upload failed",
		Level:   "warning",
		Message: message,
	}
}

func (n DatabaseBackupS3Warning) Webhook() WebhookPayload {
	payload := WebhookPayload{
		"success":       true,
		"message":       "Database backup succeeded locally, S3 upload failed",
		"event":         "backup_success_with_s3_warning",
		"database_name": n.Backup.Database.Name,
		"database_uuid": n.Backup.Database.UUID,
		"database_type": n.DatabaseType,
		"frequency":     n.Backup.Frequency,
		"trigger":       string(n.Trigger.n06Value()),
		"s3_error":      n.S3Error,
		"url":           n.Backup.n06URL(),
	}
	if url := n.n06StorageURL(); url != "" {
		payload["s3_storage_url"] = url
	}

	return payload
}

func (n DatabaseBackupS3Warning) Messages(*Recipient) (notification.Messages, error) {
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
