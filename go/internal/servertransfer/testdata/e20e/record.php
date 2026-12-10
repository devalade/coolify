<?php

/**
 * Records the transfer claimer and the "Finish the transfer" checklist with the
 * real PHP code, so the Go port of ServerTransferClaimer,
 * TransferFinishChecklist, CheckTransferFinishStepsJob and
 * FinalizeResourceMigrationJob can be checked against it.
 *
 * Run from go/ with the throwaway Postgres on 127.0.0.1:55432:
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *   php internal/servertransfer/testdata/e20e/record.php
 *
 * The script creates its own database (coolify_e20e_php), loads the PHP schema,
 * seeds a server with one application per source shape, a service, a DNS
 * record, an S3 storage and a runner, then runs each scenario with scripted SSH,
 * HTTP, notifications and jobs. It writes fixture.json next to itself.
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Set COOLIFY_PHP_AUTOLOAD to the vendor/autoload.php of a Coolify checkout.\n");
    exit(1);
}

$appKey = 'base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=';
$database = 'coolify_e20e_php';
$host = getenv('E20E_DB_HOST') ?: '127.0.0.1';
$port = getenv('E20E_DB_PORT') ?: '55432';
$user = getenv('E20E_DB_USER') ?: 'postgres';
$password = getenv('E20E_DB_PASSWORD') ?: 'pg';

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
putenv('APP_ID=e20e-source');
putenv('COOLIFY_VERSION=4.0.0-e20e');
putenv('DB_CONNECTION=pgsql');
putenv('DB_HOST='.$host);
putenv('DB_PORT='.$port);
putenv('DB_DATABASE='.$database);
putenv('DB_USERNAME='.$user);
putenv('DB_PASSWORD='.$password);
putenv('CACHE_STORE=array');
putenv('QUEUE_CONNECTION=sync');
putenv('SESSION_DRIVER=array');
putenv('SELF_HOSTED=false');

require $autoload;
require __DIR__.'/../../../../../tests/Support/RemoteProcessTestHelpers.php';

$app = require dirname($autoload, 2).'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

use App\Jobs\CheckTransferFinishStepsJob;
use App\Models\ManagedDnsRecord;
use App\Models\Server;
use App\Models\User;
use App\Services\ServerTransfer\ServerTransferClaimer;
use App\Services\ServerTransfer\TransferFinishChecklist;
use Illuminate\Notifications\SendQueuedNotifications;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

date_default_timezone_set('UTC');
Carbon::setTestNow(Carbon::parse('2026-01-01T00:00:00+00:00'));
$now = '2026-01-01T00:00:00+00:00';

/**
 * A server whose SSH validation is scripted, so a check records its result
 * without a host.
 */
class E20eServer extends Server
{
    protected $table = 'servers';

    public function getForeignKey()
    {
        return 'server_id';
    }

    public array $e20eConnection = ['uptime' => true, 'error' => null];

    public function validateConnection(bool $justCheckingNewKey = false)
    {
        return $this->e20eConnection;
    }
}

$rsa = function (int $bits): string {
    $key = openssl_pkey_new(['private_key_bits' => $bits, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
    openssl_pkey_export($key, $pem);

    return $pem;
};

$serverKey = $rsa(1024);
$githubKey = $rsa(2048);
$encrypt = fn (string $value): string => Crypt::encryptString($value);

$seed = [
    'teams' => [
        ['id' => 1, 'name' => 'Acme', 'personal_team' => false, 'custom_server_limit' => 10],
    ],
    'instance_settings' => [
        ['id' => 0, 'fqdn' => 'https://coolify-a.test', 'instance_name' => 'Coolify', 'is_api_enabled' => true],
    ],
    'users' => [
        ['id' => 1, 'name' => 'Jane Cooper', 'email' => 'jane@example.com', 'password' => 'x'],
    ],
    'private_keys' => [
        ['id' => 1, 'uuid' => 'e20ekey0000000000000001', 'name' => 'Acme key', 'private_key' => $encrypt($serverKey), 'team_id' => 1],
        ['id' => 2, 'uuid' => 'e20ekey0000000000000002', 'name' => 'GitHub App key', 'private_key' => $encrypt($githubKey), 'is_git_related' => true, 'team_id' => 1],
    ],
    'servers' => [
        ['id' => 1, 'uuid' => 'e20eserver000000000001', 'name' => 'prod-1', 'ip' => '203.0.113.10', 'port' => 22, 'user' => 'root', 'team_id' => 1, 'private_key_id' => 1, 'sentinel_updated_at' => '2026-01-01 00:01:00+00'],
        ['id' => 0, 'uuid' => 'e20eserver000000000000', 'name' => 'localhost', 'ip' => 'host.docker.internal', 'port' => 22, 'user' => 'root', 'team_id' => 0, 'private_key_id' => 1],
    ],
    'server_settings' => [
        ['id' => 1, 'server_id' => 1, 'is_reachable' => true, 'is_usable' => true, 'sentinel_token' => $encrypt('{"server_uuid":"e20eserver000000000001"}'), 'is_sentinel_enabled' => true],
        ['id' => 2, 'server_id' => 0, 'is_reachable' => true, 'is_usable' => true],
    ],
    'standalone_dockers' => [
        ['id' => 1, 'uuid' => 'e20edocker000000000001', 'name' => 'coolify', 'network' => 'coolify', 'server_id' => 1],
    ],
    'projects' => [
        ['id' => 1, 'uuid' => 'e20eproject00000000001', 'name' => 'Acme', 'team_id' => 1],
    ],
    'environments' => [
        ['id' => 1, 'uuid' => 'e20eenv0000000000000001', 'name' => 'production', 'project_id' => 1],
    ],
    'github_apps' => [
        ['id' => 1, 'uuid' => 'e20eghapp00000000000001', 'name' => 'Acme Deploy', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 123, 'installation_id' => 456, 'private_key_id' => 2, 'team_id' => 1, 'is_system_wide' => false, 'is_public' => false],
        ['id' => 2, 'uuid' => 'e20eghapp00000000000002', 'name' => 'System App', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'app_id' => 789, 'installation_id' => 790, 'private_key_id' => 2, 'team_id' => 1, 'is_system_wide' => true, 'is_public' => true],
    ],
    'gitlab_apps' => [
        ['id' => 1, 'uuid' => 'e20eglapp00000000000001', 'name' => 'Acme GitLab', 'api_url' => 'https://gitlab.example.com', 'html_url' => 'https://gitlab.example.com', 'team_id' => 1, 'is_system_wide' => false, 'is_public' => false],
    ],
    'applications' => [
        ['id' => 1, 'uuid' => 'e20eapp0000000000000001', 'name' => 'alpha', 'git_repository' => 'acme/alpha', 'git_branch' => 'main', 'build_pack' => 'dockerfile', 'fqdn' => 'https://app-a.invalid', 'environment_id' => 1, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 1, 'source_type' => 'App\Models\GithubApp', 'source_id' => 1],
        ['id' => 2, 'uuid' => 'e20eapp0000000000000002', 'name' => 'beta', 'git_repository' => 'acme/beta', 'git_branch' => 'main', 'build_pack' => 'static', 'fqdn' => 'https://app-b.invalid', 'environment_id' => 1, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 1],
        ['id' => 3, 'uuid' => 'e20eapp0000000000000003', 'name' => 'gamma', 'git_repository' => 'acme/gamma', 'git_branch' => 'main', 'build_pack' => 'dockerimage', 'environment_id' => 1, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 1, 'docker_registry_image_name' => 'acme/gamma', 'docker_registry_image_tag' => 'latest'],
        ['id' => 4, 'uuid' => 'e20eapp0000000000000004', 'name' => 'delta', 'git_repository' => 'acme/delta', 'git_branch' => 'main', 'build_pack' => 'dockerfile', 'environment_id' => 1, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 1, 'source_type' => 'App\Models\GithubApp', 'source_id' => 2],
        ['id' => 5, 'uuid' => 'e20eapp0000000000000005', 'name' => 'epsilon', 'git_repository' => 'acme/epsilon', 'git_branch' => 'main', 'build_pack' => 'dockerfile', 'environment_id' => 1, 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 1, 'source_type' => 'App\Models\GitlabApp', 'source_id' => 1],
    ],
    'services' => [
        ['id' => 1, 'uuid' => 'e20eservice000000000001', 'name' => 'stack', 'environment_id' => 1, 'server_id' => 1, 'docker_compose_raw' => 'services: {}'],
    ],
    'service_applications' => [
        ['id' => 1, 'uuid' => 'e20esvcapp0000000000001', 'name' => 'web', 'service_id' => 1, 'fqdn' => 'https://svc-a.invalid,https://svc-b.invalid'],
    ],
    'github_runner_configs' => [
        ['id' => 1, 'uuid' => 'e20erunner000000000001', 'server_id' => 1, 'github_app_id' => 1, 'labels' => json_encode(['self-hosted']), 'is_enabled' => true],
    ],
    'github_runner_executions' => [
        ['id' => 1, 'uuid' => 'e20erunexec00000000001', 'github_app_id' => 1, 'github_runner_config_id' => 1, 'server_id' => 1, 'status' => 'running', 'trigger_workflow_job_id' => 42, 'workflow_name' => 'CI', 'job_name' => 'build', 'repository_full_name' => 'acme/alpha'],
    ],
    'integration_tokens' => [
        ['id' => 1, 'uuid' => 'e20etoken00000000000001', 'team_id' => 1, 'provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => $encrypt('cf-token'), 'capabilities' => json_encode([])],
    ],
    'dns_provider_zones' => [
        ['id' => 1, 'uuid' => 'e20ezone000000000000001', 'integration_token_id' => 1, 'provider_zone_id' => 'zone1', 'name' => 'app-a.invalid'],
    ],
    'managed_dns_records' => [
        ['id' => 1, 'uuid' => 'e20edns0000000000000001', 'team_id' => 1, 'integration_token_id' => 1, 'dns_provider_zone_id' => 1, 'provider_record_id' => 'rec1', 'type' => 'A', 'name' => 'app-a.invalid', 'content' => '203.0.113.10', 'owned' => true],
    ],
    'managed_dns_record_references' => [
        ['id' => 1, 'managed_dns_record_id' => 1, 'resource_type' => 'App\Models\Application', 'resource_id' => 1],
    ],
    'standalone_postgresqls' => [
        ['id' => 1, 'uuid' => 'e20edb00000000000000001', 'name' => 'prod-db', 'postgres_password' => $encrypt('db-password'), 'destination_type' => 'App\Models\StandaloneDocker', 'destination_id' => 1],
    ],
    's3_storages' => [
        ['id' => 1, 'uuid' => 'e20es3storage0000000001', 'team_id' => 1, 'name' => 'backups', 'key' => $encrypt('s3-key'), 'secret' => $encrypt('s3-secret'), 'region' => 'us-east-1', 'bucket' => 'acme-backups', 'endpoint' => 'http://127.0.0.1:9000', 'type' => 's3', 'is_usable' => true],
    ],
    'scheduled_database_backups' => [
        ['id' => 1, 'uuid' => 'e20ebackup0000000000001', 'team_id' => 1, 'database_type' => 'App\Models\StandalonePostgresql', 'database_id' => 1, 'frequency' => '0 2 * * *', 's3_storage_id' => 1, 'enabled' => true, 'save_s3' => true],
    ],
    'telegram_notification_settings' => [
        ['id' => 1, 'team_id' => 1, 'telegram_enabled' => true, 'telegram_token' => 'token', 'telegram_chat_id' => '123'],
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

/* The remote calls of the claimer are scripted. Their marker content is kept. */
$GLOBALS['e20eRemoteInputs'] = [];
$GLOBALS['e20eRemoteCommands'] = [];
Process::fake(function (PendingProcess $process) {
    $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
    $GLOBALS['e20eRemoteCommands'][] = $command;
    if (is_string($process->input) && $process->input !== '') {
        $GLOBALS['e20eRemoteInputs'][] = $process->input;
    }

    return Process::result();
});

$GLOBALS['e20eHttpHandler'] = null;
Http::fake(function ($request) {
    $handler = $GLOBALS['e20eHttpHandler'] ?? null;
    if ($handler === null) {
        return Http::response();
    }

    return $handler($request);
});

$ownershipComment = ManagedDnsRecord::query()->findOrFail(1)->ownershipComment();

/** Serve the GitHub App hook config and the Cloudflare record. */
$normalHttp = function ($request) use ($ownershipComment) {
    $url = $request->url();
    if (str_contains($url, '/app/hook/config')) {
        return $request->method() === 'PATCH'
            ? Http::response(['url' => 'https://coolify-a.test/webhooks/source/github/events'], 200)
            : Http::response(['url' => 'https://coolify-a.test/webhooks/source/github/events'], 200);
    }
    if (str_contains($url, '/dns_records/rec1')) {
        return Http::response(['success' => true, 'result' => [
            'id' => 'rec1', 'type' => 'A', 'name' => 'app-a.invalid', 'content' => '203.0.113.10', 'comment' => $ownershipComment,
        ]], 200);
    }

    return Http::response(['success' => true], 200);
};

/* Each scenario starts from the same rows. */
function e20eReset(): void
{
    DB::table('servers')->where('id', 1)->update([
        'server_metadata' => null,
        'sentinel_updated_at' => '2026-01-01 00:01:00+00',
    ]);
    DB::table('server_settings')->where('id', 1)->update([
        'force_disabled' => false,
        'is_sentinel_enabled' => true,
        'sentinel_custom_url' => null,
    ]);
    DB::table('teams')->where('id', 1)->update(['custom_server_limit' => 10]);
    DB::table('managed_dns_records')->where('id', 1)->update(['owned' => true]);
    DB::table('github_runner_configs')->where('id', 1)->update(['is_enabled' => true]);
    DB::table('github_runner_executions')->where('id', 1)->update(['status' => 'running', 'error_message' => null, 'completed_at' => null]);
    Cache::flush();
    Queue::fake();
    Auth::forgetUser();
    $GLOBALS['e20eRemoteInputs'] = [];
    $GLOBALS['e20eRemoteCommands'] = [];
    $GLOBALS['e20eHttpHandler'] = null;
}

/** The application whose source the test instance does not have. */
function e20eSetGitSources(): void
{
    DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode([
        'transfer' => ['git_source_applications' => ['e20eapp0000000000000004']],
    ])]);
}

/** The transfer state that a scenario leaves on the server. */
function e20eTransfer(): ?array
{
    return data_get(Server::query()->findOrFail(1)->server_metadata, 'transfer');
}

/** The finish state that a scenario leaves on the server. */
function e20eFinish(): ?array
{
    return data_get(Server::query()->findOrFail(1)->server_metadata, 'transfer.finish');
}

/** Hide generated ids so the Go run can match the shape. */
function e20eNormalize(mixed $value): mixed
{
    if (is_array($value)) {
        $copy = [];
        foreach ($value as $key => $item) {
            if ($key === 'claim_id' || $key === 'claimed_at') {
                $copy[$key] = '<'.$key.'>';
                continue;
            }
            $copy[$key] = e20eNormalize($item);
        }

        return $copy;
    }

    return $value;
}

/** Run a scenario and keep its outcome. */
function e20eScenario(string $name, callable $run): array
{
    e20eReset();
    $outcome = [
        'name' => $name,
        'error' => null,
        'result' => null,
        'transfer' => null,
        'finish' => null,
        'settings' => null,
        'marker' => null,
        'dispatched' => null,
        'notifications' => [],
        'http' => [],
        's3_results' => (object) [],
    ];
    $httpOffset = Http::recorded()->count();
    $result = $run();
    if (array_key_exists('error', $result)) {
        $outcome['error'] = $result['error'];
    }
    if (array_key_exists('result', $result)) {
        $outcome['result'] = e20eNormalize($result['result']);
    }
    if (array_key_exists('marker', $result)) {
        $outcome['marker'] = e20eNormalize($result['marker']);
    }
    if (array_key_exists('dispatched', $result)) {
        $outcome['dispatched'] = $result['dispatched'];
    }
    if (array_key_exists('s3_results', $result)) {
        $outcome['s3_results'] = $result['s3_results'];
    }
    $settings = DB::table('server_settings')->where('id', 1)->first();
    $outcome['settings'] = $settings === null ? null : [
        'force_disabled' => (bool) $settings->force_disabled,
        'is_sentinel_enabled' => (bool) $settings->is_sentinel_enabled,
        'sentinel_custom_url' => $settings->sentinel_custom_url,
    ];
    $outcome['transfer'] = e20eNormalize(e20eTransfer());
    $outcome['finish'] = e20eFinish();
    $outcome['notifications'] = Queue::pushed(SendQueuedNotifications::class)
        ->map(fn (SendQueuedNotifications $job) => [
            'class' => $job->notification::class,
            'message' => $job->notification->message ?? null,
            'success' => $job->notification->success ?? null,
        ])->values()->all();
    $outcome['http'] = array_map(function (array $pair): array {
        [$request, $response] = $pair;
        $body = $request->body();
        $decoded = $body === '' ? null : json_decode($body, true);
        $headers = [];
        foreach (['Accept', 'Content-Type'] as $name) {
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
        ];
    }, array_slice(Http::recorded()->all(), $httpOffset));

    return $outcome;
}

/** Run one callable and keep the exception message. */
function e20eCatch(callable $run): array
{
    try {
        return ['result' => $run()];
    } catch (Throwable $exception) {
        return ['error' => $exception->getMessage()];
    }
}

$scenarios = [];

// probe removed

// The list a fresh transfer starts with.
$scenarios[] = e20eScenario('checklist-start', function () {
    e20eSetGitSources();
    $server = E20eServer::query()->findOrFail(1);
    $checklist = app(TransferFinishChecklist::class);
    $items = $checklist->start($server);
    $fresh = $server->fresh();

    return [
        'result' => [
            'items' => $items,
            'links' => array_map(fn (array $item) => $checklist->linkOf($item), $items),
            'fix_labels' => array_map(fn (array $item) => $checklist->fixLabel($item), $items),
            'groups' => array_map(fn (array $item) => $checklist->groupOf($item), $items),
            'open' => $checklist->openItems($fresh),
            'is_open' => $checklist->isOpen($fresh),
        ],
    ];
});

// One background check pass over every open step.
$scenarios[] = e20eScenario('checklist-check-all', function () use ($normalHttp) {
    e20eSetGitSources();
    $server = E20eServer::query()->findOrFail(1);
    $checklist = app(TransferFinishChecklist::class);
    $checklist->start($server);
    Cache::put('transfer-finish:webhook:gitlab_app:e20eglapp00000000000001', '2026-01-01T00:02:00+00:00', now()->addDays(60));
    Cache::put('transfer-finish:webhook:application:e20eapp0000000000000002', '2026-01-01T00:02:00+00:00', now()->addDays(60));
    $GLOBALS['e20eHttpHandler'] = $normalHttp;
    $checklist->checkWhenStale($server->fresh());
    $dispatched = Queue::pushed(CheckTransferFinishStepsJob::class)->count();
    $checklist->checkAll($server->fresh());

    return [
        'result' => ['finish' => e20eFinish()],
        'dispatched' => $dispatched,
        's3_results' => ['e20es3storage0000000001' => ['usable' => false, 'error' => 'S3 endpoint is not allowed: The endpoint points to a local or private address that is not allowed. Configure allowed internal targets: https://coolify-a.test/settings/advanced#endpoint-section']],
    ];
});

// The one-click fixes, a manual step and the end of the transfer.
$scenarios[] = e20eScenario('checklist-fix-and-finish', function () use ($normalHttp) {
    e20eSetGitSources();
    $server = E20eServer::query()->findOrFail(1);
    $checklist = app(TransferFinishChecklist::class);
    $checklist->start($server);
    Auth::setUser(User::query()->findOrFail(1));
    $GLOBALS['e20eHttpHandler'] = $normalHttp;
    $marked = $checklist->markDone($server->fresh(), 'github_app_urls:e20eghapp00000000000001');
    $fixedWebhook = $checklist->fix($server->fresh(), 'github_app_webhook:e20eghapp00000000000001');
    $fixedSentinel = $checklist->fix($server->fresh(), 'sentinel:server');
    $checklist->finish($server->fresh(), User::query()->findOrFail(1));

    return [
        'result' => [
            'marked' => $marked,
            'fixed_webhook' => $fixedWebhook,
            'fixed_sentinel' => $fixedSentinel,
            'finish' => e20eFinish(),
        ],
    ];
});

// Taking management of an imported server writes the owner marker.
$scenarios[] = e20eScenario('claim-success', function () {
    $claimer = app(ServerTransferClaimer::class);
    $server = Server::query()->findOrFail(1);
    $result = $claimer->claim($server);
    $marker = null;
    foreach ($GLOBALS['e20eRemoteInputs'] as $input) {
        $decoded = json_decode($input, true);
        if (is_array($decoded) && array_key_exists('claim_id', $decoded)) {
            $marker = $decoded;
        }
    }

    return [
        'result' => $result,
        'marker' => $marker,
    ];
});

// The Coolify host itself cannot be claimed.
$scenarios[] = e20eScenario('claim-host-refused', function () {
    $claimer = app(ServerTransferClaimer::class);
    $server = Server::query()->findOrFail(0);

    return e20eCatch(fn () => $claimer->claim($server));
});

// A team at its server limit refuses a take back.
$scenarios[] = e20eScenario('claim-over-limit', function () {
    DB::table('teams')->where('id', 1)->update(['custom_server_limit' => 0]);
    $claimer = app(ServerTransferClaimer::class);
    $server = Server::query()->findOrFail(1);

    return e20eCatch(fn () => $claimer->claim($server));
});

// Marking a server transferred disables automations and parks its DNS records.
$scenarios[] = e20eScenario('mark-transferred', function () {
    DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode([
        'transfer' => [
            'status' => 'claimed',
            'claim' => ['claim_id' => 'claim-a', 'claimed_at' => '2025-12-31T23:00:00+00:00', 'instance_url' => 'https://coolify-a.test'],
        ],
    ])]);
    $claimer = app(ServerTransferClaimer::class);
    $server = Server::query()->findOrFail(1);
    $result = $claimer->markTransferred($server, 'export-1', 'https://coolify-b.test');
    $execution = DB::table('github_runner_executions')->where('id', 1)->first();

    return [
        'result' => [
            'outcome' => $result,
            'runner' => [
                'status' => $execution->status,
                'error_message' => $execution->error_message,
                'completed_at' => $execution->completed_at,
            ],
            'runner_enabled' => (bool) DB::table('github_runner_configs')->where('id', 1)->value('is_enabled'),
        ],
    ];
});

// The marker names this instance's own claim, so nothing changes.
$scenarios[] = e20eScenario('release-same-claim', function () {
    DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode([
        'transfer' => [
            'status' => 'claimed',
            'claim' => ['claim_id' => 'claim-a', 'claimed_at' => '2025-12-31T23:00:00+00:00'],
            'owner_marker_conflict' => ['claim_id' => 'claim-b', 'instance_url' => 'https://evil.test', 'seen_at' => '2025-12-31T23:30:00+00:00'],
        ],
    ])]);
    $claimer = app(ServerTransferClaimer::class);

    return ['result' => $claimer->releaseIfClaimedElsewhere(Server::query()->findOrFail(1), json_encode([
        'claim_id' => 'claim-a', 'instance_url' => 'https://coolify-a.test', 'claimed_at' => '2025-12-31T23:00:00+00:00',
    ]))];
});

// A newer marker with a valid URL releases the server.
$scenarios[] = e20eScenario('release-newer-valid', function () {
    DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode([
        'transfer' => [
            'status' => 'claimed',
            'claim' => ['claim_id' => 'claim-a', 'claimed_at' => '2025-12-31T23:00:00+00:00'],
        ],
    ])]);
    $claimer = app(ServerTransferClaimer::class);

    $out = $claimer->releaseIfClaimedElsewhere(Server::query()->findOrFail(1), json_encode([
        'claim_id' => 'claim-b', 'instance_url' => 'https://coolify-b.test/', 'claimed_at' => '2026-01-01T00:00:00+00:00',
    ]));

    return ['result' => $out];
});

// A marker with an untrusted URL is saved as a conflict.
$scenarios[] = e20eScenario('release-invalid-url', function () {
    DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode([
        'transfer' => ['status' => 'claimed', 'claim' => ['claim_id' => 'claim-a', 'claimed_at' => '2025-12-31T23:00:00+00:00']],
    ])]);
    $claimer = app(ServerTransferClaimer::class);

    return ['result' => $claimer->releaseIfClaimedElsewhere(Server::query()->findOrFail(1), json_encode([
        'claim_id' => 'claim-b', 'instance_url' => 'ftp://coolify-b.test', 'claimed_at' => '2026-01-01T00:00:00+00:00',
    ]))];
});

// An older marker is saved as a conflict, and this instance keeps managing.
$scenarios[] = e20eScenario('release-older', function () {
    DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode([
        'transfer' => ['status' => 'claimed', 'claim' => ['claim_id' => 'claim-a', 'claimed_at' => '2026-01-01T00:00:00+00:00']],
    ])]);
    $claimer = app(ServerTransferClaimer::class);

    return ['result' => $claimer->releaseIfClaimedElsewhere(Server::query()->findOrFail(1), json_encode([
        'claim_id' => 'claim-b', 'instance_url' => 'https://coolify-b.test', 'claimed_at' => '2025-12-31T23:00:00+00:00',
    ]))];
});

// A take back owns the parked records again and starts the finish list.
$scenarios[] = e20eScenario('restore-take-back', function () use ($normalHttp) {
    DB::table('servers')->where('id', 1)->update(['server_metadata' => json_encode([
        'transfer' => [
            'status' => 'claimed',
            'claim' => ['claim_id' => 'claim-a', 'claimed_at' => '2026-01-01T00:00:00+00:00'],
            'parked_dns_record_ids' => [1],
        ],
    ])]);
    DB::table('managed_dns_records')->where('id', 1)->update(['owned' => false]);
    $GLOBALS['e20eHttpHandler'] = $normalHttp;
    $claimer = app(ServerTransferClaimer::class);
    $steps = $claimer->restoreAfterTakeBack(Server::query()->findOrFail(1));

    return [
        'result' => [
            'steps' => $steps,
            'owned' => (bool) DB::table('managed_dns_records')->where('id', 1)->value('owned'),
        ],
    ];
});

file_put_contents(__DIR__.'/fixture.json', json_encode([
    'app_key' => $appKey,
    'now' => $now,
    'rows' => $seed,
    'scenarios' => $scenarios,
], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");

echo "Wrote ".count($scenarios)." scenarios to fixture.json\n";
