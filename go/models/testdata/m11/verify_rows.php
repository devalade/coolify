<?php

/**
 * Reads the M-11 rows the Go port wrote or updated, through the real PHP
 * models and their casts, and checks the plain values the Go test expects.
 *
 * Usage:
 *   php verify_rows.php /path/to/vendor/autoload.php < go_rows.json
 *
 * Input: {"app_key": "...", "database": {...}, "rows": {"scheduled_tasks":
 * [{"id": 601, "plain": {...}}, ...], ...}}. Exits non-zero and prints
 * {"error": "..."} when a value differs.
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
    'scheduled_tasks' => App\Models\ScheduledTask::class,
    'scheduled_task_executions' => App\Models\ScheduledTaskExecution::class,
    'scheduled_job_states' => App\Models\ScheduledJobState::class,
    'scheduled_job_deliveries' => App\Models\ScheduledJobDelivery::class,
    'docker_cleanup_executions' => App\Models\DockerCleanupExecution::class,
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

try {
    foreach ($input['rows'] as $table => $specs) {
        $class = $models[$table] ?? throw new RuntimeException("no PHP model for {$table}");

        foreach ($specs as $spec) {
            $record = $class::find($spec['id']);
            if ($record === null) {
                throw new RuntimeException(sprintf('%s %s is missing', $table, $spec['id']));
            }

            foreach ($spec['plain'] as $key => $want) {
                $got = $record->{$key};
                if ($encode($canonical($got)) !== $encode($canonical($want))) {
                    throw new RuntimeException(sprintf(
                        '%s.%s.%s is %s, want %s',
                        $table,
                        $spec['id'],
                        $key,
                        $encode($got),
                        $encode($want)
                    ));
                }
            }
        }
    }

    echo $encode(['ok' => true]);
} catch (Throwable $e) {
    fwrite(STDERR, $encode(['error' => $e->getMessage()]));
    exit(1);
}
