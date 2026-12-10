<?php

/**
 * Records the transfer migrator of the source instance with the real PHP code,
 * so the Go port of ServerTransferMigrator and MigrateServerToInstanceJob can
 * be checked against it.
 *
 * Run from go/ with the throwaway Postgres on 127.0.0.1:55432:
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *   php internal/servertransfer/testdata/e20d/record.php
 *
 * The script creates its own database (coolify_e20d_php), loads the PHP schema,
 * seeds a source server with two projects, a system-wide GitHub App, and the
 * rows that the prechecks read, then runs each scenario of the migrator with a
 * scripted target and a stubbed exporter/claimer. It writes fixture.json next
 * to itself: the seed rows, the bundle the exporter stub returns, and every
 * scenario with its HTTP transcript and the transfer state it leaves.
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Set COOLIFY_PHP_AUTOLOAD to the vendor/autoload.php of a Coolify checkout.\n");
    exit(1);
}

$appKey = 'base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=';
$database = 'coolify_e20d_php';
$host = getenv('E20D_DB_HOST') ?: '127.0.0.1';
$port = getenv('E20D_DB_PORT') ?: '55432';
$user = getenv('E20D_DB_USER') ?: 'postgres';
$password = getenv('E20D_DB_PASSWORD') ?: 'pg';

$admin = new PDO("pgsql:host={$host};port={$port};dbname=postgres", $user, $password, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
$admin->exec('drop database if exists '.$database);
$admin->exec('create database '.$database);

$schema = file_get_contents(__DIR__.'/../../../../../tests/Fixtures/schema/pgsql-schema.sql');
$schema = implode("\n", array_filter(explode("\n", $schema), fn (string $line): bool => ! str_starts_with(ltrim($line), '\\')));

$pdo = new PDO("pgsql:host={$host};port={$port};dbname={$database}", $user, $password, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
$pdo->exec($schema);

putenv('APP_KEY='.$appKey);
putenv('APP_ENV=testing');
putenv('APP_NAME=Coolify');
putenv('APP_URL=https://coolify-a.test');
putenv('APP_ID=e20d-source');
putenv('COOLIFY_VERSION=4.0.0-e20d');
putenv('DB_CONNECTION=pgsql');
putenv('DB_HOST='.$host);
putenv('DB_PORT='.$port);
putenv('DB_DATABASE='.$database);
putenv('DB_USERNAME='.$user);
putenv('DB_PASSWORD='.$password);
putenv('CACHE_STORE=array');
putenv('QUEUE_CONNECTION=sync');
putenv('SESSION_DRIVER=array');
putenv('SELF_HOSTED=true');

require $autoload;

$app = require dirname($autoload, 2).'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

use App\Jobs\MigrateServerToInstanceJob;
use App\Models\Server;
use App\Rules\SafeWebhookUrl;
use App\Services\ServerTransfer\ServerTransferClaimer;
use App\Services\ServerTransfer\ServerTransferExporter;
use App\Services\ServerTransfer\ServerTransferMigrator;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\Client\Request as ClientRequest;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Sleep;

date_default_timezone_set('UTC');
Carbon::setTestNow(Carbon::parse('2026-01-01T00:00:00+00:00'));

// The target host names are placeholders. Pin their resolution so no DNS query
// runs while SafeWebhookUrl checks the target URL.
SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => ['93.184.216.34']);

$now = '2026-01-01T00:00:00+00:00';
$targetUrl = 'https://coolify-b.test';
$targetToken = 'e20d-target-token';

// Every scenario installs its own handler here. A single factory stub keeps
// the recorded requests of one scenario from answering the next one.
$GLOBALS['e20dHttpHandler'] = null;
Http::fake(function ($request) {
    $handler = $GLOBALS['e20dHttpHandler'] ?? null;
    if ($handler === null) {
        return Http::response();
    }

    return $handler($request);
});

/* The rows the source instance has before every scenario. */
$seed = [
    'teams' => [
        ['id' => 1, 'name' => 'Acme', 'personal_team' => false, 'custom_server_limit' => 10],
    ],
    'instance_settings' => [
        ['id' => 0, 'fqdn' => 'https://coolify-a.test', 'instance_name' => 'Coolify', 'is_api_enabled' => true],
    ],
    'private_keys' => [
        ['id' => 1, 'uuid' => 'e20dkey0000000000000001', 'name' => 'Acme key', 'private_key' => 'not-a-real-key', 'team_id' => 1],
    ],
    'servers' => [
        ['id' => 1, 'uuid' => 'e20dserver000000000001', 'name' => 'prod-1', 'ip' => '203.0.113.10', 'port' => 22, 'user' => 'root', 'team_id' => 1, 'private_key_id' => 1],
        ['id' => 2, 'uuid' => 'e20dserver000000000002', 'name' => 'prod-2', 'ip' => '203.0.113.11', 'port' => 22, 'user' => 'root', 'team_id' => 1, 'private_key_id' => 1],
    ],
    'server_settings' => [
        ['id' => 1, 'server_id' => 1, 'is_reachable' => true, 'is_usable' => true],
        ['id' => 2, 'server_id' => 2, 'is_reachable' => true, 'is_usable' => true],
    ],
    'standalone_dockers' => [
        ['id' => 1, 'uuid' => 'e20ddocker000000000001', 'name' => 'coolify', 'network' => 'coolify', 'server_id' => 1],
        ['id' => 2, 'uuid' => 'e20ddocker000000000002', 'name' => 'coolify', 'network' => 'coolify', 'server_id' => 2],
    ],
    'projects' => [
        ['id' => 1, 'uuid' => 'e20dproject00000000001', 'name' => 'Shared Project', 'team_id' => 1],
        ['id' => 2, 'uuid' => 'e20dproject00000000002', 'name' => 'Only Here', 'team_id' => 1],
    ],
    'environments' => [
        ['id' => 1, 'uuid' => 'e20denv0000000000000001', 'name' => 'production', 'project_id' => 1],
        ['id' => 2, 'uuid' => 'e20denv0000000000000002', 'name' => 'production', 'project_id' => 2],
    ],
    'github_apps' => [
        ['id' => 1, 'uuid' => 'e20dgithubapp000000001', 'name' => 'Acme GitHub', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_system_wide' => true, 'team_id' => 1],
    ],
    'applications' => [
        ['id' => 1, 'uuid' => 'e20dapp0000000000000001', 'name' => 'alpha', 'git_repository' => 'acme/alpha', 'git_branch' => 'main', 'build_pack' => 'dockerfile', 'environment_id' => 1, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 1, 'source_type' => 'App\Models\GithubApp', 'source_id' => 1],
        ['id' => 2, 'uuid' => 'e20dapp0000000000000002', 'name' => 'beta', 'git_repository' => 'acme/beta', 'git_branch' => 'main', 'build_pack' => 'dockerfile', 'environment_id' => 1, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 2],
        ['id' => 3, 'uuid' => 'e20dapp0000000000000003', 'name' => 'gamma', 'git_repository' => 'acme/gamma', 'git_branch' => 'main', 'build_pack' => 'dockerfile', 'environment_id' => 2, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 1],
    ],
];

$pending = [];
foreach ($seed as $table => $rows) {
    foreach ($rows as $row) {
        $pending[] = [$table, $row];
    }
}
while ($pending !== []) {
    $next = [];
    $progress = false;
    foreach ($pending as [$table, $row]) {
        try {
            DB::table($table)->insert($row);
            $progress = true;
        } catch (Illuminate\Database\QueryException $exception) {
            if ($exception->getCode() !== '23503') {
                throw $exception;
            }
            $next[] = [$table, $row];
        }
    }
    if (! $progress) {
        throw new RuntimeException('The seed rows have a foreign key that no table provides.');
    }
    $pending = $next;
}

/**
 * A source server whose SSH validation is scripted, so the prechecks do not
 * reach the network.
 */
class E20dServer extends Server
{
    protected $table = 'servers';

    public function getForeignKey()
    {
        return 'server_id';
    }

    public array $e20dConnection = ["uptime" => true, "error" => null];

    public function validateConnection(bool $justCheckingNewKey = false)
    {
        return $this->e20dConnection;
    }
}

/** The bundle that the stubbed exporter returns. */
$bundleTemplate = [
    'schema_version' => 1,
    'export_id' => 'e20dexport00000000001',
    'warnings' => ['The source warning.'],
    'post_transfer_checklist' => [
        'Point the DNS records at {target_url}.',
        'Point the DNS records at {target_url}.',
    ],
    'server' => [
        'uuid' => 'e20dserver000000000001',
    ],
];

/** A claimer that records its calls and returns a fixed result. */
function e20dClaimer(array $result, ?string $failure = null): ServerTransferClaimer
{
    return new class($result, $failure) extends ServerTransferClaimer
    {
        public array $calls = [];

        public function __construct(private array $result, private ?string $failure) {}

        public function markTransferred(Server $server, ?string $exportId = null, ?string $targetInstanceUrl = null, bool $fromOwnerMarker = false): array
        {
            $this->calls[] = ['server' => $server->uuid, 'export_id' => $exportId, 'target_instance_url' => $targetInstanceUrl, 'from_owner_marker' => $fromOwnerMarker];
            if ($this->failure !== null) {
                throw new RuntimeException($this->failure);
            }

            return $this->result;
        }
    };
}

/** A migrator with a stubbed exporter and claimer. */
function e20dMigrator(array $bundle, ServerTransferClaimer $claimer): ServerTransferMigrator
{
    $exporter = new class($bundle) extends ServerTransferExporter
    {
        public function __construct(private array $bundle) {}

        public function export(Server $server, bool $includeSensitive = true): array
        {
            return $this->bundle;
        }
    };

    return new ServerTransferMigrator($exporter, $claimer);
}

/** Record a request/response pair in the shape the Go test compares. */
function e20dHttpTranscript(int $offset = 0): array
{
    return array_map(function (array $pair): array {
        [$request, $response] = $pair;
        assert($request instanceof ClientRequest);
        $body = $request->body();
        $decoded = $body === '' ? null : json_decode($body, true);
        $headers = [];
        foreach (['Authorization', 'Accept', 'Content-Type'] as $name) {
            $value = $request->header($name);
            if ($value !== []) {
                $headers[$name] = $value[0];
            }
        }

        return [
            'method' => $request->method(),
            'url' => $request->url(),
            'headers' => $headers,
            'body' => $decoded,
            'status' => $response->status(),
            'response_body' => $response->body(),
        ];
    }, array_slice(Http::recorded()->all(), $offset));
}

/** The migration state that a scenario leaves on the source server. */
function e20dMigration(): ?array
{
    $server = Server::query()->findOrFail(1);

    return data_get($server->server_metadata, 'migration');
}

/** The transfer state that a scenario leaves on the source server. */
function e20dTransfer(): ?array
{
    $server = Server::query()->findOrFail(1);

    return data_get($server->server_metadata, 'transfer');
}

/** Reset the metadata of the source server before a scenario. */
function e20dReset(?array $metadata = null): void
{
    DB::table('servers')->where('id', 1)->update(['server_metadata' => $metadata === null ? null : json_encode($metadata)]);
}

/** Run a scenario and keep its outcome. */
function e20dScenario(string $name, callable $run): array
{
    e20dReset();
    Queue::fake();
    Sleep::fake();
    $GLOBALS['e20dHttpHandler'] = null;
    $offset = Http::recorded()->count();
    $result = $run();
    $outcome = [
        'name' => $name,
        'error' => null,
        'result' => null,
        'dispatched' => null,
        'http' => e20dHttpTranscript($offset),
        'migration' => e20dMigration(),
        'transfer' => e20dTransfer(),
        'claimer_calls' => $result['claimer']->calls ?? [],
    ];
    if (array_key_exists('error', $result)) {
        $outcome['error'] = $result['error'];
    }
    if (array_key_exists('result', $result)) {
        $outcome['result'] = $result['result'];
    }
    if (array_key_exists('dispatched', $result)) {
        $outcome['dispatched'] = $result['dispatched'];
    }

    return $outcome;
}

/** Run one callable and keep the exception message. */
function e20dCatch(callable $run): array
{
    try {
        return ['result' => $run()];
    } catch (Throwable $exception) {
        return ['error' => $exception->getMessage()];
    }
}

$scenarios = [];

// A successful precheck pass queues the job and leaves the running state.
$scenarios[] = e20dScenario('start-success', function () use ($targetUrl, $targetToken) {
    $targetCheck = [
        'message' => 'This instance can import the server.',
        'checks' => [
            ['label' => 'the transfer bundle version is supported', 'ok' => true, 'message' => null],
            ['label' => 'this instance can reach the server at 203.0.113.10:22', 'ok' => true, 'message' => null],
        ],
        'missing_system_sources' => ['github' => ['e20dgithubapp000000001'], 'gitlab' => []],
    ];
    $GLOBALS['e20dHttpHandler'] = fn ($request) => Http::response($targetCheck, 200);
    $server = E20dServer::query()->findOrFail(1);
    $claimer = e20dClaimer(['server_uuid' => $server->uuid, 'claim' => [], 'message' => 'claimed']);
    $migrator = e20dMigrator([], $claimer);
    $outcome = e20dCatch(fn () => $migrator->start($server, $targetUrl, $targetToken));
    $pushed = Queue::pushed(MigrateServerToInstanceJob::class);
    $job = $pushed->first();

    return [
        ...$outcome,
        'claimer' => $claimer,
        'dispatched' => $job === null ? null : [
            'class' => $job::class,
            'queue' => $job->queue,
            'server_id' => $job->server->id,
            'target_url' => $job->targetUrl,
            'target_token' => $job->targetToken,
        ],
    ];
});

// A token that the target refuses fails the transfer before it starts.
$scenarios[] = e20dScenario('start-rejected-token', function () use ($targetUrl, $targetToken) {
    $GLOBALS['e20dHttpHandler'] = fn ($request) => Http::response(['message' => 'Unauthenticated.'], 401);
    $server = E20dServer::query()->findOrFail(1);
    $claimer = e20dClaimer(['server_uuid' => $server->uuid]);
    $migrator = e20dMigrator([], $claimer);

    return [...e20dCatch(fn () => $migrator->start($server, $targetUrl, $targetToken)), 'claimer' => $claimer];
});

// A completed import and claim, recorded by the job.
$scenarios[] = e20dScenario('migrate-succeeded', function () use ($bundleTemplate, $targetUrl, $targetToken) {
    $GLOBALS['e20dHttpHandler'] = fn ($request) => Http::response([
        'claimed' => true,
        'warnings' => ['The target warning.', 'The source warning.'],
        'checklist' => ['Target step for https://coolify-b.test.'],
        'server_url' => 'https://coolify-b.test/servers/e20dserver000000000001',
        'claim' => ['claim_id' => 'e20dclaim00000000000001', 'token' => 'secret-claim-token', 'instance_url' => 'https://coolify-b.test'],
    ], 201);
    $server = Server::query()->findOrFail(1);
    $claimer = e20dClaimer(['server_uuid' => $server->uuid, 'claim' => ['claim_id' => 'e20dclaim00000000000001'], 'message' => 'Server transferred.']);
    $migrator = e20dMigrator($bundleTemplate, $claimer);
    $outcome = e20dCatch(function () use ($migrator, $server, $targetUrl, $targetToken) {
        (new MigrateServerToInstanceJob($server, $targetUrl, $targetToken))->handle($migrator);

        return 'handled';
    });

    return [...$outcome, 'claimer' => $claimer];
});

// The import request times out, but the target status confirms the claim.
$scenarios[] = e20dScenario('migrate-status-recovers', function () use ($bundleTemplate, $targetUrl, $targetToken) {
    $GLOBALS['e20dHttpHandler'] = function ($request) {
        if (str_ends_with($request->url(), '/api/v1/servers/import')) {
            return Http::response('The gateway timed out.', 504);
        }

        return Http::response([
            'transfer' => ['export_id' => 'e20dexport00000000001', 'status' => 'claimed'],
        ], 200);
    };
    $server = Server::query()->findOrFail(1);
    $claimer = e20dClaimer(['server_uuid' => $server->uuid, 'claim' => [], 'message' => 'Server transferred.']);
    $migrator = e20dMigrator($bundleTemplate, $claimer);
    $outcome = e20dCatch(function () use ($migrator, $server, $targetUrl, $targetToken) {
        (new MigrateServerToInstanceJob($server, $targetUrl, $targetToken))->handle($migrator);

        return 'handled';
    });

    return [...$outcome, 'claimer' => $claimer];
});

// The claim after a successful import fails, so the source still manages the server.
$scenarios[] = e20dScenario('migrate-claim-fails', function () use ($bundleTemplate, $targetUrl, $targetToken) {
    $GLOBALS['e20dHttpHandler'] = fn ($request) => Http::response([
        'claimed' => true,
        'warnings' => [],
        'checklist' => [],
    ], 201);
    $server = Server::query()->findOrFail(1);
    $claimer = e20dClaimer([], 'the claim was refused');
    $migrator = e20dMigrator($bundleTemplate, $claimer);
    $outcome = e20dCatch(function () use ($migrator, $server, $targetUrl, $targetToken) {
        (new MigrateServerToInstanceJob($server, $targetUrl, $targetToken))->handle($migrator);

        return 'handled';
    });

    return [...$outcome, 'claimer' => $claimer];
});

// A worker stopped the job after the export was sent; the target says it claimed the server.
$scenarios[] = e20dScenario('stopped-claimed', function () use ($targetUrl, $targetToken) {
    e20dReset(['migration' => ['status' => 'running', 'export_id' => 'e20dexport00000000001']]);
    $GLOBALS['e20dHttpHandler'] = fn ($request) => Http::response([
        'transfer' => ['export_id' => 'e20dexport00000000001', 'status' => 'claimed'],
    ], 200);
    $server = Server::query()->findOrFail(1);
    $claimer = e20dClaimer(['server_uuid' => $server->uuid, 'claim' => [], 'message' => 'Server transferred.']);
    $migrator = e20dMigrator([], $claimer);

    return [...e20dCatch(fn () => $migrator->recordStoppedMigration($server, $targetUrl, $targetToken, 'The job timed out.')), 'claimer' => $claimer];
});

// The target does not know this export, so the source still manages the server.
$scenarios[] = e20dScenario('stopped-absent', function () use ($targetUrl, $targetToken) {
    e20dReset(['migration' => ['status' => 'running', 'export_id' => 'e20dexport00000000001']]);
    $GLOBALS['e20dHttpHandler'] = fn ($request) => Http::response([
        'transfer' => ['export_id' => 'another-export', 'status' => 'imported'],
    ], 200);
    $server = Server::query()->findOrFail(1);
    $claimer = e20dClaimer([]);
    $migrator = e20dMigrator([], $claimer);

    return [...e20dCatch(fn () => $migrator->recordStoppedMigration($server, $targetUrl, $targetToken, 'The job timed out.')), 'claimer' => $claimer];
});

// The target cannot be asked, so the result stays unknown.
$scenarios[] = e20dScenario('stopped-unreachable', function () use ($targetUrl, $targetToken) {
    e20dReset(['migration' => ['status' => 'running', 'export_id' => 'e20dexport00000000001']]);
    $GLOBALS['e20dHttpHandler'] = function () {
        throw new ConnectionException('Connection refused');
    };
    $server = Server::query()->findOrFail(1);
    $claimer = e20dClaimer([]);
    $migrator = e20dMigrator([], $claimer);

    return [...e20dCatch(fn () => $migrator->recordStoppedMigration($server, $targetUrl, $targetToken, 'The job timed out.')), 'claimer' => $claimer];
});

$fixture = [
    'app_key' => $appKey,
    'now' => $now,
    'target_url' => $targetUrl,
    'target_token' => $targetToken,
    'rows' => $seed,
    'bundle' => $bundleTemplate,
    'scenarios' => $scenarios,
];

file_put_contents(__DIR__.'/fixture.json', json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");

echo 'wrote fixture.json: '.count($scenarios)." scenarios\n";
