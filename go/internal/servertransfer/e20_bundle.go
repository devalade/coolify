package servertransfer

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"app/internal/domains"
	"app/internal/serverchecks"
)

// BundleSchemaVersion is the schema version that the exporter writes and the
// importer accepts.
const BundleSchemaVersion = 1

// BundleIDPattern matches every uuid, *_uuid and *_uuids value in a bundle.
// Coolify ids are random lowercase letters and digits, or RFC 4122 UUIDs. The
// ids reach file paths and local shell commands, so the pattern is narrow.
var BundleIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// MaxBundleItems is the most items a bundle can have for each list key, summed
// over the whole bundle.
var MaxBundleItems = map[string]int{
	"projects":                      1000,
	"environments":                  5000,
	"applications":                  5000,
	"databases":                     5000,
	"services":                      2000,
	"previews":                      10000,
	"environment_variables":         50000,
	"environment_variables_preview": 50000,
	"shared_environment_variables":  20000,
	"persistent_storages":           20000,
	"file_storages":                 20000,
	"scheduled_tasks":               10000,
	"scheduled_backups":             10000,
	"volume_backups":                10000,
	"tags":                          20000,
	"resource_links":                10000,
	"destinations":                  1000,
	"private_keys":                  1000,
	"github_apps":                   1000,
	"gitlab_apps":                   1000,
	"gitea_apps":                    1000,
	"s3_storages":                   1000,
	"cloud_provider_tokens":         1000,
	"integration_tokens":            1000,
	"dns_zones":                     1000,
	"managed_dns_records":           10000,
	"ssl_certificates":              10000,
	"image_scan_policies":           10000,
	"image_scan_ignores":            20000,
	"warnings":                      1000,
	"post_transfer_checklist":       1000,
}

// BundleValidation is the result of ValidateBundle.
type BundleValidation struct {
	Valid    bool
	Errors   []string
	Warnings []string
}

// BundleOptions carries the instance facts that the bundle checks depend on.
type BundleOptions struct {
	// InstanceVersion is the version of the instance that imports the bundle.
	InstanceVersion string
	// SettingsURL is the absolute URL of the allowed-internal-targets setting.
	// It appears in the message that rejects a local or private endpoint.
	SettingsURL string
	// AllowPrivateNetworks permits private, CGNAT and unique local addresses and
	// internal host names. Loopback, link-local and reserved targets stay blocked.
	AllowPrivateNetworks bool
	// AllowLocalhost permits 127.0.0.0/8 and ::1. The instance setting defaults to false.
	AllowLocalhost bool
	// TrustedHosts are host names that may resolve to a private address.
	TrustedHosts []string
	// AllowedAddresses are the addresses and CIDR ranges of the instance allowlist (webhook_allowed_internal_hosts).
	AllowedAddresses []string
	// ResolveHost returns the addresses of a host name. When it is nil, only
	// localhost resolves, as in the rule without a resolver.
	ResolveHost func(string) []string
}

// WrapBundle adds the schema version, Coolify version, export time and export id
// to an export payload. A payload value wins over the default.
func WrapBundle(payload map[string]any, coolifyVersion string, exportedAt time.Time, exportID string) map[string]any {
	bundle := map[string]any{
		"schema_version":  BundleSchemaVersion,
		"coolify_version": coolifyVersion,
		"exported_at":     exportedAt.Format("2006-01-02T15:04:05-07:00"),
		"export_id":       exportID,
	}
	for key, value := range payload {
		bundle[key] = value
	}

	return bundle
}

// ValidateBundle checks a bundle before the importer writes anything.
func ValidateBundle(bundle map[string]any, opts BundleOptions) BundleValidation {
	errors := []string{}
	warnings := []string{}

	schemaVersion, hasSchemaVersion := bundle["schema_version"]
	switch {
	case !hasSchemaVersion:
		errors = append(errors, "Missing schema_version.")
	case e20ToInt(schemaVersion) != BundleSchemaVersion:
		errors = append(errors, fmt.Sprintf("Unsupported schema_version %v. Expected %d.", schemaVersion, BundleSchemaVersion))
	}

	bundleVersion, ok := e20Get(bundle, "coolify_version").(string)
	if !ok || bundleVersion == "" {
		errors = append(errors, "Missing coolify_version. Export the server again with Coolify "+opts.InstanceVersion+" or newer.")
	} else if e20VersionCompare(bundleVersion, opts.InstanceVersion) > 0 {
		errors = append(errors, fmt.Sprintf("This bundle was exported from Coolify %s. Upgrade this instance (Coolify %s) to %s or newer before you import it.", bundleVersion, opts.InstanceVersion, bundleVersion))
	}

	exportID, ok := bundle["export_id"].(string)
	if !ok || exportID == "" {
		errors = append(errors, "Missing export_id.")
	}

	server, serverIsMap := e20Map(bundle["server"])
	if !serverIsMap {
		errors = append(errors, "Missing server payload.")
	} else {
		for _, field := range []string{"uuid", "name", "ip", "port", "user"} {
			if _, present := server[field]; !present {
				errors = append(errors, "Missing server."+field+".")
			}
		}
	}

	privateKey, keyIsMap := e20Map(bundle["private_key"])
	if !keyIsMap {
		errors = append(errors, "Missing private_key payload.")
	} else if e20Blank(e20Get(privateKey, "private_key")) {
		errors = append(errors, "Missing private_key.private_key material.")
	}

	destinations, destinationsAreList := e20List(bundle["destinations"])
	if !destinationsAreList {
		errors = append(errors, "Missing destinations array.")
	} else if len(destinations) == 0 {
		warnings = append(warnings, "Bundle has no destinations; a default destination will be used.")
	}

	if _, ok := e20List(bundle["projects"]); !ok {
		errors = append(errors, "Missing projects array.")
	}

	errors = append(errors, BundleContentErrors(bundle, opts)...)

	return BundleValidation{Valid: len(errors) == 0, Errors: errors, Warnings: warnings}
}

// BundleContentErrors checks the values of a bundle: ids, list sizes, and the
// values that reach local shell commands or the Compose file.
func BundleContentErrors(bundle map[string]any, opts BundleOptions) []string {
	errors := []string{}
	counts := map[string]int{}
	e20Walk(bundle, "", &errors, counts)

	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if count := counts[key]; count > MaxBundleItems[key] {
			errors = append(errors, fmt.Sprintf("The bundle has %d %s. A bundle can have at most %d %s.", count, key, MaxBundleItems[key], key))
		}
	}

	// Stop before the field checks: a bundle with a bad id or too many items is not imported.
	if len(errors) != 0 {
		return errors
	}

	for i, destination := range e20Items(e20Get(bundle, "destinations")) {
		errors = e20Check(errors, fmt.Sprintf("destinations.%d.network", i), e20Get(destination, "network"),
			e20Rules{string: true, maxLen: 255, regex: e20DockerNetworkPattern})
	}

	gitSourceURL := func(attribute string, value any) {
		if text, ok := value.(string); ok && !domains.IsValidDomainURL(text) {
			errors = append(errors, "The "+attribute+" must use the http or https scheme.")
		}
	}
	for _, key := range []string{"github_apps", "gitlab_apps", "gitea_apps"} {
		for i, source := range e20Items(e20Get(bundle, key)) {
			for _, field := range []string{"html_url", "api_url"} {
				attribute := fmt.Sprintf("%s.%d.%s", key, i, field)
				value := e20Get(source, field)
				errors = e20ValidateValue(errors, attribute, value, e20Rules{string: true, url: true})
				gitSourceURL(attribute, value)
			}
		}
	}

	// A bundle comes from another instance, so a backup storage endpoint gets the
	// same check as a storage made through this instance's API.
	for i, storage := range e20Items(e20Get(bundle, "s3_storages")) {
		storageType, _ := storage["type"].(string)
		schemes := e20EndpointSchemes(storageType)
		errors = append(errors, e20S3EndpointErrors(i, e20Get(storage, "endpoint"), schemes, opts)...)
		if storageType != "sftp" && storageType != "ftps" && storageType != "webdav" {
			bucket := e20Get(storage, "bucket")
			if !e20ValidS3BucketName(bucket) {
				attribute := fmt.Sprintf("s3_storages.%d", i)
				if _, present := storage["bucket"]; !present || bucket == nil || bucket == "" {
					errors = append(errors, attribute+": The bucket field is required.")
				} else {
					errors = append(errors, attribute+": The bucket must be a valid S3 bucket name: 3-63 letters, numbers, dots, or hyphens; start and end with a letter or number; no consecutive dots, dot-hyphen pairs, or IP address format.")
				}
			}
		}
	}

	for i, certificate := range e20Items(e20Get(bundle, "ssl_certificates")) {
		at := fmt.Sprintf("ssl_certificates.%d", i)
		e20CheckPath(&errors, at+".configuration_dir", e20Get(certificate, "configuration_dir"))
		e20CheckPath(&errors, at+".mount_path", e20Get(certificate, "mount_path"))

		commonName := e20Get(certificate, "common_name")
		commonNameText, isText := commonName.(string)
		alternativeNames := e20Get(certificate, "subject_alternative_names")
		isCA := e20Truthy(e20Get(certificate, "is_ca_certificate"))
		switch {
		case commonName != nil && commonName != "" && !e20ValidCommonName(commonName):
			errors = append(errors, "The "+at+".common_name is not a valid certificate name.")
		case isText && commonNameText != "" && !isCA && !e20ValidSubjectAlternativeName("DNS:"+commonNameText):
			errors = append(errors, "The "+at+".common_name must be a valid DNS name for a server certificate.")
		}

		if alternativeNames == nil {
			continue
		}
		names, isList := e20List(alternativeNames)
		if !isList {
			errors = append(errors, "The "+at+".subject_alternative_names must be a list.")

			continue
		}
		for n, name := range names {
			if !e20ValidSubjectAlternativeName(name) {
				errors = append(errors, fmt.Sprintf("The %s.subject_alternative_names.%d is not a valid subject alternative name.", at, n))
			}
		}
	}

	for i, backup := range e20Items(e20Get(bundle, "volume_backups")) {
		e20CheckCron(&errors, fmt.Sprintf("volume_backups.%d.frequency", i), e20Get(backup, "frequency"))
	}

	for p, project := range e20Items(e20Get(bundle, "projects")) {
		for e, environment := range e20Items(e20Get(project, "environments")) {
			at := fmt.Sprintf("projects.%d.environments.%d", p, e)

			for a, application := range e20Items(e20Get(environment, "applications")) {
				appAt := fmt.Sprintf("%s.applications.%d", at, a)
				e20CheckDomains(&errors, appAt+".fqdn", e20Get(application, "attributes.fqdn"))
				e20CheckComposeDomains(&errors, appAt+".docker_compose_domains", e20Get(application, "attributes.docker_compose_domains"))
				e20CheckStorages(&errors, appAt, application)
				e20CheckScheduledTasks(&errors, appAt, application)
				for r, preview := range e20Items(e20Get(application, "previews")) {
					previewAt := fmt.Sprintf("%s.previews.%d", appAt, r)
					e20CheckDomains(&errors, previewAt+".fqdn", e20Get(preview, "fqdn"))
					e20CheckComposeDomains(&errors, previewAt+".docker_compose_domains", e20Get(preview, "docker_compose_domains"))
					e20CheckStorages(&errors, previewAt, preview)
				}
			}

			for d, database := range e20Items(e20Get(environment, "databases")) {
				dbAt := fmt.Sprintf("%s.databases.%d", at, d)
				attributes, _ := e20Map(e20Get(database, "attributes"))
				e20CheckDatabasePorts(&errors, dbAt, attributes)
				e20CheckStorages(&errors, dbAt, database)
				e20CheckScheduledBackups(&errors, dbAt, database)
			}

			for s, service := range e20Items(e20Get(environment, "services")) {
				serviceAt := fmt.Sprintf("%s.services.%d", at, s)
				e20CheckScheduledTasks(&errors, serviceAt, service)
				for a, application := range e20Items(e20Get(service, "applications")) {
					appAt := fmt.Sprintf("%s.applications.%d", serviceAt, a)
					fqdn := e20Get(application, "attributes.fqdn")
					if _, present := e20Lookup(application, "attributes.fqdn"); !present {
						fqdn = e20Get(application, "fqdn")
					}
					e20CheckDomains(&errors, appAt+".fqdn", fqdn)
					e20CheckStorages(&errors, appAt, application)
				}
				for d, database := range e20Items(e20Get(service, "databases")) {
					dbAt := fmt.Sprintf("%s.databases.%d", serviceAt, d)
					e20CheckStorages(&errors, dbAt, database)
					e20CheckScheduledBackups(&errors, dbAt, database)
				}
			}
		}
	}

	return errors
}

// e20Walk checks every id and counts the items of every list key.
func e20Walk(node any, path string, errors *[]string, counts map[string]int) {
	object, isObject := e20Map(node)
	if !isObject {
		items, isList := e20List(node)
		if !isList {
			return
		}
		for i, item := range items {
			e20Walk(item, fmt.Sprintf("%s.%d", path, i), errors, counts)
		}

		return
	}

	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := object[key]
		at := key
		if path != "" {
			at = path + "." + key
		}

		if key == "uuid" || strings.HasSuffix(key, "_uuid") {
			e20CheckID(errors, at, value)
		} else if strings.HasSuffix(key, "_uuids") {
			ids, isList := e20List(value)
			if !isList {
				ids = []any{value}
			}
			for i, id := range ids {
				e20CheckID(errors, fmt.Sprintf("%s.%d", at, i), id)
			}

			continue
		}

		if _, tracked := MaxBundleItems[key]; tracked {
			if list, isList := e20List(value); isList {
				counts[key] += len(list)
			} else if nested, isObject := e20Map(value); isObject {
				total := 0
				for _, entry := range nested {
					if list, isList := e20List(entry); isList {
						total += len(list)
					}
				}
				counts[key] += total
			}
		}

		e20Walk(value, at, errors, counts)
	}
}

func e20CheckID(errors *[]string, at string, value any) {
	if value == nil || value == "" {
		return
	}
	text, ok := value.(string)
	if !ok || !BundleIDPattern.MatchString(text) {
		*errors = append(*errors, at+" is not a valid id. An id may only contain letters, digits, hyphens, and underscores (at most 64 characters).")
	}
}

// e20Rules is the subset of Laravel validation rules that the bundle uses.
type e20Rules struct {
	required bool
	string   bool
	url      bool
	integer  bool
	maxLen   int
	rangeMin int
	rangeMax int
	hasRange bool
	regex    *regexp.Regexp
}

func e20Check(errors []string, attribute string, value any, rules e20Rules) []string {
	return e20ValidateValue(errors, attribute, value, rules)
}

func e20ValidateValue(errors []string, attribute string, value any, rules e20Rules) []string {
	if rules.required && e20Blank(value) {
		errors = append(errors, "The "+attribute+" field is required.")
	}
	if !e20RuleRuns(value) {
		return errors
	}

	if rules.string {
		if _, ok := value.(string); !ok {
			errors = append(errors, "The "+attribute+" field must be a string.")

			return errors
		}
	}

	if text, ok := value.(string); ok && rules.maxLen > 0 && utf8.RuneCountInString(text) > rules.maxLen {
		errors = append(errors, fmt.Sprintf("The %s field must not be greater than %d characters.", attribute, rules.maxLen))
	}

	if rules.integer && !e20IsInteger(value) {
		errors = append(errors, "The "+attribute+" field must be an integer.")
	}
	if rules.hasRange && e20IsInteger(value) {
		number, _ := e20IntegerValue(value)
		if number < rules.rangeMin || number > rules.rangeMax {
			errors = append(errors, fmt.Sprintf("The %s field must be between %d and %d.", attribute, rules.rangeMin, rules.rangeMax))
		}
	}

	if rules.regex != nil && !rules.regex.MatchString(fmt.Sprint(value)) {
		errors = append(errors, "The "+attribute+" field format is invalid.")
	}

	if rules.url && !e20ValidURL(value) {
		errors = append(errors, "The "+attribute+" field must be a valid URL.")
	}

	return errors
}

// e20RuleRuns mirrors Laravel's isValidatable(): a nil or blank value only runs
// the implicit (required) rules, which the caller has already applied.
func e20RuleRuns(value any) bool {
	if value == nil {
		return false
	}
	if text, ok := value.(string); ok && strings.TrimSpace(text) == "" {
		return false
	}

	return true
}

var e20DockerNetworkPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
var e20ContainerNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
var e20CommonNamePattern = regexp.MustCompile(`^[A-Za-z0-9*_][A-Za-z0-9 ._*-]{0,63}$`)
var e20DNSNamePattern = regexp.MustCompile(`^[A-Za-z0-9*_][A-Za-z0-9._*-]{0,252}$`)
var e20S3BucketPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{1,61}[A-Za-z0-9]$`)
var e20PlainPortMapping = regexp.MustCompile(`^\d+(?:-\d+)?(?:/(?:tcp|udp|sctp))?$`)
var e20PortMappings = regexp.MustCompile(`^(?:(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?` +
	`(?:\d+(?:-\d+)?(?:/(?:tcp|udp|sctp))?)?:` +
	`(?:(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?` +
	`\d+(?:-\d+)?(?:/(?:tcp|udp|sctp))?` +
	`(?:,(?:(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?(?:\d+(?:-\d+)?(?:/(?:tcp|udp|sctp))?)?:(?:(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?\d+(?:-\d+)?(?:/(?:tcp|udp|sctp))?)*$`)

func e20CheckDomains(errors *[]string, at string, value any) {
	for _, message := range domains.ValidateApplicationDomains(value) {
		*errors = append(*errors, at+": "+message)
	}
}

func e20CheckComposeDomains(errors *[]string, at string, value any) {
	decoded := value
	if text, ok := value.(string); ok {
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			return
		}
	}
	services, ok := e20Map(decoded)
	if !ok {
		return
	}
	names := make([]string, 0, len(services))
	for name := range services {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		e20CheckDomains(errors, at+"."+name+".domain", e20Get(services[name], "domain"))
	}
}

func e20CheckPath(errors *[]string, at string, value any) {
	if value == nil || value == "" {
		return
	}
	text, ok := value.(string)
	if !ok {
		*errors = append(*errors, at+" must be a string.")

		return
	}
	if message, forbidden := e20ShellUnsafe(text, at); forbidden {
		*errors = append(*errors, message)
	}
}

var e20ShellCharacters = []struct{ char, description string }{
	{"`", "backtick (command substitution)"},
	{"$(", "command substitution"},
	{"${", "variable substitution with potential command injection"},
	{"|", "pipe operator"},
	{"&", "background/AND operator"},
	{";", "command separator"},
	{"\n", "newline (command separator)"},
	{"\r", "carriage return"},
	{"\t", "tab (token separator)"},
	{">", "output redirection"},
	{"<", "input redirection"},
}

func e20ShellUnsafe(value, context string) (string, bool) {
	for _, entry := range e20ShellCharacters {
		if strings.Contains(value, entry.char) {
			return fmt.Sprintf("Invalid %s: contains forbidden character '%s' (%s). Shell metacharacters are not allowed for security reasons.", context, entry.char, entry.description), true
		}
	}

	return "", false
}

func e20CheckCron(errors *[]string, at string, value any) {
	if value == nil {
		return
	}
	text, ok := value.(string)
	if !ok || !e20ValidCron(text) {
		*errors = append(*errors, at+" is not a valid cron expression or frequency.")
	}
}

func e20CheckStorages(errors *[]string, at string, resource map[string]any) {
	for i, volume := range e20Items(e20Get(resource, "persistent_storages")) {
		e20CheckPath(errors, fmt.Sprintf("%s.persistent_storages.%d.mount_path", at, i), e20Get(volume, "mount_path"))
		e20CheckPath(errors, fmt.Sprintf("%s.persistent_storages.%d.host_path", at, i), e20Get(volume, "host_path"))
	}
	for i, storage := range e20Items(e20Get(resource, "file_storages")) {
		e20CheckPath(errors, fmt.Sprintf("%s.file_storages.%d.fs_path", at, i), e20Get(storage, "fs_path"))
		e20CheckPath(errors, fmt.Sprintf("%s.file_storages.%d.mount_path", at, i), e20Get(storage, "mount_path"))
	}
}

func e20CheckScheduledTasks(errors *[]string, at string, resource map[string]any) {
	for i, task := range e20Items(e20Get(resource, "scheduled_tasks")) {
		taskAt := fmt.Sprintf("%s.scheduled_tasks.%d", at, i)
		commandErrors := e20ValidateValue(nil, taskAt+".command", e20Get(task, "command"), e20Rules{required: true, string: true})
		*errors = append(*errors, commandErrors...)
		containerErrors := e20ValidateValue(nil, taskAt+".container", e20Get(task, "container"), e20Rules{string: true, maxLen: 255, regex: e20ContainerNamePattern})
		*errors = append(*errors, containerErrors...)
		e20CheckCron(errors, taskAt+".frequency", e20Get(task, "frequency"))
		reasonErrors := e20ValidateValue(nil, taskAt+".disabled_reason", e20Get(task, "disabled_reason"), e20Rules{string: true, maxLen: 1000})
		*errors = append(*errors, reasonErrors...)
	}
}

func e20CheckScheduledBackups(errors *[]string, at string, database map[string]any) {
	for i, backup := range e20Items(e20Get(database, "scheduled_backups")) {
		backupAt := fmt.Sprintf("%s.scheduled_backups.%d", at, i)
		e20CheckCron(errors, backupAt+".frequency", e20Get(backup, "frequency"))
		e20CheckPath(errors, backupAt+".databases_to_backup", e20Get(backup, "databases_to_backup"))
	}
}

func e20CheckDatabasePorts(errors *[]string, at string, attributes map[string]any) {
	if value, present := attributes["public_port"]; present {
		*errors = append(*errors, e20ValidateValue(nil, at+".public_port", value, e20Rules{integer: true, hasRange: true, rangeMin: 1, rangeMax: 65535})...)
	}

	value, present := attributes["ports_mappings"]
	if !present || value == nil {
		return
	}
	mappings, ok := value.(string)
	if !ok {
		*errors = append(*errors, at+".ports_mappings must be a string.")

		return
	}
	for _, mapping := range strings.Split(mappings, ",") {
		mapping = strings.Trim(mapping, " \t")
		if mapping == "" || e20PlainPortMapping.MatchString(mapping) || e20PortMappings.MatchString(mapping) {
			continue
		}
		*errors = append(*errors, at+".ports_mappings must be a comma-separated list of port mappings (e.g. 5432:5432,127.0.0.1:8080:80/udp).")

		return
	}
}

func e20EndpointSchemes(storageType string) []string {
	switch storageType {
	case "sftp":
		return []string{"sftp"}
	case "ftps":
		return []string{"ftps"}
	default:
		return []string{"https", "http"}
	}
}

func e20S3EndpointErrors(index int, value any, schemes []string, opts BundleOptions) []string {
	at := fmt.Sprintf("s3_storages.%d", index)
	if e20Blank(value) {
		return []string{at + ": The endpoint field is required."}
	}
	text, ok := value.(string)
	if !ok {
		return []string{at + ": The endpoint must be a string."}
	}
	if utf8.RuneCountInString(text) > 255 {
		return []string{at + ": The endpoint must not be greater than 255 characters."}
	}
	if message := e20SafeWebhookURLMessage(text, schemes, opts); message != "" {
		return []string{at + ": " + message}
	}

	return nil
}

func e20SafeWebhookURLMessage(raw string, schemes []string, opts BundleOptions) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || strings.ContainsAny(raw, " \t\r\n") {
		return "The endpoint must be a valid URL."
	}

	scheme := strings.ToLower(parsed.Scheme)
	allowed := false
	for _, candidate := range schemes {
		if candidate == scheme {
			allowed = true
		}
	}
	if !allowed {
		return "The endpoint must use the " + strings.Join(schemes, " or ") + " scheme."
	}

	host := parsed.Hostname()
	if host == "" {
		return "The endpoint must contain a valid host."
	}
	if strings.HasSuffix(host, ".") {
		return "The endpoint host must not end with a trailing dot."
	}

	host = strings.ToLower(host)
	hostForIP := strings.Trim(host, "[]")
	hostForDNS := strings.TrimSuffix(hostForIP, ".")
	if e20BlockedHostname(hostForDNS, opts) && !e20AllowedHostname(hostForDNS, opts) {
		return e20PrivateTargetMessage(opts)
	}

	if ip := net.ParseIP(hostForIP); ip != nil {
		if !e20AllowedIP(ip, hostForDNS, opts) {
			if e20LinkLocalIP(ip) {
				return "The endpoint must not point to link-local addresses."
			}

			return e20PrivateTargetMessage(opts)
		}

		return ""
	}

	resolved := e20ResolveHost(hostForDNS, opts)
	if len(resolved) == 0 {
		return "The endpoint host could not be resolved."
	}
	for _, address := range resolved {
		ip := net.ParseIP(address)
		if ip == nil {
			continue
		}
		if !e20AllowedIP(ip, hostForDNS, opts) {
			if e20LinkLocalIP(ip) {
				return "The endpoint must not resolve to a link-local address."
			}

			return e20PrivateTargetMessage(opts)
		}
	}

	return ""
}

func e20PrivateTargetMessage(opts BundleOptions) string {
	return "The endpoint points to a local or private address that is not allowed. Configure allowed internal targets: " + opts.SettingsURL
}

func e20BlockedHostname(host string, opts BundleOptions) bool {
	if host == "localhost" {
		return true
	}
	if opts.AllowPrivateNetworks {
		return false
	}

	return strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".cluster.local")
}

func e20AllowedHostname(host string, opts BundleOptions) bool {
	for _, trusted := range opts.TrustedHosts {
		if strings.ToLower(trusted) == host {
			return true
		}
	}

	return false
}

func e20AllowedIP(ip net.IP, host string, opts BundleOptions) bool {
	if e20LinkLocalIP(ip) {
		return false
	}
	if e20PublicIP(ip) {
		return true
	}
	if e20LocalhostIP(ip) {
		return opts.AllowLocalhost && (e20AllowedHostname(host, opts) || e20AllowlistedIP(ip, opts))
	}
	if ip.IsPrivate() {
		return opts.AllowPrivateNetworks || e20AllowedHostname(host, opts) || e20AllowlistedIP(ip, opts)
	}
	if opts.AllowPrivateNetworks && e20IPv4InCIDR(ip, "100.64.0.0/10") {
		return true
	}

	return e20AllowlistedIP(ip, opts)
}

// e20AllowlistedIP is SafeWebhookUrl::isAllowlistedIp: an allowlist entry is an address or a CIDR range.
func e20AllowlistedIP(ip net.IP, opts BundleOptions) bool {
	for _, entry := range opts.AllowedAddresses {
		if strings.Contains(entry, "/") {
			if e20IPv4InCIDR(ip, entry) {
				return true
			}

			continue
		}
		if allowed := net.ParseIP(entry); allowed != nil && allowed.Equal(ip) {
			return true
		}
	}

	return false
}

func e20LinkLocalIP(ip net.IP) bool {
	if ip4 := ip.To4(); ip4 != nil {
		return ip4[0] == 169 && ip4[1] == 254
	}

	return ip[0] == 0xfe && ip[1]&0xc0 == 0x80
}

func e20LocalhostIP(ip net.IP) bool {
	return ip.IsLoopback()
}

func e20PublicIP(ip net.IP) bool {
	if ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4"} {
		if e20IPv4InCIDR(ip, cidr) {
			return false
		}
	}

	return true
}

func e20IPv4InCIDR(ip net.IP, cidr string) bool {
	_, network, err := net.ParseCIDR(cidr)
	if err != nil {
		return false
	}

	return network.Contains(ip)
}

func e20ResolveHost(host string, opts BundleOptions) []string {
	if opts.ResolveHost != nil {
		return opts.ResolveHost(host)
	}
	if host == "localhost" {
		return []string{"127.0.0.1", "::1"}
	}

	return nil
}

func e20ValidS3BucketName(value any) bool {
	text, ok := value.(string)
	if !ok || !e20S3BucketPattern.MatchString(text) {
		return false
	}
	if strings.Contains(text, "..") || strings.Contains(text, ".-") || strings.Contains(text, "-.") {
		return false
	}
	ip := net.ParseIP(text)

	return ip == nil || ip.To4() == nil
}

func e20ValidCommonName(value any) bool {
	text, ok := value.(string)

	return ok && e20CommonNamePattern.MatchString(text)
}

func e20ValidSubjectAlternativeName(value any) bool {
	text, ok := value.(string)
	if !ok || !strings.Contains(text, ":") {
		return false
	}
	parts := strings.SplitN(text, ":", 2)
	switch parts[0] {
	case "DNS":
		return e20DNSNamePattern.MatchString(parts[1])
	case "IP":
		return net.ParseIP(parts[1]) != nil
	default:
		return false
	}
}

// e20ValidCron accepts the named frequencies that the settings store and the
// five-field expressions that the PHP scheduler accepts.
func e20ValidCron(value string) bool {
	if value == "" {
		return false
	}
	if _, ok := serverchecks.ValidCronStrings[value]; ok {
		return true
	}
	if _, err := serverchecks.ParseCron(value); err == nil {
		return true
	}
	if named := e20TranslateCronNames(value); named != value {
		_, err := serverchecks.ParseCron(named)

		return err == nil
	}

	return false
}

var e20CronNames = map[string]string{
	"JAN": "1", "FEB": "2", "MAR": "3", "APR": "4", "MAY": "5", "JUN": "6",
	"JUL": "7", "AUG": "8", "SEP": "9", "OCT": "10", "NOV": "11", "DEC": "12",
	"SUN": "0", "MON": "1", "TUE": "2", "WED": "3", "THU": "4", "FRI": "5", "SAT": "6",
}

func e20TranslateCronNames(expression string) string {
	fields := strings.Fields(expression)
	if len(fields) != 5 {
		return expression
	}
	fields[3] = e20TranslateCronFieldNames(fields[3])
	fields[4] = e20TranslateCronFieldNames(fields[4])

	return strings.Join(fields, " ")
}

func e20TranslateCronFieldNames(field string) string {
	field = strings.ReplaceAll(field, "?", "*")
	for name, number := range e20CronNames {
		field = strings.ReplaceAll(strings.ToUpper(field), name, number)
	}

	return field
}

// e20VersionCompare orders two Coolify versions like PHP's version_compare.
func e20VersionCompare(left, right string) int {
	leftParts := e20VersionParts(left)
	rightParts := e20VersionParts(right)
	for i := 0; i < len(leftParts) || i < len(rightParts); i++ {
		leftPart, rightPart := "", ""
		if i < len(leftParts) {
			leftPart = leftParts[i]
		}
		if i < len(rightParts) {
			rightPart = rightParts[i]
		}
		if comparison := e20CompareVersionPart(leftPart, rightPart); comparison != 0 {
			return comparison
		}
	}

	return 0
}

func e20VersionParts(version string) []string {
	version = strings.NewReplacer("_", ".", "-", ".", "+", ".").Replace(version)
	parts := []string{}
	current := strings.Builder{}
	currentIsDigit := false
	started := false
	for _, char := range version {
		isDigit := char >= '0' && char <= '9'
		if started && char != '.' && isDigit != currentIsDigit {
			parts = append(parts, current.String())
			current.Reset()
		}
		if char == '.' {
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
			started = false

			continue
		}
		current.WriteRune(char)
		currentIsDigit = isDigit
		started = true
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}

	return parts
}

var e20VersionSpecial = map[string]int{"dev": 0, "alpha": 1, "a": 1, "beta": 2, "b": 2, "rc": 3, "#": 4, "pl": 5, "p": 5}

func e20CompareVersionPart(left, right string) int {
	if left == right {
		return 0
	}
	leftNumber, leftIsNumber := e20VersionNumber(left)
	rightNumber, rightIsNumber := e20VersionNumber(right)
	switch {
	case leftIsNumber && rightIsNumber:
		return e20CompareInt(leftNumber, rightNumber)
	case !leftIsNumber && !rightIsNumber:
		leftSpecial, leftKnown := e20VersionSpecial[strings.ToLower(left)]
		rightSpecial, rightKnown := e20VersionSpecial[strings.ToLower(right)]
		if leftKnown && rightKnown {
			return e20CompareInt(leftSpecial, rightSpecial)
		}

		return strings.Compare(left, right)
	case leftIsNumber:
		// A number is greater than a special form such as dev or rc.
		return 1
	default:
		return -1
	}
}

func e20VersionNumber(part string) (int, bool) {
	if part == "" {
		return 0, true
	}
	if value, ok := e20VersionSpecial[strings.ToLower(part)]; ok {
		return value, false
	}
	number, err := strconv.Atoi(part)

	return number, err == nil
}

func e20CompareInt(left, right int) int {
	switch {
	case left < right:
		return -1
	case left > right:
		return 1
	default:
		return 0
	}
}

// e20Get reads a dotted path from maps and lists, like Laravel's data_get.
func e20Get(node any, path string) any {
	if path == "" {
		return node
	}
	current := node
	for _, segment := range strings.Split(path, ".") {
		next, present := e20Lookup(current, segment)
		if !present {
			return nil
		}
		current = next
	}

	return current
}

func e20Lookup(node any, segment string) (any, bool) {
	if object, ok := e20Map(node); ok {
		value, present := object[segment]

		return value, present
	}
	if list, ok := e20List(node); ok {
		index, err := strconv.Atoi(segment)
		if err != nil || index < 0 || index >= len(list) {
			return nil, false
		}

		return list[index], true
	}

	return nil, false
}

func e20Map(value any) (map[string]any, bool) {
	object, ok := value.(map[string]any)

	return object, ok
}

func e20List(value any) ([]any, bool) {
	list, ok := value.([]any)

	return list, ok
}

// e20Items returns the array entries of a bundle key, skipping values that are
// not objects. PHP's array_filter($value, 'is_array') does the same.
func e20Items(value any) []map[string]any {
	list, ok := e20List(value)
	if !ok {
		return nil
	}
	items := make([]map[string]any, 0, len(list))
	for _, entry := range list {
		if object, isObject := e20Map(entry); isObject {
			items = append(items, object)
		}
	}

	return items
}

func e20Blank(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(typed) == ""
	case []any:
		return len(typed) == 0
	case map[string]any:
		return len(typed) == 0
	}

	return false
}

func e20Truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != "" && typed != "0"
	case float64:
		return typed != 0
	case int:
		return typed != 0
	}

	return false
}

func e20ToInt(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case bool:
		if typed {
			return 1
		}

		return 0
	case string:
		number, _ := strconv.Atoi(strings.TrimSpace(typed))

		return number
	}

	return 0
}

func e20IsInteger(value any) bool {
	if _, ok := e20IntegerValue(value); ok {
		return true
	}

	return false
}

func e20IntegerValue(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int64:
		return int(typed), true
	case float64:
		if typed == float64(int(typed)) {
			return int(typed), true
		}
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))

		return number, err == nil
	}

	return 0, false
}

func e20ValidURL(value any) bool {
	text, ok := value.(string)
	if !ok || text == "" || strings.ContainsAny(text, " \t\r\n") {
		return false
	}
	parsed, err := url.Parse(text)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return false
	}
	for _, char := range parsed.Scheme {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '+' || char == '-' || char == '.') {
			return false
		}
	}

	return true
}
