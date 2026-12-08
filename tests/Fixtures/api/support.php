<?php

/**
 * Shared helpers of the API record-and-replay harness (task A-00).
 *
 * The PHP recorder boots this application against a throwaway Postgres
 * database, seeds it with real PHP models, and sends requests through the HTTP
 * kernel in-process. go/tests/api replays the recorded requests against the Go
 * router and diffs the responses.
 *
 * The layout of one area is described in go/tests/api/README.md.
 */

declare(strict_types=1);

use App\Models\PersonalAccessToken;
use App\Models\User;
use Illuminate\Contracts\Console\Kernel as ConsoleKernel;
use Illuminate\Contracts\Http\Kernel as HttpKernel;
use Illuminate\Foundation\Application;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;

const API_FIXTURE_DEFAULT_DATABASE_URL = 'postgres://postgres:pg@127.0.0.1:55432/coolify';

/**
 * The Coolify version the recorded cases pin. PHP and Go both read
 * COOLIFY_VERSION, so a release bump in release.json does not rewrite every
 * version case.
 */
const API_FIXTURE_DEFAULT_VERSION = '4.0.0-a00';

const API_FIXTURE_DEFAULT_APP_KEY = 'base64:3m8CbK8TXwG7yBLcYRvYnCxT4cOqkZ2mRr9pWj5hS1A=';

function apiFixtureRoot(): string
{
    return dirname(__DIR__, 3);
}

/**
 * The area directory under tests/Fixtures/api, for example tests/Fixtures/api/a00.
 */
function apiFixtureAreaDir(string $area): string
{
    if (preg_match('/^[a-z0-9][a-z0-9_-]*$/', $area) !== 1) {
        throw new RuntimeException("Invalid area name '{$area}'.");
    }

    $directory = apiFixtureRoot().'/tests/Fixtures/api/'.$area;
    if (! is_dir($directory)) {
        throw new RuntimeException("The area '{$area}' has no directory at {$directory}.");
    }

    return $directory;
}

/**
 * The Postgres database of an area. API_FIXTURE_DATABASE overrides the default
 * coolify_<area> name.
 */
function apiFixtureDatabaseName(string $area): string
{
    $override = getenv('API_FIXTURE_DATABASE');
    $name = is_string($override) && $override !== '' ? $override : 'coolify_'.$area;

    if (preg_match('/^[a-z_][a-z0-9_]*$/', $name) !== 1) {
        throw new RuntimeException("Invalid database name '{$name}'.");
    }

    return $name;
}

/**
 * The connection parts of DATABASE_URL, which names the server and the base
 * database the recorder copies the schema from.
 *
 * @return array{host: string, port: int, user: string, password: string, database: string}
 */
function apiFixtureServer(?string $url = null): array
{
    $url ??= getenv('DATABASE_URL') ?: API_FIXTURE_DEFAULT_DATABASE_URL;
    $parts = parse_url($url);

    if ($parts === false || ! isset($parts['host'])) {
        throw new RuntimeException("DATABASE_URL '{$url}' has no host.");
    }
    if (! in_array($parts['scheme'] ?? '', ['postgres', 'postgresql', 'pgsql'], true)) {
        throw new RuntimeException("DATABASE_URL '{$url}' is not a Postgres URL.");
    }

    return [
        'host' => $parts['host'],
        'port' => (int) ($parts['port'] ?? 5432),
        'user' => urldecode($parts['user'] ?? 'postgres'),
        'password' => urldecode($parts['pass'] ?? ''),
        'database' => ltrim($parts['path'] ?? '/coolify', '/'),
    ];
}

function apiFixturePdo(string $database, ?string $url = null): PDO
{
    $server = apiFixtureServer($url);

    return new PDO(
        sprintf('pgsql:host=%s;port=%d;dbname=%s', $server['host'], $server['port'], $database),
        $server['user'],
        $server['password'],
        [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION],
    );
}

/**
 * Drops and recreates the area database, so a run never inherits rows from the
 * previous one.
 */
function apiFixtureResetDatabase(string $database, ?string $url = null): void
{
    $server = apiFixtureServer($url);
    $pdo = apiFixturePdo($server['database'], $url);
    $pdo->exec('DROP DATABASE IF EXISTS "'.$database.'" WITH (FORCE)');
    $pdo->exec('CREATE DATABASE "'.$database.'"');
}

/**
 * Loads the PHP schema dump into the area database with psql, because the dump
 * holds psql meta-commands that PDO cannot run.
 */
function apiFixtureLoadSchema(string $database, ?string $url = null): void
{
    $server = apiFixtureServer($url);
    $schema = apiFixtureRoot().'/tests/Fixtures/schema/pgsql-schema.sql';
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
        '-d', $database,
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
    $status = proc_close($process);

    if ($status !== 0) {
        throw new RuntimeException("psql could not load the schema into {$database}:\n{$stderr}\n{$stdout}");
    }
}

/**
 * The environment both stacks run the fixture with. The keys mirror the ones
 * tests/TestCase.php sets for the PHP test suite.
 *
 * @return array<string, string>
 */
function apiFixtureEnvironment(string $database, ?string $url = null): array
{
    $server = apiFixtureServer($url);

    return [
        'APP_ENV' => 'testing',
        'APP_DEBUG' => 'true',
        'APP_KEY' => getenv('API_FIXTURE_APP_KEY') ?: API_FIXTURE_DEFAULT_APP_KEY,
        'APP_MAINTENANCE_STORE' => 'array',
        'APP_URL' => 'http://localhost',
        'BROADCAST_CONNECTION' => 'log',
        'BCRYPT_ROUNDS' => '4',
        'CACHE_DRIVER' => 'array',
        'COOLIFY_VERSION' => API_FIXTURE_DEFAULT_VERSION,
        'DB_CONNECTION' => 'pgsql',
        'DB_HOST' => $server['host'],
        'DB_PORT' => (string) $server['port'],
        'DB_DATABASE' => $database,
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

/**
 * Boots the PHP application against the area database. Call after
 * apiFixtureResetDatabase() and apiFixtureLoadSchema().
 *
 * @param  array<string, string>  $environment
 */
function apiFixtureBoot(array $environment): Application
{
    // config/database.php reads database.connections.pgsql.url from
    // DATABASE_URL, and a URL wins over DB_DATABASE. The area database is named
    // by DB_DATABASE, so the inherited DATABASE_URL (which names the server and
    // the base database) must not reach the connection.
    putenv('DATABASE_URL');
    unset($_ENV['DATABASE_URL'], $_SERVER['DATABASE_URL']);

    foreach ($environment as $name => $value) {
        putenv("{$name}={$value}");
        $_ENV[$name] = $value;
        $_SERVER[$name] = $value;
    }

    $autoload = getenv('COOLIFY_PHP_AUTOLOAD') ?: apiFixtureRoot().'/vendor/autoload.php';
    if (! is_file($autoload)) {
        throw new RuntimeException(
            'The PHP packages are missing. Link them with `ln -s /path/to/coolify/vendor vendor` '.
            "in the repository root or set COOLIFY_PHP_AUTOLOAD. Looked for {$autoload}."
        );
    }

    require_once $autoload;

    $app = require apiFixtureRoot().'/bootstrap/app.php';
    $app->make(ConsoleKernel::class)->bootstrap();

    return $app;
}

/**
 * Runs the area seed script in the booted application. It returns the values
 * requests.php can refer to through {{placeholders}}.
 *
 * @return array<string, mixed>
 */
function apiFixtureSeedScript(string $areaDirectory, Application $app, string $database): array
{
    $path = $areaDirectory.'/seed.php';
    if (! is_file($path)) {
        throw new RuntimeException("The area has no seed script at {$path}.");
    }

    $seed = require $path;
    if (! is_array($seed)) {
        throw new RuntimeException("{$path} must return an array.");
    }

    return $seed;
}

/**
 * Loads the request list of an area. The $seed variable is in scope for
 * requests.php, which uses it to build headers such as the bearer token.
 *
 * @param  array<string, mixed>  $seed
 * @return list<array<string, mixed>>
 */
function apiFixtureRequests(string $areaDirectory, array $seed): array
{
    $path = $areaDirectory.'/requests.php';
    if (! is_file($path)) {
        throw new RuntimeException("The area has no request list at {$path}.");
    }

    $requests = require $path;
    if (! is_array($requests) || $requests === []) {
        throw new RuntimeException("{$path} must return a non-empty array of requests.");
    }

    return array_values($requests);
}

/**
 * Replaces {{a.b}} with the value at a.b in the seed output, in every string
 * of a request definition.
 */
function apiFixtureResolve(mixed $value, array $seed): mixed
{
    if (is_array($value)) {
        foreach ($value as $key => $item) {
            $value[$key] = apiFixtureResolve($item, $seed);
        }

        return $value;
    }

    if (! is_string($value) || ! str_contains($value, '{{')) {
        return $value;
    }

    return preg_replace_callback(
        '/\{\{\s*([A-Za-z0-9_.]+)\s*\}\}/',
        static function (array $match) use ($seed): string {
            $current = $seed;
            foreach (explode('.', $match[1]) as $segment) {
                if (! is_array($current) || ! array_key_exists($segment, $current)) {
                    throw new RuntimeException("The seed output has no '{$match[1]}' (missing '{$segment}').");
                }
                $current = $current[$segment];
            }

            if (! is_scalar($current)) {
                throw new RuntimeException("The seed value '{$match[1]}' is not a scalar.");
            }

            return (string) $current;
        },
        $value,
    );
}

/**
 * Sends one request through the HTTP kernel in-process and returns the
 * response to record.
 *
 * @param  array<string, mixed>  $case
 * @return array{status: int, body: mixed, body_format: 'json'|'text'}
 */
function apiFixtureSend(Application $app, array $case): array
{
    $method = strtoupper((string) ($case['method'] ?? 'GET'));
    $path = (string) ($case['path'] ?? '/');
    if (! str_starts_with($path, '/')) {
        throw new RuntimeException("The path '{$path}' must start with '/'.");
    }

    $query = (string) ($case['query'] ?? '');
    if ($query !== '') {
        $path .= '?'.ltrim($query, '?');
    }

    $server = [];
    foreach ((array) ($case['headers'] ?? []) as $name => $value) {
        $key = strtoupper(str_replace('-', '_', (string) $name));
        $server['HTTP_'.$key] = (string) $value;
        if (in_array($key, ['CONTENT_TYPE', 'CONTENT_LENGTH'], true)) {
            $server[$key] = (string) $value;
        }
    }

    // Laravel's testing helpers start every request from a clean auth state.
    // Without it, the Sanctum guard keeps the user of the previous request and
    // a token without the read ability would pass the next ability check.
    $app['auth']->forgetGuards();

    $request = Request::create(
        $path,
        $method,
        [],
        [],
        [],
        $server,
        isset($case['body']) && $case['body'] !== null ? (string) $case['body'] : '',
    );
    $app->instance('request', $request);

    $kernel = $app->make(HttpKernel::class);
    $response = $kernel->handle($request);
    $kernel->terminate($request, $response);

    $content = (string) $response->getContent();
    $contentType = strtolower((string) $response->headers->get('Content-Type', ''));

    if (! str_contains($contentType, 'json')) {
        return ['status' => $response->getStatusCode(), 'body' => $content, 'body_format' => 'text'];
    }

    try {
        // Objects stay stdClass so an empty object records as {} and not as
        // []; Go decodes a JSON object as a map and an array as a slice.
        $body = json_decode($content, false, 512, JSON_THROW_ON_ERROR);
    } catch (JsonException $exception) {
        throw new RuntimeException(
            "{$method} {$path} says it returns JSON but its body does not parse: {$exception->getMessage()}"
        );
    }

    return ['status' => $response->getStatusCode(), 'body' => $body, 'body_format' => 'json'];
}

/**
 * The exact file content of one case. The recorder writes it and --check
 * compares it, so both read the same bytes.
 *
 * @param  array<string, mixed>  $case
 * @param  array<string, mixed>  $response
 */
function apiFixtureCaseJson(string $area, int $sequence, array $case, array $response): string
{
    $name = (string) ($case['name'] ?? '');
    if (preg_match('/^[a-z0-9][a-z0-9-]*$/', $name) !== 1) {
        throw new RuntimeException("Invalid case name '{$name}'. Use lowercase letters, digits, and dashes.");
    }

    $payload = [
        'area' => $area,
        'sequence' => $sequence,
        'name' => $name,
        'request' => [
            'method' => (string) ($case['method'] ?? 'GET'),
            'path' => (string) ($case['path'] ?? '/'),
            'query' => (string) ($case['query'] ?? ''),
            'headers' => (object) ($case['headers'] ?? []),
            'body' => $case['body'] ?? null,
        ],
        'response' => $response,
    ];

    $json = json_encode($payload, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    if ($json === false) {
        throw new RuntimeException("Cannot encode the case {$name}: ".json_last_error_msg());
    }

    return $json."\n";
}

/**
 * Writes one recorded case, named <sequence>-<name>.json.
 *
 * @param  array<string, mixed>  $case
 * @param  array<string, mixed>  $response
 */
function apiFixtureWriteCase(string $area, int $sequence, array $case, array $response): string
{
    $name = (string) ($case['name'] ?? '');
    $directory = apiFixtureAreaDir($area).'/cases';
    if (! is_dir($directory) && ! mkdir($directory, 0777, true) && ! is_dir($directory)) {
        throw new RuntimeException("Cannot create {$directory}.");
    }

    $file = sprintf('%s/%02d-%s.json', $directory, $sequence, $name);
    file_put_contents($file, apiFixtureCaseJson($area, $sequence, $case, $response));

    return $file;
}

/**
 * The case file an area case lives in.
 */
function apiFixtureCaseFile(string $area, int $sequence, string $name): string
{
    return sprintf('%s/cases/%02d-%s.json', apiFixtureAreaDir($area), $sequence, $name);
}

/**
 * Inserts a personal access token with a fixed id and secret, and returns the
 * plain "id|secret" the Authorization header carries. Fixed secrets keep the
 * recorded cases stable between runs.
 *
 * @param  list<string>  $abilities
 */
function apiFixtureToken(int $id, int $userId, string $teamId, array $abilities, string $secret): string
{
    (new PersonalAccessToken)->forceFill([
        'id' => $id,
        'tokenable_type' => User::class,
        'tokenable_id' => $userId,
        'name' => 'fixture',
        'token' => hash('sha256', $secret),
        'team_id' => $teamId,
        'abilities' => $abilities,
        'expires_at' => null,
        'last_used_at' => null,
    ])->save();

    apiFixtureSyncSequence('personal_access_tokens');

    return $id.'|'.$secret;
}

/**
 * Moves the id sequence past the fixed ids a seed inserted, so a later insert
 * without an id does not collide with them. Call it after every table where
 * the seed sets ids by hand.
 */
function apiFixtureSyncSequence(string $table): void
{
    if (preg_match('/^[a-z_][a-z0-9_]*$/', $table) !== 1) {
        throw new RuntimeException("Invalid table name '{$table}'.");
    }

    DB::statement(
        'SELECT setval(pg_get_serial_sequence(\''.$table.'\', \'id\'), '.
        'GREATEST(COALESCE((SELECT MAX(id) FROM "'.$table.'"), 0) + 1, 1), false)'
    );
}

/**
 * Parses "<script> <area>" for the recorder and the seeder.
 */
function apiFixtureArgument(array $argv): string
{
    $area = $argv[1] ?? '';
    if ($area === '' || str_starts_with($area, '-')) {
        $script = basename($argv[0] ?? 'script.php');
        throw new RuntimeException("Usage: php {$script} <area>   (for example: php {$script} a00)");
    }

    return $area;
}
