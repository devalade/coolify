package mcp

import (
	"encoding/json"
	"regexp"
)

// sensitiveKeys are removed at any depth from a get_* response, as
// BuildsResponse::$sensitiveKeys lists them: raw integer keys, morph types,
// encrypted secrets, passwords, and bulky payloads that never cross the MCP
// boundary.
var sensitiveKeys = []string{
	// raw IDs / morph types (uuid is the public identifier)
	"id", "team_id", "tokenable_id", "tokenable_type",
	"server_id", "private_key_id", "cloud_provider_token_id",
	"hetzner_server_id", "digitalocean_droplet_id", "hostinger_virtual_machine_id", "environment_id", "destination_id",
	"source_id", "repository_project_id", "application_id",
	"service_id", "project_id", "parent_id",
	"resourceable", "resourceable_id", "resourceable_type",
	"destination_type", "source_type", "tokenable",
	"build_server_id", "horizon_job_id", "horizon_job_worker",
	"current_process_id", "app_id", "installation_id",

	// sentinel / observability secrets
	"sentinel_token", "sentinel_custom_url",
	"logdrain_newrelic_license_key", "logdrain_axiom_api_key",
	"logdrain_custom_config", "logdrain_custom_config_parser",

	// database passwords
	"postgres_password", "dragonfly_password", "keydb_password",
	"redis_password", "mongo_initdb_root_password",
	"mariadb_password", "mariadb_root_password",
	"mysql_password", "mysql_root_password",
	"clickhouse_admin_password",

	// app/env secrets
	"value", "real_value", "http_basic_auth_password", "git_https_password",

	// free-form commands / configurations can embed credentials
	"git_full_url",
	"install_command", "build_command", "start_command",
	"health_check_command", "health_check_response_text",
	"custom_docker_run_options", "pre_deployment_command", "post_deployment_command",
	"docker_compose_custom_start_command", "docker_compose_custom_build_command",
	"custom_nginx_configuration",

	// raw database configuration blobs
	"postgres_conf", "mysql_conf", "mariadb_conf", "mongo_conf",
	"redis_conf", "keydb_conf",

	// database connection strings embed credentials
	"internal_db_url", "external_db_url", "init_scripts",

	// webhook / oauth / key secrets
	"manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea",
	"manual_webhook_secret_github", "manual_webhook_secret_gitlab",
	"client_secret", "webhook_secret", "client_id",
	"private_key", "public_key",

	// bulky / unsafe blobs
	"dockerfile", "docker_compose", "docker_compose_raw",
	"last_saved_proxy_configuration",
	"custom_labels", "environment_variables",
	"environment_variables_preview", "validation_logs",
	"server_metadata", "logs", "configuration_snapshot",
	"configuration_diff", "fs_path", "content", "file_storage_content",
}

// neverReturnedKeyPattern matches keys that are never returned to an MCP
// client, whatever the token abilities are.
var neverReturnedKeyPattern = regexp.MustCompile(`(?i)(private_key|secret|api_key|license_key|user_key|webhook_url|password|^(internal|external)_db_url$|(^|_)token$)`)

// ScrubSensitive removes the sensitive keys from any nested structure.
// publicKeys stay visible: a management action needs the record key it acts
// on.
func ScrubSensitive(value any, publicKeys ...string) any {
	kept := make(map[string]bool, len(publicKeys))
	for _, key := range publicKeys {
		kept[key] = true
	}

	denied := make(map[string]bool, len(sensitiveKeys))
	for _, key := range sensitiveKeys {
		if !kept[key] {
			denied[key] = true
		}
	}

	return scrubKeys(value, denied)
}

// RemoveNeverReturned drops the keys that no token may read back.
func RemoveNeverReturned(value any) any {
	return scrubMatching(value, func(key string) bool {
		return neverReturnedKeyPattern.MatchString(key)
	})
}

func scrubKeys(value any, denied map[string]bool) any {
	return scrubMatching(value, func(key string) bool { return denied[key] })
}

func scrubMatching(value any, drop func(key string) bool) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, inner := range typed {
			if drop(key) {
				continue
			}
			out[key] = scrubMatching(inner, drop)
		}

		return out
	case []any:
		out := make([]any, len(typed))
		for index, inner := range typed {
			out[index] = scrubMatching(inner, drop)
		}

		return out
	}

	return value
}

// StructMap marshals a model to a generic map, so ScrubSensitive can walk it
// and drop keys the model hides behind json tags.
func StructMap(value any) (map[string]any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}

	decoded := map[string]any{}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}

	return decoded, nil
}
