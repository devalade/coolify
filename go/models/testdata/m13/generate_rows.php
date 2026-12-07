<?php

/**
 * Builds the notification model rows the Go port must read, using the real PHP
 * models and their casts. The Go test inserts the raw attributes, reads them
 * through its models, compares the plain values, then asks verify_rows.php to
 * read the rows Go wrote back.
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

use App\Models\DiscordNotificationSettings;
use App\Models\EmailNotificationSettings;
use App\Models\NotificationThrottle;
use App\Models\PushoverNotificationSettings;
use App\Models\SlackNotificationSettings;
use App\Models\TelegramNotificationSettings;
use App\Models\WebhookNotificationSettings;

$savedServers = [
    [
        'id' => 'saved-server-1',
        'name' => 'Backup',
        'smtp_from_address' => 'backup@example.com',
        'smtp_from_name' => 'Backup Mailer',
        'smtp_host' => 'smtp.backup.example.com',
        'smtp_port' => 2525,
        'smtp_encryption' => 'ssl',
        'smtp_username' => 'backup-user',
        'smtp_password' => 'backup-secret',
        'smtp_timeout' => 10,
        'smtp_ehlo_domain' => null,
    ],
    [
        'id' => 'saved-server-2',
        'name' => 'Bulk',
        'smtp_from_address' => null,
        'smtp_from_name' => null,
        'smtp_host' => 'smtp.bulk.example.com',
        'smtp_port' => 465,
        'smtp_encryption' => 'ssl',
        'smtp_username' => null,
        'smtp_password' => null,
        'smtp_timeout' => null,
        'smtp_ehlo_domain' => null,
    ],
];

$email = new EmailNotificationSettings;
$email->forceFill([
    'id' => 1,
    'team_id' => 9,
    'smtp_enabled' => true,
    'smtp_from_address' => 'smtp-from@example.com',
    'smtp_from_name' => 'Coolify Mailer',
    'smtp_recipients' => 'ops@example.com, alerts@example.com',
    'smtp_host' => 'smtp.example.com',
    'smtp_port' => 587,
    'smtp_encryption' => 'tls',
    'smtp_username' => 'smtp-user',
    'smtp_password' => 'smtp-secret',
    'smtp_timeout' => 30,
    'smtp_ehlo_domain' => 'mail.example.com',
    'resend_enabled' => false,
    'resend_api_key' => 're_live_secret',
    'resend_from_address' => 'resend-from@example.com',
    'resend_from_name' => 'Coolify Resend',
    'use_instance_email_settings' => true,
    'deployment_success_email_notifications' => true,
    'deployment_failure_email_notifications' => false,
    'deployment_commit_details_email_notifications' => true,
    'status_change_email_notifications' => true,
    'restart_limit_reached_email_notifications' => false,
    'image_vulnerabilities_email_notifications' => false,
    'failure_count' => 2,
    'smtp_server_name' => 'Active',
    'smtp_servers' => $savedServers,
]);

$discord = new DiscordNotificationSettings;
$discord->forceFill([
    'id' => 2,
    'team_id' => 9,
    'discord_enabled' => true,
    'discord_webhook_url' => 'https://discord.example.com/api/webhooks/1/token',
    'discord_ping_enabled' => false,
    'deployment_success_discord_notifications' => true,
    'status_change_discord_notifications' => true,
    'failure_count' => 1,
]);

$slack = new SlackNotificationSettings;
$slack->forceFill([
    'id' => 3,
    'team_id' => 9,
    'slack_enabled' => true,
    'slack_webhook_url' => 'https://hooks.slack.example.com/services/1/2/3',
    'deployment_failure_slack_notifications' => false,
    'scheduled_task_failure_slack_notifications' => true,
    'failure_count' => 0,
]);

$telegram = new TelegramNotificationSettings;
$telegram->forceFill([
    'id' => 4,
    'team_id' => 9,
    'telegram_enabled' => true,
    'telegram_token' => '123456:telegram-secret',
    'telegram_chat_id' => '-1001234567890',
    'telegram_notifications_deployment_success_thread_id' => '1001',
    'telegram_notifications_backup_failure_thread_id' => '1002',
    'telegram_notifications_image_vulnerabilities_thread_id' => '1003',
    'server_patch_telegram_notifications' => false,
    'deployment_success_telegram_notifications' => true,
    'failure_count' => 5,
]);

$pushover = new PushoverNotificationSettings;
$pushover->forceFill([
    'id' => 5,
    'team_id' => 9,
    'pushover_enabled' => true,
    'pushover_user_key' => 'pushover-user-key',
    'pushover_api_token' => 'pushover-api-token',
    'server_patch_pushover_notifications' => true,
    'failure_count' => 0,
]);

$webhook = new WebhookNotificationSettings;
$webhook->forceFill([
    'id' => 6,
    'team_id' => 9,
    'webhook_enabled' => true,
    'webhook_url' => 'https://webhook.example.com/coolify',
    'server_patch_webhook_notifications' => true,
    'deployment_success_webhook_notifications' => true,
    'failure_count' => 0,
]);

$throttle = new NotificationThrottle;
$throttle->forceFill([
    'id' => 7,
    'notifiable_type' => 'App\\Models\\Team',
    'notifiable_id' => 9,
    'notification' => 'App\\Notifications\\Server\\Unreachable',
    'sent_at' => '2026-12-01 10:00:00',
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $value = $model->{$key};
        if ($value instanceof ArrayObject) {
            $value = $value->getArrayCopy();
        }
        $values[$key] = $value;
    }

    return $values;
};

$rows = [
    'email_notification_settings' => [
        'id' => 1,
        'raw' => $email->getAttributes(),
        'plain' => $plain([
            'team_id', 'smtp_enabled', 'smtp_from_address', 'smtp_from_name',
            'smtp_recipients', 'smtp_host', 'smtp_port', 'smtp_encryption',
            'smtp_username', 'smtp_password', 'smtp_timeout', 'smtp_ehlo_domain',
            'resend_enabled', 'resend_api_key', 'resend_from_address',
            'resend_from_name', 'use_instance_email_settings',
            'deployment_success_email_notifications',
            'deployment_failure_email_notifications',
            'deployment_commit_details_email_notifications',
            'status_change_email_notifications',
            'restart_limit_reached_email_notifications',
            'image_vulnerabilities_email_notifications', 'failure_count',
            'smtp_server_name', 'smtp_servers',
        ], $email),
    ],
    'discord_notification_settings' => [
        'id' => 2,
        'raw' => $discord->getAttributes(),
        'plain' => $plain([
            'team_id', 'discord_enabled', 'discord_webhook_url',
            'discord_ping_enabled', 'deployment_success_discord_notifications',
            'status_change_discord_notifications', 'failure_count',
        ], $discord),
    ],
    'slack_notification_settings' => [
        'id' => 3,
        'raw' => $slack->getAttributes(),
        'plain' => $plain([
            'team_id', 'slack_enabled', 'slack_webhook_url',
            'deployment_failure_slack_notifications',
            'scheduled_task_failure_slack_notifications', 'failure_count',
        ], $slack),
    ],
    'telegram_notification_settings' => [
        'id' => 4,
        'raw' => $telegram->getAttributes(),
        'plain' => $plain([
            'team_id', 'telegram_enabled', 'telegram_token', 'telegram_chat_id',
            'telegram_notifications_deployment_success_thread_id',
            'telegram_notifications_backup_failure_thread_id',
            'telegram_notifications_image_vulnerabilities_thread_id',
            'server_patch_telegram_notifications',
            'deployment_success_telegram_notifications', 'failure_count',
        ], $telegram),
    ],
    'pushover_notification_settings' => [
        'id' => 5,
        'raw' => $pushover->getAttributes(),
        'plain' => $plain([
            'team_id', 'pushover_enabled', 'pushover_user_key',
            'pushover_api_token', 'server_patch_pushover_notifications',
            'failure_count',
        ], $pushover),
    ],
    'webhook_notification_settings' => [
        'id' => 6,
        'raw' => $webhook->getAttributes(),
        'plain' => $plain([
            'team_id', 'webhook_enabled', 'webhook_url',
            'server_patch_webhook_notifications',
            'deployment_success_webhook_notifications', 'failure_count',
        ], $webhook),
    ],
    'notification_throttles' => [
        'id' => 7,
        'raw' => $throttle->getAttributes(),
        'plain' => $plain([
            'notifiable_type', 'notifiable_id', 'notification',
        ], $throttle),
    ],
];

echo json_encode(
    ['app_key' => $appKey, 'rows' => $rows],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
