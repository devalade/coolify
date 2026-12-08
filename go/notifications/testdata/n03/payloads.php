<?php

/**
 * Builds the Discord and Slack webhook requests with the real PHP channel and
 * job classes, so the Go port is compared with PHP and not with a copy of its
 * output.
 *
 * Each case dispatches SendMessageToDiscordJob or SendMessageToSlackJob through
 * the channel that dispatches it in production, with Http::fake() recording the
 * request that would have gone to the provider.
 *
 * Usage:
 *   php payloads.php /path/to/vendor/autoload.php > n03.json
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
use App\Models\SlackNotificationSettings;
use App\Models\Team;
use App\Notifications\Channels\DiscordChannel;
use App\Notifications\Channels\SlackChannel;
use App\Notifications\Dto\DiscordMessage;
use App\Notifications\Dto\SlackMessage;
use App\Rules\SafeWebhookUrl;
use Illuminate\Http\Client\Request as ClientRequest;
use Illuminate\Notifications\Notification;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;

$timestamp = 1765102272;
Carbon::setTestNow(Carbon::createFromTimestampUTC($timestamp));
config([
    'app.name' => 'Coolify',
    'app.url' => 'https://coolify.example.com',
    'constants.coolify.version' => '4.0.0',
    'constants.coolify.self_hosted' => true,
    'queue.default' => 'sync',
]);

// The channel validates the webhook host and pins its address. Answer every
// lookup with a public address so the script never asks DNS.
SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => ['93.184.216.34']);

Http::fake();

// The channel dispatches a queue job that serializes the settings model, which
// reads the row back by id. The testing connection is an in-memory SQLite
// database, so give the two settings tables a row.
DB::statement('create table discord_notification_settings (id integer primary key autoincrement, team_id integer, discord_enabled integer, discord_webhook_url text, discord_ping_enabled integer, failure_count integer)');
DB::statement('create table slack_notification_settings (id integer primary key autoincrement, team_id integer, slack_enabled integer, slack_webhook_url text, failure_count integer)');

/**
 * A notification that builds one Discord message.
 */
final class FixtureDiscordNotification extends Notification
{
    public bool $isTestNotification = false;

    public function __construct(private DiscordMessage $message) {}

    public function via(mixed $notifiable): array
    {
        return [DiscordChannel::class];
    }

    public function toDiscord(): DiscordMessage
    {
        return $this->message;
    }
}

/**
 * A notification that builds one Slack message.
 */
final class FixtureSlackNotification extends Notification
{
    public bool $isTestNotification = false;

    public function __construct(private SlackMessage $message) {}

    public function via(mixed $notifiable): array
    {
        return [SlackChannel::class];
    }

    public function toSlack(): SlackMessage
    {
        return $this->message;
    }
}

/**
 * Builds a team whose Discord and Slack settings point at the given webhooks.
 */
function fixtureTeam(?string $discordWebhook, bool $ping, ?string $slackWebhook): Team
{
    $team = new Team;

    $discord = DiscordNotificationSettings::create([
        'team_id' => 1,
        'discord_enabled' => $discordWebhook !== null,
        'discord_webhook_url' => $discordWebhook,
        'discord_ping_enabled' => $ping,
        'failure_count' => 0,
    ]);
    $slack = SlackNotificationSettings::create([
        'team_id' => 1,
        'slack_enabled' => $slackWebhook !== null,
        'slack_webhook_url' => $slackWebhook,
        'failure_count' => 0,
    ]);

    $team->setRelation('discordNotificationSettings', $discord);
    $team->setRelation('slackNotificationSettings', $slack);

    return $team;
}

/**
 * Returns the request the channel posted, or null when it posted nothing.
 */
function fixtureLastRequest(): ?ClientRequest
{
    $recorded = Http::recorded();

    return $recorded === [] ? null : $recorded[count($recorded) - 1][0];
}

function fixtureRequest(?ClientRequest $request): ?array
{
    if ($request === null) {
        return null;
    }

    return [
        'method' => $request->method(),
        'url' => $request->url(),
        'headers' => [
            'content_type' => $request->header('Content-Type')[0] ?? null,
            'user_agent' => $request->header('User-Agent')[0] ?? null,
        ],
        'body' => json_decode($request->body(), true),
    ];
}

// Discord: the channel drops the critical ping when the team turned pings off,
// and the job posts the DTO payload.

$discordWebhook = 'https://discord.example.com/api/webhooks/1/token';

$discordCases = [];

fixtureDispatchDiscord(
    team: fixtureTeam($discordWebhook, true, null),
    message: (new DiscordMessage(
        title: 'Deployment failed',
        description: 'The deployment of acme failed.',
        color: DiscordMessage::errorColor(),
    ))->addField('Application', 'acme', true),
);
$discordCases['basic'] = fixtureRequest(fixtureLastRequest());

fixtureDispatchDiscord(
    team: fixtureTeam($discordWebhook, true, null),
    message: new DiscordMessage(
        title: ':cross_mark: Server unreachable',
        description: "Your server 'production' is unreachable.",
        color: DiscordMessage::errorColor(),
        isCritical: true,
    ),
);
$discordCases['critical'] = fixtureRequest(fixtureLastRequest());

fixtureDispatchDiscord(
    team: fixtureTeam($discordWebhook, false, null),
    message: new DiscordMessage(
        title: ':cross_mark: Server unreachable',
        description: "Your server 'production' is unreachable.",
        color: DiscordMessage::errorColor(),
        isCritical: true,
    ),
);
$discordCases['ping_disabled'] = fixtureRequest(fixtureLastRequest());

config(['constants.coolify.self_hosted' => false]);
fixtureDispatchDiscord(
    team: fixtureTeam($discordWebhook, true, null),
    message: new DiscordMessage(
        title: 'Backup succeeded',
        description: 'The database backup succeeded.',
        color: DiscordMessage::successColor(),
    ),
);
$discordCases['cloud'] = fixtureRequest(fixtureLastRequest());
config(['constants.coolify.self_hosted' => true]);

// A team without a webhook posts nothing.
$before = count(Http::recorded());
fixtureDispatchDiscord(
    team: fixtureTeam(null, true, null),
    message: new DiscordMessage('a', 'b', DiscordMessage::infoColor()),
);
$discordCases['no_webhook'] = count(Http::recorded()) === $before ? null : fixtureRequest(fixtureLastRequest());

// An unsafe webhook URL is refused before the request goes out.
$before = count(Http::recorded());
fixtureDispatchDiscord(
    team: fixtureTeam('http://127.0.0.1/hook', true, null),
    message: new DiscordMessage('a', 'b', DiscordMessage::infoColor()),
);
$discordCases['unsafe_url'] = count(Http::recorded()) === $before ? null : fixtureRequest(fixtureLastRequest());

// Slack: the job posts the Slack blocks for a hooks.slack.com webhook and the
// Mattermost body for every other host.

$slackMessage = new SlackMessage(
    title: 'Deployment failed',
    description: 'The deployment of acme failed.',
    color: SlackMessage::errorColor(),
);

$slackCases = [];

fixtureDispatchSlack(
    team: fixtureTeam(null, false, 'https://hooks.slack.com/services/T000/B000/XXXX'),
    message: $slackMessage,
);
$slackCases['slack_webhook'] = fixtureRequest(fixtureLastRequest());

fixtureDispatchSlack(
    team: fixtureTeam(null, false, 'https://mattermost.example.com/hooks/abc'),
    message: $slackMessage,
);
$slackCases['mattermost'] = fixtureRequest(fixtureLastRequest());

$before = count(Http::recorded());
fixtureDispatchSlack(
    team: fixtureTeam(null, false, null),
    message: $slackMessage,
);
$slackCases['no_webhook'] = count(Http::recorded()) === $before ? null : fixtureRequest(fixtureLastRequest());

echo json_encode([
    'timestamp' => $timestamp,
    'discord' => $discordCases,
    'slack' => $slackCases,
], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE), "\n";

function fixtureDispatchDiscord(Team $team, DiscordMessage $message): void
{
    (new DiscordChannel)->send($team, new FixtureDiscordNotification($message));
}

function fixtureDispatchSlack(Team $team, SlackMessage $message): void
{
    (new SlackChannel)->send($team, new FixtureSlackNotification($message));
}
