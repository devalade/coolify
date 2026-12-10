package instancesettings

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/filedownload"
	"app/models"
)

// u20AdvancedRequest is the advanced settings form. The storage fields hold
// "local", "stream", or "s3:<id>", like the PHP listboxes.
type u20AdvancedRequest struct {
	IsRegistrationEnabled               bool    `json:"isRegistrationEnabled"`
	DisableRegistrationWhenOauthEnabled bool    `json:"disableRegistrationWhenOauthEnabled"`
	DoNotTrack                          bool    `json:"doNotTrack"`
	IsDNSValidationEnabled              bool    `json:"isDnsValidationEnabled"`
	CustomDNSServers                    *string `json:"customDnsServers"`
	IsAPIEnabled                        bool    `json:"isApiEnabled"`
	AllowedIPs                          *string `json:"allowedIps"`
	IsSponsorshipPopupEnabled           bool    `json:"isSponsorshipPopupEnabled"`
	DisableTwoStepConfirmation          bool    `json:"disableTwoStepConfirmation"`
	IsPasskeyEnabled                    bool    `json:"isPasskeyEnabled"`
	IsMcpServerEnabled                  bool    `json:"isMcpServerEnabled"`
	WebhookAllowedInternalHosts         *string `json:"webhookAllowedInternalHosts"`
	WebhookAllowLocalhost               bool    `json:"webhookAllowLocalhost"`
	DomainConnectPrivateKey             *string `json:"domainConnectPrivateKey"`
	AvatarStorage                       string  `json:"avatarStorage"`
	ImageCDNURL                         *string `json:"imageCdnUrl"`
	FileDownloadStorage                 string  `json:"fileDownloadStorage"`
	ServerValidationRateLimitSeconds    int32   `json:"serverValidationRateLimitSeconds"`
	ServerValidationMaxFailuresPerIP    int32   `json:"serverValidationMaxFailuresPerIp"`
	ServerValidationMaxFailuresPerTeam  int32   `json:"serverValidationMaxFailuresPerTeam"`
}

// u20EnsureDownloadBucket refuses a bucket that anonymous users can list and
// adds the auto-delete rule to it. The tests replace it to stay off the
// network.
var u20EnsureDownloadBucket = func(ctx context.Context, storage *models.S3Storage) error {
	client := filedownload.HTTPClient(storage)
	if err := filedownload.EnsureBucketIsPrivate(ctx, client, storage); err != nil {
		return err
	}

	return filedownload.EnsureLifecycleRule(ctx, client, storage)
}

// U20Advanced answers GET /settings/advanced.
func U20Advanced(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}

	return u20RenderAdvanced(r, page.settings)
}

func u20RenderAdvanced(r *web.Request, settings *models.InstanceSettings) *web.Response {
	options, err := u20S3Options(r)
	if err != nil {
		return web.Fail(err)
	}

	avatar := "local"
	if settings.AvatarStorageType == "s3" && settings.AvatarS3StorageID != nil && *settings.AvatarS3StorageID != 0 {
		avatar = "s3:" + strconv.FormatInt(*settings.AvatarS3StorageID, 10)
	}
	download := "stream"
	if settings.FileDownloadS3StorageID != nil && *settings.FileDownloadS3StorageID != 0 {
		download = "s3:" + strconv.FormatInt(*settings.FileDownloadS3StorageID, 10)
	}
	hosts := []string{}
	if settings.WebhookAllowedInternalHosts != nil {
		hosts = settings.WebhookAllowedInternalHosts.V
	}

	return inertia.Render("Settings/Advanced", inertia.Props{
		"settings": map[string]any{
			"isRegistrationEnabled":               settings.IsRegistrationEnabled,
			"disableRegistrationWhenOauthEnabled": settings.DisableRegistrationWhenOauthEnabled,
			"doNotTrack":                          settings.DoNotTrack,
			"isDnsValidationEnabled":              settings.IsDNSValidationEnabled,
			"customDnsServers":                    u20Text(settings.CustomDNSServers),
			"isApiEnabled":                        settings.IsAPIEnabled,
			"allowedIps":                          u20Text(settings.AllowedIps),
			"isSponsorshipPopupEnabled":           settings.IsSponsorshipPopupEnabled,
			"disableTwoStepConfirmation":          settings.DisableTwoStepConfirmation,
			"isPasskeyEnabled":                    settings.IsPasskeyEnabled,
			"isMcpServerEnabled":                  settings.IsMcpServerEnabled,
			"webhookAllowedInternalHosts":         strings.Join(hosts, ","),
			"webhookAllowLocalhost":               settings.WebhookAllowLocalhost,
			"domainConnectKeyConfigured":          settings.DomainConnectPrivateKey != nil && settings.DomainConnectPrivateKey.Value != "",
			"avatarStorage":                       avatar,
			"imageCdnUrl":                         u20Text(settings.ImageCdnURL),
			"fileDownloadStorage":                 download,
			"serverValidationRateLimitSeconds":    settings.ServerValidationRateLimitSeconds,
			"serverValidationMaxFailuresPerIp":    settings.ServerValidationMaxFailuresPerIP,
			"serverValidationMaxFailuresPerTeam":  settings.ServerValidationMaxFailuresPerTeam,
		},
		"storageOptions": options,
		"cloud":          u20Cloud(),
		"mcpUrl":         u20URL(r, "/mcp"),
	})
}

// u20S3Options lists the usable S3 storages of the instance, as the avatar
// storage listbox offers them.
func u20S3Options(ctx context.Context) ([]map[string]string, error) {
	storages, err := model.Query[models.S3Storage]().
		WhereEq("team_id", 0).
		WhereEq("type", string(models.BackupStorageS3)).
		WhereEq("is_usable", true).
		OrderBy("name").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the instance S3 storages: %w", err)
	}
	options := make([]map[string]string, 0, len(storages))
	for _, storage := range storages {
		options = append(options, map[string]string{
			"value": "s3:" + strconv.FormatInt(storage.ID, 10),
			"label": storage.Name + " (S3)",
		})
	}

	return options, nil
}

// u20Storage finds the usable instance S3 storage that a listbox value names.
func u20Storage(ctx context.Context, value string) (*models.S3Storage, error) {
	id, err := strconv.ParseInt(strings.TrimPrefix(value, "s3:"), 10, 64)
	if err != nil || value != "s3:"+strconv.FormatInt(id, 10) {
		return nil, nil
	}
	storage, err := model.Query[models.S3Storage]().
		WhereEq("id", id).
		WhereEq("team_id", 0).
		WhereEq("type", string(models.BackupStorageS3)).
		WhereEq("is_usable", true).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load S3 storage %d: %w", id, err)
	}

	return &storage, nil
}

// U20UpdateAdvanced answers PATCH /settings/advanced.
func U20UpdateAdvanced(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	form, err := r.Bind[u20AdvancedRequest]()
	if err != nil {
		return web.Fail(err)
	}
	settings := page.settings
	cloud := u20Cloud()

	var invalid validation.Errors
	dnsServers, dnsInvalid := u20NormalizeDNSServers(u20Text(form.CustomDNSServers))
	if len(dnsInvalid) > 0 {
		invalid.Add("customDnsServers", "The following entries are not valid DNS server IP addresses: "+strings.Join(dnsInvalid, ", "))
	}
	allowedIPs, ipInvalid := u20NormalizeAllowedIPs(u20Text(form.AllowedIPs))
	if len(ipInvalid) > 0 {
		invalid.Add("allowedIps", "The following entries are not valid IP addresses or CIDR notations: "+strings.Join(ipInvalid, ", "))
	}
	hosts, hostsInvalid := u20NormalizeWebhookHosts(u20Text(form.WebhookAllowedInternalHosts))
	if len(hostsInvalid) > 0 {
		invalid.Add("webhookAllowedInternalHosts", "Invalid webhook internal allowlist entries: "+strings.Join(hostsInvalid, ", "))
	}
	cdn := strings.TrimSpace(u20Text(form.ImageCDNURL))
	if cdn != "" && (utf8.RuneCountInString(cdn) > 255 || !u20ValidURL(cdn)) {
		invalid.Add("imageCdnUrl", "The image cdn url field must be a valid URL.")
	}
	if cloud {
		u20Range(&invalid, "serverValidationRateLimitSeconds", form.ServerValidationRateLimitSeconds, 60, 86400)
		u20Range(&invalid, "serverValidationMaxFailuresPerIp", form.ServerValidationMaxFailuresPerIP, 1, 1000)
		u20Range(&invalid, "serverValidationMaxFailuresPerTeam", form.ServerValidationMaxFailuresPerTeam, 1, 10000)
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	change := newU20Change()
	change.bool("is_registration_enabled", settings.IsRegistrationEnabled, form.IsRegistrationEnabled)
	change.bool("disable_registration_when_oauth_enabled", settings.DisableRegistrationWhenOauthEnabled, form.DisableRegistrationWhenOauthEnabled)
	change.bool("do_not_track", settings.DoNotTrack, form.DoNotTrack)
	change.bool("is_dns_validation_enabled", settings.IsDNSValidationEnabled, form.IsDNSValidationEnabled)
	change.text("custom_dns_servers", settings.CustomDNSServers, dnsServers)
	change.bool("is_api_enabled", settings.IsAPIEnabled, form.IsAPIEnabled)
	change.text("allowed_ips", settings.AllowedIps, allowedIPs)
	change.bool("is_sponsorship_popup_enabled", settings.IsSponsorshipPopupEnabled, form.IsSponsorshipPopupEnabled)
	change.bool("disable_two_step_confirmation", settings.DisableTwoStepConfirmation, form.DisableTwoStepConfirmation)
	change.bool("is_passkey_enabled", settings.IsPasskeyEnabled, form.IsPasskeyEnabled)
	change.bool("is_mcp_server_enabled", settings.IsMcpServerEnabled, form.IsMcpServerEnabled)
	change.bool("webhook_allow_localhost", settings.WebhookAllowLocalhost, form.WebhookAllowLocalhost)
	change.text("image_cdn_url", settings.ImageCdnURL, strings.TrimRight(cdn, "/"))

	current := []string{}
	if settings.WebhookAllowedInternalHosts != nil {
		current = settings.WebhookAllowedInternalHosts.V
	}
	if !slices.Equal(current, hosts) {
		change.add("webhook_allowed_internal_hosts", db.NewJSON(hosts))
	}

	if cloud {
		change.int("server_validation_rate_limit_seconds", settings.ServerValidationRateLimitSeconds, form.ServerValidationRateLimitSeconds)
		change.int("server_validation_max_failures_per_ip", settings.ServerValidationMaxFailuresPerIP, form.ServerValidationMaxFailuresPerIP)
		change.int("server_validation_max_failures_per_team", settings.ServerValidationMaxFailuresPerTeam, form.ServerValidationMaxFailuresPerTeam)
		if key := u20Text(form.DomainConnectPrivateKey); strings.TrimSpace(key) != "" {
			normalized := u20NormalizePEM(key)
			change.secret("domain_connect_private_key", settings.DomainConnectPrivateKey, &normalized)
		}
	}

	if message := u20StorageChanges(r, settings, &form, change); message != "" {
		return web.InvalidErrors(validation.Errors{{Field: "avatarStorage", Messages: []string{message}}})
	}

	if err := change.save(r, settings, "ui.instance.settings.updated", "advanced"); err != nil {
		return web.Fail(fmt.Errorf("save the advanced instance settings: %w", err))
	}
	u20Toast(r, "success", "Settings updated!")

	return web.Back()
}

// u20StorageChanges applies the avatar and file download storage choices. It
// returns the message of the first choice that cannot be used.
func u20StorageChanges(r *web.Request, settings *models.InstanceSettings, form *u20AdvancedRequest, change *u20Change) string {
	if form.AvatarStorage == "" || form.AvatarStorage == "local" {
		if settings.AvatarStorageType != "local" {
			change.add("avatar_storage_type", "local")
		}
		if settings.AvatarS3StorageID != nil {
			change.add("avatar_s3_storage_id", nil)
		}
	} else {
		storage, err := u20Storage(r, form.AvatarStorage)
		if err != nil || storage == nil {
			return "The selected avatar storage is not available."
		}
		if settings.AvatarStorageType != "s3" {
			change.add("avatar_storage_type", "s3")
		}
		if settings.AvatarS3StorageID == nil || *settings.AvatarS3StorageID != storage.ID {
			change.add("avatar_s3_storage_id", storage.ID)
		}
	}

	if form.FileDownloadStorage == "" || form.FileDownloadStorage == "stream" {
		if settings.FileDownloadS3StorageID != nil {
			change.add("file_download_s3_storage_id", nil)
		}

		return ""
	}
	storage, err := u20Storage(r, form.FileDownloadStorage)
	if err != nil || storage == nil {
		return "The selected file download storage is not available."
	}
	if settings.FileDownloadS3StorageID != nil && *settings.FileDownloadS3StorageID == storage.ID {
		return ""
	}
	if err := u20EnsureDownloadBucket(r, storage); err != nil {
		return err.Error()
	}
	change.add("file_download_s3_storage_id", storage.ID)

	return ""
}

// U20ClearDomainConnectKey answers POST /settings/advanced/domain-connect/clear.
func U20ClearDomainConnectKey(r *web.Request) *web.Response {
	page, failure := u20Load(r)
	if failure != nil {
		return failure
	}
	if !u20Cloud() {
		return web.Back()
	}

	change := newU20Change()
	if page.settings.DomainConnectPrivateKey != nil {
		change.add("domain_connect_private_key", nil)
	}
	if err := change.save(r, page.settings, "ui.instance.settings.updated", "advanced"); err != nil {
		return web.Fail(fmt.Errorf("remove the Domain Connect private key: %w", err))
	}
	u20Toast(r, "success", "Domain Connect private key removed.")

	return web.Back()
}

func u20Range(invalid *validation.Errors, field string, value, low, high int32) {
	if value < low || value > high {
		invalid.Add(field, fmt.Sprintf("The value must be between %d and %d.", low, high))
	}
}

func u20NormalizePEM(key string) string {
	key = strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(key), "\r\n", "\n"), "\r", "\n")
	if !strings.Contains(key, "\n") && strings.Contains(key, `\n`) {
		key = strings.ReplaceAll(key, `\n`, "\n")
	}

	return key
}

// u20NormalizeDNSServers is ValidDnsServers plus the cleanup of the PHP form:
// trimmed, lower case, unique, without a trailing comma.
func u20NormalizeDNSServers(value string) (string, []string) {
	var invalid, kept []string
	for entry := range strings.SplitSeq(strings.TrimSuffix(strings.TrimSpace(value), ","), ",") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if net.ParseIP(entry) == nil {
			invalid = append(invalid, entry)

			continue
		}
		if !slices.Contains(kept, entry) {
			kept = append(kept, entry)
		}
	}

	return strings.Join(kept, ","), invalid
}

// u20NormalizeAllowedIPs checks the allowlist of the API as ValidIpOrCidr and
// the submit method do, then drops entries that a wider entry already covers.
// An entry of 0.0.0.0 allows every source and skips the checks.
func u20NormalizeAllowedIPs(value string) (string, []string) {
	value = strings.TrimSuffix(strings.TrimSpace(value), ",")
	if value == "" {
		return "", nil
	}

	entries := []string{}
	for entry := range strings.SplitSeq(value, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			entries = append(entries, entry)
		}
	}
	if slices.Contains(entries, "0.0.0.0") {
		return value, nil
	}

	var invalid []string
	valid := []string{}
	for _, entry := range entries {
		if strings.HasPrefix(entry, "0.0.0.0") {
			valid = append(valid, entry)

			continue
		}
		if _, ok := u20ParseIPOrCIDR(entry); !ok {
			invalid = append(invalid, entry)

			continue
		}
		valid = append(valid, entry)
	}
	if len(invalid) > 0 {
		return "", invalid
	}

	return strings.Join(u20DeduplicateAllowlist(valid), ","), nil
}

// u20ParseIPOrCIDR parses an address or an address with a mask.
func u20ParseIPOrCIDR(entry string) (netip.Prefix, bool) {
	if address, mask, found := strings.Cut(entry, "/"); found {
		parsed, err := netip.ParseAddr(address)
		bits, bitsErr := strconv.Atoi(mask)
		if err != nil || bitsErr != nil || bits < 0 || bits > parsed.BitLen() {
			return netip.Prefix{}, false
		}

		return netip.PrefixFrom(parsed, bits), true
	}
	parsed, err := netip.ParseAddr(entry)
	if err != nil {
		return netip.Prefix{}, false
	}

	return netip.PrefixFrom(parsed, parsed.BitLen()), true
}

// u20DeduplicateAllowlist is deduplicateAllowlist(): an entry is dropped when
// another entry with a mask that is not longer covers its address.
func u20DeduplicateAllowlist(entries []string) []string {
	if len(entries) <= 1 {
		return entries
	}
	prefixes := make([]netip.Prefix, len(entries))
	for index, entry := range entries {
		prefixes[index], _ = u20ParseIPOrCIDR(entry)
	}
	redundant := make([]bool, len(entries))
	for i := range entries {
		if redundant[i] {
			continue
		}
		for j := range entries {
			if i == j || redundant[j] || prefixes[j].Bits() < prefixes[i].Bits() {
				continue
			}
			if prefixes[i].Contains(prefixes[j].Addr()) {
				redundant[j] = true
			}
		}
	}

	kept := make([]string, 0, len(entries))
	for index, entry := range entries {
		if !redundant[index] {
			kept = append(kept, entry)
		}
	}

	return kept
}

var u20HostnameLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?$`)

// u20NormalizeWebhookHosts splits the allowlist of outbound targets at commas
// and line breaks, lowers it, and returns the entries that are neither an IP,
// a CIDR range, nor a host name.
func u20NormalizeWebhookHosts(value string) ([]string, []string) {
	hosts := []string{}
	var invalid []string
	for _, entry := range strings.FieldsFunc(value, func(c rune) bool { return c == ',' || c == '\r' || c == '\n' }) {
		entry = strings.TrimRight(strings.ToLower(strings.TrimSpace(entry)), ".")
		if entry == "" || slices.Contains(hosts, entry) {
			continue
		}
		hosts = append(hosts, entry)
		if _, ok := u20ParseIPOrCIDR(entry); !ok && !u20IsHostname(entry) {
			invalid = append(invalid, entry)
		}
	}

	return hosts, invalid
}

func u20IsHostname(value string) bool {
	if len(value) > 253 {
		return false
	}
	for label := range strings.SplitSeq(value, ".") {
		if len(label) == 0 || len(label) > 63 || !u20HostnameLabel.MatchString(label) {
			return false
		}
	}

	return true
}
