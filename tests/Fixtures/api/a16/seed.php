<?php

/**
 * Seed of the backup storage, notification, and instance email settings area
 * (task A-16).
 *
 * One team owns an S3 storage, an SFTP storage that logs in with a private key,
 * and one storage that a delete case removes. A second team owns a storage that
 * the cases must not reach. Fixed ids, fixed secrets, and fixed endpoints keep
 * the recorded cases byte for byte stable between runs.
 *
 * @var Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\DiscordNotificationSettings;
use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Application;
use Illuminate\Support\Facades\DB;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], [
        'is_api_enabled' => true,
        'smtp_enabled' => true,
        'smtp_from_address' => 'noreply@example.com',
        'smtp_from_name' => 'Coolify Mailer',
        'notification_from_address' => 'notify@example.com',
        'notification_from_name' => 'Coolify Notify',
        'smtp_host' => 'mail.example.com',
        'smtp_port' => 587,
        'smtp_encryption' => 'starttls',
        'smtp_username' => 'mailer',
        'smtp_password' => 'instance-mail-secret',
        'smtp_timeout' => 10,
        'smtp_ehlo_domain' => 'coolify.example.com',
        'resend_enabled' => false,
        'resend_from_address' => 'noreply@example.com',
        'resend_from_name' => 'Coolify Mailer',
    ]);
});

Team::forceCreate([
    'id' => 0,
    'name' => 'Root Team',
    'personal_team' => false,
    'show_boarding' => false,
]);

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

$root = User::forceCreate([
    'id' => 0,
    'name' => 'Root Admin',
    'email' => 'root@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 0,
]);

$admin = User::forceCreate([
    'id' => 10,
    'name' => 'Jane Cooper',
    'email' => 'jane@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
$admin->teams()->syncWithoutDetaching([10 => ['role' => 'admin']]);

$member = User::forceCreate([
    'id' => 11,
    'name' => 'Alex Doe',
    'email' => 'alex.doe@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
$member->teams()->syncWithoutDetaching([10 => [
    'role' => 'member',
    'access' => json_encode([['scope' => 'team', 'levels' => ['read', 'write', 'delete']]]),
]]);

$other = User::forceCreate([
    'id' => 20,
    'name' => 'Sam Lee',
    'email' => 'sam@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);

DB::table('private_keys')->insert([
    'id' => 200,
    'uuid' => 'a16-key-alpha',
    'name' => 'Alpha Backup Key',
    'description' => null,
    'private_key' => encrypt('a16-test-private-key'),
    'is_git_related' => false,
    'team_id' => 10,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'fingerprint' => null,
]);

S3Storage::forceCreate([
    'id' => 100,
    'uuid' => 'a16-s3-alpha',
    'name' => 'Alpha Storage',
    'description' => 'Primary backups',
    'type' => 's3',
    'team_id' => 10,
    'endpoint' => 'https://1.1.1.1',
    'bucket' => 'a16-alpha-bucket',
    'region' => 'eu-west-1',
    'key' => 'alpha-key',
    'secret' => 'alpha-secret',
    'use_path_style_endpoint' => true,
    'skip_tls_verification' => false,
    'is_usable' => true,
]);

S3Storage::forceCreate([
    'id' => 101,
    'uuid' => 'a16-sftp-beta',
    'name' => 'Beta SFTP',
    'description' => null,
    'type' => 'sftp',
    'team_id' => 10,
    'endpoint' => 'sftp://1.1.1.1:22/backups',
    'bucket' => null,
    'region' => 'us-east-1',
    'key' => 'backupuser',
    'secret' => '',
    'private_key_id' => 200,
    'use_path_style_endpoint' => true,
    'skip_tls_verification' => false,
    'is_usable' => false,
]);

S3Storage::forceCreate([
    'id' => 102,
    'uuid' => 'a16-s3-other',
    'name' => 'Beta Storage',
    'description' => null,
    'type' => 's3',
    'team_id' => 20,
    'endpoint' => 'https://1.1.1.1',
    'bucket' => 'a16-beta-bucket',
    'region' => 'us-east-1',
    'key' => 'beta-key',
    'secret' => 'beta-secret',
    'use_path_style_endpoint' => true,
    'skip_tls_verification' => false,
    'is_usable' => false,
]);

S3Storage::forceCreate([
    'id' => 103,
    'uuid' => 'a16-s3-delete-me',
    'name' => 'Delete Me',
    'description' => null,
    'type' => 's3',
    'team_id' => 10,
    'endpoint' => 'https://1.1.1.1',
    'bucket' => 'a16-delete-bucket',
    'region' => 'us-east-1',
    'key' => 'delete-key',
    'secret' => 'delete-secret',
    'use_path_style_endpoint' => true,
    'skip_tls_verification' => false,
    'is_usable' => false,
]);

$discord = DiscordNotificationSettings::query()->where('team_id', 10)->firstOrFail();
$discord->forceFill([
    'discord_enabled' => true,
    'discord_webhook_url' => 'https://1.1.1.1/hooks/a16',
    'discord_ping_enabled' => true,
    'deployment_failure_discord_notifications' => true,
    'backup_failure_discord_notifications' => true,
    'scheduled_task_failure_discord_notifications' => true,
    'docker_cleanup_failure_discord_notifications' => true,
    'server_unreachable_discord_notifications' => true,
    'server_patch_discord_notifications' => true,
    'traefik_outdated_discord_notifications' => true,
    'restart_limit_reached_discord_notifications' => true,
    'image_vulnerabilities_discord_notifications' => false,
])->save();

foreach (['teams', 'users', 'team_user', 'personal_access_tokens', 'private_keys', 's3_storages'] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'storage' => 'a16-s3-alpha',
        'sftp_storage' => 'a16-sftp-beta',
        'other_storage' => 'a16-s3-other',
        'delete_storage' => 'a16-s3-delete-me',
        'private_key' => 'a16-key-alpha',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a16-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a16-write-secret-00000000000000000000000'),
        'member_write' => apiFixtureToken(3, 11, '10', ['write'], 'a16-member-write-secret-00000000000000000'),
        'root' => apiFixtureToken(4, 0, '0', ['read', 'write', 'read:sensitive'], 'a16-root-secret-00000000000000000000000'),
        'sensitive' => apiFixtureToken(5, 10, '10', ['read', 'read:sensitive'], 'a16-sensitive-secret-000000000000000000'),
        'delete' => apiFixtureToken(6, 10, '10', ['delete'], 'a16-delete-secret-000000000000000000000'),
        'member_delete' => apiFixtureToken(7, 11, '10', ['delete'], 'a16-member-delete-secret-00000000000000'),
        'root_sensitive_write' => apiFixtureToken(8, 0, '0', ['read', 'write', 'read:sensitive', 'write:sensitive'], 'a16-root-write-secret-0000000000000000000'),
    ],
];
