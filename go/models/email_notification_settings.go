package models

import (
	"context"
	"slices"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"
)

// DefaultSMTPServerName names the SMTP server in use when the settings do not
// name it.
const DefaultSMTPServerName = "Default"

// SmtpServer is one saved SMTP server of a team's email settings. The keys are
// the column names, so the PHP model reads the saved list without a mapping.
type SmtpServer struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	SmtpFromAddress *string `json:"smtp_from_address"`
	SmtpFromName    *string `json:"smtp_from_name"`
	SmtpHost        *string `json:"smtp_host"`
	SmtpPort        *int32  `json:"smtp_port"`
	SmtpEncryption  *string `json:"smtp_encryption"`
	SmtpUsername    *string `json:"smtp_username"`
	SmtpPassword    *string `json:"smtp_password"`
	SmtpTimeout     *int32  `json:"smtp_timeout"`
	SmtpEhloDomain  *string `json:"smtp_ehlo_domain"`
}

// EmailNotificationSettings is a team's email notification settings. The smtp_*
// columns hold the server in use, and smtp_servers holds the other saved ones.
type EmailNotificationSettings struct {
	ID                                        int64                          `json:"id"`
	TeamID                                    int64                          `json:"team_id"`
	SmtpEnabled                               bool                           `json:"smtp_enabled" db:",default"`
	SmtpFromAddress                           *crypt.Encrypted[string]       `json:"-"`
	SmtpFromName                              *crypt.Encrypted[string]       `json:"-"`
	SmtpRecipients                            *crypt.Encrypted[string]       `json:"-"`
	SmtpHost                                  *crypt.Encrypted[string]       `json:"-"`
	SmtpPort                                  *int32                         `json:"smtp_port"`
	SmtpEncryption                            *string                        `json:"smtp_encryption"`
	SmtpUsername                              *crypt.Encrypted[string]       `json:"-"`
	SmtpPassword                              *crypt.Encrypted[string]       `json:"-"`
	SmtpTimeout                               *int32                         `json:"smtp_timeout"`
	ResendEnabled                             bool                           `json:"resend_enabled" db:",default"`
	ResendAPIKey                              *crypt.Encrypted[string]       `json:"-"`
	UseInstanceEmailSettings                  bool                           `json:"use_instance_email_settings" db:",default"`
	DeploymentSuccessEmailNotifications       bool                           `json:"deployment_success_email_notifications" db:",default"`
	DeploymentFailureEmailNotifications       bool                           `json:"deployment_failure_email_notifications" db:",default"`
	StatusChangeEmailNotifications            bool                           `json:"status_change_email_notifications" db:",default"`
	BackupSuccessEmailNotifications           bool                           `json:"backup_success_email_notifications" db:",default"`
	BackupFailureEmailNotifications           bool                           `json:"backup_failure_email_notifications" db:",default"`
	ScheduledTaskSuccessEmailNotifications    bool                           `json:"scheduled_task_success_email_notifications" db:",default"`
	ScheduledTaskFailureEmailNotifications    bool                           `json:"scheduled_task_failure_email_notifications" db:",default"`
	DockerCleanupSuccessEmailNotifications    bool                           `json:"docker_cleanup_success_email_notifications" db:",default"`
	DockerCleanupFailureEmailNotifications    bool                           `json:"docker_cleanup_failure_email_notifications" db:",default"`
	ServerDiskUsageEmailNotifications         bool                           `json:"server_disk_usage_email_notifications" db:",default"`
	ServerReachableEmailNotifications         bool                           `json:"server_reachable_email_notifications" db:",default"`
	ServerUnreachableEmailNotifications       bool                           `json:"server_unreachable_email_notifications" db:",default"`
	ServerPatchEmailNotifications             bool                           `json:"server_patch_email_notifications" db:",default"`
	TraefikOutdatedEmailNotifications         bool                           `json:"traefik_outdated_email_notifications" db:",default"`
	SmtpEhloDomain                            *string                        `json:"smtp_ehlo_domain"`
	RestartLimitReachedEmailNotifications     bool                           `json:"restart_limit_reached_email_notifications" db:",default"`
	FailureCount                              int32                          `json:"failure_count" db:",default"`
	DeploymentCommitDetailsEmailNotifications bool                           `json:"deployment_commit_details_email_notifications" db:",default"`
	ImageVulnerabilitiesEmailNotifications    bool                           `json:"image_vulnerabilities_email_notifications" db:",default"`
	SmtpServerName                            *string                        `json:"smtp_server_name"`
	SmtpServers                               *crypt.Encrypted[[]SmtpServer] `json:"-"`
	ResendFromAddress                         *crypt.Encrypted[string]       `json:"-"`
	ResendFromName                            *crypt.Encrypted[string]       `json:"-"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// IsEnabled reports whether email notifications go out, through either the
// team's own provider or the instance's email settings.
func (s *EmailNotificationSettings) IsEnabled() bool {
	return s.ResendEnabled || s.SmtpEnabled || s.UseInstanceEmailSettings
}

// NotificationChannelName is the channel name for messages.
func (s *EmailNotificationSettings) NotificationChannelName() string {
	return "Email"
}

// DisableChannel turns both providers off on the model, without saving.
func (s *EmailNotificationSettings) DisableChannel() {
	s.SmtpEnabled = false
	s.ResendEnabled = false
}

// RecordDeliveryFailure counts a delivery failure and turns the channel off
// when it keeps failing.
func (s *EmailNotificationSettings) RecordDeliveryFailure(ctx context.Context, reason string) error {
	return recordDeliveryFailure(ctx, s, s.NotificationChannelName(), s.TeamID, &s.FailureCount, s.IsEnabled(), func() error {
		return model.Update(ctx, s, db.Values{"smtp_enabled": false, "resend_enabled": false})
	}, reason)
}

// RecordDeliverySuccess clears the failure streak after a delivery went through.
func (s *EmailNotificationSettings) RecordDeliverySuccess(ctx context.Context) error {
	return recordDeliverySuccess(ctx, s, s.FailureCount)
}

// Updating clears the failure streak when the settings change.
func (s *EmailNotificationSettings) Updating(_ context.Context, values db.Values) error {
	resetFailureCountOnSettingsChange(values)

	return nil
}

// SmtpServerNameOrDefault returns the name of the SMTP server in use.
func (s *EmailNotificationSettings) SmtpServerNameOrDefault() string {
	if s.SmtpServerName == nil || strings.TrimSpace(*s.SmtpServerName) == "" {
		return DefaultSMTPServerName
	}

	return *s.SmtpServerName
}

// SavedSmtpServers returns the SMTP servers saved besides the one in use.
func (s *EmailNotificationSettings) SavedSmtpServers() []SmtpServer {
	if s.SmtpServers == nil {
		return nil
	}

	return slices.Clone(s.SmtpServers.Value)
}

// KeepActiveSmtpServer adds the server in use to the saved list, so new values
// can replace it. A server without a host is not worth keeping.
func (s *EmailNotificationSettings) KeepActiveSmtpServer() {
	if s.SmtpHost == nil || strings.TrimSpace(s.SmtpHost.Value) == "" {
		return
	}

	server := SmtpServer{
		ID:              str.UUID(),
		Name:            s.SmtpServerNameOrDefault(),
		SmtpFromAddress: smtpPlainValue(s.SmtpFromAddress),
		SmtpFromName:    smtpPlainValue(s.SmtpFromName),
		SmtpHost:        smtpPlainValue(s.SmtpHost),
		SmtpPort:        s.SmtpPort,
		SmtpEncryption:  s.SmtpEncryption,
		SmtpUsername:    smtpPlainValue(s.SmtpUsername),
		SmtpPassword:    smtpPlainValue(s.SmtpPassword),
		SmtpTimeout:     s.SmtpTimeout,
		SmtpEhloDomain:  s.SmtpEhloDomain,
	}
	s.SmtpServers = smtpEncryptedServers(append(s.SavedSmtpServers(), server))
}

// SwitchToSmtpServer uses the saved server with the given ID, keeping the
// server in use in the saved list.
func (s *EmailNotificationSettings) SwitchToSmtpServer(id string) bool {
	servers := s.SavedSmtpServers()
	index := slices.IndexFunc(servers, func(server SmtpServer) bool { return server.ID == id })
	if index < 0 {
		return false
	}

	target := servers[index]
	s.SmtpServers = smtpEncryptedServers(slices.Delete(servers, index, index+1))
	s.KeepActiveSmtpServer()
	s.useSmtpServer(target)

	return true
}

// DeleteActiveSmtpServer drops the server in use and uses the first saved one
// instead.
func (s *EmailNotificationSettings) DeleteActiveSmtpServer() bool {
	servers := s.SavedSmtpServers()
	if len(servers) == 0 {
		return false
	}

	target := servers[0]
	s.SmtpServers = smtpEncryptedServers(slices.Delete(servers, 0, 1))
	s.useSmtpServer(target)

	return true
}

// useSmtpServer copies a saved server onto the smtp_* columns.
func (s *EmailNotificationSettings) useSmtpServer(server SmtpServer) {
	name := server.Name
	s.SmtpServerName = &name
	s.SmtpFromAddress = smtpEncryptedString(server.SmtpFromAddress)
	s.SmtpFromName = smtpEncryptedString(server.SmtpFromName)
	s.SmtpHost = smtpEncryptedString(server.SmtpHost)
	s.SmtpPort = server.SmtpPort
	s.SmtpEncryption = server.SmtpEncryption
	s.SmtpUsername = smtpEncryptedString(server.SmtpUsername)
	s.SmtpPassword = smtpEncryptedString(server.SmtpPassword)
	s.SmtpTimeout = server.SmtpTimeout
	s.SmtpEhloDomain = server.SmtpEhloDomain
}

func smtpPlainValue(value *crypt.Encrypted[string]) *string {
	if value == nil {
		return nil
	}
	plain := value.Value

	return &plain
}

func smtpEncryptedString(value *string) *crypt.Encrypted[string] {
	if value == nil {
		return nil
	}

	return &crypt.Encrypted[string]{Value: *value}
}

func smtpEncryptedServers(servers []SmtpServer) *crypt.Encrypted[[]SmtpServer] {
	return &crypt.Encrypted[[]SmtpServer]{Value: servers}
}
