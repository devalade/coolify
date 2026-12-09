package applications

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.laravel.com/crypt"
	"go.laravel.com/web"
)

// a07Body reads the JSON object of a create, with the 400 answers of
// validateIncomingRequest().
func a07Body(r *web.Request) (map[string]any, *web.Response) {
	if !strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "json") {
		return nil, a07InvalidRequest("Content-Type must be application/json.")
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, a07InvalidRequest("Invalid JSON.")
	}
	if !json.Valid(raw) {
		return nil, a07InvalidRequest("Invalid JSON.")
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil || !a07Truthy(value) {
		return nil, a07InvalidRequest("Invalid JSON.")
	}
	body, ok := value.(map[string]any)
	if !ok || len(body) == 0 {
		return nil, a07InvalidRequest("Empty JSON.")
	}

	return body, nil
}

func a07InvalidRequest(reason string) *web.Response {
	return web.JSON(map[string]any{"message": "Invalid request.", "error": reason}).WithStatus(400)
}

func a07Truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	}

	return true
}

// a07Errors is the errors object of a validation answer.
type a07Errors map[string][]string

func (e a07Errors) add(field, message string) {
	e[field] = append(e[field], message)
}

func (e a07Errors) response() *web.Response {
	return web.JSON(map[string]any{"message": "Validation failed.", "errors": e}).WithStatus(422)
}

var (
	a07PortProtocol       = regexp.MustCompile(`/(udp|sctp)$`)
	a07PortProtocolSuffix = regexp.MustCompile(`/(tcp|udp|sctp)$`)
	a07ControlCharacters  = regexp.MustCompile(`[\x00-\x1F\x7F]`)
	a07NamePattern        = regexp.MustCompile(`^[\pL\pM\pN\s\-_.@/&()#,:+]+$`)
	a07ValidPack          = map[string]bool{
		"nixpacks": true, "railpack": true, "static": true,
		"dockerfile": true, "dockercompose": true, "dockerimage": true,
	}
)

// a07ValidateGeneral runs the validation of the create request that every type
// shares.
func a07ValidateGeneral(body map[string]any) a07Errors {
	errors := a07Errors{}

	if !a07Present(body, "project_uuid") {
		errors.add("project_uuid", "The project uuid field is required.")
	} else if _, ok := body["project_uuid"].(string); !ok {
		errors.add("project_uuid", "The project uuid field must be a string.")
	}
	if !a07Present(body, "server_uuid") {
		errors.add("server_uuid", "The server uuid field is required.")
	} else if _, ok := body["server_uuid"].(string); !ok {
		errors.add("server_uuid", "The server uuid field must be a string.")
	}

	for _, field := range []string{"environment_name", "environment_uuid", "destination_uuid"} {
		if value, ok := body[field]; ok && value != nil {
			if _, isString := value.(string); !isString {
				errors.add(field, "The "+a07Label(field)+" field must be a string.")
			}
		}
	}

	if value, ok := body["name"]; ok && value != nil {
		name, isString := value.(string)
		if !isString {
			errors.add("name", "The name field must be a string.")
		} else {
			if utf8.RuneCountInString(name) < 3 {
				errors.add("name", "The name must be at least 3 characters.")
			}
			if utf8.RuneCountInString(name) > 255 {
				errors.add("name", "The name may not be greater than 255 characters.")
			}
			if !a07NamePattern.MatchString(name) {
				errors.add("name", "The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +")
			}
		}
	}

	if value, ok := body["description"]; ok && value != nil {
		description, isString := value.(string)
		if !isString {
			errors.add("description", "The description field must be a string.")
		} else if utf8.RuneCountInString(description) > 255 {
			errors.add("description", "The description may not be greater than 255 characters.")
		}
	}

	if value, ok := body["http_basic_auth_password"]; ok && value != nil {
		password, isString := value.(string)
		if !isString {
			errors.add("http_basic_auth_password", "The http basic auth password field must be a string.")
		} else if len(password) > 72 {
			errors.add("http_basic_auth_password", "The http basic auth password may not be greater than 72 characters.")
		}
	}
	if value, ok := body["http_basic_auth_username"]; ok && value != nil {
		if _, isString := value.(string); !isString {
			errors.add("http_basic_auth_username", "The http basic auth username field must be a string.")
		}
	}

	for _, field := range []string{"is_http_basic_auth_enabled", "autogenerate_domain"} {
		if value, ok := body[field]; ok && value != nil {
			if _, isBool := value.(bool); !isBool {
				errors.add(field, "The "+a07Label(field)+" field must be true or false.")
			}
		}
	}

	if value, ok := body["tags"]; ok && value != nil {
		list, isList := value.([]any)
		if !isList {
			errors.add("tags", "The tags field must be an array.")
		} else {
			for index, item := range list {
				text, isString := item.(string)
				if !isString {
					errors.add(fmt.Sprintf("tags.%d", index), fmt.Sprintf("The tags.%d field must be a string.", index))

					continue
				}
				if utf8.RuneCountInString(text) < 2 {
					errors.add(fmt.Sprintf("tags.%d", index), fmt.Sprintf("The tags.%d field must be at least 2 characters.", index))
				}
			}
		}
	}

	return errors
}

// a07ValidateTagsParameter mirrors validateTagsParameter(): the names are
// lowercased and trimmed, and a name shorter than two characters fails.
func a07ValidateTagsParameter(value any) *web.Response {
	list, ok := value.([]any)
	if !ok {
		return nil
	}
	for _, item := range list {
		text, isString := item.(string)
		if !isString {
			continue
		}
		if utf8.RuneCountInString(a07NormalizeTagName(text)) < 2 {
			return a07Errors{"tags": {
				"Each tag name must be at least 2 characters after sanitization.",
			}}.response()
		}
	}

	return nil
}

// a07ValidateType runs the validation rules of one create type.
func a07ValidateType(body map[string]any, kind string) *web.Response {
	errors := a07Errors{}

	requireString := func(field string, required bool) string {
		value, present := body[field]
		if !present || value == nil {
			if required {
				errors.add(field, "The "+a07Label(field)+" field is required.")
			}

			return ""
		}
		text, ok := value.(string)
		if !ok {
			errors.add(field, "The "+a07Label(field)+" field must be a string.")

			return ""
		}

		return text
	}

	switch kind {
	case "public", "private-gh-app", "private-gitea-app", "private-deploy-key":
		repository := requireString("git_repository", true)
		if repository != "" && kind != "private-gh-app" && kind != "private-gitea-app" {
			if message, ok := a07GitRepositoryProblem(repository); ok {
				errors.add("git_repository", message)
			}
		}
		branch := requireString("git_branch", true)
		if branch != "" {
			if !a07ValidGitBranch(branch) {
				errors.add("git_branch", "The git branch contains invalid characters.")
			}
		}
		if pack := requireString("build_pack", true); pack != "" && !a07ValidPack[pack] {
			errors.add("build_pack", "The selected build pack is invalid.")
		}
		if value, ok := body["ports_exposes"]; ok && value != nil {
			if _, isString := value.(string); !isString {
				errors.add("ports_exposes", "The ports exposes field must be a string.")
			}
		}
		if kind == "private-gh-app" || kind == "private-gitea-app" {
			field := "github_app_uuid"
			if kind == "private-gitea-app" {
				field = "gitea_app_uuid"
			}
			requireString(field, true)
		}
		if kind == "private-deploy-key" {
			requireString("private_key_uuid", true)
		}
	case "dockerfile":
		requireString("dockerfile", true)
	case "dockerimage":
		requireString("docker_registry_image_name", true)
		if tag, ok := body["docker_registry_image_tag"]; ok && tag != nil {
			if _, isString := tag.(string); !isString {
				errors.add("docker_registry_image_tag", "The docker registry image tag field must be a string.")
			}
		}
	}

	if len(errors) > 0 {
		return errors.response()
	}

	return nil
}

// a07ValidateData validates the fields that the create checks before it saves,
// as validateDataApplications() does.
func a07ValidateData(body map[string]any) *web.Response {
	errors := a07Errors{}

	if mappings := a07String(body, "ports_mappings"); mappings != "" {
		seen := map[string]bool{}
		for _, mapping := range strings.Split(mappings, ",") {
			lastColon := strings.LastIndex(mapping, ":")
			if lastColon <= 0 {
				continue
			}
			hostBinding := mapping[:lastColon]
			if hostBinding == "" || strings.HasSuffix(hostBinding, ":") {
				continue
			}
			hostBinding = a07PortProtocolSuffix.ReplaceAllString(hostBinding, "")
			protocol := "tcp"
			if match := a07PortProtocol.FindStringSubmatch(mapping); match != nil {
				protocol = match[1]
			}
			key := hostBinding + "/" + protocol
			if seen[key] {
				errors.add("ports_mappings", "Each host IP, port, and protocol can only be used once.")

				break
			}
			seen[key] = true
		}
	}

	if labels, ok := body["custom_labels"].(string); ok {
		decoded, err := base64.StdEncoding.DecodeString(labels)
		if err != nil || base64.StdEncoding.EncodeToString(decoded) != labels {
			errors.add("custom_labels", "The custom_labels should be base64 encoded.")
		}
	}

	if len(errors) > 0 {
		return errors.response()
	}

	return nil
}

// a07ValidateComposeRaw refuses a compose file with the injection patterns
// that validateDockerComposeForInjection() refuses.
func a07ValidateComposeRaw(raw string) *web.Response {
	if strings.Contains(raw, "!!") {
		return a07Errors{"docker_compose_raw": {
			"The docker_compose_raw contains an unsupported YAML tag.",
		}}.response()
	}

	return nil
}

// a07RejectUnknownFields adds the error of every field that a create does not
// accept.
func a07RejectUnknownFields(body map[string]any, errors a07Errors) {
	for field := range body {
		if a07AllowedFields[field] {
			continue
		}
		if field == "fqdn" {
			errors.add(field, "Use the domains field to set application URLs.")

			continue
		}
		errors.add(field, "This field is not allowed.")
	}
}

// a07Present reports whether the body carries a field, even as null.
func a07Present(body map[string]any, field string) bool {
	_, ok := body[field]

	return ok
}

func a07Label(field string) string {
	return strings.ReplaceAll(field, "_", " ")
}

func a07OptionalString(body map[string]any, field string) *string {
	value, ok := body[field].(string)
	if !ok || strings.TrimSpace(value) == "" {
		return nil
	}

	return &value
}

func a07EncryptedField(body map[string]any, field string) *crypt.Encrypted[string] {
	value := a07OptionalString(body, field)
	if value == nil {
		return nil
	}

	return &crypt.Encrypted[string]{Value: *value}
}

func a07String(body map[string]any, field string) string {
	value, ok := body[field].(string)
	if !ok {
		return ""
	}

	return value
}

func a07OptionalBool(body map[string]any, field string) (bool, bool) {
	switch value := body[field].(type) {
	case bool:
		return value, true
	case nil:
		return false, false
	}

	return false, false
}

func a07Bool(body map[string]any, field string, fallback bool) bool {
	if value, ok := a07OptionalBool(body, field); ok {
		return value
	}
	if text, ok := body[field].(string); ok {
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "1", "true", "on", "yes":
			return true
		case "0", "false", "off", "no", "":
			return false
		}
	}
	if number, ok := body[field].(float64); ok {
		return number != 0
	}

	return fallback
}

// a07FillStruct decodes the fields of body into target through its JSON tags,
// leaving out the fields that a07...Skipped lists.
func a07FillStruct[T any](target *T, body map[string]any, skipped map[string]bool) error {
	filtered := make(map[string]any, len(body))
	for key, value := range body {
		if skipped != nil && skipped[key] {
			continue
		}
		filtered[key] = value
	}
	encoded, err := json.Marshal(filtered)
	if err != nil {
		return err
	}

	return json.Unmarshal(encoded, target)
}

var a07ApplicationFillSkipped = map[string]bool{
	"tags": true, "domains": true, "noindex_domains": true,
	"docker_compose_domains": true, "custom_nginx_configuration": true,
	"http_basic_auth_password": true, "git_https_password": true,
	"manual_webhook_secret_github": true, "manual_webhook_secret_gitlab": true,
	"manual_webhook_secret_bitbucket": true, "manual_webhook_secret_gitea": true,
}

var a07SettingFillSkipped = map[string]bool{}

// a07AllowedFields are the fields that a create accepts, the allowedFields
// list of the PHP controller plus the application settings it applies.
var a07AllowedFields = map[string]bool{}

func init() {
	for _, field := range []string{
		"project_uuid", "environment_name", "environment_uuid", "server_uuid", "destination_uuid",
		"type", "name", "description", "is_static", "is_spa", "is_auto_deploy_enabled",
		"is_force_https_enabled", "is_preview_deployments_enabled", "domains", "noindex_domains",
		"git_repository", "git_branch", "git_commit_sha", "git_https_username", "git_https_password",
		"private_key_uuid", "docker_registry_image_name", "docker_registry_image_tag", "build_pack",
		"install_command", "build_command", "start_command", "ports_exposes", "ports_mappings",
		"custom_network_aliases", "base_directory", "publish_directory", "health_check_enabled",
		"health_check_type", "health_check_command", "health_check_path", "health_check_port",
		"health_check_host", "health_check_method", "health_check_return_code", "health_check_scheme",
		"health_check_response_text", "health_check_interval", "health_check_timeout",
		"health_check_retries", "health_check_start_period", "limits_memory", "limits_memory_swap",
		"limits_memory_swappiness", "limits_memory_reservation", "limits_cpus", "limits_cpuset",
		"limits_cpu_shares", "custom_labels", "custom_docker_run_options",
		"post_deployment_command", "post_deployment_command_container", "pre_deployment_command",
		"pre_deployment_command_container", "manual_webhook_secret_github",
		"manual_webhook_secret_gitlab", "manual_webhook_secret_bitbucket",
		"manual_webhook_secret_gitea", "redirect", "github_app_uuid", "gitea_app_uuid",
		"instant_deploy", "dockerfile", "dockerfile_location", "dockerfile_target_build",
		"docker_compose_location", "docker_compose_raw", "docker_compose_custom_start_command",
		"docker_compose_custom_build_command", "docker_compose_domains", "watch_paths",
		"use_build_server", "use_build_secrets", "static_image", "custom_nginx_configuration",
		"is_http_basic_auth_enabled", "http_basic_auth_username", "http_basic_auth_password",
		"http_basic_auth_hash_algorithm", "http_basic_auth_bcrypt_cost",
		"http_basic_auth_argon2id_memory_cost", "http_basic_auth_argon2id_time_cost",
		"connect_to_docker_network", "force_domain_override", "autogenerate_domain",
		"is_container_label_escape_enabled", "tags", "is_preserve_repository_enabled",
		"preview_url_template", "max_restart_count",
		"is_git_submodules_enabled", "is_git_lfs_enabled", "is_git_shallow_clone_enabled",
		"is_auto_cancel_queued_deployments_enabled", "is_auto_cancel_building_deployments_enabled",
		"disable_build_cache", "inject_build_args_to_dockerfile", "include_source_commit_in_build",
		"include_network_hosts_in_build", "is_env_sorting_enabled", "redact_all_env_values_in_logs",
		"include_coolify_default_variables", "is_pr_deployments_public_enabled", "stop_grace_period",
		"rolling_update_drain_seconds", "docker_images_to_keep", "is_gzip_enabled",
		"is_stripprefix_enabled", "is_permanent_redirect_enabled", "traefik_certificate_resolver",
		"is_container_label_readonly_enabled", "is_raw_compose_deployment_enabled",
		"is_log_drain_enabled", "is_gpu_enabled", "gpu_driver", "gpu_count", "gpu_device_ids",
		"gpu_options", "is_consistent_container_name_enabled", "is_image_scan_enabled",
		"custom_internal_name", "custom_container_name_prefix",
	} {
		a07AllowedFields[field] = true
	}
}
