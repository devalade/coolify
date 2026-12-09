<?php

/**
 * Records the PHP schedule for task J-01.
 *
 * Boots the PHP application's console kernel and dumps the events of
 * App\Console\Kernel::schedule() as JSON, one scenario per process, so the Go
 * table test compares against what PHP really scheduled.
 *
 * Usage:
 *   COOLIFY_PHP_AUTOLOAD=/path/to/vendor/autoload.php \
 *   DB_CONNECTION=pgsql DB_HOST=127.0.0.1 DB_PORT=55432 DB_DATABASE=coolify_j01 \
 *   DB_USERNAME=postgres DB_PASSWORD=pg \
 *   APP_ENV=production SELF_HOSTED=true \
 *   UPDATE_CHECK_FREQUENCY='0 * * * *' IS_AUTO_UPDATE_ENABLED=false \
 *   AUTO_UPDATE_FREQUENCY='0 0 * * *' INSTANCE_TIMEZONE=UTC \
 *   SCHEDULED_JOBS_DISPATCH_MODE= \
 *   php record_schedule.php > self-hosted-production.json
 *
 * testdata/j01/record_scenarios.sh runs the five scenarios the test reads.
 */
$autoload = getenv('COOLIFY_PHP_AUTOLOAD') ?: __DIR__.'/../../../../vendor/autoload.php';
$base = dirname(dirname($autoload));

foreach ([
    'APP_ENV' => 'production',
    'APP_KEY' => 'base64:8VEfVNVkXQ9mH2L33WBWNMF4eQ0BWD5CTzB8mIxcl+k=',
    'APP_TIMEZONE' => 'UTC',
    'APP_URL' => 'http://localhost',
    'CACHE_STORE' => 'array',
    'CACHE_DRIVER' => 'array',
    'QUEUE_CONNECTION' => 'sync',
    'SESSION_DRIVER' => 'array',
    'MAIL_MAILER' => 'array',
    'SELF_HOSTED' => 'true',
] as $key => $default) {
    if (getenv($key) === false) {
        $_ENV[$key] = $default;
        $_SERVER[$key] = $default;
    }
}

require $autoload;

$app = require $base.'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

$autoUpdate = filter_var(getenv('IS_AUTO_UPDATE_ENABLED') ?: 'false', FILTER_VALIDATE_BOOLEAN);
$autoUpdateFrequency = getenv('AUTO_UPDATE_FREQUENCY') ?: '0 0 * * *';
$updateCheckFrequency = getenv('UPDATE_CHECK_FREQUENCY') ?: '0 * * * *';
$instanceTimezone = getenv('INSTANCE_TIMEZONE') ?: 'UTC';

Illuminate\Support\Facades\DB::table('instance_settings')->delete();
Illuminate\Support\Facades\DB::table('instance_settings')->insert([
    'id' => 0,
    'is_auto_update_enabled' => $autoUpdate,
    'auto_update_frequency' => $autoUpdateFrequency,
    'update_check_frequency' => $updateCheckFrequency,
    'instance_timezone' => $instanceTimezone,
]);

$events = [];
foreach ($kernel->resolveConsoleSchedule()->events() as $event) {
    $name = $event->description;
    if (! $name && $event->command) {
        $name = preg_replace("/^.*?'artisan'\\s+/", '', $event->command);
    }

    $events[] = [
        'name' => $name,
        'expression' => $event->expression,
        'timezone' => $event->timezone ?: config('app.timezone'),
        'on_one_server' => (bool) $event->onOneServer,
        'without_overlapping' => (bool) $event->withoutOverlapping,
        'overlap_minutes' => $event->withoutOverlapping ? $event->expiresAt : null,
        'run_in_background' => (bool) $event->runInBackground,
    ];
}

echo json_encode([
    'scenario' => [
        'app_env' => config('app.env'),
        'self_hosted' => config('constants.coolify.self_hosted'),
        'scheduled_jobs_dispatch_mode' => config('constants.coolify.scheduled_jobs_dispatch_mode'),
        'update_check_frequency' => $updateCheckFrequency,
        'is_auto_update_enabled' => $autoUpdate,
        'auto_update_frequency' => $autoUpdateFrequency,
        'instance_timezone' => $instanceTimezone,
    ],
    'events' => $events,
], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES).PHP_EOL;
