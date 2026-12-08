package notifications

import "time"

// BackupTrigger is what started a run of a database or storage backup, as
// App\Enums\BackupTrigger in PHP. The zero value is the scheduled trigger, so a
// caller that only reports a scheduled run sets nothing.
type BackupTrigger string

const (
	BackupTriggerScheduled    BackupTrigger = "scheduled"
	BackupTriggerManual       BackupTrigger = "manual"
	BackupTriggerBeforeUpdate BackupTrigger = "before_update"
)

// Label is the trigger name that notifications show.
func (t BackupTrigger) Label() string {
	switch t {
	case BackupTriggerManual:
		return "Manual"
	case BackupTriggerBeforeUpdate:
		return "Before Coolify update"
	default:
		return "Scheduled"
	}
}

// TelegramButton is one button under a Telegram message.
type TelegramButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// TelegramPayload is the message Coolify sends to a team's Telegram chat. The
// Telegram channel of N-04 delivers it.
type TelegramPayload struct {
	Message string           `json:"message"`
	Buttons []TelegramButton `json:"buttons,omitempty"`
}

// WebhookPayload is the JSON body Coolify posts to a team's custom webhook. The
// webhook channel of N-04 delivers it.
type WebhookPayload map[string]any

// VolumeBackupRecoveryFailureReason is why a storage backup recovery failed,
// named for the reader from the category VolumeBackupRecoveryJob recorded.
func VolumeBackupRecoveryFailureReason(category string) string {
	switch category {
	case "s3_auth":
		return "S3 credentials were rejected"
	case "s3_bucket":
		return "S3 bucket is missing"
	case "remote_command":
		return "A command on the server failed"
	default:
		return "Unknown error"
	}
}

// n06Optional is a value a webhook payload carries as null when it is empty.
func n06Optional(value string) any {
	if value == "" {
		return nil
	}

	return value
}

// n06DateTime is a timestamp in the Y-m-d H:i:s form PHP writes with
// Carbon::toDateTimeString, or null when it is absent.
func n06DateTime(value *time.Time) any {
	if value == nil {
		return nil
	}

	return value.UTC().Format("2006-01-02 15:04:05")
}
