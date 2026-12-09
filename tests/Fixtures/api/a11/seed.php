<?php

/**
 * Seed of the database update, backup, and action area (task A-11).
 *
 * One team owns a project with an environment, a server with a destination,
 * one standalone database of each engine, two S3 storages, and backup
 * configurations with executions. The server is not reachable: a queued start,
 * stop, or restart then returns its answer without an SSH connection.
 *
 * @var Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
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
    'uuid' => 'a11-project',
    'team_id' => 10,
    'name' => 'Project A',
    'description' => 'The project of team A.',
]);

Environment::where('project_id', 10)->delete();
Environment::forceCreate([
    'id' => 10,
    'uuid' => 'a11-environment',
    'project_id' => 10,
    'name' => 'production',
    'description' => 'The production environment.',
]);

$sshKey = generateSSHKey('ed25519');
PrivateKey::forceCreate([
    'id' => 10,
    'uuid' => 'a11-private-key',
    'name' => 'Key A',
    'private_key' => $sshKey['private'],
    'team_id' => 10,
]);

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a11-server',
    'name' => 'Server A',
    'description' => 'The server of team A.',
    'ip' => '203.0.113.20',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => 10,
]);

$server->settings()->update([
    'is_reachable' => false,
    'is_usable' => true,
]);

StandaloneDocker::where('server_id', 10)->delete();
StandaloneDocker::forceCreate([
    'id' => 10,
    'uuid' => 'a11-destination',
    'name' => 'Destination A',
    'network' => 'coolify',
    'server_id' => 10,
]);

$otherProject = Project::forceCreate([
    'id' => 11,
    'uuid' => 'a11-project-b',
    'team_id' => 11,
    'name' => 'Project B',
]);

Environment::where('project_id', 11)->delete();
Environment::forceCreate([
    'id' => 11,
    'uuid' => 'a11-environment-b',
    'project_id' => 11,
    'name' => 'production',
]);

StandalonePostgresql::forceCreate([
    'id' => 10,
    'uuid' => 'a11-postgres',
    'name' => 'Postgres A',
    'description' => 'The PostgreSQL of team A.',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a11-postgres-password',
    'postgres_db' => 'app',
    'status' => 'running:healthy',
    'image' => 'postgres:18-alpine',
    'is_public' => false,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandalonePostgresql::forceCreate([
    'id' => 11,
    'uuid' => 'a11-stopped-postgres',
    'name' => 'Stopped Postgres',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a11-stopped-password',
    'postgres_db' => 'app',
    'status' => 'exited:unhealthy',
    'is_public' => true,
    'public_port' => 6380,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneRedis::forceCreate([
    'id' => 10,
    'uuid' => 'a11-redis',
    'name' => 'Redis A',
    'status' => 'running:healthy',
    'image' => 'valkey/valkey:9-alpine',
    'is_public' => true,
    'public_port' => 6379,
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

EnvironmentVariable::forceCreate([
    'id' => 10,
    'uuid' => 'a11-redis-password',
    'key' => 'REDIS_PASSWORD',
    'value' => 'a11-redis-password',
    'resourceable_type' => App\Models\StandaloneRedis::class,
    'resourceable_id' => 10,
]);

StandaloneMysql::forceCreate([
    'id' => 10,
    'uuid' => 'a11-mysql',
    'name' => 'MySQL A',
    'mysql_user' => 'app',
    'mysql_password' => 'a11-mysql-password',
    'mysql_root_password' => 'a11-mysql-root-password',
    'mysql_database' => 'app',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneMariadb::forceCreate([
    'id' => 10,
    'uuid' => 'a11-mariadb',
    'name' => 'MariaDB A',
    'mariadb_user' => 'app',
    'mariadb_password' => 'a11-mariadb-password',
    'mariadb_root_password' => 'a11-mariadb-root-password',
    'mariadb_database' => 'app',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneMongodb::forceCreate([
    'id' => 10,
    'uuid' => 'a11-mongodb',
    'name' => 'Mongo A',
    'mongo_initdb_root_username' => 'root',
    'mongo_initdb_root_password' => 'a11-mongo-password',
    'mongo_initdb_database' => 'app',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneKeydb::forceCreate([
    'id' => 10,
    'uuid' => 'a11-keydb',
    'name' => 'KeyDB A',
    'keydb_password' => 'a11-keydb-password',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneDragonfly::forceCreate([
    'id' => 10,
    'uuid' => 'a11-dragonfly',
    'name' => 'Dragonfly A',
    'dragonfly_password' => 'a11-dragonfly-password',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneClickhouse::forceCreate([
    'id' => 10,
    'uuid' => 'a11-clickhouse',
    'name' => 'Clickhouse A',
    'clickhouse_admin_user' => 'default',
    'clickhouse_admin_password' => 'a11-clickhouse-password',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandaloneSqlite::forceCreate([
    'id' => 10,
    'uuid' => 'a11-sqlite',
    'name' => 'SQLite A',
    'image' => 'ghcr.io/coollabsio/sqlite:latest',
    'sqlite_databases' => 'app,second',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandalonePostgresql::forceCreate([
    'id' => 13,
    'uuid' => 'a11-backup-target',
    'name' => 'Backup Target',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a11-backup-target-password',
    'postgres_db' => 'target',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

StandalonePostgresql::forceCreate([
    'id' => 12,
    'uuid' => 'a11-postgres-b',
    'name' => 'Postgres B',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a11-postgres-b-password',
    'postgres_db' => 'postgres',
    'status' => 'running:healthy',
    'destination_type' => App\Models\StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 11,
]);

S3Storage::forceCreate([
    'id' => 10,
    'uuid' => 'a11-s3-one',
    'name' => 'Storage One',
    'team_id' => 10,
    'key' => 'a11-s3-one-key',
    'secret' => 'a11-s3-one-secret',
    'bucket' => 'a11-bucket-one',
    'endpoint' => 'https://s3.example.com',
    'region' => 'us-east-1',
    'is_usable' => true,
]);

S3Storage::forceCreate([
    'id' => 11,
    'uuid' => 'a11-s3-two',
    'name' => 'Storage Two',
    'team_id' => 10,
    'key' => 'a11-s3-two-key',
    'secret' => 'a11-s3-two-secret',
    'bucket' => 'a11-bucket-two',
    'endpoint' => 'https://s3.example.com',
    'region' => 'us-east-1',
    'is_usable' => true,
]);

S3Storage::forceCreate([
    'id' => 12,
    'uuid' => 'a11-s3-other',
    'name' => 'Storage Other',
    'team_id' => 11,
    'key' => 'a11-s3-other-key',
    'secret' => 'a11-s3-other-secret',
    'bucket' => 'a11-bucket-other',
    'endpoint' => 'https://s3.example.com',
    'region' => 'us-east-1',
    'is_usable' => true,
]);

ScheduledDatabaseBackup::forceCreate([
    'id' => 10,
    'uuid' => 'a11-backup-postgres',
    'team_id' => 10,
    'database_type' => App\Models\StandalonePostgresql::class,
    'database_id' => 10,
    'frequency' => '0 0 * * *',
    'enabled' => true,
    'save_s3' => false,
    'databases_to_backup' => 'app',
    'timeout' => 3600,
    'created_at' => '2026-12-01 01:00:00',
]);

ScheduledDatabaseBackup::forceCreate([
    'id' => 11,
    'uuid' => 'a11-backup-postgres-s3',
    'team_id' => 10,
    'database_type' => App\Models\StandalonePostgresql::class,
    'database_id' => 10,
    'frequency' => 'daily',
    'enabled' => true,
    'save_s3' => true,
    's3_storage_id' => 10,
    'databases_to_backup' => 'app',
    'timeout' => 3600,
    'created_at' => '2026-12-02 01:00:00',
]);

DB::table('scheduled_database_backup_s3_storage')->insert([
    ['id' => 10, 'scheduled_database_backup_id' => 11, 's3_storage_id' => 10],
    ['id' => 11, 'scheduled_database_backup_id' => 11, 's3_storage_id' => 11],
]);

ScheduledDatabaseBackupExecution::forceCreate([
    'id' => 10,
    'uuid' => 'a11-execution-one',
    'scheduled_database_backup_id' => 10,
    'status' => 'success',
    'size' => 1024,
    'filename' => 'a11-postgres-2026-12-01.sql.gz',
    'database_name' => 'app',
    'created_at' => '2026-12-01 02:00:00',
    'finished_at' => '2026-12-01 02:01:00',
]);

ScheduledDatabaseBackupExecution::forceCreate([
    'id' => 11,
    'uuid' => 'a11-execution-two',
    'scheduled_database_backup_id' => 10,
    'status' => 'failed',
    'size' => 0,
    'filename' => 'a11-postgres-2026-12-02.sql.gz',
    'database_name' => 'app',
    'message' => 'backup complete',
    'created_at' => '2026-12-02 02:00:00',
    'finished_at' => '2026-12-02 02:01:00',
]);

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers',
    'server_settings', 'private_keys', 'standalone_dockers', 'standalone_postgresqls',
    'standalone_redis', 'standalone_mongodbs', 'standalone_mysqls',
    'standalone_mariadbs', 'standalone_keydbs', 'standalone_dragonflies',
    'standalone_clickhouses', 'standalone_sqlites', 'environment_variables',
    's3_storages', 'scheduled_database_backups',
    'scheduled_database_backup_executions',
    'scheduled_database_backup_s3_storage',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'project' => 'a11-project',
        'environment' => 'a11-environment',
        'server' => 'a11-server',
        'destination' => 'a11-destination',
        'postgres' => 'a11-postgres',
        'stopped_postgres' => 'a11-stopped-postgres',
        'postgres_other_team' => 'a11-postgres-b',
        'backup_target' => 'a11-backup-target',
        'redis' => 'a11-redis',
        'mysql' => 'a11-mysql',
        'mariadb' => 'a11-mariadb',
        'mongodb' => 'a11-mongodb',
        'keydb' => 'a11-keydb',
        'dragonfly' => 'a11-dragonfly',
        'clickhouse' => 'a11-clickhouse',
        'sqlite' => 'a11-sqlite',
        's3_one' => 'a11-s3-one',
        's3_two' => 'a11-s3-two',
        's3_other_team' => 'a11-s3-other',
        'backup_postgres' => 'a11-backup-postgres',
        'backup_postgres_s3' => 'a11-backup-postgres-s3',
        'execution_one' => 'a11-execution-one',
        'execution_two' => 'a11-execution-two',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a11-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a11-write-secret-0000000000000000000000'),
        'deploy' => apiFixtureToken(3, 10, '10', ['deploy'], 'a11-deploy-secret-00000000000000000000'),
        'delete' => apiFixtureToken(4, 10, '10', ['delete'], 'a11-delete-secret-00000000000000000000'),
        'sensitive' => apiFixtureToken(5, 10, '10', ['root'], 'a11-root-secret-000000000000000000000000'),
        'write_deploy' => apiFixtureToken(6, 10, '10', ['write', 'deploy'], 'a11-write-deploy-secret-0000000000000000'),
    ],
];
