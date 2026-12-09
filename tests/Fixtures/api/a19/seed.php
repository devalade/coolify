<?php

/**
 * Seed of the DNS, integration token, audit event, and vulnerability area
 * (task A-19).
 *
 * One team owns a Cloudflare token with a zone and a managed record, a Doppler
 * token, a deletable Cloudflare token, an Infisical token, an application with
 * DNS, a quiet application (image scanning off for the app), a service, and a
 * standalone database. A second team owns the resources and tokens that the
 * cases must not reach. Audit events cover the four filters of the list.
 *
 * Image scanning is on, but no scan row exists, so the vulnerability endpoints
 * answer the deterministic "not scanned" state without a clock-dependent
 * status. Fixed ids, fixed secrets, and fixed addresses keep the recorded cases
 * stable between runs.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\AuditEvent;
use App\Models\DnsProviderZone;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\ManagedDnsRecordReference;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], [
        'is_api_enabled' => true,
    ]);
});

foreach ([
    ['id' => 0, 'name' => 'Root Team'],
    ['id' => 10, 'name' => 'Team Alpha'],
    ['id' => 20, 'name' => 'Team Beta'],
] as $team) {
    Team::forceCreate([
        'id' => $team['id'],
        'name' => $team['name'],
        'personal_team' => false,
        'show_boarding' => false,
    ]);
}

User::forceCreate([
    'id' => 0,
    'name' => 'Root Admin',
    'email' => 'root@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 0,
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
$member->teams()->syncWithoutDetaching([10 => [
    'role' => 'member',
    'access' => json_encode([['scope' => 'team', 'levels' => ['read']]]),
]]);

$other = User::forceCreate([
    'id' => 20,
    'name' => 'Sam Lee',
    'email' => 'sam@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);
$other->teams()->syncWithoutDetaching([20 => ['role' => 'owner']]);

foreach ([
    ['id' => 10, 'uuid' => 'a19-key-alpha', 'name' => 'Alpha Key', 'team_id' => 10],
    ['id' => 20, 'uuid' => 'a19-key-beta', 'name' => 'Beta Key', 'team_id' => 20],
] as $key) {
    DB::table('private_keys')->insert([
        'id' => $key['id'],
        'uuid' => $key['uuid'],
        'name' => $key['name'],
        'description' => null,
        'private_key' => encrypt('a19-test-private-key'),
        'is_git_related' => false,
        'team_id' => $key['team_id'],
        'created_at' => '2026-01-01 00:00:00',
        'updated_at' => '2026-01-01 00:00:00',
        'fingerprint' => null,
    ]);
}

foreach ([
    ['id' => 10, 'uuid' => 'a19-server-alpha', 'name' => 'Alpha Server', 'team_id' => 10, 'key_id' => 10],
    ['id' => 20, 'uuid' => 'a19-server-beta', 'name' => 'Beta Server', 'team_id' => 20, 'key_id' => 20],
] as $serverRow) {
    $createdServer = Server::forceCreate([
        'id' => $serverRow['id'],
        'uuid' => $serverRow['uuid'],
        'name' => $serverRow['name'],
        'description' => null,
        'ip' => '198.51.100.7',
        'port' => 22,
        'user' => 'root',
        'team_id' => $serverRow['team_id'],
        'private_key_id' => $serverRow['key_id'],
        'proxy' => null,
    ]);
    // The server event already creates its settings row; turn image scanning on
    // and pin the public address there.
    $createdServer->settings()->update([
        'is_image_scan_enabled' => true,
        'public_ipv4' => '198.51.100.7',
    ]);
}

foreach ([
    ['id' => 10, 'uuid' => 'a19-dest-alpha', 'name' => 'Alpha Network', 'server_id' => 10],
    ['id' => 20, 'uuid' => 'a19-dest-beta', 'name' => 'Beta Network', 'server_id' => 20],
] as $destination) {
    StandaloneDocker::forceCreate([
        'id' => $destination['id'],
        'uuid' => $destination['uuid'],
        'name' => $destination['name'],
        'network' => $destination['uuid'],
        'server_id' => $destination['server_id'],
    ]);
}

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a19-project-alpha',
    'name' => 'Alpha Project',
    'team_id' => 10,
]);
// The project event already creates its production environment; give it the
// fixed id and uuid the cases name.
$environment = $project->environments()->where('name', 'production')->firstOrFail();
$environment->forceFill(['id' => 10, 'uuid' => 'a19-env-alpha'])->save();

$otherProject = Project::forceCreate([
    'id' => 20,
    'uuid' => 'a19-project-beta',
    'name' => 'Beta Project',
    'team_id' => 20,
]);
$otherEnvironment = $otherProject->environments()->where('name', 'production')->firstOrFail();
$otherEnvironment->forceFill(['id' => 20, 'uuid' => 'a19-env-beta'])->save();

/** A Docker image application with a saved domain. */
$application = static function (array $attributes) use ($environment): Application {
    return Application::forceCreate($attributes + [
        'description' => null,
        'git_repository' => 'https://example.com/acme/app.git',
        'git_branch' => 'main',
        'git_commit_sha' => 'HEAD',
        'build_pack' => 'dockerimage',
        'docker_registry_image_name' => 'ghcr.io/acme/alpha',
        'docker_registry_image_tag' => '1.0.0',
        'environment_id' => $environment->id,
        'destination_type' => 'App\\Models\\StandaloneDocker',
        'destination_id' => 10,
        'fqdn' => null,
    ]);
};

$alphaApp = $application([
    'id' => 10,
    'uuid' => 'a19-app-alpha',
    'name' => 'Alpha App',
    'fqdn' => 'https://app.example.com',
]);

// The application event creates its settings row with image scanning on; this
// app keeps it on, the quiet one turns it off for itself.
$quietApp = $application([
    'id' => 12,
    'uuid' => 'a19-app-quiet',
    'name' => 'Quiet App',
    'fqdn' => 'https://quiet.example.com',
]);
$quietApp->settings()->update(['is_image_scan_enabled' => false]);

$application([
    'id' => 20,
    'uuid' => 'a19-app-beta',
    'name' => 'Beta App',
    'git_repository' => 'https://example.com/beta/app.git',
    'environment_id' => $otherEnvironment->id,
    'destination_id' => 20,
]);

$service = Service::forceCreate([
    'id' => 10,
    'uuid' => 'a19-service-alpha',
    'name' => 'Alpha Service',
    'environment_id' => $environment->id,
    'server_id' => 10,
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 10,
    'docker_compose_raw' => "services:\n  web:\n    image: nginx:1.27\n  cache:\n    image: redis:7\n",
]);
ServiceApplication::forceCreate([
    'id' => 10,
    'uuid' => 'a19-svcapp-alpha',
    'name' => 'web',
    'human_name' => 'Web',
    'image' => 'nginx:1.27',
    'fqdn' => 'https://web.example.com',
    'service_id' => $service->id,
]);
ServiceDatabase::forceCreate([
    'id' => 10,
    'uuid' => 'a19-svcdb-alpha',
    'name' => 'cache',
    'human_name' => 'Cache',
    'image' => 'redis:7',
    'service_id' => $service->id,
]);

StandalonePostgresql::forceCreate([
    'id' => 10,
    'uuid' => 'a19-db-alpha',
    'name' => 'Alpha DB',
    'postgres_user' => 'postgres',
    'postgres_password' => 'password',
    'postgres_db' => 'postgres',
    'image' => 'postgres:16',
    'environment_id' => $environment->id,
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 10,
]);

StandalonePostgresql::forceCreate([
    'id' => 20,
    'uuid' => 'a19-db-beta',
    'name' => 'Beta DB',
    'postgres_user' => 'postgres',
    'postgres_password' => 'password',
    'postgres_db' => 'postgres',
    'image' => 'postgres:16',
    'environment_id' => $otherEnvironment->id,
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 20,
]);

$tokens = [
    ['id' => 10, 'uuid' => 'a19-cf-alpha', 'team_id' => 10, 'provider' => 'cloudflare', 'name' => 'Alpha Cloudflare', 'token' => 'cf-alpha-secret', 'capabilities' => ['dns']],
    ['id' => 11, 'uuid' => 'a19-doppler-alpha', 'team_id' => 10, 'provider' => 'doppler', 'name' => 'Alpha Doppler', 'token' => 'dp.st.a19-secret', 'capabilities' => ['secrets']],
    ['id' => 12, 'uuid' => 'a19-cf-delete', 'team_id' => 10, 'provider' => 'cloudflare', 'name' => 'Delete Me Cloudflare', 'token' => 'cf-delete-secret', 'capabilities' => ['dns']],
    ['id' => 13, 'uuid' => 'a19-infisical-alpha', 'team_id' => 10, 'provider' => 'infisical', 'name' => 'Alpha Infisical', 'token' => 'inf-alpha-secret', 'capabilities' => ['secrets'], 'metadata' => ['base_url' => 'https://infisical.example.com', 'client_id' => 'a19-client']],
    ['id' => 20, 'uuid' => 'a19-cf-beta', 'team_id' => 20, 'provider' => 'cloudflare', 'name' => 'Beta Cloudflare', 'token' => 'cf-beta-secret', 'capabilities' => ['dns']],
];
foreach ($tokens as $token) {
    IntegrationToken::forceCreate([
        'id' => $token['id'],
        'uuid' => $token['uuid'],
        'team_id' => $token['team_id'],
        'provider' => $token['provider'],
        'name' => $token['name'],
        'token' => $token['token'],
        'capabilities' => $token['capabilities'],
        'metadata' => $token['metadata'] ?? null,
    ]);
}

$zone = DnsProviderZone::forceCreate([
    'id' => 10,
    'uuid' => 'a19-zone-alpha',
    'integration_token_id' => 10,
    'provider_zone_id' => 'zone-a19-alpha',
    'name' => 'example.com',
    'account_id' => 'account-a19',
    'account_name' => 'Acme Inc',
]);
DnsProviderZone::forceCreate([
    'id' => 20,
    'uuid' => 'a19-zone-beta',
    'integration_token_id' => 20,
    'provider_zone_id' => 'zone-a19-beta',
    'name' => 'beta.example.com',
    'account_id' => 'account-a19-beta',
    'account_name' => 'Beta Inc',
]);

$record = ManagedDnsRecord::forceCreate([
    'id' => 10,
    'uuid' => 'a19-dns-alpha',
    'team_id' => 10,
    'integration_token_id' => 10,
    'dns_provider_zone_id' => $zone->id,
    'provider_record_id' => 'record-a19-alpha',
    'type' => 'A',
    'name' => 'app.example.com',
    'content' => '198.51.100.7',
    'owned' => true,
]);
ManagedDnsRecordReference::forceCreate([
    'id' => 10,
    'managed_dns_record_id' => $record->id,
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => $alphaApp->id,
]);

$auditEvents = [
    [
        'id' => 1,
        'team_id' => 10,
        'event' => 'api.application.started',
        'source' => 'api',
        'action' => 'started',
        'level' => 'info',
        'actor_type' => 'api_token',
        'actor_id' => 10,
        'actor_name' => 'Jane Cooper',
        'actor_email' => 'jane@example.com',
        'actor_token_id' => 1,
        'actor_token_name' => 'fixture',
        'resource_type' => 'application',
        'resource_uuid' => 'a19-app-alpha',
        'resource_name' => 'Alpha App',
        'description' => 'Started Alpha App.',
        'metadata' => ['environment' => 'production'],
        'changes' => ['status' => ['old' => 'exited', 'new' => 'running']],
        'ip_address' => '198.51.100.9',
        'user_agent' => 'a19-agent/1.0',
        'created_at' => '2026-01-02 03:04:05',
    ],
    [
        'id' => 2,
        'team_id' => 10,
        'event' => 'ui.project.updated',
        'source' => 'ui',
        'action' => 'updated',
        'level' => 'warning',
        'actor_type' => 'user',
        'actor_id' => 11,
        'actor_name' => 'Alex Doe',
        'actor_email' => 'alex.doe@example.com',
        'actor_token_id' => null,
        'actor_token_name' => null,
        'resource_type' => 'project',
        'resource_uuid' => 'a19-project-alpha',
        'resource_name' => 'Alpha Project',
        'description' => 'Renamed a project.',
        'metadata' => null,
        'changes' => null,
        'ip_address' => null,
        'user_agent' => null,
        'created_at' => '2026-01-02 03:05:00',
    ],
    [
        'id' => 3,
        'team_id' => 20,
        'event' => 'api.server.updated',
        'source' => 'api',
        'action' => 'updated',
        'level' => 'info',
        'actor_type' => 'api_token',
        'actor_id' => 20,
        'actor_name' => 'Sam Lee',
        'actor_email' => 'sam@example.com',
        'actor_token_id' => 2,
        'actor_token_name' => 'beta',
        'resource_type' => 'server',
        'resource_uuid' => 'a19-server-beta',
        'resource_name' => 'Beta Server',
        'description' => 'Changed the beta server.',
        'metadata' => null,
        'changes' => null,
        'ip_address' => null,
        'user_agent' => null,
        'created_at' => '2026-01-02 03:06:00',
    ],
    [
        'id' => 4,
        'team_id' => null,
        'event' => 'system.instance.started',
        'source' => 'system',
        'action' => 'started',
        'level' => 'info',
        'actor_type' => 'system',
        'actor_id' => null,
        'actor_name' => null,
        'actor_email' => null,
        'actor_token_id' => null,
        'actor_token_name' => null,
        'resource_type' => null,
        'resource_uuid' => null,
        'resource_name' => null,
        'description' => 'Instance started.',
        'metadata' => null,
        'changes' => null,
        'ip_address' => null,
        'user_agent' => null,
        'created_at' => '2026-01-02 03:07:00',
    ],
    [
        'id' => 5,
        'team_id' => 10,
        'event' => 'api.application.deleted',
        'source' => 'api',
        'action' => 'deleted',
        'level' => 'error',
        'actor_type' => 'api_token',
        'actor_id' => 10,
        'actor_name' => 'Jane Cooper',
        'actor_email' => 'jane@example.com',
        'actor_token_id' => 1,
        'actor_token_name' => 'fixture',
        'resource_type' => 'application',
        'resource_uuid' => 'a19-app-quiet',
        'resource_name' => 'Quiet App',
        'description' => 'Deleted Quiet App.',
        'metadata' => null,
        'changes' => null,
        'ip_address' => null,
        'user_agent' => null,
        'created_at' => '2026-01-02 03:08:00',
    ],
    [
        'id' => 6,
        'team_id' => 10,
        'event' => 'api.deployment.finished',
        'source' => 'api',
        'action' => 'finished',
        'level' => 'info',
        'actor_type' => 'api_token',
        'actor_id' => 10,
        'actor_name' => 'Jane Cooper',
        'actor_email' => 'jane@example.com',
        'actor_token_id' => 1,
        'actor_token_name' => 'fixture',
        'resource_type' => 'application',
        'resource_uuid' => 'a19-app-alpha',
        'resource_name' => 'Alpha App',
        'description' => 'Finished a deployment.',
        'metadata' => null,
        'changes' => null,
        'ip_address' => null,
        'user_agent' => null,
        'created_at' => '2026-01-02 03:09:00',
    ],
];
foreach ($auditEvents as $event) {
    AuditEvent::forceCreate($event);
}

foreach ([
    'teams',
    'users',
    'team_user',
    'personal_access_tokens',
    'private_keys',
    'servers',
    'server_settings',
    'standalone_dockers',
    'projects',
    'environments',
    'applications',
    'application_settings',
    'services',
    'service_applications',
    'service_databases',
    'standalone_postgresqls',
    'integration_tokens',
    'dns_provider_zones',
    'managed_dns_records',
    'managed_dns_record_references',
    'audit_events',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 20,
        'application' => 'a19-app-alpha',
        'quiet_application' => 'a19-app-quiet',
        'other_application' => 'a19-app-beta',
        'service' => 'a19-service-alpha',
        'database' => 'a19-db-alpha',
        'other_database' => 'a19-db-beta',
        'cloudflare_token' => 'a19-cf-alpha',
        'doppler_token' => 'a19-doppler-alpha',
        'deletable_token' => 'a19-cf-delete',
        'infisical_token' => 'a19-infisical-alpha',
        'other_token' => 'a19-cf-beta',
        'zone' => 'a19-zone-alpha',
        'record' => 'a19-dns-alpha',
        'used_hostname' => 'app.example.com',
        'service_hostname' => 'web.example.com',
        'absent_hostname' => 'gone.example.com',
        'unknown_uuid' => 'a19-does-not-exist',
    ],
    'tokens' => [
        'read' => apiFixtureToken(1, 10, '10', ['read'], 'a19-read-secret-000000000000000000000000'),
        'write' => apiFixtureToken(2, 10, '10', ['write'], 'a19-write-secret-00000000000000000000000'),
        'delete' => apiFixtureToken(3, 10, '10', ['delete'], 'a19-delete-secret-000000000000000000000'),
        'read_write' => apiFixtureToken(4, 10, '10', ['read', 'write'], 'a19-read-write-secret-000000000000000000'),
        'sensitive' => apiFixtureToken(5, 10, '10', ['read', 'read:sensitive'], 'a19-sensitive-secret-000000000000000000'),
        'member_read' => apiFixtureToken(6, 11, '10', ['read'], 'a19-member-read-secret-00000000000000000'),
        'member_write' => apiFixtureToken(8, 11, '10', ['read', 'write', 'delete'], 'a19-member-write-secret-000000000000000'),
        'other_read' => apiFixtureToken(7, 20, '20', ['read'], 'a19-other-read-secret-000000000000000000'),
    ],
];
