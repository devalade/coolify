<?php

/**
 * Builds the M-07 model rows (standalone PostgreSQL, MySQL, MariaDB, MongoDB
 * and Redis databases, with the team, project, environment, server and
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
use App\Models\StandaloneDocker;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Team;

$createdAt = '2026-01-02 03:04:05';
$lastOnlineAt = '2026-01-03 04:05:06';

$key = generateSSHKey('ed25519');

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'description' => 'Owns the databases',
    'personal_team' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherTeam = new Team;
$otherTeam->forceFill([
    'id' => 10,
    'name' => 'Other Team',
    'description' => null,
    'personal_team' => false,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$project = new Project;
$project->forceFill([
    'id' => 31,
    'uuid' => 'projectpublicid00000031',
    'name' => 'Analytics',
    'description' => 'Holds the databases',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherProject = new Project;
$otherProject->forceFill([
    'id' => 32,
    'uuid' => 'projectpublicid00000032',
    'name' => 'Elsewhere',
    'description' => null,
    'team_id' => 10,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$environment = new Environment;
$environment->forceFill([
    'id' => 41,
    'uuid' => 'environmentpublicid0041',
    'name' => 'production',
    'project_id' => 31,
    'description' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherEnvironment = new Environment;
$otherEnvironment->forceFill([
    'id' => 42,
    'uuid' => 'environmentpublicid0042',
    'name' => 'production',
    'project_id' => 32,
    'description' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$privateKey = new PrivateKey;
$privateKey->forceFill([
    'id' => 4,
    'uuid' => 'privatekeypublicid0004',
    'name' => 'Production key',
    'description' => null,
    'private_key' => $key['private'],
    'is_git_related' => false,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'fingerprint' => PrivateKey::generateFingerprint($key['private']),
]);

$server = new Server;
$server->forceFill([
    'id' => 21,
    'uuid' => 'serverpublicid00000021',
    'name' => 'Production',
    'description' => 'Hosts the databases',
    'ip' => '203.0.113.21',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 4,
    'proxy' => ['type' => 'TRAEFIK', 'redirect_enabled' => true, 'status' => 'running'],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
]);

$serverSettings = new ServerSetting;
$serverSettings->forceFill([
    'id' => 61,
    'server_id' => 21,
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
    'id' => 51,
    'name' => 'coolify',
    'uuid' => 'destinationpublicid0051',
    'network' => 'coolify',
    'server_id' => 21,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$postgres = new StandalonePostgresql;
$postgres->forceFill([
    'id' => 101,
    'uuid' => 'databasepublicid00101',
    'name' => 'Orders database',
    'description' => 'Holds the orders',
    'postgres_user' => 'postgres',
    'postgres_password' => 'p@ss word/with:chars',
    'postgres_db' => 'orders',
    'postgres_initdb_args' => '--auth-host=scram-sha-256',
    'postgres_host_auth_method' => 'scram-sha-256',
    'postgres_conf' => "max_connections = 200\nshared_buffers = 256MB",
    'init_scripts' => [
        ['name' => 'init.sql', 'content' => 'CREATE EXTENSION pgcrypto;'],
    ],
    'status' => 'running (healthy)',
    'image' => 'postgres:16',
    'is_public' => false,
    'public_port' => null,
    'ports_mappings' => '',
    'limits_memory' => '512m',
    'limits_memory_swap' => '1g',
    'limits_memory_swappiness' => 10,
    'limits_memory_reservation' => '256m',
    'limits_cpus' => '1.5',
    'limits_cpuset' => '0,1',
    'limits_cpu_shares' => 512,
    'started_at' => $createdAt,
    'restart_count' => 2,
    'last_restart_at' => $createdAt,
    'last_restart_type' => 'manual',
    'last_online_at' => $lastOnlineAt,
    'public_port_timeout' => 7200,
    'enable_ssl' => false,
    'ssl_mode' => 'require',
    'is_log_drain_enabled' => true,
    'is_include_timestamps' => true,
    'custom_docker_run_options' => '--cap-add=NET_ADMIN',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 51,
    'environment_id' => 41,
    'health_check_enabled' => false,
    'health_check_interval' => 30,
    'health_check_timeout' => 10,
    'health_check_retries' => 3,
    'health_check_start_period' => 20,
    'config_hash' => null,
    'redact_all_env_values_in_logs' => false,
    'include_coolify_default_variables' => false,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$deletedPostgres = new StandalonePostgresql;
$deletedPostgres->forceFill([
    'id' => 111,
    'uuid' => 'databasepublicid00111',
    'name' => 'Removed database',
    'description' => null,
    'postgres_user' => 'postgres',
    'postgres_password' => 'removed-secret',
    'postgres_db' => 'removed',
    'status' => 'exited (0)',
    'image' => 'postgres:16',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 51,
    'environment_id' => 41,
    'last_online_at' => $lastOnlineAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'deleted_at' => $createdAt,
]);

$instanceDatabase = new StandalonePostgresql;
$instanceDatabase->forceFill([
    'id' => 0,
    'uuid' => 'databasepublicid00000',
    'name' => 'coolify-db',
    'description' => 'The Coolify database',
    'postgres_user' => 'coolify',
    'postgres_password' => 'instance-secret',
    'postgres_db' => 'coolify',
    'status' => 'running:healthy',
    'image' => 'postgres:18-alpine',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 0,
    'environment_id' => null,
    'last_online_at' => $lastOnlineAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$mysql = new StandaloneMysql;
$mysql->forceFill([
    'id' => 102,
    'uuid' => 'databasepublicid00102',
    'name' => 'Shop database',
    'description' => 'Holds the shop',
    'mysql_root_password' => 'root secret',
    'mysql_user' => 'app user',
    'mysql_password' => 'user p@ss',
    'mysql_database' => 'shop',
    'mysql_conf' => 'innodb_buffer_pool_size=128M',
    'status' => 'running (healthy)',
    'image' => 'mysql:9.7',
    'is_public' => true,
    'public_port' => 33061,
    'ports_mappings' => '8080:80,8443:443',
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
    'ssl_mode' => 'REQUIRED',
    'is_log_drain_enabled' => false,
    'is_include_timestamps' => false,
    'custom_docker_run_options' => null,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 51,
    'environment_id' => 41,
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

$otherMysql = new StandaloneMysql;
$otherMysql->forceFill([
    'id' => 112,
    'uuid' => 'databasepublicid00112',
    'name' => 'Other team database',
    'description' => null,
    'mysql_root_password' => 'other-root',
    'mysql_user' => 'mysql',
    'mysql_password' => 'other-secret',
    'mysql_database' => 'other',
    'status' => 'exited',
    'image' => 'mysql:9.7',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 51,
    'environment_id' => 42,
    'last_online_at' => $lastOnlineAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$mariadb = new StandaloneMariadb;
$mariadb->forceFill([
    'id' => 103,
    'uuid' => 'databasepublicid00103',
    'name' => 'Blog database',
    'description' => 'Holds the blog',
    'mariadb_root_password' => 'maria root',
    'mariadb_user' => 'blog user',
    'mariadb_password' => 'blog p@ss',
    'mariadb_database' => 'blog',
    'mariadb_conf' => 'max_connections=100',
    'status' => 'restarting (1)',
    'image' => 'mariadb:12.3',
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
    'restart_count' => 1,
    'last_restart_at' => $createdAt,
    'last_restart_type' => 'automatic',
    'last_online_at' => $lastOnlineAt,
    'public_port_timeout' => 3600,
    'enable_ssl' => true,
    'is_log_drain_enabled' => false,
    'custom_docker_run_options' => null,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 51,
    'environment_id' => 41,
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

$mongodb = new StandaloneMongodb;
$mongodb->forceFill([
    'id' => 104,
    'uuid' => 'databasepublicid00104',
    'name' => 'Warehouse database',
    'description' => 'Holds the warehouse',
    'mongo_conf' => 'storage.wiredTiger.engineConfig.cacheSizeGB: 1',
    'mongo_initdb_root_username' => 'root',
    'mongo_initdb_root_password' => 'mongo p@ss',
    'mongo_initdb_database' => 'warehouse',
    'status' => 'running',
    'image' => 'mongo:9',
    'is_public' => true,
    'public_port' => 27018,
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
    'enable_ssl' => true,
    'ssl_mode' => 'verify-full',
    'is_log_drain_enabled' => false,
    'is_include_timestamps' => false,
    'custom_docker_run_options' => null,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 51,
    'environment_id' => 41,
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

$redis = new StandaloneRedis;
$redis->forceFill([
    'id' => 105,
    'uuid' => 'databasepublicid00105',
    'name' => 'Cache database',
    'description' => 'Holds the cache',
    'redis_conf' => 'maxmemory-policy allkeys-lru',
    'status' => 'exited (0)',
    'image' => 'valkey/valkey:9-alpine',
    'is_public' => true,
    'public_port' => 63791,
    'ports_mappings' => '6379:6379',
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
    'public_port_timeout' => 3600,
    'enable_ssl' => true,
    'is_log_drain_enabled' => false,
    'is_include_timestamps' => false,
    'custom_docker_run_options' => null,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 51,
    'environment_id' => 41,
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

$postgresKeys = [
    'uuid', 'name', 'description', 'postgres_user', 'postgres_password', 'postgres_db',
    'postgres_initdb_args', 'postgres_host_auth_method', 'init_scripts', 'status', 'image',
    'is_public', 'public_port', 'ports_mappings', 'limits_memory', 'limits_memory_swap',
    'limits_memory_swappiness', 'limits_memory_reservation', 'limits_cpus', 'limits_cpuset',
    'limits_cpu_shares', 'started_at', 'restart_count', 'last_restart_at', 'last_restart_type',
    'last_online_at', 'public_port_timeout', 'enable_ssl', 'ssl_mode', 'is_log_drain_enabled',
    'is_include_timestamps', 'destination_type', 'destination_id', 'environment_id',
    'health_check_enabled', 'health_check_interval', 'health_check_timeout', 'health_check_retries',
    'health_check_start_period', 'config_hash', 'redact_all_env_values_in_logs',
    'include_coolify_default_variables',
];

$mysqlKeys = [
    'uuid', 'name', 'description', 'mysql_root_password', 'mysql_user', 'mysql_password',
    'mysql_database', 'mysql_conf', 'status', 'image', 'is_public', 'public_port',
    'ports_mappings', 'limits_memory', 'limits_memory_swap', 'limits_memory_swappiness',
    'limits_memory_reservation', 'limits_cpus', 'limits_cpuset', 'limits_cpu_shares',
    'started_at', 'restart_count', 'last_restart_at', 'last_restart_type', 'last_online_at',
    'public_port_timeout', 'enable_ssl', 'ssl_mode', 'is_log_drain_enabled',
    'is_include_timestamps', 'destination_type', 'destination_id', 'environment_id',
    'health_check_enabled', 'health_check_interval', 'health_check_timeout', 'health_check_retries',
    'health_check_start_period', 'config_hash', 'redact_all_env_values_in_logs',
    'include_coolify_default_variables',
];

$mariadbKeys = [
    'uuid', 'name', 'description', 'mariadb_root_password', 'mariadb_user', 'mariadb_password',
    'mariadb_database', 'mariadb_conf', 'status', 'image', 'is_public', 'public_port',
    'ports_mappings', 'limits_memory', 'limits_memory_swap', 'limits_memory_swappiness',
    'limits_memory_reservation', 'limits_cpus', 'limits_cpuset', 'limits_cpu_shares',
    'started_at', 'restart_count', 'last_restart_at', 'last_restart_type', 'last_online_at',
    'public_port_timeout', 'enable_ssl', 'is_log_drain_enabled', 'destination_type',
    'destination_id', 'environment_id', 'health_check_enabled', 'health_check_interval',
    'health_check_timeout', 'health_check_retries', 'health_check_start_period', 'config_hash',
    'redact_all_env_values_in_logs', 'include_coolify_default_variables',
];

$mongodbKeys = [
    'uuid', 'name', 'description', 'mongo_conf', 'mongo_initdb_root_username',
    'mongo_initdb_root_password', 'mongo_initdb_database', 'status', 'image', 'is_public',
    'public_port', 'ports_mappings', 'limits_memory', 'limits_memory_swap',
    'limits_memory_swappiness', 'limits_memory_reservation', 'limits_cpus', 'limits_cpuset',
    'limits_cpu_shares', 'started_at', 'restart_count', 'last_restart_at', 'last_restart_type',
    'last_online_at', 'public_port_timeout', 'enable_ssl', 'ssl_mode', 'is_log_drain_enabled',
    'is_include_timestamps', 'destination_type', 'destination_id', 'environment_id',
    'health_check_enabled', 'health_check_interval', 'health_check_timeout', 'health_check_retries',
    'health_check_start_period', 'config_hash', 'redact_all_env_values_in_logs',
    'include_coolify_default_variables',
];

$redisKeys = [
    'uuid', 'name', 'description', 'redis_conf', 'status', 'image', 'is_public', 'public_port',
    'ports_mappings', 'limits_memory', 'limits_memory_swap', 'limits_memory_swappiness',
    'limits_memory_reservation', 'limits_cpus', 'limits_cpuset', 'limits_cpu_shares',
    'started_at', 'restart_count', 'last_restart_at', 'last_restart_type', 'last_online_at',
    'public_port_timeout', 'enable_ssl', 'is_log_drain_enabled', 'is_include_timestamps',
    'destination_type', 'destination_id', 'environment_id', 'health_check_enabled',
    'health_check_interval', 'health_check_timeout', 'health_check_retries',
    'health_check_start_period', 'legacy_password_quoting', 'config_hash',
    'redact_all_env_values_in_logs', 'include_coolify_default_variables',
];

$rows = [
    'teams' => [
        ['id' => 9, 'raw' => $team->getAttributes()],
        ['id' => 10, 'raw' => $otherTeam->getAttributes()],
    ],
    'projects' => [
        ['id' => 31, 'raw' => $project->getAttributes()],
        ['id' => 32, 'raw' => $otherProject->getAttributes()],
    ],
    'environments' => [
        ['id' => 41, 'raw' => $environment->getAttributes()],
        ['id' => 42, 'raw' => $otherEnvironment->getAttributes()],
    ],
    'private_keys' => [
        ['id' => 4, 'raw' => $privateKey->getAttributes()],
    ],
    'servers' => [
        ['id' => 21, 'raw' => $server->getAttributes()],
    ],
    'server_settings' => [
        ['id' => 61, 'raw' => $serverSettings->getAttributes()],
    ],
    'standalone_dockers' => [
        ['id' => 51, 'raw' => $destination->getAttributes()],
    ],
    'standalone_postgresqls' => [
        [
            'id' => 101,
            'raw' => $postgres->getAttributes(),
            'plain' => $plain($postgresKeys, $postgres),
        ],
        ['id' => 111, 'raw' => $deletedPostgres->getAttributes()],
        ['id' => 0, 'raw' => $instanceDatabase->getAttributes()],
    ],
    'standalone_mysqls' => [
        [
            'id' => 102,
            'raw' => $mysql->getAttributes(),
            'plain' => $plain($mysqlKeys, $mysql),
        ],
        ['id' => 112, 'raw' => $otherMysql->getAttributes()],
    ],
    'standalone_mariadbs' => [
        [
            'id' => 103,
            'raw' => $mariadb->getAttributes(),
            'plain' => $plain($mariadbKeys, $mariadb),
        ],
    ],
    'standalone_mongodbs' => [
        [
            'id' => 104,
            'raw' => $mongodb->getAttributes(),
            'plain' => $plain($mongodbKeys, $mongodb),
        ],
    ],
    'standalone_redis' => [
        [
            'id' => 105,
            'raw' => $redis->getAttributes(),
            'plain' => $plain($redisKeys, $redis),
        ],
    ],
];

echo json_encode(
    [
        'app_key' => $appKey,
        'rows' => $rows,
        'server_ip' => '203.0.113.21',
    ],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
