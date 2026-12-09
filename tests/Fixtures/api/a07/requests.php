<?php

/**
 * Requests of the applications create-and-read area (task A-07).
 *
 * The reads run first, on the seeded rows. The creates run next, and the last
 * read lists the applications again, so the response holds the rows the create
 * endpoints wrote. Order matters: the cases share one database.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = ['Accept' => 'application/json'];

$write = $json + [
    'Authorization' => 'Bearer {{tokens.write}}',
    'Content-Type' => 'application/json',
];

$read = $json + ['Authorization' => 'Bearer {{tokens.read}}'];

return [
    [
        'name' => 'list-applications',
        'method' => 'GET',
        'path' => '/api/v1/applications',
        'headers' => $read,
    ],
    [
        'name' => 'list-applications-by-tag',
        'method' => 'GET',
        'path' => '/api/v1/applications',
        'query' => 'tag=featured',
        'headers' => $read,
    ],
    [
        'name' => 'show-application',
        'method' => 'GET',
        'path' => '/api/v1/applications/a07-app',
        'headers' => $read,
    ],
    [
        'name' => 'show-application-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/applications/a07-other-app',
        'headers' => $read,
    ],
    [
        'name' => 'show-unknown-application',
        'method' => 'GET',
        'path' => '/api/v1/applications/a07-missing',
        'headers' => $read,
    ],
    [
        'name' => 'list-without-token',
        'method' => 'GET',
        'path' => '/api/v1/applications',
        'headers' => $json,
    ],
    [
        'name' => 'list-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/applications',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'create-public-application-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/applications/public',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.read}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server"}',
    ],
    [
        'name' => 'create-empty-json',
        'method' => 'POST',
        'path' => '/api/v1/applications/public',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'create-without-json-content-type',
        'method' => 'POST',
        'path' => '/api/v1/applications/public',
        'headers' => $json + [
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'text/plain',
        ],
        'body' => '{"project_uuid":"a07-project"}',
    ],
    [
        'name' => 'create-public-application-unknown-field',
        'method' => 'POST',
        'path' => '/api/v1/applications/public',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","git_repository":"https://gitlab.com/coolify/demo","git_branch":"main","build_pack":"railpack","ports_exposes":"3000","fqdn":"https://nope.example.com"}',
    ],
    [
        'name' => 'create-public-application-project-not-found',
        'method' => 'POST',
        'path' => '/api/v1/applications/public',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-missing-project","environment_name":"production","server_uuid":"a07-server","git_repository":"https://gitlab.com/coolify/demo","git_branch":"main","build_pack":"railpack","ports_exposes":"3000"}',
    ],
    [
        'name' => 'create-public-application-missing-git-repository',
        'method' => 'POST',
        'path' => '/api/v1/applications/public',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","git_branch":"main","build_pack":"railpack","ports_exposes":"3000"}',
    ],
    [
        'name' => 'create-public-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/public',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","git_repository":"https://gitlab.com/coolify/demo","git_branch":"main","build_pack":"railpack","ports_exposes":"3000","name":"Public Demo","description":"Created through the API.","autogenerate_domain":false,"is_container_label_readonly_enabled":false}',
    ],
    [
        'name' => 'create-dockerimage-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/dockerimage',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_uuid":"a07-environment","server_uuid":"a07-server","docker_registry_image_name":"ghcr.io/example/demo","docker_registry_image_tag":"v1.2.3","ports_exposes":"8080","name":"Docker Image Demo","autogenerate_domain":false,"is_container_label_readonly_enabled":false}',
    ],
    [
        'name' => 'create-dockerfile-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/dockerfile',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","dockerfile":"RlJPTSBuZ2lueDphbHBpbmUK","name":"Dockerfile Demo","autogenerate_domain":false,"is_container_label_readonly_enabled":false}',
    ],
    [
        'name' => 'create-private-deploy-key-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/private-deploy-key',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","git_repository":"git@gitlab.com:coolify/private-demo.git","git_branch":"main","build_pack":"railpack","ports_exposes":"3000","private_key_uuid":"a07-private-key","name":"Deploy Key Demo","autogenerate_domain":false,"is_container_label_readonly_enabled":false}',
    ],
    [
        'name' => 'create-private-deploy-key-with-https-credentials',
        'method' => 'POST',
        'path' => '/api/v1/applications/private-deploy-key',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","git_repository":"https://gitlab.com/coolify/private-demo","git_branch":"main","build_pack":"railpack","ports_exposes":"3000","private_key_uuid":"a07-private-key","git_https_username":"someone","git_https_password":"a-secret"}',
    ],
    [
        'name' => 'create-private-deploy-key-unknown-key',
        'method' => 'POST',
        'path' => '/api/v1/applications/private-deploy-key',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","git_repository":"git@gitlab.com:coolify/private-demo.git","git_branch":"main","build_pack":"railpack","ports_exposes":"3000","private_key_uuid":"a07-missing-key"}',
    ],
    [
        'name' => 'create-private-github-app-not-found',
        'method' => 'POST',
        'path' => '/api/v1/applications/private-github-app',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","git_repository":"coolify/private-demo","git_branch":"main","build_pack":"railpack","ports_exposes":"3000","github_app_uuid":"a07-missing-app"}',
    ],
    [
        'name' => 'create-private-gitea-app-not-found',
        'method' => 'POST',
        'path' => '/api/v1/applications/private-gitea-app',
        'headers' => $write,
        'body' => '{"project_uuid":"a07-project","environment_name":"production","server_uuid":"a07-server","git_repository":"coolify/private-demo","git_branch":"main","build_pack":"railpack","ports_exposes":"3000","gitea_app_uuid":"a07-missing-app"}',
    ],
    [
        'name' => 'list-applications-after-creates',
        'method' => 'GET',
        'path' => '/api/v1/applications',
        'headers' => $read,
    ],
];
