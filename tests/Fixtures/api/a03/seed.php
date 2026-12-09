<?php

/**
 * Seed of the servers area (task A-03).
 *
 * Team 10 owns a reachable-looking server with one application, an SSH target
 * for the host key checks, and an archive of a server that another Coolify
 * instance manages. Team 20 owns a server that team 10 must not see. Fixed ids
 * and fixed values keep the recorded cases stable between runs.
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
    'name' => 'Team A',
    'personal_team' => false,
    'show_boarding' => false,
]);
Team::forceCreate([
    'id' => 20,
    'name' => 'Team B',
    'personal_team' => false,
    'show_boarding' => false,
]);

User::forceCreate([
    'id' => 10,
    'name' => 'Owner A',
    'email' => 'owner-a@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
User::forceCreate([
    'id' => 20,
    'name' => 'Owner B',
    'email' => 'owner-b@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);

foreach ([[10, 10, 'owner'], [20, 20, 'owner']] as [$teamId, $userId, $role]) {
    DB::table('team_user')->insert([
        'team_id' => $teamId,
        'user_id' => $userId,
        'role' => $role,
        'created_at' => now(),
        'updated_at' => now(),
    ]);
}

$privateKey = PrivateKey::forceCreate([
    'id' => 10,
    'uuid' => 'a03-key-a',
    'team_id' => 10,
    'name' => 'Key A',
    'description' => 'Server key of team A',
    'private_key' => a03PrivateKeyPem(),
]);

PrivateKey::forceCreate([
    'id' => 20,
    'uuid' => 'a03-key-b',
    'team_id' => 20,
    'name' => 'Key B',
    'description' => 'Server key of team B',
    'private_key' => a03PrivateKeyPem(),
]);

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a03-server-a',
    'name' => 'Server A',
    'description' => 'Main server of team A',
    'ip' => '10.0.0.10',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => $privateKey->id,
]);
$server->proxy = [
    'type' => 'TRAEFIK',
    'status' => 'exited',
    'redirect_enabled' => false,
    'last_saved_proxy_configuration' => 'http: routers: {}',
];
$server->save();
$server->settings->update([
    'is_reachable' => true,
    'is_usable' => true,
    'server_role' => 'both',
]);

// The SSH target of the host key checks refuses connections at once, so the
// connection check job records a failure without waiting for a timeout.
$sshTarget = Server::forceCreate([
    'id' => 11,
    'uuid' => 'a03-server-ssh',
    'name' => 'SSH Target',
    'description' => 'Server for the host key and validation checks',
    'ip' => '127.0.0.1',
    'port' => 1,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => $privateKey->id,
]);
$sshTarget->settings->update([
    'server_role' => 'both',
]);

// The archive of a server that another Coolify instance manages now.
$archive = Server::forceCreate([
    'id' => 12,
    'uuid' => 'a03-server-archive',
    'name' => 'Transferred Server',
    'description' => 'Archive of a transferred server',
    'ip' => '10.0.0.12',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => $privateKey->id,
]);
$archive->server_metadata = ['transfer' => ['status' => 'transferred']];
$archive->save();
$archive->settings->update([
    'server_role' => 'both',
]);

Server::forceCreate([
    'id' => 20,
    'uuid' => 'a03-server-other',
    'name' => 'Server B',
    'description' => 'Server of team B',
    'ip' => '10.0.0.20',
    'port' => 22,
    'user' => 'root',
    'team_id' => 20,
    'private_key_id' => 20,
]);

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a03-project',
    'team_id' => 10,
    'name' => 'Project A',
    'description' => 'Project of team A',
]);

$environment = $project->environments()->firstOrFail();

$destination = $server->standaloneDockers()->first();

$application = Application::forceCreate([
    'id' => 10,
    'uuid' => 'a03-application',
    'name' => 'Application A',
    'description' => 'Application of server A',
    'environment_id' => $environment->id,
    'destination_type' => $destination->getMorphClass(),
    'destination_id' => $destination->id,
    'git_repository' => 'https://example.com/example/application-a.git',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'fqdn' => 'https://app.example.com:8443,https://www.app.example.com',
    'status' => 'running:healthy',
]);

foreach ([
    'teams', 'users', 'team_user', 'private_keys', 'servers', 'server_settings',
    'standalone_dockers', 'projects', 'environments', 'applications', 'instance_settings',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'server' => 'a03-server-a',
        'ssh_server' => 'a03-server-ssh',
        'archive' => 'a03-server-archive',
        'other_server' => 'a03-server-other',
        'application' => 'a03-application',
    ],
    'keys' => [
        'uuid' => 'a03-key-a',
        'public' => $privateKey->public_key,
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a03-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a03-write-secret-00000000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a03-delete-secret-0000000000000000000000'),
    ],
];

/**
 * A fixed, valid ed25519 private key. Its public key is the one the host key
 * cases send back.
 */
function a03PrivateKeyPem(): string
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
