<?php

/**
 * Requests of the services API remainder (task A-12b): create from a template
 * and from a compose file, the compose reparse of an update, and the delete.
 *
 * The lifecycle actions queue their job, so their success responses run the
 * job on the synchronous fixture queue and reach a server that the fixture does
 * not have. That is why only their refusal paths are recorded here; the job
 * dispatch and the job itself are covered by the Go tests of this task.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = ['Accept' => 'application/json'];

$read = $json + ['Authorization' => 'Bearer {{tokens.read}}'];
$write = $json + [
    'Authorization' => 'Bearer {{tokens.write}}',
    'Content-Type' => 'application/json',
];
$delete = $json + ['Authorization' => 'Bearer {{tokens.delete}}'];
$deploy = $json + ['Authorization' => 'Bearer {{tokens.deploy}}'];

$compose = 'c2VydmljZXM6CiAgd2ViOgogICAgaW1hZ2U6IG5naW54OjEuMjctYWxwaW5lCiAgICBlbnZpcm9ubWVudDoKICAgICAgLSBTRVJWSUNFX0ZRRE5fV0VCXzgwCiAgICBwb3J0czoKICAgICAgLSAiODAiCiAgZGI6CiAgICBpbWFnZTogcG9zdGdyZXM6MTYtYWxwaW5lCiAgICBlbnZpcm9ubWVudDoKICAgICAgUE9TVEdSRVNfUEFTU1dPUkQ6IGV4YW1wbGUK';
$updateCompose = 'c2VydmljZXM6CiAgYXBwOgogICAgaW1hZ2U6IG5naW54OjEuMjctYWxwaW5lCiAgd29ya2VyOgogICAgaW1hZ2U6IGFscGluZTozLjIwCiAgICBjb21tYW5kOiBzbGVlcCBpbmZpbml0eQo=';
$badCompose = 'c2VydmljZXM6CiAgd2ViOiBbdW5jbG9zZWQK';

return [
    // Create: the request checks of POST /services.
    [
        'name' => 'create-service-without-token',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $json + ['Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'create-service-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.deploy}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"type":"memos","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-with-type-and-compose',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","docker_compose_raw":"'.$compose.'","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-without-type-and-compose',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server","unknown_field":"x"}',
    ],
    [
        'name' => 'create-service-without-environment',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-project","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-unknown-project',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-missing-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-unknown-environment',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-project","environment_name":"staging","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-unknown-server',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-missing-server"}',
    ],
    [
        'name' => 'create-service-on-build-server',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-build-server"}',
    ],
    [
        'name' => 'create-service-on-server-without-destination',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-bare-server"}',
    ],
    [
        'name' => 'create-service-multiple-destinations-without-uuid',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-two-server"}',
    ],
    [
        'name' => 'create-service-unknown-destination',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-two-server","destination_uuid":"a12b-missing-destination"}',
    ],
    [
        'name' => 'create-service-unknown-template',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"a12b-not-a-template","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-invalid-base64',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"docker_compose_raw":"not-base64!","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-invalid-yaml',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"docker_compose_raw":"'.$badCompose.'","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],

    // Create: the template branch, then the compose branch.
    [
        'name' => 'create-service-from-template',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"type":"memos","name":"Memos Stack","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-from-compose',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"name":"Stack Created","description":"Created through the API.","docker_compose_raw":"'.$compose.'","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server"}',
    ],
    [
        'name' => 'create-service-from-compose-on-two-destinations',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"name":"Stack Two Networks","docker_compose_raw":"'.$compose.'","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-two-server","destination_uuid":"a12b-two-destination-two"}',
    ],
    [
        'name' => 'list-services-after-creates',
        'method' => 'GET',
        'path' => '/api/v1/services',
        'headers' => $read,
    ],

    // Update: the compose reparse.
    [
        'name' => 'update-service-with-compose',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"name":"Stack Reparsed","docker_compose_raw":"'.$updateCompose.'"}',
    ],
    [
        'name' => 'show-service-after-reparse',
        'method' => 'GET',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $read,
    ],
    [
        'name' => 'update-service-with-url',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"urls":[{"name":"app","url":"https://reparsed.example.com"}]}',
    ],
    [
        'name' => 'show-service-after-url',
        'method' => 'GET',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $read,
    ],
    [
        'name' => 'update-service-with-conflicting-url',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"urls":[{"name":"app","url":"https://web.example.com"}]}',
    ],
    [
        'name' => 'update-service-with-unknown-container-url',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"urls":[{"name":"missing","url":"https://missing.example.com"}]}',
    ],
    [
        'name' => 'update-service-with-duplicate-urls',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"urls":[{"name":"app","url":"https://dup.example.com"},{"name":"worker","url":"https://dup.example.com"}]}',
    ],
    [
        'name' => 'update-service-with-invalid-url',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"urls":[{"name":"app","url":"not a url"}]}',
    ],
    [
        'name' => 'create-service-with-conflicting-url',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"name":"Stack Conflict","docker_compose_raw":"'.$compose.'","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server","urls":[{"name":"web","url":"https://web.example.com"}]}',
    ],
    [
        'name' => 'create-service-with-url',
        'method' => 'POST',
        'path' => '/api/v1/services',
        'headers' => $write,
        'body' => '{"name":"Stack URL","docker_compose_raw":"'.$compose.'","project_uuid":"a12b-project","environment_name":"production","server_uuid":"a12b-server","urls":[{"name":"web","url":"https://created.example.com"}]}',
    ],
    [
        'name' => 'update-service-with-invalid-base64',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"docker_compose_raw":"not-base64!"}',
    ],
    [
        'name' => 'update-service-with-invalid-yaml',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"docker_compose_raw":"'.$badCompose.'"}',
    ],
    [
        'name' => 'update-service-extra-field',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $write,
        'body' => '{"unknown_field":"x"}',
    ],
    [
        'name' => 'update-service-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/services/a12b-reparse-service',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.read}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"name":"Stack Reparsed"}',
    ],

    // Delete.
    [
        'name' => 'delete-service-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/services/a12b-delete-service',
        'headers' => $read,
    ],
    [
        'name' => 'delete-unknown-service',
        'method' => 'DELETE',
        'path' => '/api/v1/services/a12b-missing',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-service-of-another-team',
        'method' => 'DELETE',
        'path' => '/api/v1/services/a12b-other-service',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-service',
        'method' => 'DELETE',
        'path' => '/api/v1/services/a12b-delete-service',
        'headers' => $delete,
    ],
    [
        'name' => 'show-deleted-service',
        'method' => 'GET',
        'path' => '/api/v1/services/a12b-delete-service',
        'headers' => $read,
    ],

    // Lifecycle refusals, so the delete and the create above did not hide them.
    [
        'name' => 'start-service-already-running',
        'method' => 'POST',
        'path' => '/api/v1/services/a12b-service/start',
        'headers' => $deploy,
    ],
    [
        'name' => 'stop-service-already-stopped',
        'method' => 'POST',
        'path' => '/api/v1/services/a12b-reparse-service/stop',
        'headers' => $deploy,
    ],
];
