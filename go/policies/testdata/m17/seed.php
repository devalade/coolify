<?php

/**
 * Seed of the M-17 policy parity fixture.
 *
 * The recorder and the Go test both run this script, so the PHP models write
 * the same rows with the same fixed ids in both runs. stdout is the JSON id
 * map and nothing else; diagnostics go to stderr.
 *
 * The world:
 *
 *   team 0 (root)  — the instance; user 27 is its owner.
 *   team 10        — user 20 owns it, 21 administers it, 22 is a member with
 *                    no stored grants, 23 has read on project A, 24 write on
 *                    environment A, and 25 deploy on application B.
 *   team 11        — user 26 is a member; nothing of team 10 is theirs.
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\DiscordNotificationSettings;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\PersonalAccessToken;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;

require __DIR__.'/bootstrap.php';

ini_set('display_errors', 'stderr');

try {
    m17ResetDatabase();
    m17LoadSchema();
    $app = m17Boot();

    InstanceSettings::unguarded(static function (): void {
        InstanceSettings::updateOrCreate(['id' => 0], [
            'is_api_enabled' => true,
            'fqdn' => 'http://localhost',
        ]);
    });

    foreach ([[0, 'Root Team'], [10, 'Team Alpha'], [11, 'Team Beta']] as [$id, $name]) {
        Team::forceCreate([
            'id' => $id,
            'name' => $name,
            'personal_team' => $id !== 0,
            'show_boarding' => false,
        ]);
    }

    $users = [];
    foreach ([
        [20, 'Owner Alpha', 'owner-alpha@example.com'],
        [21, 'Admin Alpha', 'admin-alpha@example.com'],
        [22, 'Member Flat', 'member-flat@example.com'],
        [23, 'Member Project', 'member-project@example.com'],
        [24, 'Member Environment', 'member-environment@example.com'],
        [25, 'Member Resource', 'member-resource@example.com'],
        [26, 'Member Beta', 'member-beta@example.com'],
        [27, 'Root Owner', 'root-owner@example.com'],
    ] as [$id, $name, $email]) {
        $users[$id] = User::forceCreate([
            'id' => $id,
            'name' => $name,
            'email' => $email,
            'password' => bcrypt('password'),
            'current_team_id' => $id === 26 ? 11 : ($id === 27 ? 0 : 10),
        ]);
    }

    $memberGrants = static fn (array $grants): string => json_encode($grants, JSON_THROW_ON_ERROR);
    $projectAGrant = $memberGrants([['scope' => 'project', 'uuid' => 'm17-project-a', 'levels' => ['read']]]);
    $environmentAGrant = $memberGrants([['scope' => 'environment', 'uuid' => 'm17-env-a', 'levels' => ['write']]]);
    $applicationBGrant = $memberGrants([['scope' => 'resource', 'uuid' => 'm17-app-b', 'levels' => ['deploy']]]);

    foreach ([
        [10, 20, 'owner', null],
        [10, 21, 'admin', null],
        [10, 22, 'member', null],
        [10, 23, 'member', $projectAGrant],
        [10, 24, 'member', $environmentAGrant],
        [10, 25, 'member', $applicationBGrant],
        [11, 26, 'member', null],
        [0, 27, 'owner', null],
    ] as [$teamId, $userId, $role, $access]) {
        DB::table('team_user')->insert([
            'team_id' => $teamId,
            'user_id' => $userId,
            'role' => $role,
            'access' => $access,
            'created_at' => now(),
            'updated_at' => now(),
        ]);
    }

    $privateKeys = [];
    foreach ([[30, 0, 'Root Key'], [31, 10, 'Server Key']] as [$id, $teamId, $name]) {
        $privateKeys[$id] = PrivateKey::forceCreate([
            'id' => $id,
            'uuid' => 'm17-key-'.$id,
            'team_id' => $teamId,
            'name' => $name,
            'description' => null,
            'private_key' => m17PrivateKeyPem(),
        ]);
    }

    $rootServer = Server::forceCreate([
        'id' => 0,
        'uuid' => 'm17-server-root',
        'name' => 'Coolify Host',
        'description' => null,
        'ip' => 'host.docker.internal',
        'port' => 22,
        'user' => 'root',
        'team_id' => 0,
        'private_key_id' => 30,
    ]);

    $server = Server::forceCreate([
        'id' => 400,
        'uuid' => 'm17-server-a',
        'name' => 'Server A',
        'description' => null,
        'ip' => '10.0.0.40',
        'port' => 22,
        'user' => 'root',
        'team_id' => 10,
        'private_key_id' => 31,
    ]);

    // The server observer creates a default destination. Replace it with the
    // fixed row the cases name.
    StandaloneDocker::query()->where('server_id', 400)->delete();
    StandaloneDocker::forceCreate([
        'id' => 500,
        'uuid' => 'm17-docker-a',
        'name' => 'coolify',
        'network' => 'coolify',
        'server_id' => 400,
    ]);
    $rootDestination = $rootServer->standaloneDockers()->firstOrFail();

    $projectA = Project::forceCreate([
        'id' => 100,
        'uuid' => 'm17-project-a',
        'team_id' => 10,
        'name' => 'Project A',
        'description' => null,
    ]);
    $projectB = Project::forceCreate([
        'id' => 101,
        'uuid' => 'm17-project-b',
        'team_id' => 10,
        'name' => 'Project B',
        'description' => null,
    ]);

    // The project observer creates a "production" environment. Replace it with
    // the fixed rows.
    Environment::query()->whereIn('project_id', [100, 101])->delete();
    $environmentA = Environment::forceCreate([
        'id' => 200,
        'uuid' => 'm17-env-a',
        'project_id' => 100,
        'name' => 'production',
        'description' => null,
    ]);
    $environmentB = Environment::forceCreate([
        'id' => 201,
        'uuid' => 'm17-env-b',
        'project_id' => 101,
        'name' => 'production',
        'description' => null,
    ]);

    $applicationA = Application::forceCreate([
        'id' => 300,
        'uuid' => 'm17-app-a',
        'name' => 'Application A',
        'description' => null,
        'environment_id' => 200,
        'destination_type' => StandaloneDocker::class,
        'destination_id' => 500,
        'git_repository' => 'https://example.com/example/application-a.git',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'fqdn' => 'https://app-a.example.com',
        'status' => 'running:healthy',
    ]);
    $applicationB = Application::forceCreate([
        'id' => 301,
        'uuid' => 'm17-app-b',
        'name' => 'Application B',
        'description' => null,
        'environment_id' => 201,
        'destination_type' => StandaloneDocker::class,
        'destination_id' => 500,
        'git_repository' => 'https://example.com/example/application-b.git',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'fqdn' => 'https://app-b.example.com',
        'status' => 'running:healthy',
    ]);

    // Application A also runs on the Coolify host, for the additional server
    // path of AccessResolver::allowsOnServer.
    DB::table('additional_destinations')->insert([
        'id' => 1,
        'application_id' => 300,
        'server_id' => 0,
        'standalone_docker_id' => $rootDestination->id,
        'status' => 'exited',
        'created_at' => now(),
        'updated_at' => now(),
    ]);

    $preview = ApplicationPreview::forceCreate([
        'id' => 305,
        'uuid' => 'm17-preview-a',
        'application_id' => 300,
        'pull_request_id' => 7,
        'pull_request_html_url' => 'https://example.com/example/application-a/pull/7',
        'status' => 'exited',
    ]);

    $service = Service::forceCreate([
        'id' => 310,
        'uuid' => 'm17-service-a',
        'name' => 'Service A',
        'environment_id' => 200,
        'server_id' => 400,
        'destination_type' => StandaloneDocker::class,
        'destination_id' => 500,
        'docker_compose_raw' => "services:\n  web:\n    image: nginx:1.27\n",
    ]);

    ServiceApplication::forceCreate([
        'id' => 311,
        'uuid' => 'm17-service-app-a',
        'name' => 'web',
        'service_id' => 310,
        'image' => 'nginx:1.27',
        'status' => 'running:healthy',
    ]);
    ServiceDatabase::forceCreate([
        'id' => 312,
        'uuid' => 'm17-service-db-a',
        'name' => 'database',
        'service_id' => 310,
        'image' => 'postgres:16',
        'status' => 'running:healthy',
    ]);

    StandalonePostgresql::forceCreate([
        'id' => 320,
        'uuid' => 'm17-db-a',
        'name' => 'Database A',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'image' => 'postgres:16',
        'environment_id' => 200,
        'destination_type' => StandaloneDocker::class,
        'destination_id' => 500,
    ]);

    // The instance database, seeded at id 0, is the row every instance owns.
    StandalonePostgresql::forceCreate([
        'id' => 0,
        'uuid' => 'm17-instance-db',
        'name' => 'coolify-db',
        'postgres_user' => 'postgres',
        'postgres_password' => 'password',
        'postgres_db' => 'postgres',
        'image' => 'postgres:16',
        'environment_id' => null,
        'destination_type' => StandaloneDocker::class,
        'destination_id' => $rootDestination->id,
    ]);

    $tags = [];
    foreach ([[700, 10, 'Tag Alpha'], [701, 11, 'Tag Beta']] as [$id, $teamId, $name]) {
        $tags[$id] = Tag::forceCreate([
            'id' => $id,
            'uuid' => 'm17-tag-'.$id,
            'team_id' => $teamId,
            'name' => $name,
        ]);
    }

    S3Storage::forceCreate([
        'id' => 710,
        'uuid' => 'm17-s3-a',
        'name' => 'Storage A',
        'description' => null,
        'team_id' => 10,
        'region' => 'us-east-1',
        'key' => 'access-key',
        'secret' => 'secret-key',
        'bucket' => 'bucket-a',
        'endpoint' => 'https://example.com',
    ]);

    IntegrationToken::forceCreate([
        'id' => 720,
        'uuid' => 'm17-integration-a',
        'team_id' => 10,
        'provider' => 'github',
        'name' => 'Integration A',
        'token' => 'integration-token',
        'capabilities' => ['read'],
        'metadata' => null,
    ]);

    CloudProviderToken::forceCreate([
        'id' => 730,
        'uuid' => 'm17-cloud-token-a',
        'team_id' => 10,
        'provider' => 'hetzner',
        'name' => 'Cloud Token A',
        'token' => 'cloud-token',
        'description' => null,
    ]);

    CloudInitScript::forceCreate([
        'id' => 740,
        'uuid' => 'm17-cloud-init-a',
        'team_id' => 10,
        'name' => 'Cloud Init A',
        'script' => "#cloud-config\npackages: [curl]\n",
    ]);

    GithubApp::forceCreate([
        'id' => 750,
        'uuid' => 'm17-github-a',
        'name' => 'GitHub A',
        'team_id' => 10,
        'is_system_wide' => false,
        'api_url' => 'https://api.github.com',
        'html_url' => 'https://github.com',
        'organization' => null,
        'client_id' => 'client-a',
        'client_secret' => 'secret-a',
    ]);
    GitlabApp::forceCreate([
        'id' => 751,
        'uuid' => 'm17-gitlab-system',
        'name' => 'GitLab Shared',
        'team_id' => 0,
        'is_system_wide' => true,
        'api_url' => 'https://gitlab.example.com/api/v4',
        'html_url' => 'https://gitlab.example.com',
        'organization' => null,
        'app_id' => 751,
        'app_secret' => 'secret-shared',
        'redirect_uri' => 'https://example.com/callback',
    ]);
    GiteaApp::forceCreate([
        'id' => 752,
        'uuid' => 'm17-gitea-b',
        'name' => 'Gitea B',
        'team_id' => 11,
        'is_system_wide' => false,
        'api_url' => 'https://gitea.example.com/api/v1',
        'html_url' => 'https://gitea.example.com',
        'organization' => null,
        'client_id' => 'client-b',
        'client_secret' => 'secret-b',
    ]);

    // The team observer creates the notification settings rows of every team.
    $discordSettings = DiscordNotificationSettings::query()->where('team_id', 10)->firstOrFail();
    $discordSettings->update([
        'discord_enabled' => true,
        'discord_webhook_url' => 'https://example.com/webhook',
    ]);

    ScheduledTask::forceCreate([
        'id' => 770,
        'uuid' => 'm17-task-a',
        'team_id' => 10,
        'application_id' => 300,
        'service_id' => null,
        'name' => 'Task A',
        'command' => 'echo a',
        'frequency' => '* * * * *',
        'container' => null,
        'enabled' => true,
    ]);
    ScheduledTask::forceCreate([
        'id' => 771,
        'uuid' => 'm17-task-service',
        'team_id' => 10,
        'application_id' => null,
        'service_id' => 310,
        'name' => 'Task Service',
        'command' => 'echo s',
        'frequency' => '* * * * *',
        'container' => 'web',
        'enabled' => true,
    ]);

    $teamVariable = SharedEnvironmentVariable::forceCreate([
        'id' => 790,
        'key' => 'TEAM_VARIABLE',
        'value' => 'team',
        'type' => 'team',
        'team_id' => 10,
    ]);
    $projectVariable = SharedEnvironmentVariable::forceCreate([
        'id' => 791,
        'key' => 'PROJECT_VARIABLE',
        'value' => 'project',
        'type' => 'project',
        'team_id' => 10,
        'project_id' => 100,
    ]);
    $environmentVariable = SharedEnvironmentVariable::forceCreate([
        'id' => 792,
        'key' => 'ENVIRONMENT_VARIABLE',
        'value' => 'environment',
        'type' => 'environment',
        'team_id' => 10,
        'project_id' => 100,
        'environment_id' => 200,
    ]);
    $serverVariable = SharedEnvironmentVariable::forceCreate([
        'id' => 793,
        'key' => 'SERVER_VARIABLE',
        'value' => 'server',
        'type' => 'server',
        'team_id' => 10,
        'server_id' => 400,
    ]);

    $tokens = [];
    foreach ([
        [600, 22, 10, ['read'], null],
        [601, 23, 10, ['read'], [['scope' => 'project', 'uuid' => 'm17-project-a']]],
        [602, 24, 10, ['write', 'read'], [['scope' => 'environment', 'uuid' => 'm17-env-a']]],
        [603, 23, 10, ['write'], null],
        [604, 25, 10, ['read', 'deploy'], [['scope' => 'resource', 'uuid' => 'm17-app-b']]],
        [605, 22, 10, ['read'], [['scope' => 'project', 'uuid' => 'm17-project-b']]],
    ] as [$id, $userId, $teamId, $abilities, $scopes]) {
        $tokens[$id] = PersonalAccessToken::forceCreate([
            'id' => $id,
            'tokenable_type' => User::class,
            'tokenable_id' => $userId,
            'team_id' => (string) $teamId,
            'name' => 'Token '.$id,
            'token' => hash('sha256', 'm17-token-'.$id),
            'abilities' => $abilities,
            'scopes' => $scopes,
        ]);
    }

    foreach ([
        'teams', 'users', 'private_keys', 'servers', 'server_settings',
        'standalone_dockers', 'additional_destinations', 'projects', 'environments',
        'applications', 'application_previews', 'application_settings',
        'environment_variables', 'services', 'service_applications', 'service_databases',
        'standalone_postgresqls', 'tags',
        's3_storages', 'integration_tokens', 'cloud_provider_tokens',
        'cloud_init_scripts', 'github_apps', 'gitlab_apps', 'gitea_apps',
        'discord_notification_settings', 'scheduled_tasks',
        'shared_environment_variables', 'personal_access_tokens',
    ] as $table) {
        m17SyncSequence($table);
    }

    $applicationSettings = DB::table('application_settings')
        ->whereIn('application_id', [300, 301])
        ->orderBy('application_id')
        ->pluck('id', 'application_id');

    $environmentVariables = DB::table('environment_variables')
        ->whereIn('resourceable_id', [300, 301])
        ->where('resourceable_type', Application::class)
        ->orderBy('resourceable_id')
        ->pluck('id', 'resourceable_id');

    $ids = [
        'users' => [
            'owner' => 20,
            'admin' => 21,
            'flat_member' => 22,
            'project_member' => 23,
            'environment_member' => 24,
            'resource_member' => 25,
            'outsider' => 26,
            'root_owner' => 27,
        ],
        'teams' => ['root' => 0, 'alpha' => 10, 'beta' => 11],
        'projects' => ['a' => 100, 'b' => 101],
        'environments' => ['a' => 200, 'b' => 201],
        'applications' => ['a' => 300, 'b' => 301],
        'application_preview' => $preview->id,
        'application_settings' => [
            'a' => (int) $applicationSettings[300],
            'b' => (int) $applicationSettings[301],
        ],
        'environment_variables' => [
            'a' => (int) $environmentVariables[300],
            'b' => (int) $environmentVariables[301],
        ],
        'services' => ['a' => 310],
        'service_application' => 311,
        'service_database' => 312,
        'private_keys' => ['root' => 30, 'a' => 31],
        'databases' => ['a' => 320, 'instance' => 0],
        'servers' => ['root' => 0, 'a' => 400],
        'destinations' => ['a' => 500, 'root' => $rootDestination->id],
        'tags' => ['a' => 700, 'b' => 701],
        's3_storage' => 710,
        'integration_token' => 720,
        'cloud_provider_token' => 730,
        'cloud_init_script' => 740,
        'github_app' => 750,
        'gitlab_app' => 751,
        'gitea_app' => 752,
        'discord_notification' => $discordSettings->id,
        'scheduled_tasks' => ['application' => 770, 'service' => 771],
        'shared_variables' => [
            'team' => $teamVariable->id,
            'project' => $projectVariable->id,
            'environment' => $environmentVariable->id,
            'server' => $serverVariable->id,
        ],
        'tokens' => array_combine(array_keys($tokens), array_keys($tokens)),
    ];

    fwrite(STDOUT, json_encode($ids, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
    exit(0);
} catch (Throwable $exception) {
    fwrite(STDERR, '[seed] '.$exception->getMessage()."\n");
    exit(1);
}

function m17PrivateKeyPem(): string
{
    return <<<'KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACDxgZVViJ829EQRFqjkmWZ/ORAijCeTrSK5XEoihXo3cgAAAKDI1PuEyNT7
hAAAAAtzc2gtZWQyNTUxOQAAACDxgZVViJ829EQRFqjkmWZ/ORAijCeTrSK5XEoihXo3cg
AAAEDGnxFeuCOGtwRLMXoRo+uQLSEZi1mTn34SX1BEVCXjcfGBlVWInzb0RBEWqOSZZn85
ECKMJ5OtIrlcSiKFejdyAAAAF20xNy1maXh0dXJlQGV4YW1wbGUuY29tAQIDBAUG
-----END OPENSSH PRIVATE KEY-----
KEY;
}
