<?php

/**
 * Builds the N-08 notification inputs and their per-channel messages with the
 * real PHP code, so the Go port is compared with PHP and not with a copy of its
 * output.
 *
 * The image scan notifications read base_url() in their constructor, and
 * base_url() reads the instance settings row, so this script creates a throwaway
 * database named after the task and inserts that row there. Nothing else of the
 * shared database is touched.
 *
 * Usage:
 *   php payloads.php /path/to/vendor/autoload.php postgres://postgres:pg@127.0.0.1:55432/postgres [database]
 */

declare(strict_types=1);

ini_set('display_errors', 'stderr');

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$serverURL = $argv[2] ?? getenv('DATABASE_URL');
if (! is_string($serverURL) || $serverURL === '') {
    fwrite(STDERR, "Pass the Postgres server URL as the second argument or set DATABASE_URL.\n");
    exit(1);
}

define('N08_DATABASE', $argv[3] ?? (getenv('N08_DATABASE') ?: 'coolify_n08'));

$parts = parse_url($serverURL);
if ($parts === false || ! isset($parts['host'])) {
    fwrite(STDERR, "The Postgres server URL is not valid.\n");
    exit(1);
}
$host = $parts['host'];
$port = $parts['port'] ?? 5432;
$user = rawurldecode($parts['user'] ?? 'postgres');
$password = rawurldecode($parts['pass'] ?? '');
$adminDatabase = ltrim($parts['path'] ?? '/postgres', '/') ?: 'postgres';

n08CreateDatabase($host, $port, $user, $password, $adminDatabase, dirname(__DIR__, 4).'/tests/Fixtures/schema/pgsql-schema.sql');

// The application reads DATABASE_URL before the single DB_* settings, and the
// test passes it for its own database. Point the app at the task's database
// instead.
unset($_ENV['DATABASE_URL'], $_SERVER['DATABASE_URL']);
putenv('DATABASE_URL');

$environment = [
    'APP_ENV' => 'testing',
    'APP_URL' => 'https://coolify.example.com',
    'DB_CONNECTION' => 'pgsql',
    'DB_HOST' => $host,
    'DB_PORT' => (string) $port,
    'DB_DATABASE' => N08_DATABASE,
    'DB_USERNAME' => $user,
    'DB_PASSWORD' => $password,
    'CACHE_STORE' => 'array',
    'QUEUE_CONNECTION' => 'sync',
    'SESSION_DRIVER' => 'array',
];
foreach ($environment as $key => $value) {
    $_ENV[$key] = $_SERVER[$key] = $value;
    putenv("{$key}={$value}");
}

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Enums\SecurityActionType;
use App\Models\Application;
use App\Models\DiscordNotificationSettings;
use App\Models\EmailNotificationSettings;
use App\Models\Environment;
use App\Models\PersonalAccessToken;
use App\Models\Project;
use App\Models\PushoverNotificationSettings;
use App\Models\SlackNotificationSettings;
use App\Models\Team;
use App\Models\TelegramNotificationSettings;
use App\Models\WebhookNotificationSettings;
use App\Notifications\ApiTokenExpiringNotification;
use App\Notifications\ApiTokenFailingNotification;
use App\Notifications\Channels\DiscordChannel;
use App\Notifications\Channels\EmailChannel;
use App\Notifications\Channels\PushoverChannel;
use App\Notifications\Channels\SlackChannel;
use App\Notifications\Channels\TelegramChannel;
use App\Notifications\Channels\WebhookChannel;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\PushoverMessage;
use App\Notifications\Dto\SlackMessage;
use App\Notifications\ImageScan\ExploitedProblemFound;
use App\Notifications\ImageScan\VulnerabilityDigest;
use App\Notifications\Internal\GeneralNotification;
use App\Notifications\Test;
use App\Services\ImageScan\Finding;
use App\Services\ImageScan\SecurityAction;
use Illuminate\Notifications\Messages\MailMessage;
use Illuminate\Support\Carbon;

config(['app.url' => 'https://coolify.example.com']);

$team = n08Team();

$cases = [];

$generalSuccess = new GeneralNotification('The helper image was updated.');
$cases[] = n08Case('general_success', ['message' => 'The helper image was updated.', 'success' => true], $generalSuccess, $team);

$generalFailure = new GeneralNotification('Your license key is invalid.', false);
$cases[] = n08Case('general_failure', ['message' => 'Your license key is invalid.', 'success' => false], $generalFailure, $team);

$test = new Test(ping: true);
$cases[] = n08Case('test_all', ['channel' => '', 'ping' => true, 'dev' => false], $test, $team);

$testDiscord = new Test(channel: 'discord', ping: false);
$cases[] = n08Case('test_forced_discord', ['channel' => 'discord', 'ping' => false, 'dev' => false], $testDiscord, $team);

$testEmail = new Test(channel: 'email');
$cases[] = n08Case('test_forced_email', ['channel' => 'email', 'ping' => false, 'dev' => false], $testEmail, $team);

$testTelegramDev = new Test(channel: 'telegram');
config(['app.env' => 'local']);
$cases[] = n08Case('test_dev_telegram', ['channel' => 'telegram', 'ping' => false, 'dev' => true], $testTelegramDev, $team);
config(['app.env' => 'testing']);

$token = new PersonalAccessToken;
$token->name = 'Deploy bot';
$token->expires_at = Carbon::parse('2027-01-02 03:04:05');

$expiring = new ApiTokenExpiringNotification($token);
$cases[] = n08Case('api_token_expiring', [
    'token_name' => 'Deploy bot',
    'expires_at' => '2027-01-02 03:04:05',
], $expiring, $team);

$failing = new ApiTokenFailingNotification($token, 7, 'GET /api/v1/projects (401)');
$cases[] = n08Case('api_token_failing', [
    'token_name' => 'Deploy bot',
    'failed_requests' => 7,
    'last_request' => 'GET /api/v1/projects (401)',
], $failing, $team);

// Image scan: exploited problems

$exploited = n08Application('api', 'app-uuid-1', true);
$problems = [
    [
        'finding' => n08Finding('CVE-2025-1094', 'critical', 9.8, 'libpq', kev: true),
        'action' => new SecurityAction(SecurityActionType::UpdateImage, 'Update to 1.28.', '1.28', 'FROM app:1.28', ['CVE-2025-1094'], true, 'api:1.27'),
    ],
    [
        'finding' => n08Finding('GHSA-xxxx-yyyy-zzzz', 'high', 8.1, 'openssl', epss: 0.42),
        'action' => new SecurityAction(SecurityActionType::PullLatest, 'Pull the latest image.', 'latest', null, [], true, 'api:1.27'),
    ],
];
$exploitedNotification = new ExploitedProblemFound($exploited, $problems);
$cases[] = n08Case('exploited_problem_action', [
    'resource_name' => $exploitedNotification->resourceName,
    'resource_uuid' => $exploitedNotification->resourceUuid,
    'url' => $exploitedNotification->url,
    'count' => $exploitedNotification->count,
    'exploited' => $exploitedNotification->exploited,
    'action' => $exploitedNotification->action,
    'check_incomplete' => $exploitedNotification->checkIncomplete,
    'why' => $exploitedNotification->why,
], $exploitedNotification, $team);

$noFix = n08Application('worker', 'app-uuid-2', false);
$noFixProblems = [
    ['finding' => n08Finding('CVE-2024-1111', 'medium', 5.1, 'zlib', epss: 0.4), 'action' => null, 'incomplete' => false],
    ['finding' => n08Finding('CVE-2024-2222', 'high', 7.4, 'zlib', epss: 0.2), 'action' => null, 'incomplete' => false],
    ['finding' => n08Finding('CVE-2024-3333', 'high', 8.0, 'zlib', epss: 0.15), 'action' => null, 'incomplete' => false],
];
$noFixNotification = new ExploitedProblemFound($noFix, $noFixProblems);
$cases[] = n08Case('exploited_problem_no_fix', [
    'resource_name' => $noFixNotification->resourceName,
    'resource_uuid' => $noFixNotification->resourceUuid,
    'url' => $noFixNotification->url,
    'count' => $noFixNotification->count,
    'exploited' => $noFixNotification->exploited,
    'action' => $noFixNotification->action,
    'check_incomplete' => $noFixNotification->checkIncomplete,
    'why' => $noFixNotification->why,
], $noFixNotification, $team);

$incomplete = n08Application('database', 'app-uuid-3', true);
$incompleteProblems = [
    ['finding' => n08Finding('CVE-2024-4444', 'high', 7.9, 'glibc', epss: 0.3), 'action' => null, 'incomplete' => true],
];
$incompleteNotification = new ExploitedProblemFound($incomplete, $incompleteProblems);
$cases[] = n08Case('exploited_problem_incomplete', [
    'resource_name' => $incompleteNotification->resourceName,
    'resource_uuid' => $incompleteNotification->resourceUuid,
    'url' => $incompleteNotification->url,
    'count' => $incompleteNotification->count,
    'exploited' => $incompleteNotification->exploited,
    'action' => $incompleteNotification->action,
    'check_incomplete' => $incompleteNotification->checkIncomplete,
    'why' => $incompleteNotification->why,
], $incompleteNotification, $team);

// A name and a sentence longer than any channel limit, so the text has to shrink.
$longName = 'the very long application name that goes on and on '.str_repeat('and on ', 20);
$longApplication = n08Application($longName, 'app-uuid-4', true);
$longAction = 'Update to 2.0.'.str_repeat(' It is a bigger jump than usual.', 30);
$longNotification = new ExploitedProblemFound($longApplication, [
    [
        'finding' => n08Finding('CVE-2025-9999', 'critical', 10.0, 'busybox', kev: true),
        'action' => new SecurityAction(SecurityActionType::Rebuild, $longAction, null, null, [], true, null),
    ],
]);
$cases[] = n08Case('exploited_problem_long_text', [
    'resource_name' => $longNotification->resourceName,
    'resource_uuid' => $longNotification->resourceUuid,
    'url' => $longNotification->url,
    'count' => $longNotification->count,
    'exploited' => $longNotification->exploited,
    'action' => $longNotification->action,
    'check_incomplete' => $longNotification->checkIncomplete,
    'why' => $longNotification->why,
], $longNotification, $team);

// Image scan: daily digest

$digest = [
    'resources' => [
        [
            'name' => 'api',
            'uuid' => 'app-uuid-1',
            'url' => 'https://coolify.example.com/project/proj-uuid/environment/env-uuid/application/app-uuid-1/vulnerabilities',
            'status' => 'update_available',
            'badge' => 'Security update',
            'action' => 'Update to 1.28.',
            'why' => n08WhyList(12),
        ],
        [
            'name' => 'worker',
            'uuid' => 'app-uuid-2',
            'url' => null,
            'status' => 'check_needed',
            'badge' => 'Check needed',
            'action' => 'Check again: the last check was 3 days ago.',
            'why' => n08WhyList(2),
        ],
    ],
    'ignores' => [
        ['resource' => 'api', 'id' => 'CVE-2025-1094', 'package' => 'libpq', 'expires_at' => '2026-12-10'],
        ['resource' => null, 'id' => null, 'package' => 'openssl', 'expires_at' => '2026-12-09'],
        ['resource' => 'worker', 'id' => 'CVE-2024-1234', 'package' => null, 'expires_at' => '2026-12-11'],
    ],
    'servers' => [
        ['name' => 'production', 'url' => 'https://coolify.example.com/server/1'],
    ],
];

$digestNotification = new VulnerabilityDigest($digest);
$cases[] = n08Case('vulnerability_digest', $digest, $digestNotification, $team);

$many = ['resources' => [], 'ignores' => [], 'servers' => []];
for ($index = 1; $index <= 40; $index++) {
    $many['resources'][] = [
        'name' => sprintf('resource %02d %s', $index, str_repeat('with a long name ', 10)),
        'uuid' => sprintf('app-%02d', $index),
        'url' => null,
        'status' => 'update_available',
        'badge' => 'Security update',
        'action' => 'Update to 3.1.',
        'why' => [],
    ];
}
$manyNotification = new VulnerabilityDigest($many);
$cases[] = n08Case('vulnerability_digest_many', $many, $manyNotification, $team);

echo json_encode([
    'app_url' => base_url(),
    'custom_email' => [
        'queue' => 'high',
        'tries' => 5,
        'backoff' => [10, 20, 30, 40, 50],
        'max_exceptions' => 5,
    ],
    'cases' => $cases,
], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);

/**
 * @return array{name: string, input: array<string, mixed>, channels: list<string>, mail: ?array<string, mixed>, discord: ?array<string, mixed>, telegram: ?array<string, mixed>, slack: ?array<string, mixed>, pushover: ?array<string, mixed>, webhook: ?array<string, mixed>}
 */
function n08Case(string $name, array $input, object $notification, Team $team): array
{
    $channels = array_map(
        static fn (string $class): string => match ($class) {
            EmailChannel::class => 'email',
            DiscordChannel::class => 'discord',
            SlackChannel::class => 'slack',
            TelegramChannel::class => 'telegram',
            PushoverChannel::class => 'pushover',
            WebhookChannel::class => 'webhook',
        },
        $notification->via($team)
    );

    $case = [
        'name' => $name,
        'input' => $input,
        'channels' => $channels,
        'mail' => null,
        'discord' => null,
        'telegram' => null,
        'slack' => null,
        'pushover' => null,
        'webhook' => null,
    ];

    foreach ($channels as $channel) {
        if ($channel === 'email') {
            $case['mail'] = n08Mail($notification->toMail());

            continue;
        }

        $case[$channel] = match ($channel) {
            'discord' => n08Discord($notification->toDiscord()),
            'telegram' => $notification->toTelegram(),
            'slack' => n08Slack($notification->toSlack()),
            'pushover' => n08Pushover($notification->toPushover()),
            'webhook' => $notification->toWebhook(),
        };
    }

    return $case;
}

/**
 * @return array{subject: ?string, view: string|array, data: array<string, mixed>}
 */
function n08Mail(MailMessage $mail): array
{
    return [
        'subject' => $mail->subject,
        'view' => $mail->view,
        'data' => $mail->viewData,
    ];
}

/**
 * @return array{title: string, description: string, color: int, isCritical: bool, fields: list<array{name: string, value: string, inline: bool}>}
 */
function n08Discord(DiscordMessage $message): array
{
    $fields = (new ReflectionObject($message))->getProperty('fields');
    $fields->setAccessible(true);

    return [
        'title' => $message->title,
        'description' => $message->description,
        'color' => $message->color,
        'isCritical' => $message->isCritical,
        'fields' => $fields->getValue($message),
    ];
}

/**
 * @return array{title: string, description: string, color: string}
 */
function n08Slack(SlackMessage $message): array
{
    return [
        'title' => $message->title,
        'description' => $message->description,
        'color' => $message->color,
    ];
}

/**
 * @return array{title: string, message: string, buttons: list<array{text?: string, url: string}>, level: string}
 */
function n08Pushover(PushoverMessage $message): array
{
    return [
        'title' => $message->title,
        'message' => $message->message,
        'buttons' => $message->buttons,
        'level' => $message->level,
    ];
}

function n08Team(): Team
{
    $values = [
        'smtp_enabled' => true,
        'use_instance_email_settings' => true,
        'discord_enabled' => true,
        'slack_enabled' => true,
        'telegram_enabled' => true,
        'pushover_enabled' => true,
        'webhook_enabled' => true,
        'image_vulnerabilities_email_notifications' => true,
        'image_vulnerabilities_discord_notifications' => true,
        'image_vulnerabilities_slack_notifications' => true,
        'image_vulnerabilities_telegram_notifications' => true,
        'image_vulnerabilities_pushover_notifications' => true,
        'image_vulnerabilities_webhook_notifications' => true,
    ];

    $team = new Team;
    $team->setRelation('emailNotificationSettings', (new EmailNotificationSettings)->forceFill($values));
    $team->setRelation('discordNotificationSettings', (new DiscordNotificationSettings)->forceFill($values));
    $team->setRelation('slackNotificationSettings', (new SlackNotificationSettings)->forceFill($values));
    $team->setRelation('telegramNotificationSettings', (new TelegramNotificationSettings)->forceFill($values));
    $team->setRelation('pushoverNotificationSettings', (new PushoverNotificationSettings)->forceFill($values));
    $team->setRelation('webhookNotificationSettings', (new WebhookNotificationSettings)->forceFill($values));

    return $team;
}

function n08Application(string $name, string $uuid, bool $hasUrl): Application
{
    $application = new Application;
    $application->name = $name;
    $application->uuid = $uuid;

    if (! $hasUrl) {
        $application->setRelation('environment', null);

        return $application;
    }

    $project = new Project;
    $project->uuid = 'proj-uuid';
    $environment = new Environment;
    $environment->uuid = 'env-uuid';
    $environment->setRelation('project', $project);
    $application->setRelation('environment', $environment);

    return $application;
}

function n08Finding(string $id, string $severity, float $score, string $package, bool $kev = false, float $epss = 0.0): Finding
{
    return new Finding(
        id: $id,
        aliases: [],
        severity: $severity,
        package: $package,
        version: '1.0',
        type: 'deb',
        artifactId: 'artifact',
        fixedIn: '1.28',
        fixState: 'fixed',
        kev: $kev,
        epss: $epss,
        risk: $score,
        summary: 'A summary.',
        cvssScore: $score,
        title: "A problem in {$package}",
        displayId: $id,
    );
}

/**
 * @return list<array{title: string, display_id: string, link: ?string, score: ?float, severity: string, signal: ?string}>
 */
function n08WhyList(int $count): array
{
    $entries = [];
    for ($index = 1; $index <= $count; $index++) {
        $entries[] = [
            'title' => "A problem in package {$index}",
            'display_id' => sprintf('CVE-2024-%04d', $index),
            'link' => 'https://nvd.nist.gov/vuln/detail/'.sprintf('CVE-2024-%04d', $index),
            'score' => 5.0 + $index / 10,
            'severity' => 'high',
            'signal' => $index % 2 === 0 ? 'likely' : 'exploited',
        ];
    }

    return $entries;
}

function n08CreateDatabase(string $host, int $port, string $user, string $password, string $adminDatabase, string $schemaFile): void
{
    $dsn = sprintf('pgsql:host=%s;port=%d;dbname=%s', $host, $port, $adminDatabase);
    $admin = new PDO($dsn, $user, $password, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
    $admin->exec('drop database if exists '.N08_DATABASE.' with (force)');
    $admin->exec('create database '.N08_DATABASE);

    $database = new PDO(
        sprintf('pgsql:host=%s;port=%d;dbname=%s', $host, $port, N08_DATABASE),
        $user,
        $password,
        [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]
    );

    $dump = file_get_contents($schemaFile);
    $marker = 'CREATE TABLE public.instance_settings (';
    $start = strpos($dump, $marker);
    if ($start === false) {
        throw new RuntimeException('The PHP schema has no CREATE TABLE for instance_settings');
    }
    $rest = substr($dump, $start);
    $end = strpos($rest, "\n);");
    if ($end === false) {
        throw new RuntimeException('The CREATE TABLE for instance_settings has no end');
    }
    $database->exec(substr($rest, 0, $end + 3));
    $database->exec('alter table instance_settings add primary key (id)');
    $database->exec("insert into instance_settings (id, fqdn) values (0, 'https://coolify.example.com')");
}
