<?php

/**
 * Builds the M-08 model rows (standalone KeyDB, Dragonfly, ClickHouse and
 * SQLite databases, with the team, project, environment, server and
 * destination they hang from) with the real PHP models and casts. The Go test
 * inserts the raw attributes, reads them through its models, updates them, and
 * asks verify_rows.php to read the rows back through these same models.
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

use App\Models\Environment;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneSqlite;
use App\Models\Team;

$createdAt = '2026-02-03 04:05:06';
$lastOnlineAt = '2026-02-04 05:06:07';

$key = generateSSHKey('ed25519');

$team = new Team;
$team->forceFill([
    'id' => 19,
    'name' => 'Edge Databases Team',
    'description' => 'Owns the edge databases',
    'personal_team' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherTeam = new Team;
$otherTeam->forceFill([
    'id' => 20,
    'name' => 'Other Team',
    'description' => null,
    'personal_team' => false,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$project = new Project;
$project->forceFill([
    'id' => 33,
    'uuid' => 'projectpublicid00000033',
    'name' => 'Edge',
    'description' => 'Holds the edge databases',
    'team_id' => 19,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherProject = new Project;
$otherProject->forceFill([
    'id' => 34,
    'uuid' => 'projectpublicid00000034',
    'name' => 'Elsewhere',
    'description' => null,
    'team_id' => 20,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$environment = new Environment;
$environment->forceFill([
    'id' => 43,
    'uuid' => 'environmentpublicid0043',
    'name' => 'production',
    'project_id' => 33,
    'description' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherEnvironment = new Environment;
$otherEnvironment->forceFill([
    'id' => 44,
    'uuid' => 'environmentpublicid0044',
    'name' => 'production',
    'project_id' => 34,
    'description' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$privateKey = new PrivateKey;
$privateKey->forceFill([
    'id' => 5,
    'uuid' => 'privatekeypublicid0005',
    'name' => 'Edge key',
    'description' => null,
    'private_key' => $key['private'],
    'is_git_related' => false,
    'team_id' => 19,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'fingerprint' => PrivateKey::generateFingerprint($key['private']),
]);

$server = new Server;
$server->forceFill([
    'id' => 23,
    'uuid' => 'serverpublicid00000023',
    'name' => 'Edge',
    'description' => 'Hosts the edge databases',
    'ip' => '203.0.113.23',
    'port' => 22,
    'user' => 'root',
    'team_id' => 19,
    'private_key_id' => 5,
    'proxy' => ['type' => 'TRAEFIK', 'redirect_enabled' => true, 'status' => 'running'],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
]);

$serverSettings = new ServerSetting;
$serverSettings->forceFill([
    'id' => 63,
    'server_id' => 23,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_reachable' => true,
    'is_usable' => true,
    'is_build_server' => false,
    'is_swarm_worker' => false,
    'force_disabled' => false,
    'server_role' => 'deployment',
    'sentinel_token' => 'sentinel-token-secret',
]);

$destination = new StandaloneDocker;
$destination->forceFill([
    'id' => 53,
    'name' => 'coolify',
    'uuid' => 'destinationpublicid0053',
    'network' => 'coolify',
    'server_id' => 23,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$keydb = new StandaloneKeydb;
$keydb->forceFill([
    'id' => 201,
    'uuid' => 'databasepublicid00201',
    'name' => 'KeyDB cache',
    'description' => 'Holds the cache',
    'keydb_password' => 'keydb p@ss/word x',
    'keydb_conf' => 'maxmemory 64mb',
    'is_log_drain_enabled' => true,
    'is_include_timestamps' => true,
    'status' => 'running (healthy)',
    'image' => 'eqalpha/keydb:6.3',
    'is_public' => true,
    'public_port' => 63792,
    'ports_mappings' => '6380:6379',
    'limits_memory' => '256m',
    'limits_memory_swap' => '512m',
    'limits_memory_swappiness' => 20,
    'limits_memory_reservation' => '128m',
    'limits_cpus' => '1',
    'limits_cpuset' => '0,1',
    'limits_cpu_shares' => 512,
    'started_at' => $createdAt,
    'restart_count' => 1,
    'last_restart_at' => $createdAt,
    'last_restart_type' => 'manual',
    'last_online_at' => $lastOnlineAt,
    'public_port_timeout' => 3600,
    'enable_ssl' => true,
    'custom_docker_run_options' => '--cap-add=NET_ADMIN',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 53,
    'environment_id' => 43,
    'health_check_enabled' => true,
    'health_check_interval' => 20,
    'health_check_timeout' => 6,
    'health_check_retries' => 4,
    'health_check_start_period' => 10,
    'legacy_password_quoting' => true,
    'config_hash' => null,
    'redact_all_env_values_in_logs' => false,
    'include_coolify_default_variables' => false,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherKeydb = new StandaloneKeydb;
$otherKeydb->forceFill([
    'id' => 202,
    'uuid' => 'databasepublicid00202',
    'name' => 'Other team KeyDB',
    'description' => null,
    'keydb_password' => 'other-keydb-secret',
    'status' => 'exited',
    'image' => 'eqalpha/keydb:latest',
    'is_public' => false,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 53,
    'environment_id' => 44,
    'last_online_at' => $lastOnlineAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$deletedKeydb = new StandaloneKeydb;
$deletedKeydb->forceFill([
    'id' => 203,
    'uuid' => 'databasepublicid00203',
    'name' => 'Removed KeyDB',
    'description' => null,
    'keydb_password' => 'removed-keydb-secret',
    'status' => 'exited (0)',
    'image' => 'eqalpha/keydb:latest',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 53,
    'environment_id' => 43,
    'last_online_at' => $lastOnlineAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'deleted_at' => $createdAt,
]);

$dragonfly = new StandaloneDragonfly;
$dragonfly->forceFill([
    'id' => 204,
    'uuid' => 'databasepublicid00204',
    'name' => 'Dragonfly cache',
    'description' => 'Holds the second cache',
    'dragonfly_password' => 'dragon p@ss',
    'is_log_drain_enabled' => false,
    'is_include_timestamps' => false,
    'status' => 'exited (0)',
    'image' => 'docker.dragonflydb.io/dragonflydb/dragonfly',
    'is_public' => false,
    'public_port' => null,
    'ports_mappings' => null,
    'limits_memory' => '0',
    'limits_memory_swap' => '0',
    'limits_memory_swappiness' => 60,
    'limits_memory_reservation' => '0',
    'limits_cpus' => '0',
    'limits_cpuset' => null,
    'limits_cpu_shares' => 1024,
    'started_at' => null,
    'restart_count' => 0,
    'last_restart_at' => null,
    'last_restart_type' => null,
    'last_online_at' => $lastOnlineAt,
    'public_port_timeout' => 3600,
    'enable_ssl' => false,
    'custom_docker_run_options' => null,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 53,
    'environment_id' => 43,
    'health_check_enabled' => true,
    'health_check_interval' => 15,
    'health_check_timeout' => 5,
    'health_check_retries' => 5,
    'health_check_start_period' => 5,
    'legacy_password_quoting' => true,
    'config_hash' => null,
    'redact_all_env_values_in_logs' => true,
    'include_coolify_default_variables' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$clickhouse = new StandaloneClickhouse;
$clickhouse->forceFill([
    'id' => 205,
    'uuid' => 'databasepublicid00205',
    'name' => 'Analytics ClickHouse',
    'description' => 'Holds the events',
    'clickhouse_admin_user' => 'admin user',
    'clickhouse_admin_password' => 'click p@ss',
    'clickhouse_db' => 'analytics',
    'is_log_drain_enabled' => false,
    'is_include_timestamps' => false,
    'status' => 'running (unhealthy)',
    'image' => 'clickhouse/clickhouse-server:26.8',
    'is_public' => true,
    'public_port' => 8124,
    'ports_mappings' => null,
    'limits_memory' => '0',
    'limits_memory_swap' => '0',
    'limits_memory_swappiness' => 60,
    'limits_memory_reservation' => '0',
    'limits_cpus' => '0',
    'limits_cpuset' => null,
    'limits_cpu_shares' => 1024,
    'started_at' => null,
    'restart_count' => 3,
    'last_restart_at' => $createdAt,
    'last_restart_type' => 'automatic',
    'last_online_at' => $lastOnlineAt,
    'public_port_timeout' => 3600,
    'custom_docker_run_options' => null,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 53,
    'environment_id' => 43,
    'health_check_enabled' => false,
    'health_check_interval' => 25,
    'health_check_timeout' => 7,
    'health_check_retries' => 2,
    'health_check_start_period' => 30,
    'config_hash' => null,
    'redact_all_env_values_in_logs' => true,
    'include_coolify_default_variables' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$sqlite = new StandaloneSqlite;
$sqlite->forceFill([
    'id' => 206,
    'uuid' => 'databasepublicid00206',
    'name' => 'App SQLite',
    'description' => 'Holds the files',
    'sqlite_databases' => 'app.sqlite, reports.db',
    'is_log_drain_enabled' => false,
    'is_include_timestamps' => false,
    'status' => 'running (healthy)',
    'image' => 'ghcr.io/coollabsio/sqlite:3',
    'is_public' => true,
    'limits_memory' => '0',
    'limits_memory_swap' => '0',
    'limits_memory_swappiness' => 60,
    'limits_memory_reservation' => '0',
    'limits_cpus' => '0',
    'limits_cpuset' => null,
    'limits_cpu_shares' => 1024,
    'started_at' => $createdAt,
    'restart_count' => 0,
    'last_restart_at' => null,
    'last_restart_type' => null,
    'last_online_at' => $lastOnlineAt,
    'custom_docker_run_options' => null,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 53,
    'environment_id' => 43,
    'health_check_enabled' => true,
    'health_check_interval' => 15,
    'health_check_timeout' => 5,
    'health_check_retries' => 5,
    'health_check_start_period' => 5,
    'config_hash' => null,
    'redact_all_env_values_in_logs' => true,
    'include_coolify_default_variables' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$deletedSqlite = new StandaloneSqlite;
$deletedSqlite->forceFill([
    'id' => 207,
    'uuid' => 'databasepublicid00207',
    'name' => 'Removed SQLite',
    'description' => null,
    'sqlite_databases' => 'old.sqlite',
    'status' => 'exited',
    'image' => 'ghcr.io/coollabsio/sqlite:3',
    'is_public' => false,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 53,
    'environment_id' => 43,
    'last_online_at' => $lastOnlineAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'deleted_at' => $createdAt,
]);

$plain = static function (array $keys, $model): array {
    // A forced row has no originals, and the base accessors read them. Sync
    // them so that the fixture reads the values a row loaded from the database
    // reports.
    $model->syncOriginal();
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

$commonKeys = [
    'limits_memory', 'limits_memory_swap', 'limits_memory_swappiness',
    'limits_memory_reservation', 'limits_cpus', 'limits_cpuset', 'limits_cpu_shares',
    'started_at', 'restart_count', 'last_restart_at', 'last_restart_type', 'last_online_at',
    'destination_type', 'destination_id', 'environment_id', 'health_check_enabled',
    'health_check_interval', 'health_check_timeout', 'health_check_retries',
    'health_check_start_period', 'config_hash', 'redact_all_env_values_in_logs',
    'include_coolify_default_variables',
];

$redisCompatibleKeys = [
    'uuid', 'name', 'description', 'is_log_drain_enabled', 'is_include_timestamps',
    'status', 'image', 'is_public', 'public_port', 'ports_mappings',
    'public_port_timeout', 'enable_ssl', 'legacy_password_quoting',
];

$keydbKeys = array_merge(
    ['uuid', 'name', 'description', 'keydb_password', 'keydb_conf', 'is_log_drain_enabled',
        'is_include_timestamps', 'status', 'image', 'is_public', 'public_port', 'ports_mappings'],
    $commonKeys,
    ['public_port_timeout', 'enable_ssl', 'legacy_password_quoting'],
);

$dragonflyKeys = array_merge(
    ['uuid', 'name', 'description', 'dragonfly_password'],
    $redisCompatibleKeys,
    $commonKeys,
);

$clickhouseKeys = array_merge(
    ['uuid', 'name', 'description', 'clickhouse_admin_user', 'clickhouse_admin_password',
        'is_log_drain_enabled', 'is_include_timestamps', 'status', 'image', 'is_public',
        'public_port', 'ports_mappings'],
    $commonKeys,
    ['public_port_timeout', 'clickhouse_db'],
);

$sqliteKeys = array_merge(
    ['uuid', 'name', 'description', 'sqlite_databases', 'is_log_drain_enabled',
        'is_include_timestamps', 'status', 'restart_count', 'last_restart_at', 'last_restart_type',
        'image', 'is_public'],
    $commonKeys,
    ['created_at', 'updated_at', 'last_online_at'],
);

$rows = [
    'teams' => [
        ['id' => 19, 'raw' => $team->getAttributes()],
        ['id' => 20, 'raw' => $otherTeam->getAttributes()],
    ],
    'projects' => [
        ['id' => 33, 'raw' => $project->getAttributes()],
        ['id' => 34, 'raw' => $otherProject->getAttributes()],
    ],
    'environments' => [
        ['id' => 43, 'raw' => $environment->getAttributes()],
        ['id' => 44, 'raw' => $otherEnvironment->getAttributes()],
    ],
    'private_keys' => [
        ['id' => 5, 'raw' => $privateKey->getAttributes()],
    ],
    'servers' => [
        ['id' => 23, 'raw' => $server->getAttributes()],
    ],
    'server_settings' => [
        ['id' => 63, 'raw' => $serverSettings->getAttributes()],
    ],
    'standalone_dockers' => [
        ['id' => 53, 'raw' => $destination->getAttributes()],
    ],
    'standalone_keydbs' => [
        [
            'id' => 201,
            'raw' => $keydb->getAttributes(),
            'plain' => $plain($keydbKeys, $keydb),
        ],
        ['id' => 202, 'raw' => $otherKeydb->getAttributes()],
        ['id' => 203, 'raw' => $deletedKeydb->getAttributes()],
    ],
    'standalone_dragonflies' => [
        [
            'id' => 204,
            'raw' => $dragonfly->getAttributes(),
            'plain' => $plain($dragonflyKeys, $dragonfly),
        ],
    ],
    'standalone_clickhouses' => [
        [
            'id' => 205,
            'raw' => $clickhouse->getAttributes(),
            'plain' => $plain($clickhouseKeys, $clickhouse),
        ],
    ],
    'standalone_sqlites' => [
        [
            'id' => 206,
            'raw' => $sqlite->getAttributes(),
            'plain' => $plain($sqliteKeys, $sqlite),
        ],
        ['id' => 207, 'raw' => $deletedSqlite->getAttributes()],
    ],
];

echo json_encode(
    [
        'app_key' => $appKey,
        'rows' => $rows,
        'server_ip' => '203.0.113.23',
    ],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
