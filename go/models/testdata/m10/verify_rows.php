<?php

/**
 * Reads the M-10 rows that the Go port wrote, through the real PHP models and
 * their casts, and checks the plain values the Go test expects.
 *
 * Usage:
 *   php verify_rows.php /path/to/vendor/autoload.php < go_rows.json
 *
 * Input: {"app_key": "...", "database": {...}, "rows": [{"table":
 * "s3_storages", "id": 100, "plain": {...}}, ...]}. Exits non-zero and prints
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
    's3_storages' => App\Models\S3Storage::class,
    'scheduled_database_backups' => App\Models\ScheduledDatabaseBackup::class,
    'scheduled_database_backup_executions' => App\Models\ScheduledDatabaseBackupExecution::class,
    'database_backup_s3_replicas' => App\Models\DatabaseBackupS3Replica::class,
    'scheduled_volume_backups' => App\Models\ScheduledVolumeBackup::class,
    'scheduled_volume_backup_executions' => App\Models\ScheduledVolumeBackupExecution::class,
    'volume_backup_s3_replicas' => App\Models\VolumeBackupS3Replica::class,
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

// JSON columns serialize with a key order that depends on how they were
// built, so compare decoded values.
$normalized = static function ($value) use ($encode) {
    return json_decode($encode($value), true);
};

try {
    foreach ($input['rows'] as $spec) {
        $table = $spec['table'];
        if (! isset($models[$table])) {
            throw new RuntimeException("no PHP model for {$table}");
        }
        $class = $models[$table];
        $record = $class::find($spec['id']);
        if ($record === null) {
            throw new RuntimeException(sprintf(
                '%s %s is missing (connection %s, database %s, rows %d)',
                $table,
                $spec['id'],
                config('database.default'),
                config('database.connections.pgsql.database'),
                $class::count()
            ));
        }

        foreach ($spec['plain'] as $key => $want) {
            $got = $record->{$key};
            if ($encode($canonical($normalized($got))) !== $encode($canonical($normalized($want)))) {
                throw new RuntimeException(sprintf(
                    '%s.%s (%s) is %s, want %s',
                    $table,
                    $key,
                    $spec['id'],
                    $encode($got),
                    $encode($want)
                ));
            }
        }
    }

    echo $encode(['ok' => true]);
} catch (Throwable $e) {
    fwrite(STDERR, $encode(['error' => $e->getMessage()]));
    exit(1);
}
