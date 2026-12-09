<?php

/**
 * Records what the PHP Sentinel clients and aggregators produce, so the Go port
 * (E-24) can prove the same fleet metrics, traffic views, and aggregates from
 * the same recorded Sentinel HTTP bodies.
 *
 * Usage:
 *   php go/internal/sentinel/testdata/gen_fixtures.php /path/to/coolify/vendor/autoload.php
 *
 * The script needs no database: every Sentinel response is read from
 * testdata/bodies and served through a fake client.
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
    ],
    'cache.default' => 'array',
    'logging.default' => 'stderr',
]);

use App\Data\Traffic\TrafficOverviewData;
use App\Models\Server;
use App\Services\FleetMetricsAggregator;
use App\Services\SentinelMetricsClient;
use App\Services\SentinelTrafficClient;
use App\Services\TrafficAnalyticsAggregator;
use App\Support\Metrics\PressureLevel;
use Carbon\Carbon;

Carbon::setTestNow(Carbon::parse('2026-05-04T12:34:56Z', 'UTC'));

$bodiesDir = __DIR__.'/bodies';
$bodies = [];
foreach (glob($bodiesDir.'/*.json') as $file) {
    $bodies[basename($file, '.json')] = file_get_contents($file);
}

/** Path => body content, without the query string. */
$byPath = [
    '/api/summary' => 'metrics_summary',
    '/api/containers/current' => 'metrics_containers',
    '/api/cpu/history' => 'metrics_cpu_history',
    '/api/memory/history' => 'metrics_memory_history',
    '/api/disk/history' => 'metrics_disk_history',
    '/api/load/history' => 'metrics_load_history',
    '/api/network/history' => 'metrics_network_history',
    '/api/traffic/overview' => 'traffic_overview',
    '/api/traffic/paths' => 'traffic_paths',
    '/api/traffic/series' => 'traffic_series',
    '/api/traffic/attribution' => 'traffic_attribution',
    '/api/traffic/apps' => 'traffic_apps',
    '/api/traffic/dashboard' => 'traffic_dashboard',
    '/api/resource/uuid-app/traffic/overview' => 'resource_overview',
    '/api/resource/uuid-app/traffic/paths' => 'resource_paths',
    '/api/resource/uuid-app/traffic/series' => 'resource_series',
    '/api/resource/uuid-app/traffic/dashboard' => 'resource_dashboard',
    '/api/resource/uuid-app/traffic/breakdown/status' => 'resource_status',
    '/api/resource/uuid-app/traffic/breakdown/city' => 'resource_city',
    '/api/resource/uuid-app/traffic/breakdown/referer' => 'resource_referer',
    '/api/resource/uuid-app/traffic/breakdown/browser' => 'resource_browser',
];

foreach (['status', 'city', 'referer', 'browser'] as $dimension) {
    $byPath["/api/traffic/breakdown/{$dimension}"] = "traffic_{$dimension}";
}

foreach ([
    'uuid-app' => 'uuid',
    'uuid-shop' => 'shop',
] as $key => $suffix) {
    $byPath["/api/app/{$key}/traffic/overview"] = "app_{$suffix}_overview";
    $byPath["/api/app/{$key}/traffic/paths"] = "app_{$suffix}_paths";
    $byPath["/api/app/{$key}/traffic/series"] = "app_{$suffix}_series";
    $byPath["/api/app/{$key}/traffic/dashboard"] = "traffic_dashboard";
    foreach (['status', 'city', 'referer', 'browser'] as $dimension) {
        $byPath["/api/app/{$key}/traffic/breakdown/{$dimension}"] = "app_{$suffix}_{$dimension}";
    }
}

$byPath['/api/app/uuid-app-preview-3/traffic/overview'] = 'app_preview_overview';
$byPath['/api/app/uuid-app-preview-3/traffic/paths'] = 'app_preview_paths';
$byPath['/api/app/uuid-app-preview-3/traffic/series'] = 'app_preview_series';
foreach (['status', 'city', 'referer', 'browser'] as $dimension) {
    $byPath["/api/app/uuid-app-preview-3/traffic/breakdown/{$dimension}"] = "app_preview_{$dimension}";
}

class E24FakeMetrics extends SentinelMetricsClient
{
    /** @var array<int, string> */
    public array $urls = [];

    /** @param array<string, string> $bodies */
    public function __construct(Server $server, private array $bodies)
    {
        parent::__construct($server);
    }

    protected function raw(string $url): string
    {
        $this->urls[] = $url;
        $path = parse_url($url, PHP_URL_PATH);
        if (! array_key_exists($path, $this->bodies)) {
            throw new RuntimeException("No recorded body for {$url}");
        }

        return $this->bodies[$path];
    }
}

class E24FakeTraffic extends SentinelTrafficClient
{
    /** @var array<int, string> */
    public array $urls = [];

    /** @param array<string, string> $bodies */
    public function __construct(Server $server, private array $bodies)
    {
        parent::__construct($server);
    }

    protected function raw(string $url): string
    {
        $this->urls[] = $url;
        $path = parse_url($url, PHP_URL_PATH);
        if (! array_key_exists($path, $this->bodies)) {
            throw new RuntimeException("No recorded body for {$url}");
        }

        return $this->bodies[$path];
    }
}

function e24BodyMap(array $byPath, array $bodies): array
{
    $map = [];
    foreach ($byPath as $path => $name) {
        $map[$path] = $bodies[$name];
    }

    return $map;
}

function e24Points(array $rows): array
{
    return array_map(fn (array $row): array => [$row[0], $row[1]], $rows);
}

function e24BreakdownRows(array $rows): array
{
    return array_map(function ($row): array {
        $row = is_object($row) ? $row->toArray() : $row;
        $out = [
            'value' => $row['value'],
            'requests' => $row['requests'],
            'bytesOut' => $row['bytesOut'],
        ];
        if (($row['lat'] ?? null) !== null) {
            $out['lat'] = $row['lat'];
        }
        if (($row['lon'] ?? null) !== null) {
            $out['lon'] = $row['lon'];
        }

        return $out;
    }, $rows);
}

function e24Overview(TrafficOverviewData $overview): array
{
    return $overview->toArray();
}

$bodyMap = e24BodyMap($byPath, $bodies);
$fixtureServer = new Server;
$fixtureServer->uuid = 'server-e24';

// ---------------------------------------------------------------- metrics

$metrics = new E24FakeMetrics($fixtureServer, $bodyMap);
$metricsFixtures = ['now' => '2026-05-04T12:34:56Z'];

$metrics->urls = [];
$summary = $metrics->summary();
$metricsFixtures['summary'] = ['value' => $summary, 'urls' => $metrics->urls];

$metrics->urls = [];
$containers = $metrics->containersCurrent();
$metricsFixtures['containers'] = ['value' => $containers, 'urls' => $metrics->urls];

$metricsFixtures['history'] = [];
foreach ([
    'cpu_7d' => ['cpu', '7d'],
    'memory_24h' => ['memory', '24h'],
    'disk_30d' => ['disk', '30d'],
    'load_24h' => ['load', '24h'],
] as $name => [$metric, $range]) {
    $metrics->urls = [];
    $rows = $metrics->history($metric, $range);
    $metricsFixtures['history'][$name] = ['points' => e24Points($rows), 'urls' => $metrics->urls];
}

$metrics->urls = [];
$network = $metrics->networkHistory('7d');
$metricsFixtures['network_7d'] = [
    'rx' => e24Points($network['rx']),
    'tx' => e24Points($network['tx']),
    'urls' => $metrics->urls,
];

$metricsFixtures['range'] = [];
foreach (['24h', '7d', '30d'] as $range) {
    $metricsFixtures['range'][$range] = [
        'from' => SentinelMetricsClient::rangeFrom($range),
        'bucket_ms' => SentinelMetricsClient::bucketMs($range),
    ];
}

$metricsFixtures['root_mounts'] = [
    ['rows' => json_decode($bodies['metrics_summary'], true)['disk'], 'want' => SentinelMetricsClient::rootMountName(json_decode($bodies['metrics_summary'], true)['disk'])],
    ['rows' => [['mount' => '/home', 'used' => 1]], 'want' => SentinelMetricsClient::rootMountName([['mount' => '/home', 'used' => 1]])],
    ['rows' => [['mount' => '/opt'], ['mount' => '/srv']], 'want' => SentinelMetricsClient::rootMountName([['mount' => '/opt'], ['mount' => '/srv']])],
    ['rows' => [['used' => 1], ['used' => 2]], 'want' => SentinelMetricsClient::rootMountName([['used' => 1], ['used' => 2]])],
];

// ---------------------------------------------------------------- fleet

$fleetRows = [
    ['name' => 'alpha', 'online' => true, 'reporting' => true, 'cpu' => 12.5, 'memUsed' => 4294967296, 'memTotal' => 17179869184, 'diskUsed' => 900, 'diskTotal' => 1000, 'diskPercent' => 90.0, 'netRx' => 100.5, 'netTx' => 50.25, 'load1' => 1.2, 'containers' => 3],
    ['name' => 'beta', 'online' => true, 'reporting' => true, 'cpu' => 88.0, 'memUsed' => 15461882265, 'memTotal' => 17179869184, 'diskUsed' => null, 'diskTotal' => null, 'diskPercent' => null, 'netRx' => 0.0, 'netTx' => 0.0, 'load1' => 2.5, 'containers' => 2],
    ['name' => 'gamma', 'online' => true, 'reporting' => false, 'cpu' => null, 'memUsed' => null, 'memTotal' => null, 'diskUsed' => null, 'diskTotal' => null, 'diskPercent' => null, 'netRx' => null, 'netTx' => null, 'load1' => null, 'containers' => 0],
    ['name' => 'delta', 'online' => false, 'reporting' => false, 'cpu' => 80.0, 'memUsed' => 1, 'memTotal' => 2, 'diskUsed' => 1, 'diskTotal' => 2, 'diskPercent' => 50.0, 'netRx' => 1.0, 'netTx' => 1.0, 'load1' => 5.0, 'containers' => 9],
    ['name' => 'epsilon', 'online' => true, 'reporting' => true, 'cpu' => null, 'memUsed' => null, 'memTotal' => null, 'diskUsed' => 10, 'diskTotal' => 100, 'diskPercent' => 95.0, 'netRx' => 5.0, 'netTx' => 7.5, 'load1' => null, 'containers' => 1],
];

$seriesPerServer = [
    [[100, 1.5], [200, 2.0]],
    [[100, 3.0], [300, 4.0]],
];

$rankContainers = [
    ['id' => 'a', 'cpu' => 10.0, 'memUsed' => 300, 'diskBytes' => 5, 'net' => 1.0],
    ['id' => 'b', 'cpu' => 40.0, 'memUsed' => 100, 'diskBytes' => 50, 'net' => 3.0],
    ['id' => 'c', 'cpu' => null, 'memUsed' => null, 'diskBytes' => null, 'net' => null],
    ['id' => 'd', 'cpu' => 40.0, 'memUsed' => 200, 'diskBytes' => 5, 'net' => 2.0],
];

$fleetFixtures = [
    'rows' => $fleetRows,
    'kpis' => FleetMetricsAggregator::fleetKpis($fleetRows),
    'sum_series' => [
        ['mode' => 'sum', 'series' => $seriesPerServer, 'want' => FleetMetricsAggregator::sumSeriesByBucket($seriesPerServer, 'sum')],
        ['mode' => 'avg', 'series' => $seriesPerServer, 'want' => FleetMetricsAggregator::sumSeriesByBucket($seriesPerServer, 'avg')],
    ],
    'rank' => [],
];

foreach (['cpu', 'memory', 'disk', 'network'] as $metric) {
    $fleetFixtures['rank'][] = [
        'metric' => $metric,
        'limit' => 3,
        'containers' => $rankContainers,
        'want' => FleetMetricsAggregator::rankContainers($rankContainers, $metric, 3),
    ];
}

$pressureFixtures = [];
foreach ([null, 12.5, 69.9, 70.0, 89.9, 90.0, 100.0] as $percent) {
    foreach (['cpu', 'disk'] as $kind) {
        $level = PressureLevel::for($percent, $kind);
        $pressureFixtures[] = [
            'percent' => $percent,
            'kind' => $kind,
            'level' => $level,
            'text' => PressureLevel::textClass($level),
            'bar' => PressureLevel::barClass($level),
        ];
    }
}

// ---------------------------------------------------------------- traffic

$traffic = new E24FakeTraffic($fixtureServer, $bodyMap);
$dimensions = ['status', 'city', 'referer', 'browser'];
$domainForKey = fn (string $key): ?string => match ($key) {
    'uuid-app' => 'app.example.com',
    'uuid-shop' => 'shop.example.com',
    default => null,
};

[$from, $to] = SentinelTrafficClient::rangeWindow('24h');

$trafficFixtures = [
    'range_windows' => [],
    'key_belongs' => [
        ['key' => 'uuid-app', 'uuid' => 'uuid-app', 'want' => SentinelTrafficClient::keyBelongsTo('uuid-app', 'uuid-app')],
        ['key' => 'uuid-app-preview-3', 'uuid' => 'uuid-app', 'want' => SentinelTrafficClient::keyBelongsTo('uuid-app-preview-3', 'uuid-app')],
        ['key' => 'uuid-app', 'uuid' => 'uuid-app-preview-3', 'want' => SentinelTrafficClient::keyBelongsTo('uuid-app', 'uuid-app-preview-3')],
        ['key' => 'other-app', 'uuid' => 'uuid-app', 'want' => SentinelTrafficClient::keyBelongsTo('other-app', 'uuid-app')],
        ['key' => 'uuid-app', 'uuid' => '', 'want' => SentinelTrafficClient::keyBelongsTo('uuid-app', '')],
    ],
    'candidates' => [
        ['key' => 'uuid-app', 'want' => SentinelTrafficClient::candidateOwnerUuids('uuid-app')],
        ['key' => 'uuid-app-preview-3', 'want' => SentinelTrafficClient::candidateOwnerUuids('uuid-app-preview-3')],
        ['key' => 'a-b-c', 'want' => SentinelTrafficClient::candidateOwnerUuids('a-b-c')],
        ['key' => '-abc', 'want' => SentinelTrafficClient::candidateOwnerUuids('-abc')],
    ],
];

foreach (['24h', '7d', '30d'] as $range) {
    [$rangeFrom, $rangeTo] = SentinelTrafficClient::rangeWindow($range);
    $trafficFixtures['range_windows'][$range] = ['from' => $rangeFrom, 'to' => $rangeTo];
}

$traffic->urls = [];
$trafficFixtures['server'] = [
    'overview' => e24Overview($traffic->overview(null, $from, $to)),
    'paths' => array_map(fn ($row) => $row->toArray(), $traffic->paths(null, $from, $to, 50)->all()),
    'status' => e24BreakdownRows($traffic->breakdown(null, 'status', $from, $to, 50)->all()),
    'city' => e24BreakdownRows($traffic->breakdown(null, 'city', $from, $to, 50)->all()),
    'referer' => e24BreakdownRows($traffic->breakdown(null, 'referer', $from, $to, 50)->all()),
    'series' => array_map(fn ($row) => $row->toArray(), $traffic->series(null, '24h')->all()),
    'attribution' => $traffic->attribution(),
    'apps' => $traffic->apps(),
    'urls' => $traffic->urls,
];

$traffic->urls = [];
$trafficFixtures['resource'] = [
    'overview' => e24Overview($traffic->resourceOverview('uuid-app', $from, $to)),
    'paths' => array_map(fn ($row) => $row->toArray(), $traffic->resourcePaths('uuid-app', $from, $to, 50)->all()),
    'city' => e24BreakdownRows($traffic->resourceBreakdown('uuid-app', 'city', $from, $to, 50)->all()),
    'series' => array_map(fn ($row) => $row->toArray(), $traffic->resourceSeries('uuid-app', '24h')->all()),
    'urls' => $traffic->urls,
];

$trafficFixtures['resource_keys'] = [];
foreach (['uuid-app', 'uuid-shop', 'other-app'] as $uuid) {
    $trafficFixtures['resource_keys'][] = ['uuid' => $uuid, 'want' => $traffic->resourceKeys($uuid)];
}

$aggregator = new TrafficAnalyticsAggregator($dimensions);
$aggregator->collect($traffic, 'uuid-app', $from, $to, '24h', $domainForKey, 50);
$aggregator->collect($traffic, 'uuid-shop', $from, $to, '24h', $domainForKey, 50);

$trafficFixtures['aggregator'] = [
    'dimensions' => $dimensions,
    'keys' => ['uuid-app', 'uuid-shop'],
    'overview' => [
        'overview' => e24Overview($aggregator->overview()['overview']),
        'latencyApproximate' => $aggregator->overview()['latencyApproximate'],
        'uniquesApproximate' => $aggregator->overview()['uniquesApproximate'],
    ],
    'top_paths' => $aggregator->topPaths(50),
    'breakdowns' => array_map(fn (array $rows) => e24BreakdownRows($rows), $aggregator->breakdowns(50)),
    'series' => $aggregator->series(),
    'attribution' => $aggregator->attribution(),
];

$resourceAggregator = new TrafficAnalyticsAggregator($dimensions);
$resourceAggregator->collectResource($traffic, 'uuid-app', $from, $to, '24h', $domainForKey, 50);

$trafficFixtures['resource_aggregator'] = [
    'dimensions' => $dimensions,
    'overview' => [
        'overview' => e24Overview($resourceAggregator->overview()['overview']),
        'latencyApproximate' => $resourceAggregator->overview()['latencyApproximate'],
        'uniquesApproximate' => $resourceAggregator->overview()['uniquesApproximate'],
    ],
    'top_paths' => $resourceAggregator->topPaths(50),
    'breakdowns' => array_map(fn (array $rows) => e24BreakdownRows($rows), $resourceAggregator->breakdowns(50)),
    'series' => $resourceAggregator->series(),
    'attribution' => $resourceAggregator->attribution(),
];

// collectResource() on a Sentinel without resource routes fetches every key of
// the resource and merges them as separate sources; the preview key has no
// traffic, so it contributes zeroes.
$fallbackAggregator = new TrafficAnalyticsAggregator($dimensions);
$fallbackAggregator->collect($traffic, 'uuid-app', $from, $to, '24h', $domainForKey, 50);
$fallbackAggregator->collect($traffic, 'uuid-app-preview-3', $from, $to, '24h', $domainForKey, 50);

$trafficFixtures['fallback_aggregator'] = [
    'dimensions' => $dimensions,
    'overview' => [
        'overview' => e24Overview($fallbackAggregator->overview()['overview']),
        'latencyApproximate' => $fallbackAggregator->overview()['latencyApproximate'],
        'uniquesApproximate' => $fallbackAggregator->overview()['uniquesApproximate'],
    ],
    'top_paths' => $fallbackAggregator->topPaths(50),
    'breakdowns' => array_map(fn (array $rows) => e24BreakdownRows($rows), $fallbackAggregator->breakdowns(50)),
    'series' => $fallbackAggregator->series(),
    'attribution' => $fallbackAggregator->attribution(),
];

$trafficFixtures['safe_keys'] = [];
foreach (['uuid-app', 'uuid-app-preview-3', 'a.b_c:d', 'a.b-c_d:e', '', 'bad key', 'a/b', "a'b", 'a$b'] as $key) {
    $trafficFixtures['safe_keys'][] = ['key' => $key, 'want' => preg_match('/\A[A-Za-z0-9._:-]+\z/', $key) === 1];
}

$trafficFixtures['dimensions'] = [];
foreach (['status', 'city', 'referer', 'browser', 'nope', ''] as $dimension) {
    $trafficFixtures['dimensions'][] = ['dimension' => $dimension, 'want' => in_array($dimension, ['status', 'method', 'country', 'city', 'referer', 'browser', 'os', 'device', 'protocol', 'scheme', 'tls', 'cache', 'bot', 'agent', 'ip', 'useragent'], true)];
}

$fixtures = [
    'now' => '2026-05-04T12:34:56Z',
    'from' => $from,
    'to' => $to,
    'metrics' => $metricsFixtures,
    'fleet' => $fleetFixtures,
    'pressure' => $pressureFixtures,
    'traffic' => $trafficFixtures,
];

file_put_contents(__DIR__.'/fixtures.json', json_encode($fixtures, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
fwrite(STDERR, "wrote testdata/fixtures.json\n");
