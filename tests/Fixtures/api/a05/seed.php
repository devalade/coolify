<?php

/**
 * Seed of the Sentinel and server settings area (task A-05): the Sentinel
 * settings, the Sentinel push endpoint, the Cloudflare tunnel flag, and the
 * image scanning settings.
 *
 * Team 10 owns every server the cases use; team 20 owns one server that team 10
 * must not see. Each server is not functional on purpose, so no case opens an
 * SSH connection: the endpoints take their database-only paths and the image
 * scanner preparation fails at its first connection.
 *
 * `is_sentinel_enabled` is the stored column only. It stays false so a settings
 * save does not dispatch a Sentinel restart; the API reports the computed
 * Server::isSentinelEnabled() instead.
 *
 * The scanner state fields of the image scanning response come from the cache
 * that PrepareImageScannerJob fills. They are normalized in normalize.json: with
 * a synchronous queue the recorder sees the failure of the job, and a replay
 * that enqueues the job sees the state it set before the dispatch.
 *
 * @var string $database
 */

declare(strict_types=1);

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\ServerSetting;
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
    'id' => 11,
    'name' => 'Member A',
    'email' => 'member-a@example.com',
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

foreach ([[10, 10, 'owner'], [10, 11, 'member'], [20, 20, 'owner']] as [$teamId, $userId, $role]) {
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
    'uuid' => 'a05-key-a',
    'team_id' => 10,
    'name' => 'Key A',
    'description' => 'Server key of team A',
    'private_key' => a05PrivateKeyPem(),
]);

PrivateKey::forceCreate([
    'id' => 20,
    'uuid' => 'a05-key-b',
    'team_id' => 20,
    'name' => 'Key B',
    'description' => 'Server key of team B',
    'private_key' => a05PrivateKeyPem(),
]);

/**
 * Creates one server with its settings, without running the Sentinel restart
 * observer.
 *
 * @param  array<string, mixed>  $settings
 */
$a05Server = static function (int $id, string $uuid, string $name, int $teamId, string $ip, array $settings, ?int $privateKeyId = null, ?array $metadata = null) use ($privateKey): Server {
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
    $server->settings->forceFill(['is_sentinel_enabled' => false] + $settings)->saveQuietly();

    return $server;
};

// The Sentinel settings and the image scanning limits.
$a05Server(10, 'a05-server-a', 'Sentinel Server', 10, '10.0.0.10', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
    'is_metrics_enabled' => false,
    'is_sentinel_debug_enabled' => false,
    'sentinel_metrics_refresh_rate_seconds' => 15,
    'sentinel_metrics_history_days' => 7,
    'sentinel_push_interval_seconds' => 60,
    'sentinel_custom_url' => 'https://sentinel.example.com',
    'traffic_topn' => 50,
    'traffic_sample_threshold' => 0,
    'traffic_retention_1h_days' => 30,
    'traffic_retention_1d_days' => 395,
    'is_geoip_enabled' => true,
    'geoip_refresh_days' => 30,
    'geoip_maxmind_license_key' => 'a05-geoip-key',
    'traffic_ip_mode' => 'full',
]);

// The Sentinel push. It must be functional so a push reaches the payload check.
$a05Server(11, 'a05-server-push', 'Push Server', 10, '127.0.0.1', [
    'is_reachable' => true,
    'is_usable' => true,
    'server_role' => 'both',
], null, ['memory_bytes' => 8589934592, 'cpus' => 4]);

// The Cloudflare tunnel, with a previous IP to restore on disable.
$cloudflareServer = $a05Server(12, 'a05-server-cf', 'Tunnel Server', 10, '10.0.0.12', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
    'is_cloudflare_tunnel' => false,
]);
$cloudflareServer->forceFill(['ip_previous' => '10.0.0.112'])->saveQuietly();

// The localhost server, which cannot use a Cloudflare tunnel.
$a05Server(13, 'a05-server-local', 'Local Server', 10, 'host.docker.internal', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
]);

// The image scanner, which is turned on and off.
$a05Server(14, 'a05-server-scan', 'Scan Server', 10, '127.0.0.1', [
    'is_reachable' => true,
    'is_usable' => true,
    'server_role' => 'both',
    'is_image_scan_enabled' => false,
    'image_scan_memory_mb' => 1024,
    'image_scan_syft_timeout' => 600,
    'image_scan_grype_timeout' => 600,
    'image_scan_cpus' => 1.0,
], null, ['memory_bytes' => 8589934592, 'cpus' => 4]);

// A server that another Coolify instance manages, which refuses image scanning.
$a05Server(15, 'a05-server-transferred', 'Transferred Server', 10, '10.0.0.15', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
], null, ['transfer' => ['status' => 'transferred']]);

// A tunnel that is disabled again without a previous IP.
$a05Server(16, 'a05-server-cf-noprev', 'Tunnel Server 2', 10, '10.0.0.16', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
    'is_cloudflare_tunnel' => true,
]);

// The server of team 20.
$a05Server(20, 'a05-server-other', 'Server B', 20, '10.0.0.20', [
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
], 20);

// The Sentinel token of a server is the inner Laravel envelope that
// ServerSetting::generateSentinelToken() stores. A fixed envelope (same APP_KEY)
// lets the recorded push token match the row that the replay seeds again.
$sentinelToken = a05SentinelEnvelope('push');
foreach ([10 => a05SentinelEnvelope('not_functional'), 11 => $sentinelToken] as $serverId => $token) {
    ServerSetting::query()->where('server_id', $serverId)->firstOrFail()
        ->forceFill(['sentinel_token' => $token])
        ->saveQuietly();
}

foreach ([
    'teams', 'users', 'team_user', 'private_keys', 'servers', 'server_settings',
    'instance_settings',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'server' => 'a05-server-a',
        'push_server' => 'a05-server-push',
        'cloudflare_server' => 'a05-server-cf',
        'local_server' => 'a05-server-local',
        'scan_server' => 'a05-server-scan',
        'transferred_server' => 'a05-server-transferred',
        'cloudflare_noprev_server' => 'a05-server-cf-noprev',
        'other_server' => 'a05-server-other',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a05-read-secret-0000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a05-write-secret-000000000000000000000000'),
        'deploy' => apiFixtureToken(3, 10, '10', ['deploy'], 'a05-deploy-secret-00000000000000000000000'),
        'write_deploy' => apiFixtureToken(4, 10, '10', ['write', 'deploy'], 'a05-write-deploy-secret-00000000000000000'),
        'sensitive' => apiFixtureToken(5, 10, '10', ['read', 'read:sensitive'], 'a05-sensitive-secret-0000000000000000'),
        'member_read' => apiFixtureToken(6, 11, '10', ['read'], 'a05-member-secret-00000000000000000000000'),
        'write_deploy_sensitive' => apiFixtureToken(7, 10, '10', ['write', 'deploy', 'read:sensitive'], 'a05-write-sensitive-secret-000000000000'),
    ],
    'sentinel' => [
        'token' => $sentinelToken,
        // A valid envelope that names the functional server, with a value that
        // differs from its stored token.
        'mismatch_token' => a05SentinelEnvelope('mismatch'),
        // The token of the server that is marked unreachable.
        'not_functional_token' => a05SentinelEnvelope('not_functional'),
        // A valid envelope that names a server the seed does not create.
        'unknown_server_token' => a05SentinelEnvelope('missing'),
    ],
];

/**
 * A fixed Sentinel token: the Laravel envelope of the serialized JSON payload.
 * Same bytes on every run, so the recorded header matches the seeded row.
 */
function a05SentinelEnvelope(string $name): string
{
    return match ($name) {
        'push' => 'eyJpdiI6IjQzTWpzK1NmdGUwU3BsWUpNVjRXV1E9PSIsInZhbHVlIjoicFNJT0ZzTU43L1VxZWx3ekw1bUNkcmFKYmx1OXlkenZ3R21sMytzZU9pZE4xTm1FN0lDQk1tOU1aNmRzcWVIUSIsIm1hYyI6ImViYTA4Mjk3ZTljNWZjZjE3NWM3MDkzYjEyNDRmMDgzNjcxNzIwODBhYjY3M2Q2NjQ5MTI4ZTc4MTQzMzllZmYiLCJ0YWciOiIifQ==',
        'not_functional' => 'eyJpdiI6Ik9pWVlrNU5mTXV5UFdpMVNJRmNCTWc9PSIsInZhbHVlIjoiMTNUYTVTSk5WV2MvTHNnM3BNa1pkaWQ5djd5RzIwQnc2R1AvYlpYdW9yTmNJUnR4VG84ZDh4dkMrbkREbWF6ViIsIm1hYyI6IjhkNmIwNjc2MWViNWY2MjA4ZGZhZGNmMzc5NDM3MzA5ZWM3N2VlNDI1OTM4NjgyN2I0YTNjYzFiMmUyMWVjYWUiLCJ0YWciOiIifQ==',
        'mismatch' => 'eyJpdiI6Im1jUlpwQ05rdk1LMDh3S1lEeWc5R2c9PSIsInZhbHVlIjoiMmVUUGhSQXZuVFNZeTlmS0tVMTVaNUNHVHBRTFJXaElCRzdueUExQS9wQzdCdW41ajFRMDFwYUx6d0NNSVVwNSIsIm1hYyI6IjNkNjhkNGE1ZTQ2OWNlZWE4NWYxZjE1ODEyZjE3MjA1OTM5NzJjZTg5N2YxNWFkYTNlYTUxNjVkZmFhMGYxMGYiLCJ0YWciOiIifQ==',
        'missing' => 'eyJpdiI6Im5qN2FQMmZrODVmSFNHVmI5bkZsV0E9PSIsInZhbHVlIjoiY0FuUFF0M1BHUmlHL092UWE2NXN2aWNRaWVQeTZSN3FjQUVVVkJMdmpFN2pKRjFQMlFVb0VPOXgyYVdjRncxRCIsIm1hYyI6ImFmY2Q3MTczMTIxODE5NGRkMzIyNjU0NjhhNmFiMTJjNjQ2NzM2YTRlNjYyZjc2ZWIxNTU2YjY3ODU5MmJmMGMiLCJ0YWciOiIifQ==',
        default => throw new RuntimeException("a05SentinelEnvelope has no envelope for {$name}."),
    };
}

/**
 * A fixed, valid ed25519 private key. No case uses it: the servers are not
 * reachable, so the seed only needs a well-formed key.
 */
function a05PrivateKeyPem(): string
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
