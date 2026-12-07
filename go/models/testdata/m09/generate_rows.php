<?php

/**
 * Builds the M-09 model rows (services, their applications and databases)
 * with the real PHP models and casts. The Go test inserts the raw attributes,
 * reads them through its models, updates them, and asks verify_rows.php to
 * read the rows back through these same models.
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

use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;

$createdAt = '2026-02-03 04:05:06';
$onlineAt = '2026-02-04 05:06:07';

$parents = [
    'teams' => [
        [
            'id' => 9,
            'name' => 'Analytical Engines Team',
            'description' => 'Owns the stacks',
            'personal_team' => true,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ],
        [
            'id' => 10,
            'name' => 'Other Team',
            'description' => null,
            'personal_team' => false,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ],
    ],
    'projects' => [
        [
            'id' => 3,
            'uuid' => 'projectpublicid00000003',
            'name' => 'Blog',
            'description' => null,
            'team_id' => 9,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ],
        [
            'id' => 4,
            'uuid' => 'projectpublicid00000004',
            'name' => 'Elsewhere',
            'description' => null,
            'team_id' => 10,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ],
    ],
    'environments' => [
        [
            'id' => 5,
            'uuid' => 'environmentpublicid005',
            'name' => 'production',
            'project_id' => 3,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ],
        [
            'id' => 6,
            'uuid' => 'environmentpublicid006',
            'name' => 'production',
            'project_id' => 4,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ],
    ],
    'servers' => [
        [
            'id' => 12,
            'uuid' => 'serverpublicid00000012',
            'name' => 'Production',
            'description' => 'Primary host',
            'ip' => '203.0.113.12',
            'port' => 22,
            'user' => 'root',
            'team_id' => 9,
            'private_key_id' => 4,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ],
    ],
];

$service = new Service;
$service->forceFill([
    'id' => 101,
    'uuid' => 'servicepublicid0000101',
    'name' => 'WordPress stack',
    'environment_id' => 5,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'server_id' => 12,
    'description' => 'Blog and its database',
    'docker_compose_raw' => "services:\n  wordpress:\n    image: wordpress:6\n",
    'docker_compose' => "services:\n  wordpress:\n    image: wordpress:6\n    labels:\n      - 'traefik.http.routers.wordpress.rule=Host(`blog.example.com`)'\n",
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 21,
    'connect_to_docker_network' => true,
    'config_hash' => 'hash-before-update',
    'service_type' => 'wordpress',
    'is_container_label_escape_enabled' => false,
    'compose_parsing_version' => '5',
    'redact_all_env_values_in_logs' => false,
    'is_maintenance_enabled' => true,
    'maintenance_page' => '<h1>Down for a moment</h1>',
    'include_coolify_default_variables' => false,
]);

$analytics = new Service;
$analytics->forceFill([
    'id' => 104,
    'uuid' => 'servicepublicid0000104',
    'name' => 'Analytics stack',
    'environment_id' => 5,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'server_id' => 12,
    'description' => null,
    'docker_compose_raw' => "services:\n  umami:\n    image: ghcr.io/umami-software/umami:postgresql-latest\n",
    'connect_to_docker_network' => false,
    'service_type' => 'umami',
    'is_container_label_escape_enabled' => true,
    'compose_parsing_version' => '5',
    'redact_all_env_values_in_logs' => true,
    'is_maintenance_enabled' => false,
    'include_coolify_default_variables' => true,
]);

$old = new Service;
$old->forceFill([
    'id' => 102,
    'uuid' => 'servicepublicid0000102',
    'name' => 'Old stack',
    'environment_id' => 5,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'server_id' => 12,
    'description' => 'Removed',
    'docker_compose_raw' => "services:\n  ghost:\n    image: ghost:5\n",
    'connect_to_docker_network' => false,
    'is_container_label_escape_enabled' => true,
    'compose_parsing_version' => '3',
    'redact_all_env_values_in_logs' => true,
    'is_maintenance_enabled' => false,
    'include_coolify_default_variables' => true,
    'deleted_at' => $createdAt,
]);

$foreign = new Service;
$foreign->forceFill([
    'id' => 103,
    'uuid' => 'servicepublicid0000103',
    'name' => 'Other team stack',
    'environment_id' => 6,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'server_id' => null,
    'description' => null,
    'docker_compose_raw' => "services:\n  registry:\n    image: registry:2\n",
    'connect_to_docker_network' => false,
    'service_type' => 'registry',
    'is_container_label_escape_enabled' => true,
    'compose_parsing_version' => '5',
    'redact_all_env_values_in_logs' => true,
    'is_maintenance_enabled' => false,
    'include_coolify_default_variables' => true,
]);

$wordpress = new ServiceApplication;
$wordpress->forceFill([
    'id' => 201,
    'uuid' => 'applicationpublicid0201',
    'name' => 'wordpress',
    'human_name' => 'WordPress',
    'description' => 'The blog itself',
    'fqdn' => 'https://blog.example.com,https://www.example.com',
    'ports' => '8080',
    'exposes' => '8080',
    'status' => 'running:healthy',
    'service_id' => 101,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'exclude_from_status' => false,
    'required_fqdn' => true,
    'image' => 'wordpress:6',
    'is_log_drain_enabled' => false,
    'is_include_timestamps' => true,
    'is_gzip_enabled' => true,
    'is_stripprefix_enabled' => false,
    'last_online_at' => $onlineAt,
    'is_migrated' => false,
    'noindex_domains' => ['https://blog.example.com'],
    'domain_dns_statuses' => ['https://blog.example.com' => ['ok' => true, 'records' => ['A']]],
    'redirect' => 'www',
    'is_force_https_enabled' => true,
    'restart_count' => 2,
    'max_restart_count' => 10,
    'restart_limit_reached' => false,
    'domain_port_overrides' => ['https://blog.example.com' => 8443],
    'traefik_certificate_resolver' => 'letsencrypt',
    'is_permanent_redirect_enabled' => true,
    'is_removed_from_compose' => false,
]);

$adminer = new ServiceApplication;
$adminer->forceFill([
    'id' => 202,
    'uuid' => 'applicationpublicid0202',
    'name' => 'adminer',
    'human_name' => null,
    'description' => null,
    'fqdn' => null,
    'status' => 'exited:unhealthy',
    'service_id' => 101,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'exclude_from_status' => true,
    'required_fqdn' => false,
    'image' => 'adminer:4',
    'is_gzip_enabled' => false,
    'is_stripprefix_enabled' => true,
    'last_online_at' => $onlineAt,
    'is_force_https_enabled' => false,
    'restart_count' => 0,
    'max_restart_count' => 0,
    'restart_limit_reached' => false,
    'is_permanent_redirect_enabled' => false,
    'is_removed_from_compose' => true,
]);

$registry = new ServiceApplication;
$registry->forceFill([
    'id' => 203,
    'uuid' => 'applicationpublicid0203',
    'name' => 'registry',
    'status' => 'running:healthy',
    'service_id' => 103,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'image' => 'registry:2',
    'last_online_at' => $onlineAt,
]);

$mysql = new ServiceDatabase;
$mysql->forceFill([
    'id' => 301,
    'uuid' => 'databasepublicid00301',
    'name' => 'mysql',
    'human_name' => 'MySQL',
    'description' => 'Stores the posts',
    'ports' => '3306',
    'exposes' => '3306',
    'status' => 'running:healthy',
    'service_id' => 101,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'exclude_from_status' => false,
    'image' => 'mysql:8.4',
    'public_port' => null,
    'is_public' => false,
    'is_log_drain_enabled' => true,
    'is_include_timestamps' => false,
    'is_gzip_enabled' => true,
    'is_stripprefix_enabled' => true,
    'last_online_at' => $onlineAt,
    'is_migrated' => true,
    'custom_type' => null,
    'public_port_timeout' => 1800,
    'is_removed_from_compose' => false,
]);

$timescale = new ServiceDatabase;
$timescale->forceFill([
    'id' => 302,
    'uuid' => 'databasepublicid00302',
    'name' => 'timescale',
    'status' => 'exited',
    'service_id' => 101,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'image' => 'timescale/timescaledb:latest-pg17',
    'public_port' => 5432,
    'is_public' => true,
    'last_online_at' => $onlineAt,
    'public_port_timeout' => 3600,
    'is_removed_from_compose' => false,
]);

$foreignDatabase = new ServiceDatabase;
$foreignDatabase->forceFill([
    'id' => 303,
    'uuid' => 'databasepublicid00303',
    'name' => 'elsewhere-db',
    'status' => 'running:healthy',
    'service_id' => 103,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'image' => 'postgres:17',
    'last_online_at' => $onlineAt,
]);

// name and image read their "original" attribute in the PHP accessors, which
// a model built with forceFill has not populated, so take those raw.
$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = in_array($key, ['name', 'image'], true)
            ? ($model->getAttributes()[$key] ?? null)
            : $model->{$key};
    }

    return $values;
};

$rows = [
    'services' => [
        'id' => 101,
        'raw' => $service->getAttributes(),
        'plain' => $plain([
            'uuid', 'name', 'environment_id', 'server_id', 'description',
            'docker_compose_raw', 'docker_compose', 'destination_type', 'destination_id',
            'connect_to_docker_network', 'config_hash', 'service_type',
            'is_container_label_escape_enabled', 'compose_parsing_version',
            'redact_all_env_values_in_logs', 'is_maintenance_enabled', 'maintenance_page',
            'include_coolify_default_variables',
        ], $service),
    ],
    'service_applications' => [
        'id' => 201,
        'raw' => $wordpress->getAttributes(),
        'plain' => $plain([
            'uuid', 'name', 'human_name', 'description', 'fqdn', 'ports', 'exposes',
            'status', 'service_id', 'exclude_from_status', 'required_fqdn', 'image',
            'is_log_drain_enabled', 'is_include_timestamps', 'is_gzip_enabled',
            'is_stripprefix_enabled', 'last_online_at', 'is_migrated', 'noindex_domains',
            'domain_dns_statuses', 'redirect', 'is_force_https_enabled', 'restart_count',
            'max_restart_count', 'restart_limit_reached', 'domain_port_overrides',
            'traefik_certificate_resolver', 'is_permanent_redirect_enabled',
            'is_removed_from_compose',
        ], $wordpress),
    ],
    'service_databases' => [
        'id' => 301,
        'raw' => $mysql->getAttributes(),
        'plain' => $plain([
            'uuid', 'name', 'human_name', 'description', 'ports', 'exposes', 'status',
            'service_id', 'exclude_from_status', 'image', 'public_port', 'is_public',
            'is_log_drain_enabled', 'is_include_timestamps', 'is_gzip_enabled',
            'is_stripprefix_enabled', 'last_online_at', 'is_migrated', 'custom_type',
            'public_port_timeout', 'is_removed_from_compose',
        ], $mysql),
    ],
];

$extra = [
    'services' => [
        ['id' => 104, 'raw' => $analytics->getAttributes()],
        ['id' => 102, 'raw' => $old->getAttributes()],
        ['id' => 103, 'raw' => $foreign->getAttributes()],
    ],
    'service_applications' => [
        ['id' => 202, 'raw' => $adminer->getAttributes()],
        ['id' => 203, 'raw' => $registry->getAttributes()],
    ],
    'service_databases' => [
        ['id' => 302, 'raw' => $timescale->getAttributes()],
        ['id' => 303, 'raw' => $foreignDatabase->getAttributes()],
    ],
];

echo json_encode([
    'app_key' => $appKey,
    'parents' => $parents,
    'rows' => $rows,
    'extra' => $extra,
], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
