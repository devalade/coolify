<?php

/**
 * Builds the M-03 model rows (servers, settings, keys, destinations, host
 * scans, certificates) with the real PHP models and casts. The Go test inserts
 * the raw attributes, reads them through its models, updates them, and asks
 * verify_rows.php to read the rows back through these same models.
 *
 * Usage:
 *   php generate_rows.php /path/to/vendor/autoload.php > php_rows.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$appKey = 'base64:'.base64_encode(random_bytes(32));
putenv('APP_KEY='.$appKey);
$_ENV['APP_KEY'] = $appKey;
$_SERVER['APP_KEY'] = $appKey;
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\ServerHostScan;
use App\Models\ServerSetting;
use App\Models\SslCertificate;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Models\Team;

$createdAt = '2026-01-02 03:04:05';
$scannedAt = '2026-01-03 04:05:06';

$keyA = generateSSHKey('ed25519');
$keyB = generateSSHKey('ed25519');
$keyC = generateSSHKey('ed25519');

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'description' => 'Owns the servers',
    'personal_team' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$keyArow = new PrivateKey;
$keyArow->forceFill([
    'id' => 4,
    'uuid' => 'privatekeypublicid0004',
    'name' => 'Production key',
    'description' => 'Reaches production',
    'private_key' => $keyA['private'],
    'is_git_related' => false,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'fingerprint' => PrivateKey::generateFingerprint($keyA['private']),
]);

$keyBrow = new PrivateKey;
$keyBrow->forceFill([
    'id' => 5,
    'uuid' => 'privatekeypublicid0005',
    'name' => 'Git key',
    'description' => null,
    'private_key' => $keyB['private'],
    'is_git_related' => true,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'fingerprint' => PrivateKey::generateFingerprint($keyB['private']),
]);

$server = new Server;
$server->forceFill([
    'id' => 12,
    'uuid' => 'serverpublicid00000012',
    'name' => 'Production',
    'description' => 'Primary host',
    'ip' => '[2A01:04F8::0001]',
    'port' => '2222abc',
    'user' => 'root;rm -rf /',
    'team_id' => 9,
    'private_key_id' => 4,
    'proxy' => [
        'type' => 'TRAEFIK',
        'redirect_enabled' => false,
        'redirect_url' => 'https://example.com',
        'status' => 'running',
    ],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 2,
    'high_disk_usage_notification_sent' => false,
    'log_drain_notification_sent' => true,
    'swarm_cluster' => 3,
    'validation_logs' => 'All checks passed',
    'sentinel_updated_at' => $createdAt,
    'ip_previous' => '203.0.113.9',
    'hetzner_server_id' => 42,
    'cloud_provider_token_id' => 3,
    'hetzner_server_status' => 'running',
    'is_validating' => true,
    'detected_traefik_version' => 'v3.5.0',
    'traefik_outdated_info' => [
        'current' => '3.5.0',
        'latest' => '3.5.2',
        'type' => 'patch_update',
        'checked_at' => '2026-01-02T03:04:05Z',
    ],
    'server_metadata' => ['os' => 'ubuntu', 'kernel' => '6.8'],
    'vultr_instance_id' => 'vultr-instance-1',
    'vultr_instance_status' => 'active',
    'digitalocean_droplet_id' => 88,
    'digitalocean_droplet_status' => 'active',
    'hostinger_virtual_machine_id' => 77,
    'hostinger_virtual_machine_status' => 'running',
    'sentinel_waiting_since' => $createdAt,
    'proxy_error_page' => '<h1>Maintenance</h1>',
    'canvas_position' => ['x' => 10, 'y' => 20],
]);

$transferred = new Server;
$transferred->forceFill([
    'id' => 13,
    'uuid' => 'serverpublicid00000013',
    'name' => 'Transferred host',
    'description' => null,
    'ip' => '203.0.113.13',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 5,
    'proxy' => ['type' => 'CADDY', 'redirect_enabled' => true, 'status' => 'exited'],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
    'server_metadata' => ['transfer' => ['status' => 'transferred', 'target' => 'https://other.example.com']],
]);

$builder = new Server;
$builder->forceFill([
    'id' => 15,
    'uuid' => 'serverpublicid00000015',
    'name' => 'Builder',
    'description' => 'Builds only',
    'ip' => '203.0.113.15',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 5,
    'proxy' => ['type' => 'NONE', 'redirect_enabled' => true],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
]);

$deleted = new Server;
$deleted->forceFill([
    'id' => 14,
    'uuid' => 'serverpublicid00000014',
    'name' => 'Old host',
    'description' => 'Removed',
    'ip' => '203.0.113.14',
    'port' => 22,
    'user' => 'deploy',
    'team_id' => 9,
    'private_key_id' => 4,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
    'deleted_at' => $createdAt,
]);

$localhost = new Server;
$localhost->forceFill([
    'id' => 0,
    'uuid' => 'serverpublicid00000000',
    'name' => 'localhost',
    'description' => 'Coolify host',
    'ip' => 'host.docker.internal',
    'port' => 22,
    'user' => 'root',
    'team_id' => 0,
    'private_key_id' => 4,
    'proxy' => ['type' => 'TRAEFIK', 'redirect_enabled' => true, 'status' => 'running'],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
]);

$settings = new ServerSetting;
$settings->forceFill([
    'id' => 41,
    'server_id' => 12,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_swarm_manager' => false,
    'is_jump_server' => false,
    'is_build_server' => false,
    'is_reachable' => true,
    'is_usable' => true,
    'wildcard_domain' => '*.example.com',
    'is_cloudflare_tunnel' => false,
    'is_logdrain_newrelic_enabled' => true,
    'logdrain_newrelic_license_key' => 'newrelic-secret',
    'logdrain_newrelic_base_uri' => 'https://log-api.newrelic.com',
    'is_logdrain_axiom_enabled' => false,
    'logdrain_axiom_dataset_name' => 'coolify',
    'logdrain_axiom_api_key' => 'xaat-axiom-secret',
    'is_swarm_worker' => false,
    'is_logdrain_custom_enabled' => false,
    'logdrain_custom_config' => 'custom log config',
    'logdrain_custom_config_parser' => 'json',
    'concurrent_builds' => 4,
    'dynamic_timeout' => 1800,
    'force_disabled' => false,
    'is_metrics_enabled' => true,
    'generate_exact_labels' => false,
    'force_docker_cleanup' => true,
    'docker_cleanup_frequency' => '0 0 * * *',
    'docker_cleanup_threshold' => 70,
    'server_timezone' => 'Europe/Paris',
    'delete_unused_volumes' => true,
    'delete_unused_networks' => false,
    'is_sentinel_enabled' => true,
    'sentinel_token' => 'sentinel-token-secret',
    'sentinel_metrics_refresh_rate_seconds' => 15,
    'sentinel_metrics_history_days' => 14,
    'sentinel_push_interval_seconds' => 30,
    'sentinel_custom_url' => 'http://coolify:8080',
    'server_disk_usage_notification_threshold' => 75,
    'is_sentinel_debug_enabled' => true,
    'server_disk_usage_check_frequency' => '0 23 * * *',
    'is_terminal_enabled' => true,
    'deployment_queue_limit' => 10,
    'disable_application_image_retention' => false,
    'connection_timeout' => 15,
    'is_traffic_analytics_enabled' => true,
    'geoip_maxmind_license_key' => 'maxmind-secret',
    'traffic_topn' => 25,
    'traffic_sample_threshold' => 5,
    'traffic_retention_1h_days' => 10,
    'traffic_retention_1d_days' => 200,
    'is_geoip_enabled' => true,
    'geoip_refresh_days' => 21,
    'docker_version' => '27.3.1',
    'docker_version_checked_at' => $createdAt,
    'compose_version' => '2.29.7',
    'compose_version_checked_at' => $createdAt,
    'backup_compression_cpu_percentage' => 30,
    'server_role' => 'deployment',
    'is_logdrain_cloudwatch_enabled' => false,
    'logdrain_cloudwatch_region' => 'eu-west-1',
    'logdrain_cloudwatch_group' => 'coolify',
    'logdrain_cloudwatch_stream_prefix' => 'server',
    'server_disk_usage_notification_interval_hours' => 12,
    'traffic_ip_mode' => 'full',
    'traefik_certificate_resolver' => 'letsencrypt',
    'patch_check_frequency' => '0 4 * * *',
    'patch_check_result' => ['total_updates' => 7, 'security_updates' => 2, 'reboot_required' => false],
    'patch_check_error' => null,
    'patch_checked_at' => $createdAt,
    'is_auto_security_updates_enabled' => false,
    'auto_security_updates_time' => '03:00',
    'logdrain_axiom_domain' => 'eu-central-1.aws.edge.axiom.co',
    'is_image_scan_enabled' => true,
    'image_candidate_scans_today' => 3,
    'image_candidate_scans_date' => '2026-01-02',
    'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEbE4P1xdLxAHhk4dUxZrW7Rxd89635g4OMfGdbBww/Q',
    'ssh_host_key_source' => 'tofu',
    'ssh_host_key_trusted_at' => $createdAt,
    'ssh_host_key_pending' => null,
    'is_ssh_host_key_check_disabled' => false,
    'is_ssh_host_key_check_enforced' => true,
    'image_scan_memory_mb' => 2048,
    'image_scan_syft_timeout' => 1200,
    'image_scan_grype_timeout' => 1200,
    'image_scan_cpus' => 1.25,
    'public_ipv4' => '203.0.113.12',
    'public_ipv6' => '2a01:4f8::12',
]);

$swarmSettings = new ServerSetting;
$swarmSettings->forceFill([
    'id' => 42,
    'server_id' => 13,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_swarm_manager' => true,
    'is_build_server' => true,
    'is_reachable' => false,
    'is_usable' => true,
    'is_swarm_worker' => false,
    'server_role' => null,
    'force_disabled' => true,
    'is_sentinel_enabled' => false,
    'sentinel_token' => 'transferred-sentinel-secret',
    'traffic_ip_mode' => 'off',
]);

$deletedSettings = new ServerSetting;
$deletedSettings->forceFill([
    'id' => 43,
    'server_id' => 14,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_reachable' => false,
    'is_usable' => false,
    'is_build_server' => false,
    'server_role' => 'both',
    'sentinel_token' => 'old-sentinel-secret',
]);

$localhostSettings = new ServerSetting;
$localhostSettings->forceFill([
    'id' => 44,
    'server_id' => 0,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_reachable' => true,
    'is_usable' => true,
    'is_build_server' => false,
    'server_role' => 'both',
    'sentinel_token' => 'localhost-sentinel-secret',
    'sentinel_custom_url' => 'http://coolify:8080',
]);

$builderSettings = new ServerSetting;
$builderSettings->forceFill([
    'id' => 45,
    'server_id' => 15,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_reachable' => true,
    'is_usable' => true,
    'is_build_server' => true,
    'server_role' => null,
    'is_swarm_worker' => false,
    'force_disabled' => false,
    'sentinel_token' => 'builder-sentinel-secret',
    'traffic_ip_mode' => 'full',
]);

$standalone = new StandaloneDocker;
$standalone->forceFill([
    'id' => 21,
    'name' => 'coolify',
    'uuid' => 'destinationpublicid0021',
    'network' => 'coolify',
    'server_id' => 12,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$oldStandalone = new StandaloneDocker;
$oldStandalone->forceFill([
    'id' => 22,
    'name' => 'old',
    'uuid' => 'destinationpublicid0022',
    'network' => 'coolify',
    'server_id' => 14,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$swarm = new SwarmDocker;
$swarm->forceFill([
    'id' => 31,
    'name' => 'coolify-overlay',
    'uuid' => 'destinationpublicid0031',
    'network' => 'coolify-overlay',
    'server_id' => 13,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$scan = new ServerHostScan;
$scan->forceFill([
    'id' => 61,
    'server_id' => 12,
    'error_code' => 'timeout',
    'error_context' => ['server' => 'Production', 'step' => 'grype'],
    'eol' => ['eol' => false, 'name' => 'Ubuntu 24.04'],
    'summary' => [
        'critical' => 1,
        'high' => 2,
        'medium' => 3,
        'low' => 4,
        'unknown' => 0,
        'fixable' => 3,
        'exploited' => 1,
        'likely' => 0,
        'total' => 10,
    ],
    'findings' => [
        ['id' => 'CVE-2026-0001', 'severity' => 'critical', 'package' => 'openssl'],
        ['id' => 'CVE-2026-0002', 'severity' => 'high', 'package' => 'curl'],
    ],
    'findings_truncated' => true,
    'grype_db_built_at' => $createdAt,
    'scanned_at' => $scannedAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$olderScan = new ServerHostScan;
$olderScan->forceFill([
    'id' => 62,
    'server_id' => 13,
    'error_code' => null,
    'error_context' => null,
    'eol' => null,
    'summary' => ['critical' => 0, 'high' => 0, 'medium' => 0, 'low' => 0, 'unknown' => 0, 'fixable' => 0, 'exploited' => 0, 'likely' => 0, 'total' => 0],
    'findings' => null,
    'findings_truncated' => false,
    'grype_db_built_at' => $scannedAt,
    'scanned_at' => $scannedAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$certificate = new SslCertificate;
$certificate->forceFill([
    'id' => 51,
    'ssl_certificate' => "-----BEGIN CERTIFICATE-----\nMIIBcertificate\n-----END CERTIFICATE-----",
    'ssl_private_key' => "-----BEGIN PRIVATE KEY-----\nMIIBprivatekey\n-----END PRIVATE KEY-----",
    'configuration_dir' => '/data/coolify/proxy/certs',
    'mount_path' => '/etc/ssl/certs',
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 5,
    'server_id' => 12,
    'common_name' => 'example.com',
    'subject_alternative_names' => ['example.com', 'www.example.com'],
    'valid_until' => '2027-01-02 03:04:05',
    'is_ca_certificate' => false,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$caCertificate = new SslCertificate;
$caCertificate->forceFill([
    'id' => 52,
    'ssl_certificate' => "-----BEGIN CERTIFICATE-----\nMIIBCAcertificate\n-----END CERTIFICATE-----",
    'ssl_private_key' => "-----BEGIN PRIVATE KEY-----\nMIIBcAprivatekey\n-----END PRIVATE KEY-----",
    'configuration_dir' => null,
    'mount_path' => null,
    'resource_type' => null,
    'resource_id' => null,
    'server_id' => 12,
    'common_name' => 'Coolify Local CA',
    'subject_alternative_names' => null,
    'valid_until' => '2036-01-02 03:04:05',
    'is_ca_certificate' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

$rows = [
    'teams' => [
        'id' => 9,
        'raw' => $team->getAttributes(),
        'plain' => $plain(['name'], $team),
    ],
    'private_keys' => [
        'id' => 4,
        'raw' => $keyArow->getAttributes(),
        'plain' => $plain([
            'uuid', 'name', 'description', 'private_key', 'is_git_related', 'team_id', 'fingerprint',
        ], $keyArow),
    ],
    'servers' => [
        'id' => 12,
        'raw' => $server->getAttributes(),
        'plain' => $plain([
            'uuid', 'name', 'description', 'ip', 'port', 'user', 'team_id', 'private_key_id',
            'proxy', 'unreachable_count', 'high_disk_usage_notification_sent',
            'log_drain_notification_sent', 'swarm_cluster', 'validation_logs',
            'sentinel_updated_at', 'ip_previous', 'hetzner_server_id', 'cloud_provider_token_id',
            'hetzner_server_status', 'is_validating', 'detected_traefik_version',
            'traefik_outdated_info', 'server_metadata', 'vultr_instance_id',
            'vultr_instance_status', 'digitalocean_droplet_id', 'digitalocean_droplet_status',
            'hostinger_virtual_machine_id', 'hostinger_virtual_machine_status',
            'sentinel_waiting_since', 'proxy_error_page', 'canvas_position',
        ], $server),
    ],
    'server_settings' => [
        'id' => 41,
        'raw' => $settings->getAttributes(),
        'plain' => $plain([
            'is_swarm_manager', 'is_jump_server', 'is_build_server', 'is_reachable', 'is_usable',
            'server_id', 'wildcard_domain', 'is_cloudflare_tunnel',
            'is_logdrain_newrelic_enabled', 'logdrain_newrelic_license_key',
            'logdrain_newrelic_base_uri', 'is_logdrain_axiom_enabled',
            'logdrain_axiom_dataset_name', 'logdrain_axiom_api_key', 'is_swarm_worker',
            'is_logdrain_custom_enabled', 'logdrain_custom_config',
            'logdrain_custom_config_parser', 'concurrent_builds', 'dynamic_timeout',
            'force_disabled', 'is_metrics_enabled', 'generate_exact_labels',
            'force_docker_cleanup', 'docker_cleanup_frequency', 'docker_cleanup_threshold',
            'server_timezone', 'delete_unused_volumes', 'delete_unused_networks',
            'is_sentinel_enabled', 'sentinel_token', 'sentinel_metrics_refresh_rate_seconds',
            'sentinel_metrics_history_days', 'sentinel_push_interval_seconds',
            'sentinel_custom_url', 'server_disk_usage_notification_threshold',
            'is_sentinel_debug_enabled', 'server_disk_usage_check_frequency',
            'is_terminal_enabled', 'deployment_queue_limit',
            'disable_application_image_retention', 'connection_timeout',
            'is_traffic_analytics_enabled', 'geoip_maxmind_license_key', 'traffic_topn',
            'traffic_sample_threshold', 'traffic_retention_1h_days', 'traffic_retention_1d_days',
            'is_geoip_enabled', 'geoip_refresh_days', 'docker_version',
            'docker_version_checked_at', 'compose_version', 'compose_version_checked_at',
            'backup_compression_cpu_percentage', 'server_role', 'is_logdrain_cloudwatch_enabled',
            'logdrain_cloudwatch_region', 'logdrain_cloudwatch_group',
            'logdrain_cloudwatch_stream_prefix',
            'server_disk_usage_notification_interval_hours', 'traffic_ip_mode',
            'traefik_certificate_resolver', 'patch_check_frequency', 'patch_check_result',
            'patch_check_error', 'patch_checked_at', 'is_auto_security_updates_enabled',
            'auto_security_updates_time', 'logdrain_axiom_domain', 'is_image_scan_enabled',
            'image_candidate_scans_today', 'image_candidate_scans_date', 'ssh_host_key',
            'ssh_host_key_source', 'ssh_host_key_trusted_at', 'ssh_host_key_pending',
            'is_ssh_host_key_check_disabled', 'is_ssh_host_key_check_enforced',
            'image_scan_memory_mb', 'image_scan_syft_timeout', 'image_scan_grype_timeout',
            'image_scan_cpus', 'public_ipv4', 'public_ipv6',
        ], $settings),
    ],
    'standalone_dockers' => [
        'id' => 21,
        'raw' => $standalone->getAttributes(),
        'plain' => $plain(['name', 'uuid', 'network', 'server_id'], $standalone),
    ],
    'swarm_dockers' => [
        'id' => 31,
        'raw' => $swarm->getAttributes(),
        'plain' => $plain(['name', 'uuid', 'network', 'server_id'], $swarm),
    ],
    'server_host_scans' => [
        'id' => 61,
        'raw' => $scan->getAttributes(),
        'plain' => $plain([
            'server_id', 'error_code', 'error_context', 'eol', 'summary', 'findings',
            'findings_truncated', 'grype_db_built_at', 'scanned_at',
        ], $scan),
    ],
    'ssl_certificates' => [
        'id' => 51,
        'raw' => $certificate->getAttributes(),
        'plain' => $plain([
            'ssl_certificate', 'ssl_private_key', 'configuration_dir', 'mount_path',
            'resource_type', 'resource_id', 'server_id', 'common_name',
            'subject_alternative_names', 'valid_until', 'is_ca_certificate',
        ], $certificate),
    ],
];

echo json_encode(
    [
        'app_key' => $appKey,
        'rows' => $rows,
        'extra' => [
            'private_keys' => [
                ['id' => 5, 'raw' => $keyBrow->getAttributes()],
            ],
            'servers' => [
                ['id' => 13, 'raw' => $transferred->getAttributes()],
                ['id' => 15, 'raw' => $builder->getAttributes()],
                ['id' => 14, 'raw' => $deleted->getAttributes()],
                ['id' => 0, 'raw' => $localhost->getAttributes()],
            ],
            'server_settings' => [
                ['id' => 42, 'raw' => $swarmSettings->getAttributes()],
                ['id' => 43, 'raw' => $deletedSettings->getAttributes()],
                ['id' => 44, 'raw' => $localhostSettings->getAttributes()],
                ['id' => 45, 'raw' => $builderSettings->getAttributes()],
            ],
            'standalone_dockers' => [
                ['id' => 22, 'raw' => $oldStandalone->getAttributes()],
            ],
            'server_host_scans' => [
                ['id' => 62, 'raw' => $olderScan->getAttributes()],
            ],
            'ssl_certificates' => [
                ['id' => 52, 'raw' => $caCertificate->getAttributes()],
            ],
        ],
        'keys' => [
            'a' => ['private' => $keyA['private'], 'fingerprint' => PrivateKey::generateFingerprint($keyA['private'])],
            'b' => ['private' => $keyB['private'], 'fingerprint' => PrivateKey::generateFingerprint($keyB['private'])],
            'c' => ['private' => $keyC['private'], 'fingerprint' => PrivateKey::generateFingerprint($keyC['private'])],
        ],
    ],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
