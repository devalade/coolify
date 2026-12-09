<?php

/**
 * Requests of the servers area (task A-03).
 *
 * The order is the order the cases run in: the reads and the updates come
 * before the cases that create or delete servers. `{{a.b}}` is replaced with
 * seed['a']['b'].
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$read = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.read}}',
];
$write = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.write}}',
    'Content-Type' => 'application/json',
];
$delete = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.delete}}',
];

$json = static fn (array $value): string => (string) json_encode($value, JSON_UNESCAPED_SLASHES);

return [
    [
        'name' => 'list-servers',
        'method' => 'GET',
        'path' => '/api/v1/servers',
        'headers' => $read,
    ],
    [
        'name' => 'list-servers-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'list-servers-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'get-server',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-with-resources',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}',
        'query' => 'resources=true',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-resources',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/resources',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-domains',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/domains',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-domains-of-application',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/domains',
        'query' => 'uuid={{ids.application}}',
        'headers' => $read,
    ],
    [
        'name' => 'create-server',
        'method' => 'POST',
        'path' => '/api/v1/servers',
        'headers' => $write,
        'body' => $json([
            'name' => 'Created Server',
            'description' => 'Server created by the API',
            'ip' => '10.0.0.11',
            'port' => 2222,
            'user' => 'root',
            'private_key_uuid' => '{{keys.uuid}}',
            'server_role' => 'both',
            'proxy_type' => 'traefik',
        ]),
    ],
    [
        'name' => 'create-server-invalid',
        'method' => 'POST',
        'path' => '/api/v1/servers',
        'headers' => $write,
        'body' => $json(['name' => 'Invalid', 'port' => 22, 'unexpected' => 'value']),
    ],
    [
        'name' => 'create-server-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'create-server-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/servers',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'create-server-private-key-not-found',
        'method' => 'POST',
        'path' => '/api/v1/servers',
        'headers' => $write,
        'body' => $json(['ip' => '10.0.0.13', 'private_key_uuid' => 'missing-key']),
    ],
    [
        'name' => 'create-server-endpoint-in-use',
        'method' => 'POST',
        'path' => '/api/v1/servers',
        'headers' => $write,
        'body' => $json(['ip' => '10.0.0.10', 'port' => 22, 'private_key_uuid' => '{{keys.uuid}}']),
    ],
    [
        'name' => 'update-server',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}',
        'headers' => $write,
        'body' => $json([
            'name' => 'Renamed Server',
            'description' => 'Updated description',
            'concurrent_builds' => 5,
            'server_timezone' => 'Europe/Berlin',
            'connection_timeout' => 25,
            'server_disk_usage_notification_threshold' => 90,
        ]),
    ],
    [
        'name' => 'update-server-invalid',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}',
        'headers' => $write,
        'body' => $json(['port' => 70000, 'name' => "line\nbreak", 'unexpected' => true]),
    ],
    [
        'name' => 'update-server-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.other_server}}',
        'headers' => $write,
        'body' => $json(['name' => 'Renamed Server']),
    ],
    [
        'name' => 'update-server-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'validate-server-invalid-body',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.ssh_server}}/validate',
        'headers' => $write,
        'body' => $json(['install' => 'not-a-boolean']),
    ],
    [
        'name' => 'validate-server-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.ssh_server}}/validate',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'validate-server-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/validate',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'host-key-reset',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.ssh_server}}/host-key/reset',
        'headers' => $write,
        'body' => $json(['ssh_host_key' => '{{keys.public}}']),
    ],
    [
        'name' => 'host-key-reset-clears',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.ssh_server}}/host-key/reset',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'host-key-reset-invalid-key',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.ssh_server}}/host-key/reset',
        'headers' => $write,
        'body' => $json(['ssh_host_key' => 'not-a-key']),
    ],
    [
        'name' => 'host-key-reset-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/host-key/reset',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'delete-server-of-another-team',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.other_server}}',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-server-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.archive}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'delete-server-with-resources',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.server}}',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-server-archive',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.archive}}',
        'headers' => $delete,
    ],
];
