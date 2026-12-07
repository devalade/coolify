package models

import (
	"context"
	"fmt"
	"log/slog"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// DeliveryFailureThreshold is the number of permanent delivery failures in a
// row after which a notification channel is turned off.
const DeliveryFailureThreshold = 3

// NotificationChannelSettings is a team's settings for one notification
// channel, as the failure tracker drives it.
type NotificationChannelSettings interface {
	// IsEnabled reports whether notifications go out on the channel.
	IsEnabled() bool

	// NotificationChannelName is the channel name for messages, for example Discord.
	NotificationChannelName() string

	// DisableChannel turns the channel off on the model, without saving.
	DisableChannel()
}

// recordDeliveryFailure counts a permanent delivery failure of a channel, then
// turns the channel off through disable after DeliveryFailureThreshold failures
// in a row.
func recordDeliveryFailure[T any](ctx context.Context, settings *T, channel string, teamID int64, failureCount *int32, enabled bool, disable func() error, reason string) error {
	if err := model.Increment(ctx, settings, "failure_count", 1); err != nil {
		return fmt.Errorf("count a %s delivery failure of team %d: %w", channel, teamID, err)
	}

	slog.WarnContext(ctx, "Notification delivery failed",
		"channel", channel,
		"team_id", teamID,
		"failure_count", *failureCount,
		"reason", reason,
	)

	if *failureCount < DeliveryFailureThreshold || !enabled {
		return nil
	}

	if err := disable(); err != nil {
		return fmt.Errorf("disable %s notifications of team %d: %w", channel, teamID, err)
	}

	return nil
}

// recordDeliverySuccess clears the failure streak of a channel after a
// delivery went through.
func recordDeliverySuccess[T any](ctx context.Context, settings *T, failureCount int32) error {
	if failureCount == 0 {
		return nil
	}

	if err := model.Update(ctx, settings, db.Values{"failure_count": 0}); err != nil {
		return fmt.Errorf("reset the delivery failure count: %w", err)
	}

	return nil
}

// resetFailureCountOnSettingsChange clears the failure streak when a change to
// the settings updates any column other than failure_count.
func resetFailureCountOnSettingsChange(values db.Values) {
	for column := range values {
		if column == "failure_count" {
			continue
		}
		values["failure_count"] = 0

		return
	}
}

// DiscordNotificationSettings is a team's Discord notification settings.
type DiscordNotificationSettings struct {
	ID                                       int64                    `json:"id"`
	TeamID                                   int64                    `json:"team_id"`
	DiscordEnabled                           bool                     `json:"discord_enabled" db:",default"`
	DiscordWebhookURL                        *crypt.Encrypted[string] `json:"-"`
	DeploymentSuccessDiscordNotifications    bool                     `json:"deployment_success_discord_notifications" db:",default"`
	DeploymentFailureDiscordNotifications    bool                     `json:"deployment_failure_discord_notifications" db:",default"`
	StatusChangeDiscordNotifications         bool                     `json:"status_change_discord_notifications" db:",default"`
	BackupSuccessDiscordNotifications        bool                     `json:"backup_success_discord_notifications" db:",default"`
	BackupFailureDiscordNotifications        bool                     `json:"backup_failure_discord_notifications" db:",default"`
	ScheduledTaskSuccessDiscordNotifications bool                     `json:"scheduled_task_success_discord_notifications" db:",default"`
	ScheduledTaskFailureDiscordNotifications bool                     `json:"scheduled_task_failure_discord_notifications" db:",default"`
	DockerCleanupSuccessDiscordNotifications bool                     `json:"docker_cleanup_success_discord_notifications" db:",default"`
	DockerCleanupFailureDiscordNotifications bool                     `json:"docker_cleanup_failure_discord_notifications" db:",default"`
	ServerDiskUsageDiscordNotifications      bool                     `json:"server_disk_usage_discord_notifications" db:",default"`
	ServerReachableDiscordNotifications      bool                     `json:"server_reachable_discord_notifications" db:",default"`
	ServerUnreachableDiscordNotifications    bool                     `json:"server_unreachable_discord_notifications" db:",default"`
	DiscordPingEnabled                       bool                     `json:"discord_ping_enabled" db:",default"`
	ServerPatchDiscordNotifications          bool                     `json:"server_patch_discord_notifications" db:",default"`
	TraefikOutdatedDiscordNotifications      bool                     `json:"traefik_outdated_discord_notifications" db:",default"`
	RestartLimitReachedDiscordNotifications  bool                     `json:"restart_limit_reached_discord_notifications" db:",default"`
	FailureCount                             int32                    `json:"failure_count" db:",default"`
	ImageVulnerabilitiesDiscordNotifications bool                     `json:"image_vulnerabilities_discord_notifications" db:",default"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// IsEnabled reports whether Discord notifications go out.
func (s *DiscordNotificationSettings) IsEnabled() bool {
	return s.DiscordEnabled
}

// IsPingEnabled reports whether the message mentions the configured role.
func (s *DiscordNotificationSettings) IsPingEnabled() bool {
	return s.DiscordPingEnabled
}

// NotificationChannelName is the channel name for messages.
func (s *DiscordNotificationSettings) NotificationChannelName() string {
	return "Discord"
}

// DisableChannel turns the channel off on the model, without saving.
func (s *DiscordNotificationSettings) DisableChannel() {
	s.DiscordEnabled = false
}

// RecordDeliveryFailure counts a delivery failure and turns the channel off
// when it keeps failing.
func (s *DiscordNotificationSettings) RecordDeliveryFailure(ctx context.Context, reason string) error {
	return recordDeliveryFailure(ctx, s, s.NotificationChannelName(), s.TeamID, &s.FailureCount, s.IsEnabled(), func() error {
		return model.Update(ctx, s, db.Values{"discord_enabled": false})
	}, reason)
}

// RecordDeliverySuccess clears the failure streak after a delivery went through.
func (s *DiscordNotificationSettings) RecordDeliverySuccess(ctx context.Context) error {
	return recordDeliverySuccess(ctx, s, s.FailureCount)
}

// Updating clears the failure streak when the settings change.
func (s *DiscordNotificationSettings) Updating(_ context.Context, values db.Values) error {
	resetFailureCountOnSettingsChange(values)

	return nil
}

// SlackNotificationSettings is a team's Slack notification settings.
type SlackNotificationSettings struct {
	ID                                     int64                    `json:"id"`
	TeamID                                 int64                    `json:"team_id"`
	SlackEnabled                           bool                     `json:"slack_enabled" db:",default"`
	SlackWebhookURL                        *crypt.Encrypted[string] `json:"-"`
	DeploymentSuccessSlackNotifications    bool                     `json:"deployment_success_slack_notifications" db:",default"`
	DeploymentFailureSlackNotifications    bool                     `json:"deployment_failure_slack_notifications" db:",default"`
	StatusChangeSlackNotifications         bool                     `json:"status_change_slack_notifications" db:",default"`
	BackupSuccessSlackNotifications        bool                     `json:"backup_success_slack_notifications" db:",default"`
	BackupFailureSlackNotifications        bool                     `json:"backup_failure_slack_notifications" db:",default"`
	ScheduledTaskSuccessSlackNotifications bool                     `json:"scheduled_task_success_slack_notifications" db:",default"`
	ScheduledTaskFailureSlackNotifications bool                     `json:"scheduled_task_failure_slack_notifications" db:",default"`
	DockerCleanupSuccessSlackNotifications bool                     `json:"docker_cleanup_success_slack_notifications" db:",default"`
	DockerCleanupFailureSlackNotifications bool                     `json:"docker_cleanup_failure_slack_notifications" db:",default"`
	ServerDiskUsageSlackNotifications      bool                     `json:"server_disk_usage_slack_notifications" db:",default"`
	ServerReachableSlackNotifications      bool                     `json:"server_reachable_slack_notifications" db:",default"`
	ServerUnreachableSlackNotifications    bool                     `json:"server_unreachable_slack_notifications" db:",default"`
	ServerPatchSlackNotifications          bool                     `json:"server_patch_slack_notifications" db:",default"`
	TraefikOutdatedSlackNotifications      bool                     `json:"traefik_outdated_slack_notifications" db:",default"`
	RestartLimitReachedSlackNotifications  bool                     `json:"restart_limit_reached_slack_notifications" db:",default"`
	FailureCount                           int32                    `json:"failure_count" db:",default"`
	ImageVulnerabilitiesSlackNotifications bool                     `json:"image_vulnerabilities_slack_notifications" db:",default"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// IsEnabled reports whether Slack notifications go out.
func (s *SlackNotificationSettings) IsEnabled() bool {
	return s.SlackEnabled
}

// NotificationChannelName is the channel name for messages.
func (s *SlackNotificationSettings) NotificationChannelName() string {
	return "Slack"
}

// DisableChannel turns the channel off on the model, without saving.
func (s *SlackNotificationSettings) DisableChannel() {
	s.SlackEnabled = false
}

// RecordDeliveryFailure counts a delivery failure and turns the channel off
// when it keeps failing.
func (s *SlackNotificationSettings) RecordDeliveryFailure(ctx context.Context, reason string) error {
	return recordDeliveryFailure(ctx, s, s.NotificationChannelName(), s.TeamID, &s.FailureCount, s.IsEnabled(), func() error {
		return model.Update(ctx, s, db.Values{"slack_enabled": false})
	}, reason)
}

// RecordDeliverySuccess clears the failure streak after a delivery went through.
func (s *SlackNotificationSettings) RecordDeliverySuccess(ctx context.Context) error {
	return recordDeliverySuccess(ctx, s, s.FailureCount)
}

// Updating clears the failure streak when the settings change.
func (s *SlackNotificationSettings) Updating(_ context.Context, values db.Values) error {
	resetFailureCountOnSettingsChange(values)

	return nil
}

// TelegramNotificationSettings is a team's Telegram notification settings.
type TelegramNotificationSettings struct {
	ID                                                int64                    `json:"id"`
	TeamID                                            int64                    `json:"team_id"`
	TelegramEnabled                                   bool                     `json:"telegram_enabled" db:",default"`
	TelegramToken                                     *crypt.Encrypted[string] `json:"-"`
	TelegramChatID                                    *crypt.Encrypted[string] `json:"-"`
	DeploymentSuccessTelegramNotifications            bool                     `json:"deployment_success_telegram_notifications" db:",default"`
	DeploymentFailureTelegramNotifications            bool                     `json:"deployment_failure_telegram_notifications" db:",default"`
	StatusChangeTelegramNotifications                 bool                     `json:"status_change_telegram_notifications" db:",default"`
	BackupSuccessTelegramNotifications                bool                     `json:"backup_success_telegram_notifications" db:",default"`
	BackupFailureTelegramNotifications                bool                     `json:"backup_failure_telegram_notifications" db:",default"`
	ScheduledTaskSuccessTelegramNotifications         bool                     `json:"scheduled_task_success_telegram_notifications" db:",default"`
	ScheduledTaskFailureTelegramNotifications         bool                     `json:"scheduled_task_failure_telegram_notifications" db:",default"`
	DockerCleanupSuccessTelegramNotifications         bool                     `json:"docker_cleanup_success_telegram_notifications" db:",default"`
	DockerCleanupFailureTelegramNotifications         bool                     `json:"docker_cleanup_failure_telegram_notifications" db:",default"`
	ServerDiskUsageTelegramNotifications              bool                     `json:"server_disk_usage_telegram_notifications" db:",default"`
	ServerReachableTelegramNotifications              bool                     `json:"server_reachable_telegram_notifications" db:",default"`
	ServerUnreachableTelegramNotifications            bool                     `json:"server_unreachable_telegram_notifications" db:",default"`
	TelegramNotificationsDeploymentSuccessThreadID    *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsDeploymentFailureThreadID    *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsStatusChangeThreadID         *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsBackupSuccessThreadID        *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsBackupFailureThreadID        *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsScheduledTaskSuccessThreadID *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsScheduledTaskFailureThreadID *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsDockerCleanupSuccessThreadID *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsDockerCleanupFailureThreadID *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsServerDiskUsageThreadID      *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsServerReachableThreadID      *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsServerUnreachableThreadID    *crypt.Encrypted[string] `json:"-"`
	ServerPatchTelegramNotifications                  bool                     `json:"server_patch_telegram_notifications" db:",default"`
	TelegramNotificationsServerPatchThreadID          *crypt.Encrypted[string] `json:"-"`
	TelegramNotificationsTraefikOutdatedThreadID      *crypt.Encrypted[string] `json:"-"`
	TraefikOutdatedTelegramNotifications              bool                     `json:"traefik_outdated_telegram_notifications" db:",default"`
	RestartLimitReachedTelegramNotifications          bool                     `json:"restart_limit_reached_telegram_notifications" db:",default"`
	TelegramNotificationsRestartLimitReachedThreadID  *crypt.Encrypted[string] `json:"-"`
	FailureCount                                      int32                    `json:"failure_count" db:",default"`
	ImageVulnerabilitiesTelegramNotifications         bool                     `json:"image_vulnerabilities_telegram_notifications" db:",default"`
	TelegramNotificationsImageVulnerabilitiesThreadID *crypt.Encrypted[string] `json:"-"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// IsEnabled reports whether Telegram notifications go out.
func (s *TelegramNotificationSettings) IsEnabled() bool {
	return s.TelegramEnabled
}

// NotificationChannelName is the channel name for messages.
func (s *TelegramNotificationSettings) NotificationChannelName() string {
	return "Telegram"
}

// DisableChannel turns the channel off on the model, without saving.
func (s *TelegramNotificationSettings) DisableChannel() {
	s.TelegramEnabled = false
}

// RecordDeliveryFailure counts a delivery failure and turns the channel off
// when it keeps failing.
func (s *TelegramNotificationSettings) RecordDeliveryFailure(ctx context.Context, reason string) error {
	return recordDeliveryFailure(ctx, s, s.NotificationChannelName(), s.TeamID, &s.FailureCount, s.IsEnabled(), func() error {
		return model.Update(ctx, s, db.Values{"telegram_enabled": false})
	}, reason)
}

// RecordDeliverySuccess clears the failure streak after a delivery went through.
func (s *TelegramNotificationSettings) RecordDeliverySuccess(ctx context.Context) error {
	return recordDeliverySuccess(ctx, s, s.FailureCount)
}

// Updating clears the failure streak when the settings change.
func (s *TelegramNotificationSettings) Updating(_ context.Context, values db.Values) error {
	resetFailureCountOnSettingsChange(values)

	return nil
}

// PushoverNotificationSettings is a team's Pushover notification settings.
type PushoverNotificationSettings struct {
	ID                                        int64                    `json:"id"`
	TeamID                                    int64                    `json:"team_id"`
	PushoverEnabled                           bool                     `json:"pushover_enabled" db:",default"`
	PushoverUserKey                           *crypt.Encrypted[string] `json:"-"`
	PushoverAPIToken                          *crypt.Encrypted[string] `json:"-"`
	DeploymentSuccessPushoverNotifications    bool                     `json:"deployment_success_pushover_notifications" db:",default"`
	DeploymentFailurePushoverNotifications    bool                     `json:"deployment_failure_pushover_notifications" db:",default"`
	StatusChangePushoverNotifications         bool                     `json:"status_change_pushover_notifications" db:",default"`
	BackupSuccessPushoverNotifications        bool                     `json:"backup_success_pushover_notifications" db:",default"`
	BackupFailurePushoverNotifications        bool                     `json:"backup_failure_pushover_notifications" db:",default"`
	ScheduledTaskSuccessPushoverNotifications bool                     `json:"scheduled_task_success_pushover_notifications" db:",default"`
	ScheduledTaskFailurePushoverNotifications bool                     `json:"scheduled_task_failure_pushover_notifications" db:",default"`
	DockerCleanupSuccessPushoverNotifications bool                     `json:"docker_cleanup_success_pushover_notifications" db:",default"`
	DockerCleanupFailurePushoverNotifications bool                     `json:"docker_cleanup_failure_pushover_notifications" db:",default"`
	ServerDiskUsagePushoverNotifications      bool                     `json:"server_disk_usage_pushover_notifications" db:",default"`
	ServerReachablePushoverNotifications      bool                     `json:"server_reachable_pushover_notifications" db:",default"`
	ServerUnreachablePushoverNotifications    bool                     `json:"server_unreachable_pushover_notifications" db:",default"`
	ServerPatchPushoverNotifications          bool                     `json:"server_patch_pushover_notifications" db:",default"`
	TraefikOutdatedPushoverNotifications      bool                     `json:"traefik_outdated_pushover_notifications" db:",default"`
	RestartLimitReachedPushoverNotifications  bool                     `json:"restart_limit_reached_pushover_notifications" db:",default"`
	FailureCount                              int32                    `json:"failure_count" db:",default"`
	ImageVulnerabilitiesPushoverNotifications bool                     `json:"image_vulnerabilities_pushover_notifications" db:",default"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// IsEnabled reports whether Pushover notifications go out.
func (s *PushoverNotificationSettings) IsEnabled() bool {
	return s.PushoverEnabled
}

// NotificationChannelName is the channel name for messages.
func (s *PushoverNotificationSettings) NotificationChannelName() string {
	return "Pushover"
}

// DisableChannel turns the channel off on the model, without saving.
func (s *PushoverNotificationSettings) DisableChannel() {
	s.PushoverEnabled = false
}

// RecordDeliveryFailure counts a delivery failure and turns the channel off
// when it keeps failing.
func (s *PushoverNotificationSettings) RecordDeliveryFailure(ctx context.Context, reason string) error {
	return recordDeliveryFailure(ctx, s, s.NotificationChannelName(), s.TeamID, &s.FailureCount, s.IsEnabled(), func() error {
		return model.Update(ctx, s, db.Values{"pushover_enabled": false})
	}, reason)
}

// RecordDeliverySuccess clears the failure streak after a delivery went through.
func (s *PushoverNotificationSettings) RecordDeliverySuccess(ctx context.Context) error {
	return recordDeliverySuccess(ctx, s, s.FailureCount)
}

// Updating clears the failure streak when the settings change.
func (s *PushoverNotificationSettings) Updating(_ context.Context, values db.Values) error {
	resetFailureCountOnSettingsChange(values)

	return nil
}

// WebhookNotificationSettings is a team's webhook notification settings.
type WebhookNotificationSettings struct {
	ID                                       int64                    `json:"id"`
	TeamID                                   int64                    `json:"team_id"`
	WebhookEnabled                           bool                     `json:"webhook_enabled" db:",default"`
	WebhookURL                               *crypt.Encrypted[string] `json:"-"`
	DeploymentSuccessWebhookNotifications    bool                     `json:"deployment_success_webhook_notifications" db:",default"`
	DeploymentFailureWebhookNotifications    bool                     `json:"deployment_failure_webhook_notifications" db:",default"`
	StatusChangeWebhookNotifications         bool                     `json:"status_change_webhook_notifications" db:",default"`
	BackupSuccessWebhookNotifications        bool                     `json:"backup_success_webhook_notifications" db:",default"`
	BackupFailureWebhookNotifications        bool                     `json:"backup_failure_webhook_notifications" db:",default"`
	ScheduledTaskSuccessWebhookNotifications bool                     `json:"scheduled_task_success_webhook_notifications" db:",default"`
	ScheduledTaskFailureWebhookNotifications bool                     `json:"scheduled_task_failure_webhook_notifications" db:",default"`
	DockerCleanupSuccessWebhookNotifications bool                     `json:"docker_cleanup_success_webhook_notifications" db:",default"`
	DockerCleanupFailureWebhookNotifications bool                     `json:"docker_cleanup_failure_webhook_notifications" db:",default"`
	ServerDiskUsageWebhookNotifications      bool                     `json:"server_disk_usage_webhook_notifications" db:",default"`
	ServerReachableWebhookNotifications      bool                     `json:"server_reachable_webhook_notifications" db:",default"`
	ServerUnreachableWebhookNotifications    bool                     `json:"server_unreachable_webhook_notifications" db:",default"`
	ServerPatchWebhookNotifications          bool                     `json:"server_patch_webhook_notifications" db:",default"`
	TraefikOutdatedWebhookNotifications      bool                     `json:"traefik_outdated_webhook_notifications" db:",default"`
	RestartLimitReachedWebhookNotifications  bool                     `json:"restart_limit_reached_webhook_notifications" db:",default"`
	FailureCount                             int32                    `json:"failure_count" db:",default"`
	ImageVulnerabilitiesWebhookNotifications bool                     `json:"image_vulnerabilities_webhook_notifications" db:",default"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// IsEnabled reports whether webhook notifications go out.
func (s *WebhookNotificationSettings) IsEnabled() bool {
	return s.WebhookEnabled
}

// NotificationChannelName is the channel name for messages.
func (s *WebhookNotificationSettings) NotificationChannelName() string {
	return "Webhook"
}

// DisableChannel turns the channel off on the model, without saving.
func (s *WebhookNotificationSettings) DisableChannel() {
	s.WebhookEnabled = false
}

// RecordDeliveryFailure counts a delivery failure and turns the channel off
// when it keeps failing.
func (s *WebhookNotificationSettings) RecordDeliveryFailure(ctx context.Context, reason string) error {
	return recordDeliveryFailure(ctx, s, s.NotificationChannelName(), s.TeamID, &s.FailureCount, s.IsEnabled(), func() error {
		return model.Update(ctx, s, db.Values{"webhook_enabled": false})
	}, reason)
}

// RecordDeliverySuccess clears the failure streak after a delivery went through.
func (s *WebhookNotificationSettings) RecordDeliverySuccess(ctx context.Context) error {
	return recordDeliverySuccess(ctx, s, s.FailureCount)
}

// Updating clears the failure streak when the settings change.
func (s *WebhookNotificationSettings) Updating(_ context.Context, values db.Values) error {
	resetFailureCountOnSettingsChange(values)

	return nil
}
