<?php

/**
 * Seed of the resources, destinations, and tags area (task A-13).
 *
 * Team 10 owns a project with an application, a service, a PostgreSQL and a
 * MySQL database, a standalone server with one destination, a swarm server with
 * one swarm destination (and the standalone destination its creation hook
 * makes before its swarm settings exist), and three tags. Team 20 owns a server,
 * a destination, and a tag that team 10 must not reach. A member of team 10 has
 * a write token, so a policy that needs a team admin or a team-wide grant can be
 * exercised. Fixed ids and fixed values keep the recorded cases stable between
 * runs.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\SwarmDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], [
        'is_api_enabled' => true,
        'fqdn' => 'http://localhost',
        'public_ipv4' => null,
        'public_ipv6' => null,
    ]);
});

Team::forceCreate([
    'id' => 10,
    'name' => 'Team Alpha',
    'personal_team' => false,
    'show_boarding' => false,
]);
Team::forceCreate([
    'id' => 20,
    'name' => 'Team Beta',
    'personal_team' => false,
    'show_boarding' => false,
]);

User::forceCreate([
    'id' => 10,
    'name' => 'Jane Cooper',
    'email' => 'jane@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
User::forceCreate([
    'id' => 11,
    'name' => 'Alex Doe',
    'email' => 'alex.doe@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
User::forceCreate([
    'id' => 20,
    'name' => 'Sam Lee',
    'email' => 'sam@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);

foreach ([[10, 10, 'owner', null], [10, 11, 'member', [['scope' => 'team', 'levels' => ['read']]]], [20, 20, 'owner', null]] as [$teamId, $userId, $role, $access]) {
    DB::table('team_user')->insert([
        'team_id' => $teamId,
        'user_id' => $userId,
        'role' => $role,
        'access' => $access === null ? null : json_encode($access),
        'created_at' => '2026-01-01 00:00:00',
        'updated_at' => '2026-01-01 00:00:00',
    ]);
}

$privateKey = PrivateKey::forceCreate([
    'id' => 10,
    'uuid' => 'a13-key-alpha',
    'team_id' => 10,
    'name' => 'Alpha Key',
    'description' => 'Key of team alpha',
    'private_key' => a13PrivateKeyPem(),
]);
PrivateKey::forceCreate([
    'id' => 20,
    'uuid' => 'a13-key-beta',
    'team_id' => 20,
    'name' => 'Beta Key',
    'description' => 'Key of team beta',
    'private_key' => a13PrivateKeyPem(),
]);

// A standalone server that is not reachable, so the network check of a
// standalone destination creation stops before it tries SSH.
$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a13-server-alpha',
    'name' => 'Alpha Server',
    'description' => 'Standalone server of team alpha',
    'ip' => '10.0.0.10',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => 10,
]);
$server->settings->update([
    'is_reachable' => false,
    'is_usable' => false,
]);

// A swarm manager, so a swarm destination can be created without the remote
// network check.
$swarm = Server::forceCreate([
    'id' => 11,
    'uuid' => 'a13-server-swarm',
    'name' => 'Swarm Server',
    'description' => 'Swarm server of team alpha',
    'ip' => '10.0.0.11',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => 10,
]);
$swarm->settings->update([
    'is_swarm_manager' => true,
    'is_reachable' => false,
    'is_usable' => false,
]);
SwarmDocker::forceCreate([
    'id' => 30,
    'uuid' => 'a13-swarm-alpha',
    'name' => 'Alpha Swarm',
    'network' => 'a13-swarm-alpha-net',
    'server_id' => 11,
]);

Server::forceCreate([
    'id' => 20,
    'uuid' => 'a13-server-beta',
    'name' => 'Beta Server',
    'description' => 'Server of team beta',
    'ip' => '10.0.0.20',
    'port' => 22,
    'user' => 'root',
    'team_id' => 20,
    'private_key_id' => 20,
]);

$destination = $server->standaloneDockers()->firstOrFail();
$destination->forceFill([
    'uuid' => 'a13-destination-alpha',
    'name' => 'Alpha Destination',
    'network' => 'a13-alpha-net',
])->save();

$betaDestination = Server::findOrFail(20)->standaloneDockers()->firstOrFail();
$betaDestination->forceFill([
    'uuid' => 'a13-destination-beta',
    'name' => 'Beta Destination',
    'network' => 'a13-beta-net',
])->save();

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a13-project',
    'team_id' => 10,
    'name' => 'Alpha Project',
    'description' => 'Project of team alpha',
]);
$environment = $project->environments()->firstOrFail();

Application::forceCreate([
    'id' => 10,
    'uuid' => 'a13-application',
    'name' => 'Alpha Application',
    'description' => 'Application of team alpha',
    'environment_id' => $environment->id,
    'destination_type' => $destination->getMorphClass(),
    'destination_id' => $destination->id,
    'git_repository' => 'https://example.com/example/alpha-application.git',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'fqdn' => 'https://alpha.example.com',
    'status' => 'running:healthy',
    'manual_webhook_secret_github' => 'a13-webhook-secret-github',
    'manual_webhook_secret_gitlab' => 'a13-webhook-secret-gitlab',
    'manual_webhook_secret_bitbucket' => 'a13-webhook-secret-bitbucket',
    'manual_webhook_secret_gitea' => 'a13-webhook-secret-gitea',
]);
$destination->refresh();

Service::forceCreate([
    'id' => 10,
    'uuid' => 'a13-service',
    'name' => 'Alpha Service',
    'description' => 'Service of team alpha',
    'environment_id' => $environment->id,
    'server_id' => $server->id,
    'destination_type' => $destination->getMorphClass(),
    'destination_id' => $destination->id,
    'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
    'docker_compose' => "services:\n  web:\n    image: nginx:alpine\n",
    'service_type' => 'compose',
]);

ServiceApplication::forceCreate([
    'id' => 10,
    'uuid' => 'a13-service-application',
    'name' => 'web',
    'human_name' => 'Web',
    'description' => 'Web container of the service',
    'fqdn' => 'https://web.example.com',
    'status' => 'running:healthy',
    'service_id' => 10,
    'image' => 'nginx:alpine',
]);

ServiceDatabase::forceCreate([
    'id' => 10,
    'uuid' => 'a13-service-database',
    'name' => 'cache',
    'human_name' => 'Cache',
    'description' => 'Redis of the service',
    'status' => 'running:healthy',
    'service_id' => 10,
    'image' => 'redis:7-alpine',
    'custom_type' => 'redis',
]);

StandalonePostgresql::forceCreate([
    'id' => 10,
    'uuid' => 'a13-postgresql',
    'name' => 'Alpha PostgreSQL',
    'description' => 'Database of team alpha',
    'environment_id' => $environment->id,
    'destination_type' => $destination->getMorphClass(),
    'destination_id' => $destination->id,
    'postgres_user' => 'alpha_user',
    'postgres_password' => 'alpha-password',
    'postgres_db' => 'alpha_db',
    'status' => 'running:healthy',
    'image' => 'postgres:16-alpine',
    'is_public' => false,
]);

StandaloneMysql::forceCreate([
    'id' => 10,
    'uuid' => 'a13-mysql',
    'name' => 'Alpha MySQL',
    'description' => 'MySQL of team alpha',
    'environment_id' => $environment->id,
    'destination_type' => $destination->getMorphClass(),
    'destination_id' => $destination->id,
    'mysql_user' => 'alpha_user',
    'mysql_password' => 'alpha-password',
    'mysql_database' => 'alpha_db',
    'mysql_root_password' => 'alpha-root-password',
    'status' => 'running:healthy',
    'image' => 'mysql:8',
    'is_public' => false,
]);

Tag::forceCreate([
    'id' => 10,
    'uuid' => 'a13-tag-backend',
    'name' => 'backend',
    'team_id' => 10,
]);
Tag::forceCreate([
    'id' => 11,
    'uuid' => 'a13-tag-frontend',
    'name' => 'frontend',
    'team_id' => 10,
]);
Tag::forceCreate([
    'id' => 12,
    'uuid' => 'a13-tag-delete',
    'name' => 'delete-me',
    'team_id' => 10,
]);
Tag::forceCreate([
    'id' => 20,
    'uuid' => 'a13-tag-beta',
    'name' => 'beta',
    'team_id' => 20,
]);

DB::table('taggables')->insert([
    'tag_id' => 10,
    'taggable_id' => 10,
    'taggable_type' => Application::class,
]);

foreach ([
    'teams', 'users', 'team_user', 'private_keys', 'servers', 'server_settings',
    'standalone_dockers', 'swarm_dockers', 'projects', 'environments', 'applications',
    'services', 'service_applications', 'service_databases', 'standalone_postgresqls', 'standalone_mysqls', 'tags', 'instance_settings',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'server' => 'a13-server-alpha',
        'swarm_server' => 'a13-server-swarm',
        'other_server' => 'a13-server-beta',
        'destination' => 'a13-destination-alpha',
        'swarm_destination' => 'a13-swarm-alpha',
        'other_destination' => 'a13-destination-beta',
        'tag' => 'a13-tag-backend',
        'delete_tag' => 'a13-tag-delete',
        'other_tag' => 'a13-tag-beta',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a13-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a13-write-secret-00000000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a13-delete-secret-000000000000000000000'),
        'member_write' => apiFixtureToken(4, 11, '10', ['write'], 'a13-member-write-secret-00000000000000000'),
        'member_delete' => apiFixtureToken(5, 11, '10', ['delete'], 'a13-member-delete-secret-0000000000000'),
        'sensitive' => apiFixtureToken(6, 10, '10', ['read', 'read:sensitive'], 'a13-sensitive-secret-000000000000000000'),
        'other_read' => apiFixtureToken(7, 20, '20', ['read'], 'a13-other-read-secret-000000000000000000'),
    ],
];

/**
 * A fixed PEM key, so the seed writes no generated secret.
 */
function a13PrivateKeyPem(): string
{
    return <<<'KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevAAAAJi/QySHv0Mk
hwAAAAtzc2gtZWQyNTUxOQAAACBbhpqHhqv6aI67Mj9abM3DVbmcfYhZAhC7ca4d9UCevA
AAAECBQw4jg1WRT2IGHMncCiZhURCts2s24HoDS0thHnnRKVuGmoeGq/pojrsyP1pszcNV
uZx9iFkCELtxrh31QJ68AAAAEXNhaWxANzZmZjY2ZDJlMmRkAQIDBA==
-----END OPENSSH PRIVATE KEY-----
KEY;
}
