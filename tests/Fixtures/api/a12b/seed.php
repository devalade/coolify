<?php

/**
 * Seed of the services API remainder (task A-12b).
 *
 * Two teams. Team A owns a project with its environment, a server with one
 * destination, a second server that is a build server, a server without a
 * destination, a server with two destinations, and one service stack. Team B
 * owns a service of its own, for the 404 cases.
 *
 * Every id, uuid, and secret is fixed, so the recorded cases stay byte for
 * byte stable. normalize.json covers the values the endpoints generate.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]);
});

function a12bSeedTeam(int $id, string $name): Team
{
    return Team::forceCreate([
        'id' => $id,
        'name' => $name,
        'personal_team' => false,
        'show_boarding' => false,
    ]);
}

$team = a12bSeedTeam(10, 'Team A');
$user = User::forceCreate([
    'id' => 10,
    'name' => 'Owner A',
    'email' => 'owner-a@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
$team->members()->attach($user->id, ['role' => 'owner']);

$otherTeam = a12bSeedTeam(20, 'Team B');
$otherUser = User::forceCreate([
    'id' => 20,
    'name' => 'Owner B',
    'email' => 'owner-b@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);
$otherTeam->members()->attach($otherUser->id, ['role' => 'owner']);

$privateKey = <<<'KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevAAAAJi/QySHv0Mk
hwAAAAtzc2gtZWQyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevA
AAAECBQw4jg1WRT2IGHMncCiZhURCts2s24HoDS0thHnnRKVuGmoeGq/pojrsyP1pszcNV
uZx9iFkCELtxrh31QJ68AAAAEXNhaWxANzZmZjY2ZDJlMmRkAQIDBA==
-----END OPENSSH PRIVATE KEY-----
KEY;

PrivateKey::forceCreate([
    'id' => 10,
    'uuid' => 'a12b-private-key',
    'name' => 'Deploy Key A',
    'private_key' => $privateKey,
    'team_id' => 10,
]);

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a12b-project',
    'team_id' => 10,
    'name' => 'Project Alpha',
]);
$environment = Environment::query()->where('project_id', $project->id)->firstOrFail();
$environment->forceFill(['uuid' => 'a12b-environment', 'name' => 'production'])->save();

$otherProject = Project::forceCreate([
    'id' => 20,
    'uuid' => 'a12b-other-project',
    'team_id' => 20,
    'name' => 'Project Beta',
]);
$otherEnvironment = Environment::query()->where('project_id', $otherProject->id)->firstOrFail();
$otherEnvironment->forceFill(['uuid' => 'a12b-other-environment', 'name' => 'production'])->save();

// The server of the create and reparse cases. It is not functional, so the
// parser skips the Docker Compose check on the server and never connects.
$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a12b-server',
    'team_id' => 10,
    'name' => 'Server A',
    'ip' => '10.10.10.10',
    'private_key_id' => 10,
]);
$destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
$destination->forceFill(['uuid' => 'a12b-destination'])->save();

// A build server: it cannot host a new service.
$buildServer = Server::forceCreate([
    'id' => 11,
    'uuid' => 'a12b-build-server',
    'team_id' => 10,
    'name' => 'Build Server',
    'ip' => '10.10.10.11',
    'private_key_id' => 10,
]);
$buildServer->settings->forceFill(['is_build_server' => true, 'server_role' => 'build'])->saveQuietly();

// A server without a destination.
$bareServer = Server::forceCreate([
    'id' => 12,
    'uuid' => 'a12b-bare-server',
    'team_id' => 10,
    'name' => 'Bare Server',
    'ip' => '10.10.10.12',
    'private_key_id' => 10,
]);
StandaloneDocker::query()->where('server_id', $bareServer->id)->delete();

// A server with two destinations.
$twoServer = Server::forceCreate([
    'id' => 13,
    'uuid' => 'a12b-two-server',
    'team_id' => 10,
    'name' => 'Two Destinations',
    'ip' => '10.10.10.13',
    'private_key_id' => 10,
]);
$firstDestination = StandaloneDocker::query()->where('server_id', $twoServer->id)->firstOrFail();
$firstDestination->forceFill(['uuid' => 'a12b-two-destination-one'])->save();
$secondDestination = new StandaloneDocker(['name' => 'second', 'network' => 'second', 'server_id' => $twoServer->id]);
$secondDestination->forceFill([
    'uuid' => 'a12b-two-destination-two',
    'name' => 'second',
    'network' => 'second',
])->save();

$composeRaw = <<<'YAML'
services:
  web:
    image: nginx:1.27-alpine
    ports:
      - "80"
  worker:
    image: alpine:3.20
    command: sleep infinity
  postgres:
    image: postgres:16-alpine
    environment:
      POSTGRES_PASSWORD: example
YAML;

$service = Service::forceCreate([
    'id' => 100,
    'uuid' => 'a12b-service',
    'name' => 'Stack A',
    'description' => 'The seeded service.',
    'environment_id' => $environment->id,
    'server_id' => $server->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'docker_compose_raw' => $composeRaw,
    'docker_compose' => $composeRaw,
    'service_type' => 'custom',
    'connect_to_docker_network' => false,
]);

ServiceApplication::forceCreate([
    'id' => 1000,
    'uuid' => 'a12b-app-web',
    'service_id' => $service->id,
    'name' => 'web',
    'human_name' => 'Web',
    'fqdn' => 'https://web.example.com',
    'ports' => '80',
    'exposes' => '80',
    'image' => 'nginx:1.27-alpine',
    'status' => 'running:healthy',
]);

ServiceApplication::forceCreate([
    'id' => 1001,
    'uuid' => 'a12b-app-worker',
    'service_id' => $service->id,
    'name' => 'worker',
    'image' => 'alpine:3.20',
    'status' => 'running:healthy',
    'exclude_from_status' => true,
]);

ServiceDatabase::forceCreate([
    'id' => 2000,
    'uuid' => 'a12b-db-postgres',
    'service_id' => $service->id,
    'name' => 'postgres',
    'image' => 'postgres:16-alpine',
    'status' => 'running:healthy',
]);

// A second stack for the update reparse and the delete.
$reparseRaw = <<<'YAML'
services:
  app:
    image: nginx:1.27-alpine
  cache:
    image: redis:7-alpine
YAML;

$reparseService = Service::forceCreate([
    'id' => 101,
    'uuid' => 'a12b-reparse-service',
    'name' => 'Stack Reparse',
    'environment_id' => $environment->id,
    'server_id' => $server->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'docker_compose_raw' => $reparseRaw,
    'docker_compose' => $reparseRaw,
    'service_type' => 'custom',
]);

ServiceApplication::forceCreate([
    'id' => 1002,
    'uuid' => 'a12b-reparse-app',
    'service_id' => $reparseService->id,
    'name' => 'app',
    'image' => 'nginx:1.27-alpine',
    'status' => 'exited',
]);

ServiceApplication::forceCreate([
    'id' => 1003,
    'uuid' => 'a12b-reparse-cache',
    'service_id' => $reparseService->id,
    'name' => 'cache',
    'image' => 'redis:7-alpine',
    'status' => 'exited',
]);

// A third stack for the delete.
$deleteRaw = <<<'YAML'
services:
  app:
    image: nginx:1.27-alpine
YAML;

$deleteService = Service::forceCreate([
    'id' => 102,
    'uuid' => 'a12b-delete-service',
    'name' => 'Stack Delete',
    'environment_id' => $environment->id,
    'server_id' => $server->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'docker_compose_raw' => $deleteRaw,
    'docker_compose' => $deleteRaw,
    'service_type' => 'custom',
]);

ServiceApplication::forceCreate([
    'id' => 1004,
    'uuid' => 'a12b-delete-app',
    'service_id' => $deleteService->id,
    'name' => 'app',
    'image' => 'nginx:1.27-alpine',
    'status' => 'exited',
]);

$otherService = Service::forceCreate([
    'id' => 200,
    'uuid' => 'a12b-other-service',
    'name' => 'Stack B',
    'environment_id' => $otherEnvironment->id,
    'service_type' => 'custom',
    'docker_compose_raw' => "services:\n  app:\n    image: nginx:1.27-alpine\n",
    'docker_compose' => "services:\n  app:\n    image: nginx:1.27-alpine\n",
]);

ServiceApplication::forceCreate([
    'id' => 3000,
    'uuid' => 'a12b-other-app',
    'service_id' => $otherService->id,
    'name' => 'app',
    'image' => 'nginx:1.27-alpine',
    'status' => 'exited',
]);

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers', 'server_settings',
    'standalone_dockers', 'private_keys', 'services', 'service_applications', 'service_databases',
    'project_settings', 'shared_environment_variables', 'environment_variables',
    'local_persistent_volumes', 'local_file_volumes', 'tags', 'activity_log', 'managed_dns_records',
    'managed_dns_record_references', 'dns_provider_zones', 'integration_tokens',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'user' => 10,
        'project' => 'a12b-project',
        'environment' => 'a12b-environment',
        'server' => 'a12b-server',
        'destination' => 'a12b-destination',
        'build_server' => 'a12b-build-server',
        'bare_server' => 'a12b-bare-server',
        'two_server' => 'a12b-two-server',
        'two_destination' => 'a12b-two-destination-one',
        'service' => 'a12b-service',
        'reparse_service' => 'a12b-reparse-service',
        'delete_service' => 'a12b-delete-service',
        'other_service' => 'a12b-other-service',
        'other_project' => 'a12b-other-project',
        'other_environment' => 'a12b-other-environment',

    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a12b-read-secret-00000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a12b-write-secret-0000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a12b-delete-secret-000000000000000000'),
        'deploy' => apiFixtureToken(4, 10, '10', ['deploy'], 'a12b-deploy-secret-000000000000000000'),
        'read_sensitive' => apiFixtureToken(5, 10, '10', ['read', 'read:sensitive'], 'a12b-sensitive-secret-00000000000'),
    ],
];
