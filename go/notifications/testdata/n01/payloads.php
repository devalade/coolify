<?php

/**
 * Builds the notification payloads, sender identities, and per-team channel
 * decisions with the real PHP code, so the Go port is compared with PHP and not
 * with a copy of CPHP's output.
 *
 * Usage:
 *   php payloads.php /path/to/vendor/autoload.php > n01.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';
require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\DiscordNotificationSettings;
use App\Models\EmailNotificationSettings;
use App\Models\PushoverNotificationSettings;
use App\Models\SlackNotificationSettings;
use App\Models\Team;
use App\Models\TelegramNotificationSettings;
use App\Models\WebhookNotificationSettings;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use Illuminate\Support\Carbon;

$timestamp = 1765102272;
Carbon::setTestNow(Carbon::createFromTimestampUTC($timestamp));
config([
    'app.url' => 'https://coolify.example.com',
    'constants.coolify.version' => '4.0.0',
    'constants.coolify.self_hosted' => true,
]);

// Discord payloads

$basic = (new DiscordMessage(
    title: 'Deployment failed',
    description: 'The deployment of acme failed.',
    color: DiscordMessage::errorColor(),
))
    ->addField('Application', 'acme', true)
    ->addField('Server', 'production', false);

$critical = new DiscordMessage(
    title: ':cross_mark: Server unreachable',
    description: "Your server 'production' is unreachable.",
    color: DiscordMessage::errorColor(),
    isCritical: true,
);

$discordPayloads = [
    'basic' => $basic->toPayload(),
    'critical' => $critical->toPayload(),
];

config(['constants.coolify.self_hosted' => false]);
$cloudPayload = (new DiscordMessage(
    title: 'Backup succeeded',
    description: 'The database backup succeeded.',
    color: DiscordMessage::successColor(),
))->toPayload();
config(['constants.coolify.self_hosted' => true]);

// Slack colors

$slackPayloads = [
    'default' => (new SlackMessage('Title', 'Description'))->color,
    'colors' => [
        'info' => SlackMessage::infoColor(),
        'error' => SlackMessage::errorColor(),
        'success' => SlackMessage::successColor(),
        'warning' => SlackMessage::warningColor(),
    ],
];

// Pushover payloads

$pushoverMessage = new PushoverMessage(
    title: 'Deployment succeeded',
    message: 'The deployment of acme succeeded.',
    level: 'success',
    buttons: [
        ['text' => 'Open application', 'url' => 'http://localhost:8000/project/1'],
        ['text' => 'Dashboard', 'url' => 'https://coolify.example.com'],
        ['url' => 'https://coolify.example.com'],
    ],
);

$pushoverWarning = new PushoverMessage(
    title: 'High disk usage',
    message: 'The disk is 90% full.',
    level: 'warning',
);

$pushoverPayloads = [
    'success' => $pushoverMessage->toPayload('pushover-token', 'pushover-user'),
    'warning' => $pushoverWarning->toPayload('pushover-token', 'pushover-user'),
    'levels' => [
        'info' => (new PushoverMessage('a', 'b'))->getLevelIcon(),
        'error' => (new PushoverMessage('a', 'b', level: 'error'))->getLevelIcon(),
        'success' => (new PushoverMessage('a', 'b', level: 'success'))->getLevelIcon(),
        'warning' => (new PushoverMessage('a', 'b', level: 'warning'))->getLevelIcon(),
    ],
];

// Email provider detection and sender identity

$providerCases = [
    ['resend' => true, 'smtp' => true],
    ['resend' => false, 'smtp' => true],
    ['resend' => true, 'smtp' => false],
    ['resend' => false, 'smtp' => false],
];

$providers = [];
foreach ($providerCases as $case) {
    $providers[] = $case + ['provider' => enabled_email_provider((object) [
        'resend_enabled' => $case['resend'],
        'smtp_enabled' => $case['smtp'],
    ])];
}

$identityCases = [
    'resend_notification' => [
        'settings' => [
            'resend_enabled' => true,
            'resend_from_address' => 'alerts@example.com',
            'resend_from_name' => '',
            'smtp_from_address' => 'smtp@example.com',
            'smtp_from_name' => 'SMTP Mailer',
            'notification_from_address' => 'notify@example.com',
            'notification_from_name' => 'Coolify Alerts',
        ],
        'as_notification' => true,
    ],
    'resend_default' => [
        'settings' => [
            'resend_enabled' => true,
            'resend_from_address' => 'alerts@example.com',
            'resend_from_name' => 'Alert Mailer',
            'smtp_from_address' => 'smtp@example.com',
            'smtp_from_name' => 'SMTP Mailer',
            'notification_from_address' => 'notify@example.com',
            'notification_from_name' => 'Coolify Alerts',
        ],
        'as_notification' => false,
    ],
    'resend_falls_back_to_smtp_name' => [
        'settings' => [
            'resend_enabled' => true,
            'resend_from_address' => 'alerts@example.com',
            'resend_from_name' => '',
            'smtp_from_address' => 'smtp@example.com',
            'smtp_from_name' => 'SMTP Mailer',
        ],
        'as_notification' => false,
    ],
    'smtp_notification_falls_back_to_provider' => [
        'settings' => [
            'resend_enabled' => false,
            'smtp_from_address' => 'smtp@example.com',
            'smtp_from_name' => 'SMTP Mailer',
            'notification_from_address' => '',
            'notification_from_name' => 'Ignored Name',
        ],
        'as_notification' => true,
    ],
    'no_name_uses_coolify' => [
        'settings' => [
            'resend_enabled' => false,
            'smtp_from_address' => 'smtp@example.com',
            'smtp_from_name' => '   ',
        ],
        'as_notification' => false,
    ],
    'missing_address' => [
        'settings' => [
            'resend_enabled' => false,
            'smtp_from_address' => '',
            'smtp_from_name' => 'SMTP Mailer',
        ],
        'as_notification' => false,
    ],
];

$identities = [];
foreach ($identityCases as $name => $case) {
    try {
        $identity = mail_from_identity((object) $case['settings'], $case['as_notification']);
        $identities[$name] = $case + ['identity' => $identity];
    } catch (InvalidArgumentException $e) {
        $identities[$name] = $case + ['error' => $e->getMessage()];
    }
}

// Per-team channel decisions

$teamSettings = [
    'email_enabled' => true,
    'use_instance_email_settings' => true,
    'deployment_success_email_notifications' => true,
    'deployment_failure_email_notifications' => false,
    'server_patch_email_notifications' => false,
    'discord_enabled' => true,
    'deployment_success_discord_notifications' => true,
    'status_change_discord_notifications' => true,
    'server_patch_discord_notifications' => true,
    'slack_enabled' => true,
    'deployment_failure_slack_notifications' => true,
    'status_change_slack_notifications' => true,
    'telegram_enabled' => false,
    'deployment_success_telegram_notifications' => true,
    'pushover_enabled' => true,
    'image_vulnerabilities_pushover_notifications' => true,
    'webhook_enabled' => false,
    'deployment_success_webhook_notifications' => true,
];

$email = (new EmailNotificationSettings)->forceFill($teamSettings);
$discord = (new DiscordNotificationSettings)->forceFill($teamSettings);
$slack = (new SlackNotificationSettings)->forceFill($teamSettings);
$telegram = (new TelegramNotificationSettings)->forceFill($teamSettings);
$pushover = (new PushoverNotificationSettings)->forceFill($teamSettings);
$webhook = (new WebhookNotificationSettings)->forceFill($teamSettings);

$team = new Team;
$team->setRelation('emailNotificationSettings', $email);
$team->setRelation('discordNotificationSettings', $discord);
$team->setRelation('slackNotificationSettings', $slack);
$team->setRelation('telegramNotificationSettings', $telegram);
$team->setRelation('pushoverNotificationSettings', $pushover);
$team->setRelation('webhookNotificationSettings', $webhook);

$events = [
    'deployment_success',
    'deployment_failure',
    'status_change',
    'server_patch',
    'image_vulnerabilities',
    'general',
    'test',
    'ssl_certificate_renewal',
    'unknown_event',
];

$enabledChannels = [];
foreach ($events as $event) {
    $channels = array_map(
        static fn (string $class): string => match ($class) {
            App\Notifications\Channels\EmailChannel::class => 'email',
            App\Notifications\Channels\DiscordChannel::class => 'discord',
            App\Notifications\Channels\SlackChannel::class => 'slack',
            App\Notifications\Channels\TelegramChannel::class => 'telegram',
            App\Notifications\Channels\PushoverChannel::class => 'pushover',
            App\Notifications\Channels\WebhookChannel::class => 'webhook',
        },
        $team->getEnabledChannels($event)
    );
    $enabledChannels[$event] = $channels;
}

$channelChecks = [];
foreach (['email', 'discord', 'slack', 'telegram', 'pushover', 'webhook'] as $channel) {
    foreach (['deployment_success', 'status_change', 'server_patch', 'general', 'test', 'unknown_event'] as $event) {
        $channelChecks[$channel][$event] = $team->isNotificationTypeEnabled($channel, $event);
    }
}

echo json_encode([
    'timestamp' => $timestamp,
    'discord' => [
        'self_hosted' => $discordPayloads,
        'cloud' => $cloudPayload,
        'colors' => [
            'success' => DiscordMessage::successColor(),
            'warning' => DiscordMessage::warningColor(),
            'error' => DiscordMessage::errorColor(),
            'info' => DiscordMessage::infoColor(),
        ],
    ],
    'slack' => $slackPayloads,
    'pushover' => $pushoverPayloads,
    'providers' => $providers,
    'identities' => $identities,
    'settings' => $teamSettings,
    'enabled_channels' => $enabledChannels,
    'channel_checks' => $channelChecks,
], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
