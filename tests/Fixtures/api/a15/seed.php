<?php

/**
 * Seed of the shared environment variable and secret manager area (task A-15).
 *
 * Two teams, one project, environment, server, application, database, and
 * secret manager token each. Team 10 owns shared variables of every scope so
 * the recorded cases can list, create, update, and delete them, and one link to
 * a Doppler source for the secret manager endpoints. Team 20 exists to record
 * the 404 of a resource of another team.
 *
 * @var \Illuminate\Foundation\Application $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\SecretManagerLink;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;

$a15TestKey = <<<'A15KEY'
-----BEGIN OPENSSH PRIVATE KEY-----
b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW
QyNTUxOQAAACAzg6JX5d27hCov/XFIlQveiXRGrirJ4fiURaHkrpMdmwAAAJBsL4snbC+L
JwAAAAtzc2gtZWQyNTUxOQAAACAzg6JX5d27hCov/XFIlQveiXRGrirJ4fiURaHkrpMdmw
AAAEDg6CtnciO9NetRQH0BXkJb9+AOLfpMb9BYNtgSG1jREjODolfl3buEKi/9cUiVC96J
dEauKsnh+JRFoeSukx2bAAAAC2ExNS1maXh0dXJlAQI=
-----END OPENSSH PRIVATE KEY-----
A15KEY;

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], ['is_api_enabled' => true]);
});

Team::forceCreate([
    'id' => 0,
    'name' => 'Root Team',
    'personal_team' => false,
    'show_boarding' => false,
]);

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
    'name' => 'Alice Owner',
    'email' => 'alice@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 10,
]);
User::findOrFail(10)->teams()->syncWithoutDetaching([10 => ['role' => 'owner']]);

User::forceCreate([
    'id' => 20,
    'name' => 'Bob Owner',
    'email' => 'bob@example.com',
    'password' => bcrypt('password'),
    'current_team_id' => 20,
]);
User::findOrFail(20)->teams()->syncWithoutDetaching([20 => ['role' => 'owner']]);

$project = Project::forceCreate([
    'id' => 100,
    'uuid' => 'a15-project-100',
    'name' => 'Project Alpha',
    'team_id' => 10,
]);

// The project hook created its production environment already; pin that row.
$environment = Environment::where('project_id', 100)->firstOrFail();
$environment->forceFill(['id' => 100, 'uuid' => 'a15-env-100'])->save();

$privateKey = PrivateKey::forceCreate([
    'id' => 100,
    'uuid' => 'a15-key-100',
    'name' => 'Key Alpha',
    'private_key' => $a15TestKey,
    'team_id' => 10,
]);

$server = Server::forceCreate([
    'id' => 100,
    'uuid' => 'a15-server-100',
    'name' => 'Server Alpha',
    'ip' => '10.0.0.10',
    'team_id' => 10,
    'private_key_id' => 100,
]);

$application = Application::forceCreate([
    'id' => 100,
    'uuid' => 'a15-app-100',
    'name' => 'App Alpha',
    'git_repository' => 'https://github.com/example/alpha',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'environment_id' => 100,
    'destination_type' => 'App\Models\StandaloneDocker',
    'destination_id' => 0,
]);

$database = StandalonePostgresql::forceCreate([
    'id' => 100,
    'uuid' => 'a15-db-100',
    'name' => 'Database Alpha',
    'postgres_password' => 'database-secret',
    'environment_id' => 100,
    'destination_type' => 'App\Models\StandaloneDocker',
    'destination_id' => 0,
]);

$doppler = IntegrationToken::forceCreate([
    'id' => 100,
    'uuid' => 'a15-token-100',
    'team_id' => 10,
    'provider' => 'doppler',
    'name' => 'Doppler Main',
    'token' => 'dp.st.a15-doppler-secret',
    'capabilities' => ['secrets'],
]);

$vault = IntegrationToken::forceCreate([
    'id' => 101,
    'uuid' => 'a15-token-101',
    'team_id' => 10,
    'provider' => 'vault',
    'name' => 'Vault Main',
    'token' => 'hvs.a15-vault-secret',
    'capabilities' => ['secrets'],
]);

SecretManagerLink::forceCreate([
    'id' => 100,
    'uuid' => 'a15-link-100',
    'resourceable_type' => 'App\Models\Application',
    'resourceable_id' => 100,
    'integration_token_id' => 100,
    'settings' => ['project' => 'shop', 'config' => 'dev'],
]);

$otherProject = Project::forceCreate([
    'id' => 200,
    'uuid' => 'a15-project-200',
    'name' => 'Project Beta',
    'team_id' => 20,
]);

$otherEnvironment = Environment::where('project_id', 200)->firstOrFail();
$otherEnvironment->forceFill(['id' => 200, 'uuid' => 'a15-env-200'])->save();

PrivateKey::forceCreate([
    'id' => 200,
    'uuid' => 'a15-key-200',
    'name' => 'Key Beta',
    'private_key' => $a15TestKey,
    'team_id' => 20,
]);

Server::forceCreate([
    'id' => 200,
    'uuid' => 'a15-server-200',
    'name' => 'Server Beta',
    'ip' => '10.0.0.20',
    'team_id' => 20,
    'private_key_id' => 200,
]);

Application::forceCreate([
    'id' => 200,
    'uuid' => 'a15-app-200',
    'name' => 'App Beta',
    'git_repository' => 'https://github.com/example/beta',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'environment_id' => 200,
    'destination_type' => 'App\Models\StandaloneDocker',
    'destination_id' => 0,
]);

SharedEnvironmentVariable::forceCreate([
    'id' => 1000,
    'key' => 'TEAM_VAR',
    'value' => 'team-value',
    'comment' => 'team comment',
    'type' => 'team',
    'team_id' => 10,
]);

SharedEnvironmentVariable::forceCreate([
    'id' => 1001,
    'key' => 'LOCKED_TEAM_VAR',
    'value' => 'locked-value',
    'is_shown_once' => true,
    'type' => 'team',
    'team_id' => 10,
]);

SharedEnvironmentVariable::forceCreate([
    'id' => 1002,
    'key' => 'PROJECT_VAR',
    'value' => 'project-value',
    'type' => 'project',
    'team_id' => 10,
    'project_id' => 100,
]);

SharedEnvironmentVariable::forceCreate([
    'id' => 1003,
    'key' => 'ENV_VAR',
    'value' => 'env-value',
    'type' => 'environment',
    'team_id' => 10,
    'environment_id' => 100,
]);

SharedEnvironmentVariable::forceCreate([
    'id' => 1004,
    'key' => 'SERVER_VAR',
    'value' => 'server-value',
    'type' => 'server',
    'team_id' => 10,
    'server_id' => 100,
]);

SharedEnvironmentVariable::forceCreate([
    'id' => 1005,
    'key' => 'OTHER_TEAM_VAR',
    'value' => 'other-value',
    'type' => 'project',
    'team_id' => 20,
    'project_id' => 200,
]);

foreach (['teams', 'users', 'team_user', 'projects', 'environments', 'private_keys', 'servers', 'applications', 'standalone_postgresqls', 'integration_tokens', 'secret_manager_links', 'shared_environment_variables'] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'project' => 'a15-project-100',
        'other_project' => 'a15-project-200',
        'environment' => 'production',
        'environment_uuid' => 'a15-env-100',
        'unknown_environment' => 'staging',
        'server' => 'a15-server-100',
        'other_server' => 'a15-server-200',
        'application' => 'a15-app-100',
        'other_application' => 'a15-app-200',
        'database' => 'a15-db-100',
        'team_env' => 1000,
        'locked_env' => 1001,
        'project_env' => 1002,
        'environment_env' => 1003,
        'server_env' => 1004,
        'other_team_env' => 1005,
        'missing_env' => 999999,
        'doppler_token' => 'a15-token-100',
        'vault_token' => 'a15-token-101',
    ],
    'tokens' => [
        'read' => apiFixtureToken(100, 10, '10', ['read'], 'a15-read-secret-0000000000000000000000'),
        'write' => apiFixtureToken(101, 10, '10', ['write'], 'a15-write-secret-000000000000000000000'),
        'delete' => apiFixtureToken(102, 10, '10', ['delete'], 'a15-delete-secret-00000000000000000000'),
        'root' => apiFixtureToken(103, 10, '10', ['root'], 'a15-root-secret-0000000000000000000000'),
    ],
];
