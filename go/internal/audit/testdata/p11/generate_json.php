<?php

/**
 * Writes the JSON the PHP failure-deduplication fingerprint hashes, so the Go
 * encoder can be checked against json_encode() with its default flags.
 *
 * Usage:
 *   php generate_json.php > php_json.json
 */

declare(strict_types=1);

$cases = [
    'ascii' => ['api.auth.unauthenticated', '203.0.113.9', 'forbidden', 'srv-uuid-1', 'ada@example.com', null, ['read', 'write']],
    'escaped' => ["quote\" slash/ back\\ newline\n tab\t", "héllo ☃ 😀", null, null, ' Ada@Example.COM ', 21, []],
    'encoded' => ['webhook.github.signature_failed', null, 'invalid_signature', null, '', null, null],
];

$fixture = ['php_version' => PHP_VERSION, 'cases' => []];
foreach ($cases as $name => $value) {
    $fixture['cases'][] = [
        'name' => $name,
        'value' => $value,
        'json' => json_encode($value, JSON_THROW_ON_ERROR),
    ];
}

echo json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR)."\n";
