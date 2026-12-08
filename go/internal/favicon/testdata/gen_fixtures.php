<?php

/**
 * Generates fixtures.json from the real PHP DomainFavicon class and the
 * DnsRecordHints address check it depends on.
 *
 * Run from the repository root of the port worktree:
 *   php go/internal/favicon/testdata/gen_fixtures.php
 *
 * The worktree has no Composer vendor directory, so the script loads the one
 * of the main checkout. Override it with COOLIFY_PHP_VENDOR, and the
 * application root with COOLIFY_PHP_ROOT.
 */

declare(strict_types=1);

$vendor = getenv('COOLIFY_PHP_VENDOR') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

if (! is_file($vendor)) {
    fwrite(STDERR, "No Composer autoloader at {$vendor}. Set COOLIFY_PHP_VENDOR.\n");
    exit(1);
}

require $vendor;

use App\Support\DnsRecordHints;
use App\Support\DomainFavicon;

$urls = [
    'https://example.com',
    'https://example.com/',
    'https://example.com:8443/path?q=1',
    'http://example.com:80',
    'https://Example.COM:8080',
    'HTTPS://EXAMPLE.COM',
    'https://example.com.',
    'https://user:pass@example.com/x',
    'https://user@Example.com:80/x',
    'https://8.8.8.8',
    'https://8.8.8.8:3000/',
    'https://[2606:4700::1111]/',
    'https://[2606:4700::1111]:8443/x',
    'https://[::1]/',
    'https://[fd00::1]:8000/',
    'https://localhost',
    'https://app.localhost:3000',
    'https://foo.local',
    'https://x.lan',
    'https://y.internal',
    'https://z.home.arpa',
    'https://t.test',
    'https://10.0.0.5',
    'https://192.168.1.1:3000',
    'https://127.0.0.1',
    'https://169.254.1.1',
    'https://100.64.0.1',
    'https://100.128.0.1',
    'https://224.0.0.1',
    'https://1-2-3-4.sslip.io/',
    'https://10-0-0-5.sslip.io/',
    'https://8-8-8-8.sslip.io/',
    'https://fd00--1.sslip.io/',
    'https://2606-4700--1111.sslip.io/',
    'https://a.b.1-2-3-4.nip.io/',
    'https://999-1-1-1.sslip.io/',
    'https://foo-1.sslip.io/',
    'https://foo.sslip.io/',
    'not a url',
    'example.com',
    '',
    '//example.com',
    'https://exa mple.com',
    'https://example.com:65536/x',
    'https://example.com:abc/x',
    'https://:80',
    'http://',
];

$dnsCases = [
    [null, null],
    ['ok', null],
    ['ok', ''],
    ['ok', '  '],
    ['ok', '8.8.8.8'],
    ['ok', '203.0.113.10'],
    ['ok', '10.0.0.1'],
    ['ok', '100.64.0.9'],
    ['ok', '::1'],
    ['ok', '2606:4700::1111'],
    ['ok', 'garbage'],
    ['pending', '10.0.0.1'],
    ['failed', '10.0.0.1'],
];

$fixtures = [
    'urls' => [],
    'addresses' => [],
];

foreach ($urls as $url) {
    foreach ($dnsCases as [$status, $ip]) {
        $fixtures['urls'][] = [
            'url' => $url,
            'dns_status' => $status,
            'expected_ip' => $ip,
            'favicon' => DomainFavicon::url($url, $status, $ip),
        ];
    }
}

$addresses = [
    '8.8.8.8',
    '1.1.1.1',
    '203.0.113.10',
    '10.0.0.1',
    '10.255.255.255',
    '172.15.255.255',
    '172.16.0.1',
    '172.31.255.255',
    '172.32.0.1',
    '192.168.0.1',
    '169.254.1.1',
    '127.0.0.1',
    '127.255.255.255',
    '0.0.0.0',
    '0.1.2.3',
    '100.63.255.255',
    '100.64.0.0',
    '100.64.0.1',
    '100.127.255.254',
    '100.128.0.1',
    '100.191.255.255',
    '100.192.0.1',
    '223.255.255.255',
    '224.0.0.1',
    '239.255.255.255',
    '240.0.0.1',
    '255.255.255.255',
    '::1',
    '::',
    '2a00:1450:4001::1',
    '2001:db8::1',
    '2606:4700::1111',
    'fc00::1',
    'fd00::1',
    'fdff:ffff::1',
    'fe7f::1',
    'fe80::1',
    'febf::1',
    'fec0::1',
    'ff02::1',
    '::ffff:127.0.0.1',
    '::ffff:10.0.0.1',
    '::ffff:8.8.8.8',
    '::ffff:100.64.0.1',
    '64:ff9b::1',
    '5f00::1',
    'not-an-ip',
    '010.1.1.1',
    '1.2.3',
    ' 8.8.8.8 ',
    '',
];

foreach ($addresses as $address) {
    $fixtures['addresses'][] = [
        'address' => $address,
        'public' => DnsRecordHints::isPublicAddress($address),
    ];
}

$json = json_encode($fixtures, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);

file_put_contents(__DIR__.'/fixtures.json', $json."\n");

echo 'Wrote '.count($fixtures['urls']).' favicon cases and '.count($fixtures['addresses'])." address cases to fixtures.json\n";
