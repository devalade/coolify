<?php

/**
 * Seed of the server subsystem area (task A-04): proxy, Docker cleanup,
 * Docker registries, and log drains.
 *
 * Team 10 owns two servers that are deliberately not functional, so no case
 * opens an SSH connection: the proxy, cleanup, and log drain endpoints then
 * take their database-only paths, and the registry endpoints answer their
 * "not reachable" branch. Team 20 owns a server that team 10 must not see.
 * Fixed ids and fixed values keep the recorded cases stable between runs.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\DockerCleanupExecution;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandalonePostgresql;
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
    'uuid' => 'a04-key-a',
    'team_id' => 10,
    'name' => 'Key A',
    'description' => 'Server key of team A',
    'private_key' => a04PrivateKeyPem(),
]);

PrivateKey::forceCreate([
    'id' => 20,
    'uuid' => 'a04-key-b',
    'team_id' => 20,
    'name' => 'Key B',
    'description' => 'Server key of team B',
    'private_key' => a04PrivateKeyPem(),
]);

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'a04-server-a',
    'name' => 'Proxy Server',
    'description' => 'Server of team A',
    'ip' => '10.0.0.10',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => $privateKey->id,
]);
$server->proxy = [
    'type' => 'TRAEFIK',
    'status' => 'running',
    'redirect_enabled' => true,
    'redirect_url' => 'https://example.com',
    'last_saved_proxy_configuration' => "services:\n  traefik:\n    image: traefik:v3.1\n",
    'last_saved_settings' => 'a04-saved-hash',
];
$server->proxy_error_page = null;
$server->save();
$server->settings->update([
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
    'generate_exact_labels' => false,
    'traefik_certificate_resolver' => 'letsencrypt',
    'docker_cleanup_frequency' => '0 2 * * *',
    'docker_cleanup_threshold' => 80,
    'force_docker_cleanup' => false,
    'delete_unused_volumes' => false,
    'delete_unused_networks' => true,
    'disable_application_image_retention' => false,
    'is_logdrain_newrelic_enabled' => false,
    'logdrain_newrelic_license_key' => 'a04-nr-key',
    'logdrain_newrelic_base_uri' => 'https://log-api.newrelic.com',
    'is_logdrain_axiom_enabled' => true,
    'logdrain_axiom_dataset_name' => 'coolify',
    'logdrain_axiom_api_key' => 'a04-axiom-key',
    'logdrain_axiom_domain' => 'us-east-1.aws.edge.axiom.co',
    'is_logdrain_custom_enabled' => false,
    'logdrain_custom_config' => "[INPUT]\n    Name forward\n",
    'logdrain_custom_config_parser' => "[PARSER]\n    Name json\n",
    'is_logdrain_cloudwatch_enabled' => false,
    'logdrain_cloudwatch_region' => 'us-east-1',
    'logdrain_cloudwatch_group' => '/coolify/a04',
    'logdrain_cloudwatch_stream_prefix' => 'a04-',
]);

// A second server, for the proxy type change that needs the deploy ability.
Server::forceCreate([
    'id' => 11,
    'uuid' => 'a04-server-none',
    'name' => 'None Proxy Server',
    'description' => 'Server whose proxy becomes none',
    'ip' => '10.0.0.11',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => $privateKey->id,
])->settings->update([
    'is_reachable' => false,
    'is_usable' => false,
    'server_role' => 'both',
]);

Server::forceCreate([
    'id' => 20,
    'uuid' => 'a04-server-other',
    'name' => 'Server B',
    'description' => 'Server of team B',
    'ip' => '10.0.0.20',
    'port' => 22,
    'user' => 'root',
    'team_id' => 20,
    'private_key_id' => 20,
])->settings->update([
    'server_role' => 'both',
]);

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a04-project',
    'team_id' => 10,
    'name' => 'Project A',
    'description' => 'Project of team A',
]);

$environment = $project->environments()->firstOrFail();
$environment->uuid = 'a04-environment';
$environment->save();

$destination = $server->standaloneDockers()->firstOrFail();
$destinationClass = $destination->getMorphClass();

Application::forceCreate([
    'id' => 10,
    'uuid' => 'a04-application',
    'name' => 'Registry App',
    'environment_id' => $environment->id,
    'destination_type' => $destinationClass,
    'destination_id' => $destination->id,
    'git_repository' => 'https://example.com/example/registry-app.git',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'docker_registry_image_name' => 'ghcr.io/example/application:1.0',
    'status' => 'running:healthy',
]);

StandalonePostgresql::forceCreate([
    'id' => 10,
    'uuid' => 'a04-database',
    'name' => 'Registry DB',
    'environment_id' => $environment->id,
    'destination_type' => $destinationClass,
    'destination_id' => $destination->id,
    'postgres_password' => 'a04-database-password',
    'image' => 'docker.io/library/postgres:16',
    'status' => 'running:healthy',
]);

$service = Service::forceCreate([
    'id' => 10,
    'uuid' => 'a04-service',
    'name' => 'Registry Service',
    'environment_id' => $environment->id,
    'server_id' => $server->id,
    'destination_type' => $destinationClass,
    'destination_id' => $destination->id,
    'docker_compose_raw' => "services:\n  api:\n    image: registry.example.com:5000/team/api:1.0\n",
]);

ServiceApplication::forceCreate([
    'id' => 10,
    'uuid' => 'a04-service-application',
    'name' => 'api',
    'service_id' => $service->id,
    'image' => 'registry.example.com:5000/team/api:1.0',
    'status' => 'running:healthy',
]);

ServiceDatabase::forceCreate([
    'id' => 10,
    'uuid' => 'a04-service-database',
    'name' => 'cache',
    'service_id' => $service->id,
    'image' => 'redis:7',
    'status' => 'running:healthy',
]);

DockerCleanupExecution::forceCreate([
    'id' => 10,
    'uuid' => 'a04-cleanup-new',
    'server_id' => $server->id,
    'status' => 'success',
    'message' => 'Docker cleanup executed successfully.',
    'finished_at' => '2026-01-02 03:05:00',
    'created_at' => '2026-01-02 03:04:00',
    'updated_at' => '2026-01-02 03:05:00',
]);
DockerCleanupExecution::forceCreate([
    'id' => 11,
    'uuid' => 'a04-cleanup-old',
    'server_id' => $server->id,
    'status' => 'failed',
    'message' => null,
    'finished_at' => null,
    'created_at' => '2026-01-01 03:04:00',
    'updated_at' => '2026-01-01 03:04:00',
]);

foreach ([
    'teams', 'users', 'team_user', 'private_keys', 'servers', 'server_settings',
    'standalone_dockers', 'projects', 'project_settings', 'environments',
    'applications', 'standalone_postgresqls', 'services', 'service_applications',
    'service_databases', 'docker_cleanup_executions', 'instance_settings',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'server' => 'a04-server-a',
        'none_server' => 'a04-server-none',
        'other_server' => 'a04-server-other',
        'project' => 'a04-project',
        'environment' => 'a04-environment',
        'application' => 'a04-application',
        'database' => 'a04-database',
        'service' => 'a04-service',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a04-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a04-write-secret-00000000000000000000000'),
        'deploy' => apiFixtureToken(3, 10, '10', ['deploy'], 'a04-deploy-secret-000000000000000000000'),
        'write_deploy' => apiFixtureToken(4, 10, '10', ['write', 'deploy'], 'a04-write-deploy-secret-0000000000000000'),
        'sensitive' => apiFixtureToken(5, 10, '10', ['read', 'read:sensitive'], 'a04-sensitive-secret-0000000000000000'),
        'delete' => apiFixtureToken(6, 10, '10', ['delete'], 'a04-delete-secret-000000000000000000000'),
    ],
];

/**
 * A fixed, valid ed25519 private key. No case uses it: the servers are not
 * reachable, so the seed only needs a well-formed key.
 */
function a04PrivateKeyPem(): string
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
