<?php

/**
 * Reads the M-07 rows that the Go port wrote, through the real PHP models and
 * their casts, and checks the plain values and accessors the Go test expects.
 *
 * Usage:
 *   php verify_rows.php /path/to/vendor/autoload.php < go_rows.json
 *
 * Input: {"app_key": "...", "database": {...}, "rows": {"standalone_redis":
 * [{"id": 105, "plain": {...}, "accessors": {"internal_db_url": "..."}}]}}.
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
    'teams' => App\Models\Team::class,
    'projects' => App\Models\Project::class,
    'environments' => App\Models\Environment::class,
    'standalone_postgresqls' => App\Models\StandalonePostgresql::class,
    'standalone_mysqls' => App\Models\StandaloneMysql::class,
    'standalone_mariadbs' => App\Models\StandaloneMariadb::class,
    'standalone_mongodbs' => App\Models\StandaloneMongodb::class,
    'standalone_redis' => App\Models\StandaloneRedis::class,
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
        $softDeletes = in_array(
            Illuminate\Database\Eloquent\SoftDeletes::class,
            class_uses_recursive($class),
            true
        );

        foreach ($specs as $spec) {
            $record = $softDeletes
                ? $class::withTrashed()->find($spec['id'])
                : $class::find($spec['id']);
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

            foreach ($spec['plain'] ?? [] as $key => $want) {
                $compare($table.'.'.$key, $record->{$key}, $want);
            }
            foreach ($spec['accessors'] ?? [] as $key => $want) {
                $compare($table.'.'.$key, $record->{$key}, $want);
            }
        }
    }

    echo $encode(['ok' => true]);
} catch (Throwable $e) {
    fwrite(STDERR, $encode(['error' => $e->getMessage()]));
    exit(1);
}
