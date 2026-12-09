<?php

/**
 * Seed of the git sources area (task A-17).
 *
 * Two teams hold GitHub, GitLab, and Gitea sources, one team holds a source
 * that a team A token must not reach, and the instance holds system-wide
 * sources every team sees. The GitHub apps point at the fixture provider that
 * seed.php starts, so the App installation token, repository, and branch calls
 * answer the same on every run.
 *
 * @var mixed $app
 * @var string $database
 */

declare(strict_types=1);

use App\Models\Application;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;

const A17_PROVIDER_PORT = 18017;
const A17_PROVIDER_URL = 'http://127.0.0.1:18017';

/**
 * The command the detached provider runs. It closes every descriptor above
 * stderr first, because PHP's built-in server would otherwise keep the seed
 * process's stdout pipe open and the recorder would wait for it forever.
 */
function a17ProviderCommand(): string
{
    $script = '';
    for ($fd = 3; $fd <= 20; $fd++) {
        $script .= 'exec '.$fd.'>&-; ';
    }

    return $script.'exec '.escapeshellarg(PHP_BINARY)
        .' -S 127.0.0.1:'.A17_PROVIDER_PORT.' '.escapeshellarg(__DIR__.'/server.php');
}

/**
 * Starts the fixture git provider once per machine, so both the PHP recorder
 * and the Go replay reach it. A server that already answers is reused.
 */
function a17StartProvider(): void
{
    $health = A17_PROVIDER_URL.'/__health';
    $context = stream_context_create(['http' => ['timeout' => 0.5]]);
    if (@file_get_contents($health, false, $context) === '{"ok":true}') {
        return;
    }

    $command = sprintf(
        'nohup sh -c %s > %s 2>&1 < /dev/null &',
        escapeshellarg(a17ProviderCommand()),
        escapeshellarg(sys_get_temp_dir().'/coolify-a17-fixture-server.log'),
    );
    exec($command);

    for ($attempt = 0; $attempt < 50; $attempt++) {
        usleep(100000);
        if (@file_get_contents($health, false, $context) === '{"ok":true}') {
            return;
        }
    }

    throw new RuntimeException('The A-17 fixture git provider did not start on '.$health);
}

/**
 * Returns a fresh RSA private key PEM for the App installation token call.
 */
function a17PrivateKeyPem(): string
{
    $key = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
    if ($key === false) {
        throw new RuntimeException('Cannot generate an RSA key for the A-17 fixtures.');
    }
    if (! openssl_pkey_export($key, $pem)) {
        throw new RuntimeException('Cannot export the RSA key of the A-17 fixtures.');
    }

    return $pem;
}

function a17PrivateKey(int $id, string $uuid, string $name): void
{
    $key = new PrivateKey;
    $key->forceFill([
        'id' => $id,
        'uuid' => $uuid,
        'name' => $name,
        'private_key' => a17PrivateKeyPem(),
        'is_git_related' => true,
        'team_id' => 10,
    ]);
    $key->allowLegacyKey = true;
    $key->save();
}

function a17Membership(int $teamId, int $userId, string $role, ?array $access = null): void
{
    DB::table('team_user')->insert([
        'team_id' => $teamId,
        'user_id' => $userId,
        'role' => $role,
        'access' => $access === null ? null : json_encode($access),
    ]);
}

a17StartProvider();

InstanceSettings::unguarded(static function (): void {
    InstanceSettings::updateOrCreate(['id' => 0], [
        'is_api_enabled' => true,
        'webhook_allow_localhost' => true,
        'webhook_allowed_internal_hosts' => ['127.0.0.1'],
    ]);
});

foreach ([
    [0, 'Root Team'],
    [10, 'Team A'],
    [11, 'Team B'],
] as [$id, $name]) {
    Team::forceCreate([
        'id' => $id,
        'name' => $name,
        'personal_team' => false,
        'show_boarding' => false,
    ]);
}

foreach ([
    [0, 'Root Admin', 'root@example.com', 0],
    [10, 'Jane Cooper', 'jane@example.com', 10],
    [11, 'John Doe', 'john@example.com', 11],
    [12, 'Mary Major', 'mary@example.com', 10],
] as [$id, $name, $email, $currentTeamId]) {
    User::forceCreate([
        'id' => $id,
        'name' => $name,
        'email' => $email,
        'password' => bcrypt('password'),
        'current_team_id' => $currentTeamId,
    ]);
}

// The user creating hook already made the root user the owner of team 0.
a17Membership(10, 10, 'owner');
a17Membership(10, 12, 'member', [['scope' => 'team', 'levels' => ['write']]]);
a17Membership(11, 11, 'owner');

a17PrivateKey(1, 'a17-private-key-first', 'A17 First Key');
a17PrivateKey(2, 'a17-private-key-second', 'A17 Second Key');

$project = Project::forceCreate([
    'id' => 10,
    'uuid' => 'a17-project',
    'team_id' => 10,
    'name' => 'A17 Project',
]);
// The project creating hook already made its production environment.
$environment = Environment::where('project_id', $project->id)->firstOrFail();

foreach ([
    [100, 'a17-github-app-team', 'Team GitHub App', false, 10, 'Iv1.a17client', 'a17-github-client-secret', 'a17-github-webhook-secret'],
    [101, 'a17-github-app-system', 'System GitHub App', true, 0, 'Iv1.a17system', 'a17-system-client-secret', 'a17-system-webhook-secret'],
    [102, 'a17-github-app-free', 'Free GitHub App', false, 10, 'Iv1.a17free', 'a17-free-client-secret', 'a17-free-webhook-secret'],
    [103, 'a17-github-app-other', 'Other Team GitHub App', false, 11, 'Iv1.a17other', 'a17-other-client-secret', 'a17-other-webhook-secret'],
] as [$id, $uuid, $name, $systemWide, $teamId, $clientId, $clientSecret, $webhookSecret]) {
    GithubApp::forceCreate([
        'id' => $id,
        'uuid' => $uuid,
        'name' => $name,
        'organization' => 'JaneOrg',
        'api_url' => A17_PROVIDER_URL,
        'html_url' => A17_PROVIDER_URL,
        'custom_user' => 'git',
        'custom_port' => 22,
        'app_id' => $id * 10,
        'installation_id' => $id * 100,
        'client_id' => $clientId,
        'client_secret' => $clientSecret,
        'webhook_secret' => $webhookSecret,
        'is_system_wide' => $systemWide,
        'is_public' => false,
        'private_key_id' => 1,
        'team_id' => $teamId,
    ]);
}

foreach ([
    [200, 'a17-gitlab-app-team', 'Team GitLab App', false, 10, 'a17-gitlab-client-secret', 'a17-gitlab-webhook-token'],
    [201, 'a17-gitlab-app-system', 'System GitLab App', true, 0, 'a17-gitlab-system-secret', 'a17-gitlab-system-token'],
    [202, 'a17-gitlab-app-other', 'Other Team GitLab App', false, 11, 'a17-gitlab-other-secret', 'a17-gitlab-other-token'],
    [203, 'a17-gitlab-app-free', 'Free GitLab App', false, 10, 'a17-gitlab-free-secret', 'a17-gitlab-free-token'],
] as [$id, $uuid, $name, $systemWide, $teamId, $clientSecret, $webhookToken]) {
    GitlabApp::forceCreate([
        'id' => $id,
        'uuid' => $uuid,
        'name' => $name,
        'api_url' => A17_PROVIDER_URL.'/api/v4',
        'html_url' => A17_PROVIDER_URL,
        'custom_user' => 'git',
        'custom_port' => 22,
        'client_id' => 'a17-gitlab-client',
        'client_secret' => $clientSecret,
        'webhook_token' => $webhookToken,
        'access_token' => 'a17-gitlab-access-'.$id,
        'refresh_token' => 'a17-gitlab-refresh-'.$id,
        'redirect_uri' => 'http://localhost/oauth/callback',
        'is_system_wide' => $systemWide,
        'is_public' => false,
        'team_id' => $teamId,
    ]);
}

foreach ([
    [300, 'a17-gitea-app-team', 'Team Gitea App', false, 10, 'a17-gitea-access-300', 'a17-gitea-refresh-300'],
    [301, 'a17-gitea-app-system', 'System Gitea App', true, 0, 'a17-gitea-access-301', 'a17-gitea-refresh-301'],
    [302, 'a17-gitea-app-other', 'Other Team Gitea App', false, 11, 'a17-gitea-access-302', 'a17-gitea-refresh-302'],
] as [$id, $uuid, $name, $systemWide, $teamId, $accessToken, $refreshToken]) {
    GiteaApp::forceCreate([
        'id' => $id,
        'uuid' => $uuid,
        'name' => $name,
        'organization' => 'JaneOrg',
        'api_url' => A17_PROVIDER_URL.'/api/v1',
        'html_url' => A17_PROVIDER_URL,
        'custom_user' => 'git',
        'custom_port' => 22,
        'client_id' => 'a17-gitea-client',
        'client_secret' => 'a17-gitea-client-secret',
        'access_token' => $accessToken,
        'refresh_token' => $refreshToken,
        'webhook_secret' => 'a17-gitea-webhook-secret',
        'is_system_wide' => $systemWide,
        'is_public' => false,
        'team_id' => $teamId,
    ]);
}

foreach ([
    [1000, 'a17-application-github', 'github', 100],
    [1001, 'a17-application-gitlab', 'gitlab', 200],
] as [$id, $uuid, $source, $sourceId]) {
    Application::forceCreate([
        'id' => $id,
        'uuid' => $uuid,
        'name' => 'A17 '.ucfirst($source).' Application',
        'git_repository' => 'Jane/example',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'environment_id' => $environment->id,
        'source_type' => $source === 'github' ? GithubApp::class : GitlabApp::class,
        'source_id' => $sourceId,
    ]);
}

foreach ([
    'teams', 'users', 'team_user', 'private_keys', 'projects', 'environments',
    'github_apps', 'gitlab_apps', 'gitea_apps', 'applications',
] as $table) {
    apiFixtureSyncSequence($table);
}

return [
    'database' => $database,
    'ids' => [
        'team' => 10,
        'other_team' => 11,
        'github_app' => 100,
        'github_app_free' => 102,
        'github_app_other_team' => 103,
        'gitlab_app' => 200,
        'gitlab_app_free' => 203,
        'gitlab_app_other_team' => 202,
        'gitea_app' => 300,
        'private_key' => 'a17-private-key-first',
        'private_key_second' => 'a17-private-key-second',
        'provider_url' => A17_PROVIDER_URL,
    ],
    'tokens' => [
        'root' => apiFixtureToken(1, 10, '10', ['root'], 'a17-root-secret-0000000000000000000000'),
        'read' => apiFixtureToken(2, 10, '10', ['read'], 'a17-read-secret-0000000000000000000000'),
        'write' => apiFixtureToken(3, 10, '10', ['write'], 'a17-write-secret-000000000000000000000'),
        'deploy' => apiFixtureToken(4, 10, '10', ['deploy'], 'a17-deploy-secret-00000000000000000000'),
        'other_team' => apiFixtureToken(5, 11, '11', ['root'], 'a17-other-secret-000000000000000000000'),
        'member' => apiFixtureToken(6, 12, '10', ['write'], 'a17-member-secret-00000000000000000000'),
        'member_read' => apiFixtureToken(7, 12, '10', ['read'], 'a17-member-read-secret-0000000000000000'),
        'delete' => apiFixtureToken(8, 10, '10', ['delete'], 'a17-delete-secret-00000000000000000000'),
    ],
];
