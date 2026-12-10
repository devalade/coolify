<?php

/**
 * Requests of the deployments and application previews area (task A-09).
 *
 * The reads run first, then the cancellation of a queued deployment, then the
 * preview reads and writes, and the deploy requests last. A deploy request
 * dispatches a deployment job that the PHP listener runs on the sync queue; the
 * placeholder server fails it at once, so a read after a deploy would see a
 * failed deployment that the Go stack does not run yet. The order keeps every
 * read on the rows the cases control.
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
$deploy = $json + [
    'Authorization' => 'Bearer {{tokens.deploy}}',
    'Content-Type' => 'application/json',
];
$deployWrite = $json + [
    'Authorization' => 'Bearer {{tokens.deploy_write}}',
    'Content-Type' => 'application/json',
];
$sensitive = $json + ['Authorization' => 'Bearer {{tokens.sensitive}}'];
$otherDeploy = $json + [
    'Authorization' => 'Bearer {{tokens.other_deploy}}',
    'Content-Type' => 'application/json',
];

return [
    // Deployments: list, show, and the deployments of one application.
    [
        'name' => 'list-deployments',
        'method' => 'GET',
        'path' => '/api/v1/deployments',
        'headers' => $read,
    ],
    [
        'name' => 'list-deployments-without-token',
        'method' => 'GET',
        'path' => '/api/v1/deployments',
        'headers' => $json,
    ],
    [
        'name' => 'list-deployments-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/deployments',
        'headers' => $deploy,
    ],
    [
        'name' => 'show-deployment',
        'method' => 'GET',
        'path' => '/api/v1/deployments/{{ids.deployment}}',
        'headers' => $read,
    ],
    [
        'name' => 'show-finished-deployment',
        'method' => 'GET',
        'path' => '/api/v1/deployments/{{ids.deployment_finished}}',
        'headers' => $read,
    ],
    [
        'name' => 'show-finished-deployment-with-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/deployments/{{ids.deployment_finished}}',
        'headers' => $sensitive,
    ],
    [
        'name' => 'show-unknown-deployment',
        'method' => 'GET',
        'path' => '/api/v1/deployments/a09-missing-deployment',
        'headers' => $read,
    ],
    [
        'name' => 'show-deployment-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/deployments/{{ids.deployment_other}}',
        'headers' => $read,
    ],
    [
        'name' => 'show-deployment-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/deployments/{{ids.deployment}}',
        'headers' => $deploy,
    ],
    [
        'name' => 'list-application-deployments',
        'method' => 'GET',
        'path' => '/api/v1/deployments/applications/{{ids.application}}',
        'headers' => $read,
    ],
    [
        'name' => 'list-application-deployments-page',
        'method' => 'GET',
        'path' => '/api/v1/deployments/applications/{{ids.application}}',
        'query' => 'skip=1&take=1',
        'headers' => $read,
    ],
    [
        'name' => 'list-application-deployments-with-an-invalid-skip',
        'method' => 'GET',
        'path' => '/api/v1/deployments/applications/{{ids.application}}',
        'query' => 'skip=-1&take=0',
        'headers' => $read,
    ],
    [
        'name' => 'list-application-deployments-of-an-unknown-application',
        'method' => 'GET',
        'path' => '/api/v1/deployments/applications/{{ids.missing_application}}',
        'headers' => $read,
    ],
    [
        'name' => 'list-application-deployments-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/deployments/applications/{{ids.other_application}}',
        'headers' => $read,
    ],
    [
        'name' => 'list-application-deployments-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/deployments/applications/{{ids.application}}',
        'headers' => $deploy,
    ],

    // Cancellation.
    [
        'name' => 'cancel-deployment',
        'method' => 'POST',
        'path' => '/api/v1/deployments/{{ids.deployment}}/cancel',
        'headers' => $deploy,
    ],
    [
        'name' => 'cancel-deployment-again',
        'method' => 'POST',
        'path' => '/api/v1/deployments/{{ids.deployment}}/cancel',
        'headers' => $deploy,
    ],
    [
        'name' => 'cancel-finished-deployment',
        'method' => 'POST',
        'path' => '/api/v1/deployments/{{ids.deployment_finished}}/cancel',
        'headers' => $deploy,
    ],
    [
        'name' => 'cancel-unknown-deployment',
        'method' => 'POST',
        'path' => '/api/v1/deployments/a09-missing-deployment/cancel',
        'headers' => $deploy,
    ],
    [
        'name' => 'cancel-deployment-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/deployments/{{ids.deployment_other}}/cancel',
        'headers' => $deploy,
    ],
    [
        'name' => 'cancel-deployment-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/deployments/{{ids.deployment}}/cancel',
        'headers' => $write,
    ],

    // Preview deployments: list, show, then create.
    [
        'name' => 'list-previews',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $read,
    ],
    [
        'name' => 'list-previews-of-an-unknown-application',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.missing_application}}/previews',
        'headers' => $read,
    ],
    [
        'name' => 'list-previews-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.other_application}}/previews',
        'headers' => $read,
    ],
    [
        'name' => 'list-previews-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $deploy,
    ],
    [
        'name' => 'show-preview',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/previews/{{ids.preview}}',
        'headers' => $read,
    ],
    [
        'name' => 'show-preview-with-an-invalid-pull-request-id',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/previews/not-a-number',
        'headers' => $read,
    ],
    [
        'name' => 'show-unknown-preview',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/previews/{{ids.missing_preview}}',
        'headers' => $read,
    ],
    [
        'name' => 'show-preview-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/previews/{{ids.preview}}',
        'headers' => $deploy,
    ],
    [
        'name' => 'create-preview-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $deploy,
        'body' => '{"pull_request_id":8,"pull_request_html_url":"https://gitlab.com/coolify/demo/-/merge_requests/8","git_type":"gitlab"}',
    ],
    [
        'name' => 'create-preview',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $deployWrite,
        'body' => '{"pull_request_id":8,"pull_request_html_url":"https://gitlab.com/coolify/demo/-/merge_requests/8","git_type":"gitlab","instant_deploy":false}',
    ],
    [
        'name' => 'show-created-preview',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/previews/8',
        'headers' => $read,
    ],
    [
        'name' => 'create-preview-again-without-changes',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $deploy,
        'body' => '{"pull_request_id":8,"git_type":"gitlab"}',
    ],
    [
        'name' => 'create-preview-without-write-ability-when-it-changes',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $deploy,
        'body' => '{"pull_request_id":8,"pull_request_html_url":"https://gitlab.com/coolify/demo/-/merge_requests/8/changed","git_type":"gitlab"}',
    ],
    [
        'name' => 'create-preview-with-a-missing-pull-request-id',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $deploy,
        'body' => '{}',
    ],
    [
        'name' => 'create-preview-with-an-invalid-pull-request-id',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $deploy,
        'body' => '{"pull_request_id":0}',
    ],
    [
        'name' => 'create-preview-with-an-invalid-git-type',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $deploy,
        'body' => '{"pull_request_id":12,"git_type":"svn"}',
    ],
    [
        'name' => 'create-preview-of-an-unknown-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.missing_application}}/previews',
        'headers' => $deploy,
        'body' => '{"pull_request_id":8}',
    ],
    [
        'name' => 'create-preview-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/previews',
        'headers' => $write,
        'body' => '{"pull_request_id":8}',
    ],
    [
        'name' => 'create-docker-image-preview',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.image_application}}/previews',
        'headers' => $deployWrite,
        'body' => '{"pull_request_id":9,"docker_tag":"v1.2.3"}',
    ],
    [
        'name' => 'show-created-docker-image-preview',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.image_application}}/previews/9',
        'headers' => $read,
    ],
    [
        'name' => 'create-docker-image-preview-without-a-tag',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.image_application}}/previews',
        'headers' => $deploy,
        'body' => '{"pull_request_id":10}',
    ],
    [
        'name' => 'create-preview-of-a-dockerfile-application',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.dockerfile_application}}/previews',
        'headers' => $deploy,
        'body' => '{"pull_request_id":1}',
    ],
    [
        'name' => 'create-compose-preview',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.compose_application}}/previews',
        'headers' => $deployWrite,
        'body' => '{"pull_request_id":5,"git_type":"gitlab","instant_deploy":false}',
    ],
    [
        'name' => 'show-created-compose-preview',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.compose_application}}/previews/5',
        'headers' => $read,
    ],

    // Deploy requests.
    [
        'name' => 'deploy-without-token',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $json,
        'body' => '{"uuid":"{{ids.application}}"}',
    ],
    [
        'name' => 'deploy-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $write,
        'body' => '{"uuid":"{{ids.application}}"}',
    ],
    [
        'name' => 'deploy-without-a-resource',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{}',
    ],
    [
        'name' => 'deploy-with-a-uuid-and-a-tag',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.application}}","tag":"featured"}',
    ],
    [
        'name' => 'deploy-with-a-tag-and-a-pull-request',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"tag":"featured","pull_request_id":5}',
    ],
    [
        'name' => 'deploy-with-an-invalid-cancel-previous',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.application}}","cancel_previous":"always"}',
    ],
    [
        'name' => 'deploy-with-an-invalid-pull-request',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.application}}","pull_request_id":2147483648}',
    ],
    [
        'name' => 'deploy-with-a-docker-tag-without-a-pull-request',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.image_application}}","docker_tag":"v1"}',
    ],
    [
        'name' => 'deploy-with-an-invalid-docker-tag',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.image_application}}","pull_request_id":9,"docker_tag":"-nope"}',
    ],
    [
        'name' => 'deploy-an-unknown-resource',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.missing_application}}"}',
    ],
    [
        'name' => 'deploy-a-resource-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $otherDeploy,
        'body' => '{"uuid":"{{ids.application}}"}',
    ],
    [
        'name' => 'deploy-a-pull-request-that-does-not-exist',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.application}}","pull_request_id":404}',
    ],
    [
        'name' => 'deploy-a-skipped-deployment',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.skip_application}}"}',
    ],
    [
        'name' => 'deploy-a-tag',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"tag":"{{ids.tag_batch}}"}',
    ],
    [
        'name' => 'deploy-an-application-through-a-query-string',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'query' => 'uuid={{ids.batch_application}}&force=true',
        'headers' => $deploy,
    ],
    [
        'name' => 'deploy-an-application',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.application}}"}',
    ],
    [
        'name' => 'deploy-an-unknown-tag',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"tag":"missing"}',
    ],
    [
        'name' => 'deploy-when-the-queue-is-full',
        'method' => 'POST',
        'path' => '/api/v1/deploy',
        'headers' => $deploy,
        'body' => '{"uuid":"{{ids.full_application}}"}',
    ],
];
