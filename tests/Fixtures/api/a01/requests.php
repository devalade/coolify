<?php

/**
 * Requests of the OtherController, TeamController, and SecurityController area
 * (task A-01).
 *
 * Every endpoint has its success case, the 401 of a request without a token,
 * the 403 of a token without the ability, the 404 of another team's resource,
 * and the 422 of the validation body. The cases run in order against one
 * database, so the cases that create, change, or delete rows come after the
 * cases that read the seeded rows. POST /api/v1/disable is last because it
 * turns the API off for the endpoints that follow.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = [
    'Accept' => 'application/json',
    'Content-Type' => 'application/json',
];

$read = $json + ['Authorization' => 'Bearer {{tokens.read}}'];
$sensitive = $json + ['Authorization' => 'Bearer {{tokens.read_sensitive}}'];
$write = $json + ['Authorization' => 'Bearer {{tokens.write}}'];
$delete = $json + ['Authorization' => 'Bearer {{tokens.delete}}'];
$memberRead = $json + ['Authorization' => 'Bearer {{tokens.member_read}}'];
$memberWrite = $json + ['Authorization' => 'Bearer {{tokens.member_write}}'];
$otherRead = $json + ['Authorization' => 'Bearer {{tokens.other_read}}'];
$rootWrite = $json + ['Authorization' => 'Bearer {{tokens.root_write}}'];

return [
    // OtherController: health, version, the API switch, and MCP.
    [
        'name' => 'health-root',
        'method' => 'GET',
        'path' => '/api/health',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'health-v1',
        'method' => 'GET',
        'path' => '/api/v1/health',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'version',
        'method' => 'GET',
        'path' => '/api/v1/version',
        'headers' => $read,
    ],

    // TeamController: the teams the token can read.
    [
        'name' => 'teams-list',
        'method' => 'GET',
        'path' => '/api/v1/teams',
        'headers' => $read,
    ],
    [
        'name' => 'teams-list-other-team',
        'method' => 'GET',
        'path' => '/api/v1/teams',
        'headers' => $otherRead,
    ],
    [
        'name' => 'teams-list-no-token',
        'method' => 'GET',
        'path' => '/api/v1/teams',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'teams-list-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/teams',
        'headers' => $write,
    ],
    [
        'name' => 'team-by-id',
        'method' => 'GET',
        'path' => '/api/v1/teams/10',
        'headers' => $read,
    ],
    [
        'name' => 'team-by-id-other-team',
        'method' => 'GET',
        'path' => '/api/v1/teams/20',
        'headers' => $read,
    ],
    [
        'name' => 'team-by-id-not-found',
        'method' => 'GET',
        'path' => '/api/v1/teams/999',
        'headers' => $read,
    ],
    [
        'name' => 'team-members',
        'method' => 'GET',
        'path' => '/api/v1/teams/10/members',
        'headers' => $read,
    ],
    [
        'name' => 'team-members-other-team',
        'method' => 'GET',
        'path' => '/api/v1/teams/20/members',
        'headers' => $read,
    ],
    [
        'name' => 'team-current',
        'method' => 'GET',
        'path' => '/api/v1/team',
        'headers' => $read,
    ],
    [
        'name' => 'team-current-alias',
        'method' => 'GET',
        'path' => '/api/v1/teams/current',
        'headers' => $read,
    ],
    [
        'name' => 'team-current-members',
        'method' => 'GET',
        'path' => '/api/v1/team/members',
        'headers' => $memberRead,
    ],
    [
        'name' => 'team-current-members-alias',
        'method' => 'GET',
        'path' => '/api/v1/teams/current/members',
        'headers' => $read,
    ],
    [
        'name' => 'team-update-fallback',
        'method' => 'PATCH',
        'path' => '/api/v1/team',
        'headers' => $write,
        'body' => '{"is_build_server_fallback_enabled":false}',
    ],
    [
        'name' => 'team-update-scan-images',
        'method' => 'PATCH',
        'path' => '/api/v1/team',
        'headers' => $write,
        'body' => '{"scan_images_on_new_servers":true}',
    ],
    [
        'name' => 'team-update-extra-field',
        'method' => 'PATCH',
        'path' => '/api/v1/team',
        'headers' => $write,
        'body' => '{"name":"Renamed Team"}',
    ],
    [
        'name' => 'team-update-invalid-type',
        'method' => 'PATCH',
        'path' => '/api/v1/team',
        'headers' => $write,
        'body' => '{"is_build_server_fallback_enabled":"maybe"}',
    ],
    [
        'name' => 'team-update-empty',
        'method' => 'PATCH',
        'path' => '/api/v1/team',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'team-update-member',
        'method' => 'PATCH',
        'path' => '/api/v1/team',
        'headers' => $memberWrite,
        'body' => '{"scan_images_on_new_servers":true}',
    ],
    [
        'name' => 'team-update-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/team',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
        'body' => '{"scan_images_on_new_servers":true}',
    ],

    // SecurityController: private keys.
    [
        'name' => 'keys-list',
        'method' => 'GET',
        'path' => '/api/v1/security/keys',
        'headers' => $read,
    ],
    [
        'name' => 'keys-list-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/security/keys',
        'headers' => $sensitive,
    ],
    [
        'name' => 'keys-list-member',
        'method' => 'GET',
        'path' => '/api/v1/security/keys',
        'headers' => $memberRead,
    ],
    [
        'name' => 'key-by-uuid',
        'method' => 'GET',
        'path' => '/api/v1/security/keys/{{ids.key}}',
        'headers' => $read,
    ],
    [
        'name' => 'key-by-uuid-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/security/keys/{{ids.key}}',
        'headers' => $sensitive,
    ],
    [
        'name' => 'key-by-uuid-other-team',
        'method' => 'GET',
        'path' => '/api/v1/security/keys/{{ids.other_key}}',
        'headers' => $read,
    ],
    [
        'name' => 'key-by-uuid-not-found',
        'method' => 'GET',
        'path' => '/api/v1/security/keys/missing-key',
        'headers' => $read,
    ],
    [
        'name' => 'key-create-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => $read,
        'body' => '{"name":"No Ability Key"}',
    ],
    [
        'name' => 'key-create-member',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => $memberWrite,
        'body' => '{"name":"Member Key","private_key":"{{keys.new}}"}',
    ],
    [
        'name' => 'key-create-validation',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => $write,
        'body' => '{"name":"a"}',
    ],
    [
        'name' => 'key-create-not-json',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => 'this is not json',
    ],
    [
        'name' => 'key-create-empty-json',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'key-create-wrong-content-type',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'text/plain', 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"name":"Text Key"}',
    ],
    [
        'name' => 'key-create-invalid-key',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => $write,
        'body' => '{"name":"Invalid Key","private_key":"{{keys.invalid}}"}',
    ],
    [
        'name' => 'key-create-duplicate',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => $write,
        'body' => '{"name":"Duplicate Key","private_key":"{{keys.own}}"}',
    ],
    [
        'name' => 'key-create',
        'method' => 'POST',
        'path' => '/api/v1/security/keys',
        'headers' => $write,
        'body' => '{"name":"New Key","private_key":"{{keys.new}}"}',
    ],
    [
        'name' => 'key-update',
        'method' => 'PATCH',
        'path' => '/api/v1/security/keys/{{ids.key}}',
        'headers' => $write,
        'body' => '{"name":"Renamed Own Key"}',
    ],
    [
        'name' => 'key-update-extra-field',
        'method' => 'PATCH',
        'path' => '/api/v1/security/keys/{{ids.key}}',
        'headers' => $write,
        'body' => '{"name":"Renamed Again","team_id":20}',
    ],
    [
        'name' => 'key-update-invalid-name',
        'method' => 'PATCH',
        'path' => '/api/v1/security/keys/{{ids.key}}',
        'headers' => $write,
        'body' => '{"name":"a"}',
    ],
    [
        'name' => 'key-update-not-found',
        'method' => 'PATCH',
        'path' => '/api/v1/security/keys/missing-key',
        'headers' => $write,
        'body' => '{"name":"Missing Key"}',
    ],
    [
        'name' => 'key-update-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/security/keys/{{ids.key}}',
        'headers' => $delete,
        'body' => '{"name":"No Write Key"}',
    ],
    [
        'name' => 'key-delete-in-use',
        'method' => 'DELETE',
        'path' => '/api/v1/security/keys/{{ids.key}}',
        'headers' => $delete,
    ],
    [
        'name' => 'key-delete-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/security/keys/{{ids.delete_key}}',
        'headers' => $write,
    ],
    [
        'name' => 'key-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/security/keys/{{ids.delete_key}}',
        'headers' => $delete,
    ],
    [
        'name' => 'key-delete-not-found',
        'method' => 'DELETE',
        'path' => '/api/v1/security/keys/missing-key',
        'headers' => $delete,
    ],

    // OtherController: the instance switches, only for the root team.
    [
        'name' => 'mcp-enable-non-root',
        'method' => 'POST',
        'path' => '/api/v1/mcp/enable',
        'headers' => $write,
    ],
    [
        'name' => 'disable-non-root',
        'method' => 'POST',
        'path' => '/api/v1/disable',
        'headers' => $write,
    ],
    [
        'name' => 'disable-get-method',
        'method' => 'GET',
        'path' => '/api/v1/disable',
        'headers' => $rootWrite,
    ],
    [
        'name' => 'mcp-enable',
        'method' => 'POST',
        'path' => '/api/v1/mcp/enable',
        'headers' => $rootWrite,
    ],
    [
        'name' => 'mcp-disable',
        'method' => 'POST',
        'path' => '/api/v1/mcp/disable',
        'headers' => $rootWrite,
    ],
    [
        'name' => 'disable',
        'method' => 'POST',
        'path' => '/api/v1/disable',
        'headers' => $rootWrite,
    ],
    [
        'name' => 'health-after-disable',
        'method' => 'GET',
        'path' => '/api/v1/health',
        'headers' => ['Accept' => 'application/json'],
    ],
];
