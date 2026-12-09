package servertransfer

// TransferCoverageEntry records where the records of a transferred model live
// in the bundle. A `*` path segment matches every list item.
type TransferCoverageEntry struct {
	Model string
	Table string
	Paths []string
}

// NotTransferredEntry records a model that a transfer does not move, with the reason.
type NotTransferredEntry struct {
	Model  string
	Table  string
	Reason string
}

// TransferredModels is the decision for every model that a server transfer moves.
var TransferredModels = []TransferCoverageEntry{
	{Model: "Server", Table: "servers", Paths: []string{"server"}},
	{Model: "ServerSetting", Table: "server_settings", Paths: []string{"server.settings"}},
	{Model: "PrivateKey", Table: "private_keys", Paths: []string{"private_key", "private_keys.*"}},
	{Model: "StandaloneDocker", Table: "standalone_dockers", Paths: []string{"destinations.*"}},
	{Model: "SwarmDocker", Table: "swarm_dockers", Paths: []string{"destinations.*"}},
	{Model: "CloudProviderToken", Table: "cloud_provider_tokens", Paths: []string{"cloud_provider_tokens.*"}},
	{Model: "IntegrationToken", Table: "integration_tokens", Paths: []string{"integration_tokens.*"}},
	{Model: "DnsProviderZone", Table: "dns_provider_zones", Paths: []string{"dns_zones.*"}},
	{Model: "ManagedDnsRecord", Table: "managed_dns_records", Paths: []string{"managed_dns_records.*"}},
	{Model: "ManagedDnsRecordReference", Table: "managed_dns_record_references", Paths: []string{"managed_dns_records.*.references.*"}},
	{Model: "SecretManagerLink", Table: "secret_manager_links", Paths: []string{"projects.*.environments.*.applications.*.secret_manager_link", "projects.*.environments.*.databases.*.secret_manager_link", "projects.*.environments.*.services.*.secret_manager_link"}},
	{Model: "SslCertificate", Table: "ssl_certificates", Paths: []string{"ssl_certificates.*"}},
	{Model: "ImageScanPolicy", Table: "image_scan_policies", Paths: []string{"image_scan_policies.*"}},
	{Model: "ImageScanIgnore", Table: "image_scan_ignores", Paths: []string{"image_scan_ignores.*"}},
	{Model: "GithubApp", Table: "github_apps", Paths: []string{"github_apps.*"}},
	{Model: "GithubRunnerConfig", Table: "github_runner_configs", Paths: []string{"github_runner_config"}},
	{Model: "GitlabApp", Table: "gitlab_apps", Paths: []string{"gitlab_apps.*"}},
	{Model: "GiteaApp", Table: "gitea_apps", Paths: []string{"gitea_apps.*"}},
	{Model: "S3Storage", Table: "s3_storages", Paths: []string{"s3_storages.*"}},
	{Model: "Project", Table: "projects", Paths: []string{"projects.*"}},
	{Model: "Environment", Table: "environments", Paths: []string{"projects.*.environments.*"}},
	{Model: "ResourceLink", Table: "resource_links", Paths: []string{"projects.*.environments.*.resource_links.*"}},
	{Model: "SharedEnvironmentVariable", Table: "shared_environment_variables", Paths: []string{"shared_environment_variables.server.*", "shared_environment_variables.team.*", "projects.*.shared_environment_variables.*", "projects.*.environments.*.shared_environment_variables.*"}},
	{Model: "Application", Table: "applications", Paths: []string{"projects.*.environments.*.applications.*"}},
	{Model: "ApplicationSetting", Table: "application_settings", Paths: []string{"projects.*.environments.*.applications.*.settings"}},
	{Model: "ApplicationPreview", Table: "application_previews", Paths: []string{"projects.*.environments.*.applications.*.previews.*"}},
	{Model: "EnvironmentVariable", Table: "environment_variables", Paths: []string{"projects.*.environments.*.applications.*.environment_variables.*", "projects.*.environments.*.applications.*.environment_variables_preview.*", "projects.*.environments.*.databases.*.environment_variables.*", "projects.*.environments.*.services.*.environment_variables.*"}},
	{Model: "LocalPersistentVolume", Table: "local_persistent_volumes", Paths: []string{"projects.*.environments.*.applications.*.persistent_storages.*", "projects.*.environments.*.databases.*.persistent_storages.*"}},
	{Model: "LocalFileVolume", Table: "local_file_volumes", Paths: []string{"projects.*.environments.*.applications.*.file_storages.*", "projects.*.environments.*.databases.*.file_storages.*"}},
	{Model: "ScheduledTask", Table: "scheduled_tasks", Paths: []string{"projects.*.environments.*.applications.*.scheduled_tasks.*", "projects.*.environments.*.services.*.scheduled_tasks.*"}},
	{Model: "Tag", Table: "tags", Paths: []string{"projects.*.environments.*.applications.*.tags.*", "projects.*.environments.*.databases.*.tags.*", "projects.*.environments.*.services.*.tags.*"}},
	{Model: "ScheduledDatabaseBackup", Table: "scheduled_database_backups", Paths: []string{"projects.*.environments.*.databases.*.scheduled_backups.*"}},
	{Model: "ScheduledVolumeBackup", Table: "scheduled_volume_backups", Paths: []string{"volume_backups.*"}},
	{Model: "Service", Table: "services", Paths: []string{"projects.*.environments.*.services.*"}},
	{Model: "ServiceApplication", Table: "service_applications", Paths: []string{"projects.*.environments.*.services.*.applications.*"}},
	{Model: "ServiceDatabase", Table: "service_databases", Paths: []string{"projects.*.environments.*.services.*.databases.*"}},
	{Model: "StandalonePostgresql", Table: "standalone_postgresqls", Paths: []string{"projects.*.environments.*.databases.*"}},
	{Model: "StandaloneMysql", Table: "standalone_mysqls", Paths: []string{"projects.*.environments.*.databases.*"}},
	{Model: "StandaloneMariadb", Table: "standalone_mariadbs", Paths: []string{"projects.*.environments.*.databases.*"}},
	{Model: "StandaloneMongodb", Table: "standalone_mongodbs", Paths: []string{"projects.*.environments.*.databases.*"}},
	{Model: "StandaloneRedis", Table: "standalone_redis", Paths: []string{"projects.*.environments.*.databases.*"}},
	{Model: "StandaloneKeydb", Table: "standalone_keydbs", Paths: []string{"projects.*.environments.*.databases.*"}},
	{Model: "StandaloneDragonfly", Table: "standalone_dragonflies", Paths: []string{"projects.*.environments.*.databases.*"}},
	{Model: "StandaloneClickhouse", Table: "standalone_clickhouses", Paths: []string{"projects.*.environments.*.databases.*"}},
	{Model: "StandaloneSqlite", Table: "standalone_sqlites", Paths: []string{"projects.*.environments.*.databases.*"}},
}

// NotExportedColumns lists the columns of a transferred table that are not in
// the bundle under their own name, with the reason.
var NotExportedColumns = map[string]map[string]string{
	"servers": {
		"team_id":                           "The target imports into one of its own teams.",
		"private_key_id":                    "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"cloud_provider_token_id":           "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"unreachable_count":                 "Runtime state: the target sets it again when it manages the server.",
		"high_disk_usage_notification_sent": "Runtime state: the target sets it again when it manages the server.",
		"log_drain_notification_sent":       "Runtime state: the target sets it again when it manages the server.",
		"validation_logs":                   "Runtime state: the target sets it again when it manages the server.",
		"sentinel_updated_at":               "Runtime state: the target sets it again when it manages the server.",
		"sentinel_waiting_since":            "Runtime state: the target sets it again when it manages the server.",
		"ip_previous":                       "Runtime state: the target sets it again when it manages the server.",
		"is_validating":                     "Runtime state: the target sets it again when it manages the server.",
		"detected_traefik_version":          "Runtime state: the target sets it again when it manages the server.",
		"traefik_outdated_info":             "Runtime state: the target sets it again when it manages the server.",
		"hetzner_server_status":             "Runtime state: the target sets it again when it manages the server.",
		"vultr_instance_status":             "Runtime state: the target sets it again when it manages the server.",
		"digitalocean_droplet_status":       "Runtime state: the target sets it again when it manages the server.",
		"hostinger_virtual_machine_status":  "Runtime state: the target sets it again when it manages the server.",
		"server_metadata":                   "Facts about the host and the transfer state of the source; the target collects its own.",
		"canvas_position":                   "Place of the server on the servers canvas of the source; the target places it with its own servers.",
	},
	"server_settings": {
		"server_id":                              "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"is_reachable":                           "Runtime state: the target sets it again when it manages the server.",
		"is_usable":                              "Runtime state: the target sets it again when it manages the server.",
		"force_disabled":                         "Runtime state: the target sets it again when it manages the server.",
		"is_sentinel_enabled":                    "The target enables Sentinel when it claims the server.",
		"is_sentinel_debug_enabled":              "The target enables Sentinel when it claims the server.",
		"sentinel_token":                         "The target makes a new Sentinel token when it claims the server.",
		"sentinel_custom_url":                    "The target sets its own URL when it claims the server.",
		"cloudflare_tunnel_integration_token_id": "Exported as cloudflare_tunnel_integration_token_uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"patch_check_result":                     "Runtime state: the target sets it again when it manages the server.",
		"patch_check_error":                      "Runtime state: the target sets it again when it manages the server.",
		"patch_checked_at":                       "Runtime state: the target sets it again when it manages the server.",
		"image_candidate_scans_today":            "Runtime state: the target sets it again when it manages the server.",
		"image_candidate_scans_date":             "Runtime state: the target sets it again when it manages the server.",
		"ssh_host_key_pending":                   "A host key that did not match; the target reads the key again over its own connection.",
	},
	"private_keys": {
		"team_id": "The target imports into one of its own teams.",
	},
	"standalone_dockers": {
		"server_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"swarm_dockers": {
		"server_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"cloud_provider_tokens": {
		"team_id": "The target imports into one of its own teams.",
	},
	"integration_tokens": {
		"team_id": "The target imports into one of its own teams.",
	},
	"dns_provider_zones": {
		"integration_token_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"managed_dns_records": {
		"team_id":              "The target imports into one of its own teams.",
		"integration_token_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"dns_provider_zone_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"managed_dns_record_references": {
		"managed_dns_record_id": "The reference is part of its record in the bundle.",
		"resource_type":         "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"resource_id":           "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"secret_manager_links": {
		"resourceable_type":    "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"resourceable_id":      "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"integration_token_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"ssl_certificates": {
		"server_id":     "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"resource_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"resource_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"image_scan_policies": {
		"uuid":       "The target makes its own ID.",
		"scope_type": "Exported as scope_kind and scope_uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"scope_id":   "Exported as scope_kind and scope_uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"image_scan_ignores": {
		"uuid":          "The target makes its own ID.",
		"team_id":       "The target imports into one of its own teams.",
		"resource_type": "Exported as resource_kind and resource_uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"resource_id":   "Exported as resource_kind and resource_uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"created_by":    "A user of the source instance; the target leaves it empty.",
	},
	"github_apps": {
		"team_id":        "The target imports into one of its own teams.",
		"private_key_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"github_runner_configs": {
		"server_id":     "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"github_app_id": "Exported as github_app_uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"gitlab_apps": {
		"team_id":        "The target imports into one of its own teams.",
		"private_key_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"gitea_apps": {
		"team_id":        "The target imports into one of its own teams.",
		"private_key_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"s3_storages": {
		"team_id":             "The target imports into one of its own teams.",
		"private_key_id":      "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"unusable_email_sent": "Runtime state: the target sets it again when it manages the server.",
	},
	"projects": {
		"team_id":            "The target imports into one of its own teams.",
		"icon_path":          "The icon file is exported as `icon` (base64 content). The target stores it in its own icon storage and sets the path.",
		"icon_storage_type":  "The target uses its own default icon storage. See icon_path.",
		"icon_s3_storage_id": "The target uses its own default icon storage. See icon_path.",
		"canvas_position":    "Place of the project on the projects canvas of the source; the target places it with its own projects.",
	},
	"environments": {
		"project_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"resource_links": {
		"environment_id": "The link is part of its environment in the bundle.",
		"source_type":    "Exported as source.kind and source.uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"source_id":      "Exported as source.kind and source.uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"target_type":    "Exported as target.kind and target.uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"target_id":      "Exported as target.kind and target.uuid. The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"created_by":     "A user of the source instance; the target leaves it empty.",
	},
	"shared_environment_variables": {
		"type":           "The scope follows from the place of the variable in the bundle.",
		"team_id":        "The target imports into one of its own teams.",
		"project_id":     "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"server_id":      "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"version":        "The Coolify version that created the variable; the target sets its own.",
	},
	"applications": {
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"source_type":      "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"source_id":        "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"private_key_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"application_settings": {
		"application_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"application_previews": {
		"application_id":        "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"last_online_at":        "Runtime state: the target sets it again when it manages the server.",
		"domain_dns_statuses":   "Runtime state: the target sets it again when it manages the server.",
		"restart_count":         "Runtime state: the target sets it again when it manages the server.",
		"restart_limit_reached": "Runtime state: the target sets it again when it manages the server.",
		"last_restart_at":       "Runtime state: the target sets it again when it manages the server.",
		"last_restart_type":     "Runtime state: the target sets it again when it manages the server.",
	},
	"environment_variables": {
		"resourceable_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"resourceable_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"local_persistent_volumes": {
		"resource_type":        "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"resource_id":          "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"standalone_sqlite_id": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"container_id":         "Not used: only listed in $fillable.",
	},
	"local_file_volumes": {
		"resource_type":    "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"resource_id":      "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"variable_fs_path": "Runtime state: the target sets it again when it manages the server.",
		"fs_path_hash":     "The target computes it from fs_path.",
	},
	"scheduled_tasks": {
		"team_id":              "The target imports into one of its own teams.",
		"application_id":       "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"service_id":           "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"consecutive_failures": "Runtime state: the target sets it again when it manages the server.",
		"failing_since":        "Runtime state: the target sets it again when it manages the server.",
	},
	"tags": {
		"team_id": "The target imports into one of its own teams.",
	},
	"scheduled_database_backups": {
		"team_id":           "The target imports into one of its own teams.",
		"database_type":     "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"database_id":       "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"s3_storage_id":     "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"last_execution_at": "Execution history of the source.",
	},
	"scheduled_volume_backups": {
		"team_id":         "The target imports into one of its own teams.",
		"backupable_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"backupable_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"s3_storage_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"services": {
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"server_id":        "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
	},
	"service_applications": {
		"service_id":              "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"is_removed_from_compose": "The target sets it again when it parses the Docker Compose file of the service.",
	},
	"service_databases": {
		"service_id":              "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"is_removed_from_compose": "The target sets it again when it parses the Docker Compose file of the service.",
	},
	"standalone_postgresqls": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
	},
	"standalone_mysqls": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
	},
	"standalone_mariadbs": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
	},
	"standalone_mongodbs": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
	},
	"standalone_redis": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
	},
	"standalone_keydbs": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
	},
	"standalone_dragonflies": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
	},
	"standalone_clickhouses": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
	},
	"standalone_sqlites": {
		"destination_type": "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"destination_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"environment_id":   "The bundle links the record by UUID or by its place in the bundle; the target sets its own ID.",
		"config_hash":      "Calculated again when the target starts the database.",
		"is_public":        "Not used: SQLite has no public port.",
	},
}

// AlwaysNotExportedColumns are created on the target instance for every record.
var AlwaysNotExportedColumns = []string{"id", "created_at", "updated_at", "deleted_at"}

// NotTransferredModels is the decision for every model that a server transfer does not move.
var NotTransferredModels = []NotTransferredEntry{
	{Model: "Team", Table: "teams", Reason: "Instance-wide: the target imports into one of its own teams."},
	{Model: "User", Table: "users", Reason: "Instance-wide: users are not moved with a server."},
	{Model: "TeamInvitation", Table: "team_invitations", Reason: "Team data, not server data."},
	{Model: "Subscription", Table: "subscriptions", Reason: "Billing of the source instance."},
	{Model: "InstanceSettings", Table: "instance_settings", Reason: "Settings of the source instance."},
	{Model: "OauthSetting", Table: "oauth_settings", Reason: "Settings of the source instance."},
	{Model: "OauthIdentity", Table: "oauth_identities", Reason: "User login data of the source instance."},
	{Model: "PersonalAccessToken", Table: "personal_access_tokens", Reason: "API tokens of the source instance."},
	{Model: "UserChangelogRead", Table: "user_changelog_reads", Reason: "User data of the source instance."},
	{Model: "Star", Table: "stars", Reason: "User data of the source instance: users are not moved with a server."},
	{Model: "AuditEvent", Table: "audit_events", Reason: "Audit log of the source instance."},
	{Model: "NotificationThrottle", Table: "notification_throttles", Reason: "Runtime state of the source instance."},
	{Model: "ScheduledJobState", Table: "scheduled_job_states", Reason: "Scheduler state of the source instance."},
	{Model: "ScheduledJobDelivery", Table: "scheduled_job_deliveries", Reason: "Scheduler state of the source instance."},
	{Model: "EmailNotificationSettings", Table: "email_notification_settings", Reason: "Team notification settings, not server data."},
	{Model: "DiscordNotificationSettings", Table: "discord_notification_settings", Reason: "Team notification settings, not server data."},
	{Model: "SlackNotificationSettings", Table: "slack_notification_settings", Reason: "Team notification settings, not server data."},
	{Model: "TelegramNotificationSettings", Table: "telegram_notification_settings", Reason: "Team notification settings, not server data."},
	{Model: "PushoverNotificationSettings", Table: "pushover_notification_settings", Reason: "Team notification settings, not server data."},
	{Model: "WebhookNotificationSettings", Table: "webhook_notification_settings", Reason: "Team notification settings, not server data."},
	{Model: "CloudInitScript", Table: "cloud_init_scripts", Reason: "Team server-creation templates, not server data."},
	{Model: "ProjectSetting", Table: "project_settings", Reason: "Created with the project on the target; it has no settings of its own yet."},
	{Model: "ApplicationDeploymentQueue", Table: "application_deployment_queues", Reason: "Deployment history."},
	{Model: "ImageScan", Table: "image_scans", Reason: "Rebuilt by the next rescan."},
	{Model: "ImageSbom", Table: "image_sboms", Reason: "Rebuilt by the next rescan."},
	{Model: "ServerHostScan", Table: "server_host_scans", Reason: "Rebuilt by the next host scan on the target."},
	{Model: "ImageScanNotificationState", Table: "image_scan_notification_states", Reason: "Notification state restarts as a baseline after a transfer."},
	{Model: "ScheduledTaskExecution", Table: "scheduled_task_executions", Reason: "Execution history."},
	{Model: "ScheduledDatabaseBackupExecution", Table: "scheduled_database_backup_executions", Reason: "Execution history."},
	{Model: "ScheduledVolumeBackupExecution", Table: "scheduled_volume_backup_executions", Reason: "Execution history."},
	{Model: "DatabaseBackupS3Replica", Table: "database_backup_s3_replicas", Reason: "Backup history."},
	{Model: "VolumeBackupS3Replica", Table: "volume_backup_s3_replicas", Reason: "Backup history."},
	{Model: "DockerCleanupExecution", Table: "docker_cleanup_executions", Reason: "Execution history."},
	{Model: "GithubRunnerExecution", Table: "github_runner_executions", Reason: "Execution history. The source stops tracking the runners of the server when it is transferred."},
}

// UntransferredTables are the tables that belong to no transferred model: framework
// bookkeeping and pivots whose data another bundle key carries.
var UntransferredTables = map[string]string{
	"activity_log":                         "Framework activity log of the source instance.",
	"additional_destinations":              "Pivot of applications to their additional destinations; each destination link is exported with the application.",
	"failed_jobs":                          "Queue state of the source instance.",
	"migrations":                           "Schema bookkeeping of the instance.",
	"passkeys":                             "User login data of the source instance.",
	"password_reset_tokens":                "User login data of the source instance.",
	"scheduled_database_backup_s3_storage": "Pivot of a backup to its extra S3 storages; the bundle carries s3_storage_uuids.",
	"scheduled_volume_backup_s3_storage":   "Pivot of a volume backup to its extra S3 storages; the bundle carries s3_storage_uuids.",
	"sessions":                             "Login sessions of the source instance.",
	"taggables":                            "Pivot of tags to resources; the tags are exported with each resource.",
	"team_user":                            "Team membership of the source instance.",
}
