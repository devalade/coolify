package models

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"math/big"
	"net/url"
	"slices"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// InstanceSettings is the singleton settings row of the Coolify instance. Its
// primary key is always 0.
type InstanceSettings struct {
	ID                                  int64                    `json:"id"`
	PublicIpv4                          *string                  `json:"public_ipv4"`
	PublicIpv6                          *string                  `json:"public_ipv6"`
	FQDN                                *string                  `json:"fqdn"`
	PublicPortMin                       int32                    `json:"public_port_min" db:",default"`
	PublicPortMax                       int32                    `json:"public_port_max" db:",default"`
	DoNotTrack                          bool                     `json:"do_not_track" db:",default"`
	IsAutoUpdateEnabled                 bool                     `json:"is_auto_update_enabled" db:",default"`
	IsRegistrationEnabled               bool                     `json:"is_registration_enabled" db:",default"`
	CreatedAt                           *time.Time               `json:"created_at"`
	UpdatedAt                           *time.Time               `json:"updated_at"`
	NextChannel                         bool                     `json:"next_channel" db:",default"`
	SmtpEnabled                         bool                     `json:"smtp_enabled" db:",default"`
	SmtpFromAddress                     *crypt.Encrypted[string] `json:"-"`
	SmtpFromName                        *crypt.Encrypted[string] `json:"-"`
	SmtpRecipients                      *crypt.Encrypted[string] `json:"-"`
	SmtpHost                            *crypt.Encrypted[string] `json:"-"`
	SmtpPort                            *int32                   `json:"smtp_port"`
	SmtpEncryption                      *string                  `json:"smtp_encryption"`
	SmtpUsername                        *crypt.Encrypted[string] `json:"-"`
	SmtpPassword                        *crypt.Encrypted[string] `json:"-"`
	SmtpTimeout                         *int32                   `json:"smtp_timeout"`
	ResendEnabled                       bool                     `json:"resend_enabled" db:",default"`
	ResendAPIKey                        *crypt.Encrypted[string] `json:"-"`
	IsDNSValidationEnabled              bool                     `json:"is_dns_validation_enabled" db:",default"`
	CustomDNSServers                    *string                  `json:"custom_dns_servers" db:",default"`
	InstanceName                        *string                  `json:"instance_name"`
	IsAPIEnabled                        bool                     `json:"is_api_enabled" db:",default"`
	AllowedIps                          *string                  `json:"allowed_ips"`
	AutoUpdateFrequency                 string                   `json:"auto_update_frequency" db:",default"`
	UpdateCheckFrequency                string                   `json:"update_check_frequency" db:",default"`
	NewVersionAvailable                 bool                     `json:"new_version_available" db:",default"`
	InstanceTimezone                    string                   `json:"instance_timezone" db:",default"`
	HelperVersion                       string                   `json:"helper_version" db:",default"`
	DisableTwoStepConfirmation          bool                     `json:"disable_two_step_confirmation" db:",default"`
	IsSponsorshipPopupEnabled           bool                     `json:"is_sponsorship_popup_enabled" db:",default"`
	DevHelperVersion                    *string                  `json:"dev_helper_version"`
	IsWireNavigateEnabled               bool                     `json:"is_wire_navigate_enabled" db:",default"`
	DockerRegistryURL                   string                   `json:"docker_registry_url" db:",default"`
	IsMcpServerEnabled                  bool                     `json:"is_mcp_server_enabled" db:",default"`
	DisableRegistrationWhenOauthEnabled bool                     `json:"disable_registration_when_oauth_enabled" db:",default"`
	WebhookAllowedInternalHosts         *db.JSON[[]string]       `json:"webhook_allowed_internal_hosts"`
	WebhookAllowLocalhost               bool                     `json:"webhook_allow_localhost" db:",default"`
	DomainConnectPrivateKey             *crypt.Encrypted[string] `json:"-"`
	AvatarStorageType                   string                   `json:"avatar_storage_type" db:",default"`
	AvatarS3StorageID                   *int64                   `json:"avatar_s3_storage_id"`
	IsDashboardForceHTTPSEnabled        bool                     `json:"is_dashboard_force_https_enabled" db:",default"`
	SmtpEhloDomain                      *string                  `json:"smtp_ehlo_domain"`
	ImageCdnURL                         *string                  `json:"image_cdn_url"`
	IsBackupBeforeUpdateEnabled         bool                     `json:"is_backup_before_update_enabled" db:",default"`
	IsPasskeyEnabled                    bool                     `json:"is_passkey_enabled" db:",default"`
	FileDownloadS3StorageID             *int64                   `json:"file_download_s3_storage_id"`
	ServerValidationRateLimitSeconds    int32                    `json:"server_validation_rate_limit_seconds" db:",default"`
	ServerValidationMaxFailuresPerIP    int32                    `json:"server_validation_max_failures_per_ip" db:",default"`
	ServerValidationMaxFailuresPerTeam  int32                    `json:"server_validation_max_failures_per_team" db:",default"`
	UpdateChannel                       string                   `json:"update_channel" db:",default"`
	UpdateCustomTag                     *string                  `json:"update_custom_tag"`
	PreviousUpdateChannel               *string                  `json:"previous_update_channel"`
	NotificationFromAddress             *crypt.Encrypted[string] `json:"-"`
	NotificationFromName                *crypt.Encrypted[string] `json:"-"`
	SmtpServerName                      *string                  `json:"smtp_server_name"`
	SmtpServers                         *string                  `json:"smtp_servers"`
	AutoUpdateTargetVersion             *string                  `json:"auto_update_target_version"`
	AutoUpdateStartedAt                 *time.Time               `json:"auto_update_started_at"`
	ResendFromAddress                   *crypt.Encrypted[string] `json:"-"`
	ResendFromName                      *crypt.Encrypted[string] `json:"-"`
}

// InstanceSettingsFor returns the instance's settings row.
func InstanceSettingsFor(ctx context.Context) (*InstanceSettings, error) {
	settings, err := model.Find[InstanceSettings](ctx, 0)
	if err != nil {
		return nil, err
	}

	return &settings, nil
}

// Creating gives the row the values the PHP model sets before its first
// insert: a normalized FQDN and a random daily auto-update minute.
func (s *InstanceSettings) Creating(_ context.Context) error {
	s.FQDN = normalizeFQDN(s.FQDN)
	if s.AutoUpdateFrequency == "" {
		s.AutoUpdateFrequency = RandomAutoUpdateFrequency()
	}

	return nil
}

// Update writes the given columns of the settings row and reloads it. The row
// has key 0, which the model package reserves for unsaved rows, so the write
// goes through the query builder. Encrypted columns take their plain value.
func (s *InstanceSettings) Update(ctx context.Context, values db.Values) error {
	values = maps.Clone(values)
	if fqdn, ok := values["fqdn"].(string); ok {
		values["fqdn"] = normalizeFQDN(&fqdn)
	}
	for column := range encryptedSettingsColumns {
		if plain, ok := values[column].(string); ok {
			ciphertext, err := crypt.EncryptString(ctx, plain)
			if err != nil {
				return fmt.Errorf("encrypt instance settings %s: %w", column, err)
			}
			values[column] = ciphertext
		}
	}
	values["updated_at"] = date.Now(ctx)

	if _, err := db.Table("instance_settings").Where("id", "=", 0).Update(ctx, values); err != nil {
		return fmt.Errorf("update instance settings: %w", err)
	}

	stored, err := model.Find[InstanceSettings](ctx, 0)
	if err != nil {
		return err
	}
	*s = stored

	return nil
}

var encryptedSettingsColumns = map[string]bool{
	"smtp_from_address":          true,
	"smtp_from_name":             true,
	"smtp_recipients":            true,
	"smtp_host":                  true,
	"smtp_username":              true,
	"smtp_password":              true,
	"resend_api_key":             true,
	"resend_from_address":        true,
	"resend_from_name":           true,
	"domain_connect_private_key": true,
	"notification_from_address":  true,
	"notification_from_name":     true,
}

// Updating normalizes an FQDN submitted through db.Values.
func (s *InstanceSettings) Updating(_ context.Context, values db.Values) error {
	if fqdn, ok := values["fqdn"].(string); ok {
		values["fqdn"] = normalizeFQDN(&fqdn)
	}

	return nil
}

// SwitchUpdateChannel moves the instance to channel, keeping the channel it
// left when that channel is more stable than the new one, until the stable
// release of its version is out.
func (s *InstanceSettings) SwitchUpdateChannel(channel string) {
	from := s.UpdateChannel
	s.UpdateChannel = channel
	if channel == from {
		return
	}

	channels := []string{"stable", "preview", "nightly"}
	fromRank := slices.Index(channels, from)
	toRank := slices.Index(channels, channel)
	if fromRank == -1 || toRank == -1 || toRank >= fromRank {
		s.PreviousUpdateChannel = nil
		return
	}

	if followed := s.PreviousUpdateChannel; followed != nil {
		if rank := slices.Index(channels, *followed); rank > fromRank {
			return
		}
	}

	s.PreviousUpdateChannel = &from
}

// TitleDisplayName returns the instance name wrapped in brackets for mail
// subject prefixes, or the empty string when no name is set.
func (s *InstanceSettings) TitleDisplayName() string {
	if s.InstanceName == nil || *s.InstanceName == "" {
		return ""
	}

	return "[" + *s.InstanceName + "]"
}

// RandomAutoUpdateFrequency returns a daily cron entry at a random minute, so
// instances do not all pull images from the registry in the same second.
func RandomAutoUpdateFrequency() string {
	minute, err := rand.Int(rand.Reader, big.NewInt(60))
	if err != nil {
		return "0 0 * * *"
	}

	return fmt.Sprintf("%d 0 * * *", minute.Int64())
}

// normalizeFQDN keeps only the scheme and host of an instance URL, like the
// PHP model's fqdn setter.
func normalizeFQDN(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}

	parsed, err := url.Parse(*value)
	if err != nil {
		return nil
	}
	normalized := parsed.Scheme + "://" + parsed.Host

	return &normalized
}
