package models

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/numeric"
)

// ServerRole is what a server hosts: deployments, builds, or both.
type ServerRole string

const (
	ServerRoleDeployment ServerRole = "deployment"
	ServerRoleBuild      ServerRole = "build"
	ServerRoleBoth       ServerRole = "both"
)

// CanBuild reports whether a server with this role builds applications.
func (r ServerRole) CanBuild() bool {
	return r != ServerRoleDeployment
}

// CanDeploy reports whether a server with this role hosts resources.
func (r ServerRole) CanDeploy() bool {
	return r != ServerRoleBuild
}

// TrafficIPMode is how Sentinel stores client IPs for its traffic breakdown.
type TrafficIPMode string

const (
	TrafficIPModeFull       TrafficIPMode = "full"
	TrafficIPModeAnonymized TrafficIPMode = "anonymized"
	TrafficIPModeOff        TrafficIPMode = "off"
)

// ServerSettingResolverNone turns the Traefik certificate resolver off for a
// resource or server.
const ServerSettingResolverNone = "none"

// ServerSetting is the settings row of a server: its reachability, roles,
// proxy and Sentinel flags, and the encrypted log drain credentials.
type ServerSetting struct {
	ID                                       int64                    `json:"id"`
	IsSwarmManager                           bool                     `json:"is_swarm_manager" db:",default"`
	IsJumpServer                             bool                     `json:"is_jump_server" db:",default"`
	IsBuildServer                            bool                     `json:"is_build_server" db:",default"`
	IsReachable                              bool                     `json:"is_reachable" db:",default"`
	IsUsable                                 bool                     `json:"is_usable" db:",default"`
	ServerID                                 int64                    `json:"server_id"`
	CreatedAt                                *time.Time               `json:"created_at"`
	UpdatedAt                                *time.Time               `json:"updated_at"`
	WildcardDomain                           *string                  `json:"wildcard_domain"`
	IsCloudflareTunnel                       bool                     `json:"is_cloudflare_tunnel" db:",default"`
	IsLogdrainNewrelicEnabled                bool                     `json:"is_logdrain_newrelic_enabled" db:",default"`
	LogdrainNewrelicLicenseKey               *string                  `json:"logdrain_newrelic_license_key"`
	LogdrainNewrelicBaseURI                  *string                  `json:"logdrain_newrelic_base_uri"`
	IsLogdrainAxiomEnabled                   bool                     `json:"is_logdrain_axiom_enabled" db:",default"`
	LogdrainAxiomDatasetName                 *string                  `json:"logdrain_axiom_dataset_name"`
	LogdrainAxiomAPIKey                      *string                  `json:"logdrain_axiom_api_key"`
	IsSwarmWorker                            bool                     `json:"is_swarm_worker" db:",default"`
	IsLogdrainCustomEnabled                  bool                     `json:"is_logdrain_custom_enabled" db:",default"`
	LogdrainCustomConfig                     *crypt.Encrypted[string] `json:"-"`
	LogdrainCustomConfigParser               *string                  `json:"logdrain_custom_config_parser"`
	ConcurrentBuilds                         int32                    `json:"concurrent_builds" db:",default"`
	DynamicTimeout                           int32                    `json:"dynamic_timeout" db:",default"`
	ForceDisabled                            bool                     `json:"force_disabled" db:",default"`
	IsMetricsEnabled                         bool                     `json:"is_metrics_enabled" db:",default"`
	GenerateExactLabels                      bool                     `json:"generate_exact_labels" db:",default"`
	ForceDockerCleanup                       bool                     `json:"force_docker_cleanup" db:",default"`
	DockerCleanupFrequency                   string                   `json:"docker_cleanup_frequency" db:",default"`
	DockerCleanupThreshold                   int32                    `json:"docker_cleanup_threshold" db:",default"`
	ServerTimezone                           string                   `json:"server_timezone" db:",default"`
	DeleteUnusedVolumes                      bool                     `json:"delete_unused_volumes" db:",default"`
	DeleteUnusedNetworks                     bool                     `json:"delete_unused_networks" db:",default"`
	IsSentinelEnabled                        bool                     `json:"is_sentinel_enabled" db:",default"`
	SentinelToken                            *crypt.Encrypted[string] `json:"-"`
	SentinelMetricsRefreshRateSeconds        int32                    `json:"sentinel_metrics_refresh_rate_seconds" db:",default"`
	SentinelMetricsHistoryDays               int32                    `json:"sentinel_metrics_history_days" db:",default"`
	SentinelPushIntervalSeconds              int32                    `json:"sentinel_push_interval_seconds" db:",default"`
	SentinelCustomURL                        *string                  `json:"sentinel_custom_url"`
	ServerDiskUsageNotificationThreshold     int32                    `json:"server_disk_usage_notification_threshold" db:",default"`
	IsSentinelDebugEnabled                   bool                     `json:"is_sentinel_debug_enabled" db:",default"`
	ServerDiskUsageCheckFrequency            string                   `json:"server_disk_usage_check_frequency" db:",default"`
	IsTerminalEnabled                        bool                     `json:"is_terminal_enabled" db:",default"`
	DeploymentQueueLimit                     int32                    `json:"deployment_queue_limit" db:",default"`
	DisableApplicationImageRetention         bool                     `json:"disable_application_image_retention" db:",default"`
	ConnectionTimeout                        int32                    `json:"connection_timeout" db:",default"`
	IsTrafficAnalyticsEnabled                bool                     `json:"is_traffic_analytics_enabled" db:",default"`
	GeoipMaxmindLicenseKey                   *crypt.Encrypted[string] `json:"-"`
	TrafficTopn                              int32                    `json:"traffic_topn" db:",default"`
	TrafficSampleThreshold                   int32                    `json:"traffic_sample_threshold" db:",default"`
	TrafficRetention1hDays                   int32                    `json:"traffic_retention_1h_days" db:"traffic_retention_1h_days,default"`
	TrafficRetention1dDays                   int32                    `json:"traffic_retention_1d_days" db:"traffic_retention_1d_days,default"`
	IsGeoipEnabled                           bool                     `json:"is_geoip_enabled" db:",default"`
	GeoipRefreshDays                         int32                    `json:"geoip_refresh_days" db:",default"`
	DockerVersion                            *string                  `json:"docker_version"`
	DockerVersionCheckedAt                   *time.Time               `json:"docker_version_checked_at"`
	ComposeVersion                           *string                  `json:"compose_version"`
	ComposeVersionCheckedAt                  *time.Time               `json:"compose_version_checked_at"`
	BackupCompressionCPUPercentage           int16                    `json:"backup_compression_cpu_percentage" db:",default"`
	ServerRole                               *ServerRole              `json:"server_role" db:"server_role,default"`
	IsLogdrainCloudwatchEnabled              bool                     `json:"is_logdrain_cloudwatch_enabled" db:",default"`
	LogdrainCloudwatchRegion                 *string                  `json:"logdrain_cloudwatch_region"`
	LogdrainCloudwatchGroup                  *string                  `json:"logdrain_cloudwatch_group"`
	LogdrainCloudwatchStreamPrefix           *string                  `json:"logdrain_cloudwatch_stream_prefix"`
	ServerDiskUsageNotificationIntervalHours int32                    `json:"server_disk_usage_notification_interval_hours" db:",default"`
	TrafficIPMode                            TrafficIPMode            `json:"traffic_ip_mode" db:"traffic_ip_mode,default"`
	CloudflareTunnelID                       *string                  `json:"cloudflare_tunnel_id"`
	CloudflareTunnelAccountID                *string                  `json:"cloudflare_tunnel_account_id"`
	CloudflareTunnelIntegrationTokenID       *int64                   `json:"cloudflare_tunnel_integration_token_id"`
	TraefikCertificateResolver               *string                  `json:"traefik_certificate_resolver" db:",default"`
	PatchCheckFrequency                      *string                  `json:"patch_check_frequency"`
	PatchCheckResult                         *db.JSON[map[string]any] `json:"patch_check_result"`
	PatchCheckError                          *string                  `json:"patch_check_error"`
	PatchCheckedAt                           *time.Time               `json:"patch_checked_at"`
	IsAutoSecurityUpdatesEnabled             bool                     `json:"is_auto_security_updates_enabled" db:",default"`
	AutoSecurityUpdatesTime                  string                   `json:"auto_security_updates_time" db:",default"`
	LogdrainAxiomDomain                      *string                  `json:"logdrain_axiom_domain" db:",default"`
	IsImageScanEnabled                       bool                     `json:"is_image_scan_enabled" db:",default"`
	ImageCandidateScansToday                 int32                    `json:"image_candidate_scans_today" db:",default"`
	ImageCandidateScansDate                  *date.Date               `json:"image_candidate_scans_date"`
	SSHHostKey                               *string                  `json:"ssh_host_key"`
	SSHHostKeySource                         *string                  `json:"ssh_host_key_source"`
	SSHHostKeyTrustedAt                      *time.Time               `json:"ssh_host_key_trusted_at"`
	SSHHostKeyPending                        *string                  `json:"ssh_host_key_pending"`
	IsSSHHostKeyCheckDisabled                bool                     `json:"is_ssh_host_key_check_disabled" db:",default"`
	IsSSHHostKeyCheckEnforced                bool                     `json:"is_ssh_host_key_check_enforced" db:",default"`
	ImageScanMemoryMb                        int32                    `json:"image_scan_memory_mb" db:",default"`
	ImageScanSyftTimeout                     int32                    `json:"image_scan_syft_timeout" db:",default"`
	ImageScanGrypeTimeout                    int32                    `json:"image_scan_grype_timeout" db:",default"`
	ImageScanCPUs                            numeric.Decimal          `json:"image_scan_cpus" db:"image_scan_cpus,default"`
	PublicIpv4                               *string                  `json:"public_ipv4"`
	PublicIpv6                               *string                  `json:"public_ipv6"`

	Server *Server `json:"server,omitzero" model:"belongs_to"`
}

var (
	validSentinelToken = regexp.MustCompile(`\A[a-zA-Z0-9._\-+=\/]+\z`)
	sshHostKeyType     = regexp.MustCompile(`^(ssh-(ed25519|rsa|dss)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com)$`)
)

// Creating gives the row the Sentinel token and URL that a new settings row
// carries, as the PHP model does before its first insert.
func (s *ServerSetting) Creating(ctx context.Context) error {
	if s.SentinelToken == nil || s.SentinelToken.Value == "" {
		if err := s.GenerateSentinelToken(ctx); err != nil {
			return fmt.Errorf("generate the sentinel token of server %d: %w", s.ServerID, err)
		}
	}
	if s.SentinelCustomURL == nil || *s.SentinelCustomURL == "" {
		if _, err := s.GenerateSentinelURL(ctx); err != nil {
			return fmt.Errorf("generate the sentinel URL of server %d: %w", s.ServerID, err)
		}
	}

	return nil
}

// Updating normalizes the public addresses that DNS records point to.
func (s *ServerSetting) Updating(_ context.Context, values db.Values) error {
	for _, column := range []string{"public_ipv4", "public_ipv6"} {
		if address, ok := values[column].(string); ok {
			if address == "" {
				values[column] = nil
				continue
			}
			values[column] = NormalizeServerIP(address)
		}
	}

	return nil
}

// EffectiveServerRole returns the stored role, falling back to the legacy
// is_build_server flag when the role is null.
func (s *ServerSetting) EffectiveServerRole() ServerRole {
	if s.ServerRole != nil {
		return *s.ServerRole
	}
	if s.IsBuildServer {
		return ServerRoleBuild
	}

	return ServerRoleBoth
}

// IsValidSentinelToken reports whether a token can be interpolated into the
// Sentinel shell command without escaping.
func IsValidSentinelToken(token string) bool {
	return validSentinelToken.MatchString(token)
}

// HasValidSentinelToken reports whether the decrypted token of the settings
// row can be interpolated into the Sentinel shell command.
func (s *ServerSetting) HasValidSentinelToken() bool {
	return s.SentinelToken != nil && IsValidSentinelToken(s.SentinelToken.Value)
}

// GenerateSentinelToken sets the token that the Sentinel container of the
// server presents: an encrypted payload that names the server.
func (s *ServerSetting) GenerateSentinelToken(ctx context.Context) error {
	server, err := model.Find[Server](ctx, s.ServerID)
	if err != nil {
		return fmt.Errorf("load server %d: %w", s.ServerID, err)
	}

	payload, err := json.Marshal(map[string]string{"server_uuid": server.UUID})
	if err != nil {
		return fmt.Errorf("encode the sentinel token of server %d: %w", s.ServerID, err)
	}
	token, err := crypt.EncryptString(ctx, string(payload))
	if err != nil {
		return err
	}
	s.SentinelToken = &crypt.Encrypted[string]{Value: token}

	return nil
}

// GenerateSentinelURL sets the URL that the Sentinel container of the server
// pushes metrics to. The localhost server reaches Coolify on the coolify
// network; a remote server uses the instance URL or its public address.
func (s *ServerSetting) GenerateSentinelURL(ctx context.Context) (*string, error) {
	server, err := model.Find[Server](ctx, s.ServerID)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", s.ServerID, err)
	}

	var domain *string
	if server.IsLocalhost() {
		local := "http://coolify:8080"
		domain = &local
	} else {
		settings, err := InstanceSettingsFor(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the instance settings: %w", err)
		}
		domain = InstanceSentinelURL(settings.FQDN, settings.PublicIpv4, settings.PublicIpv6)
	}

	s.SentinelCustomURL = domain

	return domain, nil
}

// InstanceSentinelURL returns the URL that the instance gives a remote server
// to push to: its FQDN, or the public address on port 8000.
func InstanceSentinelURL(fqdn, publicIPv4, publicIPv6 *string) *string {
	switch {
	case fqdn != nil && *fqdn != "":
		return fqdn
	case publicIPv4 != nil && *publicIPv4 != "":
		url := "http://" + *publicIPv4 + ":8000"
		return &url
	case publicIPv6 != nil && *publicIPv6 != "":
		url := "http://" + hostForURL(*publicIPv6) + ":8000"
		return &url
	}

	return nil
}

// FollowInstanceURLChange moves the servers that use the generated Sentinel URL
// to the new instance URL. Servers with a custom URL keep it.
func FollowInstanceURLChange(ctx context.Context, oldURL, newURL *string) (int64, error) {
	if oldURL == nil || newURL == nil || *oldURL == "" || *newURL == "" || *oldURL == *newURL {
		return 0, nil
	}

	return db.Table("server_settings").
		Where("sentinel_custom_url", "=", *oldURL).
		Where("server_id", "!=", 0).
		Update(ctx, db.Values{"sentinel_custom_url": *newURL, "updated_at": date.Now(ctx)})
}

// PatchStatus is the summary of the saved patch check of a server, or nil when
// the server was never checked. Results saved before security and reboot
// detection count as 0 and false.
type PatchStatus struct {
	Updates        int
	Security       int
	RebootRequired bool
	Error          *string
	CheckedAt      *time.Time
}

// PatchStatus summarizes the last patch check of the server.
func (s *ServerSetting) PatchStatus() *PatchStatus {
	if s.PatchCheckedAt == nil {
		return nil
	}

	result := s.PatchCheckResult
	status := &PatchStatus{CheckedAt: s.PatchCheckedAt}
	if result != nil {
		status.Updates = intValue(result.V["total_updates"])
		status.Security = intValue(result.V["security_updates"])
		reboot, _ := result.V["reboot_required"].(bool)
		status.RebootRequired = reboot
	}
	if s.PatchCheckError != nil && *s.PatchCheckError != "" {
		status.Error = s.PatchCheckError
	}

	return status
}

// ForgetSSHHostKey clears the pinned and pending host key after the address of
// the server changed, so the next connection trusts the key of the new
// address. The caller removes the known_hosts files and writes the audit
// entry.
func (s *ServerSetting) ForgetSSHHostKey(ctx context.Context) error {
	if (s.SSHHostKey == nil || *s.SSHHostKey == "") && (s.SSHHostKeyPending == nil || *s.SSHHostKeyPending == "") {
		return nil
	}

	return model.Update(ctx, s, db.Values{
		"ssh_host_key":            nil,
		"ssh_host_key_source":     nil,
		"ssh_host_key_trusted_at": nil,
		"ssh_host_key_pending":    nil,
	})
}

// NormalizeSSHHostKeys reads public key lines ("type base64 [comment]") or
// known_hosts lines ("host type base64") and returns them as "type base64"
// lines, or nil when there is no valid key.
func NormalizeSSHHostKeys(input *string) *string {
	if input == nil {
		return nil
	}

	var keys []string
	seen := map[string]bool{}
	for _, line := range strings.FieldsFunc(*input, func(r rune) bool { return r == '\n' || r == '\r' }) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") || strings.HasPrefix(fields[0], "@") {
			continue
		}
		if !sshHostKeyType.MatchString(fields[0]) {
			fields = fields[1:]
		}
		if len(fields) < 2 {
			continue
		}
		keyType, blob := fields[0], fields[1]
		if !sshHostKeyType.MatchString(keyType) || sshKeyBlobType(blob) != keyType {
			continue
		}
		key := keyType + " " + blob
		if seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}

	if len(keys) == 0 {
		return nil
	}
	joined := strings.Join(keys, "\n")

	return &joined
}

// SSHHostKeyFingerprints returns the SHA256 fingerprints of host key lines, in
// the format that `ssh-keygen -lf` shows.
func SSHHostKeyFingerprints(keys *string) []string {
	if keys == nil || *keys == "" {
		return nil
	}

	fingerprints := make([]string, 0, strings.Count(*keys, "\n")+1)
	for _, line := range strings.Split(*keys, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		keyType, blob, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(blob)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(decoded)
		fingerprints = append(fingerprints, "SHA256:"+base64.RawStdEncoding.EncodeToString(sum[:])+" ("+keyType+")")
	}

	return fingerprints
}

// sshKeyBlobType returns the key type that the first field of an SSH public
// key blob holds.
func sshKeyBlobType(blob string) string {
	decoded, err := base64.StdEncoding.DecodeString(blob)
	if err != nil || len(decoded) < 4 {
		return ""
	}
	length := binary.BigEndian.Uint32(decoded[:4])
	if uint64(len(decoded)) < 4+uint64(length) {
		return ""
	}

	return string(decoded[4 : 4+length])
}

// hostForURL brackets an IPv6 address, so that its colons are not read as a
// port.
func hostForURL(host string) string {
	if address, err := netip.ParseAddr(host); err == nil && address.Is6() {
		return "[" + address.String() + "]"
	}

	return host
}

// intValue reads a JSON number as an int.
func intValue(value any) int {
	switch value := value.(type) {
	case float64:
		return int(value)
	case int:
		return value
	case int64:
		return int(value)
	case json.Number:
		if parsed, err := value.Int64(); err == nil {
			return int(parsed)
		}
	}

	return 0
}
