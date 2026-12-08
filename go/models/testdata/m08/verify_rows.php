<?php

/**
 * Reads the M-08 rows that the Go port wrote, through the real PHP models and
 * their casts, and checks the plain values and accessors the Go test expects.
 *
 * Usage:
 *   php verify_rows.php /path/to/vendor/autoload.php < go_rows.json
 *
 * Input: {"app_key": "...", "database": {...}, "rows": {"standalone_sqlites":
 * [{"id": 206, "plain": {...}, "accessors": {"databaseFiles": [...]}}]}}.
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
    'standalone_keydbs' => App\Models\StandaloneKeydb::class,
    'standalone_dragonflies' => App\Models\StandaloneDragonfly::class,
    'standalone_clickhouses' => App\Models\StandaloneClickhouse::class,
    'standalone_sqlites' => App\Models\StandaloneSqlite::class,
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

$normalized = static function ($value) use ($encode) {
    return json_decode($encode($value), true);
};

$compare = static function ($label, $got, $want) use ($encode, $canonical, $normalized): void {
    if ($encode($canonical($normalized($got))) !== $encode($canonical($normalized($want)))) {
        throw new RuntimeException(sprintf(
            '%s is %s, want %s',
            $label,
            $encode($got),
            $encode($want)
        ));
    }
};

try {
    foreach ($input['rows'] as $table => $specs) {
        if (! isset($models[$table])) {
            throw new RuntimeException("no PHP model for {$table}");
        }
        $class = $models[$table];

        foreach ($specs as $spec) {
            $record = $class::withTrashed()->find($spec['id']);
            if ($record === null) {
                throw new RuntimeException(sprintf(
                    '%s %s is missing (rows %d)',
                    $table,
                    $spec['id'],
                    $class::count()
                ));
            }

            foreach ($spec['plain'] ?? [] as $key => $want) {
                $compare($table.'.'.$key, $record->{$key}, $want);
            }
            foreach ($spec['accessors'] ?? [] as $key => $want) {
                $got = method_exists($record, $key) ? $record->{$key}() : $record->{$key};
                $compare($table.'.'.$key, $got, $want);
            }
        }
    }

    echo $encode(['ok' => true]);
} catch (Throwable $e) {
    fwrite(STDERR, $encode(['error' => $e->getMessage()]));
    exit(1);
}
