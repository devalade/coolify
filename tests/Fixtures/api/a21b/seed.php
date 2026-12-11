<?php

/**
 * Seed of the A-21b routes: logs, application start and migrate, service migrate,
 * and the backup uploads.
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

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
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
    'uuid' => 'a21b-private-key',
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
    'uuid' => 'a21b-other-private-key',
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
    'uuid' => 'a21b-project',
    'team_id' => 10,
    'name' => 'Project Alpha',
]);
$environment = Environment::query()->where('project_id', $project->id)->firstOrFail();
$environment->forceFill(['uuid' => 'a21b-environment', 'name' => 'production'])->save();

$otherProject = Project::forceCreate([
    'id' => 20,
    'uuid' => 'a21b-other-project',
    'team_id' => 20,
    'name' => 'Project Beta',
]);
$otherEnvironment = Environment::query()->where('project_id', $otherProject->id)->firstOrFail();
$otherEnvironment->forceFill(['uuid' => 'a21b-other-environment', 'name' => 'production'])->save();

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a21b-server',
    'team_id' => 10,
    'name' => 'Server A',
    'ip' => '10.10.10.10',
    'private_key_id' => 10,
]);
// A deterministic Sentinel token keeps the sensitive-payload case stable.
$server->settings->forceFill([
    'sentinel_token' => 'a21b-sentinel-token',
    'sentinel_custom_url' => 'http://sentinel.example.com',
])->saveQuietly();
$destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
$destination->forceFill(['uuid' => 'a21b-destination'])->save();

$otherServer = Server::forceCreate([
    'id' => 20,
    'uuid' => 'a21b-other-server',
    'team_id' => 20,
    'name' => 'Server B',
    'ip' => '10.10.10.20',
    'private_key_id' => 20,
]);
$otherDestination = StandaloneDocker::query()->where('server_id', $otherServer->id)->firstOrFail();
$otherDestination->forceFill(['uuid' => 'a21b-other-destination'])->save();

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
    'uuid' => 'a21b-service',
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
    'uuid' => 'a21b-app-web',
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
    'uuid' => 'a21b-app-worker',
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
    'uuid' => 'a21b-db-postgres',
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
    'uuid' => 'a21b-stopped-service',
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
    'uuid' => 'a21b-stopped-app',
    'service_id' => $stoppedService->id,
    'name' => 'app',
    'image' => 'nginx:1.27-alpine',
    'status' => 'exited',
]);

$otherService = Service::forceCreate([
    'id' => 200,
    'uuid' => 'a21b-other-service',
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
    'uuid' => 'a21b-other-app',
    'service_id' => $otherService->id,
    'name' => 'app',
    'image' => 'nginx:1.27-alpine',
    'status' => 'exited',
]);

// A swarm manager: PHP lists no containers for it, so the logs of an
// application on it answer "not running" without reaching a server.
$swarmServer = Server::forceCreate([
    'id' => 11,
    'uuid' => 'a21b-swarm-server',
    'team_id' => 10,
    'name' => 'Swarm A',
    'ip' => '10.10.10.11',
    'private_key_id' => 10,
]);
$swarmServer->settings->forceFill(['is_swarm_manager' => true])->saveQuietly();
$swarmDestination = StandaloneDocker::query()->where('server_id', $swarmServer->id)->firstOrFail();
$swarmDestination->forceFill(['uuid' => 'a21b-swarm-destination'])->save();

Application::forceCreate([
    'id' => 100,
    'uuid' => 'a21b-app',
    'name' => 'Storefront',
    'git_repository' => 'coollabsio/coolify',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
]);

Application::forceCreate([
    'id' => 101,
    'uuid' => 'a21b-swarm-app',
    'name' => 'Swarm App',
    'git_repository' => 'coollabsio/coolify',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'environment_id' => $environment->id,
    'destination_id' => $swarmDestination->id,
    'destination_type' => StandaloneDocker::class,
]);

Application::forceCreate([
    'id' => 200,
    'uuid' => 'a21b-other-app',
    'name' => 'Other Storefront',
    'git_repository' => 'coollabsio/coolify',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'environment_id' => $otherEnvironment->id,
    'destination_id' => $otherDestination->id,
    'destination_type' => StandaloneDocker::class,
]);

StandalonePostgresql::forceCreate([
    'id' => 300,
    'uuid' => 'a21b-postgres',
    'name' => 'Postgres A',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a21b-postgres-password',
    'postgres_db' => 'postgres',
    'status' => 'running:healthy',
    'destination_type' => StandaloneDocker::class,
    'destination_id' => $destination->id,
    'environment_id' => $environment->id,
]);

StandalonePostgresql::forceCreate([
    'id' => 301,
    'uuid' => 'a21b-other-postgres',
    'name' => 'Postgres B',
    'postgres_user' => 'postgres',
    'postgres_password' => 'a21b-other-postgres-password',
    'postgres_db' => 'postgres',
    'status' => 'running:healthy',
    'destination_type' => StandaloneDocker::class,
    'destination_id' => $otherDestination->id,
    'environment_id' => $otherEnvironment->id,
]);

$swarmService = Service::forceCreate([
    'id' => 102,
    'uuid' => 'a21b-swarm-service',
    'name' => 'Stack Swarm',
    'description' => 'A service on a swarm manager.',
    'environment_id' => $environment->id,
    'server_id' => $swarmServer->id,
    'destination_id' => $swarmDestination->id,
    'destination_type' => StandaloneDocker::class,
    'docker_compose_raw' => "services:\n  app:\n    image: nginx:1.27-alpine\n  db:\n    image: postgres:16-alpine\n",
    'docker_compose' => "services:\n  app:\n    image: nginx:1.27-alpine\n  db:\n    image: postgres:16-alpine\n",
    'service_type' => 'custom',
]);

ServiceApplication::forceCreate([
    'id' => 1003,
    'uuid' => 'a21b-swarm-service-app',
    'service_id' => $swarmService->id,
    'name' => 'app',
    'image' => 'nginx:1.27-alpine',
    'status' => 'running:healthy',
]);

ServiceDatabase::forceCreate([
    'id' => 2001,
    'uuid' => 'a21b-swarm-service-db',
    'service_id' => $swarmService->id,
    'name' => 'db',
    'image' => 'postgres:16-alpine',
    'status' => 'running:healthy',
]);

foreach ([
    'applications', 'standalone_postgresqls', 'application_settings', 'standalone_dockers',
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
        'project' => 'a21b-project',
        'environment' => 'a21b-environment',
        'server' => 'a21b-server',
        'destination' => 'a21b-destination',
        'service' => 'a21b-service',
        'application' => 'a21b-app-web',
        'worker_application' => 'a21b-app-worker',
        'database' => 'a21b-db-postgres',
        'other_service' => 'a21b-other-service',
        'application_uuid' => 'a21b-app',
        'swarm_application' => 'a21b-swarm-app',
        'other_application' => 'a21b-other-app',
        'postgres' => 'a21b-postgres',
        'other_postgres' => 'a21b-other-postgres',
        'swarm_service' => 'a21b-swarm-service',
        'swarm_service_app' => 'a21b-swarm-service-app',
        'swarm_service_db' => 'a21b-swarm-service-db',
        'destination_two' => 'a21b-swarm-destination',
        'stopped_service' => 'a21b-stopped-service',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a21b-read-secret-0000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a21b-write-secret-000000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a21b-delete-secret-00000000000000000000'),
        'deploy' => apiFixtureToken(4, 10, '10', ['deploy'], 'a21b-deploy-secret-00000000000000000000'),
        'other_read' => apiFixtureToken(5, 20, '20', ['read'], 'a21b-other-read-secret-000000000000000000'),
        'read_sensitive' => apiFixtureToken(6, 10, '10', ['read', 'read:sensitive'], 'a21b-sensitive-secret-00000000000000000'),
    ],
];
