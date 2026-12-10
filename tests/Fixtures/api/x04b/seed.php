<?php

/**
 * Seed of the MCP tool area (task X-04b).
 *
 * One team with a project, an environment, a server, an application, a
 * service, a standalone PostgreSQL database, its backup and executions, a
 * scheduled task and one execution, a GitHub app, a volume, an S3 storage, and
 * the tokens the recorded calls use. Fixed ids, uuids, and secrets keep the
 * cases byte for byte stable.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PersonalAccessToken;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;

function x04bToken(string $secret): string
{
    return hash('sha256', $secret);
}

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::forceCreate([
        'id' => 0,
        'is_api_enabled' => true,
        'is_mcp_server_enabled' => true,
    ]);
});

$x04bTeam = Team::forceCreate([
    'id' => 10,
    'name' => 'Team MCP',
    'description' => 'The MCP tool fixtures',
    'personal_team' => false,
    'show_boarding' => false,
    'is_mcp_server_enabled' => true,
]);
$otherTeam = Team::forceCreate([
    'id' => 20,
    'name' => 'Team Other',
    'personal_team' => false,
    'show_boarding' => false,
    'is_mcp_server_enabled' => true,
]);

$owner = User::withoutEvents(static fn () => User::forceCreate([
    'id' => 10,
    'name' => 'Jane Cooper',
    'email' => 'jane@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]));
$otherUser = User::withoutEvents(static fn () => User::forceCreate([
    'id' => 20,
    'name' => 'John Other',
    'email' => 'john@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]));
$x04bTeam->members()->attach($owner->id, ['role' => 'owner']);
$otherTeam->members()->attach($otherUser->id, ['role' => 'owner']);

$secrets = [
    'full' => 'x04b-full-secret-0000000000000000000000',
    'read' => 'x04b-read-secret-0000000000000000000000',
    'deploy' => 'x04b-deploy-secret-00000000000000000000',
    'sensitive' => 'x04b-sensitive-secret-000000000000000000',
    'other' => 'x04b-other-secret-000000000000000000000',
];
$tokens = [];
$abilities = [
    'full' => ['read', 'write', 'deploy', 'delete', 'read:sensitive'],
    'read' => ['read'],
    'deploy' => ['read', 'deploy'],
    'sensitive' => ['read', 'read:sensitive'],
    'other' => ['read', 'write', 'deploy', 'delete', 'read:sensitive'],
];
$index = 0;
foreach ($secrets as $name => $secret) {
    $id = 100 + $index;
    $tokens[$name] = $id.'|'.$secret;
    $attributes = [
        'id' => $id,
        'tokenable_type' => User::class,
        'tokenable_id' => $name === 'other' ? $otherUser->id : $owner->id,
        'name' => 'x04b-'.$name,
        'token' => x04bToken($secret),
        'team_id' => $name === 'other' ? '20' : '10',
        'abilities' => $abilities[$name],
        'created_at' => '2026-12-01 00:00:00',
        'updated_at' => '2026-12-01 00:00:00',
    ];
    PersonalAccessToken::forceCreate($attributes);
    $index++;
}

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'x04bproject00000000000010',
    'name' => 'MCP Project',
    'description' => 'The project of the MCP fixtures',
    'team_id' => 10,
]);
$otherProject = Project::forceCreate([
    'id' => 20,
    'uuid' => 'x04bproject00000000000020',
    'name' => 'Other Project',
    'team_id' => 20,
]);
// The project creating event makes its production environment. Give it the
// fixed id and uuid of the fixture instead of inserting a second one.
$environment = Environment::where('project_id', 10)->firstOrFail();
$environment->forceFill(['id' => 10, 'uuid' => 'x04benvironment0000000010'])->save();
$otherEnvironment = Environment::where('project_id', 20)->firstOrFail();
$otherEnvironment->forceFill(['id' => 20, 'uuid' => 'x04benvironment0000000020'])->save();

$server = Server::forceCreate([
    'id' => 10,
    'uuid' => 'x04bserver000000000010',
    'name' => 'server-mcp',
    'ip' => '10.0.0.10',
    'port' => 22,
    'user' => 'root',
    'team_id' => 10,
    'private_key_id' => 0,
]);
$server->settings()->update(['is_reachable' => true, 'is_usable' => true]);
// The server creating event makes its first standalone destination.
$destination = StandaloneDocker::where('server_id', 10)->firstOrFail();
$destination->forceFill(['id' => 10, 'uuid' => 'x04bdestination00000010', 'name' => 'docker-mcp'])->save();

$application = Application::forceCreate([
    'id' => 10,
    'uuid' => 'x04bapplication0000010',
    'name' => 'MCP App',
    'git_repository' => 'https://github.com/example/mcp-app',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'environment_id' => 10,
    'status' => 'exited',
    'fqdn' => 'https://app.example.com',
    'destination_type' => StandaloneDocker::class,
    'destination_id' => 10,
]);
$otherApplication = Application::forceCreate([
    'id' => 20,
    'uuid' => 'x04bapplication0000020',
    'name' => 'Other App',
    'git_repository' => 'https://github.com/example/other',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'environment_id' => 20,
    'status' => 'running',
]);

ApplicationPreview::forceCreate([
    'id' => 10,
    'uuid' => 'x04bpreview0000000010',
    'pull_request_id' => 12,
    'pull_request_html_url' => 'https://github.com/example/mcp-app/pull/12',
    'fqdn' => 'https://pr-12.example.com',
    'status' => 'exited',
    'application_id' => 10,
]);

$service = Service::forceCreate([
    'id' => 10,
    'uuid' => 'x04bservice00000000010',
    'name' => 'MCP Service',
    'environment_id' => 10,
    'server_id' => 10,
    'docker_compose_raw' => 'services: {}',
]);
ServiceApplication::forceCreate([
    'id' => 10,
    'uuid' => 'x04bserviceapp00000010',
    'name' => 'web',
    'service_id' => 10,
    'status' => 'exited',
]);
ServiceDatabase::forceCreate([
    'id' => 10,
    'uuid' => 'x04bservicedb000000010',
    'name' => 'db',
    'service_id' => 10,
    'status' => 'exited',
]);

$database = StandalonePostgresql::forceCreate([
    'id' => 10,
    'uuid' => 'x04bdatabase0000000010',
    'name' => 'mcp-postgres',
    'environment_id' => 10,
    'destination_type' => StandaloneDocker::class,
    'destination_id' => 10,
    'status' => 'exited',
    'postgres_password' => 'password',
]);

$backup = ScheduledDatabaseBackup::forceCreate([
    'id' => 10,
    'uuid' => 'x04bbackup000000000010',
    'enabled' => true,
    'frequency' => '0 0 * * *',
    'database_id' => 10,
    'database_type' => StandalonePostgresql::class,
    'team_id' => 10,
]);
ScheduledDatabaseBackupExecution::forceCreate([
    'id' => 10,
    'uuid' => 'x04bbackupexec000000010',
    'status' => 'success',
    'scheduled_database_backup_id' => 10,
    'created_at' => '2026-12-01 00:00:00',
    'updated_at' => '2026-12-01 00:00:00',
]);

$task = ScheduledTask::forceCreate([
    'id' => 10,
    'uuid' => 'x04btask000000000010',
    'name' => 'Nightly',
    'command' => 'php artisan cache:clear',
    'frequency' => '0 0 * * *',
    'enabled' => true,
    'team_id' => 10,
    'application_id' => 10,
]);
ScheduledTaskExecution::forceCreate([
    'id' => 10,
    'uuid' => 'x04btaskexec000000010',
    'status' => 'success',
    'message' => 'done',
    'scheduled_task_id' => 10,
    'created_at' => '2026-12-01 00:00:00',
    'updated_at' => '2026-12-01 00:00:00',
]);

$githubApp = GithubApp::forceCreate([
    'id' => 10,
    'uuid' => 'x04bgithub000000000010',
    'name' => 'github-mcp',
    'api_url' => 'https://api.github.com',
    'html_url' => 'https://github.com',
    'app_id' => null,
    'installation_id' => null,
    'is_public' => false,
    'team_id' => 10,
]);

$tag = Tag::forceCreate([
    'id' => 10,
    'uuid' => 'x04btag000000000000010',
    'name' => 'prod',
    'team_id' => 10,
]);
\Illuminate\Support\Facades\DB::table('taggables')->insert([
    'tag_id' => 10,
    'taggable_type' => Application::class,
    'taggable_id' => 10,
]);

LocalPersistentVolume::forceCreate([
    'id' => 10,
    'uuid' => 'x04bvolume00000000010',
    'name' => 'data',
    'mount_path' => '/data',
    'resource_type' => Application::class,
    'resource_id' => 10,
]);

S3Storage::forceCreate([
    'id' => 10,
    'uuid' => 'x04bs3storage0000000010',
    'name' => 'backups',
    'region' => 'us-east-1',
    'bucket' => 'backups',
    'endpoint' => 'https://s3.example.com',
    'key' => 'access-key',
    'secret' => 'secret-key',
    'team_id' => 10,
    'type' => 's3',
]);

return [
    'team' => 10,
    'project' => 'x04bproject00000000000010',
    'environment' => 'x04benvironment0000000010',
    'server' => 'x04bserver000000000010',
    'destination' => 'x04bdestination00000010',
    'application' => 'x04bapplication0000010',
    'other_application' => 'x04bapplication0000020',
    'service' => 'x04bservice00000000010',
    'service_application' => 'x04bserviceapp00000010',
    'service_database' => 'x04bservicedb000000010',
    'database' => 'x04bdatabase0000000010',
    'backup' => 'x04bbackup000000000010',
    'task' => 'x04btask000000000010',
    'github_app' => 'x04bgithub000000000010',
    'tag' => 'x04btag000000000000010',
    'tokens' => $tokens,
];
