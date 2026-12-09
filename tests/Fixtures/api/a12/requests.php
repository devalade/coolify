<?php

/**
 * Requests of the services area (task A-12).
 *
 * The reads run first, on the seeded rows, then the updates and the lifecycle
 * actions, then the reads that prove what the writes left behind. The service
 * update runs after the part reads on purpose: the PHP service update reparses
 * the compose file and rewrites its applications and databases, which the
 * service engine (E-13) owns, so no recorded read observes that side effect.
 *
 * The lifecycle actions that queue a job are recorded only on their refusal
 * paths: the fixture queue is synchronous, so a dispatch would run the job and
 * reach a server that the fixture does not have. Their success responses are
 * covered by the handler and noted in the task report.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = ['Accept' => 'application/json'];

$read = $json + ['Authorization' => 'Bearer {{tokens.read}}'];
$sensitive = $json + ['Authorization' => 'Bearer {{tokens.read_sensitive}}'];
$write = $json + [
    'Authorization' => 'Bearer {{tokens.write}}',
    'Content-Type' => 'application/json',
];
$delete = $json + ['Authorization' => 'Bearer {{tokens.delete}}'];
$deploy = $json + ['Authorization' => 'Bearer {{tokens.deploy}}'];

return [
    [
        'name' => 'list-services',
        'method' => 'GET',
        'path' => '/api/v1/services',
        'headers' => $read,
    ],
    [
        'name' => 'show-service',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service',
        'headers' => $read,
    ],
    [
        'name' => 'show-service-for-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service',
        'headers' => $sensitive,
    ],
    [
        'name' => 'show-service-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-other-service',
        'headers' => $read,
    ],
    [
        'name' => 'show-unknown-service',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-missing',
        'headers' => $read,
    ],
    [
        'name' => 'list-services-without-token',
        'method' => 'GET',
        'path' => '/api/v1/services',
        'headers' => $json,
    ],
    [
        'name' => 'list-services-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/services',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'list-service-applications',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service/applications',
        'headers' => $read,
    ],
    [
        'name' => 'list-service-applications-of-unknown-service',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-missing/applications',
        'headers' => $read,
    ],
    [
        'name' => 'show-service-application',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service/applications/a12-app-web',
        'headers' => $read,
    ],
    [
        'name' => 'show-unknown-service-application',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service/applications/a12-missing',
        'headers' => $read,
    ],
    [
        'name' => 'list-service-databases',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service/databases',
        'headers' => $read,
    ],
    [
        'name' => 'show-service-database',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service/databases/a12-db-postgres',
        'headers' => $read,
    ],
    [
        'name' => 'show-unknown-service-database',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service/databases/a12-missing',
        'headers' => $read,
    ],
    [
        'name' => 'update-service-application',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service/applications/a12-app-web',
        'headers' => $write,
        'body' => '{"human_name":"Frontend","description":"Updated through the API.","exclude_from_status":true}',
    ],
    [
        'name' => 'update-service-application-unknown-field',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service/applications/a12-app-web',
        'headers' => $write,
        'body' => '{"nope":"value"}',
    ],
    [
        'name' => 'update-unknown-service-application',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service/applications/a12-missing',
        'headers' => $write,
        'body' => '{"human_name":"Frontend"}',
    ],
    [
        'name' => 'show-service-application-after-update',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service/applications/a12-app-web',
        'headers' => $read,
    ],
    [
        'name' => 'update-service-database',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service/databases/a12-db-postgres',
        'headers' => $write,
        'body' => '{"human_name":"Main database","description":"Updated through the API."}',
    ],
    [
        'name' => 'update-service-database-unknown-field',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service/databases/a12-db-postgres',
        'headers' => $write,
        'body' => '{"nope":"value"}',
    ],
    [
        'name' => 'update-unknown-service-database',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service/databases/a12-missing',
        'headers' => $write,
        'body' => '{"human_name":"Main database"}',
    ],
    [
        'name' => 'show-service-database-after-update',
        'method' => 'GET',
        'path' => '/api/v1/services/a12-service/databases/a12-db-postgres',
        'headers' => $read,
    ],
    [
        'name' => 'update-service',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service',
        'headers' => $write,
        'body' => '{"name":"Stack Alpha","description":"Updated through the API."}',
    ],
    [
        'name' => 'update-service-unknown-field',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service',
        'headers' => $write,
        'body' => '{"nope":"value"}',
    ],
    [
        'name' => 'update-service-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12-service',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.read}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"name":"Stack Alpha"}',
    ],
    [
        'name' => 'start-service-already-running',
        'method' => 'POST',
        'path' => '/api/v1/services/a12-service/start',
        'headers' => $deploy,
    ],
    [
        'name' => 'start-service-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/services/a12-service/start',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'stop-service-already-stopped',
        'method' => 'POST',
        'path' => '/api/v1/services/a12-stopped-service/stop',
        'headers' => $deploy,
    ],
    [
        'name' => 'restart-unknown-service',
        'method' => 'POST',
        'path' => '/api/v1/services/a12-missing/restart',
        'headers' => $deploy,
    ],
    [
        'name' => 'start-service-application-on-an-unreachable-server',
        'method' => 'POST',
        'path' => '/api/v1/services/a12-service/applications/a12-app-web/start',
        'headers' => $deploy,
    ],
    [
        'name' => 'start-service-application-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/services/a12-service/applications/a12-app-web/start',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'start-service-database-on-an-unreachable-server',
        'method' => 'POST',
        'path' => '/api/v1/services/a12-service/databases/a12-db-postgres/start',
        'headers' => $deploy,
    ],
    [
        'name' => 'delete-service-delete-from-coolify-only-parameter',
        'method' => 'DELETE',
        'path' => '/api/v1/services/a12-service',
        'query' => 'delete_from_coolify_only=1',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-service-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/services/a12-service',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'delete-unknown-service',
        'method' => 'DELETE',
        'path' => '/api/v1/services/a12-missing',
        'headers' => $delete,
    ],
];
