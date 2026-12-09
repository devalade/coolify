<?php

/**
 * Seed of the databases area (task A-10).
 *
 * One team owns a project with an environment, a server with a destination, and
 * one standalone database of each engine, so the list endpoint, the read
 * endpoint and the create endpoints have fixed rows to work with. A second team
 * owns one database that the first team's token must not see.
 *
 * @var Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Application;
use Illuminate\Support\Facades\DB;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]);
});

Team::forceCreate([
    'id' => 10,
    'name' => 'Team A',
    'personal_team' => false,
    'show_boarding' => false,
]);

User::forceCreate([
    'id' => 10,
    'name' => 'Owner',
    'email' => 'owner@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);

Team::forceCreate([
    'id' => 11,
    'name' => 'Team B',
    'personal_team' => false,
    'show_boarding' => false,
]);

User::forceCreate([
    'id' => 11,
    'name' => 'Outsider',
    'email' => 'outsider@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 11,
]);

DB::table('team_user')->insert([
    ['id' => 10, 'team_id' => 10, 'user_id' => 10, 'role' => 'owner'],
    ['id' => 11, 'team_id' => 11, 'user_id' => 11, 'role' => 'owner'],
]);

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a10-project',
    'team_id' => 10,
    'name' => 'Project A',
    'description' => 'The project of team A.',
]);

// A project is created with a default environment; replace it with a fixed
// id so every case can name the same environment.
Environment::where('project_id', 10)->delete();
$environment = Environment::forceCreate([
    'id' => 10,
    'uuid' => 'a10-environment',
    'project_id' => 10,
    'name' => 'production',
    'description' => 'The production environment.',
]);

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a10-server',
    'name' => 'Server A',
    'description' => 'The server of team A.',
    'ip' => '203.0.113.10',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => 10,
]);

$server->settings()->update([
    'is_reachable' => true,
    'is_usable' => true,
]);

// A server is created with a default destination; replace it with a fixed id.
StandaloneDocker::where('server_id', 10)->delete();
$destination = StandaloneDocker::forceCreate([
    'id' => 10,
    'uuid' => 'a10-destination',
    'name' => 'Destination A',
    'network' => 'coolify',
    'server_id' => 10,
]);

$buildServer = Server::forceCreate([
    'id' => 11,
    'uuid' => 'a10-build-server',
    'name' => 'Build Server',
    'ip' => '203.0.113.11',
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => 10,
]);

$buildServer->settings()->update([
    'is_reachable' => true,
    'is_usable' => true,
    'is_build_server' => true,
    'server_role' => 'build',
]);

StandaloneDocker::where('server_id', 11)->delete();
StandaloneDocker::forceCreate([
    'id' => 11,
    'uuid' => 'a10-build-destination',
    'name' => 'Build Destination',
    'network' => 'coolify',
    'server_id' => 11,
]);

$multiServer = Server::forceCreate([
    'id' => 12,
    'uuid' => 'a10-multi-server',
    'name' => 'Multi Server',
    'ip' => '203.0.113.12',
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => 10,
]);

$multiServer->settings()->update([
    'is_reachable' => true,
    'is_usable' => true,
]);

StandaloneDocker::where('server_id', 12)->delete();
StandaloneDocker::forceCreate([
    'id' => 12,
    'uuid' => 'a10-destination-one',
    'name' => 'Destination One',
    'network' => 'coolify',
    'server_id' => 12,
]);
StandaloneDocker::forceCreate([
    'id' => 13,
    'uuid' => 'a10-destination-two',
    'name' => 'Destination Two',
    'network' => 'coolify-two',
    'server_id' => 12,
]);

$otherProject = Project::forceCreate([
    'id' => 11,
    'uuid' => 'a10-project-b',
    'team_id' => 11,
    'name' => 'Project B',
]);

Environment::where('project_id', 11)->delete();
$otherEnvironment = Environment::forceCreate([
    'id' => 11,
    'uuid' => 'a10-environment-b',
    'project_id' => 11,
    'name' => 'production',
]);

StandalonePostgresql::forceCreate([
    'id' => 10,
    'uuid' => 'a10-postgres',
    'name' => 'Postgres A',
    'description' => 'The PostgreSQL of team A.',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a10-postgres-password',
    'postgres_db' => 'app',
    'status' => 'running:healthy',
    'image' => 'postgres:18-alpine',
    'is_public' => true,
    'public_port' => 5432,
    'public_port_timeout' => 3600,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneRedis::forceCreate([
    'id' => 10,
    'uuid' => 'a10-redis',
    'name' => 'Redis A',
    'status' => 'running:healthy',
    'image' => 'valkey/valkey:9-alpine',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneMongodb::forceCreate([
    'id' => 10,
    'uuid' => 'a10-mongodb',
    'name' => 'Mongo A',
    'mongo_initdb_root_username' => 'root',
    'mongo_initdb_root_password' => 'a10-mongo-password',
    'mongo_initdb_database' => 'app',
    'status' => 'exited:unhealthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneMysql::forceCreate([
    'id' => 10,
    'uuid' => 'a10-mysql',
    'name' => 'MySQL A',
    'mysql_user' => 'app',
    'mysql_password' => 'a10-mysql-password',
    'mysql_root_password' => 'a10-mysql-root-password',
    'mysql_database' => 'app',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneMariadb::forceCreate([
    'id' => 10,
    'uuid' => 'a10-mariadb',
    'name' => 'MariaDB A',
    'mariadb_user' => 'app',
    'mariadb_password' => 'a10-mariadb-password',
    'mariadb_root_password' => 'a10-mariadb-root-password',
    'mariadb_database' => 'app',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneKeydb::forceCreate([
    'id' => 10,
    'uuid' => 'a10-keydb',
    'name' => 'KeyDB A',
    'keydb_password' => 'a10-keydb-password',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneDragonfly::forceCreate([
    'id' => 10,
    'uuid' => 'a10-dragonfly',
    'name' => 'Dragonfly A',
    'dragonfly_password' => 'a10-dragonfly-password',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneClickhouse::forceCreate([
    'id' => 10,
    'uuid' => 'a10-clickhouse',
    'name' => 'Clickhouse A',
    'clickhouse_admin_user' => 'default',
    'clickhouse_admin_password' => 'a10-clickhouse-password',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneSqlite::forceCreate([
    'id' => 10,
    'uuid' => 'a10-sqlite',
    'name' => 'SQLite A',
    'image' => 'ghcr.io/coollabsio/sqlite:latest',
    'sqlite_databases' => 'app,second',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandalonePostgresql::forceCreate([
    'id' => 11,
    'uuid' => 'a10-postgres-b',
    'name' => 'Postgres B',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a10-postgres-b-password',
    'postgres_db' => 'postgres',
    'status' => 'exited:unhealthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 11,
]);

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers',
    'server_settings', 'standalone_dockers', 'standalone_postgresqls',
    'standalone_redis', 'standalone_mongodbs', 'standalone_mysqls',
    'standalone_mariadbs', 'standalone_keydbs', 'standalone_dragonflies',
    'standalone_clickhouses', 'standalone_sqlites',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'project' => 'a10-project',
        'environment' => 'a10-environment',
        'server' => 'a10-server',
        'destination' => 'a10-destination',
        'postgres' => 'a10-postgres',
        'postgres_other_team' => 'a10-postgres-b',
        'build_server' => 'a10-build-server',
        'multi_server' => 'a10-multi-server',
        'destination_two' => 'a10-destination-two',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a10-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a10-write-secret-0000000000000000000000'),
        'deploy' => apiFixtureToken(3, 10, '10', ['deploy'], 'a10-deploy-secret-00000000000000000000'),
        'sensitive' => apiFixtureToken(4, 10, '10', ['root'], 'a10-root-secret-000000000000000000000000'),
    ],
];
