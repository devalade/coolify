<?php

/**
 * Records what the PHP image scan engine produces, so the Go port can prove
 * the same command lists, parsers, and rules.
 *
 * Usage:
 *   php record.php /path/to/coolify/vendor/autoload.php > e21/fixture.json
 *
 * The script needs no database. It boots the Laravel app only for config(),
 * the models, and the serverDockerConfigPrefix() helper.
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
    'APP_DEBUG' => 'true',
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

use App\Models\ImageSbom;
use App\Models\ImageScan;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Services\ImageScan\Finding;
use App\Services\ImageScan\GrypeReportParser;
use App\Services\ImageScan\IgnoreMatcher;
use App\Services\ImageScan\ImageRef;
use App\Services\ImageScan\Package;
use App\Services\ImageScan\RelevanceRules;
use App\Services\ImageScan\SbomDocument;
use App\Services\ImageScan\ScannerCommands;
use App\Services\ImageScan\SecurityRules;
use App\Services\ImageScan\SyftPackageParser;
use App\Services\ImageScan\TagSelector;
use App\Services\ImageScan\ScannerText;
use Illuminate\Support\Carbon;
use Illuminate\Support\Str;

function e21Server(array $data): Server
{
    $server = new Server([
        'id' => 1,
        'name' => 'golden',
        'user' => $data['user'] ?? 'root',
        'server_metadata' => $data['metadata'] ?? null,
    ]);
    if (($data['settings'] ?? null) !== null) {
        $server->setRelation('settings', new ServerSetting($data['settings']));
    } else {
        $server->setRelation('settings', null);
    }

    return $server;
}

function e21Auth(string $registry): string
{
    return base64_encode(json_encode([
        'auths' => [
            $registry => ['auth' => base64_encode('user:pass')],
        ],
    ], JSON_UNESCAPED_SLASHES));
}

function e21Case(callable $call): array
{
    try {
        return ['ok' => $call()];
    } catch (Throwable $e) {
        return ['error' => $e->getMessage()];
    }
}

$root = ['user' => 'root', 'settings' => [
    'image_scan_memory_mb' => 1024,
    'image_scan_syft_timeout' => 600,
    'image_scan_grype_timeout' => 600,
    'image_scan_cpus' => 1.0,
], 'metadata' => ['cpus' => 8, 'memory_bytes' => 16 * 1024 ** 3]];

$nonRoot = ['user' => 'ubuntu', 'settings' => [
    'image_scan_memory_mb' => 4096,
    'image_scan_syft_timeout' => 1200,
    'image_scan_grype_timeout' => 1800,
    'image_scan_cpus' => 2.0,
], 'metadata' => ['cpus' => 2, 'memory_bytes' => 4 * 1024 ** 3]];

$clamped = ['user' => 'root', 'settings' => [
    'image_scan_memory_mb' => 8192,
    'image_scan_syft_timeout' => 9999,
    'image_scan_grype_timeout' => 10,
    'image_scan_cpus' => 8.0,
], 'metadata' => ['cpus' => 1, 'memory_bytes' => 1500 * 1024 ** 2]];

$unset = ['user' => 'root', 'settings' => null, 'metadata' => []];

$servers = ['root' => $root, 'non-root' => $nonRoot, 'clamped' => $clamped, 'unset' => $unset];
$runId = 'scanrun01';
$hex = str_repeat('a', 64);
$hex2 = str_repeat('b', 64);
$dockerHubAuth = e21Auth('https://index.docker.io/v1/');
$ghcrAuth = e21Auth('ghcr.io');

$calls = [
    ['prepare', []],
    ['scannerImages', []],
    ['dbUpdate', []],
    ['dbStatus', []],
    ['pull', ['nginx:1.27']],
    ['inspect', ['ghcr.io/acme/app:1.2.3']],
    ['diskFree', []],
    ['diskUsage', []],
    ['sbomFromLocal', ['nginx:1.27', $hex]],
    ['hostPackagesSize', []],
    ['sbomFromHost', []],
    ['sbomFromRegistry', ['nginx:1.27', 'linux/amd64', 'nginx-1-27', $dockerHubAuth]],
    ['sbomFromRegistry', ['ghcr.io/acme/app:2.0.1', 'linux/arm64/v8', 'app-2-0-1', $ghcrAuth]],
    ['grype', ['host']],
    ['grype', [$hex]],
    ['packages', ['host']],
    ['tags', ['nginx', null]],
    ['tags', ['ghcr.io/acme/app:2.0.1', $ghcrAuth]],
    ['digest', ['nginx:1.27', null, null]],
    ['digest', ['ghcr.io/acme/app:2.0.1', 'linux/arm64', $ghcrAuth]],
    ['cleanup', []],
    ['deleteScannerData', []],
    ['runningContainers', []],
    ['deleteSboms', [['sha256:'.$hex, 'sha256:'.$hex2]]],
];

$commands = [];
foreach ($servers as $serverName => $serverData) {
    foreach ($calls as $call) {
        [$method, $args] = $call;
        $name = $serverName.'-'.$method.implode('-', array_map(
            fn ($arg) => is_array($arg) ? 'list'.count($arg) : (string) ($arg ?? 'null'),
            $args,
        ));
        $result = e21Case(function () use ($serverData, $method, $args, $runId) {
            $commands = new ScannerCommands(e21Server($serverData), $runId);

            return $commands->{$method}(...$args);
        });
        $commands[] = [
            'name' => $name,
            'server' => $serverData,
            'method' => $method,
            'args' => $args,
        ] + $result;
    }
}

$errors = [
    ['invalid run id', $root, 'new', ['BAD RUN ID']],
    ['invalid platform', $root, 'sbomFromRegistry', ['nginx:1.27', 'linux/amd 64', 'nginx', null]],
    ['invalid sbom name', $root, 'grype', ['../sbom']],
    ['invalid image id', $root, 'sbomFromLocal', ['nginx:1.27', 'nothex']],
    ['empty delete', $root, 'deleteSboms', [[]]],
    ['invalid auth base64', $root, 'tags', ['nginx', '!!!']],
    ['auth for another registry', $root, 'tags', ['nginx', $ghcrAuth]],
    ['invalid image', $root, 'pull', ['Not An Image']],
];
foreach ($errors as [$name, $serverData, $method, $args]) {
    $result = e21Case(function () use ($serverData, $method, $args, $runId) {
        if ($method === 'new') {
            new ScannerCommands(e21Server($serverData), $args[0]);

            return [];
        }

        return (new ScannerCommands(e21Server($serverData), $runId))->{$method}(...$args);
    });
    $commands[] = ['name' => $name, 'server' => $serverData, 'method' => $method, 'args' => $args] + $result;
}

$imageRefs = [];
foreach ([
    'nginx', 'nginx:1.27', 'library/nginx:latest', 'docker.io/library/nginx:1.27',
    'index.docker.io/library/redis:7', 'ghcr.io/acme/app:2.0.1', 'localhost:5000/team/app:dev',
    'registry.example.com:8443/a/b/c:1.2.3', 'nginx@sha256:'.str_repeat('c', 64),
    'nginx:1.27@sha256:'.str_repeat('d', 64),
    'gitlab.example.com/group/dependency_proxy/containers/redis:7.2',
    'gitlab.example.com/group/dependency_proxy/containers/alpine:3.20',
    'registry.example.com/team/dependency_proxy/containers/redis',
    'docker.io/acme/app:1', 'localhost/app:1', 'registry:5000/app:1',
    '', 'Not An Image', 'NGINX', 'nginx:', 'nginx:1.27:3', 'nginx:sha256:abc',
    'nginx@sha256:abc', 'nginx@md5:'.str_repeat('c', 64), 'a/b/c/d:1',
    '-bad:1', 'nginx:-tag', 'nginx:sha-abc',
] as $ref) {
    $imageRefs[] = ['ref' => $ref] + e21Case(function () use ($ref) {
        $image = ImageRef::parse($ref);

        return [
            'registry' => $image->registry,
            'repository' => $image->repository,
            'tag' => $image->tag,
            'digest' => $image->digest,
            'qualified' => $image->qualifiedName(),
            'string' => (string) $image,
            'official' => $image->isDockerOfficial(),
            'upstream' => $image->dockerHubUpstream() === null ? null : (string) $image->dockerHubUpstream(),
        ];
    });
}
foreach (['1.27', 'sha256-abc', 'a'.str_repeat('b', 127), 'a'.str_repeat('b', 128), '_x', 'v1.2.3-rc1', '1.0+build'] as $tag) {
    $imageRefs[] = ['tag' => $tag, 'isValidTag' => ImageRef::isValidTag($tag), 'withTag' => e21Case(fn () => (string) ImageRef::parse('nginx:1')->withTag($tag))];
}

$outputs = [];
foreach ([
    "coolify-scan-exit pull 0\ncoolify-scan-payload\nhello",
    "junk\ncoolify-scan-exit grype 137 12345\ncoolify-scan-oom grype\ncoolify-scan-tls grype\n",
    "coolify-scan-exit sbom 0\r\ncoolify-scan-exit db-status 0 5\r\ncoolify-scan-oom sbom\r\ncoolify-scan-oom sbom\r\ncoolify-scan-tls tags\r\ncoolify-scan-payload\r\ncoolify-scan-exit fake 1",
    "coolify-scan-exit disk-db 0 0\ncoolify-scan-exit disk-sboms 0 17\n",
    '',
    null,
] as $output) {
    $outputs[] = ['input' => $output, 'want' => ScannerCommands::parseOutput($output)];
}

$texts = [
    'clean' => [],
    'title' => [],
    'tidy' => [],
    'stored' => [],
    'fallback' => [],
];
foreach ([
    ['plain', 20], ["a\x00b\x1b[31mc\xE2\x80\xAE", 100], ['é'."\u{200B}".'x', 2], [123, 3], [null, 5], [1.5, 3],
] as [$value, $max]) {
    $texts['clean'][] = ['value' => $value, 'max' => $max, 'want' => ScannerText::clean($value, $max)];
}
foreach ([
    ['A remote attacker can execute code in the parser.', null, 'pkg', '1.0', 'high'],
    ['[1.0.9-10.0.1] - CVE-2024-1234 fixed in update', 'The component allows a denial of service through a crafted request.', 'pkg', '1.0', 'high'],
    ['**Bold** text with `code` and [link](https://example.com) plus https://example.com/x.', null, 'pkg', '1.0', 'medium'],
    ['Issue summary: vulnerable function allows an overflow when parsing a large input value.', null, 'pkg', '1.0', 'critical'],
    ['short', 'Related description with enough words to become the title.', 'pkg', '1.0', 'low'],
    ['', null, 'pkg', '', 'unknown'],
    ['# Heading and a sentence that is long enough to be a title.\nSecond', null, 'pkg', '1.0', 'high'],
    ['__Bold text__ here with enough words.', null, 'pkg', '1.0', 'high'],
    ['Use `code` here with enough words.', null, 'pkg', '1.0', 'medium'],
    ['First sentence.  Second sentence has more words.', null, 'pkg', '1.0', 'high'],
    ['An unmatched ` tick stays where it is in this title.', null, 'pkg', '1.0', 'low'],
] as [$desc, $related, $package, $version, $severity]) {
    $texts['title'][] = ['desc' => $desc, 'related' => $related, 'package' => $package, 'version' => $version, 'severity' => $severity, 'want' => ScannerText::title($desc, $related, $package, $version, $severity)];
}
foreach ([
    '[1.0.9-10.0.1] - Fixes [Orabug: 123] a bug [CVE-2024-1234]',
    '- first changelog entry - second part',
    'Summary: A vulnerability in the parser',
    '  multiple   spaces  ',
    'Plain title',
    '',
] as $text) {
    $texts['tidy'][] = ['text' => $text, 'want' => ScannerText::tidyTitle($text)];
}
foreach ([
    ['[1.0] - changelog entry', 'pkg', '1.0', 'high'],
    ['', 'pkg', '1.0', 'high'],
    ['Description: A real title', 'pkg', '1.0', 'medium'],
] as [$text, $package, $version, $severity]) {
    $texts['stored'][] = ['text' => $text, 'package' => $package, 'version' => $version, 'severity' => $severity, 'want' => ScannerText::storedTitle($text, $package, $version, $severity)];
}
foreach ([['pkg', '1.0', 'high'], ['', '', ''], ['pkg  with  spaces', '2', 'medium']] as [$package, $version, $severity]) {
    $texts['fallback'][] = ['package' => $package, 'version' => $version, 'severity' => $severity, 'want' => ScannerText::fallbackTitle($package, $version, $severity)];
}

$syftLines = [
    '{"id":"pkg1","name":"openssl","version":"3.0.1","type":"deb","licenses":["Apache-2.0"],"purl":"pkg:deb/openssl@3.0.1","layer":"sha256:abc"}',
    '{"id":"pkg2","name":"zlib","version":"1.3","type":"apk","licenses":[],"purl":"","layer":""}',
    '{"layers":[{"id":"sha256:abc"}]}',
    'not json',
    '{"name":"no-id"}',
    '{"id":"pkg3","name":"libc","version":"2","type":"rpm","licenses":["MIT","BSD"],"purl":"pkg:rpm/libc@2","layer":"sha256:def"}',
];
$syft = [
    ['ndjson' => implode("\n", $syftLines), 'limit' => 10000],
    ['ndjson' => implode("\n", $syftLines), 'limit' => 2],
];
foreach ($syft as &$case) {
    $parsed = (new SyftPackageParser)->parse($case['ndjson'], $case['limit']);
    $case['want'] = [
        'packages' => array_map(fn (Package $p) => $p->toArray(), $parsed['packages']),
        'truncated' => $parsed['truncated'],
    ];
}
unset($case);

$grypeRows = [
    '{"eol":{"name":"alpine","version":"3.19"}}',
    '{"id":"CVE-2024-1234","rel":["GHSA-aaaa","CVE-2024-1234"],"sev":"High","pkg":"openssl","ver":"3.0.1","type":"deb","art":"a1","fix":"fixed","fixv":["3.0.2"],"sugg":"3.0.2","kev":true,"epss":0.5,"risk":8.4,"desc":"A remote attacker can execute code. More text.","cvss":[{"source":"nvd@nist.gov","version":3.1,"score":9.8},{"source":"vendor","version":4.0,"score":8.0}],"rcvss":[],"ns":"nvd:cpe","mt":"cpe"}',
    '{"id":"GHSA-bbbb","rel":["CVE-2023-9999"],"sev":"negligible","pkg":"libc","ver":"2.0","type":"apk","art":"a2","fix":"wont-fix","fixv":[],"kev":false,"epss":0.01,"risk":1.2,"desc":"Short desc","cvss":[{"source":"vendor","version":3.0,"score":6.5}],"rcvss":[{"source":"nvd@nist.gov","version":3.1,"score":7.2}],"ns":"alpine:distro","mt":"exact-direct-match"}',
    '{"id":"CVE-2022-0001","rel":[],"sev":"medium","pkg":"linux-image-1","ver":"1","type":"deb","art":"a3","fix":"not-fixed","fixv":[],"kev":false,"risk":5.6,"desc":"Kernel issue with a long enough description.","cvss":[],"rcvss":[],"ns":"debian:distro","mt":"exact-indirect-match"}',
    '{"id":"bad id!","sev":"high","pkg":"x"}',
    '{"id":"CVE-2021-1111","rel":[],"sev":"Low","pkg":"x","ver":"1","fix":"fixed","fixv":["2"],"cvss":[{"source":"nvd","version":2.0,"score":9.0}],"rcvss":[],"ns":"nvd"}',
    '{"id":"CVE-2020-2222","rel":[],"sev":"unknown","pkg":"y","ver":"1","cvss":[{"source":"nvd","version":3.1,"score":11},{"source":"nvd","version":3.1,"score":4.4}],"ns":"nvd"}',
];
$grype = [
    ['ndjson' => implode("\n", $grypeRows), 'limit' => 5000],
    ['ndjson' => implode("\n", $grypeRows), 'limit' => 2],
];
foreach ($grype as &$case) {
    $parsed = (new GrypeReportParser)->parse($case['ndjson'], $case['limit']);
    $case['want'] = [
        'findings' => array_map(fn (Finding $f) => $f->toArray(), $parsed['findings']),
        'truncated' => $parsed['truncated'],
        'eol' => $parsed['eol'],
    ];
}
unset($case);

$tagSelector = new TagSelector;
$tags = [
    ['1.2.3', ['1.2.3', '1.2.4', '1.3.0', '2.0.0', '2.0.1', 'latest', 'sha-abc', '1.2.4-rc1']],
    ['15-alpine', ['15-alpine', '15.4-alpine', '16-alpine', '15.3-alpine', '15', '14-alpine']],
    ['v8.0.40', ['v8.0.40', 'v8.0.45', 'v8.1.0', 'v9.0.0', 'v8.0.39']],
    ['8.0.40', ['8.0.40', '8.0.45', '8.1.0', '9.0.0']],
    ['latest', ['latest', '1.0.0']],
    ['sha256-abc', ['sha256-abc']],
    ['1.0.0-alpha', ['1.0.0-alpha', '1.0.0-beta']],
    ['2024.01', ['2024.01', '2024.02', '2025.01']],
    ['1.0-slim', ['1.0-slim', '1.0.1-slim', '1.0-alpine', '2.0-slim']],
    ['v1', ['v1', 'v2', 'v2.1']],
];
$tagCases = [];
foreach ($tags as [$current, $list]) {
    $tagCases[] = ['current' => $current, 'tags' => $list, 'want' => $tagSelector->select($current, $list), 'isVersion' => $tagSelector->isVersion($current)];
}

$findingRows = [
    ['id' => 'CVE-2024-1', 'severity' => 'high', 'package' => 'openssl', 'version' => '3.0.1', 'kev' => true, 'epss' => 0.01, 'cvssScore' => 5.0, 'type' => 'deb', 'namespace' => 'nvd:cpe'],
    ['id' => 'CVE-2024-2', 'severity' => 'medium', 'package' => 'libc', 'version' => '2.0', 'kev' => false, 'epss' => 0.2, 'cvssScore' => 7.5, 'type' => 'apk', 'namespace' => 'alpine:distro'],
    ['id' => 'CVE-2024-3', 'severity' => 'medium', 'package' => 'express', 'version' => '4.0.0', 'kev' => false, 'epss' => 0.01, 'cvssScore' => null, 'type' => 'npm', 'namespace' => 'github:language:javascript'],
    ['id' => 'CVE-2024-4', 'severity' => 'low', 'package' => 'zlib', 'version' => '1.3', 'kev' => false, 'epss' => null, 'cvssScore' => null, 'type' => 'deb', 'namespace' => 'debian:distro'],
];
$security = [];
foreach ([[false], [true]] as [$countMedium]) {
    $findings = array_map(fn (array $row) => Finding::fromArray($row), $findingRows);
    $rules = RelevanceRules::fromIgnores(collect(), $countMedium);
    $security[] = [
        'count_medium' => $countMedium,
        'signals' => array_map(fn (Finding $f) => SecurityRules::exploitSignal($f), $findings),
        'relevant' => array_map(fn (Finding $f) => SecurityRules::isRelevant($f, $rules), $findings),
        'ids' => SecurityRules::relevantIds($findings, $rules),
        'cpe_only' => array_map(fn (Finding $f) => SecurityRules::isCpeOnlyOsMatch($f), $findings),
    ];
}

$ignoreCases = [];
try {
    Carbon::setTestNow('2026-12-08T12:00:00Z');
    $ignore = function (array $values, string $createdAt): App\Models\ImageScanIgnore {
        $model = new App\Models\ImageScanIgnore($values);
        $model->created_at = Carbon::parse($createdAt);

        return $model;
    };
    $ignoreSetup = [
        ['vulnerability_id' => 'CVE-2024-2', 'package' => null, 'created_at' => '2026-12-01T00:00:00Z', 'expires_at' => null],
        ['vulnerability_id' => null, 'package' => 'openssl', 'created_at' => '2026-12-01T00:00:00Z', 'expires_at' => null],
        ['vulnerability_id' => 'CVE-2024-4', 'package' => null, 'created_at' => '2026-01-01T00:00:00Z', 'expires_at' => null],
        ['vulnerability_id' => 'CVE-2024-3', 'package' => null, 'created_at' => '2026-12-01T00:00:00Z', 'expires_at' => '2026-12-02T00:00:00Z'],
    ];
    $ignores = collect(array_map(
        fn (array $row) => $ignore(
            ['vulnerability_id' => $row['vulnerability_id'], 'package' => $row['package'], 'expires_at' => $row['expires_at']],
            $row['created_at'],
        ),
        $ignoreSetup,
    ));
    $matcher = IgnoreMatcher::fromIgnores($ignores);
    $findings = array_map(fn (array $row) => Finding::fromArray($row), $findingRows);
    $ignoreCases = array_map(fn (Finding $f) => [
        'id' => $f->id,
        'matched' => $matcher->matches($f)?->vulnerability_id,
        'matched_package' => $matcher->matches($f)?->package,
    ], $findings);
} finally {
    Carbon::setTestNow();
}

$sbom = [
    ['format' => 'cyclonedx', 'want' => null],
    ['format' => 'spdx', 'want' => null],
];
$sbomSetup = [
    'image_ref' => 'nginx:1.27',
    'packages' => [
        ['id' => 'p1', 'name' => 'openssl', 'version' => '3.0.1', 'type' => 'deb', 'licenses' => ['Apache-2.0', 'MIT'], 'purl' => 'pkg:deb/openssl@3.0.1', 'layerId' => 'l1'],
        ['id' => 'p2', 'name' => 'zlib', 'version' => '', 'type' => 'apk', 'licenses' => [], 'purl' => '', 'layerId' => ''],
        ['id' => 'p3', 'name' => 'libc', 'version' => '2', 'type' => 'rpm', 'licenses' => ['MIT OR BSD'], 'purl' => 'pkg:rpm/libc@2', 'layerId' => ''],
    ],
];
Carbon::setTestNow('2026-12-08T12:00:00Z');
try {
    $scan = new ImageScan(['image_ref' => $sbomSetup['image_ref']]);
    $document = new ImageSbom(['packages' => $sbomSetup['packages']]);
    foreach ($sbom as &$case) {
        $want = $case['format'] === 'cyclonedx' ? SbomDocument::cycloneDx($scan, $document) : SbomDocument::spdx($scan, $document);
        $json = json_encode($want, JSON_UNESCAPED_SLASHES);
        $json = preg_replace('/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i', '<uuid>', $json);
        $case['want'] = json_decode($json, true);
    }
    unset($case);
} finally {
    Carbon::setTestNow();
}

$fixture = [
    'commands' => $commands,
    'image_refs' => $imageRefs,
    'outputs' => $outputs,
    'texts' => $texts,
    'syft' => $syft,
    'grype' => $grype,
    'tag_selector' => $tagCases,
    'security' => $security,
    'ignore_setup' => $ignoreSetup,
    'ignores' => $ignoreCases,
    'sbom_setup' => $sbomSetup,
    'sbom' => $sbom,
];

echo json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_PRESERVE_ZERO_FRACTION), "\n";
