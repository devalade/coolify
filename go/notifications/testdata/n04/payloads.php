<?php

/**
 * Builds the Telegram, Pushover, and Webhook notification output with the real
 * PHP code, so the Go port is compared with PHP and not with a copy of its
 * output.
 *
 * Usage:
 *   php payloads.php /path/to/vendor/autoload.php > n04.json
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

use App\Jobs\SendMessageToPushoverJob;
use App\Jobs\SendMessageToTelegramJob;
use App\Jobs\SendWebhookJob;
use App\Notifications\Channels\PushoverChannel;
use App\Notifications\Channels\TelegramChannel;
use App\Notifications\Channels\WebhookChannel;
use App\Notifications\Dto\PushoverMessage;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;

config(['app.url' => 'https://coolify.example.com']);

const TOKEN = '123456:telegram-secret';
const CHAT_ID = '-1001234567890';
const PUSHOVER_TOKEN = 'pushover-api-token';
const PUSHOVER_USER = 'pushover-user-key';
const WEBHOOK_URL = 'https://93.184.216.34/coolify';

// Every request is answered from this list, in order, so each case controls
// what the next request receives.

$pendingResponses = [];

Http::fake(function (Request $request) use (&$pendingResponses) {
    $next = array_shift($pendingResponses) ?? [[], 200];

    return Http::response($next[0], $next[1]);
});

/**
 * Run one request through Http::fake() and return the requests that were sent.
 *
 * @param  array<int, array{0: mixed, 1: int}>  $responses  body and status of each answer, in order
 * @return array<int, array<string, mixed>>
 */
function requests(callable $send, array $responses = [[[], 200]]): array
{
    $before = queueResponses($responses);

    try {
        $send();
    } catch (Throwable) {
        // The outcome is captured separately; the requests are still recorded.
    }

    return Http::recorded()
        ->slice($before)
        ->map(fn (array $pair): array => [
            'url' => $pair[0]->url(),
            'body' => $pair[0]->data(),
        ])
        ->values()
        ->all();
}

/** Answer the next requests with the given bodies and statuses, in order. */
function queueResponses(array $responses): int
{
    global $pendingResponses;

    $pendingResponses = $responses;

    return count(Http::recorded());
}

/** Run a job and report whether it threw, as the queue would retry on a throw. */
function outcome(callable $send, array $responses = [[[], 200]]): string
{
    queueResponses($responses);

    try {
        $send();

        return 'ok';
    } catch (Throwable $e) {
        return 'threw '.$e::class;
    }
}

// Telegram

$telegramButtons = [
    ['text' => 'Open application', 'url' => 'http://localhost:8000/project/1'],
    ['text' => 'Dashboard', 'url' => 'https://coolify.example.com'],
];

$telegramJob = fn (string $text, array $buttons, ?string $threadId = null): SendMessageToTelegramJob => new SendMessageToTelegramJob($text, $buttons, TOKEN, CHAT_ID, $threadId, null);

$telegramPayloads = [
    'buttons' => requests(fn () => $telegramJob('Coolify: acme has stopped.', $telegramButtons)->sendMessage()),
    'thread' => requests(fn () => $telegramJob('Coolify: deployment succeeded.', [], '42')->sendMessage()),
    'no_buttons' => requests(fn () => $telegramJob('Coolify: backup succeeded.', [])->sendMessage()),
    'untrimmed' => requests(fn () => (new SendMessageToTelegramJob('Coolify: test', [], ' 123456:telegram-secret ', ' -1001234567890 ', null, null))->sendMessage()),
];

// Telegram rejects a button URL, then accepts the same text with the links inline.

$fallback = requests(
    fn () => $telegramJob('Coolify: acme has stopped.', $telegramButtons, '42')->sendMessage(),
    [
        [['ok' => false, 'description' => 'Bad Request: BUTTON_URL_INVALID'], 400],
        [['ok' => true], 200],
    ],
);

$telegramOutcomes = [];
foreach ([
    'success' => [[['ok' => true], 200]],
    'invalid_token' => [[['ok' => false, 'description' => 'Unauthorized'], 401]],
    'blocked' => [[['ok' => false, 'description' => 'Forbidden: bot was blocked by the user'], 403]],
    'malformed_token' => [[['ok' => false, 'description' => 'Not Found'], 404]],
    'chat_not_found' => [[['ok' => false, 'description' => 'Bad Request: chat not found'], 400]],
    'bad_payload' => [[['ok' => false, 'description' => 'Bad Request: message text is empty'], 400]],
    'rate_limited' => [[['ok' => false, 'description' => 'Too Many Requests'], 429]],
    'server_error' => [[['ok' => false], 500]],
] as $name => $responsesForCase) {
    $telegramOutcomes[$name] = outcome(fn () => $telegramJob('Coolify: test', [], '42')->handle(), $responsesForCase);
}

// Pushover

$pushoverMessage = new PushoverMessage(
    title: 'Deployment succeeded',
    message: 'The deployment of acme succeeded.',
    level: 'success',
    buttons: [
        ['text' => 'Open application', 'url' => 'http://localhost:8000/project/1'],
    ],
);

$pushoverPayloads = [
    'buttons' => requests(fn () => (new SendMessageToPushoverJob($pushoverMessage, PUSHOVER_TOKEN, PUSHOVER_USER, null))->handle()),
];

$pushoverOutcomes = [];
foreach ([
    'success' => [[['status' => 1], 200]],
    'invalid_token' => [[['token' => 'invalid'], 400]],
    'invalid_user' => [[['user' => 'invalid'], 400]],
    'bad_payload' => [[['message' => 'cannot be blank'], 400]],
    'rate_limited' => [[['status' => 0], 429]],
    'server_error' => [[['status' => 0], 500]],
] as $name => $responsesForCase) {
    $pushoverOutcomes[$name] = outcome(fn () => (new SendMessageToPushoverJob($pushoverMessage, PUSHOVER_TOKEN, PUSHOVER_USER, null))->handle(), $responsesForCase);
}

// Webhook

$webhookPayload = [
    'success' => false,
    'message' => 'Resource stopped',
    'event' => 'status_changed',
    'status' => 'exited',
    'resource_name' => 'acme',
];

$webhookPayloads = [
    'status_changed' => requests(fn () => (new SendWebhookJob($webhookPayload, WEBHOOK_URL, null))->handle()),
];

$webhookOutcomes = [];
foreach ([
    'success' => [[['ok' => true], 200]],
    'rejected' => [[['ok' => false], 401]],
    'forbidden' => [[['ok' => false], 403]],
    'missing' => [[['ok' => false], 404]],
    'gone' => [[['ok' => false], 410]],
    'bad_payload' => [[['ok' => false], 400]],
    'rate_limited' => [[['ok' => false], 429]],
    'server_error' => [[['ok' => false], 500]],
] as $name => $responsesForCase) {
    $webhookOutcomes[$name] = outcome(fn () => (new SendWebhookJob($webhookPayload, WEBHOOK_URL, null))->handle(), $responsesForCase);
}

// A webhook URL that points inside the network is refused before any request.

$blockedWebhookRequests = [];
foreach (['http://127.0.0.1/hook', 'http://169.254.169.254/latest/meta-data', 'http://10.0.0.5/hook', 'ftp://example.com/hook', 'http://localhost/hook', 'https://93.184.216.34/allowed'] as $url) {
    $blockedWebhookRequests[$url] = count(requests(fn () => (new SendWebhookJob($webhookPayload, $url, null))->handle()));
}

// Channel gating: which settings and message make a channel dispatch a job.

/** A notifiable that holds one channel's settings, as the PHP channels read it. */
final class FakeNotifiable implements App\Notifications\Channels\SendsPushover
{
    public mixed $telegramNotificationSettings = null;

    public mixed $pushoverNotificationSettings = null;

    public mixed $webhookNotificationSettings = null;

    public function routeNotificationForPushover(): mixed
    {
        return null;
    }
}

/** A notifiable that holds one channel's settings, as the PHP channels read it. */
function notifiable(object $settings): FakeNotifiable
{
    $notifiable = new FakeNotifiable;
    $notifiable->telegramNotificationSettings = $settings instanceof App\Models\TelegramNotificationSettings ? $settings : null;
    $notifiable->pushoverNotificationSettings = $settings instanceof App\Models\PushoverNotificationSettings ? $settings : null;
    $notifiable->webhookNotificationSettings = $settings instanceof App\Models\WebhookNotificationSettings ? $settings : null;

    return $notifiable;
}

final class FakeNotification extends Illuminate\Notifications\Notification
{
    public mixed $telegram = null;

    public mixed $pushover = null;

    public mixed $webhook = null;

    public function toTelegram($notifiable): mixed
    {
        return $this->telegram;
    }

    public function toPushover(): mixed
    {
        return $this->pushover;
    }

    public function toWebhook(): mixed
    {
        return $this->webhook;
    }
}

$channelGating = [];

$telegramSettingsCases = [
    'missing_token' => ['telegram_token' => null, 'telegram_chat_id' => 'chat'],
    'missing_chat' => ['telegram_token' => 'token', 'telegram_chat_id' => null],
    'sent' => ['telegram_token' => 'token', 'telegram_chat_id' => 'chat'],
];
foreach ($telegramSettingsCases as $name => $settingsValues) {
    Queue::fake();
    $settings = (new App\Models\TelegramNotificationSettings)->forceFill($settingsValues);
    $notification = new FakeNotification;
    $notification->telegram = ['message' => 'hi'];
    (new TelegramChannel)->send(notifiable($settings), $notification);
    $channelGating['telegram'][$name] = Queue::pushed(SendMessageToTelegramJob::class)->count();
}

$telegramMessageCases = [
    'missing_message' => [],
    'empty_message' => ['message' => ''],
    'sent' => ['message' => 'hi'],
];
foreach ($telegramMessageCases as $name => $data) {
    Queue::fake();
    $settings = (new App\Models\TelegramNotificationSettings)->forceFill(['telegram_token' => 'token', 'telegram_chat_id' => 'chat']);
    $notification = new FakeNotification;
    $notification->telegram = $data;
    (new TelegramChannel)->send(notifiable($settings), $notification);
    $channelGating['telegram_message'][$name] = Queue::pushed(SendMessageToTelegramJob::class)->count();
}

$pushoverCases = [
    'disabled' => ['pushover_enabled' => false, 'pushover_api_token' => 'token', 'pushover_user_key' => 'user'],
    'missing_token' => ['pushover_enabled' => true, 'pushover_api_token' => null, 'pushover_user_key' => 'user'],
    'missing_user' => ['pushover_enabled' => true, 'pushover_api_token' => 'token', 'pushover_user_key' => null],
    'sent' => ['pushover_enabled' => true, 'pushover_api_token' => 'token', 'pushover_user_key' => 'user'],
];
foreach ($pushoverCases as $name => $settingsValues) {
    Queue::fake();
    $settings = (new App\Models\PushoverNotificationSettings)->forceFill($settingsValues);
    $notification = new FakeNotification;
    $notification->pushover = $pushoverMessage;
    (new PushoverChannel)->send(notifiable($settings), $notification);
    $channelGating['pushover'][$name] = Queue::pushed(SendMessageToPushoverJob::class)->count();
}

$webhookCases = [
    'disabled' => ['webhook_enabled' => false, 'webhook_url' => WEBHOOK_URL],
    'missing_url' => ['webhook_enabled' => true, 'webhook_url' => null],
    'sent' => ['webhook_enabled' => true, 'webhook_url' => WEBHOOK_URL],
];
foreach ($webhookCases as $name => $settingsValues) {
    Queue::fake();
    $settings = (new App\Models\WebhookNotificationSettings)->forceFill($settingsValues);
    $notification = new FakeNotification;
    $notification->webhook = $webhookPayload;
    (new WebhookChannel)->send(notifiable($settings), $notification);
    $channelGating['webhook'][$name] = Queue::pushed(SendWebhookJob::class)->count();
}

echo json_encode([
    'telegram' => [
        'payloads' => $telegramPayloads,
        'fallback' => $fallback,
        'outcomes' => $telegramOutcomes,
    ],
    'pushover' => [
        'payloads' => $pushoverPayloads,
        'outcomes' => $pushoverOutcomes,
    ],
    'webhook' => [
        'payloads' => $webhookPayloads,
        'outcomes' => $webhookOutcomes,
        'blocked_requests' => $blockedWebhookRequests,
    ],
    'gating' => $channelGating,
], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
