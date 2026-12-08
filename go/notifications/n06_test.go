package notifications_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"testing"
	"time"

	"app/models"
	"app/notifications"
)

// n06Fixture is the PHP output that the Go port of the database, scheduled
// task, volume backup, and scheduled-job-recovered notifications is compared
// with.
type n06Fixture struct {
	TriggerLabels   map[string]string          `json:"trigger_labels"`
	RecoveryReasons map[string]string          `json:"recovery_reasons"`
	Cases           map[string]json.RawMessage `json:"cases"`
}

// n06CaseSnapshot is one notification rendered to the shapes PHP's toMail,
// toDiscord, toSlack, toTelegram, toPushover, and toWebhook produce.
type n06CaseSnapshot struct {
	Event    string                        `json:"event"`
	Channels []string                      `json:"channels"`
	Throttle *n06ThrottleSnapshot          `json:"throttle"`
	Mail     n06MailSnapshot               `json:"mail"`
	Discord  n06DiscordSnapshot            `json:"discord"`
	Slack    n06SlackSnapshot              `json:"slack"`
	Telegram notifications.TelegramPayload `json:"telegram"`
	Pushover n06PushoverSnapshot           `json:"pushover"`
	Webhook  notifications.WebhookPayload  `json:"webhook"`
}

type n06ThrottleSnapshot struct {
	Subject string `json:"subject"`
	ID      int64  `json:"id"`
	Minutes int    `json:"minutes"`
	Name    string `json:"name"`
}

type n06MailSnapshot struct {
	Subject string         `json:"subject"`
	View    string         `json:"view"`
	Data    map[string]any `json:"data"`
}

type n06DiscordSnapshot struct {
	Title       string                       `json:"title"`
	Description string                       `json:"description"`
	Color       int                          `json:"color"`
	Fields      []notifications.DiscordField `json:"fields"`
	Critical    bool                         `json:"critical"`
}

type n06SlackSnapshot struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

type n06Button struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

type n06PushoverSnapshot struct {
	Title   string      `json:"title"`
	Message string      `json:"message"`
	Level   string      `json:"level"`
	Buttons []n06Button `json:"buttons"`
}

// TestNotificationContentMatchesPHP is the N-06 gate: every database, scheduled
// task, and volume backup notification, plus the scheduled-job-recovered one,
// renders the same event, throttle, and per-channel message as the PHP code.
func TestNotificationContentMatchesPHP(t *testing.T) {
	fixture := n06LoadFixture(t)

	settings := n06AllEventsSettings()

	for name, want := range fixture.Cases {
		t.Run(name, func(t *testing.T) {
			notification := n06Notification(t, name)
			got := n06Snapshot(t, notification, settings)
			n06AssertCase(t, want, got)
		})
	}

	t.Run("trigger labels", func(t *testing.T) {
		for trigger, want := range fixture.TriggerLabels {
			if got := notifications.BackupTrigger(trigger).Label(); got != want {
				t.Fatalf("trigger %s label = %q, want %q", trigger, got, want)
			}
		}
	})

	t.Run("recovery reasons", func(t *testing.T) {
		for category, want := range fixture.RecoveryReasons {
			if got := notifications.VolumeBackupRecoveryFailureReason(category); got != want {
				t.Fatalf("recovery reason %s = %q, want %q", category, got, want)
			}
		}
	})
}

// n06Notification builds the notification of a fixture case from the same
// values the PHP fixture builds it from.
func n06Notification(t *testing.T, name string) notifications.TeamNotification {
	t.Helper()

	database := notifications.DatabaseInfo{
		Name: "postgres-db",
		UUID: "db-uuid",
		Link: "https://coolify.example.com/project/proj-uuid/environment/env-uuid/database/db-uuid",
	}
	backup := notifications.DatabaseBackupInfo{
		ID:                            7,
		UUID:                          "sdb-uuid",
		Frequency:                     "0 2 * * *",
		MissingBackupNotificationDays: 3,
		Description:                   "nightly",
		StorageUUID:                   "s3-uuid",
		Database:                      database,
		BaseURL:                       "https://coolify.example.com",
	}

	resourceURL := "https://coolify.example.com/project/proj-uuid/environment/env-uuid/application/app-uuid"
	taskURL := resourceURL + "/tasks/task-uuid"
	failingSince := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	lastExecution := time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)

	task := notifications.ScheduledTaskInfo{
		ID:                  9,
		Name:                "Daily cleanup",
		UUID:                "task-uuid",
		URL:                 taskURL,
		ConsecutiveFailures: 3,
		FailingSince:        &failingSince,
		ApplicationUUID:     "app-uuid",
	}
	disabledTask := task
	disabledTask.ConsecutiveFailures = 10
	disabledTask.DisabledReason = "Disabled automatically after 10 failed runs in a row since 2026-12-05 08:00:00 UTC."

	volume := notifications.VolumeBackupInfo{
		ID:                            11,
		UUID:                          "svb-uuid",
		Frequency:                     "0 3 * * *",
		MissingBackupNotificationDays: 2,
		ResourceName:                  "Acme",
		TargetType:                    "Volume",
		TargetName:                    "data",
		URL:                           resourceURL,
	}
	directory := notifications.VolumeBackupInfo{
		ID:                            12,
		UUID:                          "dirb-uuid",
		Frequency:                     "0 4 * * *",
		MissingBackupNotificationDays: 1,
		ResourceName:                  "Acme",
		TargetType:                    "Directory",
		TargetName:                    "/srv/files",
		URL:                           resourceURL,
	}
	orphanVolume := notifications.VolumeBackupInfo{
		ID:                            13,
		UUID:                          "orphan-svb-uuid",
		Frequency:                     "0 5 * * *",
		MissingBackupNotificationDays: 2,
		TargetType:                    "Volume",
		TargetName:                    "data",
	}
	withoutLink := backup
	withoutLink.Database.Link = ""
	withoutDatabase := backup
	withoutDatabase.Database = notifications.DatabaseInfo{}

	switch name {
	case "database_backup_failed":
		return notifications.DatabaseBackupFailed{Backup: backup, DatabaseType: "postgresql", Output: "pg_dump: connection refused"}
	case "database_backup_failed_manual":
		return notifications.DatabaseBackupFailed{Backup: backup, DatabaseType: "postgresql", Output: "pg_dump: connection refused", Trigger: notifications.BackupTriggerManual}
	case "database_backup_failed_without_link":
		return notifications.DatabaseBackupFailed{Backup: withoutLink, DatabaseType: "postgresql", Output: "pg_dump: connection refused"}
	case "database_backup_missing":
		return notifications.DatabaseBackupMissing{Backup: backup, LastExecutionAt: &lastExecution}
	case "database_backup_missing_without_database":
		return notifications.DatabaseBackupMissing{Backup: withoutDatabase, LastExecutionAt: &lastExecution}
	case "database_backup_success":
		return notifications.DatabaseBackupSucceeded{Backup: backup, DatabaseType: "postgresql", Trigger: notifications.BackupTriggerBeforeUpdate}
	case "database_backup_s3_warning":
		return notifications.DatabaseBackupS3Warning{Backup: backup, DatabaseType: "postgresql", S3Error: "Access Denied"}
	case "database_backup_s3_warning_no_storage":
		noStorage := backup
		noStorage.StorageUUID = ""

		return notifications.DatabaseBackupS3Warning{Backup: noStorage, DatabaseType: "postgresql", S3Error: "Access Denied"}
	case "scheduled_task_failed":
		return notifications.ScheduledTaskFailed{Task: task, Output: "exit code 1"}
	case "scheduled_task_failed_disabled":
		return notifications.ScheduledTaskFailed{Task: disabledTask, Output: "exit code 1", Disabled: true}
	case "scheduled_task_failed_without_resource":
		orphanTask := task
		orphanTask.ID = 10
		orphanTask.Name = "Orphan task"
		orphanTask.UUID = "orphan-task-uuid"
		orphanTask.URL = ""
		orphanTask.ConsecutiveFailures = 1
		orphanTask.FailingSince = nil
		orphanTask.ApplicationUUID = ""

		return notifications.ScheduledTaskFailed{Task: orphanTask, Output: "exit code 1"}
	case "scheduled_task_success":
		return notifications.ScheduledTaskSucceeded{Task: task, Output: "cleaned 12 files"}
	case "volume_backup_failed":
		return notifications.VolumeBackupFailed{Backup: volume, Output: "tar: write error"}
	case "volume_backup_failed_directory":
		return notifications.VolumeBackupFailed{Backup: directory, Output: "tar: write error"}
	case "volume_backup_failed_unknown_resource":
		return notifications.VolumeBackupFailed{Backup: orphanVolume, Output: "tar: write error"}
	case "volume_backup_missing":
		return notifications.VolumeBackupMissing{Backup: volume}
	case "volume_backup_success":
		return notifications.VolumeBackupSucceeded{Backup: volume}
	case "volume_backup_success_warning":
		return notifications.VolumeBackupSucceeded{Backup: volume, Warning: "skipped 2 unreadable files"}
	case "volume_backup_success_upload_failed":
		return notifications.VolumeBackupSucceeded{Backup: volume, Warning: "connection reset", UploadFailed: true}
	case "volume_backup_recovery_failed":
		return notifications.VolumeBackupRecoveryFailed{
			ExecutionUUID:     "exec-uuid",
			Reason:            "s3_auth",
			ResourceName:      "Acme",
			TargetType:        "Volume",
			TargetName:        "data",
			URL:               resourceURL,
			ContainersStopped: true,
		}
	case "scheduled_job_recovered":
		return notifications.ScheduledJobRecovered{
			FailureEvent: "backup_failure",
			Title:        "Database backup for postgres-db succeeded again",
			WebhookEvent: "backup_recovered",
			URL:          "https://coolify.example.com/project/proj-uuid/environment/env-uuid/database/db-uuid",
			WebhookData:  map[string]any{"database_name": "postgres-db", "frequency": "0 2 * * *"},
		}
	default:
		t.Fatalf("the fixture case %q has no Go notification", name)

		return nil
	}
}

// n06Snapshot renders a notification the way the PHP fixture records it.
func n06Snapshot(t *testing.T, n notifications.TeamNotification, settings models.TeamNotificationSettings) n06CaseSnapshot {
	t.Helper()

	messages, err := n.Messages(nil)
	if err != nil {
		t.Fatalf("build the messages: %v", err)
	}

	mail := messages.Mail.Build()
	data, ok := mail.Data.(map[string]any)
	if !ok {
		t.Fatalf("the mail data is a %T, not a map", mail.Data)
	}

	snapshot := n06CaseSnapshot{
		Event:    n.Event(),
		Channels: n06SortedNames(settings.EnabledChannels(n.Event())),
		Mail:     n06MailSnapshot{Subject: mail.Subject, View: mail.View, Data: data},
	}

	for _, message := range messages.Channels {
		switch message := message.(type) {
		case notifications.DiscordMessage:
			fields := message.Fields
			if fields == nil {
				fields = []notifications.DiscordField{}
			}
			snapshot.Discord = n06DiscordSnapshot{
				Title:       message.Title,
				Description: message.Description,
				Color:       message.Color,
				Fields:      fields,
				Critical:    message.Critical,
			}
		case notifications.SlackMessage:
			snapshot.Slack = n06SlackSnapshot{Title: message.Title, Description: message.Description, Color: message.Color}
		case notifications.TelegramPayload:
			snapshot.Telegram = message
		case notifications.PushoverMessage:
			buttons := make([]n06Button, len(message.Buttons))
			for i, button := range message.Buttons {
				buttons[i] = n06Button{Text: button.Text, URL: button.URL}
			}
			snapshot.Pushover = n06PushoverSnapshot{Title: message.Title, Message: message.Message, Level: message.Level, Buttons: buttons}
		case notifications.WebhookPayload:
			snapshot.Webhook = message
		default:
			t.Fatalf("unexpected channel message %T", message)
		}
	}

	if throttled, ok := n.(notifications.Throttled); ok {
		if subject, claimed := throttled.ThrottleSubject(); claimed {
			snapshot.Throttle = &n06ThrottleSnapshot{
				Subject: subject.Type,
				ID:      subject.ID,
				Minutes: throttled.ThrottleIntervalMinutes(),
				Name:    throttled.ThrottleName(),
			}
		}
	}

	return snapshot
}

// n06AllEventsSettings is a team with every channel on for the four events
// these notifications use.
func n06AllEventsSettings() models.TeamNotificationSettings {
	columns := map[string]bool{
		"use_instance_email_settings": true,
		"discord_enabled":             true,
		"slack_enabled":               true,
		"telegram_enabled":            true,
		"pushover_enabled":            true,
		"webhook_enabled":             true,
	}
	for _, event := range []string{"backup_failure", "backup_success", "scheduled_task_failure", "scheduled_task_success"} {
		for _, channel := range []string{"email", "discord", "slack", "telegram", "pushover", "webhook"} {
			columns[event+"_"+channel+"_notifications"] = true
		}
	}

	settings := models.TeamNotificationSettings{
		Email:    &models.EmailNotificationSettings{},
		Discord:  &models.DiscordNotificationSettings{},
		Slack:    &models.SlackNotificationSettings{},
		Telegram: &models.TelegramNotificationSettings{},
		Pushover: &models.PushoverNotificationSettings{},
		Webhook:  &models.WebhookNotificationSettings{},
	}
	for _, row := range []any{settings.Email, settings.Discord, settings.Slack, settings.Telegram, settings.Pushover, settings.Webhook} {
		value := reflect.ValueOf(row).Elem()
		typ := value.Type()
		for i := 0; i < typ.NumField(); i++ {
			if columns[typ.Field(i).Tag.Get("json")] && value.Field(i).Kind() == reflect.Bool {
				value.Field(i).SetBool(true)
			}
		}
	}

	return settings
}

func n06SortedNames(channels []models.NotificationChannel) []string {
	names := make([]string, len(channels))
	for i, channel := range channels {
		names[i] = string(channel)
	}
	sort.Strings(names)

	return names
}

func n06LoadFixture(t *testing.T) n06Fixture {
	t.Helper()

	if _, err := exec.LookPath("php"); err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php")
	}

	output, err := exec.Command("php", "testdata/n06/payloads.php", autoload).Output()
	if err != nil {
		t.Fatalf("generate the PHP notification content: %v", err)
	}

	var fixture n06Fixture
	decoder := json.NewDecoder(bytes.NewReader(output))
	decoder.UseNumber()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatalf("decode the PHP notification content: %v", err)
	}

	return fixture
}

// n06AssertCase compares a rendered notification with the PHP case, ordering
// channels so the comparison ignores the channel enumeration order.
func n06AssertCase(t *testing.T, wantRaw json.RawMessage, got n06CaseSnapshot) {
	t.Helper()

	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("encode the Go case: %v", err)
	}

	var gotValue any
	decoder := json.NewDecoder(bytes.NewReader(gotJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&gotValue); err != nil {
		t.Fatalf("decode the Go case: %v", err)
	}

	if !reflect.DeepEqual(gotValue, n06JSONValue(t, wantRaw)) {
		t.Fatalf("case differs from PHP:\n Go:  %s\n PHP: %s", gotJSON, wantRaw)
	}
}

// n06JSONValue decodes a fixture case for comparison with the Go value.
func n06JSONValue(t *testing.T, raw json.RawMessage) any {
	t.Helper()

	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		t.Fatalf("decode the PHP case value: %v", err)
	}
	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("the PHP case is a %T, not an object", value)
	}
	if channels, ok := object["channels"].([]any); ok {
		sort.Slice(channels, func(i, j int) bool { return channels[i].(string) < channels[j].(string) })
	}

	return object
}
