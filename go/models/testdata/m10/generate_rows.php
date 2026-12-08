<?php

/**
 * Builds the M-10 model rows (backup storages, database backup schedules,
 * their executions and S3 replicas, and volume backup schedules, their
 * executions and replicas) with the real PHP models and casts. The Go test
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

use App\Models\PrivateKey;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Team;

$createdAt = '2026-01-02 03:04:05';
$lastExecutionAt = '2026-02-03 04:05:06';
$finishedAt = '2026-02-03 04:06:07';
$recoveryAttemptAt = '2026-02-04 05:06:07';

$key = generateSSHKey('ed25519');

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'description' => 'Owns the backups',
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

function sshKeyRow(int $id, string $uuid, string $name, int $teamID, array $key, string $createdAt): PrivateKey
{
    $privateKey = new PrivateKey;
    $privateKey->forceFill([
        'id' => $id,
        'uuid' => $uuid,
        'name' => $name,
        'description' => null,
        'private_key' => $key['private'],
        'is_git_related' => false,
        'team_id' => $teamID,
        'created_at' => $createdAt,
        'updated_at' => $createdAt,
        'fingerprint' => PrivateKey::generateFingerprint($key['private']),
    ]);

    return $privateKey;
}

$privateKey = sshKeyRow(4, 'privatekeypublicid0004', 'Backup key', 9, $key, $createdAt);
$otherPrivateKey = sshKeyRow(5, 'privatekeypublicid0005', 'Other team key', 10, $key, $createdAt);

function storageRow(array $values): S3Storage
{
    $storage = new S3Storage;
    $storage->forceFill($values);

    return $storage;
}

$s3Storage = storageRow([
    'id' => 100,
    'uuid' => 'storagepublicid00000100',
    'name' => 'Backups bucket',
    'description' => 'Holds the database dumps',
    'region' => 'eu-central-1',
    'key' => 'AKIAEXAMPLE123',
    'secret' => 's3-secret-value',
    'bucket' => 'coolify-backups',
    'endpoint' => 'https://s3.example.com',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_usable' => true,
    'unusable_email_sent' => false,
    'use_path_style_endpoint' => true,
    'type' => 's3',
    'skip_tls_verification' => false,
]);

$sftpStorage = storageRow([
    'id' => 101,
    'uuid' => 'storagepublicid00000101',
    'name' => 'SFTP vault',
    'description' => null,
    'region' => 'us-east-1',
    'key' => 'sftp-user',
    'secret' => 'sftp-password',
    'bucket' => null,
    'endpoint' => 'sftp://backup.example.com:2222/backups',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_usable' => true,
    'unusable_email_sent' => false,
    'use_path_style_endpoint' => true,
    'type' => 'sftp',
    'private_key_id' => 4,
    'sftp_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEbE4P1xdLxAHhk4dUxZrW7Rxd89635g4OMfGdbBww/Q',
    'skip_tls_verification' => false,
]);

$otherStorage = storageRow([
    'id' => 102,
    'uuid' => 'storagepublicid00000102',
    'name' => 'Foreign bucket',
    'description' => null,
    'region' => 'us-east-1',
    'key' => 'other-key',
    'secret' => 'other-secret',
    'bucket' => 'other-bucket',
    'endpoint' => 'https://other.example.com',
    'team_id' => 10,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_usable' => true,
    'unusable_email_sent' => false,
    'use_path_style_endpoint' => true,
    'type' => 's3',
    'skip_tls_verification' => false,
]);

$coldStorage = storageRow([
    'id' => 103,
    'uuid' => 'storagepublicid00000103',
    'name' => 'Cold archive',
    'description' => 'A self-signed endpoint',
    'region' => 'ap-south-1',
    'key' => 'cold-key',
    'secret' => 'cold-secret',
    'bucket' => 'cold-bucket',
    'endpoint' => 'https://cold.example.com:9443',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_usable' => true,
    'unusable_email_sent' => true,
    'use_path_style_endpoint' => false,
    'type' => 's3',
    'skip_tls_verification' => true,
]);

$foreignKeyStorage = storageRow([
    'id' => 104,
    'uuid' => 'storagepublicid00000104',
    'name' => 'Wrong key storage',
    'description' => null,
    'region' => 'us-east-1',
    'key' => 'wrong-key',
    'secret' => 'wrong-secret',
    'bucket' => null,
    'endpoint' => 'sftp://wrong.example.com:22/',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_usable' => false,
    'unusable_email_sent' => false,
    'use_path_style_endpoint' => true,
    'type' => 'sftp',
    'private_key_id' => 5,
    'sftp_host_key' => null,
    'skip_tls_verification' => false,
]);

function databaseSchedule(array $values): ScheduledDatabaseBackup
{
    $schedule = new ScheduledDatabaseBackup;
    $schedule->forceFill($values);

    return $schedule;
}

$postgresSchedule = databaseSchedule([
    'id' => 200,
    'description' => 'Nightly orders dump',
    'uuid' => 'scheduledpublicid000200',
    'enabled' => true,
    'save_s3' => true,
    'frequency' => '0 0 * * *',
    'database_backup_retention_amount_locally' => 7,
    'database_type' => 'standalone-postgresql',
    'database_id' => 101,
    's3_storage_id' => 100,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'databases_to_backup' => 'orders,analytics',
    'dump_all' => false,
    'database_backup_retention_days_locally' => 3,
    'database_backup_retention_max_storage_locally' => 12.5,
    'database_backup_retention_amount_s3' => 5,
    'database_backup_retention_days_s3' => 10,
    'database_backup_retention_max_storage_s3' => 2.25,
    'timeout' => 3600,
    'disable_local_backup' => false,
    'missing_backup_notification_days' => 2,
    'last_execution_at' => $lastExecutionAt,
]);

$mongoSchedule = databaseSchedule([
    'id' => 201,
    'description' => 'Mongo dump',
    'uuid' => 'scheduledpublicid000201',
    'enabled' => true,
    'save_s3' => true,
    'frequency' => '30 2 * * *',
    'database_backup_retention_amount_locally' => 3,
    'database_type' => 'standalone-mongodb',
    'database_id' => 104,
    's3_storage_id' => 103,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'databases_to_backup' => 'orders:root|metrics',
    'dump_all' => false,
    'database_backup_retention_days_locally' => 0,
    'database_backup_retention_max_storage_locally' => 0,
    'database_backup_retention_amount_s3' => 0,
    'database_backup_retention_days_s3' => 0,
    'database_backup_retention_max_storage_s3' => 0,
    'timeout' => 1800,
    'disable_local_backup' => true,
    'missing_backup_notification_days' => 0,
    'last_execution_at' => null,
]);

$otherSchedule = databaseSchedule([
    'id' => 202,
    'description' => 'Foreign dump',
    'uuid' => 'scheduledpublicid000202',
    'enabled' => true,
    'save_s3' => true,
    'frequency' => '0 3 * * *',
    'database_backup_retention_amount_locally' => 1,
    'database_type' => 'standalone-mysql',
    'database_id' => 102,
    's3_storage_id' => null,
    'team_id' => 10,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'databases_to_backup' => null,
    'dump_all' => true,
    'database_backup_retention_days_locally' => 0,
    'database_backup_retention_max_storage_locally' => 0,
    'database_backup_retention_amount_s3' => 0,
    'database_backup_retention_days_s3' => 0,
    'database_backup_retention_max_storage_s3' => 0,
    'timeout' => 3600,
    'disable_local_backup' => false,
    'missing_backup_notification_days' => 0,
    'last_execution_at' => null,
]);

$fallbackSchedule = databaseSchedule([
    'id' => 203,
    'description' => 'Fallback name dump',
    'uuid' => 'scheduledpublicid000203',
    'enabled' => true,
    'save_s3' => false,
    'frequency' => '0 4 * * *',
    'database_backup_retention_amount_locally' => 1,
    'database_type' => 'standalone-postgresql',
    'database_id' => 105,
    's3_storage_id' => null,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'databases_to_backup' => null,
    'dump_all' => false,
    'database_backup_retention_days_locally' => 0,
    'database_backup_retention_max_storage_locally' => 0,
    'database_backup_retention_amount_s3' => 0,
    'database_backup_retention_days_s3' => 0,
    'database_backup_retention_max_storage_s3' => 0,
    'timeout' => 3600,
    'disable_local_backup' => true,
    'missing_backup_notification_days' => 0,
    'last_execution_at' => null,
]);

function databaseExecution(array $values): ScheduledDatabaseBackupExecution
{
    $execution = new ScheduledDatabaseBackupExecution;
    $execution->forceFill($values);

    return $execution;
}

$successExecution = databaseExecution([
    'id' => 300,
    'uuid' => 'executionpublicid00300',
    'status' => 'success',
    'message' => 'Dumped orders in 12s',
    'size' => '1048576',
    'filename' => '/backups/postgres/orders-2026-02-03.sql.gz',
    'scheduled_database_backup_id' => 200,
    'created_at' => '2026-02-03 04:05:00',
    'updated_at' => '2026-02-03 04:05:00',
    'database_name' => 'orders',
    'finished_at' => $finishedAt,
    'local_storage_deleted' => false,
    's3_storage_deleted' => false,
    's3_uploaded' => true,
    'worker_host' => 'php-worker-1',
]);

$failedExecution = databaseExecution([
    'id' => 301,
    'uuid' => 'executionpublicid00301',
    'status' => 'failed',
    'message' => 'pg_dump exited with code 1',
    'size' => null,
    'filename' => null,
    'scheduled_database_backup_id' => 200,
    'created_at' => '2026-02-03 05:05:00',
    'updated_at' => '2026-02-03 05:05:00',
    'database_name' => 'analytics',
    'finished_at' => '2026-02-03 05:06:00',
    'local_storage_deleted' => false,
    's3_storage_deleted' => false,
    's3_uploaded' => false,
    'worker_host' => 'php-worker-1',
]);

$mongoExecution = databaseExecution([
    'id' => 302,
    'uuid' => 'executionpublicid00302',
    'status' => 'running',
    'message' => null,
    'size' => null,
    'filename' => null,
    'scheduled_database_backup_id' => 201,
    'created_at' => '2026-02-03 06:05:00',
    'updated_at' => '2026-02-03 06:05:00',
    'database_name' => null,
    'finished_at' => null,
    'local_storage_deleted' => false,
    's3_storage_deleted' => false,
    's3_uploaded' => null,
    'worker_host' => null,
]);

$fallbackExecution = databaseExecution([
    'id' => 304,
    'uuid' => 'executionpublicid00304',
    'status' => 'success',
    'message' => null,
    'size' => '512',
    'filename' => '/backups/postgres/fallback.sql.gz',
    'scheduled_database_backup_id' => 203,
    'created_at' => '2026-02-03 07:05:00',
    'updated_at' => '2026-02-03 07:05:00',
    'database_name' => 'reports',
    'finished_at' => $finishedAt,
    'local_storage_deleted' => false,
    's3_storage_deleted' => false,
    's3_uploaded' => true,
    'worker_host' => 'php-worker-1',
]);

function volumeSchedule(array $values): ScheduledVolumeBackup
{
    $schedule = new ScheduledVolumeBackup;
    $schedule->forceFill($values);

    return $schedule;
}

$volumeSchedule = volumeSchedule([
    'id' => 500,
    'uuid' => 'volumeschedulepublic0500',
    'backupable_type' => 'App\Models\LocalPersistentVolume',
    'backupable_id' => 1,
    'team_id' => 9,
    's3_storage_id' => 100,
    'frequency' => '0 1 * * *',
    'enabled' => true,
    'save_s3' => true,
    'disable_local_backup' => false,
    'stop_during_backup' => true,
    'retention_amount_locally' => 4,
    'retention_days_locally' => 7,
    'retention_max_storage_locally' => 1.5,
    'retention_amount_s3' => 2,
    'retention_days_s3' => 14,
    'retention_max_storage_s3' => 3.75,
    'timeout' => 36000,
    'missing_backup_notification_days' => 3,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$directorySchedule = volumeSchedule([
    'id' => 501,
    'uuid' => 'volumeschedulepublic0501',
    'backupable_type' => 'App\Models\LocalFileVolume',
    'backupable_id' => 2,
    'team_id' => 9,
    's3_storage_id' => null,
    'frequency' => '0 2 * * *',
    'enabled' => false,
    'save_s3' => false,
    'disable_local_backup' => true,
    'stop_during_backup' => false,
    'retention_amount_locally' => 0,
    'retention_days_locally' => 0,
    'retention_max_storage_locally' => 0,
    'retention_amount_s3' => 0,
    'retention_days_s3' => 0,
    'retention_max_storage_s3' => 0,
    'timeout' => 36000,
    'missing_backup_notification_days' => 0,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

function volumeExecution(array $values): ScheduledVolumeBackupExecution
{
    $execution = new ScheduledVolumeBackupExecution;
    $execution->forceFill($values);

    return $execution;
}

$volumeExecution = volumeExecution([
    'id' => 600,
    'uuid' => 'volumeexecutionpublic600',
    'scheduled_volume_backup_id' => 500,
    's3_storage_id' => 100,
    'status' => 'success',
    'message' => 'Archived the volume',
    'size' => 2048,
    'filename' => '/backups/volumes/sqlite-data.tar.gz',
    'stop_container_ids' => [11, 12],
    'stop_recovery_pending' => true,
    's3_cleanup_pending' => true,
    'finished_at' => $finishedAt,
    'local_storage_deleted' => false,
    's3_storage_deleted' => false,
    's3_uploaded' => true,
    'recovery_last_attempt_at' => $recoveryAttemptAt,
    'recovery_error' => 'stop-timeout',
    'recovery_needs_attention' => true,
    'worker_host' => 'php-worker-2',
    'created_at' => '2026-02-03 07:05:00',
    'updated_at' => '2026-02-03 07:05:00',
]);

$secondVolumeExecution = volumeExecution([
    'id' => 601,
    'uuid' => 'volumeexecutionpublic601',
    'scheduled_volume_backup_id' => 500,
    's3_storage_id' => 100,
    'status' => 'failed',
    'message' => null,
    'size' => 0,
    'filename' => null,
    'stop_container_ids' => null,
    'stop_recovery_pending' => false,
    's3_cleanup_pending' => false,
    'finished_at' => null,
    'local_storage_deleted' => true,
    's3_storage_deleted' => false,
    's3_uploaded' => true,
    'recovery_last_attempt_at' => null,
    'recovery_error' => null,
    'recovery_needs_attention' => false,
    'worker_host' => null,
    'created_at' => '2026-02-03 08:05:00',
    'updated_at' => '2026-02-03 08:05:00',
]);

$pivot = static fn (int $id, string $parentColumn, int $parentID, int $storageID, string $createdAt): array => [
    'id' => $id,
    'raw' => [
        'id' => $id,
        $parentColumn => $parentID,
        's3_storage_id' => $storageID,
        'created_at' => $createdAt,
        'updated_at' => $createdAt,
    ],
];

$replica400 = (new App\Models\DatabaseBackupS3Replica)->forceFill([
    'id' => 400,
    'execution_id' => 300,
    's3_storage_id' => 100,
    's3_uploaded' => true,
    's3_storage_deleted' => false,
    'message' => 'Uploaded',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$replica401 = (new App\Models\DatabaseBackupS3Replica)->forceFill([
    'id' => 401,
    'execution_id' => 300,
    's3_storage_id' => 103,
    's3_uploaded' => true,
    's3_storage_deleted' => true,
    'message' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$replica402 = (new App\Models\DatabaseBackupS3Replica)->forceFill([
    'id' => 402,
    'execution_id' => 301,
    's3_storage_id' => 100,
    's3_uploaded' => false,
    's3_storage_deleted' => false,
    'message' => 'Upload failed',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$replica403 = (new App\Models\DatabaseBackupS3Replica)->forceFill([
    'id' => 403,
    'execution_id' => 302,
    's3_storage_id' => 103,
    's3_uploaded' => true,
    's3_storage_deleted' => false,
    'message' => null,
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

$storageKeys = [
    'uuid', 'name', 'description', 'region', 'key', 'secret', 'bucket', 'endpoint',
    'team_id', 'is_usable', 'unusable_email_sent', 'use_path_style_endpoint', 'type',
    'private_key_id', 'sftp_host_key', 'skip_tls_verification',
];

$databaseScheduleKeys = [
    'description', 'uuid', 'enabled', 'save_s3', 'frequency',
    'database_backup_retention_amount_locally', 'database_type', 'database_id',
    's3_storage_id', 'team_id', 'databases_to_backup', 'dump_all',
    'database_backup_retention_days_locally', 'database_backup_retention_max_storage_locally',
    'database_backup_retention_amount_s3', 'database_backup_retention_days_s3',
    'database_backup_retention_max_storage_s3', 'timeout', 'disable_local_backup',
    'missing_backup_notification_days', 'last_execution_at',
];

$databaseExecutionKeys = [
    'uuid', 'status', 'message', 'size', 'filename', 'scheduled_database_backup_id',
    'database_name', 'finished_at', 'local_storage_deleted', 's3_storage_deleted',
    's3_uploaded', 'worker_host',
];

$volumeScheduleKeys = [
    'uuid', 'backupable_type', 'backupable_id', 'team_id', 's3_storage_id', 'frequency',
    'enabled', 'save_s3', 'disable_local_backup', 'stop_during_backup',
    'retention_amount_locally', 'retention_days_locally', 'retention_max_storage_locally',
    'retention_amount_s3', 'retention_days_s3', 'retention_max_storage_s3', 'timeout',
    'missing_backup_notification_days',
];

$volumeExecutionKeys = [
    'uuid', 'scheduled_volume_backup_id', 's3_storage_id', 'status', 'message', 'size',
    'filename', 'stop_container_ids', 'stop_recovery_pending', 's3_cleanup_pending',
    'finished_at', 'local_storage_deleted', 's3_storage_deleted', 's3_uploaded',
    'recovery_error', 'recovery_needs_attention', 'worker_host',
];

$rows = [
    'teams' => [
        ['id' => 9, 'raw' => $team->getAttributes()],
        ['id' => 10, 'raw' => $otherTeam->getAttributes()],
    ],
    'private_keys' => [
        ['id' => 4, 'raw' => $privateKey->getAttributes()],
        ['id' => 5, 'raw' => $otherPrivateKey->getAttributes()],
    ],
    's3_storages' => [
        ['id' => 100, 'raw' => $s3Storage->getAttributes(), 'plain' => $plain($storageKeys, $s3Storage)],
        ['id' => 101, 'raw' => $sftpStorage->getAttributes(), 'plain' => $plain($storageKeys, $sftpStorage)],
        ['id' => 102, 'raw' => $otherStorage->getAttributes()],
        ['id' => 103, 'raw' => $coldStorage->getAttributes(), 'plain' => $plain($storageKeys, $coldStorage)],
        ['id' => 104, 'raw' => $foreignKeyStorage->getAttributes()],
    ],
    'scheduled_database_backups' => [
        ['id' => 200, 'raw' => $postgresSchedule->getAttributes(), 'plain' => $plain($databaseScheduleKeys, $postgresSchedule)],
        ['id' => 201, 'raw' => $mongoSchedule->getAttributes(), 'plain' => $plain($databaseScheduleKeys, $mongoSchedule)],
        ['id' => 202, 'raw' => $otherSchedule->getAttributes()],
        ['id' => 203, 'raw' => $fallbackSchedule->getAttributes()],
    ],
    'scheduled_database_backup_executions' => [
        ['id' => 300, 'raw' => $successExecution->getAttributes(), 'plain' => $plain($databaseExecutionKeys, $successExecution)],
        ['id' => 301, 'raw' => $failedExecution->getAttributes(), 'plain' => $plain($databaseExecutionKeys, $failedExecution)],
        ['id' => 302, 'raw' => $mongoExecution->getAttributes(), 'plain' => $plain($databaseExecutionKeys, $mongoExecution)],
        ['id' => 304, 'raw' => $fallbackExecution->getAttributes()],
    ],
    'scheduled_database_backup_s3_storage' => [
        $pivot(1, 'scheduled_database_backup_id', 200, 100, $createdAt),
        $pivot(2, 'scheduled_database_backup_id', 200, 101, $createdAt),
        $pivot(3, 'scheduled_database_backup_id', 200, 103, $createdAt),
        $pivot(4, 'scheduled_database_backup_id', 201, 103, $createdAt),
        $pivot(5, 'scheduled_database_backup_id', 201, 100, $createdAt),
    ],
    'database_backup_s3_replicas' => [
        ['id' => 400, 'raw' => $replica400->getAttributes(), 'plain' => $plain(['execution_id', 's3_storage_id', 's3_uploaded', 's3_storage_deleted', 'message'], $replica400)],
        ['id' => 401, 'raw' => $replica401->getAttributes()],
        ['id' => 402, 'raw' => $replica402->getAttributes()],
        ['id' => 403, 'raw' => $replica403->getAttributes()],
    ],
    'scheduled_volume_backups' => [
        ['id' => 500, 'raw' => $volumeSchedule->getAttributes(), 'plain' => $plain($volumeScheduleKeys, $volumeSchedule)],
        ['id' => 501, 'raw' => $directorySchedule->getAttributes(), 'plain' => $plain($volumeScheduleKeys, $directorySchedule)],
    ],
    'scheduled_volume_backup_s3_storage' => [
        $pivot(1, 'scheduled_volume_backup_id', 500, 100, $createdAt),
        $pivot(2, 'scheduled_volume_backup_id', 500, 101, $createdAt),
    ],
    'scheduled_volume_backup_executions' => [
        ['id' => 600, 'raw' => $volumeExecution->getAttributes(), 'plain' => $plain($volumeExecutionKeys, $volumeExecution)],
        ['id' => 601, 'raw' => $secondVolumeExecution->getAttributes(), 'plain' => $plain($volumeExecutionKeys, $secondVolumeExecution)],
    ],
    'volume_backup_s3_replicas' => [
        ['id' => 700, 'raw' => (new App\Models\VolumeBackupS3Replica)->forceFill([
            'id' => 700,
            'execution_id' => 600,
            's3_storage_id' => 100,
            's3_uploaded' => true,
            's3_storage_deleted' => false,
            'message' => 'Uploaded',
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ])->getAttributes()],
        ['id' => 701, 'raw' => (new App\Models\VolumeBackupS3Replica)->forceFill([
            'id' => 701,
            'execution_id' => 600,
            's3_storage_id' => 101,
            's3_uploaded' => true,
            's3_storage_deleted' => true,
            'message' => null,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ])->getAttributes()],
        ['id' => 702, 'raw' => (new App\Models\VolumeBackupS3Replica)->forceFill([
            'id' => 702,
            'execution_id' => 601,
            's3_storage_id' => 100,
            's3_uploaded' => true,
            's3_storage_deleted' => false,
            'message' => null,
            'created_at' => $createdAt,
            'updated_at' => $createdAt,
        ])->getAttributes()],
    ],
];

echo json_encode(
    [
        'app_key' => $appKey,
        'rows' => $rows,
    ],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
