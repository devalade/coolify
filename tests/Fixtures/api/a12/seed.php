<?php

/**
 * Seed of the services area (task A-12).
 *
 * Two teams. Team A owns a project with its environment, a server with its
 * destination, and a service stack with two applications and one database.
 * Team B owns one service of its own, for the 404 cases.
 *
 * Every id, uuid, and secret is fixed, so the recorded cases stay byte for byte
 * stable. normalize.json covers the values the endpoints generate.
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
    'uuid' => 'a12-private-key',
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
    'uuid' => 'a12-other-private-key',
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
    'uuid' => 'a12-project',
    'team_id' => 10,
    'name' => 'Project Alpha',
]);
$environment = Environment::query()->where('project_id', $project->id)->firstOrFail();
$environment->forceFill(['uuid' => 'a12-environment', 'name' => 'production'])->save();

$otherProject = Project::forceCreate([
    'id' => 20,
    'uuid' => 'a12-other-project',
    'team_id' => 20,
    'name' => 'Project Beta',
]);
$otherEnvironment = Environment::query()->where('project_id', $otherProject->id)->firstOrFail();
$otherEnvironment->forceFill(['uuid' => 'a12-other-environment', 'name' => 'production'])->save();

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a12-server',
    'team_id' => 10,
    'name' => 'Server A',
    'ip' => '10.10.10.10',
    'private_key_id' => 10,
]);
// A deterministic Sentinel token keeps the sensitive-payload case stable.
$server->settings->forceFill([
    'sentinel_token' => 'a12-sentinel-token',
    'sentinel_custom_url' => 'http://sentinel.example.com',
])->saveQuietly();
$destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
$destination->forceFill(['uuid' => 'a12-destination'])->save();

$otherServer = Server::forceCreate([
    'id' => 20,
    'uuid' => 'a12-other-server',
    'team_id' => 20,
    'name' => 'Server B',
    'ip' => '10.10.10.20',
    'private_key_id' => 20,
]);
$otherDestination = StandaloneDocker::query()->where('server_id', $otherServer->id)->firstOrFail();
$otherDestination->forceFill(['uuid' => 'a12-other-destination'])->save();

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
    'uuid' => 'a12-service',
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
    'uuid' => 'a12-app-web',
    'service_id' => $service->id,
    'name' => 'web',
    'human_name' => 'Web',
    'description' => 'The web container.',
    'fqdn' => 'https://web.example.com',
    'ports' => '80',
    'exposes' => '80',
    'image' => 'nginx:1.27-alpine',
    'status' => 'running:healthy',
]);

ServiceApplication::forceCreate([
    'id' => 1001,
    'uuid' => 'a12-app-worker',
    'service_id' => $service->id,
    'name' => 'worker',
    'human_name' => 'Worker',
    'description' => 'The worker container.',
    'image' => 'alpine:3.20',
    'status' => 'running:healthy',
    'exclude_from_status' => true,
]);

ServiceDatabase::forceCreate([
    'id' => 2000,
    'uuid' => 'a12-db-postgres',
    'service_id' => $service->id,
    'name' => 'postgres',
    'human_name' => 'Postgres',
    'description' => 'The database container.',
    'image' => 'postgres:16-alpine',
    'status' => 'running:healthy',
    'public_port' => 5433,
    'is_public' => true,
]);

$stoppedService = Service::forceCreate([
    'id' => 101,
    'uuid' => 'a12-stopped-service',
    'name' => 'Stack Stopped',
    'description' => 'A stopped service.',
    'environment_id' => $environment->id,
    'server_id' => $server->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'docker_compose_raw' => "services:\n  app:\n    image: nginx:1.27-alpine\n",
    'docker_compose' => "services:\n  app:\n    image: nginx:1.27-alpine\n",
    'service_type' => 'custom',
]);

ServiceApplication::forceCreate([
    'id' => 1002,
    'uuid' => 'a12-stopped-app',
    'service_id' => $stoppedService->id,
    'name' => 'app',
    'image' => 'nginx:1.27-alpine',
    'status' => 'exited',
]);

$otherService = Service::forceCreate([
    'id' => 200,
    'uuid' => 'a12-other-service',
    'name' => 'Stack B',
    'description' => 'The other team service.',
    'environment_id' => $otherEnvironment->id,
    'server_id' => $otherServer->id,
    'destination_id' => $otherDestination->id,
    'destination_type' => StandaloneDocker::class,
    'docker_compose_raw' => "services:\n  app:\n    image: nginx:1.27-alpine\n",
    'docker_compose' => "services:\n  app:\n    image: nginx:1.27-alpine\n",
    'service_type' => 'custom',
]);

ServiceApplication::forceCreate([
    'id' => 3000,
    'uuid' => 'a12-other-app',
    'service_id' => $otherService->id,
    'name' => 'app',
    'image' => 'nginx:1.27-alpine',
    'status' => 'exited',
]);

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers', 'server_settings',
    'standalone_dockers', 'private_keys', 'services', 'service_applications', 'service_databases',
    'project_settings', 'shared_environment_variables', 'environment_variables',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'user' => 10,
        'project' => 'a12-project',
        'environment' => 'a12-environment',
        'server' => 'a12-server',
        'destination' => 'a12-destination',
        'service' => 'a12-service',
        'application' => 'a12-app-web',
        'worker_application' => 'a12-app-worker',
        'database' => 'a12-db-postgres',
        'other_service' => 'a12-other-service',
        'stopped_service' => 'a12-stopped-service',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a12-read-secret-0000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a12-write-secret-000000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a12-delete-secret-00000000000000000000'),
        'deploy' => apiFixtureToken(4, 10, '10', ['deploy'], 'a12-deploy-secret-00000000000000000000'),
        'other_read' => apiFixtureToken(5, 20, '20', ['read'], 'a12-other-read-secret-000000000000000000'),
        'read_sensitive' => apiFixtureToken(6, 10, '10', ['read', 'read:sensitive'], 'a12-sensitive-secret-00000000000000000'),
    ],
];
