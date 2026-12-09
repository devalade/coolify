package applications

import (
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/web"
	"go.yaml.in/yaml/v3"

	"app/internal/domains"
	"app/models"
)

// a08UpdateFields are the body keys PATCH /applications/{uuid} accepts, the
// allowedFields list of the PHP controller plus the settings it applies.
var a08UpdateFields = map[string]bool{}

// a08SettingsFields are the application setting columns the update accepts.
var a08SettingsFields = []string{
	"is_git_submodules_enabled",
	"is_git_lfs_enabled",
	"is_git_shallow_clone_enabled",
	"is_auto_cancel_queued_deployments_enabled",
	"is_auto_cancel_building_deployments_enabled",
	"disable_build_cache",
	"inject_build_args_to_dockerfile",
	"include_source_commit_in_build",
	"include_network_hosts_in_build",
	"is_env_sorting_enabled",
	"redact_all_env_values_in_logs",
	"include_coolify_default_variables",
	"is_pr_deployments_public_enabled",
	"stop_grace_period",
	"rolling_update_drain_seconds",
	"docker_images_to_keep",
	"is_gzip_enabled",
	"is_stripprefix_enabled",
	"is_permanent_redirect_enabled",
	"traefik_certificate_resolver",
	"is_container_label_readonly_enabled",
	"is_raw_compose_deployment_enabled",
	"is_log_drain_enabled",
	"is_gpu_enabled",
	"gpu_driver",
	"gpu_count",
	"gpu_device_ids",
	"gpu_options",
	"is_consistent_container_name_enabled",
	"custom_internal_name",
	"custom_container_name_prefix",
	"is_image_scan_enabled",
}

// a08BooleanSettings are the settings that the request sends as a boolean.
var a08BooleanSettings = map[string]bool{
	"is_git_submodules_enabled":                   true,
	"is_git_lfs_enabled":                          true,
	"is_git_shallow_clone_enabled":                true,
	"is_auto_cancel_queued_deployments_enabled":   true,
	"is_auto_cancel_building_deployments_enabled": true,
	"disable_build_cache":                         true,
	"inject_build_args_to_dockerfile":             true,
	"include_source_commit_in_build":              true,
	"include_network_hosts_in_build":              true,
	"is_env_sorting_enabled":                      true,
	"redact_all_env_values_in_logs":               true,
	"include_coolify_default_variables":           true,
	"is_pr_deployments_public_enabled":            true,
	"is_gzip_enabled":                             true,
	"is_stripprefix_enabled":                      true,
	"is_permanent_redirect_enabled":               true,
	"is_container_label_readonly_enabled":         true,
	"is_raw_compose_deployment_enabled":           true,
	"is_log_drain_enabled":                        true,
	"is_gpu_enabled":                              true,
	"is_consistent_container_name_enabled":        true,
	"is_image_scan_enabled":                       true,
}

// a08BooleanApplicationFields are the boolean flags that the request may send
// for the application itself.
var a08BooleanApplicationFields = []string{
	"is_http_basic_auth_enabled",
	"health_check_enabled",
}

// a08IntegerApplicationFields are the integer columns of the update.
var a08IntegerApplicationFields = map[string]bool{
	"health_check_return_code":             true,
	"health_check_interval":                true,
	"health_check_timeout":                 true,
	"health_check_retries":                 true,
	"health_check_start_period":            true,
	"limits_memory_swappiness":             true,
	"limits_cpu_shares":                    true,
	"max_restart_count":                    true,
	"http_basic_auth_bcrypt_cost":          true,
	"http_basic_auth_argon2id_memory_cost": true,
	"http_basic_auth_argon2id_time_cost":   true,
}

// a08StringApplicationFields are the plain string columns of the update.
var a08StringApplicationFields = []string{
	"git_repository",
	"git_branch",
	"git_commit_sha",
	"git_https_username",
	"docker_registry_image_name",
	"docker_registry_image_tag",
	"build_pack",
	"static_image",
	"install_command",
	"build_command",
	"start_command",
	"ports_exposes",
	"ports_mappings",
	"custom_network_aliases",
	"base_directory",
	"publish_directory",
	"health_check_type",
	"health_check_command",
	"health_check_path",
	"health_check_port",
	"health_check_host",
	"health_check_method",
	"health_check_scheme",
	"health_check_response_text",
	"limits_memory",
	"limits_memory_swap",
	"limits_memory_reservation",
	"limits_cpus",
	"limits_cpuset",
	"custom_labels",
	"custom_docker_run_options",
	"post_deployment_command",
	"post_deployment_command_container",
	"pre_deployment_command",
	"pre_deployment_command_container",
	"watch_paths",
	"dockerfile_location",
	"dockerfile_target_build",
	"docker_compose_location",
	"docker_compose_custom_start_command",
	"docker_compose_custom_build_command",
	"http_basic_auth_username",
	"http_basic_auth_hash_algorithm",
	"preview_url_template",
	"redirect",
}

func init() {
	for _, field := range []string{
		"name", "description", "domains", "noindex_domains", "is_static", "is_spa",
		"is_auto_deploy_enabled", "is_force_https_enabled", "is_preview_deployments_enabled",
		"git_https_password", "manual_webhook_secret_github", "manual_webhook_secret_gitlab",
		"manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea",
		"docker_compose_domains", "dockerfile", "custom_nginx_configuration",
		"instant_deploy", "use_build_server", "use_build_secrets", "connect_to_docker_network",
		"is_container_label_escape_enabled", "is_preserve_repository_enabled",
		"force_domain_override", "github_app_uuid", "gitea_app_uuid", "http_basic_auth_password",
	} {
		a08UpdateFields[field] = true
	}
	for _, field := range a08SettingsFields {
		a08UpdateFields[field] = true
	}
	for _, field := range a08BooleanApplicationFields {
		a08UpdateFields[field] = true
	}
	for _, field := range a08StringApplicationFields {
		a08UpdateFields[field] = true
	}
	for field := range a08IntegerApplicationFields {
		a08UpdateFields[field] = true
	}
}

var (
	// a08ExposedPortsPattern is the regex of ValidationPatterns::exposedPortsRules().
	a08ExposedPortsPattern = regexp.MustCompile(`^(\d+)(,\d+)*$`)
	// a08GitCommitShaPattern is the git_commit_sha regex of sharedDataApplications().
	a08GitCommitShaPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._\-\/]*$`)
)

// a08ValidateUpdateFields runs the per-field rules of the update.
func a08ValidateUpdateFields(body map[string]any) *web.Response {
	errors := a07Errors{}

	for field := range body {
		if a08UpdateFields[field] {
			continue
		}
		if field == "fqdn" {
			errors.add(field, "Use the domains field to set application URLs.")

			continue
		}
		errors.add(field, "This field is not allowed.")
	}

	if value, present := body["name"]; present {
		switch typed := value.(type) {
		case nil:
			errors.add("name", "The name field must be a string.")
		case string:
			if utf8.RuneCountInString(typed) < 3 {
				errors.add("name", "The name must be at least 3 characters.")
			}
			if utf8.RuneCountInString(typed) > 255 {
				errors.add("name", "The name may not be greater than 255 characters.")
			}
			if !a07NamePattern.MatchString(typed) {
				errors.add("name", "The name field format is invalid.")
			}
		default:
			errors.add("name", "The name field must be a string.")
		}
	}

	if value, present := body["domains"]; present && value != nil {
		if _, ok := value.(string); !ok {
			errors.add("domains", "The domains field must be a string.")
		}
	}

	if value, present := body["noindex_domains"]; present && value != nil {
		if _, ok := value.([]any); !ok {
			errors.add("noindex_domains", "The noindex domains field must be an array.")
		}
	}

	if value, present := body["description"]; present && value != nil {
		description, ok := value.(string)
		if !ok {
			errors.add("description", "The description field must be a string.")
		} else if utf8.RuneCountInString(description) > 255 {
			errors.add("description", "The description may not be greater than 255 characters.")
		}
	}

	for _, field := range a08StringApplicationFields {
		value, present := body[field]
		if !present || value == nil {
			continue
		}
		if _, ok := value.(string); !ok {
			errors.add(field, "The "+a07Label(field)+" field must be a string.")
		}
	}

	if value, present := body["ports_exposes"]; present && value != nil {
		if ports, ok := value.(string); ok {
			if !a08ExposedPortsPattern.MatchString(ports) {
				errors.add("ports_exposes", "The ports exposes field format is invalid.")
			}
			for _, port := range strings.Split(ports, ",") {
				if number, err := strconv.Atoi(port); err != nil || number < 1 || number > 65535 {
					errors.add("ports_exposes", "Each exposed port must be between 1 and 65535.")

					break
				}
			}
		}
	}

	if value, present := body["http_basic_auth_password"]; present && value != nil {
		password, ok := value.(string)
		if !ok {
			errors.add("http_basic_auth_password", "The http basic auth password field must be a string.")
		} else if len(password) > 72 {
			errors.add("http_basic_auth_password", "The http basic auth password may not be greater than 72 characters.")
		}
	}

	if value, present := body["git_commit_sha"]; present && value != nil {
		if sha, ok := value.(string); ok && !a08GitCommitShaPattern.MatchString(sha) {
			errors.add("git_commit_sha", "The git commit sha field format is invalid.")
		}
	}

	for _, field := range a08BooleanApplicationFields {
		if value, present := body[field]; present && value != nil {
			if !a08IsBoolean(value) {
				errors.add(field, "The "+a07Label(field)+" field must be true or false.")
			}
		}
	}
	for field := range a08BooleanSettings {
		if value, present := body[field]; present && value != nil {
			if !a08IsBoolean(value) {
				errors.add(field, "The "+a07Label(field)+" field must be true or false.")
			}
		}
	}
	for _, field := range []string{"is_static", "is_spa", "is_auto_deploy_enabled", "is_force_https_enabled", "is_preview_deployments_enabled", "use_build_server", "use_build_secrets", "connect_to_docker_network", "is_container_label_escape_enabled", "is_preserve_repository_enabled"} {
		if value, present := body[field]; present && value != nil {
			if !a08IsBoolean(value) {
				errors.add(field, "The "+a07Label(field)+" field must be true or false.")
			}
		}
	}

	for field, label := range map[string]string{
		"docker_images_to_keep":        "docker images to keep",
		"stop_grace_period":            "stop grace period",
		"rolling_update_drain_seconds": "rolling update drain seconds",
		"max_restart_count":            "max restart count",
	} {
		value, present := body[field]
		if !present || value == nil {
			continue
		}
		number, ok := a08Integer(value)
		if !ok {
			errors.add(field, "The "+label+" field must be an integer.")

			continue
		}
		switch field {
		case "docker_images_to_keep":
			if number < 0 || number > 100 {
				errors.add(field, "The "+label+" field must be between 0 and 100.")
			}
		case "stop_grace_period":
			if number < 1 || number > 3600 {
				errors.add(field, "The "+label+" field must be between 1 and 3600.")
			}
		case "rolling_update_drain_seconds":
			if number < 0 || number > 300 {
				errors.add(field, "The "+label+" field must be between 0 and 300.")
			}
		case "max_restart_count":
			if number < 0 {
				errors.add(field, "The "+label+" field must be at least 0.")
			}
		}
	}

	if len(errors) > 0 {
		return errors.response()
	}

	return nil
}

// a08ValidateHTTPBasicAuth refuses turning HTTP basic auth on without
// credentials, as the controller does before it saves.
func a08ValidateHTTPBasicAuth(body map[string]any, application *models.Application) *web.Response {
	enabled, present := a07OptionalBool(body, "is_http_basic_auth_enabled")
	if !present || !enabled {
		return nil
	}
	username := application.HTTPBasicAuthUsername
	password := ""
	if application.HTTPBasicAuthPassword != nil {
		password = application.HTTPBasicAuthPassword.Value
	}
	if username != nil && strings.TrimSpace(*username) != "" && strings.TrimSpace(password) != "" {
		return nil
	}

	errors := a07Errors{}
	if candidate := a07String(body, "http_basic_auth_username"); strings.TrimSpace(candidate) == "" && (username == nil || strings.TrimSpace(*username) == "") {
		errors["http_basic_auth_username"] = []string{"The http_basic_auth_username is required."}
	}
	if candidate := a07String(body, "http_basic_auth_password"); strings.TrimSpace(candidate) == "" && strings.TrimSpace(password) == "" {
		errors["http_basic_auth_password"] = []string{"The http_basic_auth_password is required."}
	}
	if len(errors) == 0 {
		return nil
	}

	return errors.response()
}

// a08SettingsValues turns the settings fields of the body into columns of the
// settings row.
func a08SettingsValues(body map[string]any) db.Values {
	values := db.Values{}

	for _, field := range a08SettingsFields {
		raw, present := body[field]
		if !present {
			continue
		}
		if a08BooleanSettings[field] {
			values[field] = a07Bool(body, field, false)

			continue
		}
		switch field {
		case "stop_grace_period":
			values[field] = a08IntegerPointer(raw)
		case "rolling_update_drain_seconds", "docker_images_to_keep":
			if number, ok := a08Integer(raw); ok {
				values[field] = int32(number)
			} else {
				values[field] = raw
			}
		case "gpu_count", "gpu_device_ids", "gpu_options", "traefik_certificate_resolver", "custom_internal_name", "custom_container_name_prefix":
			values[field] = a08StringOrNil(raw)
		default:
			values[field] = raw
		}
	}

	if value, present := body["use_build_server"]; present && value != nil {
		values["is_build_server_enabled"] = a07Bool(body, "use_build_server", false)
	}
	for field, column := range map[string]string{
		"use_build_secrets":                 "use_build_secrets",
		"is_static":                         "is_static",
		"is_spa":                            "is_spa",
		"is_auto_deploy_enabled":            "is_auto_deploy_enabled",
		"is_force_https_enabled":            "is_force_https_enabled",
		"is_preview_deployments_enabled":    "is_preview_deployments_enabled",
		"connect_to_docker_network":         "connect_to_docker_network",
		"is_container_label_escape_enabled": "is_container_label_escape_enabled",
		"is_preserve_repository_enabled":    "is_preserve_repository_enabled",
	} {
		if value, present := body[field]; present && value != nil {
			values[column] = a07Bool(body, field, false)
		}
	}

	return values
}

// a08ApplicationValues turns the application columns of the body into columns
// of the application row.
func a08ApplicationValues(body map[string]any) db.Values {
	values := db.Values{}

	if name, ok := body["name"].(string); ok {
		values["name"] = name
	}
	if value, present := body["description"]; present {
		values["description"] = a08StringOrNil(value)
	}

	for _, field := range a08StringApplicationFields {
		value, present := body[field]
		if !present {
			continue
		}
		if field == "custom_labels" {
			if text, ok := value.(string); ok {
				if decoded, valid := a08DecodeBase64(text); valid {
					value = base64.StdEncoding.EncodeToString([]byte(decoded))
				}
			}
		}
		values[field] = a08StringOrNil(value)
	}

	for field := range a08IntegerApplicationFields {
		value, present := body[field]
		if !present {
			continue
		}
		values[field] = a08IntegerPointer(value)
	}

	for _, field := range []string{"is_http_basic_auth_enabled", "health_check_enabled"} {
		if value, present := body[field]; present && value != nil {
			values[field] = a07Bool(body, field, false)
		}
	}

	if value, present := body["http_basic_auth_bcrypt_cost"]; present {
		if number, ok := a08Integer(value); ok {
			cost := int16(number)
			values["http_basic_auth_bcrypt_cost"] = &cost
		}
	}
	if value, present := body["http_basic_auth_argon2id_memory_cost"]; present {
		values["http_basic_auth_argon2id_memory_cost"] = a08IntegerPointer(value)
	}
	if value, present := body["http_basic_auth_argon2id_time_cost"]; present {
		if number, ok := a08Integer(value); ok {
			cost := int16(number)
			values["http_basic_auth_argon2id_time_cost"] = &cost
		}
	}

	if value, present := body["http_basic_auth_password"]; present {
		password := a08StringOrNil(value)
		if password == nil {
			values["http_basic_auth_password"] = nil
		} else {
			values["http_basic_auth_password"] = &crypt.Encrypted[string]{Value: *password}
		}
	}
	for _, field := range []string{"manual_webhook_secret_github", "manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea"} {
		value, present := body[field]
		if !present {
			continue
		}
		secret := a08StringOrNil(value)
		if secret == nil {
			values[field] = nil
		} else {
			values[field] = &crypt.Encrypted[string]{Value: *secret}
		}
	}
	if value, present := body["build_pack"]; present {
		if pack, ok := value.(string); ok {
			values["build_pack"] = models.BuildPackType(pack)
		}
	}
	if value, present := body["http_basic_auth_hash_algorithm"]; present {
		if algorithm, ok := value.(string); ok {
			values["http_basic_auth_hash_algorithm"] = models.HTTPBasicAuthHashAlgorithm(algorithm)
		}
	}

	return values
}

// a08NoindexDomains keeps the noindex flags of the domains that the
// application keeps, as Application::setNoindexDomains() does.
func a08NoindexDomains(application *models.Application, raw any, values db.Values) *db.JSON[[]string] {
	requested := make([]string, 0)
	if list, ok := raw.([]any); ok {
		for _, item := range list {
			if text, ok := item.(string); ok {
				requested = append(requested, text)
			}
		}
	}
	fqdn := application.FQDN
	if value, present := values["fqdn"]; present {
		fqdn, _ = value.(*string)
	}
	current := map[string]bool{}
	if fqdn != nil {
		for _, domain := range domains.ApplicationDomainList(*fqdn) {
			current[strings.ToLower(strings.TrimSpace(domain))] = true
		}
	}
	kept := make([]string, 0, len(requested))
	for _, domain := range requested {
		if current[strings.ToLower(strings.TrimSpace(domain))] {
			kept = append(kept, domain)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	column := db.NewJSON(kept)

	return &column
}

// a08ComposeServiceNames returns the service names of a compose file.
func a08ComposeServiceNames(raw string) map[string]bool {
	names := map[string]bool{}
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(raw), &parsed); err != nil {
		return names
	}
	services, ok := parsed["services"].(map[string]any)
	if !ok {
		return names
	}
	for name := range services {
		names[name] = true
	}

	return names
}

func a08Duplicates(values []string) []string {
	seen := map[string]int{}
	order := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] == 0 {
			order = append(order, value)
		}
		seen[value]++
	}
	duplicates := make([]string, 0)
	for _, value := range order {
		if seen[value] > 1 {
			duplicates = append(duplicates, value)
		}
	}

	return duplicates
}

func a08IsBoolean(value any) bool {
	switch typed := value.(type) {
	case bool:
		return true
	case float64:
		return typed == 0 || typed == 1
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "0", "1", "true", "false":
			return true
		}
	}

	return false
}

func a08Integer(value any) (int64, bool) {
	switch typed := value.(type) {
	case float64:
		if typed != float64(int64(typed)) {
			return 0, false
		}

		return int64(typed), true
	case string:
		number, err := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
		if err != nil {
			return 0, false
		}

		return number, true
	}

	return 0, false
}

func a08IntegerPointer(value any) any {
	if value == nil {
		return nil
	}
	number, ok := a08Integer(value)
	if !ok {
		return value
	}
	converted := int32(number)

	return &converted
}

func a08StringOrNil(value any) *string {
	if value == nil {
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}

	return &text
}
