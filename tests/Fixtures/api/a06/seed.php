<?php

/**
 * Seed of the server transfer area (task A-06): the migrate, status, import
 * check, import, and transfer-complete endpoints of ServerTransferController.
 *
 * Team 10 owns every server the cases use; team 20 owns one server that team 10
 * must not see. None of the servers is reachable, so a case never opens an SSH
 * connection except where the endpoint probes a TCP port on purpose: that probe
 * targets the Postgres server of the harness, which is the one address that is
 * always listening.
 *
 * The import cases need a bundle from a server that this instance does not have
 * any more, because an import refuses a UUID or an SSH endpoint that is already
 * in use. The seed exports a bundle, pins its exported_at and export_id so the
 * recorded body stays the same, writes it next to this file, and deletes the
 * source server. Both the recorder and the Go replayer run this script, so the
 * file is written by the stack under test and not by hand.
 *
 * @var string $database
 */

declare(strict_types=1);

use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\Team;
use App\Models\User;
use App\Services\ServerTransfer\ServerTransferExporter;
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
    'id' => 11,
    'name' => 'Member A',
    'email' => 'member-a@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
User::forceCreate([
    'id' => 12,
    'name' => 'Admin A',
    'email' => 'admin-a@example.com',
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

foreach ([[10, 10, 'owner'], [10, 11, 'member'], [10, 12, 'admin'], [20, 20, 'owner']] as [$teamId, $userId, $role]) {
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
    'uuid' => 'a06-key-a',
    'team_id' => 10,
    'name' => 'Key A',
    'description' => 'Server key of team A',
    'private_key' => a06PrivateKeyPem(),
]);

PrivateKey::forceCreate([
    'id' => 20,
    'uuid' => 'a06-key-b',
    'team_id' => 20,
    'name' => 'Key B',
    'description' => 'Server key of team B',
    'private_key' => a06PrivateKeyPem(),
]);

/**
 * Creates one server with its settings, without running a Sentinel restart
 * observer.
 *
 * @param  array<string, mixed>  $settings
 * @param  array<string, mixed>|null  $metadata
 */
$a06Server = static function (int $id, string $uuid, string $name, int $teamId, string $ip, array $settings, ?int $privateKeyId = null, ?array $metadata = null) use ($privateKey): Server {
    $server = Server::forceCreate([
        'id' => $id,
        'uuid' => $uuid,
        'name' => $name,
        'description' => $name,
        'ip' => $ip,
        'port' => 22,
        'user' => 'root',
        'team_id' => $teamId,
        'private_key_id' => $privateKeyId ?? $privateKey->id,
        'server_metadata' => $metadata,
    ]);
    $server->settings->forceFill($settings)->saveQuietly();

    return $server;
};

// A server that was imported here: the status endpoint reports its transfer
// state, and a member sees the state without the log and the error.
$a06Server(10, 'a06-server-status', 'Status Server', 10, '10.0.0.10', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
], null, [
    'transfer' => [
        'status' => 'imported',
        'export_id' => 'a06-export-status',
        'imported_at' => '2026-12-01T10:00:00+00:00',
        'adopt_mode' => true,
        // The status endpoint reports only the six documented keys.
        'source_instance_url' => 'https://source.example.com',
        'finish' => ['status' => 'open'],
    ],
    'migration' => [
        'status' => 'running',
        'target_url' => 'https://target.example.com',
        'started_at' => '2026-12-01T11:00:00+00:00',
        'log' => [
            ['at' => '2026-12-01T11:00:00+00:00', 'level' => 'info', 'message' => 'Running checks before the transfer.'],
        ],
        'error' => 'one check failed',
    ],
]);

// A server that still has to be marked as transferred.
$a06Server(11, 'a06-server-complete', 'Complete Server', 10, '10.0.0.11', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
    'is_sentinel_enabled' => true,
], null, [
    'transfer' => [
        'status' => 'claimed',
        'export_id' => 'a06-export-complete',
        'claimed_at' => '2026-12-01T09:00:00+00:00',
    ],
]);

// A server that a failed migrate targets, and that a server of another team
// answers 404 for.
$a06Server(12, 'a06-server-migrate', 'Migrate Server', 10, '10.0.0.12', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
]);

// A server without transfer metadata.
$a06Server(13, 'a06-server-plain', 'Plain Server', 10, '10.0.0.13', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
]);

// The source of the import bundle. It is deleted below, after the export.
$a06Server(14, 'a06-import-server', 'Import Server', 10, '10.0.0.30', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
]);

// A system-wide GitHub App that a check request can name, and one that it
// names but that this instance does not have.
GithubApp::forceCreate([
    'id' => 10,
    'uuid' => 'a06-system-gh',
    'name' => 'System GitHub App',
    'api_url' => 'https://api.github.com',
    'html_url' => 'https://github.com',
    'is_system_wide' => true,
    'team_id' => 10,
]);

// The server of team 20.
$a06Server(20, 'a06-server-other', 'Server B', 20, '10.0.0.20', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
], 20);

// The endpoints probe the SSH port of the server they would import. The
// harness Postgres is listening on the address the replay also uses, so the
// probe has the same answer in both stacks.
$databaseUrl = (string) (getenv('DATABASE_URL') ?: 'postgres://postgres:pg@127.0.0.1:55432/coolify');
$databaseParts = parse_url($databaseUrl) ?: [];
$probeIp = (string) ($databaseParts['host'] ?? '127.0.0.1');
$probePort = (int) ($databaseParts['port'] ?? 5432);

// A closed port of the same host, for the check that fails.
$closedPort = 65222;

$source = Server::query()->findOrFail(14);
// The default destination gets a random uuid; the recorded bundle must not.
$source->standaloneDockers()->first()?->forceFill(['uuid' => 'a06-destination'])->saveQuietly();
$bundle = app(ServerTransferExporter::class)->export($source);
$bundle['exported_at'] = '2026-12-01T08:00:00+00:00';
$bundle['export_id'] = 'a06-export';
$encodedBundle = json_encode($bundle, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES);
if ($encodedBundle === false) {
    throw new RuntimeException('Cannot encode the transfer bundle: '.json_last_error_msg());
}
file_put_contents(__DIR__.'/bundle.json', $encodedBundle."\n");

// The bundle must not collide with a row of this instance.
ServerSetting::query()->where('server_id', $source->id)->delete();
$source->forceDelete();

foreach ([
    'teams', 'users', 'team_user', 'private_keys', 'servers', 'server_settings',
    'instance_settings', 'github_apps',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'status_server' => 'a06-server-status',
        'complete_server' => 'a06-server-complete',
        'migrate_server' => 'a06-server-migrate',
        'plain_server' => 'a06-server-plain',
        'import_server' => 'a06-import-server',
        'other_server' => 'a06-server-other',
    ],
    'bundle' => [
        'schema_version' => $bundle['schema_version'],
        'export_id' => $bundle['export_id'],
    ],
    'probe' => [
        'ip' => $probeIp,
        'port' => (string) $probePort,
        'closed_port' => (string) $closedPort,
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a06-read-secret-0000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a06-write-secret-000000000000000000000000'),
        'sensitive' => apiFixtureToken(3, 10, '10', ['read', 'read:sensitive'], 'a06-sensitive-secret-0000000000000000'),
        'write_sensitive' => apiFixtureToken(4, 10, '10', ['write', 'read:sensitive'], 'a06-write-sensitive-secret-00000000'),
        'write_deploy' => apiFixtureToken(5, 10, '10', ['write', 'deploy'], 'a06-write-deploy-secret-00000000000'),
        'member_sensitive' => apiFixtureToken(6, 11, '10', ['read', 'read:sensitive'], 'a06-member-sensitive-secret-000000'),
        'member_write_deploy' => apiFixtureToken(7, 11, '10', ['write', 'deploy'], 'a06-member-write-deploy-secret-000'),
        'member_write' => apiFixtureToken(8, 11, '10', ['write'], 'a06-member-write-secret-0000000000000'),
        'other_read' => apiFixtureToken(9, 20, '20', ['read'], 'a06-other-read-secret-000000000000000000'),
        'other_write_deploy' => apiFixtureToken(10, 20, '20', ['write', 'deploy'], 'a06-other-write-deploy-secret-0000'),
        'member_read' => apiFixtureToken(11, 11, '10', ['read'], 'a06-member-read-secret-00000000000000'),
        'admin_write_sensitive' => apiFixtureToken(12, 12, '10', ['write', 'read:sensitive'], 'a06-admin-write-sensitive-secret-0000'),
    ],
];

/**
 * A fixed, valid ed25519 private key. No case opens an SSH connection, so the
 * seed only needs a well-formed key.
 */
function a06PrivateKeyPem(): string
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
