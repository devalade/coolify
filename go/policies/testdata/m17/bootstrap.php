<?php

/**
 * Helpers of the M-17 policy parity fixture.
 *
 * The recorder boots the PHP application against a throwaway Postgres database
 * built from tests/Fixtures/schema/pgsql-schema.sql, seeds it, and records what
 * App\Policies decides. The Go test in go/policies seeds the same database
 * through seed.php and checks that the Go policies decide the same.
 */

declare(strict_types=1);

use Illuminate\Contracts\Console\Kernel as ConsoleKernel;
use Illuminate\Foundation\Application;

const M17_DEFAULT_DATABASE_URL = 'postgres://postgres:pg@127.0.0.1:55432/coolify';
const M17_DEFAULT_APP_KEY = 'base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=';
define('M17_DATABASE', getenv('M17_DATABASE') ?: 'coolify_m17');

function m17Root(): string
{
    return dirname(__DIR__, 4);
}

/**
 * @return array{host: string, port: int, user: string, password: string, database: string}
 */
function m17Server(): array
{
    $url = getenv('DATABASE_URL') ?: M17_DEFAULT_DATABASE_URL;
    $parts = parse_url($url);
    if ($parts === false || ! isset($parts['host'])) {
        throw new RuntimeException("DATABASE_URL '{$url}' has no host.");
    }

    return [
        'host' => $parts['host'],
        'port' => (int) ($parts['port'] ?? 5432),
        'user' => urldecode($parts['user'] ?? 'postgres'),
        'password' => urldecode($parts['pass'] ?? ''),
        'database' => ltrim($parts['path'] ?? '/coolify', '/'),
    ];
}

function m17Pdo(string $database): PDO
{
    $server = m17Server();

    return new PDO(
        sprintf('pgsql:host=%s;port=%d;dbname=%s', $server['host'], $server['port'], $database),
        $server['user'],
        $server['password'],
        [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION],
    );
}

function m17ResetDatabase(): void
{
    $server = m17Server();
    $pdo = m17Pdo($server['database']);
    $pdo->exec('DROP DATABASE IF EXISTS "'.M17_DATABASE.'" WITH (FORCE)');
    $pdo->exec('CREATE DATABASE "'.M17_DATABASE.'"');
}

function m17LoadSchema(): void
{
    $server = m17Server();
    $schema = m17Root().'/tests/Fixtures/schema/pgsql-schema.sql';
    if (! is_file($schema)) {
        throw new RuntimeException("The PHP schema dump is missing at {$schema}.");
    }

    $command = [
        getenv('PSQL_BIN') ?: 'psql',
        '-v', 'ON_ERROR_STOP=1',
        '-q',
        '-h', $server['host'],
        '-p', (string) $server['port'],
        '-U', $server['user'],
        '-d', M17_DATABASE,
        '-f', $schema,
    ];

    $process = proc_open(
        $command,
        [1 => ['pipe', 'w'], 2 => ['pipe', 'w']],
        $pipes,
        null,
        array_merge(getenv(), ['PGPASSWORD' => $server['password']]),
    );
    if (! is_resource($process)) {
        throw new RuntimeException('Cannot start psql.');
    }

    $stdout = stream_get_contents($pipes[1]);
    $stderr = stream_get_contents($pipes[2]);
    fclose($pipes[1]);
    fclose($pipes[2]);
    if (proc_close($process) !== 0) {
        throw new RuntimeException("psql could not load the schema into ".M17_DATABASE.":\n{$stderr}\n{$stdout}");
    }
}

/**
 * @return array<string, string>
 */
function m17Environment(): array
{
    $server = m17Server();

    return [
        'APP_ENV' => 'testing',
        'APP_DEBUG' => 'true',
        'APP_KEY' => getenv('M17_APP_KEY') ?: M17_DEFAULT_APP_KEY,
        'APP_MAINTENANCE_STORE' => 'array',
        'APP_URL' => 'http://localhost',
        'BROADCAST_CONNECTION' => 'log',
        'BCRYPT_ROUNDS' => '4',
        'CACHE_DRIVER' => 'array',
        'COOLIFY_VERSION' => '4.0.0-m17',
        'DB_CONNECTION' => 'pgsql',
        'DB_HOST' => $server['host'],
        'DB_PORT' => (string) $server['port'],
        'DB_DATABASE' => M17_DATABASE,
        'DB_USERNAME' => $server['user'],
        'DB_PASSWORD' => $server['password'],
        'MAIL_MAILER' => 'log',
        'OTEL_SDK_DISABLED' => 'true',
        'QUEUE_CONNECTION' => 'sync',
        'SELF_HOSTED' => 'true',
        'SESSION_DRIVER' => 'array',
        'API_FAILED_REQUEST_RATE_LIMIT' => '0',
    ];
}

function m17Boot(): Application
{
    // The area database is named by DB_DATABASE, so the inherited DATABASE_URL
    // (which names the server and a base database) must not reach the
    // connection.
    putenv('DATABASE_URL');
    unset($_ENV['DATABASE_URL'], $_SERVER['DATABASE_URL']);

    foreach (m17Environment() as $name => $value) {
        putenv("{$name}={$value}");
        $_ENV[$name] = $value;
        $_SERVER[$name] = $value;
    }

    $autoload = getenv('COOLIFY_PHP_AUTOLOAD') ?: m17Root().'/vendor/autoload.php';
    if (! is_file($autoload)) {
        throw new RuntimeException(
            'The PHP packages are missing. Link them with `ln -s /path/to/coolify/vendor vendor` '.
            "or set COOLIFY_PHP_AUTOLOAD. Looked for {$autoload}."
        );
    }

    require_once $autoload;

    $app = require m17Root().'/bootstrap/app.php';
    $app->make(ConsoleKernel::class)->bootstrap();

    return $app;
}

function m17SyncSequence(string $table): void
{
    if (preg_match('/^[a-z_][a-z0-9_]*$/', $table) !== 1) {
        throw new RuntimeException("Invalid table name '{$table}'.");
    }

    Illuminate\Support\Facades\DB::statement(
        'SELECT setval(pg_get_serial_sequence(\''.$table.'\', \'id\'), '.
        'GREATEST(COALESCE((SELECT MAX(id) FROM "'.$table.'"), 0) + 1, 1), false)'
    );
}
