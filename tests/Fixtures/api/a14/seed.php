<?php

/**
 * Seed of the scheduled tasks and storage backups area (task A-14).
 *
 * Team 10 owns an application and a service, each with a persistent volume and
 * a mounted directory, a scheduled task, and one storage backup schedule. Team
 * 20 owns an application that team 10 must not reach. The rows are written with
 * fixed ids, uuids, and secrets, so the recorded cases stay stable between runs.
 *
 * The volume rows are inserted through the query builder on purpose: creating a
 * LocalFileVolume through its model would queue a storage save to a server that
 * this fixture does not contact.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], [
        'is_api_enabled' => true,
        'fqdn' => 'http://localhost',
        'public_ipv4' => null,
        'public_ipv6' => null,
    ]);
});

Team::forceCreate([
    'id' => 10,
    'name' => 'Team Alpha',
    'personal_team' => false,
    'show_boarding' => false,
]);
Team::forceCreate([
    'id' => 20,
    'name' => 'Team Beta',
    'personal_team' => false,
    'show_boarding' => false,
]);

User::forceCreate([
    'id' => 10,
    'name' => 'Jane Cooper',
    'email' => 'jane@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
User::forceCreate([
    'id' => 11,
    'name' => 'Alex Doe',
    'email' => 'alex.doe@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
User::forceCreate([
    'id' => 20,
    'name' => 'Sam Lee',
    'email' => 'sam@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);

foreach ([[10, 10, 'owner', null], [10, 11, 'member', [['scope' => 'team', 'levels' => ['read']]]], [20, 20, 'owner', null]] as [$teamId, $userId, $role, $access]) {
    DB::table('team_user')->insert([
        'team_id' => $teamId,
        'user_id' => $userId,
        'role' => $role,
        'access' => $access === null ? null : json_encode($access),
        'created_at' => '2026-01-01 00:00:00',
        'updated_at' => '2026-01-01 00:00:00',
    ]);
}

$privateKey = PrivateKey::forceCreate([
    'id' => 10,
    'uuid' => 'a14-key-alpha',
    'team_id' => 10,
    'name' => 'Alpha Key',
    'description' => 'Key of team alpha',
    'private_key' => a14PrivateKeyPem(),
]);
PrivateKey::forceCreate([
    'id' => 20,
    'uuid' => 'a14-key-beta',
    'team_id' => 20,
    'name' => 'Beta Key',
    'description' => 'Key of team beta',
    'private_key' => a14PrivateKeyPem(),
]);

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a14-server-alpha',
    'name' => 'Alpha Server',
    'description' => 'Server of team alpha',
    'ip' => '10.0.0.10',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => 10,
]);
$server->settings->update([
    'is_reachable' => false,
    'is_usable' => false,
]);

Server::forceCreate([
    'id' => 20,
    'uuid' => 'a14-server-beta',
    'name' => 'Beta Server',
    'description' => 'Server of team beta',
    'ip' => '10.0.0.20',
    'port' => 22,
    'user' => 'root',
    'team_id' => 20,
    'private_key_id' => 20,
]);

$destination = $server->standaloneDockers()->firstOrFail();
$destination->forceFill([
    'uuid' => 'a14-destination-alpha',
    'name' => 'Alpha Destination',
    'network' => 'a14-alpha-net',
])->save();

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a14-project',
    'team_id' => 10,
    'name' => 'Alpha Project',
    'description' => 'Project of team alpha',
]);
$environment = $project->environments()->firstOrFail();

Application::forceCreate([
    'id' => 10,
    'uuid' => 'a14-application',
    'name' => 'Alpha Application',
    'description' => 'Application of team alpha',
    'environment_id' => $environment->id,
    'destination_type' => $destination->getMorphClass(),
    'destination_id' => $destination->id,
    'git_repository' => 'https://example.com/example/alpha-application.git',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'fqdn' => 'https://alpha.example.com',
    'status' => 'running:healthy',
]);

Service::forceCreate([
    'id' => 10,
    'uuid' => 'a14-service',
    'name' => 'Alpha Service',
    'description' => 'Service of team alpha',
    'environment_id' => $environment->id,
    'server_id' => $server->id,
    'destination_type' => $destination->getMorphClass(),
    'destination_id' => $destination->id,
    'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
    'docker_compose' => "services:\n  web:\n    image: nginx:alpine\n",
    'service_type' => 'compose',
]);

ServiceApplication::forceCreate([
    'id' => 10,
    'uuid' => 'a14-service-application',
    'name' => 'web',
    'human_name' => 'Web',
    'description' => 'Web container of the service',
    'fqdn' => 'https://web.example.com',
    'status' => 'running:healthy',
    'service_id' => 10,
    'image' => 'nginx:alpine',
]);

ServiceDatabase::forceCreate([
    'id' => 10,
    'uuid' => 'a14-service-database',
    'name' => 'cache',
    'human_name' => 'Cache',
    'description' => 'Redis of the service',
    'status' => 'running:healthy',
    'service_id' => 10,
    'image' => 'redis:7-alpine',
    'custom_type' => 'redis',
]);

$morphApplication = Application::class;
$morphServiceApplication = ServiceApplication::class;
$morphServiceDatabase = ServiceDatabase::class;

// One persistent volume of the application, one mounted directory, and a
// single file that cannot be backed up.
DB::table('local_persistent_volumes')->insert([
    'id' => 10,
    'uuid' => 'a14-volume',
    'name' => 'a14-volume',
    'mount_path' => '/data',
    'host_path' => null,
    'container_id' => null,
    'resource_type' => $morphApplication,
    'resource_id' => 10,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'is_preview_suffix_enabled' => true,
    'ignores_compose_driver_options' => false,
]);
DB::table('local_file_volumes')->insert([
    'id' => 10,
    'uuid' => 'a14-directory',
    'fs_path' => '/data/a14-directory',
    'mount_path' => '/app/data',
    'content' => null,
    'resource_type' => $morphApplication,
    'resource_id' => 10,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'is_directory' => true,
    'is_preview_suffix_enabled' => true,
    'is_based_on_git' => false,
    'is_host_file' => false,
    'fs_path_hash' => hash('sha256', '/data/a14-directory'),
    'variable_fs_path' => null,
    'chown' => null,
    'chmod' => null,
]);
// A volume that has no schedule yet, so a put case creates one.
DB::table('local_persistent_volumes')->insert([
    'id' => 12,
    'uuid' => 'a14-volume-new',
    'name' => 'a14-volume-new',
    'mount_path' => '/var/lib',
    'host_path' => null,
    'container_id' => null,
    'resource_type' => $morphApplication,
    'resource_id' => 10,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'is_preview_suffix_enabled' => true,
    'ignores_compose_driver_options' => false,
]);
DB::table('local_file_volumes')->insert([
    'id' => 11,
    'uuid' => 'a14-file',
    'fs_path' => '/data/a14-file.txt',
    'mount_path' => '/app/file.txt',
    'content' => null,
    'resource_type' => $morphApplication,
    'resource_id' => 10,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'is_directory' => false,
    'is_preview_suffix_enabled' => true,
    'is_based_on_git' => false,
    'is_host_file' => false,
    'fs_path_hash' => hash('sha256', '/data/a14-file.txt'),
    'variable_fs_path' => null,
    'chown' => null,
    'chmod' => null,
]);

// A volume of the service application and a directory of the service database.
DB::table('local_persistent_volumes')->insert([
    'id' => 11,
    'uuid' => 'a14-service-volume',
    'name' => 'a14-service-volume',
    'mount_path' => '/var/web',
    'host_path' => null,
    'container_id' => null,
    'resource_type' => $morphServiceApplication,
    'resource_id' => 10,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'is_preview_suffix_enabled' => true,
    'ignores_compose_driver_options' => false,
]);
DB::table('local_file_volumes')->insert([
    'id' => 12,
    'uuid' => 'a14-service-directory',
    'fs_path' => '/data/a14-service-directory',
    'mount_path' => '/var/cache',
    'content' => null,
    'resource_type' => $morphServiceDatabase,
    'resource_id' => 10,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'is_directory' => true,
    'is_preview_suffix_enabled' => true,
    'is_based_on_git' => false,
    'is_host_file' => false,
    'fs_path_hash' => hash('sha256', '/data/a14-service-directory'),
    'variable_fs_path' => null,
    'chown' => null,
    'chmod' => null,
]);

ScheduledTask::forceCreate([
    'id' => 10,
    'uuid' => 'a14-task-app',
    'enabled' => true,
    'name' => 'a14-backup-task',
    'command' => 'php artisan backup:run',
    'frequency' => '0 2 * * *',
    'container' => null,
    'timeout' => 300,
    'use_shell' => true,
    'team_id' => 10,
    'application_id' => 10,
]);
ScheduledTask::forceCreate([
    'id' => 11,
    'uuid' => 'a14-task-app-disabled',
    'enabled' => false,
    'name' => 'a14-disabled-task',
    'command' => 'echo disabled',
    'frequency' => 'daily',
    'container' => 'web',
    'timeout' => 120,
    'use_shell' => false,
    'team_id' => 10,
    'application_id' => 10,
]);
ScheduledTask::forceCreate([
    'id' => 12,
    'uuid' => 'a14-task-service',
    'enabled' => true,
    'name' => 'a14-service-task',
    'command' => 'sh /scripts/cleanup.sh',
    'frequency' => '*/5 * * * *',
    'container' => 'web',
    'timeout' => 300,
    'use_shell' => true,
    'team_id' => 10,
    'service_id' => 10,
]);
ScheduledTask::forceCreate([
    'id' => 20,
    'uuid' => 'a14-task-beta',
    'enabled' => false,
    'name' => 'a14-beta-task',
    'command' => 'echo beta',
    'frequency' => '0 0 * * *',
    'container' => null,
    'timeout' => 300,
    'use_shell' => true,
    'team_id' => 20,
]);

ScheduledTaskExecution::forceCreate([
    'id' => 10,
    'uuid' => 'a14-execution-success',
    'status' => 'success',
    'message' => 'Backup finished.',
    'scheduled_task_id' => 10,
    'created_at' => '2026-02-01 02:00:00',
    'updated_at' => '2026-02-01 02:00:05',
    'started_at' => '2026-02-01 02:00:00',
    'finished_at' => '2026-02-01 02:00:05',
    'retry_count' => 0,
    'duration' => 5.25,
]);
ScheduledTaskExecution::forceCreate([
    'id' => 11,
    'uuid' => 'a14-execution-failed',
    'status' => 'failed',
    'message' => 'Backup failed with exit code 1.',
    'scheduled_task_id' => 10,
    'created_at' => '2026-02-02 02:00:00',
    'updated_at' => '2026-02-02 02:00:02',
    'started_at' => '2026-02-02 02:00:00',
    'finished_at' => '2026-02-02 02:00:02',
    'retry_count' => 1,
    'duration' => 2.5,
]);

S3Storage::forceCreate([
    'id' => 100,
    'uuid' => 'a14-s3-alpha',
    'name' => 'Alpha Storage',
    'description' => 'Primary backups',
    'type' => 's3',
    'team_id' => 10,
    'endpoint' => 'https://1.1.1.1',
    'bucket' => 'a14-alpha-bucket',
    'region' => 'eu-west-1',
    'key' => 'alpha-key',
    'secret' => 'alpha-secret',
    'use_path_style_endpoint' => true,
    'skip_tls_verification' => false,
    'is_usable' => true,
]);
S3Storage::forceCreate([
    'id' => 101,
    'uuid' => 'a14-s3-secondary',
    'name' => 'Secondary Storage',
    'description' => null,
    'type' => 's3',
    'team_id' => 10,
    'endpoint' => 'https://1.1.1.2',
    'bucket' => 'a14-secondary-bucket',
    'region' => 'eu-west-1',
    'key' => 'secondary-key',
    'secret' => 'secondary-secret',
    'use_path_style_endpoint' => true,
    'skip_tls_verification' => false,
    'is_usable' => true,
]);
S3Storage::forceCreate([
    'id' => 102,
    'uuid' => 'a14-s3-unusable',
    'name' => 'Unusable Storage',
    'description' => null,
    'type' => 's3',
    'team_id' => 10,
    'endpoint' => 'https://1.1.1.3',
    'bucket' => 'a14-unusable-bucket',
    'region' => 'eu-west-1',
    'key' => 'unusable-key',
    'secret' => 'unusable-secret',
    'use_path_style_endpoint' => true,
    'skip_tls_verification' => false,
    'is_usable' => false,
]);
S3Storage::forceCreate([
    'id' => 103,
    'uuid' => 'a14-s3-beta',
    'name' => 'Beta Storage',
    'description' => null,
    'type' => 's3',
    'team_id' => 20,
    'endpoint' => 'https://1.1.1.4',
    'bucket' => 'a14-beta-bucket',
    'region' => 'eu-west-1',
    'key' => 'beta-key',
    'secret' => 'beta-secret',
    'use_path_style_endpoint' => true,
    'skip_tls_verification' => false,
    'is_usable' => true,
]);

// A schedule of the application volume, one of the application directory with
// an execution whose local archive is already gone, and one of the service
// directory with a running execution that blocks a delete.
DB::table('scheduled_volume_backups')->insert([
    'id' => 10,
    'uuid' => 'a14-backup-volume',
    'backupable_type' => 'App\Models\LocalPersistentVolume',
    'backupable_id' => 10,
    'team_id' => 10,
    's3_storage_id' => null,
    'frequency' => '0 3 * * *',
    'enabled' => true,
    'save_s3' => false,
    'disable_local_backup' => false,
    'stop_during_backup' => false,
    'retention_amount_locally' => 7,
    'retention_days_locally' => 0,
    'retention_max_storage_locally' => 0,
    'retention_amount_s3' => 7,
    'retention_days_s3' => 0,
    'retention_max_storage_s3' => 0,
    'timeout' => 36000,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'missing_backup_notification_days' => 0,
]);
DB::table('scheduled_volume_backups')->insert([
    'id' => 11,
    'uuid' => 'a14-backup-directory',
    'backupable_type' => 'App\Models\LocalFileVolume',
    'backupable_id' => 10,
    'team_id' => 10,
    's3_storage_id' => null,
    'frequency' => '0 4 * * *',
    'enabled' => true,
    'save_s3' => false,
    'disable_local_backup' => false,
    'stop_during_backup' => false,
    'retention_amount_locally' => 3,
    'retention_days_locally' => 0,
    'retention_max_storage_locally' => 0,
    'retention_amount_s3' => 7,
    'retention_days_s3' => 0,
    'retention_max_storage_s3' => 0,
    'timeout' => 36000,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'missing_backup_notification_days' => 0,
]);
DB::table('scheduled_volume_backup_executions')->insert([
    'id' => 10,
    'uuid' => 'a14-backup-execution',
    'scheduled_volume_backup_id' => 11,
    's3_storage_id' => null,
    'status' => 'success',
    'message' => 'Archived.',
    'size' => 1024,
    'filename' => 'a14-archive.tar.gz',
    'stop_container_ids' => null,
    'stop_recovery_pending' => false,
    's3_cleanup_pending' => false,
    'finished_at' => '2026-01-02 04:00:00',
    'local_storage_deleted' => true,
    's3_storage_deleted' => false,
    's3_uploaded' => null,
    'created_at' => '2026-01-02 04:00:00',
    'updated_at' => '2026-01-02 04:00:00',
    'recovery_last_attempt_at' => null,
    'recovery_error' => null,
    'recovery_needs_attention' => false,
    'worker_host' => null,
]);
DB::table('scheduled_volume_backups')->insert([
    'id' => 12,
    'uuid' => 'a14-backup-service-directory',
    'backupable_type' => 'App\Models\LocalFileVolume',
    'backupable_id' => 12,
    'team_id' => 10,
    's3_storage_id' => null,
    'frequency' => '0 5 * * *',
    'enabled' => true,
    'save_s3' => false,
    'disable_local_backup' => false,
    'stop_during_backup' => false,
    'retention_amount_locally' => 7,
    'retention_days_locally' => 0,
    'retention_max_storage_locally' => 0,
    'retention_amount_s3' => 7,
    'retention_days_s3' => 0,
    'retention_max_storage_s3' => 0,
    'timeout' => 36000,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'missing_backup_notification_days' => 0,
]);
DB::table('scheduled_volume_backup_executions')->insert([
    'id' => 11,
    'uuid' => 'a14-backup-execution-running',
    'scheduled_volume_backup_id' => 12,
    's3_storage_id' => null,
    'status' => 'running',
    'message' => null,
    'size' => 0,
    'filename' => null,
    'stop_container_ids' => null,
    'stop_recovery_pending' => false,
    's3_cleanup_pending' => false,
    'finished_at' => null,
    'local_storage_deleted' => false,
    's3_storage_deleted' => false,
    's3_uploaded' => null,
    'created_at' => '2026-01-03 05:00:00',
    'updated_at' => '2026-01-03 05:00:00',
    'recovery_last_attempt_at' => null,
    'recovery_error' => null,
    'recovery_needs_attention' => false,
    'worker_host' => null,
]);

foreach ([
    'teams', 'users', 'team_user', 'private_keys', 'servers', 'server_settings',
    'standalone_dockers', 'projects', 'environments', 'applications', 'services',
    'service_applications', 'service_databases', 'local_persistent_volumes',
    'local_file_volumes', 'scheduled_tasks', 'scheduled_task_executions',
    's3_storages', 'scheduled_volume_backups', 'scheduled_volume_backup_executions',
    'instance_settings',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'application' => 'a14-application',
        'service' => 'a14-service',
        'other_application' => 'a14-application-missing',
        'task' => 'a14-task-app',
        'disabled_task' => 'a14-task-app-disabled',
        'service_task' => 'a14-task-service',
        'volume' => 'a14-volume',
        'volume_new' => 'a14-volume-new',
        'directory' => 'a14-directory',
        'file' => 'a14-file',
        'service_volume' => 'a14-service-volume',
        'service_directory' => 'a14-service-directory',
        'unbacked_volume' => 'a14-file',
        's3' => 'a14-s3-alpha',
        's3_secondary' => 'a14-s3-secondary',
        's3_unusable' => 'a14-s3-unusable',
        's3_other_team' => 'a14-s3-beta',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a14-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a14-write-secret-00000000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a14-delete-secret-000000000000000000000'),
        'deploy' => apiFixtureToken(4, 10, '10', ['read', 'write', 'deploy'], 'a14-deploy-secret-000000000000000000000'),
        'sensitive' => apiFixtureToken(5, 10, '10', ['read', 'read:sensitive'], 'a14-sensitive-secret-000000000000000000'),
        'member_read' => apiFixtureToken(6, 11, '10', ['read'], 'a14-member-read-secret-00000000000000000'),
    ],
];

/**
 * A fixed PEM key, so the seed writes no generated secret.
 */
function a14PrivateKeyPem(): string
{
    return <<<'KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevAAAAJi/QySHv0Mk
hwAAAAtzc2gtZWQyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevA
AAAECBQw4jg1WRT2IGHMncCiZhURCts2s24HoDS0thHnnRKVuGmoeGq/pojrsyP1pszcNV
uZx9iFkCELtxrh31QJ68AAAAEXNhaWxANzZmZjY2ZDJlMmRkAQIDBA==
-----END OPENSSH PRIVATE KEY-----
KEY;
}
