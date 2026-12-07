<?php

/**
 * Reads the notification rows the Go port wrote, through the real PHP models
 * and their casts, and checks the plain values the Go test expects.
 *
 * Usage:
 *   php verify_rows.php /path/to/vendor/autoload.php < go_rows.json
 *
 * Input: {"app_key": "...", "database": {...}, "rows": {"<table>": {"id": 1,
 * "plain": {...}}, ...}, "throttles": {"sent": [...], "released": [...]}}.
 * Exits non-zero and prints {"error": "..."} when a value differs.
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$input = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);

putenv('APP_KEY='.$input['app_key']);
$_ENV['APP_KEY'] = $input['app_key'];
$_SERVER['APP_KEY'] = $input['app_key'];
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

config(['database.default' => 'pgsql']);
config(['database.connections.pgsql' => array_merge(
    config('database.connections.pgsql'),
    ['url' => null],
    $input['database']
)]);
Illuminate\Support\Facades\DB::purge('pgsql');

$models = [
    'email_notification_settings' => App\Models\EmailNotificationSettings::class,
    'discord_notification_settings' => App\Models\DiscordNotificationSettings::class,
    'slack_notification_settings' => App\Models\SlackNotificationSettings::class,
    'telegram_notification_settings' => App\Models\TelegramNotificationSettings::class,
    'pushover_notification_settings' => App\Models\PushoverNotificationSettings::class,
    'webhook_notification_settings' => App\Models\WebhookNotificationSettings::class,
    'notification_throttles' => App\Models\NotificationThrottle::class,
];

$encode = static fn ($value): string|false => json_encode(
    $value,
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE
);

$canonical = static function ($value) use (&$canonical) {
    if (! is_array($value)) {
        return $value;
    }
    $value = array_map($canonical, $value);
    if (! array_is_list($value)) {
        ksort($value);
    }

    return $value;
};

$plainValue = static function ($value) {
    if ($value instanceof ArrayObject) {
        return $value->getArrayCopy();
    }

    return $value;
};

try {
    foreach ($input['rows'] as $table => $spec) {
        $class = $models[$table] ?? throw new RuntimeException("no PHP model for {$table}");
        $record = $class::find($spec['id']);
        if ($record === null) {
            throw new RuntimeException("{$table} {$spec['id']} is missing");
        }

        foreach ($spec['plain'] as $key => $want) {
            $got = $plainValue($record->{$key});
            if ($encode($canonical($got)) !== $encode($canonical($want))) {
                throw new RuntimeException(sprintf(
                    '%s.%s is %s, want %s',
                    $table,
                    $key,
                    $encode($got),
                    $encode($want)
                ));
            }
        }
    }

    if (isset($input['throttles'])) {
        $team = new App\Models\Team;
        $team->forceFill(['id' => $input['throttles']['notifiable_id']]);

        foreach ($input['throttles']['sent'] as $notification) {
            if (! App\Models\NotificationThrottle::wasSent($team, $notification)) {
                throw new RuntimeException("the throttle of {$notification} is missing");
            }
        }

        foreach ($input['throttles']['released'] as $notification) {
            if (App\Models\NotificationThrottle::wasSent($team, $notification)) {
                throw new RuntimeException("the throttle of {$notification} was released but is still there");
            }
        }
    }

    echo $encode(['ok' => true]);
} catch (Throwable $e) {
    fwrite(STDERR, $encode(['error' => $e->getMessage()]));
    exit(1);
}
