<?php

/**
 * Records the HTTP exchanges and results of the PHP secret manager services
 * into the JSON fixture the Go port replays.
 *
 * Run from the port worktree root (the vendor directory is symlinked to the
 * main checkout):
 *   php go/internal/secretmanagers/testdata/record.php
 *
 * Every scenario runs the real App\Services\{Doppler,Infisical,Vault}Service
 * against a scripted HTTP client, plus the pure ResourceSecretManager and
 * SecretManagerLink helpers, so the fixture changes only when PHP changes.
 */

declare(strict_types=1);

$root = getenv('COOLIFY_PHP_ROOT') ?: dirname(__DIR__, 4);
$vendor = getenv('COOLIFY_PHP_VENDOR') ?: $root.'/vendor/autoload.php';

require $vendor;

$app = require $root.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

config([
    'app.key' => 'base64:'.base64_encode('x03secretmanager0123456789abcdef'),
    'app.url' => 'https://coolify.example.com',
    'database.default' => 'sqlite',
    'database.connections.sqlite.database' => ':memory:',
    'cache.default' => 'array',
    'logging.default' => 'stderr',
]);

use App\Models\IntegrationToken;
use App\Models\SecretManagerLink;
use App\Rules\SafeWebhookUrl;
use App\Services\DopplerService;
use App\Services\InfisicalService;
use App\Services\SecretManagers\ResourceSecretManager;
use App\Services\VaultService;
use Illuminate\Support\Facades\Http;

// The services validate their base URL with SafeExternalUrl, which resolves the
// host. Answer from a fixed public address so the fixture never queries DNS.
SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => ['93.184.216.34']);

$dir = __DIR__.'/x03';
if (! is_dir($dir)) {
    mkdir($dir, 0775, true);
}

function x03Write(string $name, mixed $value): void
{
    global $dir;

    $json = json_encode($value, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    file_put_contents($dir.'/'.$name, $json."\n");
    fwrite(STDERR, "wrote {$name}\n");
}

/** Request headers the port must reproduce; transport noise is dropped. */
function x03RequestHeaders(array $headers): array|object
{
    $dropped = ['user-agent', 'host', 'content-length', 'accept-encoding', 'connection'];

    $kept = [];
    foreach ($headers as $name => $values) {
        if (in_array(strtolower($name), $dropped, true)) {
            continue;
        }
        $kept[strtolower($name)] = is_array($values) ? end($values) : $values;
    }
    ksort($kept);

    return $kept === [] ? new stdClass : $kept;
}

/**
 * Runs $call against a scripted HTTP client and returns the recorded exchanges
 * and the result. Every queued response must be used.
 */
function x03Record(string $name, array $responses, callable $call): array
{
    $GLOBALS['x03Responses'] = $responses;
    $GLOBALS['x03Exchanges'] = [];

    $want = null;
    $error = null;
    try {
        $want = $call();
    } catch (Throwable $exception) {
        $error = $exception->getMessage();
    }

    $exchanges = $GLOBALS['x03Exchanges'];

    if (count($exchanges) !== count($responses)) {
        throw new RuntimeException("{$name}: used ".count($exchanges).' of '.count($responses).' queued responses');
    }

    return [
        'name' => $name,
        'exchanges' => $exchanges,
        'want' => $want,
        'error' => $error,
    ];
}

function x03InstallFake(): void
{
    $GLOBALS['x03Responses'] = [];
    $GLOBALS['x03Exchanges'] = [];

    Http::fake(function ($request) {
        $exchanges = $GLOBALS['x03Exchanges'];
        $spec = $GLOBALS['x03Responses'][count($exchanges)] ?? null;

        if ($spec === null) {
            throw new RuntimeException("unexpected request: {$request->method()} {$request->url()}");
        }

        $GLOBALS['x03Exchanges'][] = [
            'method' => $request->method(),
            'url' => $request->url(),
            'headers' => x03RequestHeaders($request->headers()),
            'body' => $request->body(),
            'status' => $spec['status'] ?? 200,
            'response_headers' => $spec['headers'] ?? [],
            'response_body' => $spec['body'] ?? '',
        ];

        return Http::response($spec['body'] ?? '', $spec['status'] ?? 200, $spec['headers'] ?? []);
    });
}

function x03Json(array $headers = []): array
{
    return ['Content-Type' => 'application/json'] + $headers;
}

x03InstallFake();

$fixture = ['scenarios' => []];

// ---------------------------------------------------------------------------
// Doppler
// ---------------------------------------------------------------------------

$fixture['scenarios'][] = ['kind' => 'doppler_validate'] + x03Record(
    'doppler_validate_ok',
    [['body' => '{"name":"acme"}', 'headers' => x03Json()]],
    fn (): bool => (new DopplerService('dp.st.recorded'))->validate()
);

$fixture['scenarios'][] = ['kind' => 'doppler_validate'] + x03Record(
    'doppler_validate_rejected',
    [['body' => '{"messages":["Invalid token"]}', 'status' => 401, 'headers' => x03Json()]],
    fn (): bool => (new DopplerService('dp.st.recorded'))->validate()
);

$fixture['scenarios'][] = ['kind' => 'doppler_fetch'] + x03Record(
    'doppler_fetch_service_token',
    [[
        'body' => '{"FOO":"bar","NUM":42,"FLAG":true,"MISSING":null,"OBJ":{"a":1,"b":"two"}}',
        'headers' => x03Json(),
    ]],
    fn (): array => (new DopplerService('dp.st.recorded'))->fetchSecrets()
) + ['project' => '', 'config' => ''];

$fixture['scenarios'][] = ['kind' => 'doppler_fetch'] + x03Record(
    'doppler_fetch_project_config',
    [['body' => '{"FOO":"bar"}', 'headers' => x03Json()]],
    fn (): array => (new DopplerService('dp.sa.recorded'))->fetchSecrets('acme', 'prd')
) + ['project' => 'acme', 'config' => 'prd'];

$fixture['scenarios'][] = ['kind' => 'doppler_fetch'] + x03Record(
    'doppler_fetch_empty_body',
    [['body' => '', 'headers' => x03Json()]],
    fn (): array => (new DopplerService('dp.st.recorded'))->fetchSecrets()
) + ['project' => '', 'config' => ''];

$fixture['scenarios'][] = ['kind' => 'doppler_fetch'] + x03Record(
    'doppler_fetch_error_message',
    [['body' => '{"messages":["Config not found"]}', 'status' => 404, 'headers' => x03Json()]],
    fn (): array => (new DopplerService('dp.st.recorded'))->fetchSecrets()
) + ['project' => '', 'config' => ''];

$fixture['scenarios'][] = ['kind' => 'doppler_fetch'] + x03Record(
    'doppler_fetch_error_status',
    [['body' => '', 'status' => 500, 'headers' => x03Json()]],
    fn (): array => (new DopplerService('dp.st.recorded'))->fetchSecrets()
) + ['project' => '', 'config' => ''];

// ---------------------------------------------------------------------------
// Infisical
// ---------------------------------------------------------------------------

$infisical = fn (): InfisicalService => new InfisicalService('https://infisical.acme.test/', 'client-id', 'client-secret', 3);

$fixture['scenarios'][] = ['kind' => 'infisical_validate'] + x03Record(
    'infisical_validate_ok',
    [['body' => '{"accessToken":"access-recorded"}', 'headers' => x03Json()]],
    fn (): bool => $infisical()->validate()
);

$fixture['scenarios'][] = ['kind' => 'infisical_validate'] + x03Record(
    'infisical_validate_rejected',
    [['body' => '{"message":"Invalid credentials"}', 'status' => 401, 'headers' => x03Json()]],
    fn (): bool => $infisical()->validate()
);

$fixture['scenarios'][] = ['kind' => 'infisical_fetch'] + x03Record(
    'infisical_fetch_v4_merges_imports',
    [
        ['body' => '{"accessToken":"access-recorded"}', 'headers' => x03Json()],
        [
            'body' => json_encode([
                'secrets' => [
                    ['secretKey' => 'OWN_KEY', 'secretValue' => 'own'],
                    ['secretKey' => 'SHARED', 'secretValue' => 'folder'],
                    ['secretKey' => 'COUNT', 'secretValue' => 123],
                    ['secretKey' => 'NONE', 'secretValue' => null],
                ],
                'imports' => [
                    ['secrets' => [
                        ['secretKey' => 'A', 'secretValue' => 'import1'],
                        ['secretKey' => 'SHARED', 'secretValue' => 'import1'],
                    ]],
                    ['secrets' => [
                        ['secretKey' => 'B', 'secretValue' => 'import2'],
                        ['secretKey' => 'SHARED', 'secretValue' => 'import2'],
                    ]],
                ],
            ]),
            'headers' => x03Json(),
        ],
    ],
    fn (): array => $infisical()->fetchSecrets('project-1', 'dev', '')
) + ['project_id' => 'project-1', 'environment' => 'dev', 'secret_path' => ''];

$fixture['scenarios'][] = ['kind' => 'infisical_fetch'] + x03Record(
    'infisical_fetch_v4_path',
    [
        ['body' => '{"accessToken":"access-recorded"}', 'headers' => x03Json()],
        ['body' => '{"secrets":[]}', 'headers' => x03Json()],
    ],
    fn (): array => $infisical()->fetchSecrets('project-1', 'prd', '/services/api')
) + ['project_id' => 'project-1', 'environment' => 'prd', 'secret_path' => '/services/api'];

$fixture['scenarios'][] = ['kind' => 'infisical_fetch'] + x03Record(
    'infisical_fetch_v3_fallback',
    [
        ['body' => '{"accessToken":"access-recorded"}', 'headers' => x03Json()],
        ['body' => '{"message":"Not Found"}', 'status' => 404, 'headers' => x03Json()],
        ['body' => '{"secrets":[{"secretKey":"LEGACY","secretValue":"yes"}]}', 'headers' => x03Json()],
    ],
    fn (): array => $infisical()->fetchSecrets('project-1', 'dev')
) + ['project_id' => 'project-1', 'environment' => 'dev', 'secret_path' => ''];

$fixture['scenarios'][] = ['kind' => 'infisical_fetch'] + x03Record(
    'infisical_fetch_error_message',
    [
        ['body' => '{"accessToken":"access-recorded"}', 'headers' => x03Json()],
        ['body' => '{"message":"Project not found"}', 'status' => 400, 'headers' => x03Json()],
    ],
    fn (): array => $infisical()->fetchSecrets('project-1', 'dev')
) + ['project_id' => 'project-1', 'environment' => 'dev', 'secret_path' => ''];

$fixture['scenarios'][] = ['kind' => 'infisical_fetch'] + x03Record(
    'infisical_fetch_login_error',
    [['body' => '{"message":"Invalid client secret"}', 'status' => 401, 'headers' => x03Json()]],
    fn (): array => $infisical()->fetchSecrets('project-1', 'dev')
) + ['project_id' => 'project-1', 'environment' => 'dev', 'secret_path' => ''];

$fixture['scenarios'][] = ['kind' => 'infisical_fetch'] + x03Record(
    'infisical_fetch_login_no_token',
    [['body' => '{"accessToken":""}', 'headers' => x03Json()]],
    fn (): array => $infisical()->fetchSecrets('project-1', 'dev')
) + ['project_id' => 'project-1', 'environment' => 'dev', 'secret_path' => ''];

// ---------------------------------------------------------------------------
// Vault
// ---------------------------------------------------------------------------

$vault = fn (?string $namespace = null): VaultService => new VaultService('https://vault.acme.test/', 'vault-token', $namespace, 3);

$fixture['scenarios'][] = ['kind' => 'vault_validate'] + x03Record(
    'vault_validate_ok',
    [['body' => '{"data":{"id":"token"}}', 'headers' => x03Json()]],
    fn (): bool => $vault()->validate()
);

$fixture['scenarios'][] = ['kind' => 'vault_validate'] + x03Record(
    'vault_validate_rejected',
    [['body' => '{"errors":["permission denied"]}', 'status' => 403, 'headers' => x03Json()]],
    fn (): bool => $vault()->validate()
);

$fixture['scenarios'][] = ['kind' => 'vault_fetch'] + x03Record(
    'vault_fetch_typed_values',
    [[
        'body' => '{"data":{"data":{"FOO":"bar","NUM":42,"FLAG":true,"MISSING":null,"LIST":[1,2]}}}',
        'headers' => x03Json(),
    ]],
    fn (): array => $vault()->fetchSecrets('/secret/', '/apps/api/')
) + ['mount' => '/secret/', 'path' => '/apps/api/', 'namespace' => ''];

$fixture['scenarios'][] = ['kind' => 'vault_fetch'] + x03Record(
    'vault_fetch_namespace',
    [['body' => '{"data":{"data":{"FOO":"bar"}}}', 'headers' => x03Json()]],
    fn (): array => $vault('admin/team-a')->fetchSecrets('kv', 'apps/api')
) + ['mount' => 'kv', 'path' => 'apps/api', 'namespace' => 'admin/team-a'];

$fixture['scenarios'][] = ['kind' => 'vault_fetch'] + x03Record(
    'vault_fetch_error_message',
    [['body' => '{"errors":["no handler for route"]}', 'status' => 404, 'headers' => x03Json()]],
    fn (): array => $vault()->fetchSecrets('secret', 'missing')
) + ['mount' => 'secret', 'path' => 'missing', 'namespace' => ''];

$fixture['scenarios'][] = ['kind' => 'vault_fetch'] + x03Record(
    'vault_fetch_error_status',
    [['body' => '', 'status' => 502, 'headers' => x03Json()]],
    fn (): array => $vault()->fetchSecrets('secret', 'apps/api')
) + ['mount' => 'secret', 'path' => 'apps/api', 'namespace' => ''];

// ---------------------------------------------------------------------------
// Link settings rules and source summaries (no HTTP)
// ---------------------------------------------------------------------------

$manager = new ResourceSecretManager;
$rules = new SecretManagerLink;
$ruleCases = [
    ['name' => 'doppler_service_token', 'provider' => 'doppler', 'token' => 'dp.st.service'],
    ['name' => 'doppler_service_account_token', 'provider' => 'doppler', 'token' => 'dp.sa.account'],
    ['name' => 'doppler_unknown_token', 'provider' => 'doppler', 'token' => 'plain'],
    ['name' => 'infisical', 'provider' => 'infisical', 'token' => 'infisical-token'],
    ['name' => 'vault', 'provider' => 'vault', 'token' => 'vault-token'],
    ['name' => 'cloudflare', 'provider' => 'cloudflare', 'token' => 'cloudflare-token'],
];

$fixture['settings_rules'] = array_map(function (array $case) use ($manager): array {
    $token = IntegrationToken::make(['provider' => $case['provider'], 'token' => $case['token']]);

    return $case + ['rules' => $manager->settingsRules($token) ?: new stdClass];
}, $ruleCases);

$summaryCases = [
    ['provider' => 'doppler', 'settings' => ['project' => 'acme', 'config' => 'prd']],
    ['provider' => 'doppler', 'settings' => ['project' => 'acme']],
    ['provider' => 'doppler', 'settings' => []],
    ['provider' => 'infisical', 'settings' => ['project_id' => 'p1', 'environment' => 'dev']],
    ['provider' => 'infisical', 'settings' => ['project_id' => 'p1', 'environment' => 'dev', 'secret_path' => '/api']],
    ['provider' => 'vault', 'settings' => ['path' => 'apps/api']],
    ['provider' => 'vault', 'settings' => ['mount' => 'kv', 'path' => 'apps/api']],
    ['provider' => 'cloudflare', 'settings' => []],
];

$fixture['source_summary'] = array_map(function (array $case) use ($rules): array {
    $rules->setRelation('integrationToken', IntegrationToken::make(['provider' => $case['provider']]));
    $rules->settings = $case['settings'];

    return ['provider' => $case['provider'], 'settings' => $case['settings'] ?: new stdClass, 'want' => $rules->sourceSummary()];
}, $summaryCases);

x03Write('scenarios.json', $fixture);

fwrite(STDERR, "done\n");
