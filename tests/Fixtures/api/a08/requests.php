<?php

/**
 * Requests of the applications update and environment variable area (task
 * A-08).
 *
 * The reads run first. The updates and environment variable writes follow, and
 * a read after each group shows what the write stored. The stop and restart
 * actions run last, because they queue a deployment of the seeded application.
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
$other = $json + [
    'Authorization' => 'Bearer {{tokens.other}}',
    'Content-Type' => 'application/json',
];

return [
    [
        'name' => 'list-envs',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $read,
    ],
    [
        'name' => 'list-envs-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $other,
    ],
    [
        'name' => 'list-envs-of-unknown-application',
        'method' => 'GET',
        'path' => '/api/v1/applications/a08-missing/envs',
        'headers' => $read,
    ],
    [
        'name' => 'list-envs-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $deploy,
    ],
    [
        'name' => 'update-application',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $write,
        'body' => '{"name":"Storefront Plus","description":"Updated through the API."}',
    ],
    [
        'name' => 'show-application-after-update',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $read,
    ],
    [
        'name' => 'update-application-settings',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $write,
        'body' => '{"is_auto_deploy_enabled":true,"is_git_lfs_enabled":true,"is_gzip_enabled":false,"is_pr_deployments_public_enabled":true,"docker_images_to_keep":5,"stop_grace_period":45,"custom_internal_name":"storefront-internal"}',
    ],
    [
        'name' => 'show-application-after-settings-update',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $read,
    ],
    [
        'name' => 'update-application-unknown-field',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $write,
        'body' => '{"name":"Storefront Plus","unknown_field":"nope"}',
    ],
    [
        'name' => 'update-application-with-fqdn',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $write,
        'body' => '{"fqdn":"https://nope.example.com"}',
    ],
    [
        'name' => 'update-application-with-a-short-name',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $write,
        'body' => '{"name":"ab"}',
    ],
    [
        'name' => 'update-application-with-invalid-ports-exposes',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $write,
        'body' => '{"ports_exposes":"not-a-port"}',
    ],
    [
        'name' => 'update-application-dockerfile-of-a-git-application',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $write,
        'body' => '{"dockerfile":"RlJPTSBuZ2lueDphbHBpbmUK"}',
    ],
    [
        'name' => 'update-application-custom-nginx-configuration-not-base64',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $write,
        'body' => '{"custom_nginx_configuration":"not base64"}',
    ],
    [
        'name' => 'update-dockerfile-application',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.dockerfile_application}}',
        'headers' => $write,
        'body' => '{"dockerfile":"RlJPTSBhbHBpbmU6My4yMApDTUQgWyJucGdpbngiLCAiLWciLCAiZGFlbW9uIG9mZjsiXQo="}',
    ],
    [
        'name' => 'show-dockerfile-application-after-update',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.dockerfile_application}}',
        'headers' => $read,
    ],
    [
        'name' => 'update-application-with-domains',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.image_application}}',
        'headers' => $write,
        'body' => '{"domains":"https://image-a08.example.com","force_domain_override":true}',
    ],
    [
        'name' => 'show-image-application-after-domains-update',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.image_application}}',
        'headers' => $read,
    ],
    [
        'name' => 'update-application-with-an-invalid-domain',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.image_application}}',
        'headers' => $write,
        'body' => '{"domains":"not a domain"}',
    ],
    [
        'name' => 'update-application-with-a-conflicting-domain',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.image_application}}',
        'headers' => $write,
        'body' => '{"domains":"https://storefront.example.com"}',
    ],
    [
        'name' => 'update-application-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.read}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"name":"Storefront Plus"}',
    ],
    [
        'name' => 'update-application-as-a-member',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.member_write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"description":"Updated by a member."}',
    ],
    [
        'name' => 'update-unknown-application',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/a08-missing',
        'headers' => $write,
        'body' => '{"name":"Storefront Plus"}',
    ],
    [
        'name' => 'update-application-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}',
        'headers' => $other,
        'body' => '{"name":"Storefront Plus"}',
    ],
    [
        'name' => 'create-env',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $write,
        'body' => '{"key":"A08_CREATED","value":"created-value","is_literal":true}',
    ],
    [
        'name' => 'create-env-with-an-existing-key',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $write,
        'body' => '{"key":"A08_EXISTING","value":"another"}',
    ],
    [
        'name' => 'create-env-with-an-invalid-key',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $write,
        'body' => '{"key":"1INVALID","value":"nope"}',
    ],
    [
        'name' => 'create-env-with-an-unknown-field',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $write,
        'body' => '{"key":"A08_UNKNOWN","value":"nope","unknown_field":true}',
    ],
    [
        'name' => 'create-env-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.read}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"key":"A08_READ_ONLY","value":"nope"}',
    ],
    [
        'name' => 'create-env-on-unknown-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/a08-missing/envs',
        'headers' => $write,
        'body' => '{"key":"A08_CREATED","value":"nope"}',
    ],
    [
        'name' => 'list-envs-after-create',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $read,
    ],
    [
        'name' => 'update-env',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $write,
        'body' => '{"key":"A08_EXISTING","value":"second","is_literal":true,"comment":"Updated through the API."}',
    ],
    [
        'name' => 'update-env-unknown-key',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $write,
        'body' => '{"key":"A08_MISSING","value":"nope"}',
    ],
    [
        'name' => 'update-env-with-an-unknown-field',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $write,
        'body' => '{"key":"A08_EXISTING","value":"second","unknown_field":true}',
    ],
    [
        'name' => 'update-env-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.read}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"key":"A08_EXISTING","value":"second"}',
    ],
    [
        'name' => 'bulk-update-envs',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/envs/bulk',
        'headers' => $write,
        'body' => '{"data":[{"key":"A08_EXISTING","value":"third"},{"key":"A08_BULK_NEW","value":"bulk-value","is_multiline":true}]}',
    ],
    [
        'name' => 'bulk-update-envs-without-data',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/envs/bulk',
        'headers' => $write,
        'body' => '{"data":[]}',
    ],
    [
        'name' => 'list-envs-after-bulk-update',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $read,
    ],
    [
        'name' => 'delete-env',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/envs/{{ids.env_existing}}',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-env-unknown',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/envs/a08-env-missing',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-env-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/envs/{{ids.env_preview}}',
        'headers' => $write,
    ],
    [
        'name' => 'list-envs-after-delete',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/envs',
        'headers' => $read,
    ],
    [
        'name' => 'stop-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.image_application}}/stop',
        'query' => 'docker_cleanup=false',
        'headers' => $deploy,
    ],
    [
        'name' => 'stop-unknown-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/a08-missing/stop',
        'headers' => $deploy,
    ],
    [
        'name' => 'stop-application-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.image_application}}/stop',
        'headers' => $write,
    ],
    [
        'name' => 'restart-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.image_application}}/restart',
        'headers' => $deploy,
    ],
    [
        'name' => 'restart-unknown-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/a08-missing/restart',
        'headers' => $deploy,
    ],
    [
        'name' => 'restart-application-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.image_application}}/restart',
        'headers' => $write,
    ],
];
