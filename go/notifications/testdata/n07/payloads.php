<?php

/**
 * Builds the rendered message of every server notification with the real PHP
 * code, so the Go port is compared with PHP and not with a copy of its output.
 *
 * Usage:
 *   php payloads.php /path/to/vendor/autoload.php > testdata/n07/messages.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';
$_ENV['CACHE_STORE'] = $_SERVER['CACHE_STORE'] = 'array';
$_ENV['SESSION_DRIVER'] = $_SERVER['SESSION_DRIVER'] = 'array';
$_ENV['QUEUE_CONNECTION'] = $_SERVER['QUEUE_CONNECTION'] = 'sync';
$_ENV['DB_CONNECTION'] = $_SERVER['DB_CONNECTION'] = 'sqlite';
$_ENV['DB_DATABASE'] = $_SERVER['DB_DATABASE'] = ':memory:';
require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Contracts\ThrottledNotification;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\StandalonePostgresql;
use App\Notifications\Server\DockerCleanupFailed;
use App\Notifications\Server\DockerCleanupSuccess;
use App\Notifications\Server\ForceDisabled;
use App\Notifications\Server\ForceEnabled;
use App\Notifications\Server\HetznerDeletionFailed;
use App\Notifications\Server\HighDiskUsage;
use App\Notifications\Server\HostKeyChanged;
use App\Notifications\Server\Reachable;
use App\Notifications\Server\ServerPatchCheck;
use App\Notifications\Server\TraefikVersionOutdated;
use App\Notifications\Server\Unreachable;
use App\Notifications\SslExpirationNotification;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;

$timestamp = 1765102272;
Carbon::setTestNow(Carbon::createFromTimestampUTC($timestamp));
config([
    'app.url' => 'https://coolify.example.com',
    'constants.coolify.version' => '4.0.0',
    'constants.coolify.self_hosted' => true,
]);

DB::statement('create table instance_settings (id integer primary key, fqdn text, public_ipv4 text, public_ipv6 text)');
DB::table('instance_settings')->insert([
    'id' => 0,
    'fqdn' => 'https://coolify.example.com',
    'public_ipv4' => null,
    'public_ipv6' => null,
]);

function n07Server(int $id, string $name, string $uuid, array $settings = []): Server
{
    $server = new Server;
    $server->id = $id;
    $server->name = $name;
    $server->uuid = $uuid;
    $server->setRelation('settings', (new ServerSetting)->forceFill($settings + [
        'is_auto_security_updates_enabled' => false,
        'auto_security_updates_time' => '00:00',
        'server_disk_usage_notification_interval_hours' => 24,
        'server_disk_usage_notification_threshold' => 80,
    ]));

    return $server;
}

function n07Event($notification): ?string
{
    $stub = new class
    {
        public ?string $event = null;

        public function getEnabledChannels(string $event): array
        {
            $this->event = $event;

            return [];
        }
    };
    $notification->via($stub);

    return $stub->event;
}

function n07Mail($notification): array
{
    $mail = $notification->toMail();

    return [
        'subject' => $mail->subject,
        'view' => $mail->view,
        'data' => $mail->viewData,
    ];
}

function n07NormalizeTelegram(array $telegram): array
{
    if (empty($telegram['buttons'])) {
        unset($telegram['buttons']);
    }

    return $telegram;
}

function n07Render($notification, ?array $mailData = null): array
{
    $rendered = [
        'event' => n07Event($notification),
        'throttle' => null,
        'mail' => n07Mail($notification),
        'discord' => $notification->toDiscord()->toPayload(),
        'slack' => (function ($message) {
            return [
                'title' => $message->title,
                'description' => $message->description,
                'color' => $message->color,
            ];
        })($notification->toSlack()),
        'telegram' => n07NormalizeTelegram($notification->toTelegram()),
        'pushover' => $notification->toPushover()->toPayload('pushover-token', 'pushover-user'),
        'webhook' => $notification->toWebhook(),
    ];

    if ($mailData !== null) {
        $rendered['mail']['data'] = $mailData;
    }

    if ($notification instanceof ThrottledNotification) {
        $subject = $notification->throttleSubject();
        $rendered['throttle'] = [
            'name' => get_class($notification),
            'subject_type' => $subject?->getMorphClass(),
            'subject_id' => $subject?->getKey(),
            'interval_minutes' => $notification->throttleIntervalMinutes(),
        ];
    }

    return $rendered;
}

$production = n07Server(7, 'production', 'srv-production-uuid', [
    'server_disk_usage_notification_interval_hours' => 24,
    'server_disk_usage_notification_threshold' => 80,
]);
$staging = n07Server(8, 'staging', 'srv-staging-uuid', [
    'server_disk_usage_notification_interval_hours' => 6,
]);
$patched = n07Server(9, 'patched', 'srv-patched-uuid', [
    'is_auto_security_updates_enabled' => true,
    'auto_security_updates_time' => '04:30',
]);

$updates = [
    ['package' => 'docker-ce', 'current_version' => '5:27.3.1', 'new_version' => '5:27.4.0', 'architecture' => 'amd64', 'repository' => 'docker', 'security' => false, 'risk' => 'docker'],
    ['package' => 'linux-image-generic', 'current_version' => '6.8.0-45', 'new_version' => '6.8.0-47', 'architecture' => 'amd64', 'repository' => 'ubuntu-security', 'security' => true, 'risk' => 'kernel'],
    ['package' => 'openssl', 'current_version' => '3.0.2-0ubuntu1.15', 'new_version' => '3.0.2-0ubuntu1.16', 'architecture' => 'amd64', 'repository' => 'ubuntu-security', 'security' => true, 'risk' => 'system'],
    ['package' => 'curl', 'current_version' => '7.81.0-1ubuntu1.15', 'new_version' => '7.81.0-1ubuntu1.16', 'architecture' => 'amd64', 'repository' => 'ubuntu-security', 'security' => true, 'risk' => 'system'],
    ['package' => 'vim', 'current_version' => '8.2.1', 'new_version' => '8.2.2', 'architecture' => 'amd64', 'repository' => 'ubuntu', 'security' => false, 'risk' => null],
    ['package' => 'git', 'current_version' => '1:2.34.1', 'new_version' => '1:2.34.2', 'architecture' => 'amd64', 'repository' => 'ubuntu', 'security' => false, 'risk' => null],
    ['package' => 'nginx', 'current_version' => '1.18.0', 'new_version' => '1.18.1', 'architecture' => 'amd64', 'repository' => 'ubuntu', 'security' => false, 'risk' => null],
];

$patch = [
    'total_updates' => 7,
    'security_updates' => 3,
    'updates' => $updates,
    'reboot_required' => true,
    'osId' => 'ubuntu',
    'package_manager' => 'apt',
];
$patchError = [
    'error' => 'apt-get update failed: Could not resolve archive.ubuntu.com',
    'osId' => 'ubuntu',
    'package_manager' => 'apt',
];
$patchMinimal = [
    'total_updates' => 2,
    'security_updates' => null,
    'updates' => [
        ['package' => 'snapd', 'current_version' => '2.63', 'new_version' => '2.64'],
        ['package' => 'rsync', 'current_version' => '3.2.7', 'new_version' => '3.2.8'],
    ],
    'reboot_required' => null,
    'osId' => 'alpine',
    'package_manager' => 'apk',
];

$edgeA = n07Server(11, 'edge-a', 'srv-edge-a-uuid');
$edgeA->outdatedInfo = [
    'type' => 'patch_update',
    'current' => '2.10.4',
    'latest' => '2.11.0',
    'newer_branch_target' => 'v3.6',
    'newer_branch_latest' => '3.6.2',
];
$edgeB = n07Server(12, 'edge-b', 'srv-edge-b-uuid');
$edgeB->outdatedInfo = [
    'type' => 'patch_update',
    'current' => '3.5.1',
    'latest' => '3.5.4',
];
$edgeC = n07Server(13, 'edge-c', 'srv-edge-c-uuid');
$edgeC->outdatedInfo = [
    'type' => 'minor_upgrade',
    'current' => '3.4.0',
    'latest' => '3.6.1',
    'upgrade_target' => '3.6',
];
$patchOnlyA = n07Server(14, 'proxy-a', 'srv-proxy-a-uuid');
$patchOnlyA->outdatedInfo = ['type' => 'patch_update', 'current' => '3.5.1', 'latest' => '3.5.4'];
$patchOnlyB = n07Server(15, 'proxy-b', 'srv-proxy-b-uuid');
$patchOnlyB->outdatedInfo = ['type' => 'patch_update', 'current' => '3.5.3', 'latest' => '3.5.4'];

function n07Database(string $name, string $uuid, string $projectUuid, string $environmentUuid): StandalonePostgresql
{
    $database = new StandalonePostgresql;
    $database->name = $name;
    $database->uuid = $uuid;

    $environment = new Environment;
    $environment->uuid = $environmentUuid;
    $project = new Project;
    $project->uuid = $projectUuid;
    $environment->setRelation('project', $project);
    $database->setRelation('environment', $environment);

    return $database;
}

$databaseOne = n07Database('coolify-db', 'uuid-db-1', 'uuid-project-1', 'uuid-env-1');
$databaseTwo = n07Database('analytics', 'uuid-db-2', 'uuid-project-2', 'uuid-env-2');
$ssl = new SslExpirationNotification(collect([$databaseOne, $databaseTwo]));
$sslUrlsProperty = new ReflectionProperty($ssl, 'urls');
$sslUrlsProperty->setAccessible(true);
$sslUrls = $sslUrlsProperty->getValue($ssl);
$sslMailData = [
    'resources' => [
        ['name' => 'coolify-db', 'uuid' => 'uuid-db-1', 'environment_uuid' => 'uuid-env-1', 'project_uuid' => 'uuid-project-1'],
        ['name' => 'analytics', 'uuid' => 'uuid-db-2', 'environment_uuid' => 'uuid-env-2', 'project_uuid' => 'uuid-project-2'],
    ],
    'urls' => $sslUrls,
];

$recovered = [];
foreach ([[75, 80], [75.5, 80], [80, 80], [70, 80], [84.99, 80], [85, 80]] as [$diskUsage, $threshold]) {
    $recovered[] = [
        'disk_usage' => $diskUsage,
        'threshold' => $threshold,
        'recovered' => HighDiskUsage::hasRecovered($diskUsage, $threshold),
    ];
}

$payload = [
    'timestamp' => $timestamp,
    'app_url' => 'https://coolify.example.com',
    'notifications' => [
        'docker_cleanup_failed' => n07Render(new DockerCleanupFailed($production, 'Cleaned up 1.2GB of unused images.')),
        'docker_cleanup_success' => n07Render(new DockerCleanupSuccess($production, 'Cleaned up 4.5GB of unused images, containers and volumes.')),
        'force_disabled' => n07Render(new ForceDisabled($staging)),
        'force_enabled' => n07Render(new ForceEnabled($staging)),
        'hetzner_deletion_failed' => n07Render(new HetznerDeletionFailed(12345678, 1, 'Hetzner API returned 503 Service Unavailable.')),
        'high_disk_usage' => n07Render(new HighDiskUsage($production, 92, 80)),
        'host_key_changed' => n07Render(new HostKeyChanged($production)),
        'reachable' => n07Render(new Reachable($staging)),
        'unreachable' => n07Render(new Unreachable($staging)),
        'server_patch' => n07Render(new ServerPatchCheck($patched, $patch)),
        'server_patch_error' => n07Render(new ServerPatchCheck($patched, $patchError)),
        'server_patch_minimal' => n07Render(new ServerPatchCheck($patched, $patchMinimal)),
        'traefik_version_outdated' => n07Render(new TraefikVersionOutdated(collect([$edgeA, $edgeB, $edgeC]))),
        'traefik_version_outdated_patch_only' => n07Render(new TraefikVersionOutdated(collect([$patchOnlyA, $patchOnlyB]))),
        'ssl_expiration' => n07Render($ssl, $sslMailData),
    ],
    'high_disk_usage_recovered' => $recovered,
];

echo json_encode($payload, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE), "\n";
