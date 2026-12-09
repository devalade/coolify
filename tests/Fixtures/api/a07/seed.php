<?php

/**
 * Seed of the applications create-and-read area (task A-07).
 *
 * Two teams, each with an owner, a project with its environment, a server with
 * its destination, and an application. Team A also owns a private key and a tag
 * that labels its application. Every id, uuid, and secret is fixed so the
 * recorded cases stay byte for byte stable.
 *
 * normalize.json rewrites the generated uuids of the created applications and
 * the config_hash that a create stores. The hash is the PHP deployment
 * configuration snapshot, which the Go side only gains with the deployment
 * engine (E-01); until then the Go replay compares it as volatile.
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
    'uuid' => 'a07-private-key',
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
    'uuid' => 'a07-other-private-key',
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
    'uuid' => 'a07-project',
    'team_id' => 10,
    'name' => 'Project Alpha',
]);
$environment = Environment::query()->where('project_id', $project->id)->firstOrFail();
$environment->forceFill(['uuid' => 'a07-environment', 'name' => 'production'])->save();

$otherProject = Project::forceCreate([
    'id' => 20,
    'uuid' => 'a07-other-project',
    'team_id' => 20,
    'name' => 'Project Beta',
]);
$otherEnvironment = Environment::query()->where('project_id', $otherProject->id)->firstOrFail();
$otherEnvironment->forceFill(['uuid' => 'a07-other-environment', 'name' => 'production'])->save();

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a07-server',
    'team_id' => 10,
    'name' => 'Server A',
    'ip' => '10.10.10.10',
    'private_key_id' => 10,
]);
$destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
$destination->forceFill(['uuid' => 'a07-destination'])->save();

$otherServer = Server::forceCreate([
    'id' => 20,
    'uuid' => 'a07-other-server',
    'team_id' => 20,
    'name' => 'Server B',
    'ip' => '10.10.10.20',
    'private_key_id' => 20,
]);
$otherDestination = StandaloneDocker::query()->where('server_id', $otherServer->id)->firstOrFail();
$otherDestination->forceFill(['uuid' => 'a07-other-destination'])->save();

$tag = Tag::forceCreate([
    'id' => 10,
    'uuid' => 'a07-tag',
    'name' => 'featured',
    'team_id' => 10,
]);

$application = Application::forceCreate([
    'id' => 100,
    'uuid' => 'a07-app',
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
$application->tags()->attach($tag->id);

Application::forceCreate([
    'id' => 200,
    'uuid' => 'a07-other-app',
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

foreach ([
    'teams', 'users', 'team_user', 'projects', 'environments', 'servers', 'server_settings',
    'standalone_dockers', 'private_keys', 'applications', 'application_settings', 'tags',
    'project_settings', 'shared_environment_variables', 'environment_variables',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'user' => 10,
        'project' => 'a07-project',
        'environment' => 'a07-environment',
        'server' => 'a07-server',
        'destination' => 'a07-destination',
        'private_key' => 'a07-private-key',
        'application' => 'a07-app',
        'other_application' => 'a07-other-app',
        'tag' => 'featured',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a07-read-secret-0000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a07-write-secret-000000000000000000000'),
        'deploy' => apiFixtureToken(3, 10, '10', ['deploy'], 'a07-deploy-secret-00000000000000000000'),
        'other_read' => apiFixtureToken(4, 20, '20', ['read'], 'a07-other-read-secret-000000000000000000'),
    ],
];
