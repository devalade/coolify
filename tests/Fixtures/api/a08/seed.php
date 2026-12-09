<?php

/**
 * Seed of the applications update and environment variable area (task A-08).
 *
 * Team A owns three applications (a Git application, a Docker image
 * application, and a Dockerfile application) with their environment variables
 * and settings rows. Team B owns one application, so every request can prove
 * that it sees only the applications of the token team. Every id, uuid, and
 * secret is fixed so the recorded cases stay byte for byte stable.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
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

$member = User::forceCreate([
    'id' => 11,
    'name' => 'Member A',
    'email' => 'member-a@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
$team->members()->attach($member->id, ['role' => 'member']);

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
    'uuid' => 'a08-private-key',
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
    'uuid' => 'a08-other-private-key',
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
    'uuid' => 'a08-project',
    'team_id' => 10,
    'name' => 'Project Alpha',
]);
$environment = Environment::query()->where('project_id', $project->id)->firstOrFail();
$environment->forceFill(['uuid' => 'a08-environment', 'name' => 'production'])->save();

$otherProject = Project::forceCreate([
    'id' => 20,
    'uuid' => 'a08-other-project',
    'team_id' => 20,
    'name' => 'Project Beta',
]);
$otherEnvironment = Environment::query()->where('project_id', $otherProject->id)->firstOrFail();
$otherEnvironment->forceFill(['uuid' => 'a08-other-environment', 'name' => 'production'])->save();

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a08-server',
    'team_id' => 10,
    'name' => 'Server A',
    'ip' => '10.10.10.10',
    'private_key_id' => 10,
]);
$destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
$destination->forceFill(['uuid' => 'a08-destination'])->save();

$otherServer = Server::forceCreate([
    'id' => 20,
    'uuid' => 'a08-other-server',
    'team_id' => 20,
    'name' => 'Server B',
    'ip' => '10.10.10.20',
    'private_key_id' => 20,
]);
$otherDestination = StandaloneDocker::query()->where('server_id', $otherServer->id)->firstOrFail();
$otherDestination->forceFill(['uuid' => 'a08-other-destination'])->save();

$application = Application::forceCreate([
    'id' => 100,
    'uuid' => 'a08-app',
    'name' => 'Storefront',
    'description' => 'The seeded application.',
    'git_repository' => 'https://gitlab.com/coolify/demo',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'fqdn' => 'https://storefront.example.com',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

Application::forceCreate([
    'id' => 101,
    'uuid' => 'a08-image',
    'name' => 'Image App',
    'git_repository' => '',
    'git_branch' => '',
    'description' => 'An application that pulls a Docker image.',
    'docker_registry_image_name' => 'ghcr.io/example/demo',
    'docker_registry_image_tag' => 'v1',
    'build_pack' => 'dockerimage',
    'ports_exposes' => '8080',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

Application::forceCreate([
    'id' => 102,
    'uuid' => 'a08-dockerfile',
    'name' => 'Dockerfile App',
    'git_repository' => '',
    'git_branch' => '',
    'build_pack' => 'dockerfile',
    'dockerfile' => 'FROM nginx:alpine',
    'dockerfile_location' => '/Dockerfile',
    'ports_exposes' => '80',
    'environment_id' => $environment->id,
    'destination_id' => $destination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

Application::forceCreate([
    'id' => 200,
    'uuid' => 'a08-other-app',
    'name' => 'Storefront B',
    'git_repository' => 'https://gitlab.com/coolify/other-demo',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'ports_exposes' => '3000',
    'environment_id' => $otherEnvironment->id,
    'destination_id' => $otherDestination->id,
    'destination_type' => StandaloneDocker::class,
    'http_basic_auth_bcrypt_cost' => 10,
    'http_basic_auth_argon2id_memory_cost' => 65536,
    'http_basic_auth_argon2id_time_cost' => 4,
]);

EnvironmentVariable::forceCreate([
    'id' => 10,
    'uuid' => 'a08-env-existing',
    'key' => 'A08_EXISTING',
    'value' => 'first',
    'resourceable_type' => Application::class,
    'resourceable_id' => $application->id,
    'is_preview' => false,
    'is_runtime' => true,
    'is_buildtime' => true,
]);

EnvironmentVariable::forceCreate([
    'id' => 11,
    'uuid' => 'a08-env-secret',
    'key' => 'A08_SECRET',
    'value' => 'hidden-value',
    'resourceable_type' => Application::class,
    'resourceable_id' => $application->id,
    'is_preview' => false,
    'is_shown_once' => true,
    'is_runtime' => true,
    'is_buildtime' => true,
]);

EnvironmentVariable::forceCreate([
    'id' => 12,
    'uuid' => 'a08-env-preview',
    'key' => 'A08_PREVIEW',
    'value' => 'preview-value',
    'resourceable_type' => Application::class,
    'resourceable_id' => $application->id,
    'is_preview' => true,
    'is_runtime' => true,
    'is_buildtime' => true,
]);

EnvironmentVariable::forceCreate([
    'id' => 13,
    'uuid' => 'a08-env-image',
    'key' => 'A08_IMAGE_ONLY',
    'value' => 'image-value',
    'resourceable_type' => Application::class,
    'resourceable_id' => 101,
    'is_preview' => false,
    'is_runtime' => true,
    'is_buildtime' => true,
]);

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers', 'server_settings',
    'standalone_dockers', 'private_keys', 'applications', 'application_settings',
    'environment_variables', 'project_settings', 'shared_environment_variables',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'user' => 10,
        'member' => 11,
        'project' => 'a08-project',
        'environment' => 'a08-environment',
        'server' => 'a08-server',
        'destination' => 'a08-destination',
        'private_key' => 'a08-private-key',
        'application' => 'a08-app',
        'image_application' => 'a08-image',
        'dockerfile_application' => 'a08-dockerfile',
        'other_application' => 'a08-other-app',
        'env_existing' => 'a08-env-existing',
        'env_secret' => 'a08-env-secret',
        'env_preview' => 'a08-env-preview',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a08-read-secret-0000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a08-write-secret-000000000000000000000'),
        'deploy' => apiFixtureToken(3, 10, '10', ['deploy'], 'a08-deploy-secret-00000000000000000000'),
        'member_write' => apiFixtureToken(4, 11, '10', ['write'], 'a08-member-write-000000000000000000'),
        'member_deploy' => apiFixtureToken(5, 11, '10', ['deploy'], 'a08-member-deploy-0000000000000000'),
        'other' => apiFixtureToken(6, 20, '20', ['read', 'write', 'deploy'], 'a08-other-secret-0000000000000000000'),
        'delete' => apiFixtureToken(7, 10, '10', ['delete'], 'a08-delete-secret-000000000000000000'),
    ],
];
