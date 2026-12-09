package servertransfer

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/numeric"

	"app/models"
)

// e20bPHPLayout is the JSON form of a Carbon instance, which Laravel writes
// for a column that PHP casts to a date: UTC, six fractional digits, Z.
const e20bPHPLayout = "2006-01-02T15:04:05.000000Z"

// e20bISOLayout is the form of Carbon::toIso8601String(), which the exporter
// writes for the certificate and the ignore timestamps.
const e20bISOLayout = "2006-01-02T15:04:05-07:00"

// e20bSQLLayout is the raw form of a timestamp column that PHP does not cast,
// so a model attribute holds the database string.
const e20bSQLLayout = "2006-01-02 15:04:05"

// e20bCastDateTimeColumns are the timestamp columns that a PHP model casts to a
// Carbon instance. Every other timestamp column reaches the bundle as the
// database string.
var e20bCastDateTimeColumns = map[string]bool{
	"last_restart_at":            true,
	"last_execution_at":          true,
	"valid_until":                true,
	"expires_at":                 true,
	"patch_checked_at":           true,
	"ssh_host_key_trusted_at":    true,
	"docker_version_checked_at":  true,
	"compose_version_checked_at": true,
}

// e20bNotFound reports whether err is the error of a query that found no row.
func e20bNotFound(err error) bool {
	var notFound *db.NotFoundError

	return errors.As(err, &notFound)
}

// e20bFirst returns the row of a query, or nil when it found none.
func e20bFirst[T any](ctx context.Context, query *model.Builder[T]) (*T, error) {
	row, err := query.First(ctx)
	if err != nil {
		if e20bNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	return &row, nil
}

// e20bList runs a query and returns its rows, treating a missing table value as
// an empty list.
func e20bList[T any](ctx context.Context, query *model.Builder[T]) ([]T, error) {
	return query.Get(ctx)
}

// e20bValue reads a field of a model as the JSON value that PHP's cast returns:
// an encrypted column as its plaintext, a JSON column as its decoded value, a
// decimal as a float, and a timestamp in ISO 8601.
func e20bValue(value reflect.Value) any {
	if !value.IsValid() {
		return nil
	}
	if value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}

		return e20bValue(value.Elem())
	}

	switch typed := value.Interface().(type) {
	case time.Time:
		if typed.IsZero() {
			return nil
		}

		return typed.Format(e20bPHPLayout)
	case numeric.Decimal:
		return typed.Float64()
	}

	switch value.Kind() {
	case reflect.Struct:
		// An instantiated generic type reports its type arguments, such as
		// "Encrypted[string]", so the check looks at the prefix.
		typeName := value.Type().Name()
		switch {
		case strings.HasPrefix(typeName, "Encrypted"):
			if field := value.FieldByName("Value"); field.IsValid() {
				return e20bValue(field)
			}
		case strings.HasPrefix(typeName, "JSON"):
			if field := value.FieldByName("V"); field.IsValid() {
				return e20bValue(field)
			}
		case typeName == "Date":
			if text := value.MethodByName("String"); text.IsValid() {
				return text.Call(nil)[0].String()
			}
		}
	case reflect.Slice, reflect.Array:
		items := make([]any, 0, value.Len())
		for i := 0; i < value.Len(); i++ {
			items = append(items, e20bValue(value.Index(i)))
		}

		return items
	case reflect.Map:
		object := map[string]any{}
		iter := value.MapRange()
		for iter.Next() {
			object[e20bKeyString(iter.Key())] = e20bValue(iter.Value())
		}
		if len(object) == 0 {
			return []any{}
		}

		return object
	}

	return value.Interface()
}

// e20bKeyString renders a map key the way JSON does.
func e20bKeyString(key reflect.Value) string {
	if key.Kind() == reflect.String {
		return key.String()
	}

	return fmt.Sprint(key.Interface())
}

// e20bAttributes reads the columns of a model field by field. keep decides which
// column is part of the payload: the PHP exporter reads every fillable column,
// or every column except a skip list.
func e20bAttributes(row reflect.Value, keep func(column string) bool) map[string]any {
	for row.Kind() == reflect.Pointer {
		row = row.Elem()
	}
	attributes := map[string]any{}
	for _, field := range db.Fields(row.Type()) {
		if !keep(field.Column) {
			continue
		}
		attributes[field.Column] = e20bColumnValue(row.FieldByIndex(field.Index), field.Column)
	}

	return attributes
}

// e20bPHPTimestamp formats a timestamp the way JSON encodes a Carbon instance.
func e20bPHPTimestamp(value time.Time) string {
	return value.UTC().Format(e20bPHPLayout)
}

// e20bColumnValue reads one column, with the timestamp form that its PHP cast
// gives it.
func e20bColumnValue(value reflect.Value, column string) any {
	plain := value
	for plain.Kind() == reflect.Pointer && !plain.IsNil() {
		plain = plain.Elem()
	}
	if plain.IsValid() && plain.Kind() == reflect.Struct && plain.Type() == reflect.TypeOf(time.Time{}) {
		timestamp := plain.Interface().(time.Time)
		if timestamp.IsZero() {
			return nil
		}
		if e20bCastDateTimeColumns[column] {
			return e20bPHPTimestamp(timestamp)
		}

		return timestamp.Format(e20bSQLLayout)
	}

	return e20bValue(value)
}

// e20bStringList turns a column value into the list of its non-empty entries,
// the way PHP's collect($value)->filter()->values() reads one.
func e20bStringList(value any) []any {
	switch typed := value.(type) {
	case nil:
		return []any{}
	case []string:
		out := make([]any, 0, len(typed))
		for _, entry := range typed {
			if entry != "" {
				out = append(out, entry)
			}
		}

		return out
	case []any:
		out := make([]any, 0, len(typed))
		for _, entry := range typed {
			if entry != nil && entry != "" {
				out = append(out, entry)
			}
		}

		return out
	case string:
		if typed == "" {
			return []any{}
		}

		return []any{typed}
	}

	return []any{}
}

// e20bUuids turns a list of storages into the uuid list that the bundle
// carries.
func e20bUuids[T any](rows []T, uuid func(T) string) []any {
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, uuid(row))
	}

	return out
}

// e20bFillableApplication is the $fillable list of App\Models\Application.
var e20bFillableApplication = []string{
	"name", "description", "fqdn", "noindex_domains", "domain_port_overrides",
	"git_repository", "git_branch", "git_commit_sha", "git_full_url",
	"git_ssh_known_hosts", "git_https_username", "git_https_password",
	"docker_registry_image_name", "docker_registry_image_tag", "build_pack",
	"static_image", "install_command", "build_command", "start_command",
	"ports_exposes", "ports_mappings", "base_directory", "publish_directory",
	"health_check_enabled", "health_check_path", "health_check_port",
	"health_check_host", "health_check_method", "health_check_return_code",
	"health_check_scheme", "health_check_response_text", "health_check_interval",
	"health_check_timeout", "health_check_retries", "health_check_start_period",
	"health_check_type", "health_check_command", "limits_memory",
	"limits_memory_swap", "limits_memory_swappiness", "limits_memory_reservation",
	"limits_cpus", "limits_cpuset", "limits_cpu_shares", "status",
	"preview_url_template", "dockerfile", "dockerfile_location",
	"dockerfile_target_build", "custom_labels", "custom_docker_run_options",
	"post_deployment_command", "post_deployment_command_container",
	"pre_deployment_command", "pre_deployment_command_container",
	"manual_webhook_secret_github", "manual_webhook_secret_gitlab",
	"manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea",
	"docker_compose_location", "docker_compose", "docker_compose_raw",
	"docker_compose_domains", "docker_compose_image_overrides",
	"domain_dns_statuses", "docker_compose_custom_start_command",
	"docker_compose_custom_build_command", "swarm_replicas",
	"swarm_placement_constraints", "watch_paths", "redirect",
	"compose_parsing_version", "custom_nginx_configuration",
	"custom_network_aliases", "custom_healthcheck_found", "nixpkgsarchive",
	"is_http_basic_auth_enabled", "http_basic_auth_username",
	"http_basic_auth_password", "http_basic_auth_hash_algorithm",
	"http_basic_auth_bcrypt_cost", "http_basic_auth_argon2id_memory_cost",
	"http_basic_auth_argon2id_time_cost", "connect_to_docker_network",
	"force_domain_override", "is_container_label_escape_enabled",
	"use_build_server", "config_hash", "last_online_at", "restart_count",
	"max_restart_count", "restart_limit_reached", "container_present",
	"last_restart_at", "last_restart_type", "uuid", "environment_id",
	"destination_id", "destination_type", "source_id", "source_type",
	"repository_project_id", "private_key_id",
}

// e20bSkipApplicationAttributes are the relational keys that the target
// remaps, so the source does not export them as attributes.
var e20bSkipApplicationAttributes = []string{
	"id", "created_at", "updated_at", "deleted_at", "environment_id",
	"destination_id", "destination_type", "source_id", "source_type",
	"private_key_id", "additional_servers_count", "additional_networks_count",
	"server_status",
}

// e20bHiddenApplicationAttributes are columns that are hidden from
// serialization but must be in the bundle as plaintext.
var e20bHiddenApplicationAttributes = []string{
	"http_basic_auth_password", "git_https_password",
	"manual_webhook_secret_github", "manual_webhook_secret_gitlab",
	"manual_webhook_secret_bitbucket", "manual_webhook_secret_gitea",
	"dockerfile", "docker_compose", "docker_compose_raw", "custom_labels",
	"is_maintenance_enabled", "maintenance_page",
}

// e20bFillableApplicationSetting is the $fillable list of
// App\Models\ApplicationSetting.
var e20bFillableApplicationSetting = []string{
	"application_id", "is_image_scan_enabled", "image_builds_by_team",
	"is_static", "is_git_submodules_enabled", "is_git_lfs_enabled",
	"is_auto_deploy_enabled", "is_force_https_enabled", "is_debug_enabled",
	"is_preview_deployments_enabled", "is_log_drain_enabled", "is_gpu_enabled",
	"gpu_driver", "gpu_count", "gpu_device_ids", "gpu_options",
	"is_include_timestamps", "is_swarm_only_worker_nodes",
	"is_raw_compose_deployment_enabled", "is_build_server_enabled",
	"is_consistent_container_name_enabled", "is_gzip_enabled",
	"traefik_certificate_resolver", "is_stripprefix_enabled",
	"is_permanent_redirect_enabled", "connect_to_docker_network",
	"custom_internal_name", "custom_container_name_prefix",
	"is_container_label_escape_enabled", "is_env_sorting_enabled",
	"include_coolify_default_variables", "is_container_label_readonly_enabled",
	"is_preserve_repository_enabled", "disable_build_cache", "is_spa",
	"is_git_shallow_clone_enabled", "is_pr_deployments_public_enabled",
	"use_build_secrets", "redact_all_env_values_in_logs",
	"inject_build_args_to_dockerfile", "include_source_commit_in_build",
	"include_network_hosts_in_build", "docker_images_to_keep",
	"stop_grace_period", "rolling_update_drain_seconds",
	"is_auto_cancel_queued_deployments_enabled",
	"is_auto_cancel_building_deployments_enabled",
}

// e20bFillableService is the $fillable list of App\Models\Service.
var e20bFillableService = []string{
	"uuid", "name", "description", "docker_compose_raw", "docker_compose",
	"connect_to_docker_network", "service_type", "config_hash",
	"compose_parsing_version", "is_container_label_escape_enabled",
	"redact_all_env_values_in_logs", "environment_id", "server_id",
	"destination_id", "destination_type",
}

// e20bFillableServiceApplication is the $fillable list of
// App\Models\ServiceApplication.
var e20bFillableServiceApplication = []string{
	"service_id", "name", "human_name", "description", "fqdn", "noindex_domains",
	"redirect", "domain_dns_statuses", "domain_port_overrides", "ports",
	"exposes", "status", "exclude_from_status", "required_fqdn", "image",
	"is_log_drain_enabled", "is_include_timestamps", "is_gzip_enabled",
	"is_stripprefix_enabled", "is_force_https_enabled",
	"is_permanent_redirect_enabled", "traefik_certificate_resolver",
	"last_online_at", "is_migrated",
	// Merged into $fillable by HasRestartLimit.
	"restart_count", "max_restart_count", "restart_limit_reached",
	"last_restart_at", "last_restart_type",
}

// e20bFillableServiceDatabase is the $fillable list of
// App\Models\ServiceDatabase.
var e20bFillableServiceDatabase = []string{
	"service_id", "name", "human_name", "description", "fqdn", "ports",
	"exposes", "status", "exclude_from_status", "image", "public_port",
	"is_public", "is_log_drain_enabled", "is_include_timestamps",
	"is_gzip_enabled", "is_stripprefix_enabled", "last_online_at",
	"is_migrated", "custom_type", "public_port_timeout",
}

// e20bFillableDatabase is the $fillable list of each standalone database
// model.
var e20bFillableDatabase = map[string][]string{
	"StandalonePostgresql": {
		"uuid", "name", "description", "postgres_user", "postgres_password",
		"postgres_db", "postgres_initdb_args", "postgres_host_auth_method",
		"postgres_conf", "init_scripts", "status", "image", "is_public",
		"public_port", "ports_mappings", "limits_memory", "limits_memory_swap",
		"limits_memory_swappiness", "limits_memory_reservation", "limits_cpus",
		"limits_cpuset", "limits_cpu_shares", "started_at", "restart_count",
		"last_restart_at", "last_restart_type", "last_online_at",
		"public_port_timeout", "enable_ssl", "ssl_mode", "is_log_drain_enabled",
		"is_include_timestamps", "custom_docker_run_options",
		"destination_type", "destination_id", "environment_id",
		"health_check_enabled", "health_check_interval", "health_check_timeout",
		"health_check_retries", "health_check_start_period",
	},
	"StandaloneMysql": {
		"uuid", "name", "description", "mysql_root_password", "mysql_user",
		"mysql_password", "mysql_database", "mysql_conf", "status", "image",
		"is_public", "public_port", "ports_mappings", "limits_memory",
		"limits_memory_swap", "limits_memory_swappiness",
		"limits_memory_reservation", "limits_cpus", "limits_cpuset",
		"limits_cpu_shares", "started_at", "restart_count", "last_restart_at",
		"last_restart_type", "last_online_at", "public_port_timeout",
		"enable_ssl", "ssl_mode", "is_log_drain_enabled",
		"is_include_timestamps", "custom_docker_run_options",
		"destination_type", "destination_id", "environment_id",
		"health_check_enabled", "health_check_interval", "health_check_timeout",
		"health_check_retries", "health_check_start_period",
	},
	"StandaloneMariadb": {
		"uuid", "name", "description", "mariadb_root_password", "mariadb_user",
		"mariadb_password", "mariadb_database", "mariadb_conf", "status",
		"image", "is_public", "public_port", "ports_mappings", "limits_memory",
		"limits_memory_swap", "limits_memory_swappiness",
		"limits_memory_reservation", "limits_cpus", "limits_cpuset",
		"limits_cpu_shares", "started_at", "restart_count", "last_restart_at",
		"last_restart_type", "last_online_at", "public_port_timeout",
		"enable_ssl", "is_log_drain_enabled", "custom_docker_run_options",
		"destination_type", "destination_id", "environment_id",
		"health_check_enabled", "health_check_interval", "health_check_timeout",
		"health_check_retries", "health_check_start_period",
	},
	"StandaloneMongodb": {
		"uuid", "name", "description", "mongo_conf",
		"mongo_initdb_root_username", "mongo_initdb_root_password",
		"mongo_initdb_database", "status", "image", "is_public", "public_port",
		"ports_mappings", "limits_memory", "limits_memory_swap",
		"limits_memory_swappiness", "limits_memory_reservation", "limits_cpus",
		"limits_cpuset", "limits_cpu_shares", "started_at", "restart_count",
		"last_restart_at", "last_restart_type", "last_online_at",
		"public_port_timeout", "enable_ssl", "ssl_mode", "is_log_drain_enabled",
		"is_include_timestamps", "custom_docker_run_options",
		"destination_type", "destination_id", "environment_id",
		"health_check_enabled", "health_check_interval", "health_check_timeout",
		"health_check_retries", "health_check_start_period",
	},
	"StandaloneRedis": {
		"uuid", "name", "description", "redis_conf", "status", "image",
		"is_public", "public_port", "ports_mappings", "limits_memory",
		"limits_memory_swap", "limits_memory_swappiness",
		"limits_memory_reservation", "limits_cpus", "limits_cpuset",
		"limits_cpu_shares", "started_at", "restart_count", "last_restart_at",
		"last_restart_type", "last_online_at", "public_port_timeout",
		"enable_ssl", "is_log_drain_enabled", "is_include_timestamps",
		"custom_docker_run_options", "destination_type", "destination_id",
		"environment_id", "health_check_enabled", "health_check_interval",
		"health_check_timeout", "health_check_retries",
		"health_check_start_period",
	},
	"StandaloneKeydb": {
		"uuid", "name", "description", "keydb_password", "keydb_conf",
		"is_log_drain_enabled", "is_include_timestamps", "status", "image",
		"is_public", "public_port", "ports_mappings", "limits_memory",
		"limits_memory_swap", "limits_memory_swappiness",
		"limits_memory_reservation", "limits_cpus", "limits_cpuset",
		"limits_cpu_shares", "started_at", "restart_count", "last_restart_at",
		"last_restart_type", "last_online_at", "public_port_timeout",
		"enable_ssl", "custom_docker_run_options", "destination_type",
		"destination_id", "environment_id", "health_check_enabled",
		"health_check_interval", "health_check_timeout", "health_check_retries",
		"health_check_start_period",
	},
	"StandaloneDragonfly": {
		"uuid", "name", "description", "dragonfly_password",
		"is_log_drain_enabled", "is_include_timestamps", "status", "image",
		"is_public", "public_port", "ports_mappings", "limits_memory",
		"limits_memory_swap", "limits_memory_swappiness",
		"limits_memory_reservation", "limits_cpus", "limits_cpuset",
		"limits_cpu_shares", "started_at", "restart_count", "last_restart_at",
		"last_restart_type", "last_online_at", "public_port_timeout",
		"enable_ssl", "custom_docker_run_options", "destination_type",
		"destination_id", "environment_id", "health_check_enabled",
		"health_check_interval", "health_check_timeout", "health_check_retries",
		"health_check_start_period",
	},
	"StandaloneClickhouse": {
		"uuid", "name", "description", "clickhouse_admin_user",
		"clickhouse_admin_password", "is_log_drain_enabled",
		"is_include_timestamps", "status", "image", "is_public", "public_port",
		"ports_mappings", "limits_memory", "limits_memory_swap",
		"limits_memory_swappiness", "limits_memory_reservation", "limits_cpus",
		"limits_cpuset", "limits_cpu_shares", "started_at", "restart_count",
		"last_restart_at", "last_restart_type", "last_online_at",
		"public_port_timeout", "custom_docker_run_options", "clickhouse_db",
		"destination_type", "destination_id", "environment_id",
		"health_check_enabled", "health_check_interval", "health_check_timeout",
		"health_check_retries", "health_check_start_period",
	},
	"StandaloneSqlite": {
		"uuid", "name", "description", "sqlite_databases",
		"is_log_drain_enabled", "is_include_timestamps", "status", "image",
		"limits_memory", "limits_memory_swap", "limits_memory_swappiness",
		"limits_memory_reservation", "limits_cpus", "limits_cpuset",
		"limits_cpu_shares", "started_at", "restart_count", "last_restart_at",
		"last_restart_type", "last_online_at", "custom_docker_run_options",
		"destination_type", "destination_id", "environment_id",
		"health_check_enabled", "health_check_interval", "health_check_timeout",
		"health_check_retries", "health_check_start_period",
	},
}

// e20bDatabaseSkipAttributes are the relational keys that the target remaps for
// every standalone database.
var e20bDatabaseSkipAttributes = []string{
	"id", "created_at", "updated_at", "deleted_at", "environment_id",
	"destination_id", "destination_type",
}

// e20bSkipServerSettings are the instance-bound and runtime settings that do
// not transfer.
var e20bSkipServerSettings = map[string]bool{
	"id": true, "server_id": true, "created_at": true, "updated_at": true,
	"is_reachable": true, "is_usable": true, "force_disabled": true,
	"sentinel_token": true, "sentinel_custom_url": true,
	"is_sentinel_enabled": true, "is_sentinel_debug_enabled": true,
	"cloudflare_tunnel_integration_token_id": true,
	"patch_check_result":                     true,
	"patch_check_error":                      true,
	"patch_checked_at":                       true,
	"image_candidate_scans_today":            true,
	"image_candidate_scans_date":             true,
	"ssh_host_key_pending":                   true,
}

// e20bEnvironmentVariablesOf loads the variables of one resource.
func e20bEnvironmentVariablesOf(ctx context.Context, morph string, id int64, preview bool) ([]models.EnvironmentVariable, error) {
	return e20bList(ctx, model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", morph).
		WhereEq("resourceable_id", id).
		WhereEq("is_preview", preview).
		OrderBy("id"))
}

// e20bPersistentStoragesOf loads the persistent volumes of one resource.
func e20bPersistentStoragesOf(ctx context.Context, morph string, id int64) ([]models.LocalPersistentVolume, error) {
	return e20bList(ctx, model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", id).
		OrderBy("id"))
}

// e20bFileStoragesOf loads the file volumes of one resource.
func e20bFileStoragesOf(ctx context.Context, morph string, id int64) ([]models.LocalFileVolume, error) {
	return e20bList(ctx, model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", morph).
		WhereEq("resource_id", id).
		OrderBy("id"))
}

// e20bTagsOf loads the tags of a resource through the taggables pivot.
func e20bTagsOf(ctx context.Context, morph string, id int64) ([]models.Tag, error) {
	ids, err := db.Table("taggables").
		Where("taggable_type", "=", morph).
		Where("taggable_id", "=", id).
		OrderBy("tag_id").
		Pluck[int64](ctx, "tag_id")
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	tags, err := e20bList(ctx, model.Query[models.Tag]().WhereIn("id", ids).OrderBy("id"))
	if err != nil {
		return nil, err
	}

	return tags, nil
}

// e20bScheduledTasksOf loads the tasks of an application or a service, in the
// order of the PHP relation.
func e20bScheduledTasksOf(ctx context.Context, column string, id int64) ([]models.ScheduledTask, error) {
	return e20bList(ctx, model.Query[models.ScheduledTask]().
		WhereEq(column, id).
		OrderBy("name").
		OrderBy("id"))
}

// e20bScheduledBackupsOf loads the database backup schedules of a database.
func e20bScheduledBackupsOf(ctx context.Context, databaseType string, databaseID int64) ([]models.ScheduledDatabaseBackup, error) {
	return e20bList(ctx, model.Query[models.ScheduledDatabaseBackup]().
		WhereEq("database_type", databaseType).
		WhereEq("database_id", databaseID).
		OrderBy("id").
		With("s3", "s3_storages"))
}

// e20bVolumeBackupsOfStorage loads the volume backup schedules of a volume.
func e20bVolumeBackupsOfStorage(ctx context.Context, morph string, id int64) ([]models.ScheduledVolumeBackup, error) {
	return e20bList(ctx, model.Query[models.ScheduledVolumeBackup]().
		WhereEq("backupable_type", morph).
		WhereEq("backupable_id", id).
		OrderBy("id").
		With("s3", "s3_storages"))
}

// e20bSelectedDatabaseS3 is HasS3Destinations::selectedS3Storages() for a
// database backup schedule.
func e20bSelectedDatabaseS3(backup models.ScheduledDatabaseBackup) []any {
	storages := make([]models.S3Storage, 0, len(backup.S3Storages))
	for i := range backup.S3Storages {
		storage := backup.S3Storages[i].S3Storage
		storages = append(storages, storage)
	}

	return e20bSelectStorages(storages, backup.S3, backup.S3StorageID)
}

// e20bSelectedVolumeS3 is HasS3Destinations::selectedS3Storages() for a volume
// backup schedule.
func e20bSelectedVolumeS3(backup models.ScheduledVolumeBackup) []any {
	storages := make([]models.S3Storage, 0, len(backup.S3Storages))
	for i := range backup.S3Storages {
		storage := backup.S3Storages[i].S3Storage
		storages = append(storages, storage)
	}

	return e20bSelectStorages(storages, backup.S3, backup.S3StorageID)
}

// e20bSelectStorages orders the storages of a schedule by name, then moves the
// primary storage to the front.
func e20bSelectStorages(pivot []models.S3Storage, primary *models.S3Storage, primaryID *int64) []any {
	storages := make([]models.S3Storage, len(pivot))
	copy(storages, pivot)
	if len(storages) == 0 {
		if primary == nil {
			return []any{}
		}
		storages = append(storages, *primary)
	}
	sort.SliceStable(storages, func(i, j int) bool { return storages[i].Name < storages[j].Name })
	first := -1
	if primaryID != nil {
		for i := range storages {
			if storages[i].ID == *primaryID {
				first = i

				break
			}
		}
	}
	if first > 0 {
		selected := storages[first]
		storages = append(storages[:first], storages[first+1:]...)
		storages = append([]models.S3Storage{selected}, storages...)
	}

	return e20bUuids(storages, func(storage models.S3Storage) string { return storage.UUID })
}

// e20bHasTableRow reports whether a table has at least one row that matches.
func e20bHasTableRow(ctx context.Context, table string, conditions map[string]any) (bool, error) {
	query := db.Table(table)
	for column, value := range conditions {
		query = query.Where(column, "=", value)
	}

	return query.Exists(ctx)
}
