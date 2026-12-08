<?php

/**
 * Records what the PHP GitHub runner code sends to a server and to GitHub, so the
 * Go port (E-22) can replay it and prove the same commands and the same requests.
 *
 * Usage:
 *   php record.php /path/to/coolify/vendor/autoload.php
 *
 * It writes:
 *   container.json                    the command sets per docker mode
 *   api.json                          the GitHub API exchanges per scenario
 *   tests/Fixtures/golden/github-runners/provision.yaml          the fixture
 *   tests/Fixtures/golden/github-runners/expected/*.yaml         the transcripts
 *
 * No database is touched: the runner code reads the models in memory, and the
 * SSH transport is replaced by the same batch it would send.
 */

$autoload = $argv[1] ?? getenv('COOLIFY_VENDOR') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "pass the PHP app's vendor/autoload.php as the first argument\n");
    exit(1);
}
$base = getenv('COOLIFY_BASE_PATH') ?: dirname(__DIR__, 5);

putenv('APP_KEY=base64:'.base64_encode(str_repeat("\x07", 32)));
foreach ([
    'APP_KEY' => 'base64:'.base64_encode(str_repeat("\x07", 32)),
    'APP_ENV' => 'testing',
    'APP_DEBUG' => 'false',
    'APP_URL' => 'http://localhost',
    'CACHE_STORE' => 'array',
    'CACHE_DRIVER' => 'array',
    'SESSION_DRIVER' => 'array',
    'QUEUE_CONNECTION' => 'sync',
    'MAIL_MAILER' => 'array',
    'BROADCAST_CONNECTION' => 'log',
    'OTEL_SDK_DISABLED' => 'true',
    'SELF_HOSTED' => 'true',
] as $key => $value) {
    $_ENV[$key] = $value;
    $_SERVER[$key] = $value;
    putenv("$key=$value");
}

require $autoload;

$app = require $base.'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

config([
    'cache.default' => 'array',
    'queue.default' => 'sync',
    'constants.ssh.mux_enabled' => false,
    'constants.ssh.command_timeout' => 3600,
]);

require_once $base.'/tests/Golden/Support/GoldenDecoder.php';
require_once $base.'/tests/Golden/Support/GoldenNormalizer.php';

use App\Enums\GithubRunnerDockerMode;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Services\GithubRunner\GithubRunnerApi;
use App\Services\GithubRunner\GithubRunnerContainer;
use Illuminate\Http\Client\Request as HttpRequest;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;


function e22Dump(string $path, array $value): void
{
    @mkdir(dirname($path), 0755, true);
    file_put_contents($path, json_encode($value, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
}

function e22Server(string $user = 'root'): Server
{
    $key = (new PrivateKey)->forceFill([
        'name' => 'Runner host key',
        'private_key' => e22KeyPem(),
    ]);

    $server = (new Server)->forceFill([
        'id' => 1,
        'uuid' => 'e22server0000000000001',
        'name' => 'runner-host',
        'ip' => '203.0.113.10',
        'user' => $user,
        'port' => 22,
        'proxy' => ['type' => 'TRAEFIK'],
    ]);
    $server->setRelation('privateKey', $key);
    $server->setRelation('settings', (new ServerSetting)->forceFill([
        'id' => 1, 'server_id' => 1, 'is_reachable' => true, 'is_usable' => true,
    ]));

    return $server;
}

/** A valid RSA key, generated once and reused so the commands stay stable. */
function e22KeyPem(): string
{
    static $pem = null;
    if ($pem !== null) {
        return $pem;
    }

    $file = __DIR__.'/key.pem';
    if (is_file($file)) {
        return $pem = (string) file_get_contents($file);
    }

    $resource = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
    openssl_pkey_export($resource, $key);
    file_put_contents($file, $key);

    return $pem = $key;
}

function e22Execution(string $uuid): GithubRunnerExecution
{
    return (new GithubRunnerExecution)->forceFill([
        'id' => 1,
        'uuid' => $uuid,
        'github_app_id' => 1,
        'status' => 'provisioning',
    ]);
}

function e22Config(array $overrides = []): GithubRunnerConfig
{
    $config = (new GithubRunnerConfig)->forceFill([
        'id' => 1,
        'server_id' => 1,
        'github_app_id' => 1,
        'labels' => ['GPU', 'linux-8core'],
        'is_enabled' => true,
        'allow_pull_requests' => false,
        'max_runners' => 2,
        'docker_mode' => GithubRunnerDockerMode::Dind,
    ]);
    foreach ($overrides as $key => $value) {
        $config->forceFill([$key => $value]);
    }
    $config->setRelation('server', e22Server($overrides['server_user'] ?? 'root'));

    return $config;
}

// --- container commands ------------------------------------------------------

$containerCases = [];
foreach ([
    'dind' => ['docker_mode' => GithubRunnerDockerMode::Dind, 'cpu_limit' => '2', 'memory_limit' => '4g'],
    'sysbox' => ['docker_mode' => GithubRunnerDockerMode::Sysbox, 'cpu_limit' => '2', 'memory_limit' => '4g'],
    'none' => ['docker_mode' => GithubRunnerDockerMode::None],
    'none-pull-requests' => ['docker_mode' => GithubRunnerDockerMode::None, 'allow_pull_requests' => true],
    'custom-image' => ['docker_mode' => GithubRunnerDockerMode::Dind, 'cpu_limit' => '2', 'memory_limit' => '4g', 'runner_image' => 'ghcr.io/acme/runner:1.0'],
    'non-root' => ['docker_mode' => GithubRunnerDockerMode::Dind, 'cpu_limit' => '2', 'memory_limit' => '4g', 'server_user' => 'ubuntu'],
] as $name => $overrides) {
    $execution = e22Execution('abc123');
    $config = e22Config($overrides);
    $container = new GithubRunnerContainer($execution, $config);

    $containerCases[$name] = [
        'execution_uuid' => 'abc123',
        'docker_mode' => $config->docker_mode->value,
        'allow_pull_requests' => (bool) $config->allow_pull_requests,
        'runner_image' => $config->runner_image,
        'cpu_limit' => $config->cpu_limit,
        'memory_limit' => $config->memory_limit,
        'user' => $config->server->user,
        'name' => $container->name(),
        'dind_name' => $container->dindName(),
        'uses_dind' => $container->usesDind(),
        'prepare' => $container->prepareCommands(),
        'docker_ready' => $container->dockerReadyCommand(),
        'start' => $container->startCommands('SECRET-JIT'),
        'cleanup' => GithubRunnerContainer::cleanupCommands('abc123'),
        'list' => GithubRunnerContainer::listCommand(),
        'hook' => GithubRunnerContainer::pullRequestHookScript(),
        'hook_sudo_commands' => parseCommandsByLineForSudo(collect($container->startCommands('SECRET-JIT')), e22Server($config->server->user)),
    ];
}

e22Dump(__DIR__.'/container.json', $containerCases);

// --- GitHub API --------------------------------------------------------------

function e22App(?int $runnerGroupId = null): GithubApp
{
    $key = (new PrivateKey)->forceFill(['name' => 'App key', 'private_key' => e22KeyPem()]);

    $app = (new GithubApp)->forceFill([
        'id' => 1,
        'uuid' => 'e22app0000000000000001',
        'name' => 'Acme Runner',
        'organization' => 'acme',
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'app_id' => 123,
        'installation_id' => 456,
        'private_key_id' => 1,
        'runner_group_id' => $runnerGroupId,
    ]);
    $app->setRelation('privateKey', $key);

    return $app;
}

$GLOBALS['e22Queue'] = [];
$GLOBALS['e22Exchanges'] = [];

Http::fake(function (HttpRequest $request) {
    $expected = array_shift($GLOBALS['e22Queue']);
    if ($expected === null) {
        throw new RuntimeException('Unexpected HTTP request: '.$request->method().' '.$request->url());
    }
    $GLOBALS['e22Exchanges'][] = [
        'method' => $request->method(),
        'url' => $request->url(),
        'body' => $request->body(),
        'status' => $expected['status'],
        'response_body' => is_string($expected['body']) ? $expected['body'] : json_encode($expected['body']),
    ];

    return Http::response($expected['body'], $expected['status'], ['Content-Type' => 'application/json']);
});
Http::preventStrayRequests();

function e22ApiCase(string $name, array $responses, callable $call): array
{
    $GLOBALS['e22Queue'] = $responses;
    $GLOBALS['e22Exchanges'] = [];

    $result = null;
    $error = null;
    try {
        $result = $call();
    } catch (Throwable $exception) {
        $error = get_class($exception).': '.$exception->getMessage();
    }
    if ($GLOBALS['e22Queue'] !== []) {
        throw new RuntimeException("Case {$name} did not send ".count($GLOBALS['e22Queue']).' recorded responses: '.json_encode($result));
    }

    return [
        'name' => $name,
        'exchanges' => $GLOBALS['e22Exchanges'],
        'result' => $result,
        'error' => $error,
    ];
}

$apiCases = [];

$apiCases[] = e22ApiCase('ensureGroupCreates', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 201, 'body' => ['id' => 7, 'default' => false]],
], fn () => (new GithubRunnerApi(e22App()))->ensureRunnerGroup());

$apiCases[] = e22ApiCase('ensureGroupReuses', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 200, 'body' => ['id' => 7, 'default' => true]],
], fn () => (new GithubRunnerApi(e22App(7)))->ensureRunnerGroup());

$apiCases[] = e22ApiCase('ensureGroupRecreatesAfter404', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 404, 'body' => ['message' => 'Not Found']],
    ['status' => 201, 'body' => ['id' => 9, 'default' => false]],
], fn () => (new GithubRunnerApi(e22App(7)))->ensureRunnerGroup());

$apiCases[] = e22ApiCase('ensureGroupReadFails', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 500, 'body' => ['message' => 'Server Error']],
], fn () => (new GithubRunnerApi(e22App(7)))->ensureRunnerGroup());

$apiCases[] = e22ApiCase('ensureGroupCreateFails', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 422, 'body' => ['message' => 'Runner group name already exists']],
], fn () => (new GithubRunnerApi(e22App()))->ensureRunnerGroup());

$apiCases[] = e22ApiCase('generateJitConfig', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 201, 'body' => ['runner' => ['id' => 42], 'encoded_jit_config' => 'jit-config']],
], fn () => (new GithubRunnerApi(e22App(7)))->generateJitConfig('coolify-runner-abc123', ['self-hosted', 'linux', 'gpu'], 7));

$apiCases[] = e22ApiCase('generateJitConfigFails', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 403, 'body' => ['message' => 'Resource not accessible by integration']],
], fn () => (new GithubRunnerApi(e22App(7)))->generateJitConfig('coolify-runner-abc123', ['self-hosted', 'linux', 'gpu'], 7));

$apiCases[] = e22ApiCase('workflowRunEvent', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 200, 'body' => ['event' => 'pull_request']],
], fn () => (new GithubRunnerApi(e22App()))->workflowRunEvent('acme/web', 99));

$apiCases[] = e22ApiCase('cancelUnfinishedRun', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 200, 'body' => ['status' => 'in_progress', 'run_id' => 99]],
    ['status' => 202, 'body' => ['message' => 'Accepted']],
], fn () => (new GithubRunnerApi(e22App()))->cancelUnfinishedWorkflowRun('acme/web', 41234));

$apiCases[] = e22ApiCase('cancelCompletedRun', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 200, 'body' => ['status' => 'completed', 'run_id' => 99]],
], fn () => (new GithubRunnerApi(e22App()))->cancelUnfinishedWorkflowRun('acme/web', 41234));

$apiCases[] = e22ApiCase('cancelMissingRun', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 404, 'body' => ['message' => 'Not Found']],
], fn () => (new GithubRunnerApi(e22App()))->cancelUnfinishedWorkflowRun('acme/web', 41234));

$apiCases[] = e22ApiCase('cancelAlreadyEnded', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 200, 'body' => ['status' => 'queued', 'run_id' => 99]],
    ['status' => 409, 'body' => ['message' => 'Conflict']],
], fn () => (new GithubRunnerApi(e22App()))->cancelUnfinishedWorkflowRun('acme/web', 41234));

$apiCases[] = e22ApiCase('cancelWithoutPermission', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 200, 'body' => ['status' => 'in_progress', 'run_id' => 99]],
    ['status' => 403, 'body' => ['message' => 'Resource not accessible by integration']],
], fn () => (new GithubRunnerApi(e22App()))->cancelUnfinishedWorkflowRun('acme/web', 41234));

$apiCases[] = e22ApiCase('deleteRunner', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 204, 'body' => ''],
], fn () => (new GithubRunnerApi(e22App()))->deleteRunner(42));

$apiCases[] = e22ApiCase('deleteMissingRunner', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 404, 'body' => ['message' => 'Not Found']],
], fn () => (new GithubRunnerApi(e22App()))->deleteRunner(42));

$apiCases[] = e22ApiCase('deleteRunnerFails', [
    ['status' => 201, 'body' => ['token' => 'ghs-token']],
    ['status' => 500, 'body' => ['message' => 'Server Error']],
], fn () => (new GithubRunnerApi(e22App()))->deleteRunner(42));

e22Dump(__DIR__.'/api.json', $apiCases);

// --- golden transcripts ------------------------------------------------------

$goldenRoot = dirname(__DIR__, 5).'/tests/Fixtures/golden/github-runners';

$goldenVariants = [
    'none' => ['github_runner' => ['config' => ['docker_mode' => 'none']]],
    'sysbox' => ['github_runner' => ['config' => ['docker_mode' => 'sysbox']]],
    'pull-requests' => ['github_runner' => ['config' => ['docker_mode' => 'none', 'allow_pull_requests' => true]]],
];

/**
 * The fixture of a provisioning case: what the harness would create in the
 * database, in API field names, plus the scripted GitHub answers.
 */
function e22GoldenFixture(array $variants): array
{
    return [
        'operation' => 'github-runner.provision',
        'now' => '2026-12-07T19:00:00Z',
        'server' => ['uuid' => 'e22server0000000000001', 'name' => 'runner-host', 'ip' => '203.0.113.10', 'user' => 'root', 'port' => 22],
        'github_runner' => [
            'execution_uuid' => 'e22exec000000000000001',
            'config' => ['docker_mode' => 'dind', 'allow_pull_requests' => false, 'cpu_limit' => '2', 'memory_limit' => '4g', 'labels' => ['GPU', 'linux-8core']],
        ],
        'github_app' => ['name' => 'Acme Runner', 'api_url' => 'https://api.github.com', 'organization' => 'acme', 'app_id' => 123, 'installation_id' => 456, 'runner_group_id' => 7],
        'http_replies' => [
            ['match' => 'POST https://api.github.com/app/installations/456/access_tokens', 'status' => 201, 'body' => '{"token":"ghs-token"}'],
            ['match' => 'POST https://api.github.com/orgs/acme/actions/runners/generate-jitconfig', 'status' => 201, 'body' => '{"runner":{"id":42},"encoded_jit_config":"SECRET-JIT"}'],
        ],
        'variants' => $variants,
    ];
}

/**
 * Runs one provisioning flow through the real code and returns the golden
 * document: the batch scripts the server receives and the HTTP calls to GitHub.
 */
function e22Golden(array $fixture): array
{
    $server = e22Server($fixture['server']['user']);
    $execution = e22Execution($fixture['github_runner']['execution_uuid']);
    $config = e22Config([
        'docker_mode' => GithubRunnerDockerMode::from($fixture['github_runner']['config']['docker_mode']),
        'allow_pull_requests' => $fixture['github_runner']['config']['allow_pull_requests'],
        'cpu_limit' => $fixture['github_runner']['config']['cpu_limit'],
        'memory_limit' => $fixture['github_runner']['config']['memory_limit'],
        'server_user' => $fixture['server']['user'],
    ]);
    $container = new GithubRunnerContainer($execution, $config);

    $scripts = [e22Batch($container->prepareCommands(), $server)];
    if ($container->usesDind()) {
        $scripts[] = e22Batch([$container->dockerReadyCommand()], $server);
    }

    $GLOBALS['e22Queue'] = $fixture['http_replies'];
    $GLOBALS['e22Exchanges'] = [];

    $error = null;
    try {
        $api = new GithubRunnerApi(e22App($fixture['github_app']['runner_group_id']));
        $runner = $api->generateJitConfig($container->name(), $config->registeredLabels(), $fixture['github_app']['runner_group_id']);
        $scripts[] = e22Batch($container->startCommands($runner['encoded_jit_config']), $server);
    } catch (Throwable $exception) {
        $error = class_basename($exception).': '.$exception->getMessage();
    }

    $files = [];
    $calls = [];
    foreach ($scripts as $script) {
        $calls[] = ['via' => 'batch', 'host' => $server->name, 'script' => GoldenDecoder::decodeScript($script, $server->name, $files)];
    }
    $transcript = GoldenNormalizer::normalize(['calls' => $calls, 'files' => $files], []);

    $http = array_map(fn (array $request) => array_filter([
        'method' => $request['method'],
        'url' => $request['url'],
        'body' => $request['body'],
    ], fn ($value) => $value !== ''), $GLOBALS['e22Exchanges']);

    return [
        'operation' => 'github-runner.provision',
        'calls' => $transcript['calls'],
        'files' => $transcript['files'],
        'http' => $http,
        'error' => $error,
    ];
}

/**
 * instant_remote_process() sends one command list as one batch: the sudo lines of
 * a non-root server, joined with a newline, on stdin. The SSH transport itself is
 * P-01's gate; this records what reaches the server.
 */
function e22Batch(array $commands, Server $server): string
{
    $lines = $server->isNonRoot() ? parseCommandsByLineForSudo(collect($commands), $server) : $commands;

    return implode("\n", $lines);
}

$fixture = e22GoldenFixture($goldenVariants);
$yamlFlags = Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE | Yaml::DUMP_COMPACT_NESTED_MAPPING;
@mkdir($goldenRoot.'/expected', 0755, true);
file_put_contents($goldenRoot.'/provision.yaml', Yaml::dump($fixture, 12, 2, $yamlFlags));

file_put_contents($goldenRoot.'/expected/provision.yaml', Yaml::dump(e22Golden($fixture), 12, 2, $yamlFlags));
foreach ($goldenVariants as $variant => $overrides) {
    $caseFixture = array_replace_recursive($fixture, $overrides);
    file_put_contents($goldenRoot."/expected/provision-{$variant}.yaml", Yaml::dump(e22Golden($caseFixture), 12, 2, $yamlFlags));
}

echo "wrote container.json, api.json, the fixture and the golden transcripts\n";
