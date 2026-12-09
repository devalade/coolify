<?php

// Records App\Console\Kernel::cdnDelaySeconds() for a table of cron
// expressions and instance ids. commands/j04b_schedule_test.go compares the Go
// port against this file.
//
//   COOLIFY_PHP_AUTOLOAD=/path/to/vendor/autoload.php php record_cdn_delay.php

declare(strict_types=1);

use Cron\CronExpression;

$autoload = getenv('COOLIFY_PHP_AUTOLOAD')
    ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
if (! is_file($autoload)) {
    fwrite(STDERR, "set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php\n");
    exit(1);
}
require $autoload;

const MAX_CDN_DELAY_SECONDS = 3600;

function cdn_delay_seconds(string $cron, string $instanceId): int
{
    try {
        $expression = new CronExpression($cron);
        $nextRun = $expression->getNextRunDate();
        $interval = $expression->getNextRunDate($nextRun)->getTimestamp() - $nextRun->getTimestamp();
    } catch (Throwable) {
        $interval = MAX_CDN_DELAY_SECONDS;
    }
    $window = max(1, min($interval, MAX_CDN_DELAY_SECONDS));

    return crc32('cdn-delay:'.$instanceId) % $window;
}

function cdn_window_seconds(string $cron): int
{
    try {
        $expression = new CronExpression($cron);
        $nextRun = $expression->getNextRunDate();
        $interval = $expression->getNextRunDate($nextRun)->getTimestamp() - $nextRun->getTimestamp();
    } catch (Throwable) {
        $interval = MAX_CDN_DELAY_SECONDS;
    }

    return max(1, min($interval, MAX_CDN_DELAY_SECONDS));
}

// The expressions the schedule can hold, including the named weekday form the
// kernel passes through, and one expression CronExpression rejects.
$crons = [
    '* * * * *',
    '*/5 * * * *',
    '*/15 * * * *',
    '*/30 * * * *',
    '0 * * * *',
    '0 3 * * *',
    '0 1,13 * * *',
    '17 3 * * 1-5',
    '0 3 * * MON-FRI',
    '0 0 1 * *',
    'not a cron',
];

// A short id, a uuid-like id, the empty id (APP_ID unset, an empty APP_KEY),
// and a base64 APP_KEY.
$instanceIds = [
    'instance-a',
    '7c1f3b2e-8e4d-4f6a-9b0c-1d2e3f4a5b6c',
    '',
    'base64:ZXhhbXBsZS1hcHAta2V5',
];

$cases = [];
foreach ($crons as $cron) {
    foreach ($instanceIds as $instanceId) {
        $cases[] = [
            'cron' => $cron,
            'instance_id' => $instanceId,
            'window_seconds' => cdn_window_seconds($cron),
            'delay_seconds' => cdn_delay_seconds($cron, $instanceId),
        ];
    }
}

echo json_encode([
    'formula' => "window = max(1, min(intervalSeconds(cron), 3600)); delay = crc32('cdn-delay:'.instanceId) % window",
    'cases' => $cases,
], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES), PHP_EOL;
