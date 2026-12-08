<?php

/**
 * Builds the per-channel messages of the database, scheduled task, volume
 * backup, and scheduled-job-recovered notifications with the real PHP code, so
 * the Go port is compared with PHP and not with a copy of its output.
 *
 * Every notification is built from an unsaved model graph, the same way the
 * jobs build it, and each channel is rendered with the notification's own
 * method. Discord keeps the embed without the "Time" field, because the payload
 * wrapper (time and footer) is already gated by N-01.
 *
 * Usage:
 *   php payloads.php /path/to/vendor/autoload.php > n06.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';
$_ENV['DB_CONNECTION'] = $_SERVER['DB_CONNECTION'] = 'sqlite';
$_ENV['DB_DATABASE'] = $_SERVER['DB_DATABASE'] = ':memory:';
require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Enums\BackupTrigger;
use App\Models\Application;
use App\Models\DiscordNotificationSettings;
use App\Models\EmailNotificationSettings;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\PushoverNotificationSettings;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\SlackNotificationSettings;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\TelegramNotificationSettings;
use App\Models\WebhookNotificationSettings;
use App\Notifications\Database\BackupFailed as DatabaseBackupFailed;
use App\Notifications\Database\BackupMissing as DatabaseBackupMissing;
use App\Notifications\Database\BackupSuccess as DatabaseBackupSuccess;
use App\Notifications\Database\BackupSuccessWithS3Warning;
use App\Notifications\ScheduledJobRecovered;
use App\Notifications\ScheduledTask\TaskFailed;
use App\Notifications\ScheduledTask\TaskSuccess;
use App\Notifications\VolumeBackup\BackupFailed as VolumeBackupFailed;
use App\Notifications\VolumeBackup\BackupMissing as VolumeBackupMissing;
use App\Notifications\VolumeBackup\BackupSuccess as VolumeBackupSuccess;
use App\Notifications\VolumeBackup\RecoveryFailed as VolumeBackupRecoveryFailed;
use App\Notifications\Channels\DiscordChannel;
use App\Notifications\Channels\EmailChannel;
use App\Notifications\Channels\PushoverChannel;
use App\Notifications\Channels\SlackChannel;
use App\Notifications\Channels\TelegramChannel;
use App\Notifications\Channels\WebhookChannel;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

Illuminate\Support\Facades\Schema::create('instance_settings', function ($table): void {
    $table->id();
    $table->string('fqdn')->nullable();
    $table->string('public_ipv4')->nullable();
    $table->string('public_ipv6')->nullable();
    $table->timestamps();
});
DB::table('instance_settings')->insert(['id' => 0, 'fqdn' => 'https://coolify.example.com']);

config([
    'app.url' => 'https://coolify.example.com',
    'app.port' => '8000',
    'constants.coolify.version' => '4.0.0',
    'constants.coolify.self_hosted' => true,
]);
Illuminate\Support\Facades\URL::forceRootUrl('https://coolify.example.com');
Illuminate\Support\Facades\URL::forceScheme('https');

// A team with every channel on. snapshot() builds one with only the event of
// the notification under test on, so via() proves the event the PHP
// notification listens to.

/**
 * @param  list<string>  $events
 */
function teamFor(array $events): Team
{
    $settings = [];
    foreach (['email', 'discord', 'slack', 'telegram', 'pushover', 'webhook'] as $channel) {
        $settings["{$channel}_enabled"] = true;
    }
    $settings['use_instance_email_settings'] = true;
    foreach ($events as $event) {
        foreach (['email', 'discord', 'slack', 'telegram', 'pushover', 'webhook'] as $channel) {
            $settings["{$event}_{$channel}_notifications"] = true;
        }
    }

    $team = new Team;
    $team->setRelation('emailNotificationSettings', (new EmailNotificationSettings)->forceFill($settings));
    $team->setRelation('discordNotificationSettings', (new DiscordNotificationSettings)->forceFill($settings));
    $team->setRelation('slackNotificationSettings', (new SlackNotificationSettings)->forceFill($settings));
    $team->setRelation('telegramNotificationSettings', (new TelegramNotificationSettings)->forceFill($settings));
    $team->setRelation('pushoverNotificationSettings', (new PushoverNotificationSettings)->forceFill($settings));
    $team->setRelation('webhookNotificationSettings', (new WebhookNotificationSettings)->forceFill($settings));

    return $team;
}

// The resource graph every notification points at.

$project = (new Project)->forceFill(['uuid' => 'proj-uuid', 'name' => 'Acme']);
$environment = (new Environment)->forceFill(['uuid' => 'env-uuid', 'name' => 'production']);
$environment->setRelation('project', $project);

$application = (new Application)->forceFill(['uuid' => 'app-uuid', 'name' => 'Acme']);
$application->setRelation('environment', $environment);

$database = (new StandalonePostgresql)->forceFill([
    'id' => 42,
    'uuid' => 'db-uuid',
    'name' => 'postgres-db',
]);
$database->setRelation('environment', $environment);

$s3 = (new S3Storage)->forceFill(['uuid' => 's3-uuid']);

$channelNames = [
    EmailChannel::class => 'email',
    DiscordChannel::class => 'discord',
    SlackChannel::class => 'slack',
    TelegramChannel::class => 'telegram',
    PushoverChannel::class => 'pushover',
    WebhookChannel::class => 'webhook',
];

/**
 * The mail view data of a notification, with an Eloquent model shown by the
 * attributes its email template reads.
 *
 * @param  array<string, mixed>  $data
 * @return array<string, mixed>
 */
function mailData(array $data): array
{
    $normalise = static function (mixed $value) use (&$normalise): mixed {
        if ($value instanceof Model) {
            return [
                'name' => $value->name,
                'uuid' => $value->uuid,
            ];
        }
        if (is_array($value)) {
            return array_map($normalise, $value);
        }

        return $value;
    };

    return $normalise($data);
}

/** @return array<string, mixed> */
function snapshot(object $notification, string $event, array $channelNames): array
{
    $team = teamFor([$event]);

    $channels = array_map(
        static fn (string $class): string => $channelNames[$class],
        $notification->via($team),
    );
    if ($channels === []) {
        throw new RuntimeException(sprintf('%s listens to another event than %s', $notification::class, $event));
    }

    $throttle = null;
    if ($notification instanceof App\Contracts\ThrottledNotification) {
        $subject = $notification->throttleSubject();
        if ($subject instanceof Model) {
            $throttle = [
                'subject' => $subject->getMorphClass(),
                'id' => $subject->getKey(),
                'minutes' => $notification->throttleIntervalMinutes(),
                'name' => $notification::class,
            ];
        }
    }

    $mail = $notification->toMail();
    $discord = $notification->toDiscord()->toPayload();
    $embed = $discord['embeds'][0];
    array_pop($embed['fields']);
    unset($embed['footer']);
    $slack = $notification->toSlack();
    $pushover = $notification->toPushover();

    return [
        'event' => $event,
        'channels' => $channels,
        'throttle' => $throttle,
        'mail' => [
            'subject' => $mail->subject,
            'view' => $mail->view,
            'data' => mailData($mail->viewData),
        ],
        'discord' => [
            'title' => $embed['title'],
            'description' => $embed['description'],
            'color' => $embed['color'],
            'fields' => $embed['fields'],
            'critical' => isset($discord['content']),
        ],
        'slack' => [
            'title' => $slack->title,
            'description' => $slack->description,
            'color' => $slack->color,
        ],
        'telegram' => $notification->toTelegram(),
        'pushover' => [
            'title' => $pushover->title,
            'message' => $pushover->message,
            'level' => $pushover->level,
            'buttons' => $pushover->buttons,
        ],
        'webhook' => $notification->toWebhook(),
    ];
}

$databaseBackup = (new ScheduledDatabaseBackup)->forceFill([
    'id' => 7,
    'uuid' => 'sdb-uuid',
    'frequency' => '0 2 * * *',
    'missing_backup_notification_days' => 3,
    'description' => 'nightly',
]);
$databaseBackup->setRelation('database', $database);
$databaseBackup->setRelation('s3', $s3);

$task = (new ScheduledTask)->forceFill([
    'id' => 9,
    'uuid' => 'task-uuid',
    'name' => 'Daily cleanup',
    'consecutive_failures' => 3,
    'failing_since' => Carbon::parse('2026-12-05 08:00:00'),
    'disabled_reason' => null,
]);
$task->setRelation('application', $application);

$disabledTask = (new ScheduledTask)->forceFill([
    'id' => 9,
    'uuid' => 'task-uuid',
    'name' => 'Daily cleanup',
    'consecutive_failures' => 10,
    'failing_since' => Carbon::parse('2026-12-05 08:00:00'),
    'disabled_reason' => 'Disabled automatically after 10 failed runs in a row since 2026-12-05 08:00:00 UTC.',
]);
$disabledTask->setRelation('application', $application);

$orphanTask = (new ScheduledTask)->forceFill([
    'id' => 10,
    'uuid' => 'orphan-task-uuid',
    'name' => 'Orphan task',
    'consecutive_failures' => 1,
    'failing_since' => null,
    'disabled_reason' => null,
]);

$volume = (new LocalPersistentVolume)->forceFill(['name' => 'data', 'uuid' => 'vol-uuid']);
$volume->setRelation('resource', $application);

$directory = (new LocalFileVolume)->forceFill(['fs_path' => '/srv/files', 'uuid' => 'dir-uuid']);
$directory->setRelation('resource', $application);

$volumeBackup = (new ScheduledVolumeBackup)->forceFill([
    'id' => 11,
    'uuid' => 'svb-uuid',
    'frequency' => '0 3 * * *',
    'missing_backup_notification_days' => 2,
]);
$volumeBackup->setRelation('backupable', $volume);

$directoryBackup = (new ScheduledVolumeBackup)->forceFill([
    'id' => 12,
    'uuid' => 'dirb-uuid',
    'frequency' => '0 4 * * *',
    'missing_backup_notification_days' => 1,
]);
$directoryBackup->setRelation('backupable', $directory);

$execution = (new ScheduledVolumeBackupExecution)->forceFill([
    'uuid' => 'exec-uuid',
    'recovery_error' => App\Jobs\VolumeBackupRecoveryJob::CATEGORY_S3_AUTH,
    'stop_recovery_pending' => true,
]);
$execution->setRelation('scheduledVolumeBackup', $volumeBackup);

$databaseURL = 'https://coolify.example.com/project/proj-uuid/environment/env-uuid/database/db-uuid';

$cases = [
    'database_backup_failed' => snapshot(
        new DatabaseBackupFailed($databaseBackup, $database, 'pg_dump: connection refused', 'postgresql'),
        'backup_failure',
        $channelNames,
    ),
    'database_backup_failed_manual' => snapshot(
        new DatabaseBackupFailed($databaseBackup, $database, 'pg_dump: connection refused', 'postgresql', BackupTrigger::Manual),
        'backup_failure',
        $channelNames,
    ),
    'database_backup_failed_without_link' => snapshot(
        new DatabaseBackupFailed(
            $databaseBackup,
            (new StandalonePostgresql)->forceFill(['id' => 43, 'uuid' => 'db-uuid', 'name' => 'postgres-db']),
            'pg_dump: connection refused',
            'postgresql',
        ),
        'backup_failure',
        $channelNames,
    ),
    'database_backup_missing_without_database' => snapshot(
        (static function () use ($databaseBackup, $database): DatabaseBackupMissing {
            $withoutDatabase = clone $databaseBackup;
            $withoutDatabase->setRelation('database', null);

            return new DatabaseBackupMissing($withoutDatabase, Carbon::parse('2026-12-01 02:00:00'));
        })(),
        'backup_failure',
        $channelNames,
    ),
    'database_backup_missing' => snapshot(
        new DatabaseBackupMissing($databaseBackup, Carbon::parse('2026-12-01 02:00:00')),
        'backup_failure',
        $channelNames,
    ),
    'database_backup_success' => snapshot(
        new DatabaseBackupSuccess($databaseBackup, $database, 'postgresql', BackupTrigger::BeforeUpdate),
        'backup_success',
        $channelNames,
    ),
    'database_backup_s3_warning' => snapshot(
        new BackupSuccessWithS3Warning($databaseBackup, $database, 'postgresql', 'Access Denied'),
        'backup_failure',
        $channelNames,
    ),
    'database_backup_s3_warning_no_storage' => snapshot(
        (static function () use ($databaseBackup, $database): BackupSuccessWithS3Warning {
            $withoutStorage = clone $databaseBackup;
            $withoutStorage->setRelation('s3', null);

            return new BackupSuccessWithS3Warning($withoutStorage, $database, 'postgresql', 'Access Denied');
        })(),
        'backup_failure',
        $channelNames,
    ),
    'scheduled_task_failed' => snapshot(
        new TaskFailed($task, 'exit code 1'),
        'scheduled_task_failure',
        $channelNames,
    ),
    'scheduled_task_failed_disabled' => snapshot(
        new TaskFailed($disabledTask, 'exit code 1', true),
        'scheduled_task_failure',
        $channelNames,
    ),
    'scheduled_task_failed_without_resource' => snapshot(
        new TaskFailed($orphanTask, 'exit code 1'),
        'scheduled_task_failure',
        $channelNames,
    ),
    'scheduled_task_success' => snapshot(
        new TaskSuccess($task, 'cleaned 12 files'),
        'scheduled_task_success',
        $channelNames,
    ),
    'volume_backup_failed' => snapshot(
        new VolumeBackupFailed($volumeBackup, 'tar: write error'),
        'backup_failure',
        $channelNames,
    ),
    'volume_backup_failed_directory' => snapshot(
        new VolumeBackupFailed($directoryBackup, 'tar: write error'),
        'backup_failure',
        $channelNames,
    ),
    'volume_backup_failed_unknown_resource' => snapshot(
        (static function () use ($volume): VolumeBackupFailed {
            $withoutResource = clone $volume;
            $withoutResource->setRelation('resource', null);
            $backup = (new ScheduledVolumeBackup)->forceFill([
                'id' => 13,
                'uuid' => 'orphan-svb-uuid',
                'frequency' => '0 5 * * *',
                'missing_backup_notification_days' => 2,
            ]);
            $backup->setRelation('backupable', $withoutResource);

            return new VolumeBackupFailed($backup, 'tar: write error');
        })(),
        'backup_failure',
        $channelNames,
    ),
    'volume_backup_missing' => snapshot(
        new VolumeBackupMissing($volumeBackup, null),
        'backup_failure',
        $channelNames,
    ),
    'volume_backup_success' => snapshot(
        new VolumeBackupSuccess($volumeBackup),
        'backup_success',
        $channelNames,
    ),
    'volume_backup_success_warning' => snapshot(
        new VolumeBackupSuccess($volumeBackup, 'skipped 2 unreadable files'),
        'backup_failure',
        $channelNames,
    ),
    'volume_backup_success_upload_failed' => snapshot(
        new VolumeBackupSuccess($volumeBackup, 'connection reset', true),
        'backup_failure',
        $channelNames,
    ),
    'volume_backup_recovery_failed' => snapshot(
        new VolumeBackupRecoveryFailed($execution),
        'backup_failure',
        $channelNames,
    ),
    'scheduled_job_recovered' => snapshot(
        new ScheduledJobRecovered(
            failureEvent: 'backup_failure',
            title: 'Database backup for postgres-db succeeded again',
            webhookEvent: 'backup_recovered',
            url: $databaseURL,
            webhookData: ['database_name' => 'postgres-db', 'frequency' => '0 2 * * *'],
        ),
        'backup_failure',
        $channelNames,
    ),
];

$recoveryReasons = [];
foreach ([
    App\Jobs\VolumeBackupRecoveryJob::CATEGORY_S3_AUTH,
    App\Jobs\VolumeBackupRecoveryJob::CATEGORY_S3_BUCKET,
    App\Jobs\VolumeBackupRecoveryJob::CATEGORY_SERVER_UNREACHABLE,
    App\Jobs\VolumeBackupRecoveryJob::CATEGORY_REMOTE_COMMAND,
    App\Jobs\VolumeBackupRecoveryJob::CATEGORY_UNKNOWN,
    'not_a_category',
] as $category) {
    $failedExecution = (new ScheduledVolumeBackupExecution)->forceFill([
        'uuid' => 'exec-uuid',
        'recovery_error' => $category,
        'stop_recovery_pending' => false,
    ]);
    $failedExecution->setRelation('scheduledVolumeBackup', $volumeBackup);
    $recoveryReasons[$category] = (new VolumeBackupRecoveryFailed($failedExecution))->reason;
}

echo json_encode([
    'trigger_labels' => [
        'scheduled' => BackupTrigger::Scheduled->label(),
        'manual' => BackupTrigger::Manual->label(),
        'before_update' => BackupTrigger::BeforeUpdate->label(),
    ],
    'recovery_reasons' => $recoveryReasons,
    'cases' => $cases,
], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
