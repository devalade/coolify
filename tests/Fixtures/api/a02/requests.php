<?php

/**
 * Requests of the projects area (task A-02).
 *
 * The cases follow the endpoints of ProjectController in the order the
 * controller runs its checks: the success, the 401 of a request without a
 * token, the 403 of a token without the ability, the 404 of another team's
 * project, and the 422, 400, and 409 bodies. Create and delete cases run in an
 * order that keeps the seeded rows usable: the environment the create case
 * makes is the one the delete case removes, and the project the update case
 * renames is not the one the list case reads first.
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

$deploy = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.deploy}}',
];

$anonymous = [
    'Accept' => 'application/json',
];

return [
    [
        'name' => 'list-projects',
        'method' => 'GET',
        'path' => '/api/v1/projects',
        'headers' => $read,
    ],
    [
        'name' => 'list-projects-no-token',
        'method' => 'GET',
        'path' => '/api/v1/projects',
        'headers' => $anonymous,
    ],
    [
        'name' => 'list-projects-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/projects',
        'headers' => $deploy,
    ],
    [
        'name' => 'get-project',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}',
        'headers' => $read,
    ],
    [
        'name' => 'get-project-without-description',
        'method' => 'GET',
        'path' => '/api/v1/projects/a02-project-beta',
        'headers' => $read,
    ],
    [
        'name' => 'get-project-not-found',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.unknown}}',
        'headers' => $read,
    ],
    [
        'name' => 'get-project-other-team',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.other_project}}',
        'headers' => $read,
    ],
    [
        'name' => 'get-project-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}',
        'headers' => $deploy,
    ],
    [
        'name' => 'get-project-no-token',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}',
        'headers' => $anonymous,
    ],
    [
        'name' => 'get-environments',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => $read,
    ],
    [
        'name' => 'get-environments-not-found',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.unknown}}/environments',
        'headers' => $read,
    ],
    [
        'name' => 'get-environments-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => $deploy,
    ],
    [
        'name' => 'environment-details',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/{{ids.environment}}',
        'headers' => $read,
    ],
    [
        'name' => 'environment-details-by-uuid',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/{{ids.staging}}',
        'headers' => $read,
    ],
    [
        'name' => 'environment-details-not-found',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/a02-unknown-environment',
        'headers' => $read,
    ],
    [
        'name' => 'environment-details-project-not-found',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.unknown}}/production',
        'headers' => $read,
    ],
    [
        'name' => 'environment-details-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/projects/{{ids.project}}/production',
        'headers' => $deploy,
    ],
    [
        'name' => 'create-environment',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => $write,
        'body' => '{"name":"Preview"}',
    ],
    [
        'name' => 'create-environment-duplicate-name',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => $write,
        'body' => '{"name":"preview"}',
    ],
    [
        'name' => 'create-environment-validation',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => $write,
        'body' => '{"name":"ab"}',
    ],
    [
        'name' => 'create-environment-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => $write,
        'body' => '{"name":"Preview Two","unexpected":"value"}',
    ],
    [
        'name' => 'create-environment-empty-body',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => $write,
        'body' => '',
    ],
    [
        'name' => 'create-environment-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => $read + ['Content-Type' => 'application/json'],
        'body' => '{"name":"Preview Three"}',
    ],
    [
        'name' => 'create-environment-no-token',
        'method' => 'POST',
        'path' => '/api/v1/projects/{{ids.project}}/environments',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{"name":"Preview Three"}',
    ],
    [
        'name' => 'update-environment',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.project}}/environments/{{ids.staging}}',
        'headers' => $write,
        'body' => '{"description":"QA environment"}',
    ],
    [
        'name' => 'update-environment-not-found',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.project}}/environments/a02-unknown-environment',
        'headers' => $write,
        'body' => '{"name":"QA Two"}',
    ],
    [
        'name' => 'update-environment-validation',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.project}}/environments/staging',
        'headers' => $write,
        'body' => '{"name":"bad<script>"}',
    ],
    [
        'name' => 'update-environment-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.project}}/environments/staging',
        'headers' => $read + ['Content-Type' => 'application/json'],
        'body' => '{"name":"QA Three"}',
    ],
    [
        'name' => 'delete-environment',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.project}}/environments/preview',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-environment-not-found',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.project}}/environments/preview',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-environment-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.project}}/environments/staging',
        'headers' => $write,
    ],
    [
        'name' => 'create-project',
        'method' => 'POST',
        'path' => '/api/v1/projects',
        'headers' => $write,
        'body' => '{"name":"New Project","description":"Created by the API."}',
    ],
    [
        'name' => 'create-project-validation',
        'method' => 'POST',
        'path' => '/api/v1/projects',
        'headers' => $write,
        'body' => '{"name":"ab"}',
    ],
    [
        'name' => 'create-project-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/projects',
        'headers' => $write,
        'body' => '{"name":"Valid Project","team_id":999}',
    ],
    [
        'name' => 'create-project-empty-body',
        'method' => 'POST',
        'path' => '/api/v1/projects',
        'headers' => $write,
        'body' => '',
    ],
    [
        'name' => 'create-project-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/projects',
        'headers' => $read + ['Content-Type' => 'application/json'],
        'body' => '{"name":"Denied Project"}',
    ],
    [
        'name' => 'create-project-no-token',
        'method' => 'POST',
        'path' => '/api/v1/projects',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{"name":"Denied Project"}',
    ],
    [
        'name' => 'update-project',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.update_project}}',
        'headers' => $write,
        'body' => '{"name":"Renamed Project"}',
    ],
    [
        'name' => 'update-project-not-found',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.unknown}}',
        'headers' => $write,
        'body' => '{"name":"Renamed Project"}',
    ],
    [
        'name' => 'update-project-validation',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.update_project}}',
        'headers' => $write,
        'body' => '{"description":"bad^description"}',
    ],
    [
        'name' => 'update-project-empty-json',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.update_project}}',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'update-project-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/projects/{{ids.update_project}}',
        'headers' => $read + ['Content-Type' => 'application/json'],
        'body' => '{"name":"Denied Project"}',
    ],
    [
        'name' => 'delete-project',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.empty_project}}',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-project-not-found',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.empty_project}}',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-project-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.update_project}}',
        'headers' => $write,
    ],
    [
        'name' => 'delete-project-no-token',
        'method' => 'DELETE',
        'path' => '/api/v1/projects/{{ids.update_project}}',
        'headers' => $anonymous,
    ],
    [
        'name' => 'list-projects-after-changes',
        'method' => 'GET',
        'path' => '/api/v1/projects',
        'headers' => $read,
    ],
];
