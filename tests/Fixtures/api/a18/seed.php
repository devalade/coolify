<?php

/**
 * Seed of the cloud provider area (task A-18).
 *
 * Two teams hold provider tokens, cloud-init scripts, and a private key. Team
 * Alpha owns a token that a server still uses, and a token and a script that a
 * delete case removes. Team Beta owns a token and a script that the team Alpha
 * cases must not reach. Fixed ids, fixed secrets, and fixed timestamps keep the
 * recorded cases stable between runs.
 *
 * @var mixed $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]);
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

$admin = User::forceCreate([
    'id' => 10,
    'name' => 'Jane Cooper',
    'email' => 'jane@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
$admin->teams()->syncWithoutDetaching([10 => ['role' => 'admin']]);

$member = User::forceCreate([
    'id' => 11,
    'name' => 'Alex Doe',
    'email' => 'alex.doe@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
$member->teams()->syncWithoutDetaching([10 => ['role' => 'member']]);

$other = User::forceCreate([
    'id' => 20,
    'name' => 'Sam Lee',
    'email' => 'sam@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);
$other->teams()->syncWithoutDetaching([20 => ['role' => 'admin']]);

// The private key of the team. The fixture key is a generated test key, and
// only its public half is ever read by the cases.
$privateKey = <<<'PEM'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACBvpxamK53riv1fZfWXj8MJ9NvHVDPGaKvyCbM2jujwMQAAAIg5KVcsOSlX
LAAAAAtzc2gtZWQyNTUxOQAAACBvpxamK53riv1fZfWXj8MJ9NvHVDPGaKvyCbM2jujwMQ
AAAEDjs0wTh0/UDEM36zyl/xFVQ4QeGGj0slP3SRVZqgZi22+nFqYrneuK/V9l9ZePwwn0
28dUM8Zoq/IJszaO6PAxAAAAAAECAwQF
-----END OPENSSH PRIVATE KEY-----
PEM;

DB::table('private_keys')->insert([
    'id' => 300,
    'uuid' => 'a18-key-alpha',
    'name' => 'Alpha Key',
    'description' => null,
    'private_key' => encrypt($privateKey),
    'is_git_related' => false,
    'team_id' => 10,
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
    'fingerprint' => null,
]);

$providerTokens = [
    ['id' => 100, 'uuid' => 'a18-hetzner-alpha', 'provider' => 'hetzner', 'token' => 'hetzner-token-alpha', 'name' => 'Hetzner Alpha', 'team_id' => 10],
    ['id' => 101, 'uuid' => 'a18-do-alpha', 'provider' => 'digitalocean', 'token' => 'do-token-alpha', 'name' => 'DO Alpha', 'team_id' => 10],
    ['id' => 102, 'uuid' => 'a18-vultr-alpha', 'provider' => 'vultr', 'token' => 'vultr-token-alpha', 'name' => 'Vultr Alpha', 'team_id' => 10],
    ['id' => 103, 'uuid' => 'a18-hostinger-alpha', 'provider' => 'hostinger', 'token' => 'hostinger-token-alpha', 'name' => 'Hostinger Alpha', 'team_id' => 10],
    ['id' => 104, 'uuid' => 'a18-delete-token', 'provider' => 'hetzner', 'token' => 'delete-token-alpha', 'name' => 'Delete Me', 'team_id' => 10],
    ['id' => 105, 'uuid' => 'a18-used-token', 'provider' => 'digitalocean', 'token' => 'used-token-alpha', 'name' => 'Used Token', 'team_id' => 10],
    ['id' => 110, 'uuid' => 'a18-hetzner-beta', 'provider' => 'hetzner', 'token' => 'hetzner-token-beta', 'name' => 'Hetzner Beta', 'team_id' => 20],
];
foreach ($providerTokens as $providerToken) {
    CloudProviderToken::forceCreate($providerToken);
}

CloudInitScript::forceCreate([
    'id' => 200,
    'uuid' => 'a18-init-alpha',
    'team_id' => 10,
    'name' => 'Alpha Init',
    'script' => "#cloud-config\npackages:\n  - curl\n",
    'created_at' => '2026-01-01 00:00:00',
    'updated_at' => '2026-01-01 00:00:00',
]);

CloudInitScript::forceCreate([
    'id' => 201,
    'uuid' => 'a18-init-delete',
    'team_id' => 10,
    'name' => 'Delete Me',
    'script' => "#!/bin/bash\necho hello\n",
    'created_at' => '2026-01-02 00:00:00',
    'updated_at' => '2026-01-02 00:00:00',
]);

CloudInitScript::forceCreate([
    'id' => 210,
    'uuid' => 'a18-init-beta',
    'team_id' => 20,
    'name' => 'Beta Init',
    'script' => "#!/bin/bash\necho beta\n",
    'created_at' => '2026-01-03 00:00:00',
    'updated_at' => '2026-01-03 00:00:00',
]);

// A server still uses token 105, so deleting that token is refused. The model
// events are skipped because the cases never read the hooks of this server.
Server::withoutEvents(static function (): void {
    Server::forceCreate([
        'id' => 400,
        'uuid' => 'a18-server',
        'name' => 'Alpha Server',
        'ip' => '10.0.0.10',
        'user' => 'root',
        'port' => 22,
        'team_id' => 10,
        'private_key_id' => 300,
        'cloud_provider_token_id' => 105,
        'digitalocean_droplet_id' => 900,
    ]);
});

foreach ([
    'teams', 'users', 'team_user', 'personal_access_tokens', 'private_keys',
    'cloud_provider_tokens', 'cloud_init_scripts', 'servers',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'hetzner_token' => 'a18-hetzner-alpha',
        'do_token' => 'a18-do-alpha',
        'vultr_token' => 'a18-vultr-alpha',
        'hostinger_token' => 'a18-hostinger-alpha',
        'delete_token' => 'a18-delete-token',
        'used_token' => 'a18-used-token',
        'other_token' => 'a18-hetzner-beta',
        'init_script' => 'a18-init-alpha',
        'delete_script' => 'a18-init-delete',
        'other_script' => 'a18-init-beta',
        'private_key' => 'a18-key-alpha',
        'server' => 'a18-server',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a18-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a18-write-secret-00000000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a18-delete-secret-000000000000000000000'),
        'member_read' => apiFixtureToken(4, 11, '10', ['read'], 'a18-member-read-secret-00000000000000000'),
        'member_write' => apiFixtureToken(5, 11, '10', ['write'], 'a18-member-write-secret-0000000000000000'),
        'member_delete' => apiFixtureToken(6, 11, '10', ['delete'], 'a18-member-delete-secret-000000000000000'),
        'other_read' => apiFixtureToken(7, 20, '20', ['read'], 'a18-other-read-secret-00000000000000000'),
        'sensitive_read' => apiFixtureToken(8, 10, '10', ['read', 'read:sensitive'], 'a18-sensitive-read-secret-00000000000'),
        'deploy' => apiFixtureToken(9, 10, '10', ['read', 'write', 'deploy'], 'a18-deploy-secret-000000000000000000000'),
    ],
];
