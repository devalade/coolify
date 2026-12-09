<?php

/**
 * Seed of the database API remainder (task A-11b): delete, move, migrate,
 * clone, logs, environment variables, storages, tags, lifecycle actions, and
 * the backup configurations of GET /databases.
 *
 * One team owns a project with two environments, a server with two
 * destinations, one standalone database of each engine, a database to delete, a
 * clone source with variables, storages, tags, and a backup schedule. The
 * server is not reachable, so a queued start, stop, or restart answers without a
 * working SSH connection.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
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
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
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
    'uuid' => 'a11b-project',
    'team_id' => 10,
    'name' => 'Project A',
    'description' => 'The project of team A.',
]);

Environment::where('project_id', 10)->delete();
Environment::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-environment',
    'project_id' => 10,
    'name' => 'production',
    'description' => 'The production environment.',
]);
Environment::forceCreate([
    'id' => 12,
    'uuid' => 'a11b-staging',
    'project_id' => 10,
    'name' => 'staging',
    'description' => 'The staging environment.',
]);

$sshKey = generateSSHKey('ed25519');
PrivateKey::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-private-key',
    'name' => 'Key A',
    'private_key' => $sshKey['private'],
    'team_id' => 10,
]);

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-server',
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
    'uuid' => 'a11b-destination',
    'name' => 'Destination A',
    'network' => 'coolify',
    'server_id' => 10,
]);
StandaloneDocker::forceCreate([
    'id' => 11,
    'uuid' => 'a11b-destination-two',
    'name' => 'Destination Two',
    'network' => 'coolify-two',
    'server_id' => 10,
]);

$otherProject = Project::forceCreate([
    'id' => 11,
    'uuid' => 'a11b-project-b',
    'team_id' => 11,
    'name' => 'Project B',
]);
Environment::where('project_id', 11)->delete();
Environment::forceCreate([
    'id' => 11,
    'uuid' => 'a11b-environment-b',
    'project_id' => 11,
    'name' => 'production',
]);

$engineRows = [
    [StandalonePostgresql::class, ['id' => 10, 'uuid' => 'a11b-postgres', 'name' => 'Postgres A', 'postgres_user' => 'postgres', 'postgres_password' => 'a11b-postgres-password', 'postgres_db' => 'app', 'status' => 'running:healthy', 'image' => 'postgres:18-alpine']],
    [StandalonePostgresql::class, ['id' => 11, 'uuid' => 'a11b-stopped-postgres', 'name' => 'Stopped Postgres', 'postgres_user' => 'postgres', 'postgres_password' => 'a11b-stopped-password', 'postgres_db' => 'app', 'status' => 'exited:unhealthy']],
    [StandalonePostgresql::class, ['id' => 12, 'uuid' => 'a11b-delete-postgres', 'name' => 'Delete Postgres', 'postgres_user' => 'postgres', 'postgres_password' => 'a11b-delete-password', 'postgres_db' => 'app', 'status' => 'running:healthy']],
    [StandalonePostgresql::class, ['id' => 14, 'uuid' => 'a11b-clone-postgres', 'name' => 'Clone Postgres', 'postgres_user' => 'postgres', 'postgres_password' => 'a11b-clone-password', 'postgres_db' => 'app', 'status' => 'running:healthy']],
    [StandaloneRedis::class, ['id' => 10, 'uuid' => 'a11b-redis', 'name' => 'Redis A', 'status' => 'running:healthy', 'image' => 'valkey/valkey:9-alpine']],
    [StandaloneMysql::class, ['id' => 10, 'uuid' => 'a11b-mysql', 'name' => 'MySQL A', 'mysql_user' => 'app', 'mysql_password' => 'a11b-mysql-password', 'mysql_root_password' => 'a11b-mysql-root-password', 'mysql_database' => 'app', 'status' => 'running:healthy']],
    [StandaloneMariadb::class, ['id' => 10, 'uuid' => 'a11b-mariadb', 'name' => 'MariaDB A', 'mariadb_user' => 'app', 'mariadb_password' => 'a11b-mariadb-password', 'mariadb_root_password' => 'a11b-mariadb-root-password', 'mariadb_database' => 'app', 'status' => 'running:healthy']],
    [StandaloneMongodb::class, ['id' => 10, 'uuid' => 'a11b-mongodb', 'name' => 'Mongo A', 'mongo_initdb_root_username' => 'root', 'mongo_initdb_root_password' => 'a11b-mongo-password', 'mongo_initdb_database' => 'app', 'status' => 'running:healthy']],
    [StandaloneKeydb::class, ['id' => 10, 'uuid' => 'a11b-keydb', 'name' => 'KeyDB A', 'keydb_password' => 'a11b-keydb-password', 'status' => 'running:healthy']],
    [StandaloneDragonfly::class, ['id' => 10, 'uuid' => 'a11b-dragonfly', 'name' => 'Dragonfly A', 'dragonfly_password' => 'a11b-dragonfly-password', 'status' => 'running:healthy']],
    [StandaloneClickhouse::class, ['id' => 10, 'uuid' => 'a11b-clickhouse', 'name' => 'Clickhouse A', 'clickhouse_admin_user' => 'default', 'clickhouse_admin_password' => 'a11b-clickhouse-password', 'status' => 'running:healthy']],
    [StandaloneSqlite::class, ['id' => 10, 'uuid' => 'a11b-sqlite', 'name' => 'SQLite A', 'image' => 'ghcr.io/coollabsio/sqlite:latest', 'sqlite_databases' => 'app', 'status' => 'running:healthy']],
];

foreach ($engineRows as [$class, $row]) {
    $class::forceCreate($row + [
        'destination_type' => StandaloneDocker::class,
        'destination_id' => 10,
        'environment_id' => 10,
    ]);
}

StandalonePostgresql::forceCreate([
    'id' => 13,
    'uuid' => 'a11b-postgres-b',
    'name' => 'Postgres B',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a11b-postgres-b-password',
    'postgres_db' => 'postgres',
    'status' => 'running:healthy',
    'destination_type' => StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 11,
]);

Application::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-application',
    'name' => 'Application A',
    'git_repository' => 'coollabsio/coolify',
    'git_branch' => 'main',
    'build_pack' => 'dockerfile',
    'destination_type' => StandaloneDocker::class,
    'destination_id' => 10,
    'environment_id' => 10,
]);

LocalPersistentVolume::forceCreate([
    'id' => 20,
    'uuid' => 'a11b-sqlite-volume',
    'name' => 'sqlite-data-a11b-sqlite',
    'mount_path' => '/app/',
    'resource_type' => Application::class,
    'resource_id' => 10,
    'standalone_sqlite_id' => 10,
]);

EnvironmentVariable::forceCreate([
    'id' => 20,
    'uuid' => 'a11b-clone-secret',
    'key' => 'CLONE_SECRET',
    'value' => 'a11b-clone-secret-value',
    'resourceable_type' => StandalonePostgresql::class,
    'resourceable_id' => 14,
]);

$cloneVolume = LocalPersistentVolume::query()
    ->where('resource_type', StandalonePostgresql::class)
    ->where('resource_id', 14)
    ->firstOrFail();
DB::table('local_persistent_volumes')
    ->where('id', $cloneVolume->id)
    ->update(['uuid' => 'a11b-clone-volume']);
$cloneVolume->uuid = 'a11b-clone-volume';

DB::table('local_file_volumes')->insert([
    'id' => 10,
    'uuid' => 'a11b-clone-file',
    'fs_path' => '/data/coolify/databases/a11b-clone-postgres/config.conf',
    'mount_path' => '/config.conf',
    'content' => null,
    'resource_type' => StandalonePostgresql::class,
    'resource_id' => 14,
    'created_at' => '2026-12-01 00:00:00',
    'updated_at' => '2026-12-01 00:00:00',
    'is_directory' => true,
    'is_preview_suffix_enabled' => true,
    'is_based_on_git' => false,
    'is_host_file' => false,
    'fs_path_hash' => hash('sha256', '/data/coolify/databases/a11b-clone-postgres/config.conf'),
    'variable_fs_path' => null,
]);

EnvironmentVariable::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-delete-secret',
    'key' => 'DELETE_SECRET',
    'value' => 'a11b-delete-secret-value',
    'resourceable_type' => StandalonePostgresql::class,
    'resourceable_id' => 12,
]);

Tag::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-tag-database',
    'name' => 'database',
    'team_id' => 10,
]);
Tag::forceCreate([
    'id' => 11,
    'uuid' => 'a11b-tag-unlinked',
    'name' => 'unlinked',
    'team_id' => 10,
]);
DB::table('taggables')->insert([
    ['tag_id' => 10, 'taggable_type' => StandalonePostgresql::class, 'taggable_id' => 14],
]);

S3Storage::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-s3-one',
    'name' => 'Storage One',
    'team_id' => 10,
    'key' => 'a11b-s3-one-key',
    'secret' => 'a11b-s3-one-secret',
    'bucket' => 'a11b-bucket-one',
    'endpoint' => 'https://s3.example.com',
    'region' => 'us-east-1',
    'is_usable' => true,
]);

ScheduledDatabaseBackup::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-backup-postgres',
    'team_id' => 10,
    'database_type' => StandalonePostgresql::class,
    'database_id' => 10,
    'frequency' => '0 0 * * *',
    'enabled' => true,
    'save_s3' => true,
    's3_storage_id' => 10,
    'databases_to_backup' => 'app',
    'timeout' => 3600,
    'created_at' => '2026-12-01 01:00:00',
]);

DB::table('scheduled_database_backup_s3_storage')->insert([
    ['id' => 10, 'scheduled_database_backup_id' => 10, 's3_storage_id' => 10],
]);

ScheduledDatabaseBackupExecution::forceCreate([
    'id' => 10,
    'uuid' => 'a11b-execution-one',
    'scheduled_database_backup_id' => 10,
    'status' => 'success',
    'size' => 1024,
    'filename' => 'a11b-postgres-2026-12-01.sql.gz',
    'database_name' => 'app',
    'message' => 'backup complete',
    'created_at' => '2026-12-01 02:00:00',
    'finished_at' => '2026-12-01 02:01:00',
]);

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers',
    'server_settings', 'private_keys', 'standalone_dockers', 'standalone_postgresqls',
    'standalone_redis', 'standalone_mongodbs', 'standalone_mysqls',
    'standalone_mariadbs', 'standalone_keydbs', 'standalone_dragonflies',
    'standalone_clickhouses', 'standalone_sqlites', 'environment_variables',
    'applications', 'local_persistent_volumes', 'local_file_volumes', 'tags',
    's3_storages', 'scheduled_database_backups',
    'scheduled_database_backup_executions', 'scheduled_database_backup_s3_storage',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'project' => 'a11b-project',
        'environment' => 'a11b-environment',
        'staging' => 'a11b-staging',
        'server' => 'a11b-server',
        'destination' => 'a11b-destination',
        'destination_two' => 'a11b-destination-two',
        'postgres' => 'a11b-postgres',
        'stopped_postgres' => 'a11b-stopped-postgres',
        'delete_postgres' => 'a11b-delete-postgres',
        'clone_postgres' => 'a11b-clone-postgres',
        'postgres_other_team' => 'a11b-postgres-b',
        'redis' => 'a11b-redis',
        'mysql' => 'a11b-mysql',
        'mariadb' => 'a11b-mariadb',
        'mongodb' => 'a11b-mongodb',
        'keydb' => 'a11b-keydb',
        'dragonfly' => 'a11b-dragonfly',
        'clickhouse' => 'a11b-clickhouse',
        'sqlite' => 'a11b-sqlite',
        'clone_secret' => 'a11b-clone-secret',
        'clone_file' => 'a11b-clone-file',
        'clone_volume' => $cloneVolume->uuid,
        'tag_database' => 'a11b-tag-database',
        'tag_unlinked' => 'a11b-tag-unlinked',
        's3_one' => 'a11b-s3-one',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a11b-read-secret-00000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a11b-write-secret-0000000000000000000000'),
        'deploy' => apiFixtureToken(3, 10, '10', ['deploy'], 'a11b-deploy-secret-000000000000000000000'),
        'delete' => apiFixtureToken(4, 10, '10', ['delete'], 'a11b-delete-secret-000000000000000000000'),
        'sensitive' => apiFixtureToken(5, 10, '10', ['root'], 'a11b-root-secret-000000000000000000000000'),
        'write_deploy' => apiFixtureToken(6, 10, '10', ['write', 'deploy'], 'a11b-write-deploy-secret-00000000000000000'),
    ],
];
