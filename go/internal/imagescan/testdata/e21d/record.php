<?php

/**
 * Records what the PHP image scan status and reporting code produces, so the
 * Go port (E-21d) can prove the same statuses, sentences, cards, and exports.
 *
 * Usage:
 *   php record.php /path/to/coolify/vendor/autoload.php > e21d/fixture.json
 *
 * The script needs no database: every model is built in memory and the
 * relations the status code reads are set explicitly.
 */

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "pass the PHP app's vendor/autoload.php as the first argument\n");
    exit(1);
}
$base = dirname(dirname($autoload));

foreach ([
    'APP_KEY' => 'base64:'.base64_encode(str_repeat("\x07", 32)),
    'APP_ENV' => 'testing',
    'APP_DEBUG' => 'false',
    'APP_URL' => 'http://localhost',
    'DB_CONNECTION' => 'sqlite',
    'DB_DATABASE' => ':memory:',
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
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

config([
    'database.default' => 'sqlite',
    'database.connections.sqlite' => [
        'driver' => 'sqlite',
        'database' => ':memory:',
        'prefix' => '',
        'foreign_key_constraints' => false,
    ],
    'cache.default' => 'array',
    'queue.default' => 'sync',
]);

use App\Actions\ImageScan\ScanImage;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationSetting;
use App\Models\ImageScan;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\User;
use App\Services\ImageScan\ExportCells;
use App\Services\ImageScan\Finding;
use App\Services\ImageScan\FindingsExport;
use App\Services\ImageScan\FleetExport;
use App\Services\ImageScan\IgnoreMatcher;
use App\Services\ImageScan\RelevanceRules;
use App\Services\ImageScan\ResourceScans;
use App\Services\ImageScan\ResourceSecurity;
use App\Services\ImageScan\ScannerText;
use App\Services\ImageScan\SecurityCard;
use App\Services\ImageScan\SecuritySentences;
use App\Services\ImageScan\SecurityStatus;
use App\Services\ImageScan\TeamVulnerabilities;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Schema;

const E21D_NOW = '2026-12-08T12:00:00+00:00';
Carbon::setTestNow(Carbon::parse(E21D_NOW));
Gate::before(fn () => true);

// The status code reads the deployment history of a built app. These stubs let
// those reads find nothing, without a full schema.
Schema::create('application_deployment_queues', function (Blueprint $table): void {
    $table->id();
    $table->string('application_id')->nullable();
    $table->integer('pull_request_id')->default(0);
    $table->string('status')->nullable();
    $table->string('commit')->nullable();
    $table->boolean('force_rebuild')->default(false);
    $table->timestamps();
});
Schema::create('image_scans', function (Blueprint $table): void {
    $table->id();
    $table->string('resource_type')->nullable();
    $table->bigInteger('resource_id')->nullable();
    $table->bigInteger('deployment_queue_id')->nullable();
    $table->text('findings')->nullable();
});
Schema::create('image_scan_policies', function (Blueprint $table): void {
    $table->id();
    $table->string('uuid')->nullable();
    $table->string('scope_type')->nullable();
    $table->bigInteger('scope_id')->nullable();
    $table->string('gate_mode')->nullable();
    $table->string('on_scan_error')->nullable();
    $table->boolean('count_medium')->nullable();
    $table->timestamps();
});
Schema::create('image_scan_ignores', function (Blueprint $table): void {
    $table->id();
    $table->string('uuid')->nullable();
    $table->bigInteger('team_id')->nullable();
    $table->string('resource_type')->nullable();
    $table->bigInteger('resource_id')->nullable();
    $table->string('vulnerability_id')->nullable();
    $table->string('package')->nullable();
    $table->string('reason')->nullable();
    $table->timestamp('expires_at')->nullable();
    $table->timestamps();
});

function e21dServer(): Server
{
    $settings = new ServerSetting;
    $settings->forceFill(['is_image_scan_enabled' => true]);
    $server = new Server;
    $server->forceFill(['id' => 1, 'uuid' => 'srv-1', 'name' => 'golden', 'user' => 'root']);
    $server->exists = true;
    $server->setRelation('settings', $settings);

    return $server;
}

function e21dDestination(): StandaloneDocker
{
    $destination = new StandaloneDocker;
    $destination->forceFill(['id' => 1, 'uuid' => 'dest-1', 'name' => 'local']);
    $destination->exists = true;
    $destination->setRelation('server', e21dServer());

    return $destination;
}

function e21dOwner(array $spec): Model
{
    $attributes = $spec['attributes'] ?? [];
    $model = match ($spec['kind']) {
        'application' => new Application,
        'service' => new Service,
        'service_application' => new ServiceApplication,
        'service_database' => new ServiceDatabase,
        default => new StandalonePostgresql,
    };
    if (($spec['kind'] ?? '') === 'database' && isset($spec['database_type'])) {
        $model = new (match ($spec['database_type']) {
            'redis' => App\Models\StandaloneRedis::class,
            'mysql' => App\Models\StandaloneMysql::class,
            'mariadb' => App\Models\StandaloneMariadb::class,
            'mongodb' => App\Models\StandaloneMongodb::class,
            'keydb' => App\Models\StandaloneKeydb::class,
            'dragonfly' => App\Models\StandaloneDragonfly::class,
            'clickhouse' => App\Models\StandaloneClickhouse::class,
            default => StandalonePostgresql::class,
        });
    }
    $model->forceFill($attributes);
    // Some accessors read the raw original (the image of a service app), so a
    // row that is not saved yet needs its original set too.
    $model->syncOriginal();
    $model->exists = true;

    if (($spec['kind'] ?? '') === 'application') {
        $settings = null;
        if (($spec['settings'] ?? null) !== null) {
            $settings = new ApplicationSetting;
            $settings->forceFill($spec['settings']);
        }
        $model->setRelation('settings', $settings);
        $model->setRelation('destination', e21dDestination());
        $model->setRelation('server', null);
    }
    if (in_array($spec['kind'] ?? '', ['service', 'service_application', 'service_database'], true)) {
        $model->setRelation('destination', e21dDestination());
        $model->setRelation('server', e21dServer());
        if (($spec['kind'] ?? '') === 'service') {
            $model->setRelation('applications', collect());
            $model->setRelation('databases', collect());
        }
    }
    if (($spec['kind'] ?? '') === 'database') {
        $model->setRelation('destination', e21dDestination());
    }

    return $model;
}

function e21dScan(array $spec, Model $owner): ImageScan
{
    $scan = new ImageScan;
    $scan->forceFill([
        'id' => $spec['id'],
        'uuid' => $spec['uuid'],
        'server_id' => 1,
        'image_ref' => $spec['image_ref'],
        'status' => $spec['status'] ?? 'completed',
        'builds_image' => $spec['builds_image'] ?? false,
        'findings' => $spec['findings'] ?? [],
        'summary' => $spec['summary'] ?? [],
        'candidates' => $spec['candidates'] ?? null,
        'base_image_ref' => $spec['base_image_ref'] ?? null,
        'grype_db_built_at' => $spec['grype_db_built_at'] ?? null,
        'scanned_at' => $spec['scanned_at'] ?? E21D_NOW,
        'repo_digest' => $spec['repo_digest'] ?? null,
        'image_id' => $spec['image_id'] ?? 'sha256:'.str_repeat('a', 64),
        'deployment_queue_id' => isset($spec['deployment_queue']) ? $spec['id'] : null,
    ]);
    // A new, unsaved row: the status code then takes its no-history branch
    // instead of querying for an earlier rebuild.
    $scan->exists = false;
    $scan->setRelation('resource', $owner);
    $server = e21dServer();
    if ($spec['transferred_away'] ?? false) {
        $server->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]]);
    }
    $scan->setRelation('server', $server);
    if (isset($spec['deployment_queue'])) {
        $deployment = new ApplicationDeploymentQueue;
        $deployment->forceFill($spec['deployment_queue'] + ['id' => $spec['id']]);
        $deployment->exists = true;
        $scan->setRelation('deploymentQueue', $deployment);
    } else {
        $scan->setRelation('deploymentQueue', null);
    }

    return $scan;
}

function e21dRules(array $spec): RelevanceRules
{
    return new RelevanceRules(IgnoreMatcher::fromIgnores(collect()), (bool) ($spec['count_medium'] ?? false));
}

function e21dFinding(array $o): array
{
    $id = $o['id'];
    $aliases = $o['aliases'] ?? [];
    $severity = $o['severity'] ?? 'high';
    $package = $o['package'] ?? 'openssl';
    $version = $o['version'] ?? '3.0.1';
    $fixedIn = array_key_exists('fixedIn', $o) ? $o['fixedIn'] : '3.0.2';

    return [
        'id' => $id,
        'aliases' => $aliases,
        'severity' => $severity,
        'package' => $package,
        'version' => $version,
        'type' => $o['type'] ?? 'deb',
        'artifactId' => $o['artifactId'] ?? $package.'-'.$version,
        'fixedIn' => $fixedIn,
        'fixState' => $o['fixState'] ?? ($fixedIn === null ? 'not-fixed' : 'fixed'),
        'kev' => (bool) ($o['kev'] ?? false),
        'epss' => $o['epss'] ?? null,
        'risk' => $o['risk'] ?? null,
        'summary' => $o['summary'] ?? 'The package is affected.',
        'layer' => 'app',
        'cvssScore' => $o['cvssScore'] ?? null,
        'title' => ScannerText::storedTitle('', $package, $version, $severity),
        'displayId' => $o['displayId'] ?? Finding::displayIdFor($id, $aliases),
        'namespace' => $o['namespace'] ?? 'debian:distro',
        'matchType' => 'exact',
    ];
}

function e21dOwnerSpec(string $kind, array $attributes, array $extra = []): array
{
    return ['kind' => $kind, 'attributes' => $attributes] + $extra;
}

function e21dStatusCase(string $name, array $ownerSpec, array $scanSpec, array $rules = []): array
{
    $owner = e21dOwner($ownerSpec);
    $scan = e21dScan($scanSpec, $owner);
    $security = SecurityStatus::forScan($scan, e21dRules($rules));

    return [
        'name' => $name,
        'owner' => $ownerSpec,
        'scan' => $scanSpec,
        'rules' => $rules,
        'want' => $security->toArray(),
    ];
}

function e21dSentenceCases(array $ownerSpec, array $scanSpec, array $rules, array $extra = []): array
{
    $owner = e21dOwner($ownerSpec);
    $scan = e21dScan($scanSpec, $owner);
    $security = SecurityStatus::forScan($scan, e21dRules($rules));
    $action = $security->primary();
    $cases = [];

    foreach ([
        'headline' => fn () => SecuritySentences::headline($security),
        'imageSentence' => fn () => SecuritySentences::imageSentence($security, $scan->image_ref, $scan),
        'versionCheckRunning' => fn () => SecuritySentences::versionCheckRunning($scan->image_ref, $scan),
        'noFixAction' => fn () => SecuritySentences::noFixAction($security),
        'attackNote' => fn () => SecuritySentences::attackNote($security),
        'noFixAdvice' => fn () => SecuritySentences::noFixAdvice($security, $extra['noun'] ?? 'this app'),
        'provenance' => fn () => SecuritySentences::provenance($scan, $action, $security, ['fixed_in' => $extra['fixed_in'] ?? null]),
        'whyMore' => fn () => SecuritySentences::whyMore($security->moreFixed),
        'knownIssues' => fn () => SecuritySentences::knownIssues((int) ($extra['known'] ?? $security->exploitedCount)),
    ] as $method => $call) {
        $cases[] = ['method' => $method, 'want' => $call()];
    }
    $cases[] = ['method' => 'lines', 'want' => SecuritySentences::lines($security)];
    $cases[] = ['method' => 'badge', 'want' => SecuritySentences::badge($security->status)];

    foreach ($cases as &$case) {
        $case['owner'] = $ownerSpec;
        $case['scan'] = $scanSpec;
        $case['rules'] = $rules;
        $case['extra'] = $extra;
    }

    return $cases;
}

$fixture = [
    'status' => [],
    'sentences' => [],
    'stored' => [],
    'cards' => [],
    'resource_scans' => [],
    'team' => [],
    'exports' => [],
];

$appOwner = e21dOwnerSpec('application', [
    'id' => 3, 'uuid' => 'app-3', 'name' => 'Shop', 'build_pack' => 'dockerimage',
    'docker_registry_image_name' => 'ghcr.io/acme/shop', 'docker_registry_image_tag' => '1.2.0',
], ['settings' => ['is_image_scan_enabled' => true]]);

$dbOwner = e21dOwnerSpec('database', [
    'id' => 7, 'uuid' => 'db-7', 'name' => 'Primary DB', 'image' => 'postgres:16.2',
], ['database_type' => 'postgresql']);

$dockerfileOwner = e21dOwnerSpec('application', [
    'id' => 4, 'uuid' => 'app-4', 'name' => 'Storefront', 'build_pack' => 'dockerfile',
    'dockerfile' => 'FROM php:8.3-fpm',
], ['settings' => ['is_image_scan_enabled' => true]]);

$builderOwner = e21dOwnerSpec('application', [
    'id' => 5, 'uuid' => 'app-5', 'name' => 'Docs', 'build_pack' => 'nixpacks',
], ['settings' => ['is_image_scan_enabled' => true]]);

$candidatesOK = ['status' => 'ok', 'checked_at' => '2026-12-08T10:00:00+00:00', 'entries' => [
    ['kind' => 'same_tag', 'ref' => 'postgres:16.2', 'better' => true, 'digest' => 'sha256:'.str_repeat('b', 64), 'fixed_ids' => ['CVE-2025-0001'], 'scanned_at' => '2026-12-08T10:00:00+00:00', 'added' => 0],
]];

$pullScan = [
    'id' => 21, 'uuid' => 'scan-21', 'image_ref' => 'postgres:16.2',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0001', 'severity' => 'high', 'package' => 'libpq', 'version' => '16.2', 'fixedIn' => '16.3', 'kev' => true, 'epss' => 0.6, 'cvssScore' => 8.8]),
        e21dFinding(['id' => 'CVE-2025-0002', 'severity' => 'low', 'package' => 'zlib', 'version' => '1.3', 'fixedIn' => null, 'fixState' => 'not-fixed', 'epss' => 0.01]),
    ],
    'candidates' => $candidatesOK,
    'scanned_at' => '2026-12-08T10:00:00+00:00',
];
$fixture['status'][] = e21dStatusCase('database pull_latest update_now', $dbOwner, $pullScan);

$updateCandidates = ['status' => 'ok', 'checked_at' => '2026-12-08T11:00:00+00:00', 'entries' => [
    ['kind' => 'line', 'ref' => 'ghcr.io/acme/shop:1.2.3', 'better' => true, 'fixed_ids' => ['CVE-2025-0010', 'CVE-2025-0011'], 'scanned_at' => '2026-12-08T11:00:00+00:00', 'added' => 1],
]];
$updateScan = [
    'id' => 22, 'uuid' => 'scan-22', 'image_ref' => 'ghcr.io/acme/shop:1.2.0',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0010', 'severity' => 'critical', 'package' => 'express', 'version' => '4.18.0', 'type' => 'npm', 'fixedIn' => '4.19.2', 'epss' => 0.02, 'cvssScore' => 9.1]),
        e21dFinding(['id' => 'CVE-2025-0011', 'severity' => 'medium', 'package' => 'qs', 'version' => '6.11.0', 'type' => 'npm', 'fixedIn' => '6.11.1', 'epss' => 0.2, 'cvssScore' => 5.3]),
    ],
    'candidates' => $updateCandidates,
    'scanned_at' => '2026-12-08T11:00:00+00:00',
    'repo_digest' => 'sha256:'.str_repeat('c', 64),
];
$fixture['status'][] = e21dStatusCase('docker image update_image update_available', $appOwner, $updateScan);

$mixedScan = [
    'id' => 32, 'uuid' => 'scan-32', 'image_ref' => 'ghcr.io/acme/shop:1.2.0',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-1000', 'severity' => 'critical', 'package' => 'express', 'version' => '4.18.0', 'type' => 'npm', 'fixedIn' => '4.19.2', 'kev' => true, 'epss' => 0.7, 'cvssScore' => 9.1]),
        e21dFinding(['id' => 'CVE-2025-1001', 'severity' => 'high', 'package' => 'qs', 'version' => '6.11.0', 'type' => 'npm', 'fixedIn' => null, 'fixState' => 'not-fixed', 'kev' => true, 'epss' => 0.6, 'cvssScore' => 7.4]),
    ],
    'candidates' => ['status' => 'ok', 'checked_at' => '2026-12-08T11:00:00+00:00', 'entries' => [
        ['kind' => 'line', 'ref' => 'ghcr.io/acme/shop:1.2.3', 'better' => true, 'fixed_ids' => ['CVE-2025-1000'], 'scanned_at' => '2026-12-08T11:00:00+00:00'],
    ]],
    'scanned_at' => '2026-12-08T11:00:00+00:00',
];
$fixture['status'][] = e21dStatusCase('exploited without fix', $appOwner, $mixedScan);

$rebuildScan = [
    'id' => 23, 'uuid' => 'scan-23', 'image_ref' => 'storefront:abc1234', 'builds_image' => true,
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0020', 'severity' => 'high', 'package' => 'libxml2', 'version' => '2.11.0', 'fixedIn' => '2.11.5', 'epss' => 0.02, 'cvssScore' => 7.4]),
    ],
    'scanned_at' => '2026-12-08T09:00:00+00:00',
];
$fixture['status'][] = e21dStatusCase('dockerfile rebuild', $dockerfileOwner, $rebuildScan);

$baseCandidates = ['status' => 'ok', 'checked_at' => '2026-12-08T10:30:00+00:00', 'entries' => [], 'base' => [
    'image' => 'php:8.3-fpm', 'status' => 'ok', 'attributable' => 1, 'attributable_ids' => ['CVE-2025-0030'],
    'entries' => [
        ['kind' => 'line', 'ref' => 'php:8.4-fpm', 'better' => true, 'fixed_ids' => ['CVE-2025-0030'], 'scanned_at' => '2026-12-08T10:30:00+00:00'],
    ],
]];
$baseScan = [
    'id' => 24, 'uuid' => 'scan-24', 'image_ref' => 'storefront:abc1234', 'builds_image' => true,
    'base_image_ref' => 'php:8.3-fpm',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0030', 'severity' => 'high', 'package' => 'libssl3', 'version' => '3.0.11', 'fixedIn' => '3.0.13', 'epss' => 0.02, 'cvssScore' => 7.5]),
    ],
    'candidates' => $baseCandidates,
    'scanned_at' => '2026-12-08T10:30:00+00:00',
];
$fixture['status'][] = e21dStatusCase('dockerfile change_base', $dockerfileOwner, $baseScan);

$noFixCandidates = ['status' => 'no_better', 'checked_at' => '2026-12-08T08:00:00+00:00', 'entries' => [
    ['kind' => 'same_tag', 'ref' => 'redis:7.2', 'better' => false, 'fixed_ids' => [], 'scanned_at' => '2026-12-08T08:00:00+00:00'],
    ['kind' => 'major', 'ref' => 'redis:8.0', 'better' => false, 'fixes_problems' => false, 'fixed_ids' => [], 'scanned_at' => '2026-12-08T08:00:00+00:00'],
]];

$noFixScan = [
    'id' => 25, 'uuid' => 'scan-25', 'image_ref' => 'redis:7.2',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0040', 'severity' => 'critical', 'package' => 'redis-server', 'version' => '7.2.1', 'fixedIn' => null, 'fixState' => 'not-fixed', 'kev' => true, 'epss' => 0.7, 'cvssScore' => 9.8]),
    ],
    'candidates' => $noFixCandidates,
    'scanned_at' => '2026-12-08T08:00:00+00:00',
];
$fixture['status'][] = e21dStatusCase('third party no_fix', e21dOwnerSpec('database', ['id' => 8, 'uuid' => 'db-8', 'name' => 'Cache', 'image' => 'redis:7.2'], ['database_type' => 'redis']), $noFixScan);

$builderScan = [
    'id' => 26, 'uuid' => 'scan-26', 'image_ref' => 'docs:abc1234', 'builds_image' => true,
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0050', 'severity' => 'high', 'package' => 'openssl', 'version' => '3.0.1', 'fixedIn' => '3.0.13', 'kev' => true, 'epss' => 0.6, 'cvssScore' => 8.1]),
    ],
    'scanned_at' => '2026-12-08T07:00:00+00:00',
];
$fixture['status'][] = e21dStatusCase('builder no_fix', $builderOwner, $builderScan);

$checkScan = [
    'id' => 27, 'uuid' => 'scan-27', 'image_ref' => 'ghcr.io/acme/shop:1.1.0',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0060', 'severity' => 'critical', 'package' => 'express', 'version' => '4.17.0', 'type' => 'npm', 'fixedIn' => '4.19.2', 'epss' => 0.02, 'cvssScore' => 9.1]),
    ],
    'candidates' => ['status' => 'ok', 'checked_at' => '2026-12-08T06:00:00+00:00', 'entries' => [
        ['kind' => 'line', 'ref' => 'ghcr.io/acme/shop:1.1.4', 'better' => true, 'fixed_ids' => ['CVE-2025-0060'], 'scanned_at' => '2026-12-08T06:00:00+00:00'],
    ]],
    'summary' => ['truncated' => true, 'eol_distro' => ['name' => 'debian', 'version' => '11']],
    'grype_db_built_at' => '2026-11-01T00:00:00+00:00',
    'scanned_at' => '2026-12-01T00:00:00+00:00',
];
$fixture['status'][] = e21dStatusCase('check_needed truncated db outdated stale', $appOwner, $checkScan);

$fixture['status'][] = e21dStatusCase('not_checked failed scan', $appOwner, [
    'id' => 28, 'uuid' => 'scan-28', 'image_ref' => 'ghcr.io/acme/shop:1.2.0', 'status' => 'failed',
]);

$fixture['status'][] = e21dStatusCase('versions unchecked', $appOwner, [
    'id' => 29, 'uuid' => 'scan-29', 'image_ref' => 'ghcr.io/acme/shop:1.2.0',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0070', 'severity' => 'high', 'package' => 'express', 'version' => '4.18.0', 'type' => 'npm', 'fixedIn' => '4.19.2', 'epss' => 0.02, 'cvssScore' => 7.5]),
    ],
    'scanned_at' => '2026-12-08T11:30:00+00:00',
]);

$fixture['status'][] = e21dStatusCase('counted medium', $appOwner, [
    'id' => 30, 'uuid' => 'scan-30', 'image_ref' => 'ghcr.io/acme/shop:1.2.0',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0080', 'severity' => 'medium', 'package' => 'qs', 'version' => '6.11.0', 'type' => 'npm', 'fixedIn' => '6.11.1', 'epss' => 0.01, 'cvssScore' => 5.3]),
    ],
    'candidates' => $updateCandidates,
    'scanned_at' => '2026-12-08T11:00:00+00:00',
], ['count_medium' => true]);

foreach ([
    ['exploited without fix', $appOwner, $mixedScan, [], []],
    ['database pull_latest update_now', $dbOwner, $pullScan, [], ['known' => 2]],
    ['docker image update_available', $appOwner, $updateScan, [], ['fixed_in' => '4.19.2']],
    ['dockerfile rebuild', $dockerfileOwner, $rebuildScan, [], []],
    ['dockerfile change_base', $dockerfileOwner, $baseScan, [], []],
    ['third party no_fix', e21dOwnerSpec('database', ['id' => 8, 'uuid' => 'db-8', 'name' => 'Cache', 'image' => 'redis:7.2'], ['database_type' => 'redis']), $noFixScan, [], []],
    ['builder no_fix', $builderOwner, $builderScan, [], []],
    ['check_needed reasons', $appOwner, $checkScan, [], []],
    ['versions unchecked', $appOwner, [
        'id' => 29, 'uuid' => 'scan-29', 'image_ref' => 'ghcr.io/acme/shop:1.2.0',
        'findings' => [
            e21dFinding(['id' => 'CVE-2025-0070', 'severity' => 'high', 'package' => 'express', 'version' => '4.18.0', 'type' => 'npm', 'fixedIn' => '4.19.2', 'epss' => 0.02, 'cvssScore' => 7.5]),
        ],
        'scanned_at' => '2026-12-08T11:30:00+00:00',
    ], [], []],
] as [$name, $ownerSpec, $scanSpec, $rules, $extra]) {
    foreach (e21dSentenceCases($ownerSpec, $scanSpec, $rules, $extra) as $case) {
        $case['name'] = $name;
        $fixture['sentences'][] = $case;
    }
}

// Sentences without a status.
$fixture['sentences'][] = ['name' => 'checkReason images_unchecked', 'method' => 'checkReason', 'code' => SecurityStatus::REASON_IMAGES_UNCHECKED, 'context' => ['checked' => 1, 'total' => 3], 'want' => SecuritySentences::checkReason(SecurityStatus::REASON_IMAGES_UNCHECKED, ['checked' => 1, 'total' => 3])];
$fixture['sentences'][] = ['name' => 'checkReason stale', 'method' => 'checkReason', 'code' => SecurityStatus::REASON_STALE, 'context' => ['time' => '2026-12-08T10:00:00+00:00'], 'want' => SecuritySentences::checkReason(SecurityStatus::REASON_STALE, ['time' => '2026-12-08T10:00:00+00:00'])];
$fixture['sentences'][] = ['name' => 'imagesNeedingUpdate', 'method' => 'imagesNeedingUpdate', 'count' => 2, 'total' => 3, 'want' => SecuritySentences::imagesNeedingUpdate(2, 3)];
$fixture['sentences'][] = ['name' => 'database confirmation', 'method' => 'databaseUpdateConfirmation', 'db' => 'PostgreSQL', 'from' => '16.2', 'to' => '16.3', 'want' => SecuritySentences::databaseUpdateConfirmation('PostgreSQL', '16.2', '16.3')];
$fixture['sentences'][] = ['name' => 'registry name', 'method' => 'registryName', 'ref' => 'ghcr.io/acme/shop:1.2.0', 'want' => SecuritySentences::registryName('ghcr.io/acme/shop:1.2.0')];
$fixture['sentences'][] = ['name' => 'short digest', 'method' => 'shortDigest', 'digest' => 'sha256:'.str_repeat('d', 64), 'want' => SecuritySentences::shortDigest('sha256:'.str_repeat('d', 64))];

// Stored statuses combined without the findings.
$appForStored = e21dOwner($appOwner);
$appScanOne = e21dScan($updateScan, e21dOwner($appOwner));
$appScanOne->summary = ['security' => SecurityStatus::forScan($appScanOne, e21dRules([]))->toArray()];
$appScanTwo = e21dScan($noFixScan, e21dOwner(e21dOwnerSpec('database', ['id' => 8, 'uuid' => 'db-8', 'name' => 'Cache', 'image' => 'redis:7.2'], ['database_type' => 'redis'])));
$appScanTwo->summary = ['security' => SecurityStatus::forScan($appScanTwo, e21dRules([]))->toArray()];
$scans = collect([ResourceScans::key($appForStored) => collect([$appScanOne, $appScanTwo])]);
$stored = SecurityStatus::storedMany(collect([$appForStored]), $scans)[ResourceScans::key($appForStored)];
$fixture['stored'][] = [
    'name' => 'two stored statuses combine',
    'owner' => $appOwner,
    'scans' => [
        ['owner' => $appOwner, 'scan' => $updateScan],
        ['owner' => e21dOwnerSpec('database', ['id' => 8, 'uuid' => 'db-8', 'name' => 'Cache', 'image' => 'redis:7.2'], ['database_type' => 'redis']), 'scan' => $noFixScan],
    ],
    'want' => $stored->toArray(),
];

$composeOwnerSpec = e21dOwnerSpec('application', [
    'id' => 9, 'uuid' => 'app-9', 'name' => 'Stack', 'build_pack' => 'dockercompose',
    'docker_compose_raw' => "services:\n  web:\n    image: nginx:1.25\n  worker:\n    image: acme/worker:2.0\n",
], ['settings' => ['is_image_scan_enabled' => true]]);
$composeOwner = e21dOwner($composeOwnerSpec);
$composeOwner->exists = false;
$composeScan = e21dScan([
    'id' => 31, 'uuid' => 'scan-31', 'image_ref' => 'nginx:1.25',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0090', 'severity' => 'high', 'package' => 'nginx', 'version' => '1.25.0', 'fixedIn' => '1.25.4', 'epss' => 0.02, 'cvssScore' => 7.5]),
    ],
    'candidates' => ['status' => 'ok', 'checked_at' => '2026-12-08T09:00:00+00:00', 'entries' => [
        ['kind' => 'line', 'ref' => 'nginx:1.27', 'better' => true, 'fixed_ids' => ['CVE-2025-0090'], 'scanned_at' => '2026-12-08T09:00:00+00:00'],
    ]],
    'scanned_at' => '2026-12-08T09:00:00+00:00',
], $composeOwner);
$composeScan->summary = ['security' => SecurityStatus::forScan($composeScan, e21dRules([]))->toArray()];
$composeStored = SecurityStatus::storedMany(
    collect([$composeOwner]),
    collect([ResourceScans::key($composeOwner) => collect([$composeScan])]),
)[ResourceScans::key($composeOwner)];
$fixture['stored'][] = [
    'name' => 'compose app with one unchecked image',
    'owner' => $composeOwnerSpec,
    'scans' => [['owner' => $composeOwnerSpec, 'scan' => [
        'id' => 31, 'uuid' => 'scan-31', 'image_ref' => 'nginx:1.25',
        'findings' => [
            e21dFinding(['id' => 'CVE-2025-0090', 'severity' => 'high', 'package' => 'nginx', 'version' => '1.25.0', 'fixedIn' => '1.25.4', 'epss' => 0.02, 'cvssScore' => 7.5]),
        ],
        'candidates' => ['status' => 'ok', 'checked_at' => '2026-12-08T09:00:00+00:00', 'entries' => [
            ['kind' => 'line', 'ref' => 'nginx:1.27', 'better' => true, 'fixed_ids' => ['CVE-2025-0090'], 'scanned_at' => '2026-12-08T09:00:00+00:00'],
        ]],
        'scanned_at' => '2026-12-08T09:00:00+00:00',
    ]]],
    'want' => $composeStored->toArray(),
];

// Service merge of two updates of the same tag.
$serviceSpec = e21dOwnerSpec('service', ['id' => 40, 'uuid' => 'svc-40', 'name' => 'Automation']);
$service = e21dOwner($serviceSpec);
$members = [];
foreach ([['id' => 41, 'name' => 'n8n', 'uuid' => 'sa-41'], ['id' => 42, 'name' => 'n8n runners', 'uuid' => 'sa-42']] as $index => $memberData) {
    $id = $memberData['id'];
    $name = $memberData['name'];
    $uuid = $memberData['uuid'];
    $memberSpec = e21dOwnerSpec('service_application', [
        'id' => $id, 'uuid' => $uuid, 'name' => strtolower(str_replace(' ', '-', $name)), 'human_name' => $name,
        'image' => 'docker.n8n.io/n8nio/n8n:2.9.0', 'service_id' => 40,
    ]);
    $member = e21dOwner($memberSpec);
    $member->setRelation('service', $service);
    $memberScan = e21dScan([
        'id' => 50 + $index, 'uuid' => 'scan-'.(50 + $index), 'image_ref' => 'docker.n8n.io/n8nio/n8n:2.9.0',
        'findings' => [
            e21dFinding(['id' => 'CVE-2025-010'.$index, 'severity' => 'high', 'package' => 'npm', 'version' => '10.0.0', 'type' => 'npm', 'fixedIn' => '10.1.0', 'epss' => 0.02, 'cvssScore' => 7.5]),
        ],
        'candidates' => ['status' => 'ok', 'checked_at' => '2026-12-08T09:30:00+00:00', 'entries' => [
            ['kind' => 'line', 'ref' => 'docker.n8n.io/n8nio/n8n:2.10.4', 'better' => true, 'fixed_ids' => ['CVE-2025-010'.$index], 'scanned_at' => '2026-12-08T09:30:00+00:00'],
        ]],
        'scanned_at' => '2026-12-08T09:30:00+00:00',
    ], $member);
    $memberScan->summary = ['security' => SecurityStatus::forScan($memberScan, e21dRules([]))->toArray()];
    $members[] = $member;
    $service->setRelation('applications', collect($members));
    $scans->put(ResourceScans::key($member), collect([$memberScan]));
}
$service->setRelation('databases', collect());
$merged = SecurityStatus::storedMany(collect([$service]), $scans)[ResourceScans::key($service)];
$fixture['stored'][] = [
    'name' => 'service merges two updates',
    'owner' => $serviceSpec,
    'members' => array_map(fn (int $index): array => [
        'owner' => e21dOwnerSpec('service_application', [
            'id' => 41 + $index, 'uuid' => 'sa-'.(41 + $index), 'name' => $index === 0 ? 'n8n' : 'n8n-runners',
            'human_name' => $index === 0 ? 'n8n' : 'n8n runners',
            'image' => 'docker.n8n.io/n8nio/n8n:2.9.0', 'service_id' => 40,
        ]),
        'scan' => [
            'id' => 50 + $index, 'uuid' => 'scan-'.(50 + $index), 'image_ref' => 'docker.n8n.io/n8nio/n8n:2.9.0',
            'findings' => [
                e21dFinding(['id' => 'CVE-2025-010'.$index, 'severity' => 'high', 'package' => 'npm', 'version' => '10.0.0', 'type' => 'npm', 'fixedIn' => '10.1.0', 'epss' => 0.02, 'cvssScore' => 7.5]),
            ],
            'candidates' => ['status' => 'ok', 'checked_at' => '2026-12-08T09:30:00+00:00', 'entries' => [
                ['kind' => 'line', 'ref' => 'docker.n8n.io/n8nio/n8n:2.10.4', 'better' => true, 'fixed_ids' => ['CVE-2025-010'.$index], 'scanned_at' => '2026-12-08T09:30:00+00:00'],
            ]],
            'scanned_at' => '2026-12-08T09:30:00+00:00',
        ],
    ], range(0, 1)),
    'scans' => [],
    'want' => $merged->toArray(),
];

$dbUpdateOwner = $dbOwner;
$dbUpdateScan = [
    'id' => 33, 'uuid' => 'scan-33', 'image_ref' => 'postgres:16.2',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-1100', 'severity' => 'high', 'package' => 'libpq', 'version' => '16.2', 'fixedIn' => '16.3', 'epss' => 0.02, 'cvssScore' => 7.5]),
    ],
    'candidates' => ['status' => 'ok', 'checked_at' => '2026-12-08T10:00:00+00:00', 'entries' => [
        ['kind' => 'line', 'ref' => 'postgres:16.3', 'better' => true, 'fixed_ids' => ['CVE-2025-1100'], 'scanned_at' => '2026-12-08T10:00:00+00:00'],
    ]],
    'scanned_at' => '2026-12-08T10:00:00+00:00',
];
$dbMajorScan = $dbUpdateScan;
$dbMajorScan['id'] = 34;
$dbMajorScan['uuid'] = 'scan-34';
$dbMajorScan['candidates'] = ['status' => 'ok', 'checked_at' => '2026-12-08T10:00:00+00:00', 'entries' => [
    ['kind' => 'line', 'ref' => 'postgres:17.0', 'better' => true, 'fixed_ids' => ['CVE-2025-1100'], 'scanned_at' => '2026-12-08T10:00:00+00:00'],
]];

// Cards.
$user = new User;
$user->forceFill(['id' => 1, 'name' => 'Jane Cooper', 'email' => 'jane@example.com']);
$user->exists = true;

foreach ([
    ['exploited without fix', $appOwner, $mixedScan],
    ['database pull_latest', $dbOwner, $pullScan],
    ['docker image update', $appOwner, $updateScan],
    ['builder no_fix', $builderOwner, $builderScan],
    ['check_needed', $appOwner, $checkScan],
    ['database patch update', $dbUpdateOwner, $dbUpdateScan],
    ['database major update', $dbUpdateOwner, $dbMajorScan],
] as [$name, $ownerSpec, $scanSpec]) {
    $owner = e21dOwner($ownerSpec);
    $scan = e21dScan($scanSpec, $owner);
    $security = SecurityStatus::forScan($scan, e21dRules([]));
    $card = SecurityCard::for($owner, $security, collect([$owner]), collect([$scan]), $user);
    $fixture['cards'][] = [
        'name' => $name,
        'owner' => $ownerSpec,
        'scan' => $scanSpec,
        'want' => $card,
    ];
}

$fixture['cards'][] = [
    'name' => 'cvss severity',
    'method' => 'cvssSeverity',
    'scores' => [9.0, 8.9, 7.0, 4.0, 0.1, 0.0],
    'want' => array_map(fn (float $score): string => SecurityCard::cvssSeverity($score), [9.0, 8.9, 7.0, 4.0, 0.1, 0.0]),
];

// Resource scan helpers.
foreach ([
    ['advisory CVE', 'advisoryUrl', 'CVE-2025-1234', ResourceScans::advisoryUrl('CVE-2025-1234')],
    ['advisory GHSA', 'advisoryUrl', 'GHSA-abcd-1234-wxyz', ResourceScans::advisoryUrl('GHSA-abcd-1234-wxyz')],
    ['advisory other', 'advisoryUrl', 'OSV-2025-1', ResourceScans::advisoryUrl('OSV-2025-1')],
    ['advisory invalid', 'advisoryUrl', 'bad id', ResourceScans::advisoryUrl('bad id')],
    ['exploit low', 'exploitLikelihood', 0.05, ResourceScans::exploitLikelihood(0.05)],
    ['exploit medium', 'exploitLikelihood', 0.2, ResourceScans::exploitLikelihood(0.2)],
    ['exploit high', 'exploitLikelihood', 0.5, ResourceScans::exploitLikelihood(0.5)],
    ['exploit none', 'exploitLikelihood', null, ResourceScans::exploitLikelihood(null)],
    ['image name', 'imageName', 'ghcr.io/acme/shop:1.2.0@sha256:'.str_repeat('e', 64), ScanImage::imageName('ghcr.io/acme/shop:1.2.0@sha256:'.str_repeat('e', 64))],
] as [$name, $method, $input, $want]) {
    $fixture['resource_scans'][] = ['name' => $name, 'method' => $method, 'input' => $input, 'want' => $want];
}

foreach ([
    ['configured image', $dbOwner, null, ResourceScans::configuredImage(e21dOwner($dbOwner))],
    ['current image docker image', $appOwner, null, ResourceScans::currentImageRef(e21dOwner($appOwner))],
    ['current image dockerfile', $dockerfileOwner, null, ResourceScans::currentImageRef(e21dOwner($dockerfileOwner))],
    ['runs other image', $dbOwner, $pullScan, ResourceScans::runsOtherImage(e21dScan($pullScan, e21dOwner($dbOwner)), e21dOwner($dbOwner))],
] as [$name, $ownerSpec, $scanSpec, $want]) {
    $fixture['resource_scans'][] = ['name' => $name, 'method' => 'value', 'owner' => $ownerSpec, 'scan' => $scanSpec, 'want' => $want];
}

$fixture['resource_scans'][] = [
    'name' => 'summary for',
    'method' => 'summaryFor',
    'findings' => [
        e21dFinding(['id' => 'CVE-2025-0200', 'package' => 'openssl']),
    ],
    'eol' => ['name' => 'debian', 'version' => '11'],
    'truncated' => true,
    'want' => ResourceScans::summaryFor(
        [Finding::fromArray(e21dFinding(['id' => 'CVE-2025-0200', 'package' => 'openssl']))],
        IgnoreMatcher::fromIgnores(collect()),
        ['name' => 'debian', 'version' => '11'],
        true,
    ),
];

$composeForHelpers = e21dOwner($composeOwnerSpec);
$fixture['resource_scans'][] = [
    'name' => 'compose service names',
    'method' => 'composeServiceNames',
    'owner' => $composeOwnerSpec,
    'want' => ResourceScans::composeServiceNames($composeForHelpers),
];
$fixture['resource_scans'][] = [
    'name' => 'unchecked compose refs',
    'method' => 'uncheckedComposeRefs',
    'owner' => $composeOwnerSpec,
    'scan' => ['id' => 31, 'uuid' => 'scan-31', 'image_ref' => 'nginx:1.25', 'findings' => [], 'scanned_at' => '2026-12-08T09:00:00+00:00'],
    'want' => ResourceScans::uncheckedComposeRefs($composeForHelpers, collect([e21dScan(['id' => 31, 'uuid' => 'scan-31', 'image_ref' => 'nginx:1.25', 'findings' => [], 'scanned_at' => '2026-12-08T09:00:00+00:00'], $composeForHelpers)])),
];

// Team page helpers.
foreach (['one update', 'two updates', 'check needed', 'not checked'] as $index => $name) {
    $ownerSpec = [$appOwner, $appOwner, $appOwner, $appOwner][$index];
    $scanSpec = [$updateScan, $updateScan, $checkScan, ['id' => 99, 'uuid' => 'scan-99', 'image_ref' => 'ghcr.io/acme/shop:1.2.0', 'status' => 'failed']][$index];
    $owner = e21dOwner($ownerSpec);
    $scan = e21dScan($scanSpec, $owner);
    $security = SecurityStatus::forScan($scan, e21dRules([]));
    $fixture['team'][] = [
        'name' => $name,
        'owner' => $ownerSpec,
        'scan' => $scanSpec,
        'images' => ['update' => 1, 'total' => 3],
        'want' => [
            'label' => TeamVulnerabilities::statusLabel($security->status),
            'imagesLine' => TeamVulnerabilities::imagesLine($security, ['update' => 1, 'total' => 3]),
            'action' => TeamVulnerabilities::action($security),
        ],
    ];
}

foreach (['CVE-2025-1234', '  "CVE-2025-1234"  ', str_repeat('a b ', 40), 'Package_Name'] as $term) {
    $fixture['team'][] = [
        'name' => 'search term',
        'method' => 'searchTerm',
        'input' => $term,
        'want' => TeamVulnerabilities::searchTerm($term),
    ];
}
foreach ([
    ['critical', 'Critical'], ['high', 'High'], ['medium', 'Medium'], ['low', 'Low'], ['weird', 'Unknown'],
] as [$severity, $_]) {
    $fixture['team'][] = [
        'name' => 'severity '.$severity,
        'method' => 'severityOf',
        'finding' => e21dFinding(['id' => 'CVE-2025-1', 'severity' => $severity]),
        'want' => TeamVulnerabilities::severityOf(Finding::fromArray(e21dFinding(['id' => 'CVE-2025-1', 'severity' => $severity]))),
    ];
}

// Exports.
$cells = new ExportCells;
$fixture['exports'][] = ['method' => 'markdownCell', 'input' => " a|b\r\nc\\d ", 'want' => $cells->markdown(" a|b\r\nc\\d ")];
$fixture['exports'][] = ['method' => 'csvCell', 'input' => '=SUM(A1)', 'want' => $cells->csv('=SUM(A1)')];
$fixture['exports'][] = ['method' => 'csvCell', 'input' => 'plain', 'want' => $cells->csv('plain')];
$fixture['exports'][] = ['method' => 'csvCell', 'input' => true, 'want' => $cells->csv(true)];
$fixture['exports'][] = ['method' => 'csvCell', 'input' => 12, 'want' => $cells->csv(12)];
$fixture['exports'][] = ['method' => 'markdownLink', 'input' => ['Shop [EU]', 'https://example.test/a b(c)'], 'want' => $cells->markdownLink('Shop [EU]', 'https://example.test/a b(c)')];
$fixture['exports'][] = ['method' => 'markdownLink', 'input' => ['Shop', null], 'want' => $cells->markdownLink('Shop', null)];
$fixture['exports'][] = ['method' => 'csvDocument', 'input' => [['a', 'with space'], [['1', 'x,y'], ['2', 'say "hi"']]], 'want' => $cells->csvDocument(['a', 'with space'], [['1', 'x,y'], ['2', 'say "hi"']])];
$fixture['exports'][] = ['method' => 'markdownTable', 'input' => ['Issues', ['ID', 'Note'], [['CVE-1', 'a|b']]], 'want' => $cells->markdownTable('Issues', ['ID', 'Note'], [['CVE-1', 'a|b']])];

$exportFindings = [
    e21dFinding(['id' => 'CVE-2025-0300', 'severity' => 'critical', 'package' => 'openssl', 'version' => '3.0.1', 'fixedIn' => '3.0.13', 'kev' => true, 'epss' => 0.4, 'cvssScore' => 9.1, 'aliases' => ['GHSA-aaaa-bbbb-cccc'], 'summary' => 'A very serious issue.']),
    e21dFinding(['id' => 'GHSA-dddd-eeee-ffff', 'severity' => 'medium', 'package' => 'qs', 'version' => '6.11.0', 'type' => 'npm', 'fixedIn' => null, 'fixState' => 'not-fixed', 'epss' => 0.02, 'cvssScore' => 5.3]),
];
$exportRows = [
    ['finding' => Finding::fromArray($exportFindings[0]), 'state' => 'fixed', 'ignore' => null, 'image' => 'ghcr.io/acme/shop:1.2.0'],
    ['finding' => Finding::fromArray($exportFindings[1]), 'state' => 'no_fix', 'ignore' => null, 'image' => 'ghcr.io/acme/shop:1.2.0'],
];
$fixture['exports'][] = ['method' => 'findingsMarkdown', 'rows' => $exportRows, 'title' => 'Findings', 'with_image' => true, 'ignored' => false, 'want' => FindingsExport::markdown('Findings', $exportRows, true, false)];
$fixture['exports'][] = ['method' => 'findingsIds', 'rows' => $exportRows, 'want' => FindingsExport::ids($exportRows)];
$fixture['exports'][] = ['method' => 'findingsCsv', 'rows' => $exportRows, 'states' => TeamVulnerabilities::STATE_LABELS, 'want' => FindingsExport::csv($exportRows, TeamVulnerabilities::STATE_LABELS)];
$fixture['exports'][] = ['method' => 'findingsJson', 'rows' => $exportRows, 'states' => TeamVulnerabilities::STATE_LABELS, 'resource' => ['name' => 'Shop', 'uuid' => 'app-3'], 'want' => FindingsExport::json(['name' => 'Shop', 'uuid' => 'app-3'], $exportRows, TeamVulnerabilities::STATE_LABELS)];

$fleetRows = collect([
    [
        'resource' => e21dOwner($appOwner),
        'project' => (object) ['name' => 'Commerce'],
        'environment' => (object) ['name' => 'production'],
        'server' => (object) ['name' => 'golden'],
        'link' => 'https://example.test/project/app',
        'scans' => collect([(object) ['scanned_at' => Carbon::parse('2026-12-08T10:00:00+00:00')]]),
        'security' => SecurityStatus::forScan(e21dScan($updateScan, e21dOwner($appOwner)), e21dRules([])),
        'images' => ['update' => 1, 'total' => 2],
    ],
]);
$fleetEntries = FleetExport::entries($fleetRows, false, TeamVulnerabilities::STATE_LABELS);
$fixture['exports'][] = ['method' => 'fleetEntries', 'flavor' => 'update', 'want' => $fleetEntries];
$fixture['exports'][] = ['method' => 'fleetMarkdown', 'flavor' => 'update', 'want' => FleetExport::markdown('Fleet', $fleetEntries, false)];
$fixture['exports'][] = ['method' => 'fleetCsv', 'flavor' => 'update', 'want' => FleetExport::csv($fleetEntries, false)];
$fixture['exports'][] = ['method' => 'fleetJson', 'flavor' => 'update', 'want' => FleetExport::json(['title' => 'Fleet'], $fleetEntries)];

$fleetSearchRows = collect([
    [
        'resource' => e21dOwner($appOwner),
        'project' => null,
        'environment' => null,
        'server' => null,
        'link' => null,
        'scans' => collect(),
        'security' => SecurityStatus::forScan(e21dScan($updateScan, e21dOwner($appOwner)), e21dRules([])),
        'images' => ['update' => 0, 'total' => 0],
        'match' => ['id' => 'CVE-2025-0010', 'severity' => 'critical', 'package' => 'express', 'version' => '4.18.0', 'state' => 'fixed', 'fixedIn' => '4.19.2', 'more' => 2],
    ],
]);
$fleetSearch = FleetExport::entries($fleetSearchRows, true, TeamVulnerabilities::STATE_LABELS);
$fixture['exports'][] = ['method' => 'fleetEntries', 'flavor' => 'search', 'want' => $fleetSearch];
$fixture['exports'][] = ['method' => 'fleetMarkdown', 'flavor' => 'search', 'want' => FleetExport::markdown('Fleet', $fleetSearch, true)];
$fixture['exports'][] = ['method' => 'fleetCsv', 'flavor' => 'search', 'want' => FleetExport::csv($fleetSearch, true)];

echo json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE), "\n";
