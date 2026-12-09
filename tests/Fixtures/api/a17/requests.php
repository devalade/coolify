<?php

/**
 * Requests of the git sources area (task A-17).
 *
 * Every case runs in order against one seeded database, so a create or a
 * delete changes what the cases after it see.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = static fn (string $body): array => [
    'Accept' => 'application/json',
    'Content-Type' => 'application/json',
    'Authorization' => 'Bearer {{tokens.write}}',
];

$deleteHeaders = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.delete}}',
];

return [
    // GitHub apps.
    [
        'name' => 'github-list-root-token',
        'method' => 'GET',
        'path' => '/api/v1/github-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.root}}',
        ],
    ],
    [
        'name' => 'github-list-read-token',
        'method' => 'GET',
        'path' => '/api/v1/github-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'github-list-member-token',
        'method' => 'GET',
        'path' => '/api/v1/github-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.member_read}}',
        ],
    ],
    [
        'name' => 'github-list-other-team-token',
        'method' => 'GET',
        'path' => '/api/v1/github-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.other_team}}',
        ],
    ],
    [
        'name' => 'github-list-no-token',
        'method' => 'GET',
        'path' => '/api/v1/github-apps',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'github-list-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/github-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.deploy}}',
        ],
    ],
    [
        'name' => 'github-create-invalid-fields',
        'method' => 'POST',
        'path' => '/api/v1/github-apps',
        'headers' => $json(''),
        'body' => '{"name":"Bad App","html_url":"not-a-url","app_id":"not-an-integer","custom_port":70000}',
    ],
    [
        'name' => 'github-create-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/github-apps',
        'headers' => $json(''),
        'body' => '{"name":"Extra Field App","html_url":"{{ids.provider_url}}","app_id":3000,"installation_id":4000,"client_id":"Iv1.extra","client_secret":"extra-secret","webhook_secret":"extra-webhook","private_key_uuid":"{{ids.private_key}}","unexpected":"value"}',
    ],
    [
        'name' => 'github-create-member-forbidden',
        'method' => 'POST',
        'path' => '/api/v1/github-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Content-Type' => 'application/json',
            'Authorization' => 'Bearer {{tokens.member}}',
        ],
        'body' => '{"name":"Member App","html_url":"{{ids.provider_url}}","app_id":3000,"installation_id":4000,"client_id":"Iv1.member","client_secret":"member-secret","webhook_secret":"member-webhook","private_key_uuid":"{{ids.private_key}}"}',
    ],
    [
        'name' => 'github-create-system-wide-forbidden',
        'method' => 'POST',
        'path' => '/api/v1/github-apps',
        'headers' => $json(''),
        'body' => '{"name":"System Wide App","html_url":"{{ids.provider_url}}","app_id":3000,"installation_id":4000,"client_id":"Iv1.system","client_secret":"system-secret","webhook_secret":"system-webhook","private_key_uuid":"{{ids.private_key}}","is_system_wide":true}',
    ],
    [
        'name' => 'github-create-unknown-private-key',
        'method' => 'POST',
        'path' => '/api/v1/github-apps',
        'headers' => $json(''),
        'body' => '{"name":"Unknown Key App","html_url":"{{ids.provider_url}}","app_id":3000,"installation_id":4000,"client_id":"Iv1.unknown","client_secret":"unknown-secret","webhook_secret":"unknown-webhook","private_key_uuid":"a17-missing-key"}',
    ],
    [
        'name' => 'github-create-valid',
        'method' => 'POST',
        'path' => '/api/v1/github-apps',
        'headers' => $json(''),
        'body' => '{"name":"Created GitHub App","organization":"JaneOrg","html_url":"{{ids.provider_url}}","app_id":3001,"installation_id":4001,"client_id":"Iv1.created","client_secret":"created-client-secret","webhook_secret":"created-webhook-secret","private_key_uuid":"{{ids.private_key_second}}"}',
    ],
    [
        'name' => 'github-update-valid',
        'method' => 'PATCH',
        'path' => '/api/v1/github-apps/{{ids.github_app}}',
        'headers' => $json(''),
        'body' => '{"name":"Renamed GitHub App","custom_port":2222}',
    ],
    [
        'name' => 'github-update-normalizes-organization',
        'method' => 'PATCH',
        'path' => '/api/v1/github-apps/{{ids.github_app}}',
        'headers' => $json(''),
        'body' => '{"organization":"/JaneOrg/"}',
    ],
    [
        'name' => 'github-update-secrets',
        'method' => 'PATCH',
        'path' => '/api/v1/github-apps/{{ids.github_app}}',
        'headers' => $json(''),
        'body' => '{"client_secret":"a17-rotated-client-secret","webhook_secret":"a17-rotated-webhook-secret"}',
    ],
    [
        'name' => 'github-update-invalid-port',
        'method' => 'PATCH',
        'path' => '/api/v1/github-apps/{{ids.github_app}}',
        'headers' => $json(''),
        'body' => '{"custom_port":70000}',
    ],
    [
        'name' => 'github-update-other-team',
        'method' => 'PATCH',
        'path' => '/api/v1/github-apps/{{ids.github_app_other_team}}',
        'headers' => $json(''),
        'body' => '{"name":"Stolen"}',
    ],
    [
        'name' => 'github-delete-other-team',
        'method' => 'DELETE',
        'path' => '/api/v1/github-apps/{{ids.github_app_other_team}}',
        'headers' => $deleteHeaders,
    ],
    [
        'name' => 'github-delete-in-use',
        'method' => 'DELETE',
        'path' => '/api/v1/github-apps/{{ids.github_app}}',
        'headers' => $deleteHeaders,
    ],
    [
        'name' => 'github-delete-valid',
        'method' => 'DELETE',
        'path' => '/api/v1/github-apps/{{ids.github_app_free}}',
        'headers' => $deleteHeaders,
    ],
    [
        'name' => 'github-list-after-update',
        'method' => 'GET',
        'path' => '/api/v1/github-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.root}}',
        ],
    ],
    [
        'name' => 'github-repositories',
        'method' => 'GET',
        'path' => '/api/v1/github-apps/{{ids.github_app}}/repositories',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'github-repositories-other-team',
        'method' => 'GET',
        'path' => '/api/v1/github-apps/{{ids.github_app_other_team}}/repositories',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'github-branches',
        'method' => 'GET',
        'path' => '/api/v1/github-apps/{{ids.github_app}}/repositories/Jane/alpha/branches',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'github-branches-provider-error',
        'method' => 'GET',
        'path' => '/api/v1/github-apps/{{ids.github_app}}/repositories/Jane/missing/branches',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'github-branches-invalid-owner',
        'method' => 'GET',
        'path' => '/api/v1/github-apps/{{ids.github_app}}/repositories/Jane%20Doe/alpha/branches',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],

    // GitLab apps.
    [
        'name' => 'gitlab-list-root-token',
        'method' => 'GET',
        'path' => '/api/v1/gitlab-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.root}}',
        ],
    ],
    [
        'name' => 'gitlab-list-read-token',
        'method' => 'GET',
        'path' => '/api/v1/gitlab-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'gitlab-list-other-team-token',
        'method' => 'GET',
        'path' => '/api/v1/gitlab-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.other_team}}',
        ],
    ],
    [
        'name' => 'gitlab-list-no-token',
        'method' => 'GET',
        'path' => '/api/v1/gitlab-apps',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'gitlab-list-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/gitlab-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.deploy}}',
        ],
    ],
    [
        'name' => 'gitlab-create-invalid-fields',
        'method' => 'POST',
        'path' => '/api/v1/gitlab-apps',
        'headers' => $json(''),
        'body' => '{"custom_port":"not-an-integer"}',
    ],
    [
        'name' => 'gitlab-create-member-forbidden',
        'method' => 'POST',
        'path' => '/api/v1/gitlab-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Content-Type' => 'application/json',
            'Authorization' => 'Bearer {{tokens.member}}',
        ],
        'body' => '{"name":"Member GitLab App","html_url":"{{ids.provider_url}}"}',
    ],
    [
        'name' => 'gitlab-create-valid',
        'method' => 'POST',
        'path' => '/api/v1/gitlab-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Content-Type' => 'application/json',
            'Authorization' => 'Bearer {{tokens.root}}',
        ],
        'body' => '{"name":"Created GitLab App","html_url":"{{ids.provider_url}}/","group_name":"JaneGroup","client_id":"a17-created-client","client_secret":"a17-created-client-secret","webhook_token":"a17-created-webhook-token"}',
    ],
    [
        'name' => 'gitlab-update-valid',
        'method' => 'PATCH',
        'path' => '/api/v1/gitlab-apps/{{ids.gitlab_app}}',
        'headers' => [
            'Accept' => 'application/json',
            'Content-Type' => 'application/json',
            'Authorization' => 'Bearer {{tokens.root}}',
        ],
        'body' => '{"name":"Renamed GitLab App","group_name":"JaneGroup","custom_port":2222}',
    ],
    [
        'name' => 'gitlab-update-secrets',
        'method' => 'PATCH',
        'path' => '/api/v1/gitlab-apps/{{ids.gitlab_app}}',
        'headers' => [
            'Accept' => 'application/json',
            'Content-Type' => 'application/json',
            'Authorization' => 'Bearer {{tokens.root}}',
        ],
        'body' => '{"client_secret":"a17-rotated-gitlab-client-secret","webhook_token":"a17-rotated-webhook-token"}',
    ],
    [
        'name' => 'gitlab-update-invalid-port',
        'method' => 'PATCH',
        'path' => '/api/v1/gitlab-apps/{{ids.gitlab_app}}',
        'headers' => $json(''),
        'body' => '{"custom_port":70000}',
    ],
    [
        'name' => 'gitlab-update-other-team',
        'method' => 'PATCH',
        'path' => '/api/v1/gitlab-apps/{{ids.gitlab_app_other_team}}',
        'headers' => $json(''),
        'body' => '{"name":"Stolen"}',
    ],
    [
        'name' => 'gitlab-list-after-update',
        'method' => 'GET',
        'path' => '/api/v1/gitlab-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.root}}',
        ],
    ],
    [
        'name' => 'gitlab-delete-other-team',
        'method' => 'DELETE',
        'path' => '/api/v1/gitlab-apps/{{ids.gitlab_app_other_team}}',
        'headers' => $deleteHeaders,
    ],
    [
        'name' => 'gitlab-delete-in-use',
        'method' => 'DELETE',
        'path' => '/api/v1/gitlab-apps/{{ids.gitlab_app}}',
        'headers' => $deleteHeaders,
    ],
    [
        'name' => 'gitlab-delete-valid',
        'method' => 'DELETE',
        'path' => '/api/v1/gitlab-apps/{{ids.gitlab_app_free}}',
        'headers' => $deleteHeaders,
    ],

    // Gitea apps.
    [
        'name' => 'gitea-list-root-token',
        'method' => 'GET',
        'path' => '/api/v1/gitea-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.root}}',
        ],
    ],
    [
        'name' => 'gitea-list-read-token',
        'method' => 'GET',
        'path' => '/api/v1/gitea-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'gitea-list-other-team-token',
        'method' => 'GET',
        'path' => '/api/v1/gitea-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.other_team}}',
        ],
    ],
    [
        'name' => 'gitea-list-no-token',
        'method' => 'GET',
        'path' => '/api/v1/gitea-apps',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'gitea-list-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/gitea-apps',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.deploy}}',
        ],
    ],
];
