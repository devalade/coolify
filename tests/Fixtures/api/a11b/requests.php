<?php

/**
 * Requests of the database API remainder (task A-11b).
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = ['Accept' => 'application/json', 'Content-Type' => 'application/json'];

return [
    // Delete.
    [
        'name' => 'delete-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.delete_postgres}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'delete-unknown-database',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/a11b-missing',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'delete-database-of-another-team',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.postgres_other_team}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'delete-sqlite-database-mounted-by-an-application',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.sqlite}}?delete_volumes=0&delete_configurations=0&delete_connected_networks=0',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'delete-database',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.delete_postgres}}?delete_volumes=0&delete_configurations=0&delete_connected_networks=0&delete_backups=0',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'get-deleted-database',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.delete_postgres}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'list-envs-of-deleted-database',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.delete_postgres}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],

    // Move.
    [
        'name' => 'move-without-environment',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.mysql}}/move',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{}',
    ],
    [
        'name' => 'move-unknown-environment',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.mysql}}/move',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"environment_uuid":"a11b-missing-environment"}',
    ],
    [
        'name' => 'move-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.mysql}}/move',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"environment_uuid":"{{ids.staging}}","name":"Not Allowed"}',
    ],
    [
        'name' => 'move-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.mysql}}/move',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"environment_uuid":"{{ids.staging}}"}',
    ],
    [
        'name' => 'get-mysql-after-move',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.mysql}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'move-database-to-same-environment',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.mysql}}/move',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"environment_uuid":"{{ids.staging}}"}',
    ],

    // Clone.
    [
        'name' => 'clone-without-destination',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/clone',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{}',
    ],
    [
        'name' => 'clone-invalid-name',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/clone',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"destination_uuid":"{{ids.destination}}","name":"x"}',
    ],
    [
        'name' => 'clone-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/clone',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"destination_uuid":"{{ids.destination}}","clone_volumes":"yes"}',
    ],
    [
        'name' => 'clone-unknown-destination',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/clone',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"destination_uuid":"a11b-missing-destination"}',
    ],
    [
        'name' => 'clone-volumes-needs-deploy',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/clone',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"destination_uuid":"{{ids.destination}}","clone_volumes":true}',
    ],
    [
        'name' => 'clone-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/clone',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"destination_uuid":"{{ids.destination_two}}"}',
    ],
    [
        'name' => 'clone-database-with-name',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/clone',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"destination_uuid":"{{ids.destination_two}}","name":"Named Clone"}',
    ],

    // Logs: authorization only, because the seed server is not reachable.
    [
        'name' => 'logs-without-token',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/logs',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'logs-with-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/logs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'logs-unknown-database',
        'method' => 'GET',
        'path' => '/api/v1/databases/a11b-missing/logs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'logs-database-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres_other_team}}/logs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],

    // Environment variables.
    [
        'name' => 'list-envs',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'list-envs-with-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'create-env-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.read}}'],
        'body' => '{"key":"APP_ENV","value":"production"}',
    ],
    [
        'name' => 'create-env-invalid-key',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"1 APP ENV","value":"production"}',
    ],
    [
        'name' => 'create-env',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"APP_ENV","value":"production","comment":"The environment."}',
    ],
    [
        'name' => 'list-envs-after-create',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'create-env-duplicate-key',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"APP_ENV","value":"staging"}',
    ],
    [
        'name' => 'update-env',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"APP_ENV","value":"staging","is_literal":true}',
    ],
    [
        'name' => 'update-unknown-env',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"key":"MISSING_KEY","value":"x"}',
    ],
    [
        'name' => 'bulk-envs-without-data',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs/bulk',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{}',
    ],
    [
        'name' => 'bulk-envs',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs/bulk',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"data":[{"key":"BULK_ONE","value":"one"},{"key":"BULK_TWO","value":"two","is_multiline":true}]}',
    ],
    [
        'name' => 'delete-env-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs/{{ids.clone_secret}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'delete-env-unknown',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs/a11b-missing-env',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'delete-env',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs/{{ids.clone_secret}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'list-envs-after-delete',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/envs',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],

    // Storages.
    [
        'name' => 'list-storages',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'list-storages-with-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'create-storage-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.read}}'],
        'body' => '{"type":"persistent","name":"data","mount_path":"/data"}',
    ],
    [
        'name' => 'create-storage-invalid-type',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"type":"memory","name":"data","mount_path":"/data"}',
    ],
    [
        'name' => 'create-storage-without-name',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"type":"persistent","mount_path":"/data"}',
    ],
    [
        'name' => 'create-storage-with-parent-segment',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"type":"persistent","name":"data","mount_path":"/data/../etc"}',
    ],
    [
        'name' => 'create-storage-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"type":"persistent","name":"data","mount_path":"/data","host_path":"/etc"}',
    ],
    [
        'name' => 'create-persistent-storage',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"type":"persistent","name":"data","mount_path":"/var/lib/postgresql/data2"}',
    ],
    [
        'name' => 'list-storages-after-create',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'update-storage-unknown',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"type":"persistent","uuid":"a11b-missing-storage","mount_path":"/data"}',
    ],
    [
        'name' => 'update-storage-without-identifier',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"type":"persistent","mount_path":"/data"}',
    ],
    [
        'name' => 'update-persistent-storage',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"type":"persistent","uuid":"{{ids.clone_volume}}","mount_path":"/var/lib/postgresql/data3"}',
    ],
    [
        'name' => 'delete-storage-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages/{{ids.clone_volume}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'delete-storage-unknown',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages/a11b-missing-storage',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'delete-storage',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages/{{ids.clone_volume}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'list-storages-after-delete',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/storages',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],

    // Tags.
    [
        'name' => 'list-tags',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'create-tag-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.read}}'],
        'body' => '{"tag_name":"analytics"}',
    ],
    [
        'name' => 'create-tag-both-fields',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"tag_name":"analytics","tag_names":["analytics"]}',
    ],
    [
        'name' => 'create-tag-without-name',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"tag_names":[]}',
    ],
    [
        'name' => 'create-tag-too-short',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"tag_name":" a "}',
    ],
    [
        'name' => 'create-tag',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"tag_names":["Analytics","<b>Reporting</b>"]}',
    ],
    [
        'name' => 'delete-tag-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags/{{ids.tag_database}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'delete-tag-unknown',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags/a11b-missing-tag',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'delete-tag-not-on-resource',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags/{{ids.tag_unlinked}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'delete-tag',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags/{{ids.tag_database}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'list-tags-after-delete',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.clone_postgres}}/tags',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],

    // Lifecycle actions.
    [
        'name' => 'start-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.stopped_postgres}}/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'start-already-running',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.postgres}}/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'start-unknown-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/a11b-missing/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'start-stopped-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.stopped_postgres}}/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'stop-already-stopped',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.stopped_postgres}}/stop',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'stop-running-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.redis}}/stop',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'restart-running-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.mongodb}}/restart',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],

    // The backup configurations of the list endpoint.
    [
        'name' => 'list-databases',
        'method' => 'GET',
        'path' => '/api/v1/databases',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'list-databases-with-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/databases',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
];
