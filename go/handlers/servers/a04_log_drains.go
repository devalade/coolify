package servers

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// a04LogDrainFields are the settings a PATCH /servers/{uuid}/log-drains accepts.
var a04LogDrainFields = []string{
	"is_logdrain_newrelic_enabled",
	"logdrain_newrelic_license_key",
	"logdrain_newrelic_base_uri",
	"is_logdrain_axiom_enabled",
	"logdrain_axiom_dataset_name",
	"logdrain_axiom_api_key",
	"logdrain_axiom_domain",
	"is_logdrain_custom_enabled",
	"logdrain_custom_config",
	"logdrain_custom_config_parser",
	"is_logdrain_cloudwatch_enabled",
	"logdrain_cloudwatch_region",
	"logdrain_cloudwatch_group",
	"logdrain_cloudwatch_stream_prefix",
}

var (
	a04LogDrainKeyPattern      = regexp.MustCompile(`^[a-zA-Z0-9_\-\.]+$`)
	a04CloudwatchRegionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d+$`)
	a04CloudwatchGroupPattern  = regexp.MustCompile(`^[.\-_/#A-Za-z0-9]{1,512}$`)
	a04CloudwatchPrefixPattern = regexp.MustCompile(`^[A-Za-z0-9_\-./#]*$`)
	a04FluentBitSectionPattern = regexp.MustCompile(`^\[\s*([A-Za-z_]+)\s*\]$`)
	a04FluentBitKeyPattern     = regexp.MustCompile(`^[a-z_][a-z0-9_.\-]*$`)
	a04FluentBitPluginPattern  = regexp.MustCompile(`^[a-z0-9_]+$`)
	a04LineBreakPattern        = regexp.MustCompile(`\r\n|\r|\n`)
	a04WhitespacePattern       = regexp.MustCompile(`\s+`)
	a04HostnameLabelPattern    = regexp.MustCompile(`^[a-z0-9-]+$`)
)

// a04LogDrainPayload is ServerLogDrainsController::transform().
func a04LogDrainPayload(ctx context.Context, settings *models.ServerSetting) map[string]any {
	payload := map[string]any{
		"is_logdrain_newrelic_enabled":      settings.IsLogdrainNewrelicEnabled,
		"logdrain_newrelic_base_uri":        settings.LogdrainNewrelicBaseURI,
		"is_logdrain_axiom_enabled":         settings.IsLogdrainAxiomEnabled,
		"logdrain_axiom_dataset_name":       settings.LogdrainAxiomDatasetName,
		"logdrain_axiom_domain":             settings.LogdrainAxiomDomain,
		"is_logdrain_custom_enabled":        settings.IsLogdrainCustomEnabled,
		"is_logdrain_cloudwatch_enabled":    settings.IsLogdrainCloudwatchEnabled,
		"logdrain_cloudwatch_region":        settings.LogdrainCloudwatchRegion,
		"logdrain_cloudwatch_group":         settings.LogdrainCloudwatchGroup,
		"logdrain_cloudwatch_stream_prefix": settings.LogdrainCloudwatchStreamPrefix,
	}

	if a04CanReadSensitive(ctx) {
		payload["logdrain_newrelic_license_key"] = settings.LogdrainNewrelicLicenseKey
		payload["logdrain_axiom_api_key"] = settings.LogdrainAxiomAPIKey
		payload["logdrain_custom_config"] = a04EncryptedValue(settings.LogdrainCustomConfig)
		payload["logdrain_custom_config_parser"] = settings.LogdrainCustomConfigParser
	}

	return payload
}

// ShowLogDrains answers GET /api/v1/servers/{uuid}/log-drains.
func ShowLogDrains(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}
	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a04LogDrainPayload(r.Context(), settings))
}

// UpdateLogDrains answers PATCH /api/v1/servers/{uuid}/log-drains.
func UpdateLogDrains(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	errors := a04LogDrainErrors(input)
	a03RejectUnknownFields(errors, input, a04LogDrainFields)
	if errors.any() {
		return errors.response()
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	// The conditional checks read the submitted values, so they run on a copy;
	// model.Update compares each column with the loaded row and would skip a
	// value assigned to the model first.
	working := *settings
	values, err := a04ApplyLogDrainInput(&working, input)
	if err != nil {
		return web.Fail(err)
	}

	// Conditional required fields when a drain type is enabled, as the Livewire
	// component checks them.
	if working.IsLogdrainNewrelicEnabled {
		conditional := a03Errors{}
		if !a04Filled(working.LogdrainNewrelicLicenseKey) {
			conditional.add("logdrain_newrelic_license_key", "The New Relic license key is required when New Relic log drain is enabled.")
		}
		if !a04Filled(working.LogdrainNewrelicBaseURI) {
			conditional.add("logdrain_newrelic_base_uri", "The New Relic base URI is required when New Relic log drain is enabled.")
		}
		if conditional.any() {
			return conditional.response()
		}
	}
	if working.IsLogdrainAxiomEnabled {
		conditional := a03Errors{}
		if !a04Filled(working.LogdrainAxiomDatasetName) {
			conditional.add("logdrain_axiom_dataset_name", "The Axiom dataset name is required when Axiom log drain is enabled.")
		}
		if !a04Filled(working.LogdrainAxiomAPIKey) {
			conditional.add("logdrain_axiom_api_key", "The Axiom API key is required when Axiom log drain is enabled.")
		}
		if conditional.any() {
			return conditional.response()
		}
	}
	if working.IsLogdrainCustomEnabled && !(working.LogdrainCustomConfig != nil && a04Filled(&working.LogdrainCustomConfig.Value)) {
		return a03Errors{"logdrain_custom_config": {"The custom log drain config is required when custom log drain is enabled."}}.response()
	}
	if working.IsLogdrainCloudwatchEnabled {
		if working.IsLogdrainNewrelicEnabled || working.IsLogdrainAxiomEnabled || working.IsLogdrainCustomEnabled {
			return a03Errors{"is_logdrain_cloudwatch_enabled": {"Amazon CloudWatch Logs cannot be enabled together with another log drain."}}.response()
		}
		conditional := a03Errors{}
		if !a04Filled(working.LogdrainCloudwatchRegion) {
			conditional.add("logdrain_cloudwatch_region", "The CloudWatch region is required when Amazon CloudWatch Logs is enabled.")
		}
		if !a04Filled(working.LogdrainCloudwatchGroup) {
			conditional.add("logdrain_cloudwatch_group", "The CloudWatch log group is required when Amazon CloudWatch Logs is enabled.")
		}
		if conditional.any() {
			return conditional.response()
		}
	}

	if err := a04ApplySettings(r.Context(), settings, values); err != nil {
		return web.Fail(err)
	}

	// StartLogDrain or StopLogDrain runs on the queue for a reachable server,
	// as task E-17 ports it.
	fresh, err := a04Reload(r.Context(), teamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}
	freshSettings, err := a04Settings(r.Context(), fresh)
	if err != nil {
		return web.Fail(err)
	}

	changed := make([]string, 0, len(input))
	for _, field := range a04LogDrainFields {
		if a04Has(input, field) {
			changed = append(changed, field)
		}
	}
	audit.LogRequest(r, "api.server.log_drains.updated", map[string]any{
		"team_id":        teamID,
		"server_uuid":    server.UUID,
		"server_name":    server.Name,
		"changed_fields": changed,
	}, "")

	return web.JSON(a04LogDrainPayload(r.Context(), freshSettings))
}

// a04ApplyLogDrainInput writes the submitted fields on the settings row in
// memory and returns the columns to persist.
func a04ApplyLogDrainInput(working *models.ServerSetting, input map[string]any) (db.Values, error) {
	values := db.Values{}

	for _, field := range a04LogDrainFields {
		if !a04Has(input, field) {
			continue
		}
		raw := input[field]
		switch field {
		case "is_logdrain_newrelic_enabled":
			working.IsLogdrainNewrelicEnabled = a04TruthyInput(input, field)
			values[field] = working.IsLogdrainNewrelicEnabled
		case "is_logdrain_axiom_enabled":
			working.IsLogdrainAxiomEnabled = a04TruthyInput(input, field)
			values[field] = working.IsLogdrainAxiomEnabled
		case "is_logdrain_custom_enabled":
			working.IsLogdrainCustomEnabled = a04TruthyInput(input, field)
			values[field] = working.IsLogdrainCustomEnabled
		case "is_logdrain_cloudwatch_enabled":
			working.IsLogdrainCloudwatchEnabled = a04TruthyInput(input, field)
			values[field] = working.IsLogdrainCloudwatchEnabled
		case "logdrain_custom_config":
			if raw == nil {
				working.LogdrainCustomConfig = nil
				values[field] = nil
				continue
			}
			text, ok := raw.(string)
			if !ok {
				return nil, fmt.Errorf("logdrain_custom_config is not a string")
			}
			working.LogdrainCustomConfig = &crypt.Encrypted[string]{Value: text}
			values[field] = working.LogdrainCustomConfig
		default:
			optional := a04OptionalInput(raw)
			a04SetLogDrainString(working, field, optional)
			values[field] = optional
		}
	}

	return values, nil
}

// a04OptionalInput turns an input value into the nullable string the column
// holds.
func a04OptionalInput(raw any) *string {
	text, ok := raw.(string)
	if !ok {
		return nil
	}

	return &text
}

// a04SetLogDrainString puts a nullable string in the matching settings field.
func a04SetLogDrainString(settings *models.ServerSetting, field string, value *string) {
	switch field {
	case "logdrain_newrelic_license_key":
		settings.LogdrainNewrelicLicenseKey = value
	case "logdrain_newrelic_base_uri":
		settings.LogdrainNewrelicBaseURI = value
	case "logdrain_axiom_dataset_name":
		settings.LogdrainAxiomDatasetName = value
	case "logdrain_axiom_api_key":
		settings.LogdrainAxiomAPIKey = value
	case "logdrain_axiom_domain":
		settings.LogdrainAxiomDomain = value
	case "logdrain_custom_config_parser":
		settings.LogdrainCustomConfigParser = value
	case "logdrain_cloudwatch_region":
		settings.LogdrainCloudwatchRegion = value
	case "logdrain_cloudwatch_group":
		settings.LogdrainCloudwatchGroup = value
	case "logdrain_cloudwatch_stream_prefix":
		settings.LogdrainCloudwatchStreamPrefix = value
	}
}

// a04LogDrainErrors applies the validator rules of the update endpoint.
func a04LogDrainErrors(input map[string]any) a03Errors {
	errors := a03Errors{}

	for _, field := range []string{"is_logdrain_newrelic_enabled", "is_logdrain_axiom_enabled", "is_logdrain_custom_enabled", "is_logdrain_cloudwatch_enabled"} {
		a03ValidateBooleanField(errors, input, field)
	}

	if value, ok := a04NullableString(errors, input, "logdrain_newrelic_license_key"); ok && a04Has(input, "logdrain_newrelic_license_key") && input["logdrain_newrelic_license_key"] != nil {
		a04RegexRule(errors, "logdrain_newrelic_license_key", value, a04LogDrainKeyPattern.MatchString(value))
	}
	if value, ok := a04NullableString(errors, input, "logdrain_newrelic_base_uri"); ok && a04Has(input, "logdrain_newrelic_base_uri") && input["logdrain_newrelic_base_uri"] != nil {
		if !a04ValidURL(value) {
			errors.add("logdrain_newrelic_base_uri", "The logdrain newrelic base uri field must be a valid URL.")
		}
	}
	if value, ok := a04NullableString(errors, input, "logdrain_axiom_dataset_name"); ok && a04Has(input, "logdrain_axiom_dataset_name") && input["logdrain_axiom_dataset_name"] != nil {
		a04RegexRule(errors, "logdrain_axiom_dataset_name", value, a04LogDrainKeyPattern.MatchString(value))
	}
	if value, ok := a04NullableString(errors, input, "logdrain_axiom_api_key"); ok && a04Has(input, "logdrain_axiom_api_key") && input["logdrain_axiom_api_key"] != nil {
		a04RegexRule(errors, "logdrain_axiom_api_key", value, a04LogDrainKeyPattern.MatchString(value))
	}
	if value, ok := a04NullableString(errors, input, "logdrain_axiom_domain"); ok && a04Has(input, "logdrain_axiom_domain") && input["logdrain_axiom_domain"] != nil {
		a04ValidateHostname(errors, "logdrain_axiom_domain", value)
	}
	if value, ok := a04NullableString(errors, input, "logdrain_custom_config"); ok && a04Has(input, "logdrain_custom_config") && input["logdrain_custom_config"] != nil {
		a04ValidateFluentBitConfig(errors, "logdrain_custom_config", value, false)
	}
	if value, ok := a04NullableString(errors, input, "logdrain_custom_config_parser"); ok && a04Has(input, "logdrain_custom_config_parser") && input["logdrain_custom_config_parser"] != nil {
		a04ValidateFluentBitConfig(errors, "logdrain_custom_config_parser", value, true)
	}
	if value, ok := a04NullableString(errors, input, "logdrain_cloudwatch_region"); ok && a04Has(input, "logdrain_cloudwatch_region") && input["logdrain_cloudwatch_region"] != nil {
		a04MaxRule(errors, "logdrain_cloudwatch_region", value, 64)
		a04RegexRule(errors, "logdrain_cloudwatch_region", value, a04CloudwatchRegionPattern.MatchString(value))
	}
	if value, ok := a04NullableString(errors, input, "logdrain_cloudwatch_group"); ok && a04Has(input, "logdrain_cloudwatch_group") && input["logdrain_cloudwatch_group"] != nil {
		a04RegexRule(errors, "logdrain_cloudwatch_group", value, a04CloudwatchGroupPattern.MatchString(value))
	}
	if value, ok := a04NullableString(errors, input, "logdrain_cloudwatch_stream_prefix"); ok && a04Has(input, "logdrain_cloudwatch_stream_prefix") && input["logdrain_cloudwatch_stream_prefix"] != nil {
		a04MaxRule(errors, "logdrain_cloudwatch_stream_prefix", value, 256)
		a04RegexRule(errors, "logdrain_cloudwatch_stream_prefix", value, a04CloudwatchPrefixPattern.MatchString(value))
	}

	return errors
}

// a04ValidURL is Laravel's url rule: an absolute URL with a scheme and a host.
func a04ValidURL(value string) bool {
	parsed, err := url.Parse(value)

	return err == nil && parsed.Scheme != "" && parsed.Host != ""
}

// a04ValidateHostname ports ValidHostname.
func a04ValidateHostname(errors a03Errors, field, value string) {
	label := strings.ReplaceAll(field, "_", " ")
	if value == "" {
		return
	}
	hostname := strings.TrimSpace(value)
	if len(hostname) > 253 {
		errors.add(field, "The "+label+" must not exceed 253 characters.")

		return
	}
	for _, char := range hostname {
		if char < 0x20 || char == 0x7f {
			errors.add(field, "The "+label+" contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed.")

			return
		}
	}
	for _, char := range ";|&$`(){}<>\n\r\x00\"'\\!*?[]~^:#@%=+, " {
		if strings.ContainsRune(hostname, char) {
			errors.add(field, "The "+label+" contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed.")

			return
		}
	}
	hostname = strings.ToLower(hostname)
	if strings.HasPrefix(hostname, ".") || strings.HasSuffix(hostname, ".") {
		errors.add(field, "The "+label+" cannot start or end with a dot.")

		return
	}
	if strings.Contains(hostname, "..") {
		errors.add(field, "The "+label+" cannot contain consecutive dots.")

		return
	}
	for _, part := range strings.Split(hostname, ".") {
		if len(part) < 1 || len(part) > 63 {
			errors.add(field, "The "+label+" contains an invalid label. Each segment must be 1-63 characters.")

			return
		}
		if strings.HasPrefix(part, "-") || strings.HasSuffix(part, "-") {
			errors.add(field, "The "+label+" contains an invalid label. Labels cannot start or end with a hyphen.")

			return
		}
		if !a04HostnameLabelPattern.MatchString(part) {
			errors.add(field, "The "+label+" contains invalid characters. Only letters (a-z, A-Z), numbers (0-9), hyphens (-), and dots (.) are allowed.")

			return
		}
	}
}

// a04ValidateFluentBitConfig ports ValidFluentBitConfig::check().
func a04ValidateFluentBitConfig(errors a03Errors, field, value string, parsersOnly bool) {
	label := strings.ReplaceAll(field, "_", " ")
	if strings.TrimSpace(value) == "" {
		return
	}

	configSections := []string{"SERVICE", "INPUT", "FILTER", "OUTPUT", "PARSER", "MULTILINE_PARSER"}
	parserSections := []string{"PARSER", "MULTILINE_PARSER"}
	pluginSections := []string{"INPUT", "FILTER", "OUTPUT"}
	deniedPlugins := []string{"lua", "wasm", "exec", "exec_wasi", "file"}

	allowed := configSections
	if parsersOnly {
		allowed = parserSections
	}

	section := ""
	hasForwardInput := false
	for index, rawLine := range a04LineBreakPattern.Split(value, -1) {
		line := strings.TrimSpace(rawLine)
		number := index + 1
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "@") {
			directive := strings.ToLower(strings.Fields(line)[0])
			if parsersOnly || directive != "@set" {
				errors.add(field, fmt.Sprintf("The %s is not allowed: line %d uses the %s directive.", label, number, directive))

				return
			}

			continue
		}
		if strings.HasPrefix(line, "[") {
			match := a04FluentBitSectionPattern.FindStringSubmatch(line)
			if match == nil {
				errors.add(field, fmt.Sprintf("The %s is not allowed: line %d is not a valid section header.", label, number))

				return
			}
			section = strings.ToUpper(match[1])
			if !a04Contains(allowed, section) {
				errors.add(field, fmt.Sprintf("The %s is not allowed: line %d uses the [%s] section. Allowed sections: %s.", label, number, section, strings.Join(allowed, ", ")))

				return
			}

			continue
		}
		if section == "" {
			errors.add(field, fmt.Sprintf("The %s is not allowed: line %d is outside a section.", label, number))

			return
		}

		parts := a04WhitespacePattern.Split(line, 2)
		key := strings.ToLower(parts[0])
		if !a04FluentBitKeyPattern.MatchString(key) {
			errors.add(field, fmt.Sprintf("The %s is not allowed: line %d has an invalid key.", label, number))

			return
		}
		if key == "plugins_file" {
			errors.add(field, fmt.Sprintf("The %s is not allowed: line %d uses the %s key.", label, number, key))

			return
		}
		if key == "name" && a04Contains(pluginSections, section) {
			pluginValue := ""
			if len(parts) > 1 {
				pluginValue = parts[1]
			}
			plugin := strings.ToLower(strings.SplitN(strings.TrimSpace(pluginValue), "://", 2)[0])
			if !a04FluentBitPluginPattern.MatchString(plugin) {
				errors.add(field, fmt.Sprintf("The %s is not allowed: line %d must name a plugin literally.", label, number))

				return
			}
			if a04Contains(deniedPlugins, plugin) {
				errors.add(field, fmt.Sprintf("The %s is not allowed: line %d uses the %s plugin.", label, number, plugin))

				return
			}
			hasForwardInput = hasForwardInput || (section == "INPUT" && plugin == "forward")
		}
	}

	if !parsersOnly && !hasForwardInput {
		errors.add(field, fmt.Sprintf("The %s is not allowed: it has no [INPUT] section with \"Name forward\". Containers send their logs to this input on port 24224.", label))
	}
}

func a04Contains(values []string, value string) bool {
	for _, current := range values {
		if current == value {
			return true
		}
	}

	return false
}

// a04EncryptedValue returns the plain value of an encrypted column.
func a04EncryptedValue(value *crypt.Encrypted[string]) any {
	if value == nil {
		return nil
	}

	return value.Value
}
