<?php

/**
 * Generates fixtures.json from the PHP implementation.
 *
 * Run from the repository root:
 *   php go/internal/domains/testdata/gen_fixtures.php
 *
 * Requires the PHP app's vendor directory (the port reads the same source base).
 */

declare(strict_types=1);

require getenv('COOLIFY_VENDOR') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

use App\Support\DomainPortOverrides;
use App\Support\DomainUrlParts;
use App\Support\ValidationPatterns;

$dir = __DIR__;

function case_(mixed ...$values): array
{
    return $values;
}

$fixtures = [];

$urlInputs = [
    null,
    '',
    '   ',
    'https://example.com',
    'http://sub.example.com:8080/path?q=1',
    'https://myapp_service.example.com',
    'http://my_app.example.com',
    'https://a_b_c.example.com/path',
    'https://example.com/a_b',
    'HTTPS://EXAMPLE.COM',
    'https://EXAMPLE.com/Mixed/Path?Token=ABC#Frag',
    'not a url',
    'example.com',
    'ht_tp://example.com',
    'ftp://example.com',
    'javascript://example.com',
    'data://example.com',
    '//example.com',
    'git.example.com:80',
    'https://exa mple.com',
    'https://exämple.com',
    'https://-bad.com',
    'https://.com',
    'https://a..b.com',
    'https://user:secret@git.example.com:80',
    'https://user@example.com',
    'https://user:pass@example.com/x',
    'https://[::1]:8080',
    'https://[::1]',
    'https://192.0.2.10:8000',
    'https://example.com:0',
    'https://example.com:1',
    'https://example.com:65535',
    'https://example.com:65536',
    'https://example.com/path with space',
    'https://example.com/%20',
    'https://example.com/ü',
    'https://example.com?x=ü',
    'https://example.com#ü',
    'https://例子.测试',
    'https://example.com.',
    'https://.example.com',
    'https://example.com:80:90',
    'http://',
    'https://:80',
    'https://user:@example.com',
    'https://:pass@example.com',
    'https://example.com/a?b=c#d',
    'https://example.com?a=1&b=2',
    'https://example.com/;x',
    'https://example.com/|x',
    'https://example.com/a\\b',
    'https://xn--mnchen-3ya.de',
    'https://example.com//double',
    'https://example.com?',
    'https://example.com#',
    'https://example.com:',
    'HtTpS://example.com',
    'https://example.com/foo/../bar',
    'https://localhost',
    'https://aaa',
    'http://192.0.2.10',
    'https://example.com:8080/',
];

$fixtures['is_valid_domain_url'] = array_map(
    fn (string|null $input): array => ['input' => $input, 'want' => $input === null ? false : isValidDomainUrl($input)],
    $urlInputs,
);

$fixtures['count_domains'] = array_map(
    fn (string|null $input): array => ['input' => $input, 'want' => countDomains($input)],
    [
        null,
        '',
        '   ',
        'https://app.coolify.io',
        ' https://app.coolify.io ',
        'https://app.coolify.io,https://cloud.coolify.io/dashboard',
        'https://a.com, https://b.com , https://c.com',
        'https://a.com,,https://b.com,',
        ',,,',
    ],
);

$fixtures['domain_conflict_key'] = array_map(
    fn (string $input): array => ['input' => $input, 'want' => domainConflictKey($input)],
    [
        'https://example.com',
        'https://example.com/',
        'https://example.com:3000',
        'https://example.com:3000/',
        'https://example.com:3000/path',
        'HTTP://EXAMPLE.COM:8080/Path',
        'http://example.com/path/',
        '[::1]:8080',
        'http://[::1]:8080/path',
        'example.com',
        'example.com:3000',
        'https://',
        '',
    ],
);

$splitInputs = [
    null,
    '',
    'http://app.example.com:8080/api?v=1#docs',
    'https://app.example.com:443',
    'https://app.example.com',
    'https://app.example.com/',
    'https://app.example.com/api/',
    'git.example.com:80',
    'not-a-url',
    'example.com/path',
    'https://',
    'https://example.com?',
    'https://example.com#',
    'https://user:pass@host:80/p?q#f',
    '//example.com:80',
    'https://[::1]:8080/x',
    'FTP://example.com',
];

$fixtures['url_parts_split'] = array_map(
    fn (string|null $input): array => ['input' => $input, 'want' => DomainUrlParts::split($input)],
    $splitInputs,
);

$composeInputs = [
    ['https', 'app.example.com', '3000', 'api/v3'],
    ['https', 'app.example.com', null, ''],
    ['http', 'app.example.com', '', ''],
    ['HTTPS', ' example.com ', ' 8080 ', '/path'],
    ['ftp', 'example.com', '', '?x=1'],
    ['https', 'example.com', '', '#frag'],
    ['https', '', '', ''],
    ['  Http  ', 'host', '443', 'a/b/'],
];

$fixtures['url_parts_compose'] = array_map(
    fn (array $c): array => [
        'scheme' => $c[0],
        'host' => $c[1],
        'port' => $c[2],
        'path' => $c[3],
        'want' => DomainUrlParts::compose($c[0], $c[1], $c[2], $c[3]),
    ],
    $composeInputs,
);

$dnsPairs = [
    ['https://example.com', 'https://example.com/path'],
    ['https://example.com', 'http://example.com'],
    ['https://example.com', 'https://www.example.com'],
    ['https://EXAMPLE.com', 'https://example.com'],
    ['https://example.com:8080', 'https://example.com:9090'],
    ['https://example.com', 'https://example.com'],
    ['not-a-url', 'not-a-url'],
    ['not-a-url', 'https://example.com'],
];

$fixtures['url_parts_has_dns_relevant_change'] = array_map(
    fn (array $c): array => ['old' => $c[0], 'new' => $c[1], 'want' => DomainUrlParts::hasDnsRelevantChange($c[0], $c[1])],
    $dnsPairs,
);

$fqdnInputs = [
    null,
    '',
    '   ',
    'http://git.example.com:80',
    'http://git.example.com:80/v1/realtime',
    'http://git.example.com',
    'https://n8n.example.com:5678',
    'http://user:secret@git.example.com:80',
    'https://example.com/',
    'https://example.com/a/',
    'https://example.com/a?b=1',
    'https://example.com/a#f',
    'not-a-url',
    'git.example.com:80',
];

$fixtures['fqdn_without_port'] = array_map(
    fn (?string $input): array => ['input' => $input, 'want' => getFqdnWithoutPort((string) $input)],
    $fqdnInputs,
);

$fixtures['host_without_port'] = array_map(
    fn (?string $input): array => ['input' => $input, 'want' => getHostWithoutPort((string) $input)],
    $fqdnInputs,
);

$fixtures['first_domain_from_list'] = array_map(
    fn (?string $input): array => ['input' => $input, 'want' => firstDomainFromList($input)],
    [
        null,
        '',
        'http://a.example.com:80,http://b.example.com:80',
        '  https://only.example.com  ',
        ',https://b.example.com',
        'https://a.example.com, https://b.example.com',
    ],
);

$fixtures['domain_port_overrides_sorted'] = array_map(
    fn (?array $input): array => ['input' => $input, 'want' => DomainPortOverrides::sorted($input)],
    [
        null,
        [],
        ['https://b.example.com' => 9090, 'https://a.example.com' => 8080],
        ['https://www.example.com' => '8080', 'https://example.com' => 3000],
    ],
);

$fixtures['domain_port_overrides_without_port'] = array_map(
    fn (string $input): array => ['input' => $input, 'want' => DomainPortOverrides::withoutPort($input)],
    [
        'https://example.com:8080',
        'https://example.com:8080/path',
        'http://example.com',
        'https://example.com/',
        'https://example.com/api/',
        'https://user:pass@example.com:8080/x',
        'git.example.com:80',
        'https://[::1]:8080/x',
        'not-a-url',
        '',
    ],
);

$normalizeInputs = [
    ['https://example.com,https://www.example.com', ['https://example.com' => 8080]],
    ['https://www.example.com,https://example.com', ['https://www.example.com' => 8080]],
    ['https://example.com,https://www.example.com', ['https://example.com' => 8080, 'https://www.example.com' => 9090]],
    ['https://,https://example.com', ['https://' => 3000, 'https://example.com' => 8080]],
    ['https://', ['https://' => 3000]],
    [null, null],
    ['', ['https://example.com' => 8080]],
    ['   ', null],
    ['https://example.com:3000', null],
    ['https://example.com:3000,https://example.com', ['https://example.com' => 9090]],
    ['https://example.com:0', null],
    ['not-a-url', null],
    ['https://a.example.com/path,https://b.example.com/path', ['https://a.example.com/path' => '8080']],
    ['https://www.example.com/path,https://example.com/path', ['https://example.com/path' => 7070]],
    ['https://example.com,https://example.com:8080', null],
    ['https://example.com,https://example.com', ['https://example.com' => 8080]],
    ['https://example.com:65535,https://example.com:8080', null],
];

$fixtures['domain_port_overrides_normalize'] = array_map(
    fn (array $c): array => [
        'fqdn' => $c[0],
        'existing' => $c[1],
        'want' => DomainPortOverrides::normalize($c[0], $c[1]),
    ],
    $normalizeInputs,
);

$fixtures['normalize_compose_service_name'] = array_map(
    fn (string $input): array => ['input' => $input, 'want' => normalizeComposeServiceName($input)],
    ['another-service', 'api.test', 'api', 'web_api', 'a-b.c_d', ''],
);

$findCases = [
    ['another-service', ['another-service', 'api.test', 'api']],
    ['another_service', ['another-service', 'api.test', 'api']],
    ['api.test', ['another-service', 'api.test', 'api']],
    ['api_test', ['another-service', 'api.test', 'api']],
    ['missing', ['another-service', 'api.test', 'api']],
    ['api-test', ['api-test', 'api.test']],
    ['api_test', ['api-test', 'api.test']],
    ['API_TEST', ['api.test', 'web']],
    ['web', ['another-service', 'api.test', 'web']],
];

$fixtures['find_compose_service_name'] = array_map(
    fn (array $c): array => ['candidate' => $c[0], 'names' => $c[1], 'want' => findComposeServiceName($c[0], $c[1])],
    $findCases,
);

$fixtures['preferred_compose_service_names_from_domain_keys'] = array_map(
    fn (array $input): array => ['input' => $input, 'want' => preferredComposeServiceNamesFromDomainKeys($input)],
    [
        ['web_api', 'web-api', 'api'],
        ['web_api', 'web-api'],
        ['api_test'],
        ['api.test', 'api_test'],
        [],
        ['a', 'a'],
    ],
);

$domainMapCases = [
    [['api.test' => ['domain' => 'https://dotted.example.com'], 'another_service' => ['domain' => 'https://legacy.example.com']], 'api.test'],
    [['api.test' => ['domain' => 'https://dotted.example.com'], 'another_service' => ['domain' => 'https://legacy.example.com']], 'another-service'],
    [['api.test' => ['domain' => 'https://dotted.example.com']], 'missing'],
    [['another-service' => ['domain' => ''], 'another_service' => ['domain' => 'https://legacy.example.com']], 'another-service'],
    [['another_service' => ['domain' => 'https://legacy.example.com']], 'another_service'],
    [['another-service' => ['domain' => ''], 'another_service' => ['domain' => '']], 'another-service'],
    [['web' => ['domain' => 'https://web.example.com']], 'web'],
    [['web' => 'https://plain.example.com'], 'web'],
    [['web' => ['domain' => null]], 'web'],
];

$fixtures['get_compose_service_domain_string'] = array_map(
    fn (array $c): array => ['domains' => $c[0], 'service' => $c[1], 'want' => getComposeServiceDomainString($c[0], $c[1])],
    $domainMapCases,
);

$fixtures['has_compose_service_domain_entry'] = array_map(
    fn (array $c): array => ['domains' => $c[0], 'service' => $c[1], 'want' => hasComposeServiceDomainEntry($c[0], $c[1])],
    [
        [['web' => ['domain' => '']], 'web'],
        [['web_api' => ['domain' => '']], 'web-api'],
        [['web-api' => ['domain' => 'https://a.example.com']], 'web_api'],
        [['other' => ['domain' => 'https://a.example.com']], 'web'],
        [[], 'web'],
    ],
);

$rekeyCases = [
    [
        [
            'another_service' => ['domain' => 'https://hyphen.example.com'],
            'api_test' => ['domain' => 'https://dotted.example.com'],
            'orphan' => ['domain' => 'https://orphan.example.com'],
        ],
        ['another-service', 'api.test'],
    ],
    [
        [
            'another_service' => ['domain' => 'https://legacy.example.com'],
            'another-service' => ['domain' => 'https://canonical.example.com'],
        ],
        ['another-service'],
    ],
    [
        [
            'another-service' => ['domain' => 'https://canonical.example.com'],
            'another_service' => ['domain' => 'https://legacy.example.com'],
        ],
        ['another-service'],
    ],
    [
        [
            'another-service' => ['domain' => ''],
            'another_service' => ['domain' => 'https://legacy.example.com'],
        ],
        ['another-service'],
    ],
    [
        [
            'another_service' => ['domain' => 'https://legacy.example.com'],
            'another-service' => ['domain' => ''],
        ],
        ['another-service'],
    ],
    [
        [
            'api-test' => ['domain' => 'https://hyphen.example.com'],
            'api.test' => ['domain' => 'https://dot.example.com'],
            'api_test' => ['domain' => 'https://legacy.example.com'],
        ],
        ['api-test', 'api.test'],
    ],
    [
        ['web' => 'https://plain.example.com'],
        ['web'],
    ],
    [
        ['web' => ['domain' => 'https://web.example.com', 'internal_port' => 3000], 'web_api' => ['domain' => '', 'internal_port' => 4000]],
        ['web-api'],
    ],
];

$fixtures['rekey_compose_domains_to_service_names'] = array_map(
    fn (array $c): array => ['domains' => $c[0], 'service_names' => $c[1], 'want' => rekeyComposeDomainsToServiceNames($c[0], $c[1])],
    $rekeyCases,
);

$putCases = [
    [
        ['another_service' => ['domain' => 'https://old.example.com']],
        'another-service',
        'https://new.example.com',
        ['another-service', 'analytics'],
    ],
    [
        [],
        'web-api',
        'https://api.example.com',
        [],
    ],
    [
        ['web_api' => ['domain' => 'https://old.example.com', 'internal_port' => 3000]],
        'web-api',
        null,
        ['web-api'],
    ],
    [
        ['web' => 'https://plain.example.com'],
        'web',
        'https://new.example.com',
        ['web'],
    ],
    [
        ['analytics' => ['domain' => 'https://analytics.example.com']],
        'web',
        'https://web.example.com',
        ['analytics', 'web'],
    ],
];

$fixtures['put_compose_service_domain'] = array_map(
    fn (array $c): array => [
        'domains' => $c[0],
        'service' => $c[1],
        'domain' => $c[2],
        'service_names' => $c[3],
        'want' => putComposeServiceDomain($c[0], $c[1], $c[2], $c[3]),
    ],
    $putCases,
);

$fixtures['application_domain_list'] = array_map(
    fn (?string $input): array => ['input' => $input, 'want' => ValidationPatterns::applicationDomainList($input)],
    [
        null,
        '',
        '   ',
        ' https://a.example.com , https://b.example.com ',
        ',https://a.example.com,',
        ',,https://a.example.com,,https://b.example.com',
        ',',
        'https://a.example.com,,,',
    ],
);

$fixtures['validate_application_domains'] = array_map(
    fn (mixed $input): array => ['input' => $input, 'want' => ValidationPatterns::validateApplicationDomains($input)],
    [
        null,
        '',
        '   ',
        'https://myapp_service.example.com',
        'https://example.com',
        'https://aaa',
        'https://localhost',
        'http://192.0.2.10:8000',
        'http://[::1]:8000',
        'https://example.com:0',
        'https://example.com:65536',
        'https://example.com:1',
        'https://example.com:65535',
        'https://example.com,http://other.example.com:8080/path',
        'https://example.com,https://aaa',
        'ftp://example.com',
        'not a url',
        'https://example.com/`evil`',
        'https://example.com/$var',
        'https://example.com/a;b',
        'https://example.com/a&b',
        'https://example.com/a|b',
        'https://example.com/a(b)',
        'https://example.com/a<b',
        'https://example.com/a>b',
        'https://example.com/a\\b',
        123,
        ['https://example.com'],
        'http://example.com:8080',
        'HTTP://EXAMPLE.COM',
        'https://example.com/a_b?q=1#f',
        'https://.com',
        'https://-bad.com',
        'https://exa mple.com',
    ],
);

$fixtures['normalize_application_domains'] = array_map(
    fn (?string $input): array => ['input' => $input, 'want' => ValidationPatterns::normalizeApplicationDomains($input)],
    [
        null,
        '',
        '   ',
        ' HTTPS://EXAMPLE.COM/MixedCase/Path?Token=ABC#Fragment, http://Sub.EXAMPLE.com/Api/V1 ',
        'https://example.com',
        'https://example.com:8080/path',
        'https://user:pass@EXAMPLE.com:8080/P?Q=1#F',
        ',https://a.example.com,',
        'not a url',
        'https://example.com?',
        'https://example.com#',
    ],
);

$fixtures['normalize_application_domain_url'] = array_map(
    fn (string $input): array => ['input' => $input, 'want' => ValidationPatterns::normalizeApplicationDomainUrl($input)],
    [
        'https://Example.com/Path?Q=1#Frag',
        'HTTPS://EXAMPLE.COM',
        'HTTPS://user:Pass@EXAMPLE.COM:8080/A/B?C=D#E',
        'http://example.com',
        'https://example.com?',
        'https://example.com#',
        'not a url',
        'example.com',
        'https://example.com:8080',
        'https://example.com/',
    ],
);

$fixtures['is_valid_health_check_host'] = array_map(
    fn (?string $input): array => ['input' => $input, 'want' => ValidationPatterns::isValidHealthCheckHost($input)],
    [
        null,
        '',
        'localhost',
        'example.com',
        '192.0.2.10',
        '::1',
        '[::1]',
        '::ffff:1.2.3.4',
        '[gggg::1]',
        'exa mple.com',
        'http://example.com',
        'host:80',
        '-host',
    ],
);

$portInputs = [
    '8080:80',
    '127.0.0.1:8080:80',
    '[::1]::80/udp',
    '127.0.0.1:8080:80/tcp',
    '3000:3000, 8080:80/udp',
    '3000:3000,8080:80/udp',
    '80',
    ':80',
    '8080:',
    '8080-8090:80-90',
    '8080:80/sctp',
    '8080:80/tcp/udp',
    '999.999.999.999:8080:80',
    '[::1]:8080:80',
    '::80',
    '',
    '3000:3000,',
    '3000:3000;8080:80',
    'abc:def',
    '0:0',
];

$fixtures['is_valid_port_mapping'] = array_map(
    fn (string $input): array => ['input' => $input, 'want' => preg_match(ValidationPatterns::PORT_MAPPINGS_PATTERN, $input) === 1],
    $portInputs,
);

$exposedPortsInputs = [
    '80',
    '80,443',
    '1',
    '65535',
    '0',
    '65536',
    '80,',
    ',80',
    '80,443,8080',
    '80,abc',
    '',
    '80, 443',
    '80,443,65536',
];

$fixtures['is_valid_exposed_ports'] = array_map(
    fn (string $input): array => [
        'input' => $input,
        'want' => validateExposedPortsFixture($input),
    ],
    $exposedPortsInputs,
);

function validateExposedPortsFixture(string $value): bool
{
    if (preg_match('/^(\d+)(,\d+)*$/', $value) !== 1) {
        return false;
    }
    foreach (explode(',', $value) as $port) {
        if ((int) $port < 1 || (int) $port > 65535) {
            return false;
        }
    }

    return true;
}

file_put_contents($dir.'/fixtures.json', json_encode($fixtures, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");

echo 'Wrote '.$dir.'/fixtures.json'.PHP_EOL;
