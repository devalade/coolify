<?php

/**
 * Requests of task A-21b: the routes that the Go port added after the OpenAPI
 * route parity check (A-21) found them missing.
 *
 * Only the answers that need no server are recorded: the refusals of the token
 * and the policies, the 404s, the validation messages, a swarm manager (PHP
 * lists no containers for it), and a server that is not reachable. The
 * success answers need a running container or a queued job and are covered by
 * go/tests/api/a21b_test.go.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = ['Accept' => 'application/json'];
$bearer = static fn (string $token): array => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.'.$token.'}}'];

$cases = [];
$add = static function (string $name, string $method, string $path, ?array $headers = null, ?string $body = null, ?string $query = null) use (&$cases, $json): void {
    $case = ['name' => $name, 'method' => $method, 'path' => $path, 'headers' => $headers ?? $json];
    if ($query !== null) {
        $case['query'] = $query;
    }
    if ($body !== null) {
        $case['body'] = $body;
        $case['headers']['Content-Type'] = 'application/json';
    }
    $cases[] = $case;
};

// Application logs.
$logs = '/api/v1/applications/{{ids.application_uuid}}/logs';
$add('application-logs-without-token', 'GET', $logs);
$add('application-logs-with-read-ability', 'GET', $logs, $bearer('read'));
$add('application-logs-unknown-application', 'GET', '/api/v1/applications/a21b-missing/logs', $bearer('read_sensitive'));
$add('application-logs-of-another-team', 'GET', '/api/v1/applications/{{ids.other_application}}/logs', $bearer('read_sensitive'));
$add('application-logs-on-a-swarm-manager', 'GET', '/api/v1/applications/{{ids.swarm_application}}/logs', $bearer('read_sensitive'));

// Application start.
$start = '/api/v1/applications/{{ids.application_uuid}}/start';
$add('application-start-without-token', 'POST', $start);
$add('application-start-without-deploy-ability', 'POST', $start, $bearer('read'));
$add('application-start-unknown-application', 'POST', '/api/v1/applications/a21b-missing/start', $bearer('deploy'));
$add('application-start-of-another-team', 'POST', '/api/v1/applications/{{ids.other_application}}/start', $bearer('deploy'));

// Application and service migrate: a production instance answers 404 once the
// resource is found, so the validation of the body is out of reach. That 404
// carries a debug trace here, so go/tests/api/a21b_test.go checks it instead.
$migrate = '/api/v1/applications/{{ids.application_uuid}}/migrate';
$add('application-migrate-without-token', 'POST', $migrate);
$add('application-migrate-without-write-ability', 'POST', $migrate, $bearer('read'));
$add('application-migrate-unknown-application', 'POST', '/api/v1/applications/a21b-missing/migrate', $bearer('write'));
$add('application-migrate-of-another-team', 'POST', '/api/v1/applications/{{ids.other_application}}/migrate', $bearer('write'));

$migrate = '/api/v1/services/{{ids.service}}/migrate';
$add('service-migrate-without-token', 'POST', $migrate);
$add('service-migrate-without-write-ability', 'POST', $migrate, $bearer('read'));
$add('service-migrate-unknown-service', 'POST', '/api/v1/services/a21b-missing/migrate', $bearer('write'));
$add('service-migrate-of-another-team', 'POST', '/api/v1/services/{{ids.other_service}}/migrate', $bearer('write'));

// Service logs.
$logs = '/api/v1/services/{{ids.service}}/logs';
$add('service-logs-without-token', 'GET', $logs, null, null, 'sub_service_name=web');
$add('service-logs-with-read-ability', 'GET', $logs, $bearer('read'), null, 'sub_service_name=web');
$add('service-logs-without-sub-service-name', 'GET', $logs, $bearer('read_sensitive'));
$add('service-logs-unknown-service', 'GET', '/api/v1/services/a21b-missing/logs', $bearer('read_sensitive'), null, 'sub_service_name=web');
$add('service-logs-of-another-team', 'GET', '/api/v1/services/{{ids.other_service}}/logs', $bearer('read_sensitive'), null, 'sub_service_name=app');

// Service application logs (GET and POST).
$logs = '/api/v1/services/{{ids.service}}/applications/{{ids.application}}/logs';
foreach (['GET', 'POST'] as $method) {
    $lower = strtolower($method);
    $add("service-application-logs-{$lower}-without-token", $method, $logs);
    $add("service-application-logs-{$lower}-with-read-ability", $method, $logs, $bearer('read'));
}
$add('service-application-logs-unknown-service', 'GET', '/api/v1/services/a21b-missing/applications/{{ids.application}}/logs', $bearer('read_sensitive'));
$add('service-application-logs-unknown-application', 'GET', '/api/v1/services/{{ids.service}}/applications/a21b-missing/logs', $bearer('read_sensitive'));
$add('service-application-logs-of-another-team', 'GET', '/api/v1/services/a21b-other-service/applications/a21b-other-app/logs', $bearer('read_sensitive'));
$add('service-application-logs-on-an-unreachable-server', 'GET', $logs, $bearer('read_sensitive'));
$add('service-application-logs-post-on-an-unreachable-server', 'POST', $logs, $bearer('read_sensitive'));
$add('service-application-logs-on-a-swarm-manager', 'GET', '/api/v1/services/{{ids.swarm_service}}/applications/{{ids.swarm_service_app}}/logs', $bearer('read_sensitive'));

// Service database logs.
$logs = '/api/v1/services/{{ids.service}}/databases/{{ids.database}}/logs';
$add('service-database-logs-without-token', 'GET', $logs);
$add('service-database-logs-with-read-ability', 'GET', $logs, $bearer('read'));
$add('service-database-logs-unknown-service', 'GET', '/api/v1/services/a21b-missing/databases/{{ids.database}}/logs', $bearer('read_sensitive'));
$add('service-database-logs-unknown-database', 'GET', '/api/v1/services/{{ids.service}}/databases/a21b-missing/logs', $bearer('read_sensitive'));
$add('service-database-logs-on-an-unreachable-server', 'GET', $logs, $bearer('read_sensitive'));
$add('service-database-logs-on-a-swarm-manager', 'GET', '/api/v1/services/{{ids.swarm_service}}/databases/{{ids.swarm_service_db}}/logs', $bearer('read_sensitive'));

// Backup uploads: the refusals and the validation that come before a file.
$upload = '/api/v1/databases/{{ids.postgres}}/imports/uploads';
$add('database-upload-without-token', 'POST', $upload);
$add('database-upload-without-write-ability', 'POST', $upload, $bearer('read'));
$add('database-upload-unknown-database', 'POST', '/api/v1/databases/a21b-missing/imports/uploads', $bearer('write'));
$add('database-upload-of-another-team', 'POST', '/api/v1/databases/{{ids.other_postgres}}/imports/uploads', $bearer('write'));
$add('database-upload-without-file', 'POST', $upload, $bearer('write'));
$add('database-upload-with-a-bad-upload-id', 'POST', $upload, $bearer('write'), '{"upload_id":"not-a-uuid"}');

$upload = '/api/v1/services/{{ids.service}}/databases/{{ids.database}}/imports/uploads';
$add('service-database-upload-without-token', 'POST', $upload);
$add('service-database-upload-without-write-ability', 'POST', $upload, $bearer('read'));
$add('service-database-upload-unknown-service', 'POST', '/api/v1/services/a21b-missing/databases/{{ids.database}}/imports/uploads', $bearer('write'));
$add('service-database-upload-unknown-database', 'POST', '/api/v1/services/{{ids.service}}/databases/a21b-missing/imports/uploads', $bearer('write'));
$add('service-database-upload-without-file', 'POST', $upload, $bearer('write'));

// The GET routes that tell a client the endpoint moved to POST.
foreach ([
    '/api/v1/deploy' => 'deploy',
    '/api/v1/servers/{{ids.server}}/validate' => 'write',
    '/api/v1/applications/{{ids.application_uuid}}/start' => 'deploy',
    '/api/v1/applications/{{ids.application_uuid}}/restart' => 'deploy',
    '/api/v1/applications/{{ids.application_uuid}}/stop' => 'deploy',
    '/api/v1/databases/{{ids.postgres}}/start' => 'deploy',
    '/api/v1/databases/{{ids.postgres}}/restart' => 'deploy',
    '/api/v1/databases/{{ids.postgres}}/stop' => 'deploy',
    '/api/v1/services/{{ids.service}}/start' => 'deploy',
    '/api/v1/services/{{ids.service}}/restart' => 'deploy',
    '/api/v1/services/{{ids.service}}/stop' => 'deploy',
    '/api/v1/services/{{ids.service}}/applications/{{ids.application}}/start' => 'deploy',
    '/api/v1/services/{{ids.service}}/applications/{{ids.application}}/restart' => 'deploy',
    '/api/v1/services/{{ids.service}}/applications/{{ids.application}}/stop' => 'deploy',
] as $path => $ability) {
    $slug = trim(preg_replace('/[^a-z]+/', '-', strtolower(str_replace(['{{ids.', '}}', '/api/v1'], '', $path))), '-');
    $add("get-{$slug}-needs-post", 'GET', $path, $bearer($ability));
}
$add('get-deploy-without-token', 'GET', '/api/v1/deploy');
$add('get-deploy-without-deploy-ability', 'GET', '/api/v1/deploy', $bearer('read'));
$add('get-application-start-without-deploy-ability', 'GET', '/api/v1/applications/{{ids.application_uuid}}/start', $bearer('read'));
$add('get-server-validate-without-write-ability', 'GET', '/api/v1/servers/{{ids.server}}/validate', $bearer('read'));

return $cases;
