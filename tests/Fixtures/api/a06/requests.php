<?php

/**
 * Requests of the server transfer area (task A-06).
 *
 * Reads come before writes, and the cases that change a row come after the
 * reads of the same server. The two import cases with a real bundle run last:
 * the import creates a server with the UUID and the SSH endpoint of the bundle,
 * so every check case runs before it.
 *
 * `{{a.b}}` is replaced with seed['a']['b'].
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$bundlePath = __DIR__.'/bundle.json';
$bundleContents = file_get_contents($bundlePath);
if ($bundleContents === false) {
    throw new RuntimeException("The seed did not write {$bundlePath}.");
}
$bundle = json_decode($bundleContents, true);
if (! is_array($bundle)) {
    throw new RuntimeException("{$bundlePath} is not a JSON object.");
}

$guest = ['Accept' => 'application/json'];
$read = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.read}}',
];
$sensitive = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.sensitive}}',
];
$write = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.write}}',
    'Content-Type' => 'application/json',
];
$writeSensitive = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.write_sensitive}}',
    'Content-Type' => 'application/json',
];
$writeDeploy = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.write_deploy}}',
    'Content-Type' => 'application/json',
];
$memberSensitive = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.member_sensitive}}',
];
$memberWrite = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.member_write}}',
    'Content-Type' => 'application/json',
];
$memberWriteDeploy = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.member_write_deploy}}',
    'Content-Type' => 'application/json',
];
$otherRead = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.other_read}}',
];
$otherWriteDeploy = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.other_write_deploy}}',
    'Content-Type' => 'application/json',
];

$json = static fn (array $value): string => (string) json_encode($value, JSON_UNESCAPED_SLASHES);

$statusQuery = static fn (array $extra): string => http_build_query($extra, '', '&', PHP_QUERY_RFC3986);
$importCheckQuery = $statusQuery([
    'server_uuid' => 'a06-import-server',
    'ip' => $seed['probe']['ip'],
    'port' => (int) $seed['probe']['port'],
    'schema_version' => 1,
]);
$unreachableCheckQuery = $statusQuery([
    'server_uuid' => 'a06-import-server',
    'ip' => '127.0.0.1',
    'port' => (int) $seed['probe']['closed_port'],
    'schema_version' => 1,
]);

return [
    // Transfer status --------------------------------------------------------
    [
        'name' => 'get-transfer-status',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.status_server}}/transfer',
        'headers' => $sensitive,
    ],
    [
        'name' => 'get-transfer-status-member',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.status_server}}/transfer',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.member_read}}'],
    ],
    [
        'name' => 'get-transfer-status-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.status_server}}/transfer',
        'headers' => $guest,
    ],
    [
        'name' => 'get-transfer-status-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.status_server}}/transfer',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'get-transfer-status-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/transfer',
        'headers' => $read,
    ],
    [
        'name' => 'get-transfer-status-without-metadata',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.plain_server}}/transfer',
        'headers' => $read,
    ],

    // Migrate ----------------------------------------------------------------
    [
        'name' => 'migrate-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => $json(['target_url' => 'https://target.example.com', 'target_token' => 'token']),
    ],
    [
        'name' => 'migrate-without-sensitive',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => $write,
        'body' => $json(['target_url' => 'https://target.example.com', 'target_token' => 'token']),
    ],
    [
        'name' => 'migrate-without-owner-role',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => $memberSensitive,
        'body' => $json(['target_url' => 'https://target.example.com', 'target_token' => 'token']),
    ],
    [
        'name' => 'migrate-without-owner-policy',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.admin_write_sensitive}}',
            'Content-Type' => 'application/json',
        ],
        'body' => $json(['target_url' => 'https://93.184.216.34', 'target_token' => 'token']),
    ],
    [
        'name' => 'migrate-unresolvable-target',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => $writeSensitive,
        'body' => $json(['target_url' => 'https://does-not-exist.example.com', 'target_token' => 'token']),
    ],
    [
        'name' => 'migrate-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/migrate',
        'headers' => $writeSensitive,
        'body' => $json(['target_url' => 'https://target.example.com', 'target_token' => 'token']),
    ],
    [
        'name' => 'migrate-not-json',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write_sensitive}}', 'Content-Type' => 'text/plain'],
        'body' => 'target_url=https://target.example.com',
    ],
    [
        'name' => 'migrate-missing-fields',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => $writeSensitive,
        'body' => $json(['target_url' => 'https://93.184.216.34']),
    ],
    [
        'name' => 'migrate-invalid-url',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => $writeSensitive,
        'body' => $json(['target_url' => 'not-a-url', 'target_token' => 'token']),
    ],
    [
        'name' => 'migrate-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => $writeSensitive,
        'body' => $json(['target_url' => 'https://target.example.com', 'target_token' => 'token', 'force' => true]),
    ],
    [
        'name' => 'migrate-http-target',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => $writeSensitive,
        'body' => $json(['target_url' => 'http://target.example.com', 'target_token' => 'token']),
    ],
    [
        'name' => 'migrate-blank-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.migrate_server}}/migrate',
        'headers' => $writeSensitive,
        'body' => $json(['target_url' => 'https://93.184.216.34', 'target_token' => '   ']),
    ],

    // Import check -----------------------------------------------------------
    [
        'name' => 'check-import',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $importCheckQuery,
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-import-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $importCheckQuery,
        'headers' => $guest,
    ],
    [
        'name' => 'check-import-without-write-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $importCheckQuery,
        'headers' => $read,
    ],
    [
        'name' => 'check-import-without-deploy-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $importCheckQuery,
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'check-import-without-admin-role',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $importCheckQuery,
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.member_write_deploy}}'],
    ],
    [
        'name' => 'check-import-missing-fields',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-import-invalid-ip',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $statusQuery(['server_uuid' => 'a06-import-server', 'ip' => 'bad ip!']),
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-import-unsupported-version',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $statusQuery([
            'server_uuid' => 'a06-import-server',
            'ip' => $seed['probe']['ip'],
            'port' => (int) $seed['probe']['port'],
            'schema_version' => 99,
        ]),
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-import-existing-uuid',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $statusQuery([
            'server_uuid' => $seed['ids']['status_server'],
            'ip' => $seed['probe']['ip'],
            'port' => (int) $seed['probe']['port'],
        ]),
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-import-system-sources',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $statusQuery([
            'server_uuid' => 'a06-import-server',
            'ip' => $seed['probe']['ip'],
            'port' => (int) $seed['probe']['port'],
            'system_github_apps' => ['a06-system-gh', 'a06-missing-gh'],
        ]),
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-import-unreachable-port',
        'method' => 'GET',
        'path' => '/api/v1/servers/import/check',
        'query' => $unreachableCheckQuery,
        'headers' => $writeDeploy,
    ],

    // Transfer complete ------------------------------------------------------
    [
        'name' => 'complete-transfer-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.complete_server}}/transfer/complete',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'complete-transfer-without-admin-role',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.complete_server}}/transfer/complete',
        'headers' => $memberWrite,
        'body' => '{}',
    ],
    [
        'name' => 'complete-transfer-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/transfer/complete',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'complete-transfer-invalid-url',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.complete_server}}/transfer/complete',
        'headers' => $write,
        'body' => $json(['target_instance_url' => 'not-a-url']),
    ],
    [
        'name' => 'complete-transfer',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.complete_server}}/transfer/complete',
        'headers' => $write,
        'body' => $json(['export_id' => 'a06-export-complete', 'target_instance_url' => 'https://93.184.216.34']),
    ],

    // Import -----------------------------------------------------------------
    [
        'name' => 'import-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => $json(['bundle' => $bundle]),
    ],
    [
        'name' => 'import-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}', 'Content-Type' => 'application/json'],
        'body' => $json(['bundle' => $bundle]),
    ],
    [
        'name' => 'import-without-admin-role',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => $memberWriteDeploy,
        'body' => $json(['bundle' => $bundle]),
    ],
    [
        'name' => 'import-missing-bundle',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => $writeDeploy,
        'body' => '{}',
    ],
    [
        'name' => 'import-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => $writeDeploy,
        'body' => $json(['bundle' => $bundle, 'force' => true]),
    ],
    [
        'name' => 'import-invalid-bundle',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => $writeDeploy,
        'body' => $json(['bundle' => ['schema_version' => 1]]),
    ],
    [
        'name' => 'import-adopt-without-preserved-uuids',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => $writeDeploy,
        'body' => $json(['bundle' => $bundle, 'preserve_uuids' => false]),
    ],
    [
        'name' => 'import-dry-run',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => $writeDeploy,
        'body' => $json(['bundle' => $bundle, 'dry_run' => true]),
    ],
    [
        'name' => 'import',
        'method' => 'POST',
        'path' => '/api/v1/servers/import',
        'headers' => $writeDeploy,
        'body' => $json(['bundle' => $bundle]),
    ],
];
