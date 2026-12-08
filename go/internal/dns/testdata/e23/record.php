<?php

/**
 * Records the Cloudflare DNS exchanges that the PHP CloudflareDnsProvider
 * sends, so the Go port can replay them and prove the same requests and the
 * same result.
 *
 * Usage:
 *   php record.php /path/to/coolify/vendor/autoload.php > e23/cloudflare.json
 *
 * The database is the throwaway Postgres of the task (coolify_e23), recreated
 * from tests/Fixtures/schema/pgsql-schema.sql on every run. Nothing outside the
 * database changes: HTTP goes to Illuminate's fake client.
 */

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "pass the PHP app's vendor/autoload.php as the first argument\n");
    exit(1);
}
$base = dirname(dirname($autoload));

$appKey = 'base64:'.base64_encode(str_repeat("\x07", 32));
$databaseUrl = getenv('E23_DATABASE_URL') ?: 'postgres://postgres:pg@127.0.0.1:55432/coolify_e23';
$parts = parse_url($databaseUrl);
$dbName = ltrim($parts['path'] ?? '', '/');

function e23Pdo(string $dbname): PDO
{
    global $parts;

    return new PDO(
        sprintf('pgsql:host=%s;port=%d;dbname=%s', $parts['host'], $parts['port'] ?? 5432, $dbname),
        ($parts['user'] ?? 'postgres'), ($parts['pass'] ?? ''),
        [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION],
    );
}

$admin = e23Pdo('postgres');
$admin->exec('DROP DATABASE IF EXISTS "'.$dbName.'"');
$admin->exec('CREATE DATABASE "'.$dbName.'"');
$schema = file_get_contents($base.'/tests/Fixtures/schema/pgsql-schema.sql');
$lines = [];
foreach (preg_split("/\r?\n/", $schema) as $line) {
    if (str_starts_with(ltrim($line), '\\')) {
        continue;
    }
    $lines[] = $line;
}
e23Pdo($dbName)->exec(implode("\n", $lines));

$env = [
    'APP_KEY' => $appKey,
    'APP_ENV' => 'testing',
    'APP_DEBUG' => 'true',
    'APP_URL' => 'http://localhost',
    'DB_CONNECTION' => 'pgsql',
    'DB_HOST' => $parts['host'],
    'DB_PORT' => (string) ($parts['port'] ?? 5432),
    'DB_DATABASE' => $dbName,
    'DB_USERNAME' => $parts['user'] ?? 'postgres',
    'DB_PASSWORD' => $parts['pass'] ?? '',
    'CACHE_DRIVER' => 'array',
    'CACHE_STORE' => 'array',
    'SESSION_DRIVER' => 'array',
    'QUEUE_CONNECTION' => 'sync',
    'MAIL_MAILER' => 'array',
    'BROADCAST_CONNECTION' => 'log',
    'OTEL_SDK_DISABLED' => 'true',
    'SELF_HOSTED' => 'true',
];
foreach ($env as $key => $value) {
    $_ENV[$key] = $value;
    $_SERVER[$key] = $value;
    putenv("$key=$value");
}

require $autoload;

$app = require $base.'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

config([
    'database.default' => 'pgsql',
    'database.connections.pgsql' => [
        'driver' => 'pgsql',
        'host' => $parts['host'],
        'port' => (string) ($parts['port'] ?? 5432),
        'database' => $dbName,
        'username' => $parts['user'] ?? 'postgres',
        'password' => $parts['pass'] ?? '',
        'charset' => 'utf8',
        'prefix' => '',
        'schema' => 'public',
        'sslmode' => 'prefer',
    ],
    'cache.default' => 'array',
    'queue.default' => 'sync',
]);

use App\Exceptions\DnsRecordConflictException;
use App\Models\Application;
use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\Server;
use App\Services\Dns\CloudflareDnsProvider;
use Illuminate\Http\Client\Request as HttpRequest;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;

const E23_TABLES = [
    'managed_dns_record_references', 'managed_dns_records', 'dns_provider_zones', 'integration_tokens',
    'application_settings', 'applications', 'service_applications', 'services', 'environments', 'projects',
    'server_settings', 'servers', 'private_keys', 'instance_settings', 'audit_events', 'teams',
];

function e23Reset(): void
{
    DB::statement('TRUNCATE TABLE '.implode(', ', E23_TABLES).' CASCADE');
    foreach (E23_TABLES as $table) {
        DB::statement('ALTER SEQUENCE IF EXISTS '.$table.'_id_seq RESTART WITH 1');
    }
}

function e23Insert(string $table, array $rows): void
{
    foreach ($rows as $row) {
        DB::table($table)->insert($row);
    }
}

function e23Base(): array
{
    return [
        'teams' => [['id' => 1, 'name' => 'Acme']],
        'private_keys' => [['id' => 1, 'uuid' => 'e23key00000000000000001', 'name' => 'Host key', 'private_key' => 'key', 'team_id' => 1]],
        'instance_settings' => [['id' => 0, 'is_dns_validation_enabled' => true, 'custom_dns_servers' => '1.1.1.1']],
        'projects' => [['id' => 1, 'uuid' => 'e23project000000000001', 'name' => 'Acme', 'team_id' => 1]],
        'environments' => [['id' => 1, 'uuid' => 'e23env00000000000000001', 'name' => 'production', 'project_id' => 1]],
        'servers' => [[
            'id' => 1, 'uuid' => 'e23server0000000000001', 'name' => 'prod', 'ip' => '203.0.113.10',
            'team_id' => 1, 'private_key_id' => 1, 'sentinel_updated_at' => '2026-12-07 00:00:00',
        ]],
        'server_settings' => [['id' => 1, 'server_id' => 1, 'public_ipv4' => '203.0.113.10']],
        'integration_tokens' => [[
            'id' => 1, 'uuid' => 'e23token0000000000000001', 'team_id' => 1, 'provider' => 'cloudflare',
            'name' => 'Cloudflare', 'token' => 'cf-token', 'capabilities' => ['dns'],
            'metadata' => ['automatic_dns' => true, 'proxied_dns' => false],
        ]],
        'dns_provider_zones' => [[
            'id' => 1, 'uuid' => 'e23zone00000000000000001', 'integration_token_id' => 1,
            'provider_zone_id' => 'zone-1', 'name' => 'example.com', 'account_id' => 'acc-1', 'account_name' => 'Acme',
        ]],
        'applications' => [[
            'id' => 1, 'uuid' => 'e23app0000000000000001', 'name' => 'Web', 'environment_id' => 1,
            'git_repository' => 'https://github.com/acme/web', 'git_branch' => 'main', 'build_pack' => 'nixpacks',
            'fqdn' => 'https://app.example.com',
        ]],
    ];
}

function e23Setup(array $setup): void
{
    foreach ($setup as $table => $rows) {
        foreach ($rows as $row) {
            if ($table === 'integration_tokens') {
                $row['token'] = Illuminate\Support\Facades\Crypt::encryptString($row['token']);
                $row['capabilities'] = json_encode($row['capabilities']);
                $row['metadata'] = json_encode($row['metadata']);
            }
            DB::table($table)->insert($row);
        }
    }

    // The setup rows carry fixed ids; move each sequence past them so a
    // provider-created row does not collide with a setup row.
    foreach (E23_TABLES as $table) {
        DB::statement("SELECT setval('{$table}_id_seq', GREATEST(COALESCE((SELECT MAX(id) FROM {$table}), 1), 1))");
    }
}

function e23Record(ManagedDnsRecord $record): array
{
    return [
        'provider_record_id' => $record->provider_record_id,
        'type' => $record->type,
        'name' => $record->name,
        'content' => $record->content,
        'owned' => (bool) $record->owned,
    ];
}

function e23Outcome(): array
{
    $zones = DB::table('dns_provider_zones')->orderBy('provider_zone_id')->get()
        ->map(fn ($zone) => [
            'provider_zone_id' => $zone->provider_zone_id,
            'name' => $zone->name,
            'account_id' => $zone->account_id,
            'account_name' => $zone->account_name,
        ])->all();

    $records = DB::table('managed_dns_records')->orderBy('provider_record_id')->get()
        ->map(fn ($record) => [
            'team_id' => (int) $record->team_id,
            'integration_token_id' => (int) $record->integration_token_id,
            'dns_provider_zone_id' => (int) $record->dns_provider_zone_id,
            'provider_record_id' => $record->provider_record_id,
            'type' => $record->type,
            'name' => $record->name,
            'content' => $record->content,
            'owned' => (bool) $record->owned,
        ])->all();

    $references = DB::table('managed_dns_record_references')
        ->join('managed_dns_records', 'managed_dns_records.id', '=', 'managed_dns_record_references.managed_dns_record_id')
        ->orderBy('managed_dns_record_references.id')
        ->get(['managed_dns_records.provider_record_id', 'managed_dns_record_references.resource_type', 'managed_dns_record_references.resource_id'])
        ->map(fn ($reference) => [
            'provider_record_id' => $reference->provider_record_id,
            'resource_type' => $reference->resource_type,
            'resource_id' => (int) $reference->resource_id,
        ])->all();

    $events = DB::table('audit_events')->orderBy('id')->get(['event', 'level'])
        ->map(fn ($event) => ['event' => $event->event, 'level' => $event->level])->all();

    return ['zones' => $zones, 'records' => $records, 'references' => $references, 'audit_events' => $events];
}

// The fake client keeps every callback registered, so one queue is shared and
// reset for each case.
$GLOBALS['e23Queue'] = [];
$GLOBALS['e23Exchanges'] = [];

Http::fake(function (HttpRequest $request) {
    $expected = array_shift($GLOBALS['e23Queue']);
    if ($expected === null) {
        throw new RuntimeException('Unexpected HTTP request: '.$request->method().' '.$request->url());
    }
    $headers = [];
    foreach (['Authorization', 'Accept', 'Content-Type'] as $header) {
        if ($request->hasHeader($header)) {
            $headers[$header] = $request->header($header)[0];
        }
    }
    $GLOBALS['e23Exchanges'][] = [
        'method' => $request->method(),
        'url' => $request->url(),
        'headers' => $headers,
        'body' => $request->body(),
        'status' => $expected['status'],
        'response_body' => is_string($expected['body']) ? $expected['body'] : json_encode($expected['body']),
    ];

    return Http::response($expected['body'], $expected['status'], ['Content-Type' => 'application/json']);
});
Http::preventStrayRequests();

function e23Case(string $name, array $setup, array $responses, callable $call): array
{
    e23Reset();
    e23Setup($setup);

    $GLOBALS['e23Queue'] = $responses;
    $GLOBALS['e23Exchanges'] = [];

    $provider = app(CloudflareDnsProvider::class);
    try {
        $result = ['ok' => $call($provider)];
    } catch (DnsRecordConflictException $conflict) {
        $result = ['error' => 'conflict', 'message' => $conflict->getMessage(), 'record_id' => $conflict->providerRecordId, 'current' => $conflict->currentValue, 'proposed' => $conflict->proposedValue];
    } catch (Throwable $exception) {
        $result = ['error' => get_class($exception), 'message' => $exception->getMessage()];
    }
    if ($GLOBALS['e23Queue'] !== []) {
        throw new RuntimeException("Case {$name} did not send ".count($GLOBALS['e23Queue']).' recorded responses: '.json_encode($result));
    }

    return [
        'name' => $name,
        'setup' => $setup,
        'call' => $name,
        'exchanges' => $GLOBALS['e23Exchanges'],
        'result' => $result,
        'outcome' => e23Outcome(),
    ];
}

function e23Token(): IntegrationToken
{
    return IntegrationToken::query()->findOrFail(1);
}

function e23Zone(): DnsProviderZone
{
    return DnsProviderZone::query()->with('integrationToken')->findOrFail(1);
}

function e23Application(): Application
{
    return Application::query()->findOrFail(1);
}

function e23ZoneRow(string $id, string $name): array
{
    return ['id' => $id, 'type' => 'A', 'name' => $name, 'content' => '203.0.113.10', 'proxied' => false, 'ttl' => 1, 'comment' => null];
}

$cases = [];

$syncZonesSetup = e23Base();
$syncZonesSetup['dns_provider_zones'][] = [
    'id' => 4, 'uuid' => 'e23zone00000000000000004', 'integration_token_id' => 1,
    'provider_zone_id' => 'zone-stale', 'name' => 'stale.example.com',
];
$syncZonesSetup['dns_provider_zones'][] = [
    'id' => 5, 'uuid' => 'e23zone00000000000000005', 'integration_token_id' => 1,
    'provider_zone_id' => 'zone-kept', 'name' => 'kept.example.com',
];
$syncZonesSetup['managed_dns_records'] = [[
    'id' => 1, 'uuid' => 'e23record000000000000005', 'team_id' => 1, 'integration_token_id' => 1,
    'dns_provider_zone_id' => 5, 'provider_record_id' => 'rec-kept', 'type' => 'A',
    'name' => 'app.kept.example.com', 'content' => '203.0.113.10', 'owned' => true,
]];
$cases[] = e23Case('syncZones', $syncZonesSetup, [
    ['status' => 200, 'body' => ['success' => true, 'result' => [
        ['id' => 'zone-1', 'name' => 'example.com', 'account' => ['id' => 'acc-1', 'name' => 'Acme']],
        ['id' => 'zone-2', 'name' => 'Acme.IO', 'account' => ['id' => 'acc-2', 'name' => 'Acme']],
    ], 'result_info' => ['page' => 1, 'total_pages' => 2]]],
    ['status' => 200, 'body' => ['success' => true, 'result' => [
        ['id' => 'zone-3', 'name' => 'third.dev', 'account' => ['id' => 'acc-1', 'name' => 'Acme']],
    ], 'result_info' => ['page' => 2, 'total_pages' => 2]]],
], function (CloudflareDnsProvider $provider): int {
    return $provider->syncZones(e23Token());
});

$findZonesSetup = e23Base();
$findZonesSetup['dns_provider_zones'][] = [
    'id' => 2, 'uuid' => 'e23zone00000000000000002', 'integration_token_id' => 1,
    'provider_zone_id' => 'zone-2', 'name' => 'apps.example.com',
];
$findZonesSetup['dns_provider_zones'][] = [
    'id' => 3, 'uuid' => 'e23zone00000000000000003', 'integration_token_id' => 1,
    'provider_zone_id' => 'zone-3', 'name' => 'example.net',
];
$cases[] = e23Case('findZones', $findZonesSetup, [], function (CloudflareDnsProvider $provider): array {
    return $provider->findZones(1, 'App.Apps.Example.com.')->map(fn (DnsProviderZone $zone) => [
        'name' => $zone->name, 'provider_zone_id' => $zone->provider_zone_id,
    ])->values()->all();
});

$cases[] = e23Case('findRecords', e23Base(), [
    ['status' => 200, 'body' => ['success' => true, 'result' => [
        ['id' => 'rec-1', 'type' => 'A', 'name' => 'App.Example.com', 'content' => '203.0.113.10', 'proxied' => true, 'ttl' => 1, 'comment' => 'made by coolify'],
        ['id' => 'rec-2', 'type' => 'A', 'name' => 'app.example.com', 'content' => '203.0.113.11', 'proxied' => null, 'ttl' => null],
    ]]],
], function (CloudflareDnsProvider $provider): array {
    return $provider->findRecords(e23Zone(), 'APP.example.com.', null);
});

$cases[] = e23Case('createNewRecord', e23Base(), [
    ['status' => 200, 'body' => ['success' => true, 'result' => []]],
    ['status' => 200, 'body' => ['success' => true, 'result' => ['id' => 'rec-new']]],
], function (CloudflareDnsProvider $provider): array {
    $record = $provider->createRecord(e23Zone(), 'app.example.com', '203.0.113.10', e23Application());

    return e23Record($record);
});

$cases[] = e23Case('createAdoptsMatchingRecord', e23Base(), [
    ['status' => 200, 'body' => ['success' => true, 'result' => [e23ZoneRow('rec-1', 'app.example.com')]]],
], function (CloudflareDnsProvider $provider): array {
    $record = $provider->createRecord(e23Zone(), 'app.example.com', '203.0.113.10', e23Application());

    return e23Record($record);
});

$cases[] = e23Case('createConflict', e23Base(), [
    ['status' => 200, 'body' => ['success' => true, 'result' => [e23ZoneRow('rec-1', 'app.example.com')]]],
], function (CloudflareDnsProvider $provider): array {
    $record = $provider->createRecord(e23Zone(), 'app.example.com', '198.51.100.7', e23Application());

    return e23Record($record);
});

$cases[] = e23Case('createSeveralRecords', e23Base(), [
    ['status' => 200, 'body' => ['success' => true, 'result' => [
        ['id' => 'rec-1', 'type' => 'A', 'name' => 'app.example.com', 'content' => '198.51.100.7', 'comment' => null],
        ['id' => 'rec-2', 'type' => 'A', 'name' => 'app.example.com', 'content' => '198.51.100.8', 'comment' => null],
    ]]],
], function (CloudflareDnsProvider $provider): array {
    return e23Record($provider->createRecord(e23Zone(), 'app.example.com', '203.0.113.10', e23Application()));
});

$conflictRow = ['id' => 'rec-1', 'type' => 'A', 'name' => 'app.example.com', 'content' => '198.51.100.7', 'proxied' => false, 'ttl' => 300, 'comment' => null];
$cases[] = e23Case('replaceRecord', e23Base(), [
    ['status' => 200, 'body' => ['success' => true, 'result' => [$conflictRow]]],
    ['status' => 200, 'body' => ['success' => true, 'result' => $conflictRow]],
], function (CloudflareDnsProvider $provider): array {
    $record = $provider->replaceRecord(e23Zone(), 'rec-1', 'app.example.com', '203.0.113.10', e23Application(), '198.51.100.7');

    return e23Record($record);
});

$cases[] = e23Case('replaceStaleConflict', e23Base(), [
    ['status' => 200, 'body' => ['success' => true, 'result' => [$conflictRow]]],
], function (CloudflareDnsProvider $provider): array {
    return e23Record($provider->replaceRecord(e23Zone(), 'rec-1', 'app.example.com', '203.0.113.10', e23Application(), '198.51.100.99'));
});

$ownedRecord = [
    'id' => 1, 'uuid' => 'e23record000000000000001', 'team_id' => 1, 'integration_token_id' => 1,
    'dns_provider_zone_id' => 1, 'provider_record_id' => 'rec-1', 'type' => 'A', 'name' => 'app.example.com',
    'content' => '203.0.113.10', 'owned' => true,
];
$ownedSetup = e23Base();
$ownedSetup['managed_dns_records'] = [$ownedRecord];
$ownedComment = 'managed-by: coolify default/e23record000000000000001';
$remoteOwned = ['id' => 'rec-1', 'type' => 'A', 'name' => 'app.example.com', 'content' => '203.0.113.10', 'comment' => $ownedComment];

$cases[] = e23Case('deleteOwnedRecord', $ownedSetup, [
    ['status' => 200, 'body' => ['success' => true, 'result' => $remoteOwned]],
    ['status' => 200, 'body' => ['success' => true, 'result' => ['id' => 'rec-1']]],
], function (CloudflareDnsProvider $provider): string {
    return $provider->deleteRecord(ManagedDnsRecord::query()->findOrFail(1))->value;
});

$cases[] = e23Case('deleteChangedExternally', $ownedSetup, [
    ['status' => 200, 'body' => ['success' => true, 'result' => [...$remoteOwned, 'content' => '198.51.100.7']]],
], function (CloudflareDnsProvider $provider): string {
    return $provider->deleteRecord(ManagedDnsRecord::query()->findOrFail(1))->value;
});

$cases[] = e23Case('deleteAlreadyGone', $ownedSetup, [
    ['status' => 404, 'body' => ['success' => false, 'errors' => [['code' => 81044, 'message' => 'Record not found']]]],
], function (CloudflareDnsProvider $provider): string {
    return $provider->deleteRecord(ManagedDnsRecord::query()->findOrFail(1))->value;
});

$notOwnedSetup = e23Base();
$notOwnedSetup['managed_dns_records'] = [[...$ownedRecord, 'owned' => false]];
$cases[] = e23Case('deleteNotOwned', $notOwnedSetup, [], function (CloudflareDnsProvider $provider): string {
    return $provider->deleteRecord(ManagedDnsRecord::query()->findOrFail(1))->value;
});

$cases[] = e23Case('adoptRecord', $ownedSetup, [
    ['status' => 200, 'body' => ['success' => true, 'result' => [...$remoteOwned, 'comment' => 'managed-by: coolify instance-2/e23record000000000000001']]],
    ['status' => 200, 'body' => ['success' => true, 'result' => [...$remoteOwned, 'comment' => $ownedComment]]],
], function (CloudflareDnsProvider $provider): bool {
    return $provider->adoptRecord(ManagedDnsRecord::query()->findOrFail(1), 'managed-by: coolify instance-2/e23record000000000000001');
});

$cases[] = e23Case('reclaimRecord', $ownedSetup, [
    ['status' => 200, 'body' => ['success' => true, 'result' => [...$remoteOwned, 'comment' => 'managed-by: coolify instance-2/e23record000000000000001']]],
    ['status' => 200, 'body' => ['success' => true, 'result' => [...$remoteOwned, 'comment' => 'managed-by: coolify instance-2/e23record000000000000001']]],
    ['status' => 200, 'body' => ['success' => true, 'result' => [...$remoteOwned, 'comment' => $ownedComment]]],
], function (CloudflareDnsProvider $provider): bool {
    return $provider->reclaimRecord(ManagedDnsRecord::query()->findOrFail(1));
});

$cases[] = e23Case('missingPermission', e23Base(), [
    ['status' => 200, 'body' => ['success' => true, 'result' => []]],
    ['status' => 403, 'body' => ['success' => false, 'errors' => [['code' => 9109, 'message' => 'Unauthorized']]]],
], function (CloudflareDnsProvider $provider): array {
    return e23Record($provider->createRecord(e23Zone(), 'app.example.com', '203.0.113.10', e23Application()));
});

$sendsSetup = e23Base();
$sendsSetup['server_settings'] = [['id' => 1, 'server_id' => 1, 'public_ipv4' => '203.0.113.10']];
$cases[] = e23Case('sendsHostnameElsewhere', $sendsSetup, [
    ['status' => 200, 'body' => ['success' => true, 'result' => [[
        'id' => 'rec-1', 'type' => 'A', 'name' => 'app.example.com', 'content' => '198.51.100.7',
    ]]]],
], function (CloudflareDnsProvider $provider): bool {
    return $provider->sendsHostnameToAnotherServer(Server::query()->with('settings')->findOrFail(1), 'app.example.com', '203.0.113.10');
});

$cases[] = e23Case('sendsHostnameToWildcard', $sendsSetup, [
    ['status' => 200, 'body' => ['success' => true, 'result' => []]],
    ['status' => 200, 'body' => ['success' => true, 'result' => [[
        'id' => 'rec-wild', 'type' => 'A', 'name' => '*.example.com', 'content' => '198.51.100.7',
    ]]]],
], function (CloudflareDnsProvider $provider): bool {
    return $provider->sendsHostnameToAnotherServer(Server::query()->with('settings')->findOrFail(1), 'app.example.com', '203.0.113.10');
});

$cases[] = e23Case('sendsHostnameIgnored', $sendsSetup, [
    ['status' => 200, 'body' => ['success' => true, 'result' => []]],
    ['status' => 200, 'body' => ['success' => true, 'result' => []]],
], function (CloudflareDnsProvider $provider): bool {
    return $provider->sendsHostnameToAnotherServer(Server::query()->with('settings')->findOrFail(1), 'app.example.com', '203.0.113.10');
});

echo json_encode([
    'app_key' => $appKey,
    'database' => 'coolify_e23',
    'php' => app()->version(),
    'cases' => $cases,
], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
