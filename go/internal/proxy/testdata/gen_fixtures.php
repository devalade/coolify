<?php

/**
 * Generates fixtures.json from the PHP implementation of the proxy rules.
 *
 * Run from the repository root:
 *   php go/internal/proxy/testdata/gen_fixtures.php
 *
 * It boots the PHP app with an in-memory SQLite database and binds a fake
 * SaveProxyConfiguration, because generateDefaultProxyConfiguration writes the
 * configuration over SSH. Nothing is written to a real database or server.
 */

declare(strict_types=1);

$coolifyRoot = getenv('COOLIFY_ROOT') ?: '/Users/macuser/Works/opensource/coollabsio/coolify';

putenv('APP_ENV=testing');
putenv('APP_KEY=base64:'.base64_encode(str_repeat('a', 32)));
putenv('DB_CONNECTION=sqlite');
putenv('DB_DATABASE=:memory:');
putenv('CACHE_DRIVER=array');
putenv('SESSION_DRIVER=array');
putenv('QUEUE_CONNECTION=sync');
$_ENV['APP_ENV'] = 'testing';

require $coolifyRoot.'/vendor/autoload.php';
$app = require $coolifyRoot.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

$app->bind(App\Actions\Proxy\SaveProxyConfiguration::class, fn () => new class
{
    public function handle(App\Models\Server $server, string $configuration): void {}
});

use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use App\Services\ProxyPortParser;
use App\Services\TraefikAcmeService;
use Symfony\Component\Yaml\Tag\TaggedValue;
use Symfony\Component\Yaml\Yaml;

/**
 * A server row that needs no database and does not persist anything.
 */
function p05Server(array $options = []): Server
{
    $server = new class extends Server
    {
        public bool $swarmFlag = false;

        public function isSwarm()
        {
            return $this->swarmFlag;
        }

        public function save(array $options = [])
        {
            return true;
        }
    };

    $server->proxy = ['type' => $options['type'] ?? 'TRAEFIK'];
    if (array_key_exists('stored', $options)) {
        $server->proxy->set(TRAEFIK_USER_ACCESSLOG_COMMANDS_KEY, $options['stored']);
    }
    $server->setRelation('settings', new ServerSetting([
        'is_traffic_analytics_enabled' => $options['analytics'] ?? false,
        'is_swarm_manager' => $options['swarm'] ?? false,
    ]));
    $server->swarmFlag = $options['swarm'] ?? false;
    $server->setRelation('standaloneDockers', collect([
        new StandaloneDocker(['network' => $options['network'] ?? 'coolify']),
    ]));
    $server->setRelation('swarmDockers', collect([
        new SwarmDocker(['network' => $options['network'] ?? 'coolify-overlay']),
    ]));

    return $server;
}

function p05Export(mixed $value): mixed
{
    if ($value instanceof TaggedValue) {
        return ['@tag' => $value->getTag(), 'value' => p05Export($value->getValue())];
    }

    if ($value instanceof stdClass) {
        $exported = [];
        foreach (get_object_vars($value) as $key => $item) {
            $exported[(string) $key] = p05Export($item);
        }

        return (object) $exported;
    }

    if (is_array($value)) {
        if (array_is_list($value)) {
            return array_map('p05Export', $value);
        }
        $exported = [];
        foreach ($value as $key => $item) {
            $exported[(string) $key] = p05Export($item);
        }

        return $exported;
    }

    return $value;
}

function p05Parsed(string $yaml): mixed
{
    return p05Export(Yaml::parse($yaml, Yaml::PARSE_CUSTOM_TAGS | Yaml::PARSE_OBJECT_FOR_MAP));
}

function p05Error(Closure $call): array
{
    try {
        $call();

        return ['error' => null];
    } catch (Throwable $exception) {
        return ['error' => $exception->getMessage()];
    }
}

$fixtures = [];

/* Ports ------------------------------------------------------------------- */

$portCases = [
    ['name' => 'traefik short syntax', 'configuration' => "services:\n  traefik:\n    ports: [80, '443:443', '127.0.0.1:8080:80', '0443:443/udp']\n"],
    ['name' => 'caddy long syntax', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 80\n        published: '8080'\n        protocol: tcp\n      - target: 443\n"],
    ['name' => 'both proxies', 'configuration' => "services:\n  traefik:\n    ports: ['80:80']\n  caddy:\n    ports: ['443:443/udp']\n"],
    ['name' => 'range boundaries', 'configuration' => "services:\n  traefik:\n    ports: ['1:1', '65535:65535']\n"],
    ['name' => 'port ranges', 'configuration' => "services:\n  traefik:\n    ports: ['80:80', '10000-10100:10000-10100/udp', '127.0.0.1:5000-5010:5000-5010', '3000-3005', '8000-8010:80']\n"],
    ['name' => 'protocols in any case', 'configuration' => "services:\n  traefik:\n    ports: ['53:53/UDP', '9000:9000/TCP', '5432:5432/sctp']\n"],
    ['name' => 'random host port', 'configuration' => "services:\n  traefik:\n    ports: ['127.0.0.1::5000', '[::1]::6000']\n"],
    ['name' => 'ipv6 host with a range', 'configuration' => "services:\n  traefik:\n    ports: ['[::1]:6000-6001:6000-6001']\n"],
    ['name' => 'long syntax published range', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 443\n        published: '8443-8444'\n        protocol: UDP\n"],
    ['name' => 'empty ports key', 'configuration' => "services:\n  traefik:\n    image: traefik:v3.6\n    ports:\n"],
    ['name' => 'explicit null ports', 'configuration' => "services:\n  caddy:\n    ports: null\n"],
    ['name' => 'empty map ports', 'configuration' => "services:\n  traefik:\n    ports: {}\n"],
    ['name' => 'override ports', 'configuration' => "services:\n  traefik:\n    ports: !override\n      - '80:80'\n      - '443:443'\n"],
    ['name' => 'reset ports', 'configuration' => "services:\n  traefik:\n    ports: !reset []\n"],
    ['name' => 'reset labels next to ports', 'configuration' => "services:\n  caddy:\n    labels: !reset []\n    ports: ['8080:80']\n"],
    ['name' => 'override long syntax', 'configuration' => "services:\n  traefik:\n    ports: !override\n      - target: 80\n        published: !!str 8080\n"],
    ['name' => 'not a mapping', 'configuration' => "- 80\n- 443\n"],
    ['name' => 'invalid yaml', 'configuration' => "services:\n  traefik: [\n"],
    ['name' => 'scalar ports', 'configuration' => "services:\n  traefik:\n    ports: '80:80'\n"],
    ['name' => 'map ports', 'configuration' => "services:\n  traefik:\n    ports: {published: 80}\n"],
    ['name' => 'boolean ports', 'configuration' => "services:\n  traefik:\n    ports: [true]\n"],
    ['name' => 'zero port', 'configuration' => "services:\n  traefik:\n    ports: [0]\n"],
    ['name' => 'too large port', 'configuration' => "services:\n  traefik:\n    ports: [65536]\n"],
    ['name' => 'negative port', 'configuration' => "services:\n  traefik:\n    ports: [-1]\n"],
    ['name' => 'decimal port', 'configuration' => "services:\n  traefik:\n    ports: [80.5]\n"],
    ['name' => 'scientific notation', 'configuration' => "services:\n  traefik:\n    ports: ['8e1']\n"],
    ['name' => 'null port', 'configuration' => "services:\n  traefik:\n    ports: [null]\n"],
    ['name' => 'nested sequence port', 'configuration' => "services:\n  traefik:\n    ports:\n      - - '80'\n"],
    ['name' => 'host injection', 'configuration' => "services:\n  traefik:\n    ports: ['\`id\`:8080:80']\n"],
    ['name' => 'leading plus', 'configuration' => "services:\n  traefik:\n    ports: ['+80']\n"],
    ['name' => 'quote', 'configuration' => "services:\n  traefik:\n    ports: [\"80'\"]\n"],
    ['name' => 'option prefix', 'configuration' => "services:\n  traefik:\n    ports: ['--help']\n"],
    ['name' => 'pipe', 'configuration' => "services:\n  traefik:\n    ports: ['80|id']\n"],
    ['name' => 'logical operator', 'configuration' => "services:\n  traefik:\n    ports: ['80&&id']\n"],
    ['name' => 'range with command substitution', 'configuration' => "services:\n  traefik:\n    ports: ['80-\$(id):80']\n"],
    ['name' => 'comma separated', 'configuration' => "services:\n  traefik:\n    ports: ['80,443']\n"],
    ['name' => 'variable with a semicolon', 'configuration' => "services:\n  traefik:\n    ports: ['\${HTTP_PORT:-80};id:80']\n"],
    ['name' => 'variable with command substitution', 'configuration' => "services:\n  traefik:\n    ports: ['\${HTTP_PORT}\$(id):80']\n"],
    ['name' => 'variable default with command substitution', 'configuration' => "services:\n  traefik:\n    ports: ['\${HTTP_PORT:-\$(id)}:80']\n"],
    ['name' => 'variable with a pipe', 'configuration' => "services:\n  traefik:\n    ports: ['\${HTTP_PORT}:80|id']\n"],
    ['name' => 'backticks', 'configuration' => "services:\n  traefik:\n    ports: ['\`id\`\${HTTP_PORT}:80']\n"],
    ['name' => 'leading whitespace', 'configuration' => "services:\n  traefik:\n    ports: [' 80']\n"],
    ['name' => 'newline', 'configuration' => "services:\n  traefik:\n    ports: [\"80\\nid\"]\n"],
    ['name' => 'invalid protocol', 'configuration' => "services:\n  traefik:\n    ports: ['80:80/http']\n"],
    ['name' => 'empty protocol', 'configuration' => "services:\n  traefik:\n    ports: ['80:80/']\n"],
    ['name' => 'reversed range', 'configuration' => "services:\n  traefik:\n    ports: ['10-5:10-5']\n"],
    ['name' => 'range above the limit', 'configuration' => "services:\n  traefik:\n    ports: ['65535-65536:1-2']\n"],
    ['name' => 'open range', 'configuration' => "services:\n  traefik:\n    ports: ['80-:80']\n"],
    ['name' => 'empty host port without a host IP', 'configuration' => "services:\n  traefik:\n    ports: [':80']\n"],
    ['name' => 'malicious published port', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 80\n        published: '\$(id)'\n"],
    ['name' => 'missing target', 'configuration' => "services:\n  caddy:\n    ports:\n      - published: 8080\n"],
    ['name' => 'reversed published range', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 80\n        published: '90-80'\n"],
    ['name' => 'malicious target port', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: '80;id'\n        published: 8080\n"],
    ['name' => 'invalid published type', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 80\n        published: true\n"],
    ['name' => 'invalid long protocol', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 80\n        published: 8080\n        protocol: http\n"],
    ['name' => 'long host injection', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 80\n        published: 8080\n        host_ip: '\$(id)'\n"],
    ['name' => 'long variable with command substitution', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 80\n        published: '\${HTTP_PORT}\$(id)'\n"],
    ['name' => 'long variable with an invalid protocol', 'configuration' => "services:\n  caddy:\n    ports:\n      - target: 80\n        published: '\${HTTP_PORT}'\n        protocol: http\n"],
    ['name' => 'malformed port in a merge tag', 'configuration' => "services:\n  traefik:\n    ports: !override\n      - '\$(id):80'\n"],
];

$variablePorts = [
    ['name' => 'host port default', 'ports' => [['${HTTP_PORT:-80}:80']], 'want' => [80]],
    ['name' => 'host port default without colon', 'ports' => [['${HTTP_PORT-80}:80']], 'want' => [80]],
    ['name' => 'host port without default', 'ports' => [['${HTTP_PORT}:80']], 'want' => []],
    ['name' => 'unbraced host port', 'ports' => [['$HTTP_PORT:80']], 'want' => []],
    ['name' => 'required host port', 'ports' => [['${HTTP_PORT:?HTTP_PORT must be set}:80']], 'want' => []],
    ['name' => 'alternative host port', 'ports' => [['${HTTP_PORT:+8080}:80']], 'want' => []],
    ['name' => 'host IP with a port default', 'ports' => [['127.0.0.1:${P:-8080}:8080']], 'want' => [8080]],
    ['name' => 'host IP default', 'ports' => [['${BIND_IP:-0.0.0.0}:80:80']], 'want' => [80]],
    ['name' => 'host IP without default', 'ports' => [['${BIND_IP}:443:443']], 'want' => []],
    ['name' => 'container port variable', 'ports' => [['8080:${CONTAINER_PORT}']], 'want' => []],
    ['name' => 'default with protocol', 'ports' => [['${HTTPS_PORT:-443}:443/udp']], 'want' => [443]],
    ['name' => 'protocol variable', 'ports' => [['443:443/${PROTOCOL:-udp}']], 'want' => [443]],
    ['name' => 'invalid default', 'ports' => [['${HTTP_PORT:-abc}:80']], 'want' => []],
    ['name' => 'default range', 'ports' => [['${RANGE:-10000-10100}:10000-10100']], 'want' => []],
    ['name' => 'mixed literal ports', 'ports' => [['${HTTP_PORT:-80}:80', '${HTTPS_PORT}:443', '8080:8080']], 'want' => [80, 8080]],
    ['name' => 'long syntax published default', 'ports' => [[['target' => 80, 'published' => '${HTTP_PORT:-8080}']]], 'want' => [8080]],
    ['name' => 'long syntax published variable', 'ports' => [[['target' => 80, 'published' => '${HTTP_PORT}']]], 'want' => []],
    ['name' => 'long syntax host IP default', 'ports' => [[['target' => 80, 'published' => 80, 'host_ip' => '${BIND_IP:-127.0.0.1}']]], 'want' => [80]],
    ['name' => 'long syntax target variable', 'ports' => [[['target' => '${TARGET}', 'published' => 9000]]], 'want' => []],
];

foreach ($variablePorts as $case) {
    $portCases[] = [
        'name' => $case['name'],
        'configuration' => Yaml::dump(['services' => ['traefik' => ['ports' => $case['ports']]]], 8, 2),
    ];
}

$uncheckedCases = [
    ['name' => 'unchecked variables', 'configuration' => "services:\n  traefik:\n    ports: ['\${HTTP_PORT}:80', '\${HTTPS_PORT}:443']\n"],
    ['name' => 'one concrete port', 'configuration' => "services:\n  traefik:\n    ports: ['\${HTTP_PORT}:80', '443:443']\n"],
    ['name' => 'only port ranges', 'configuration' => "services:\n  traefik:\n    ports: ['10000-10100:10000-10100']\n"],
    ['name' => 'variable with a default', 'configuration' => "services:\n  traefik:\n    ports: ['\${HTTP_PORT:-80}:80']\n"],
    ['name' => 'no ports', 'configuration' => "services:\n  traefik:\n    image: traefik:v3.6\n"],
    ['name' => 'empty list', 'configuration' => "services:\n  traefik:\n    ports: []\n"],
];
foreach ($uncheckedCases as $case) {
    $portCases[] = $case;
}

$addressCases = [
    ['name' => 'default ports bind all addresses', 'ports' => ['80:80', '443:443']],
    ['name' => 'wildcard host IPs', 'ports' => ['0.0.0.0:80:80', '[::]:443:443']],
    ['name' => 'specific host IPs', 'ports' => ['203.0.113.5:443:443', '[2001:DB8:0::1]:443:443', '203.0.113.5:443:443/udp']],
    ['name' => 'one wildcard entry wins', 'ports' => ['203.0.113.5:443:443', '443:443']],
    ['name' => 'long syntax and variable defaults', 'ports' => [['target' => 80, 'published' => 80, 'host_ip' => '203.0.113.5'], '${BIND_IP:-198.51.100.7}:443:443']],
];
foreach ($addressCases as $case) {
    $portCases[] = [
        'name' => $case['name'],
        'configuration' => Yaml::dump(['services' => ['traefik' => ['ports' => $case['ports']]]], 8, 2),
    ];
}

$fixtures['ports'] = [];
foreach ($portCases as $case) {
    $configuration = $case['configuration'];
    $entry = ['name' => $case['name'], 'configuration' => $configuration];

    try {
        $entry['ports'] = ProxyPortParser::fromConfiguration($configuration);
        $entry['error'] = null;
    } catch (Throwable $exception) {
        $entry['ports'] = null;
        $entry['error'] = $exception->getMessage();
    }

    try {
        $entry['host_addresses'] = ProxyPortParser::hostAddressesByPort($configuration);
        $entry['unchecked'] = ProxyPortParser::publishesOnlyUncheckedPorts($configuration);
    } catch (Throwable $exception) {
        $entry['host_addresses'] = null;
        $entry['unchecked'] = null;
    }

    $fixtures['ports'][] = $entry;
}

/* ACME -------------------------------------------------------------------- */

$testPEM = <<<'PEM'
-----BEGIN CERTIFICATE-----
MIICqDCCAZACCQDdKKgGU6PIQDANBgkqhkiG9w0BAQsFADAWMRQwEgYDVQQDDAtl
eGFtcGxlLmNvbTAeFw0yNjEyMDcyMTUyNDdaFw0zNjEyMDQyMTUyNDdaMBYxFDAS
BgNVBAMMC2V4YW1wbGUuY29tMIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKC
AQEArPOjEQIXGt9F4KCxmcs7+9i434PiKg4q1Zsl35uM5F/8RMM9OZZpC9xYcaN7
Oc9BzSqE2QMFFVsvAj7upQGs11z0UlWxCG90O/NcqFj818eR8bqhrGZ4pIYjTqv0
HYBl0hDvuZkciFGudYb1m/bUzdbduPhRqvehyUDEpAawME4mK0ZsV7i5OKu7A/DG
KVvEwiu4hl9c+bcxZkNSxoUV0ucDbCazWWRTsWmAx9PVCNUeRfYI7WrqO6VixiKF
wYWeS2T8cuShwg8ZuSct/oCHm9XqTdsKEVuv/jlPwGoDlMiUS/J+8uharbZvCsIY
XPR5WbQ5qceqDHscTEha8chnKwIDAQABMA0GCSqGSIb3DQEBCwUAA4IBAQAiGY7N
AK4M8RRn1OCPJGoBVYz2Gn59VPIKjBeRN0H/Qw01izUKjoDkeD+NFDDMXlbKjkRO
Bt7iStts9Tsa1U2doPGc/jfRY9UFe+l6tT7ZDyoPIXRI/zjbIQaai4tpNEYhepva
oEMIAeHlhQhhduCKhmZPPmDQNux+wWU9c+DpIEQ/PSaQfLsleFz+QiL1UNtMAH2t
OOeqpryVMd7IVNsbasI2LsD+haNOjM0ZGapcD3gWT7igjkSGsLAb+Im88SQ+9uTp
vu4AKnSqfrYrl8hjedrNq0XgCXC8dDwzoLeuUG5zOXh0OjeJWn8bA5n6xz2UYs0B
SmuDXAfBSThnIkl8
-----END CERTIFICATE-----
PEM;

$acmeContents = json_encode([
    'letsencrypt' => [
        'Account' => ['Email' => 'admin@example.com'],
        'Certificates' => [
            [
                'domain' => [
                    'main' => 'example.com',
                    'sans' => ['www.example.com', '*.example.com'],
                ],
                'certificate' => base64_encode($testPEM),
                'key' => base64_encode('first-key'),
                'Store' => 'default',
            ],
            [
                'domain' => ['main' => 'api.example.net'],
                'certificate' => base64_encode('second-certificate'),
                'key' => base64_encode('second-key'),
            ],
        ],
    ],
    'zerossl' => [
        'Account' => ['Email' => 'admin@example.org'],
        'Certificates' => [[
            'domain' => ['main' => 'example.org', 'sans' => []],
            'certificate' => base64_encode('third-certificate'),
            'key' => base64_encode('third-key'),
        ]],
    ],
], JSON_THROW_ON_ERROR);

$acmeService = app(TraefikAcmeService::class);
$acmeCertificates = $acmeService->certificates($acmeContents);

$hostnameCases = [
    '{"traefik.http.routers.http-0-abc.rule":"Host(`App.Example.com`) && PathPrefix(`/`)"}'."\n"
        ."rule: Host(`api.example.net`)\ndomains:\n  - main: '*.wild.example.org'\nhttps://shop.example.com:8443/path,http://www.example.com",
    '',
    'no hosts here',
    'https://example.com.',
    'https://a..b.com',
    'Host(`web-service.localhost`)',
    'xexample.com and example.com',
    'https://例子.测试',
];

$inUseCases = [
    ['hosts' => ['example.com'], 'want' => true],
    ['hosts' => ['www.example.com'], 'want' => true],
    ['hosts' => ['shop.apps.example.com'], 'want' => true],
    ['hosts' => ['*.apps.example.com'], 'want' => true],
    ['hosts' => ['a.shop.apps.example.com'], 'want' => false],
    ['hosts' => ['apps.example.com'], 'want' => false],
    ['hosts' => ['example.net', 'other.example.com'], 'want' => false],
    ['hosts' => [], 'want' => false],
];

$fixtures['acme'] = [
    'contents' => $acmeContents,
    'certificates' => $acmeCertificates,
    'deleted_empty' => p05Error(fn () => $acmeService->deleteCertificates($acmeContents, [])),
    'deleted_first' => $acmeService->deleteCertificates($acmeContents, [$acmeCertificates[0]['id']]),
    'deleted_other_two' => $acmeService->deleteCertificates($acmeContents, [$acmeCertificates[1]['id'], $acmeCertificates[2]['id']]),
    'deleted_missing' => p05Error(fn () => $acmeService->deleteCertificates($acmeContents, [$acmeCertificates[0]['id'], 'missing'])),
    'invalid' => p05Error(fn () => $acmeService->certificates('{invalid')),
    'hostnames' => array_map(
        fn (string $text): array => ['text' => $text, 'want' => array_keys($acmeService->hostnames($text))],
        $hostnameCases,
    ),
    'in_use' => array_map(
        fn (array $case): array => [
            'hosts' => $case['hosts'],
            'certificate' => ['main_domain' => 'Example.com', 'sans' => ['www.example.com', '*.apps.example.com']],
            'want' => $acmeService->isInUse(['main_domain' => 'Example.com', 'sans' => ['www.example.com', '*.apps.example.com']], array_fill_keys($case['hosts'], true)),
        ],
        $inUseCases,
    ),
];

/* Traffic analytics ------------------------------------------------------- */

$fixtures['access_log'] = [
    'enabled' => traefikAccessLogCommands(true),
    'disabled' => traefikAccessLogCommands(false),
    'script' => traefikAccessLogRotationScript(),
    'is_command' => array_map(
        fn (mixed $input): array => ['input' => $input, 'want' => isTraefikAccessLogCommand($input)],
        ['--accesslog', '--accesslog=true', '--ACCESSLOG.FORMAT=json', '--accesslog.filters.statuscodes=400-599', '--ping=true', '', null, 42],
    ),
    'is_caddy_volume' => array_map(
        fn (mixed $input): array => ['input' => $input, 'want' => isCaddyTrafficVolume($input)],
        ['/data/coolify/proxy/caddy:/traffic', '/data/coolify/proxy/caddy:/traffic/', '/data/x:/data', 'targetless', ['target' => '/traffic'], ['target' => '/traffic/'], ['target' => '/data'], 42],
    ),
];

$trafficScenarios = [];

$steps = [
    [
        'name' => 'enable replaces the user access log flags',
        'options' => ['type' => 'TRAEFIK', 'analytics' => true],
        'configuration' => "services:\n  traefik:\n    command: ['--providers.docker=true', '--accesslog=true', '--accesslog.format=common']\n",
    ],
    [
        'name' => 'disable restores them exactly',
        'options' => ['type' => 'TRAEFIK', 'analytics' => false],
        'configuration' => null,
    ],
    [
        'name' => 'enable twice is idempotent',
        'options' => ['type' => 'TRAEFIK', 'analytics' => true],
        'configuration' => "services:\n  traefik:\n    command: ['--providers.docker=true', '--accesslog=true', '--accesslog.filters.statuscodes=400-599', '--accesslog.bufferingsize=100']\n",
    ],
    [
        'name' => 'second enable keeps the remembered flags',
        'options' => ['type' => 'TRAEFIK', 'analytics' => true],
        'configuration' => null,
    ],
    [
        'name' => 'disable restores the filters',
        'options' => ['type' => 'TRAEFIK', 'analytics' => false],
        'configuration' => null,
    ],
];

$server = p05Server(['type' => 'TRAEFIK', 'analytics' => false]);
$recordedSteps = [];
$current = "services:\n  traefik:\n    command: ['--providers.docker=true', '--accesslog=true', '--accesslog.format=common']\n";
foreach ($steps as $step) {
    $server->settings->is_traffic_analytics_enabled = $step['options']['analytics'];
    $configuration = $step['configuration'] ?? $current;
    $current = applyTrafficAnalyticsToProxyConfiguration($server, $configuration);
    $recordedSteps[] = [
        'name' => $step['name'],
        'enabled' => $step['options']['analytics'],
        'configuration' => $configuration,
        'want' => p05Parsed($current),
        'stored' => $server->proxy->get('traffic_analytics_user_accesslog_commands'),
        'stored_set' => is_array($server->proxy->get('traffic_analytics_user_accesslog_commands')),
    ];
}
$trafficScenarios[] = ['name' => 'traefik memory', 'steps' => $recordedSteps];

$singleScenarios = [
    [
        'name' => 'traefik keeps merge tags',
        'options' => ['type' => 'TRAEFIK', 'analytics' => true],
        'configuration' => "services:\n  traefik:\n    image: 'traefik:v3.6'\n    ports: !override\n      - '8080:80'\n      - '8443:443'\n    expose: !reset []\n    environment: !reset {}\n    dns: !reset null\n    healthcheck: {}\n    command: !override\n      - '--ping=true'\n      - '--providers.docker=true'\n",
    ],
    [
        'name' => 'traefik keeps a reset command list',
        'options' => ['type' => 'TRAEFIK', 'analytics' => false],
        'configuration' => "services:\n  traefik:\n    image: 'traefik:v3.6'\n    command: !reset []\n",
    ],
    [
        'name' => 'traefik drops the reset tag when it adds flags',
        'options' => ['type' => 'TRAEFIK', 'analytics' => true],
        'configuration' => "services:\n  traefik:\n    image: 'traefik:v3.6'\n    command: !reset []\n",
    ],
    [
        'name' => 'traefik swarm has no sidecar',
        'options' => ['type' => 'TRAEFIK', 'analytics' => true, 'swarm' => true],
        'configuration' => "services:\n  traefik:\n    command: ['--ping=true']\n",
    ],
    [
        'name' => 'caddy adds the traffic volume',
        'options' => ['type' => 'CADDY', 'analytics' => true],
        'configuration' => "services:\n  caddy:\n    image: 'lucaslorentz/caddy-docker-proxy:2.8-alpine'\n    ports: !override\n      - '80:80'\n    volumes: !override\n      - '/var/run/docker.sock:/var/run/docker.sock:ro'\n",
    ],
    [
        'name' => 'caddy replaces an older traffic volume',
        'options' => ['type' => 'CADDY', 'analytics' => true],
        'configuration' => "services:\n  caddy:\n    volumes:\n      - '/old/path:/traffic'\n      - '/data:/data'\n      - target: /traffic\n        source: /other\n",
    ],
    [
        'name' => 'caddy removes the traffic volume',
        'options' => ['type' => 'CADDY', 'analytics' => false],
        'configuration' => "services:\n  caddy:\n    volumes:\n      - '/data/coolify/proxy/caddy:/traffic'\n      - '/data:/data'\n",
    ],
    [
        'name' => 'traefik commands are not a list',
        'options' => ['type' => 'TRAEFIK', 'analytics' => true],
        'configuration' => "services:\n  traefik:\n    command: '--ping=true'\n",
    ],
    [
        'name' => 'configuration without services',
        'options' => ['type' => 'TRAEFIK', 'analytics' => false],
        'configuration' => "name: coolify-proxy\n",
    ],
    [
        'name' => 'empty configuration',
        'options' => ['type' => 'TRAEFIK', 'analytics' => false],
        'configuration' => '',
    ],
];

foreach ($singleScenarios as $scenario) {
    $server = p05Server($scenario['options']);
    $entry = [
        'name' => $scenario['name'],
        'type' => $scenario['options']['type'],
        'analytics' => $scenario['options']['analytics'],
        'swarm' => $scenario['options']['swarm'] ?? false,
        'configuration' => $scenario['configuration'],
    ];
    try {
        $result = applyTrafficAnalyticsToProxyConfiguration($server, $scenario['configuration']);
        $entry['want'] = p05Parsed($result);
        $entry['error'] = null;
    } catch (Throwable $exception) {
        $entry['want'] = null;
        $entry['error'] = $exception->getMessage();
    }
    $entry['stored'] = $server->proxy->get('traffic_analytics_user_accesslog_commands');
    $entry['stored_set'] = is_array($server->proxy->get('traffic_analytics_user_accesslog_commands'));
    $trafficScenarios[] = ['name' => $scenario['name'], 'steps' => [$entry]];
}

$fixtures['traffic_analytics'] = $trafficScenarios;

/* Custom commands, legacy labels, networks --------------------------------- */

$fixtures['custom_commands'] = [
    [
        'type' => 'TRAEFIK',
        'configuration' => "services:\n  traefik:\n    ports: !override\n      - '80:80'\n    command: !override\n      - '--ping=true'\n      - '--entrypoints.http.forwardedHeaders.trustedIPs=10.0.0.0/8'\n",
        'want' => extractCustomProxyCommands(p05Server(['type' => 'TRAEFIK']), "services:\n  traefik:\n    ports: !override\n      - '80:80'\n    command: !override\n      - '--ping=true'\n      - '--entrypoints.http.forwardedHeaders.trustedIPs=10.0.0.0/8'\n"),
    ],
    [
        'type' => 'TRAEFIK',
        'configuration' => "services:\n  traefik:\n    command: ['--ping=true', '--providers.docker=true', '--api.insecure=false']\n",
        'want' => [],
    ],
    [
        'type' => 'CADDY',
        'configuration' => "services:\n  traefik:\n    command: ['--custom=true']\n",
        'want' => [],
    ],
    [
        'type' => 'TRAEFIK',
        'configuration' => '',
        'want' => [],
    ],
    [
        'type' => 'TRAEFIK',
        'configuration' => "services:\n  traefik: [\n",
        'want' => [],
    ],
    [
        'type' => 'TRAEFIK',
        'configuration' => "services:\n  traefik:\n    command: [42, '--custom=value']\n",
        'want' => ['--custom=value'],
    ],
];

function p05LegacyConfiguration(array $extraLabels = [], bool $swarm = false): string
{
    $labels = [
        'traefik.enable=true',
        'traefik.http.routers.traefik.entrypoints=http',
        'traefik.http.routers.traefik.service=api@internal',
        'traefik.http.services.traefik.loadbalancer.server.port=8080',
        'coolify.managed=true',
        'coolify.proxy=true',
        ...$extraLabels,
    ];
    $service = [
        'image' => 'traefik:v3.6',
        'ports' => ['80:80', '443:443', '8080:8080'],
        'command' => ['--api.dashboard=true', '--api.insecure=false', '--providers.docker.exposedbydefault=false'],
    ];
    if ($swarm) {
        $service['deploy'] = ['labels' => $labels];
    } else {
        $service['container_name'] = 'coolify-proxy';
        $service['labels'] = $labels;
    }

    return "# my custom comment\n".Yaml::dump(['name' => 'coolify-proxy', 'services' => ['traefik' => $service]], 10, 2);
}

$legacyCases = [
    ['name' => 'standalone', 'configuration' => p05LegacyConfiguration()],
    ['name' => 'swarm', 'configuration' => p05LegacyConfiguration(swarm: true)],
    [
        'name' => 'quoted labels',
        'configuration' => str_replace(
            ['- traefik.enable=true', '- traefik.http.routers.traefik.service=api@internal'],
            ["- 'traefik.enable=true'", '- "traefik.http.routers.traefik.service=api@internal"'],
            p05LegacyConfiguration(),
        ),
    ],
    [
        'name' => 'custom rule is kept',
        'configuration' => p05LegacyConfiguration(['traefik.http.routers.traefik.rule=Host(`traefik.example.com`)']),
    ],
    [
        'name' => 'auth middleware is kept',
        'configuration' => p05LegacyConfiguration(['traefik.http.routers.traefik.middlewares=auth']),
    ],
    [
        'name' => 'already fixed',
        'configuration' => Yaml::dump(['services' => ['traefik' => ['labels' => ['traefik.enable=false', 'coolify.managed=true', 'coolify.proxy=true']]]], 10, 2),
    ],
    ['name' => 'invalid yaml', 'configuration' => "services:\n  traefik: [\n"],
    [
        'name' => 'merge tags',
        'configuration' => "# my custom comment\nservices:\n  traefik:\n    container_name: coolify-proxy\n    image: 'traefik:v3.6'\n    ports: !override\n      - '80:80'\n      - '443:443'\n    expose: !reset []\n    labels:\n      - traefik.enable=true\n      - traefik.http.routers.traefik.entrypoints=http\n      - traefik.http.routers.traefik.service=api@internal\n      - traefik.http.services.traefik.loadbalancer.server.port=8080\n      - coolify.managed=true\n",
    ],
];

$fixtures['legacy_labels'] = array_map(
    fn (array $case): array => [
        'name' => $case['name'],
        'configuration' => $case['configuration'],
        'want' => removeLegacyTraefikDashboardLabels($case['configuration']),
    ],
    $legacyCases,
);

$fixtures['networks'] = [
    'predefined' => array_map(
        fn (string $name): array => ['input' => $name, 'want' => isDockerPredefinedNetwork($name)],
        ['default', 'host', 'bridge', 'coolify', ''],
    ),
    'usable' => array_map(
        fn (mixed $name): array => ['input' => $name, 'want' => isUsableDockerNetworkName($name)],
        ['coolify', 'default', 'host', '', 'web_app-01', '-bad', 'bad name', 'bad:name', 42, null],
    ),
    'ensure_commands' => [],
    'proxy_ensure' => [],
    'proxy_connect' => [],
    'collect' => [],
];

foreach (['coolify', 'web_app-01', "it's"] as $network) {
    foreach ([false, true] as $overlay) {
        foreach ([false, true] as $quiet) {
            $fixtures['networks']['ensure_commands'][] = [
                'network' => $network,
                'overlay' => $overlay,
                'quiet' => $quiet,
                'want' => dockerNetworkEnsureCommand($network, overlay: $overlay, quietCreate: $quiet),
            ];
        }
    }
    $fixtures['networks']['proxy_ensure'][] = [
        'network' => $network,
        'want' => dockerProxyNetworkEnsureCommand($network),
    ];
    $fixtures['networks']['proxy_connect'][] = [
        'network' => $network,
        'want' => dockerProxyNetworkConnectCommand($network),
    ];
}

/* Default proxy configuration --------------------------------------------- */

$defaultCases = [
    ['name' => 'traefik standalone', 'options' => ['type' => 'TRAEFIK']],
    ['name' => 'traefik networks', 'options' => ['type' => 'TRAEFIK', 'network' => 'coolify'], 'networks' => ['coolify', 'web', 'default']],
    ['name' => 'traefik only predefined networks', 'options' => ['type' => 'TRAEFIK'], 'networks' => ['default', 'host']],
    ['name' => 'traefik swarm', 'options' => ['type' => 'TRAEFIK', 'swarm' => true]],
    ['name' => 'traefik analytics', 'options' => ['type' => 'TRAEFIK', 'analytics' => true]],
    ['name' => 'traefik custom commands', 'options' => ['type' => 'TRAEFIK'], 'custom_commands' => ['--entrypoints.http.forwardedHeaders.trustedIPs=10.0.0.0/8']],
    ['name' => 'caddy standalone', 'options' => ['type' => 'CADDY']],
    ['name' => 'caddy analytics', 'options' => ['type' => 'CADDY', 'analytics' => true]],
    ['name' => 'development traefik', 'options' => ['type' => 'TRAEFIK'], 'development' => true],
];

$fixtures['default_config'] = [];
foreach ($defaultCases as $case) {
    $server = p05Server($case['options']);
    if (isset($case['networks'])) {
        $server->setRelation('standaloneDockers', collect(array_map(
            fn (string $network) => new StandaloneDocker(['network' => $network]),
            $case['networks'],
        )));
    }
    config(['app.env' => ($case['development'] ?? false) ? 'local' : 'testing']);
    $yaml = generateDefaultProxyConfiguration($server, $case['custom_commands'] ?? []);
    $fixtures['default_config'][] = [
        'name' => $case['name'],
        'type' => $case['options']['type'],
        'swarm' => $case['options']['swarm'] ?? false,
        'analytics' => $case['options']['analytics'] ?? false,
        'networks' => $case['networks'] ?? null,
        'development' => $case['development'] ?? false,
        'custom_commands' => $case['custom_commands'] ?? [],
        'want' => p05Parsed($yaml),
    ];
}
config(['app.env' => 'testing']);

/* Versions and page size --------------------------------------------------- */

$fixtures['versions'] = [
    'output' => array_map(
        fn (string $output): array => ['input' => $output, 'want' => getExactTraefikVersionFixture($output)],
        ["Version:      3.6.0\nCodename:     livarot\n", '  Version: 3.8.1', '', 'no version', "Version: 3.6\n"],
    ),
    'image' => array_map(
        function (string $image): array {
            preg_match('/traefik:(v?\d+\.\d+(?:\.\d+)?|latest)/i', $image, $matches);

            return ['input' => $image, 'want' => $matches[1] ?? null];
        },
        ['traefik:v3.6', 'traefik:3.6.0', 'traefik:latest', 'traefik:v3', 'nginx:alpine', 'registry.example.com:5000/traefik:v2.11.1', 'TRAEFIK:V3.6.0'],
    ),
];

function getExactTraefikVersionFixture(string $output): ?string
{
    return preg_match('/Version:\s+\K\d+\.\d+\.\d+/', $output, $matches) === 1 ? $matches[0] : null;
}

$fixtures['page_size'] = [
    'max_bytes' => Server::PROXY_ERROR_PAGE_MAX_BYTES,
    'ok_lengths' => [10, Server::PROXY_ERROR_PAGE_MAX_BYTES],
    'too_large_length' => Server::PROXY_ERROR_PAGE_MAX_BYTES + 1,
];

$json = json_encode($fixtures, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
file_put_contents(__DIR__.'/fixtures.json', $json."\n");

echo 'Wrote '.__DIR__.'/fixtures.json'.PHP_EOL;
