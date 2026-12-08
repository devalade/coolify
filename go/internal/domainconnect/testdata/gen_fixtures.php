<?php

/**
 * Generates fixtures.json from the real PHP CloudflareDomainConnect class, so
 * the Go port can be compared byte for byte (including the RSA signature).
 *
 * Run from the repository root of the port worktree:
 *   php go/internal/domainconnect/testdata/gen_fixtures.php
 *
 * The worktree has no Composer vendor directory, so the script loads the one
 * of the main checkout. Override it with COOLIFY_PHP_VENDOR, and the
 * application root with COOLIFY_PHP_ROOT.
 */

declare(strict_types=1);

$root = getenv('COOLIFY_PHP_ROOT') ?: dirname(__DIR__, 4);
$vendor = getenv('COOLIFY_PHP_VENDOR') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

if (! is_file($root.'/bootstrap/app.php')) {
    fwrite(STDERR, "No Laravel application at {$root}/bootstrap/app.php.\n");
    exit(1);
}

if (! is_file($vendor)) {
    fwrite(STDERR, "No Composer autoloader at {$vendor}. Set COOLIFY_PHP_VENDOR.\n");
    exit(1);
}

require $vendor;

$app = require $root.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

// The class never needs a database here. Point Laravel at an empty SQLite
// database so the instance-settings lookup fails fast and falls back to env.
config([
    'database.default' => 'sqlite',
    'database.connections.sqlite.database' => ':memory:',
    'cache.default' => 'array',
    'logging.default' => 'stderr',
]);

use App\Support\DomainConnect\CloudflareDomainConnect;

$key = trim((string) file_get_contents(__DIR__.'/domain_connect_test_key.pem'));

/**
 * Runs one call and captures its result or PHP error message.
 *
 * @param  callable():mixed  $call
 * @return array{value: mixed, error: ?string}
 */
function attempt(callable $call): array
{
    try {
        return ['value' => $call(), 'error' => null];
    } catch (Throwable $e) {
        return ['value' => null, 'error' => $e->getMessage()];
    }
}

/**
 * Applies the config a case asks for and returns a fresh instance.
 *
 * @param  array{self_hosted?: bool, private_key?: ?string, provider_id?: string, service_id?: string, key_id?: string}  $config
 */
function domainConnect(array $config): CloudflareDomainConnect
{
    config([
        'constants.coolify.self_hosted' => (bool) ($config['self_hosted'] ?? false),
        'services.domain_connect.private_key' => $config['private_key'] ?? null,
        'services.domain_connect.provider_id' => $config['provider_id'] ?? 'coolify.io',
        'services.domain_connect.service_id' => $config['service_id'] ?? 'hosting',
        'services.domain_connect.key_id' => $config['key_id'] ?? '_dcpubkeyv1',
    ]);

    return new CloudflareDomainConnect;
}

$fixtures = [
    'private_key' => $key,
    'availability' => [],
    'apply' => [],
    'hosting' => [],
    'split' => [],
];

foreach ([
    ['name' => 'cloud with key', 'self_hosted' => false, 'private_key' => $key],
    ['name' => 'cloud without key', 'self_hosted' => false, 'private_key' => null],
    ['name' => 'cloud with blank key', 'self_hosted' => false, 'private_key' => '   '],
    ['name' => 'self hosted with key', 'self_hosted' => true, 'private_key' => $key],
    ['name' => 'self hosted without key', 'self_hosted' => true, 'private_key' => null],
] as $case) {
    $instance = domainConnect($case);
    $fixtures['availability'][] = [
        'name' => $case['name'],
        'self_hosted' => $case['self_hosted'],
        'private_key' => $case['private_key'],
        'configured' => $instance->isConfigured(),
        'available' => $instance->isAvailable(),
    ];
}

$applyCases = [
    ['domain' => 'example.com', 'variables' => [], 'host' => null, 'redirect_uri' => null],
    ['domain' => 'example.com', 'variables' => ['ip' => '203.0.113.10'], 'host' => null, 'redirect_uri' => null],
    ['domain' => 'Example.COM', 'variables' => ['ip' => '203.0.113.10'], 'host' => 'App', 'redirect_uri' => 'https://app.example.com/done'],
    ['domain' => 'https://Example.com./path?q=1', 'variables' => ['ip' => '203.0.113.10'], 'host' => '@', 'redirect_uri' => '  '],
    ['domain' => 'example.com:8080', 'variables' => ['ip' => '203.0.113.10'], 'host' => 'www.', 'redirect_uri' => null],
    ['domain' => 'example.co.uk', 'variables' => ['ip' => '2001:db8::10', 'ttl' => '3600', 'domain' => 'ignored', 'key' => 'ignored', 'sig' => 'ignored', 'host' => 'ignored'], 'host' => 'api', 'redirect_uri' => null],
    ['domain' => 'example.com', 'variables' => ['empty' => '', 'null' => null], 'host' => null, 'redirect_uri' => null],
    ['domain' => 'example.com', 'variables' => ['path' => 'a b+c/d?e=f&g~h#i%j', 'unicode' => 'héllo'], 'host' => 'h~st', 'redirect_uri' => 'https://example.com/cb?a=b~c'],
    ['domain' => 'example.com', 'variables' => ['ip' => '203.0.113.10'], 'host' => null, 'redirect_uri' => null, 'self_hosted' => true],
    ['domain' => 'example.com', 'variables' => ['ip' => '203.0.113.10'], 'host' => null, 'redirect_uri' => null, 'private_key' => null],
    ['domain' => 'example.com', 'variables' => ['ip' => '203.0.113.10'], 'host' => null, 'redirect_uri' => null, 'provider_id' => 'acme.example', 'service_id' => 'dns hosting', 'key_id' => 'custom key'],
    ['domain' => '', 'variables' => [], 'host' => null, 'redirect_uri' => null],
    ['domain' => '   ', 'variables' => [], 'host' => null, 'redirect_uri' => null],
    ['domain' => 'https://', 'variables' => [], 'host' => null, 'redirect_uri' => null],
    ['domain' => 'localhost', 'variables' => [], 'host' => null, 'redirect_uri' => null],
    ['domain' => 'https://example/path', 'variables' => [], 'host' => null, 'redirect_uri' => null],
];

foreach ($applyCases as $index => $case) {
    if (! array_key_exists('private_key', $case)) {
        $case['private_key'] = $key;
    }

    $instance = domainConnect($case);
    $result = attempt(fn () => $instance->buildApplyUrl(
        $case['domain'],
        $case['variables'],
        $case['host'],
        $case['redirect_uri'],
    ));

    $fixtures['apply'][] = [
        'name' => 'apply '.$index,
        'self_hosted' => (bool) ($case['self_hosted'] ?? false),
        'private_key' => $case['private_key'],
        'provider_id' => $case['provider_id'] ?? 'coolify.io',
        'service_id' => $case['service_id'] ?? 'hosting',
        'key_id' => $case['key_id'] ?? '_dcpubkeyv1',
        'domain' => $case['domain'],
        // JSON objects lose the PHP array order; the order is part of the signature.
        'variables' => array_map(
            fn (string $name, ?string $value): array => [$name, $value],
            array_keys($case['variables']),
            array_values($case['variables']),
        ),
        'host' => $case['host'],
        'redirect_uri' => $case['redirect_uri'],
        'url' => $result['value'],
        'error' => $result['error'],
    ];
}

$hostingCases = [
    ['domain' => 'example.com', 'ip' => '203.0.113.10', 'host' => null, 'redirect_uri' => null],
    ['domain' => 'example.com', 'ip' => '203.0.113.10', 'host' => 'www', 'redirect_uri' => 'https://app.example.com/done'],
    ['domain' => 'example.co.uk', 'ip' => '2606:4700::1111', 'host' => '', 'redirect_uri' => null],
    ['domain' => 'example.com', 'ip' => 'not-an-ip', 'host' => null, 'redirect_uri' => null],
    ['domain' => 'example.com', 'ip' => '', 'host' => null, 'redirect_uri' => null],
    ['domain' => 'example.com', 'ip' => '203.0.113.10', 'host' => null, 'redirect_uri' => null, 'self_hosted' => true],
    ['domain' => 'localhost', 'ip' => 'not-an-ip', 'host' => null, 'redirect_uri' => null],
];

foreach ($hostingCases as $index => $case) {
    if (! array_key_exists('private_key', $case)) {
        $case['private_key'] = $key;
    }

    $instance = domainConnect($case);
    $result = attempt(fn () => $instance->buildHostingApplyUrl(
        $case['domain'],
        $case['ip'],
        $case['host'],
        $case['redirect_uri'],
    ));

    $fixtures['hosting'][] = [
        'name' => 'hosting '.$index,
        'self_hosted' => (bool) ($case['self_hosted'] ?? false),
        'domain' => $case['domain'],
        'ip' => $case['ip'],
        'host' => $case['host'],
        'redirect_uri' => $case['redirect_uri'],
        'url' => $result['value'],
        'error' => $result['error'],
    ];
}

$hostnames = [
    'example.com',
    'app.example.com',
    'a.b.c.example.com',
    'example.co.uk',
    'app.example.co.uk',
    'a.b.example.co.uk',
    'deep.sub.app.example.com',
    'https://App.Example.COM./path',
    'APP.EXAMPLE.COM',
    'example.com:8080',
    'example.com.',
    '.example.com',
    'app..example.com',
    'www.example.com.',
    'foo.github.io',
    'app.foo.github.io',
    'x.pages.dev',
    'x.y.z.pages.dev',
    'example.com.au',
    'shop.example.com.au',
    'example.co.jp',
    'localhost',
    'com',
    '',
    'https://localhost/path',
    '127.0.0.1',
    'example.c',
];

foreach ($hostnames as $hostname) {
    $result = attempt(fn () => CloudflareDomainConnect::splitHostname($hostname));

    $fixtures['split'][] = [
        'hostname' => $hostname,
        'domain' => $result['value']['domain'] ?? null,
        'host' => $result['value']['host'] ?? null,
        'error' => $result['error'],
    ];
}

$json = json_encode($fixtures, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);

file_put_contents(__DIR__.'/fixtures.json', $json."\n");

echo 'Wrote '.count($fixtures['apply']).' apply cases, '.count($fixtures['hosting']).' hosting cases and '.count($fixtures['split'])." hostname cases to fixtures.json\n";
