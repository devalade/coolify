<?php

/**
 * Requests of the shared environment variable and secret manager area (task A-15).
 *
 * The cases run in order against one seeded database, so a create is listed and
 * deleted by a later case. The network actions of the secret manager (listing
 * keys, importing references) need a reachable source and are covered by the
 * X-03 fixtures instead; their no-source and validation answers are here.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = [
    'Accept' => 'application/json',
    'Content-Type' => 'application/json',
];

return [
    // ── Team shared environment variables ──────────────────────────────
    [
        'name' => 'team-envs-list-read',
        'method' => 'GET',
        'path' => '/api/v1/team/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'team-envs-list-root',
        'method' => 'GET',
        'path' => '/api/v1/team/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.root}}'],
    ],
    [
        'name' => 'team-envs-list-no-token',
        'method' => 'GET',
        'path' => '/api/v1/team/envs',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'team-envs-list-without-read',
        'method' => 'GET',
        'path' => '/api/v1/team/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'team-envs-create',
        'method' => 'POST',
        'path' => '/api/v1/team/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"TEAM_NEW","value":"new-value","is_literal":true,"is_multiline":true,"comment":"created by api"}',
    ],
    [
        'name' => 'team-envs-create-duplicate',
        'method' => 'POST',
        'path' => '/api/v1/team/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"TEAM_VAR","value":"another"}',
    ],
    [
        'name' => 'team-envs-create-invalid-key',
        'method' => 'POST',
        'path' => '/api/v1/team/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"1 invalid key","value":"x"}',
    ],
    [
        'name' => 'team-envs-create-invalid-boolean',
        'method' => 'POST',
        'path' => '/api/v1/team/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"BAD_BOOLEAN_VAR","is_literal":"yes"}',
    ],
    [
        'name' => 'team-envs-create-invalid-value',
        'method' => 'POST',
        'path' => '/api/v1/team/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"BAD_VALUE_VAR","value":5}',
    ],
    [
        'name' => 'team-envs-create-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/team/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"EXTRA_FIELD_VAR","value":"x","unknown":"y"}',
    ],
    [
        'name' => 'team-envs-create-empty-body',
        'method' => 'POST',
        'path' => '/api/v1/team/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{}',
    ],
    [
        'name' => 'team-envs-create-without-write',
        'method' => 'POST',
        'path' => '/api/v1/team/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.read}}'],
        'body' => '{"key":"NO_WRITE_VAR","value":"x"}',
    ],
    [
        'name' => 'team-envs-update',
        'method' => 'PATCH',
        'path' => '/api/v1/team/envs/{{ids.team_env}}',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"value":"updated-team-value","is_multiline":true}',
    ],
    [
        'name' => 'team-envs-update-locked',
        'method' => 'PATCH',
        'path' => '/api/v1/team/envs/{{ids.locked_env}}',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.root}}'],
        'body' => '{"is_shown_once":false,"value":"unlocked-value"}',
    ],
    [
        'name' => 'team-envs-update-missing',
        'method' => 'PATCH',
        'path' => '/api/v1/team/envs/{{ids.missing_env}}',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"value":"x"}',
    ],
    [
        'name' => 'team-envs-update-empty-body',
        'method' => 'PATCH',
        'path' => '/api/v1/team/envs/{{ids.team_env}}',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{}',
    ],
    [
        'name' => 'team-envs-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/team/envs/{{ids.team_env}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'team-envs-delete-missing',
        'method' => 'DELETE',
        'path' => '/api/v1/team/envs/{{ids.missing_env}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],

    // ── Project shared environment variables ───────────────────────────
    [
        'name' => 'project-envs-list',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'project-envs-list-other-team',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.other_project}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'project-envs-create',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"PROJECT_NEW","value":"project-new"}',
    ],
    [
        'name' => 'project-envs-create-missing-key',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"value":"no-key"}',
    ],
    [
        'name' => 'project-envs-update',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.project}}/envs/{{ids.project_env}}',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"value":"project-updated","comment":"changed"}',
    ],
    [
        'name' => 'project-envs-update-other-scope',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.project}}/envs/{{ids.other_team_env}}',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"value":"cross-team"}',
    ],
    [
        'name' => 'project-envs-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.project}}/envs/{{ids.project_env}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],

    // ── Environment shared environment variables ───────────────────────
    [
        'name' => 'environment-envs-list',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/environments/{{ids.environment}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'environment-envs-list-by-uuid',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/environments/{{ids.environment_uuid}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'environment-envs-list-unknown',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/environments/{{ids.unknown_environment}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'environment-envs-create',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/environments/{{ids.environment}}/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"ENV_NEW","value":"env-new","comment":"env comment"}',
    ],
    [
        'name' => 'environment-envs-update',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.project}}/environments/{{ids.environment}}/envs/{{ids.environment_env}}',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"value":"env-updated"}',
    ],
    [
        'name' => 'environment-envs-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.project}}/environments/{{ids.environment}}/envs/{{ids.environment_env}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],

    // ── Server shared environment variables ────────────────────────────
    [
        'name' => 'server-envs-list',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'server-envs-list-other-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'server-envs-create',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/envs',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"SERVER_NEW","value":"server-new"}',
    ],
    [
        'name' => 'server-envs-update',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/envs/{{ids.server_env}}',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"value":"server-updated"}',
    ],
    [
        'name' => 'server-envs-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.server}}/envs/{{ids.server_env}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],

    // ── Secret manager source ──────────────────────────────────────────
    [
        'name' => 'secret-manager-show',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'secret-manager-show-other-team',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.other_application}}/secret-manager',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'secret-manager-show-without-read',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'secret-manager-show-database',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.database}}/secret-manager',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'secret-manager-update',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"integration_token_uuid":"{{ids.vault_token}}","settings":{"mount":"kv","path":"shop"}}',
    ],
    [
        'name' => 'secret-manager-update-settings-not-array',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"integration_token_uuid":"{{ids.vault_token}}","settings":"nope"}',
    ],
    [
        'name' => 'secret-manager-update-missing-settings',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"integration_token_uuid":"{{ids.vault_token}}"}',
    ],
    [
        'name' => 'secret-manager-update-extra-field',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"integration_token_uuid":"{{ids.vault_token}}","settings":{"mount":"kv","path":"shop"},"unknown":"x"}',
    ],
    [
        'name' => 'secret-manager-update-unknown-token',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"integration_token_uuid":"a15-token-missing"}',
    ],
    [
        'name' => 'secret-manager-update-empty-body',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{}',
    ],
    [
        'name' => 'secret-manager-show-after-update',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.root}}'],
    ],
    [
        'name' => 'secret-manager-destroy',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'secret-manager-show-unlinked',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'secret-manager-destroy-again',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'secret-manager-keys-no-source',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager/keys',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'secret-manager-import-no-source',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager/import',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'secret-manager-references-no-source',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager/references',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"API_KEY"}',
    ],
    [
        'name' => 'secret-manager-relink',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"integration_token_uuid":"{{ids.doppler_token}}","settings":{"project":"shop","config":"prod"}}',
    ],
    [
        'name' => 'secret-manager-references-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager/references',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"API_KEY","unknown":"x"}',
    ],
    [
        'name' => 'secret-manager-update-delete-token',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/secret-manager',
        'headers' => [...$json, 'Authorization' => 'Bearer {{tokens.delete}}'],
        'body' => '{"integration_token_uuid":"{{ids.doppler_token}}"}',
    ],
];
