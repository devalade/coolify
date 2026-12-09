<?php

/**
 * Records what the PHP status services produce, so the Go port (P-14) can prove
 * the same status strings, compose exclusions, restart evaluations, and service
 * part grouping.
 *
 * Usage:
 *   php go/internal/status/testdata/gen_fixtures.php /path/to/coolify/vendor/autoload.php
 *
 * The script needs no database: every model is built in memory and the relations
 * it reads are set explicitly.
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

use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Services\ContainerStatusAggregator;
use App\Services\RestartCountTracker;
use Illuminate\Support\Collection;

class P14Aggregator extends ContainerStatusAggregator
{
    public function excludedFromStrings(Collection $statuses): string
    {
        return $this->calculateExcludedStatusFromStrings($statuses);
    }

    public function excludedNames(?string $raw): Collection
    {
        return $this->getExcludedContainersFromDockerCompose($raw);
    }
}

function p14Container(?string $name, ?string $state, ?string $health, array $labels = []): array
{
    $container = [
        'Id' => substr(md5(($name ?? '').'|'.($state ?? '').'|'.($health ?? '')), 0, 12),
        'Name' => $name ?? '',
        // Docker inspect emits {} (or null) for a container without labels.
        'Config' => ['Labels' => $labels === [] ? new stdClass : $labels],
    ];
    if ($state !== null) {
        $container['State'] = ['Status' => $state];
        if ($health !== null) {
            $container['State']['Health'] = ['Status' => $health];
        }
    }

    return $container;
}

function p14PartModel(string $class, array $part): mixed
{
    $model = new $class;
    $model->forceFill($part);

    return $model;
}

function p14ServiceModel(array $descriptor): Service
{
    $service = new Service;
    $service->forceFill([
        'uuid' => $descriptor['uuid'],
        'docker_compose_raw' => $descriptor['docker_compose_raw'] ?? null,
    ]);
    $service->setRelation('applications', collect(array_map(
        fn (array $part): mixed => p14PartModel(ServiceApplication::class, $part),
        $descriptor['applications'] ?? [],
    )));
    $service->setRelation('databases', collect(array_map(
        fn (array $part): mixed => p14PartModel(ServiceDatabase::class, $part),
        $descriptor['databases'] ?? [],
    )));

    return $service;
}

function p14Resolve(array $descriptor, array $labels): ?array
{
    $service = p14ServiceModel($descriptor);
    [, , $part] = resolveServiceContainerOwner(collect([$service]), collect($labels));
    if (! $part) {
        return null;
    }

    return [
        'id' => (int) $part->id,
        'uuid' => $part->uuid,
        'name' => $part->name,
        'database' => $part instanceof ServiceDatabase,
    ];
}

/**
 * Mirrors the grouping loop of ResourceStatusRefresher::refreshService(), calling
 * the PHP owner resolver and aggregator for every step.
 */
function p14AggregateServiceParts(array $descriptor, array $containers): array
{
    $service = p14ServiceModel($descriptor);
    $parts = [];
    foreach ($containers as $container) {
        $labels = format_docker_labels_to_json(data_get($container, 'Config.Labels') ?? []);
        $containerName = $labels->get('com.docker.compose.service');
        if (! $containerName || filter_var($labels->get('com.docker.compose.oneoff'), FILTER_VALIDATE_BOOLEAN)) {
            continue;
        }
        [, $subType, $part] = resolveServiceContainerOwner(collect([$service]), $labels);
        if (! $part) {
            continue;
        }
        $key = $subType.':'.$part->id;
        $parts[$key] ??= ['part' => $part, 'statuses' => collect()];
        $parts[$key]['statuses']->put($containerName, ContainerStatusAggregator::containerStatus($container));
    }

    $aggregator = new ContainerStatusAggregator;
    $result = [];
    foreach ($parts as ['part' => $part, 'statuses' => $statuses]) {
        $result[] = [
            'id' => (int) $part->id,
            'uuid' => $part->uuid,
            'name' => $part->name,
            'database' => $part instanceof ServiceDatabase,
            'status' => $aggregator->aggregateForCompose($statuses, $service->docker_compose_raw),
        ];
    }

    return $result;
}

$aggregator = new ContainerStatusAggregator;
$exposed = new P14Aggregator;
$tracker = new RestartCountTracker;
$fixtures = [];

$containerCases = [
    ['running', 'healthy'],
    ['running', 'unhealthy'],
    ['running', 'starting'],
    ['running', null],
    ['running', ''],
    ['exited', null],
    ['exited', 'healthy'],
    ['restarting', null],
    ['paused', null],
    ['created', null],
    ['dead', null],
    ['removing', null],
    [null, null],
];

$fixtures['container_status'] = array_map(
    fn (array $case): array => [
        'container' => p14Container('/app', $case[0], $case[1]),
        'want' => ContainerStatusAggregator::containerStatus(p14Container('/app', $case[0], $case[1])),
    ],
    $containerCases,
);

$stringCases = [
    [[], 0, false],
    [['running:healthy'], 0, false],
    [['running:unknown'], 0, false],
    [['running:starting'], 0, false],
    [['running:unhealthy'], 0, false],
    [['running:healthy', 'running:unhealthy'], 0, false],
    [['running:healthy', 'running:starting'], 0, false],
    [['running:unknown', 'running:healthy'], 0, false],
    [['running:healthy', 'exited'], 0, false],
    [['running:healthy', 'starting:unknown'], 0, false],
    [['restarting:unknown'], 0, false],
    [['restarting:unknown'], 0, true],
    [['restarting:unknown', 'running:healthy'], 0, true],
    [['degraded:unknown'], 0, false],
    [['degraded:unhealthy', 'running:healthy'], 0, false],
    [['paused:unknown'], 0, false],
    [['paused:unknown', 'exited'], 0, false],
    [['created'], 0, false],
    [['starting:unknown'], 0, false],
    [['dead'], 0, false],
    [['removing'], 0, false],
    [['exited', 'exited'], 0, false],
    [['running (healthy)'], 0, false],
    [['running:healthy'], -1, false],
    [['', 'running:healthy'], 0, false],
    [['weird'], 0, false],
    [['starting:unknown', 'exited'], 0, false],
];

$fixtures['aggregate_from_strings'] = array_map(
    fn (array $case): array => [
        'statuses' => $case[0],
        'max_restart_count' => $case[1],
        'preserve_restarting' => $case[2],
        'want' => $aggregator->aggregateFromStrings(collect($case[0]), $case[1], $case[2]),
    ],
    $stringCases,
);

$containerAggregateCases = [
    [[p14Container('/a', 'running', 'healthy')], 0, false],
    [[p14Container('/a', 'running', null)], 0, false],
    [[p14Container('/a', 'running', 'starting')], 0, false],
    [[p14Container('/a', 'running', 'unhealthy')], 0, false],
    [[p14Container('/a', 'running', 'healthy'), p14Container('/b', 'exited', null)], 0, false],
    [[p14Container('/a', 'running', 'healthy'), p14Container('/b', 'created', null)], 0, false],
    [[p14Container('/a', 'restarting', null)], 0, false],
    [[p14Container('/a', 'restarting', null)], 0, true],
    [[p14Container('/a', 'paused', null)], 0, false],
    [[p14Container('/a', 'created', null)], 0, false],
    [[p14Container('/a', 'dead', null)], 0, false],
    [[p14Container('/a', 'removing', null)], 0, false],
    [[p14Container('/a', 'exited', null), p14Container('/b', 'exited', null)], 0, false],
    [[p14Container('/a', null, null)], 0, false],
    [[], 0, false],
];

$fixtures['aggregate_from_containers'] = array_map(
    fn (array $case): array => [
        'containers' => $case[0],
        'max_restart_count' => $case[1],
        'preserve_restarting' => $case[2],
        'want' => $aggregator->aggregateFromContainers(collect($case[0]), $case[1], $case[2]),
    ],
    $containerAggregateCases,
);

$composeRaw = <<<'YAML'
services:
  web:
    image: nginx
    healthcheck:
      test: ["CMD", "true"]
  worker:
    image: busybox
    exclude_from_hc: true
  cron:
    image: busybox
    restart: "no"
  sidecar:
    image: busybox
    restart: always
YAML;

$composeCases = [
    [['web' => 'running:healthy', 'worker' => 'exited', 'cron' => 'paused:unknown', 'sidecar' => 'running:healthy'], $composeRaw, 0],
    [['worker' => 'running:healthy'], $composeRaw, 0],
    [['worker' => 'exited'], $composeRaw, 0],
    [['worker' => 'degraded:unhealthy', 'cron' => 'paused:unknown'], $composeRaw, 0],
    [['web' => 'running:starting', 'sidecar' => 'restarting:unknown'], $composeRaw, 0],
    [['web' => 'running:healthy'], null, 0],
    [['web' => 'running:healthy', 'worker' => 'exited'], '', 0],
    [['web' => 'running:healthy', 'worker' => 'exited'], 'services: [web, worker]', 0],
    [['web' => 'running:healthy'], "services:\n  web: [unclosed", 0],
    [['web' => 'running:healthy'], "services:\n  web:\n    restart: no\n", 0],
    [['web' => 'running:healthy'], "services:\n  web:\n    exclude_from_hc: \"yes\"\n", 0],
    [['web' => 'running:healthy'], "services:\n  web:\n    exclude_from_hc: 0\n", 0],
];

$fixtures['aggregate_for_compose'] = array_map(
    fn (array $case): array => [
        'statuses' => $case[0],
        'docker_compose_raw' => $case[1],
        'max_restart_count' => $case[2],
        'want' => $aggregator->aggregateForCompose(collect($case[0]), $case[1], $case[2]),
    ],
    $composeCases,
);

$fixtures['excluded_containers'] = array_map(
    fn (array $case): array => [
        'docker_compose_raw' => $case[0],
        'want' => $exposed->excludedNames($case[0])->values()->all(),
    ],
    [
        [$composeRaw],
        [null],
        [''],
        ["services:\n  web:\n    image: nginx\n"],
        ["services:\n  first:\n    exclude_from_hc: true\n  second:\n    restart: 'no'\n"],
        ["services:\n  web:\n    exclude_from_hc: false\n    restart: always\n"],
        ["not: [valid"],
    ],
);

$fixtures['excluded_status_from_strings'] = array_map(
    fn (array $case): array => [
        'statuses' => $case,
        'want' => $exposed->excludedFromStrings(collect($case)),
    ],
    [
        ['running:healthy'],
        ['running:unhealthy'],
        ['running:unknown'],
        ['running:healthy', 'running:unhealthy'],
        ['degraded:unhealthy'],
        ['paused:unknown'],
        ['starting:unknown'],
        ['exited'],
        ['running:starting'],
    ],
);

$restartCases = [
    [0, 0, 0, false],
    [0, 0, 3, false],
    [0, 3, 5, false],
    [3, 3, 5, false],
    [3, 5, 5, false],
    [5, 1, 0, false],
    [5, 1, 2, true],
    [5, 1, 2, false],
    [2, 2, 2, false],
    [0, 10, 3, false],
    [4, 4, 0, true],
];

$fixtures['restart_evaluate'] = array_map(
    fn (array $case): array => [
        'previous' => $case[0],
        'observed' => $case[1],
        'max' => $case[2],
        'new_generation_confirmed' => $case[3],
        'want' => $tracker->evaluate($case[0], $case[1], $case[2], $case[3]),
    ],
    $restartCases,
);

$stack = [
    'uuid' => 'svc0000000000001',
    'docker_compose_raw' => "services:\n  web:\n    image: nginx\n  cache:\n    image: redis\n",
    'applications' => [
        ['id' => 11, 'uuid' => 'app0000000000011', 'name' => 'web'],
        ['id' => 12, 'uuid' => 'app0000000000012', 'name' => 'api'],
    ],
    'databases' => [
        ['id' => 21, 'uuid' => 'db0000000000021', 'name' => 'cache'],
    ],
];

$resolutionCases = [
    ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'web'],
    ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'database', 'coolify.service.subUuid' => 'db0000000000021', 'com.docker.compose.service' => 'cache'],
    ['coolify.serviceUuid' => 'svc0000000000001', 'com.docker.compose.service' => 'web'],
    ['coolify.serviceUuid' => 'svc0000000000001', 'com.docker.compose.service' => 'cache'],
    ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'com.docker.compose.service' => 'cache'],
    ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'renamed'],
    ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'coolify.service.subUuid' => 'missing', 'com.docker.compose.service' => 'api'],
    ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'coolify.service.subId' => '21', 'com.docker.compose.service' => 'unknown'],
    ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'coolify.service.subUuid' => 'app0000000000011', 'coolify.service.subId' => '21', 'com.docker.compose.service' => 'unknown'],
    ['coolify.serviceUuid' => 'other-service', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'web'],
    ['coolify.serviceId' => '11', 'com.docker.compose.project' => 'svc0000000000001', 'com.docker.compose.service' => 'web'],
    ['coolify.serviceId' => '11', 'com.docker.compose.project' => 'other-service', 'com.docker.compose.service' => 'web'],
    ['com.docker.compose.service' => 'web'],
];

$fixtures['service_part_resolution'] = array_map(
    fn (array $labels): array => [
        'service' => $stack,
        'labels' => $labels,
        'want' => p14Resolve($stack, $labels),
    ],
    $resolutionCases,
);

$aggregationCases = [
    [
        $stack,
        [
            p14Container('/web-1', 'running', 'healthy', ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'web']),
            p14Container('/web-2', 'running', 'starting', ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'web-canary']),
        ],
    ],
    [
        $stack,
        [
            p14Container('/web', 'running', 'healthy', ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'web']),
            p14Container('/cache', 'exited', null, ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'database', 'coolify.service.subUuid' => 'db0000000000021', 'com.docker.compose.service' => 'cache']),
        ],
    ],
    [
        ['uuid' => 'svc0000000000001', 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n  job:\n    restart: \"no\"\n", 'applications' => [['id' => 11, 'uuid' => 'app0000000000011', 'name' => 'web']], 'databases' => [['id' => 21, 'uuid' => 'db0000000000021', 'name' => 'job']]],
        [
            p14Container('/web', 'running', 'healthy', ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'web']),
            p14Container('/job', 'running', 'healthy', ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'database', 'coolify.service.subUuid' => 'db0000000000021', 'com.docker.compose.service' => 'job']),
        ],
    ],
    [
        $stack,
        [
            p14Container('/oneoff', 'exited', null, ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'web', 'com.docker.compose.oneoff' => 'True']),
            p14Container('/mobile', 'running', 'healthy', ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subUuid' => 'app0000000000011']),
            p14Container('/foreign', 'running', 'healthy', ['coolify.serviceUuid' => 'other-service', 'coolify.service.subUuid' => 'app0000000000011', 'com.docker.compose.service' => 'web']),
            p14Container('/api', 'running', null, ['coolify.serviceUuid' => 'svc0000000000001', 'coolify.service.subType' => 'application', 'com.docker.compose.service' => 'api']),
        ],
    ],
];

$fixtures['service_part_aggregation'] = array_map(
    fn (array $case): array => [
        'service' => $case[0],
        'containers' => $case[1],
        'want' => p14AggregateServiceParts($case[0], $case[1]),
    ],
    $aggregationCases,
);

file_put_contents(__DIR__.'/fixtures.json', json_encode($fixtures, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");

echo 'Wrote '.__DIR__.'/fixtures.json'.PHP_EOL;
