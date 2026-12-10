<?php

/**
 * Seed of the deployments and application previews area (task A-09).
 *
 * Team A owns a project with its environment, a server with its destination,
 * five applications (a Git application, a Docker Image application, a tagged
 * Git application, a Dockerfile application, and a Docker Compose
 * application), a service, and the deployments and previews that the read,
 * cancel, and deploy cases use. A second server of team A has a deployment
 * queue limit of one and a queued deployment, so the queue-full answer is
 * reachable. Team B owns its own application, deployment, and preview, for the
 * 404 cases.
 *
 * Every id, uuid, and secret is fixed, so the recorded cases stay byte for
 * byte stable. normalize.json covers the deployment and preview uuids that the
 * write cases generate.
 *
 * The server IP is a placeholder, so a listener that dispatches a deployment
 * job fails it immediately with "Server is not functional." instead of opening
 * an SSH connection.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]);
});

$team = Team::forceCreate([
    'id' => 10,
    'name' => 'Team A',
    'personal_team' => false,
    'show_boarding' => false,
]);

$user = User::forceCreate([
    'id' => 10,
    'name' => 'Owner A',
    'email' => 'owner-a@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
$team->members()->attach($user->id, ['role' => 'owner']);

$otherTeam = Team::forceCreate([
    'id' => 20,
    'name' => 'Team B',
    'personal_team' => false,
    'show_boarding' => false,
]);

$otherUser = User::forceCreate([
    'id' => 20,
    'name' => 'Owner B',
    'email' => 'owner-b@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);
$otherTeam->members()->attach($otherUser->id, ['role' => 'owner']);

PrivateKey::forceCreate([
    'id' => 10,
    'uuid' => 'a09-private-key',
    'name' => 'Deploy Key A',
    'private_key' => '-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevAAAAJi/QySHv0Mk
hwAAAAtzc2gtZWQyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevA
AAAECBQw4jg1WRT2IGHMncCiZhURCts2s24HoDS0thHnnRKVuGmoeGq/pojrsyP1pszcNV
uZx9iFkCELtxrh31QJ68AAAAEXNhaWxANzZmZjY2ZDJlMmRkAQIDBA==
-----END OPENSSH PRIVATE KEY-----',
    'team_id' => 10,
]);

PrivateKey::forceCreate([
    'id' => 20,
    'uuid' => 'a09-other-private-key',
    'name' => 'Deploy Key B',
    'private_key' => '-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevAAAAJi/QySHv0Mk
hwAAAAtzc2gtZWQyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevA
AAAECBQw4jg1WRT2IGHMncCiZhURCts2s24HoDS0thHnnRKVuGmoeGq/pojrsyP1pszcNV
uZx9iFkCELtxrh31QJ68AAAAEXNhaWxANzZmZjY2ZDJlMmRkAQIDBA==
-----END OPENSSH PRIVATE KEY-----',
    'team_id' => 20,
]);

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a09-project',
    'team_id' => 10,
    'name' => 'Project Alpha',
]);
$environment = Environment::query()->where('project_id', $project->id)->firstOrFail();
$environment->forceFill(['uuid' => 'a09-environment', 'name' => 'production'])->save();

$otherProject = Project::forceCreate([
    'id' => 20,
    'uuid' => 'a09-other-project',
    'team_id' => 20,
    'name' => 'Project Beta',
]);
$otherEnvironment = Environment::query()->where('project_id', $otherProject->id)->firstOrFail();
$otherEnvironment->forceFill(['uuid' => 'a09-other-environment', 'name' => 'production'])->save();

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a09-server',
    'team_id' => 10,
    'name' => 'Server A',
    'ip' => '1.2.3.4',
    'port' => 22,
    'user' => 'root',
    'private_key_id' => 10,
]);
$destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
$destination->forceFill(['uuid' => 'a09-destination', 'name' => 'Destination A'])->save();

$fullServer = Server::forceCreate([
    'id' => 11,
    'uuid' => 'a09-full-server',
    'team_id' => 10,
    'name' => 'Server Full',
    'ip' => '1.2.3.4',
    'port' => 22,
    'user' => 'root',
    'private_key_id' => 10,
]);
$fullServer->settings->forceFill(['deployment_queue_limit' => 1])->save();
$fullDestination = StandaloneDocker::query()->where('server_id', $fullServer->id)->firstOrFail();
$fullDestination->forceFill(['uuid' => 'a09-full-destination', 'name' => 'Destination Full'])->save();

$skipServer = Server::forceCreate([
    'id' => 12,
    'uuid' => 'a09-skip-server',
    'team_id' => 10,
    'name' => 'Server Skip',
    'ip' => '1.2.3.4',
    'port' => 22,
    'user' => 'root',
    'private_key_id' => 10,
]);
$skipDestination = StandaloneDocker::query()->where('server_id', $skipServer->id)->firstOrFail();
$skipDestination->forceFill(['uuid' => 'a09-skip-destination', 'name' => 'Destination Skip'])->save();

$otherServer = Server::forceCreate([
    'id' => 20,
    'uuid' => 'a09-other-server',
    'team_id' => 20,
    'name' => 'Server B',
    'ip' => '1.2.3.4',
    'port' => 22,
    'user' => 'root',
    'private_key_id' => 20,
]);
$otherDestination = StandaloneDocker::query()->where('server_id', $otherServer->id)->firstOrFail();
$otherDestination->forceFill(['uuid' => 'a09-other-destination', 'name' => 'Destination B'])->save();

$featured = Tag::forceCreate([
    'id' => 10,
    'uuid' => 'a09-tag-featured',
    'name' => 'featured',
    'team_id' => 10,
]);
$batch = Tag::forceCreate([
    'id' => 11,
    'uuid' => 'a09-tag-batch',
    'name' => 'batch',
    'team_id' => 10,
]);

$application = Application::forceCreate([
    'id' => 100,
    'uuid' => 'a09-app',
    'name' => 'Storefront',
    'git_repository' => 'https://gitlab.com/coolify/demo',
    'git_branch' => 'main',
    'git_commit_sha' => 'abcdef1234567890',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'fqdn' => 'https://storefront.example.com',
    'preview_url_template' => '{{pr_id}}.{{domain}}',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);
$application->tags()->attach($featured->id);

$imageApplication = Application::forceCreate([
    'id' => 101,
    'uuid' => 'a09-image',
    'name' => 'Storefront Image',
    'git_repository' => '',
    'git_branch' => '',
    'build_pack' => 'dockerimage',
    'docker_registry_image_name' => 'ghcr.io/example/storefront',
    'docker_registry_image_tag' => 'latest',
    'ports_exposes' => '3000',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

$batchApplication = Application::forceCreate([
    'id' => 102,
    'uuid' => 'a09-batch',
    'name' => 'Storefront Batch',
    'git_repository' => 'https://gitlab.com/coolify/batch',
    'git_branch' => 'main',
    'git_commit_sha' => 'fedcba9876543210',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);
$batchApplication->tags()->attach($batch->id);

$dockerfileApplication = Application::forceCreate([
    'id' => 103,
    'uuid' => 'a09-dockerfile',
    'name' => 'Storefront Dockerfile',
    'git_repository' => '',
    'git_branch' => '',
    'dockerfile' => "FROM nginx:1.27-alpine\n",
    'build_pack' => 'dockerfile',
    'ports_exposes' => '80',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

$composeApplication = Application::forceCreate([
    'id' => 104,
    'uuid' => 'a09-compose',
    'name' => 'Storefront Compose',
    'git_repository' => 'https://gitlab.com/coolify/compose-demo',
    'git_branch' => 'main',
    'git_commit_sha' => '1122334455667788',
    'build_pack' => 'dockercompose',
    'docker_compose_raw' => "services:\n  web:\n    image: nginx:1.27-alpine\n    ports:\n      - \"80\"\n",
    'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://web.example.com']]),
    'fqdn' => 'https://web.example.com',
    'preview_url_template' => '{{pr_id}}.{{domain}}',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

$fullApplication = Application::forceCreate([
    'id' => 105,
    'uuid' => 'a09-full',
    'name' => 'Storefront Full',
    'git_repository' => 'https://gitlab.com/coolify/full',
    'git_branch' => 'main',
    'git_commit_sha' => '9999888877776666',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'environment_id' => $environment->id,
    'destination_id' => $fullDestination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

$skipApplication = Application::forceCreate([
    'id' => 106,
    'uuid' => 'a09-skip',
    'name' => 'Storefront Skip',
    'git_repository' => 'https://gitlab.com/coolify/skip',
    'git_branch' => 'main',
    'git_commit_sha' => 'aaaabbbbccccdddd',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'environment_id' => $environment->id,
    'destination_id' => $skipDestination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

$otherApplication = Application::forceCreate([
    'id' => 200,
    'uuid' => 'a09-other-app',
    'name' => 'Storefront B',
    'git_repository' => 'https://gitlab.com/coolify/other-demo',
    'git_branch' => 'main',
    'git_commit_sha' => '0011223344556677',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'environment_id' => $otherEnvironment->id,
    'destination_id' => $otherDestination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

$service = Service::forceCreate([
    'id' => 103,
    'uuid' => 'a09-service',
    'name' => 'Stack A',
    'environment_id' => $environment->id,
    'server_id' => $server->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'docker_compose_raw' => "services:\n  web:\n    image: nginx:1.27-alpine\n",
    'docker_compose' => "services:\n  web:\n    image: nginx:1.27-alpine\n",
    'service_type' => 'custom',
    'connect_to_docker_network' => false,
]);
ServiceApplication::forceCreate([
    'id' => 1000,
    'uuid' => 'a09-service-app-web',
    'service_id' => $service->id,
    'name' => 'web',
    'image' => 'nginx:1.27-alpine',
    'status' => 'running:healthy',
]);

$time = '2026-01-05 10:00:00';

ApplicationDeploymentQueue::forceCreate([
    'id' => 1000,
    'application_id' => '100',
    'deployment_uuid' => 'a09-dep-queued',
    'pull_request_id' => 0,
    'force_rebuild' => false,
    'commit' => 'abcdef1234567890',
    'status' => 'queued',
    'is_webhook' => false,
    'is_api' => true,
    'created_at' => $time,
    'updated_at' => $time,
]);
ApplicationDeploymentQueue::forceCreate([
    'id' => 1001,
    'application_id' => '100',
    'deployment_uuid' => 'a09-dep-finished',
    'pull_request_id' => 0,
    'commit' => 'deadbeef',
    'status' => 'finished',
    'is_webhook' => false,
    'is_api' => true,
    'created_at' => '2026-01-04 09:00:00',
    'updated_at' => '2026-01-04 09:10:00',
    'finished_at' => '2026-01-04 09:10:00',
    'logs' => '[{"command":null,"output":"Deployment finished.","type":"stdout","timestamp":null,"hidden":false,"batch":1,"order":1}]',
]);
ApplicationDeploymentQueue::forceCreate([
    'id' => 1002,
    'application_id' => '100',
    'deployment_uuid' => 'a09-dep-running',
    'pull_request_id' => 0,
    'commit' => 'cafebabe',
    'status' => 'in_progress',
    'is_webhook' => false,
    'is_api' => true,
    'created_at' => '2026-01-05 09:00:00',
    'updated_at' => '2026-01-05 09:00:00',
]);
ApplicationDeploymentQueue::forceCreate([
    'id' => 1003,
    'application_id' => '200',
    'deployment_uuid' => 'a09-dep-other',
    'pull_request_id' => 0,
    'commit' => '0011223344556677',
    'status' => 'queued',
    'is_webhook' => false,
    'is_api' => true,
    'server_id' => 20,
    'created_at' => $time,
    'updated_at' => $time,
]);
ApplicationDeploymentQueue::forceCreate([
    'id' => 1004,
    'application_id' => '105',
    'deployment_uuid' => 'a09-dep-full',
    'pull_request_id' => 0,
    'commit' => '9999888877776666',
    'status' => 'queued',
    'is_webhook' => false,
    'is_api' => true,
    'server_id' => 11,
    'created_at' => $time,
    'updated_at' => $time,
]);
ApplicationDeploymentQueue::forceCreate([
    'id' => 1005,
    'application_id' => '106',
    'deployment_uuid' => 'a09-dep-skip',
    'pull_request_id' => 0,
    'commit' => 'aaaabbbbccccdddd',
    'status' => 'queued',
    'is_webhook' => false,
    'is_api' => true,
    'server_id' => 12,
    'created_at' => $time,
    'updated_at' => $time,
]);

ApplicationPreview::forceCreate([
    'id' => 5001,
    'uuid' => 'a09-preview-7',
    'application_id' => 100,
    'pull_request_id' => 7,
    'pull_request_html_url' => 'https://gitlab.com/coolify/demo/-/merge_requests/7',
    'git_type' => 'gitlab',
    'fqdn' => 'https://7.storefront.example.com',
    'status' => 'running:healthy',
    'last_online_at' => $time,
]);
ApplicationPreview::forceCreate([
    'id' => 5002,
    'uuid' => 'a09-preview-other',
    'application_id' => 200,
    'pull_request_id' => 3,
    'pull_request_html_url' => '',
    'git_type' => 'gitlab',
    'fqdn' => 'https://3.other.example.com',
    'status' => 'exited',
    'last_online_at' => $time,
]);

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers', 'server_settings',
    'standalone_dockers', 'private_keys', 'applications', 'application_settings', 'tags',
    'project_settings', 'environment_variables', 'services', 'service_applications',
    'application_deployment_queues', 'application_previews',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'project' => 'a09-project',
        'environment' => 'a09-environment',
        'server' => 'a09-server',
        'destination' => 'a09-destination',
        'application' => 'a09-app',
        'image_application' => 'a09-image',
        'batch_application' => 'a09-batch',
        'dockerfile_application' => 'a09-dockerfile',
        'compose_application' => 'a09-compose',
        'full_application' => 'a09-full',
        'skip_application' => 'a09-skip',
        'other_application' => 'a09-other-app',
        'service' => 'a09-service',
        'tag_featured' => 'featured',
        'tag_batch' => 'batch',
        'deployment' => 'a09-dep-queued',
        'deployment_finished' => 'a09-dep-finished',
        'deployment_other' => 'a09-dep-other',
        'preview' => 7,
        'missing_preview' => 999,
        'missing_application' => 'a09-missing',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a09-read-secret-0000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a09-write-secret-000000000000000000000'),
        'deploy' => apiFixtureToken(3, 10, '10', ['deploy'], 'a09-deploy-secret-00000000000000000000'),
        'deploy_write' => apiFixtureToken(6, 10, '10', ['deploy', 'write'], 'a09-deploy-write-secret-0000000000000000'),
        'other_read' => apiFixtureToken(4, 20, '20', ['read'], 'a09-other-read-secret-000000000000000000'),
        'other_deploy' => apiFixtureToken(7, 20, '20', ['deploy'], 'a09-other-deploy-secret-0000000000000000'),
        'sensitive' => apiFixtureToken(5, 10, '10', ['read', 'read:sensitive'], 'a09-sensitive-secret-00000000000000000'),
    ],
];
