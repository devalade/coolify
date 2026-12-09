<?php

/**
 * Records what the PHP policies decide for the M-17 fixture.
 *
 *   php go/policies/testdata/m17/record.php          # rewrite cases.json
 *   php go/policies/testdata/m17/record.php --check  # fail if PHP decisions changed
 *
 * The script seeds the fixture database through seed.php (in its own process,
 * because the application boots once per process), boots the PHP application
 * against it, sets the session team and the API token of each case, and calls
 * the policy of App\Policies. The Go test in go/policies seeds the same
 * database and compares its policies with the recorded decisions.
 */

declare(strict_types=1);

require __DIR__.'/bootstrap.php';

ini_set('display_errors', 'stderr');

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\ApplicationSetting;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\DiscordNotificationSettings;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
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
use App\Policies\ApiTokenPolicy;
use App\Policies\ApplicationPolicy;
use App\Policies\ApplicationPreviewPolicy;
use App\Policies\ApplicationSettingPolicy;
use App\Policies\CloudInitScriptPolicy;
use App\Policies\CloudProviderTokenPolicy;
use App\Policies\DatabasePolicy;
use App\Policies\EnvironmentPolicy;
use App\Policies\EnvironmentVariablePolicy;
use App\Policies\GiteaAppPolicy;
use App\Policies\GithubAppPolicy;
use App\Policies\GitlabAppPolicy;
use App\Policies\InstanceSettingsPolicy;
use App\Policies\IntegrationTokenPolicy;
use App\Policies\NotificationPolicy;
use App\Policies\PrivateKeyPolicy;
use App\Policies\ProjectPolicy;
use App\Policies\ResourceCreatePolicy;
use App\Policies\S3StoragePolicy;
use App\Policies\ScheduledTaskPolicy;
use App\Policies\ServerPolicy;
use App\Policies\ServiceApplicationPolicy;
use App\Policies\ServiceDatabasePolicy;
use App\Policies\ServicePolicy;
use App\Policies\SharedEnvironmentVariablePolicy;
use App\Policies\StandaloneDockerPolicy;
use App\Policies\TagPolicy;
use App\Policies\TeamPolicy;
use Illuminate\Auth\Access\Response;
use Illuminate\Support\Facades\Auth;

try {
    $check = in_array('--check', $argv, true);

    $seed = m17RecordSeed();
    $app = m17Boot();

    $cases = require __DIR__.'/cases.php';
    $recorded = [];

    foreach ($cases as $case) {
        $user = m17Find(User::class, $case['user']);
        Auth::setUser($user);
        session(['currentTeam' => ['id' => $case['team']]]);

        if ($case['token'] !== null) {
            $user->withAccessToken(m17Find(PersonalAccessToken::class, $case['token']));
        }

        try {
            $decision = m17Decision(m17Policy($case['ability'], $case['args'], $seed, $user, $case['team']));
        } catch (Throwable $failure) {
            throw new RuntimeException($case['name'].': '.$failure->getMessage(), 0, $failure);
        }

        $recorded[] = [
            'name' => $case['name'],
            'user' => $case['user'],
            'team' => $case['team'],
            'token' => $case['token'],
            'ability' => $case['ability'],
            'args' => (object) $case['args'],
            'expected' => $decision,
        ];
    }

    $payload = [
        'task' => 'M-17',
        'source' => 'App\\Policies and App\\Services\\Access of the PHP application',
        'ids' => $seed,
        'cases' => $recorded,
    ];

    $json = json_encode($payload, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n";
    $file = __DIR__.'/cases.json';

    if ($check) {
        $current = is_file($file) ? file_get_contents($file) : '';
        if ($current !== $json) {
            $differences = 0;
            $before = explode("\n", $current);
            $after = explode("\n", $json);
            for ($line = 0; $line < max(count($before), count($after)); $line++) {
                if (($before[$line] ?? null) === ($after[$line] ?? null)) {
                    continue;
                }
                fwrite(STDERR, sprintf("line %d\n  recorded: %s\n  php:      %s\n", $line + 1, $before[$line] ?? '<missing>', $after[$line] ?? '<missing>'));
                if (++$differences >= 10) {
                    break;
                }
            }

            throw new RuntimeException('The recorded decisions differ from PHP.');
        }

        fwrite(STDOUT, sprintf("[check] %d decisions unchanged\n", count($recorded)));
        exit(0);
    }

    file_put_contents($file, $json);
    fwrite(STDOUT, sprintf("[record] %d decisions in %s\n", count($recorded), $file));
    exit(0);
} catch (Throwable $exception) {
    fwrite(STDERR, '[record] '.$exception->getMessage()."\n");
    exit(1);
}

/**
 * Runs seed.php in its own process, because the application boots once per
 * process.
 *
 * @return array<string, mixed>
 */
function m17RecordSeed(): array
{
    $process = proc_open(
        [PHP_BINARY, __DIR__.'/seed.php'],
        [1 => ['pipe', 'w'], 2 => ['pipe', 'w']],
        $pipes,
        null,
        getenv(),
    );
    if (! is_resource($process)) {
        throw new RuntimeException('Cannot start the seed script.');
    }

    $stdout = stream_get_contents($pipes[1]);
    $stderr = stream_get_contents($pipes[2]);
    fclose($pipes[1]);
    fclose($pipes[2]);
    $status = proc_close($process);

    if ($stderr !== '') {
        fwrite(STDOUT, $stderr);
    }
    if ($status !== 0) {
        throw new RuntimeException("The seed script failed (exit {$status}).");
    }

    $seed = json_decode($stdout, true);
    if (! is_array($seed)) {
        throw new RuntimeException("The seed script printed no JSON: {$stdout}");
    }

    return $seed;
}

/**
 * @return array{allow: bool, message: string|null}
 */
function m17Decision(mixed $result): array
{
    if ($result instanceof Response) {
        return [
            'allow' => $result->allowed(),
            'message' => $result->allowed() ? null : $result->message(),
        ];
    }

    return ['allow' => (bool) $result, 'message' => null];
}

/**
 * @param  array<string, string>  $args
 * @param  array<string, mixed>  $ids
 */
function m17Policy(string $ability, array $args, array $ids, User $user, int $team): mixed
{
    $id = static function (string $key) use ($args, $ids): int {
        $value = $args[$key];
        foreach (explode('.', $value) as $segment) {
            if (! is_array($ids) || ! array_key_exists($segment, $ids)) {
                throw new RuntimeException("The seed has no id for '{$value}'.");
            }
            $ids = $ids[$segment];
        }

        return (int) $ids;
    };

    return match ($ability) {
        'team.view' => (new TeamPolicy)->view($user, m17Find(Team::class, $team)),
        'team.viewSharedVariables' => (new TeamPolicy)->viewSharedVariables($user, m17Find(Team::class, $team)),
        'team.update' => (new TeamPolicy)->update($user, m17Find(Team::class, $team)),
        'team.delete' => (new TeamPolicy)->delete($user, m17Find(Team::class, $team)),
        'team.manageMembers' => (new TeamPolicy)->manageMembers($user, m17Find(Team::class, $team)),
        'team.viewAdmin' => (new TeamPolicy)->viewAdmin($user, m17Find(Team::class, $team)),
        'team.manageInvitations' => (new TeamPolicy)->manageInvitations($user, m17Find(Team::class, $team)),
        'project.view' => (new ProjectPolicy)->view($user, m17Find(Project::class, $id('project'))),
        'project.viewSharedVariables' => (new ProjectPolicy)->viewSharedVariables($user, m17Find(Project::class, $id('project'))),
        'project.create' => (new ProjectPolicy)->create($user),
        'project.update' => (new ProjectPolicy)->update($user, m17Find(Project::class, $id('project'))),
        'project.delete' => (new ProjectPolicy)->delete($user, m17Find(Project::class, $id('project'))),
        'environment.view' => (new EnvironmentPolicy)->view($user, m17Find(Environment::class, $id('environment'))),
        'environment.viewSharedVariables' => (new EnvironmentPolicy)->viewSharedVariables($user, m17Find(Environment::class, $id('environment'))),
        'environment.createInProject' => (new EnvironmentPolicy)->create($user, m17Find(Project::class, $id('project'))),
        'environment.update' => (new EnvironmentPolicy)->update($user, m17Find(Environment::class, $id('environment'))),
        'environment.delete' => (new EnvironmentPolicy)->delete($user, m17Find(Environment::class, $id('environment'))),
        'application.view' => (new ApplicationPolicy)->view($user, m17Find(Application::class, $id('application'))),
        'application.createInEnvironment' => (new ApplicationPolicy)->create($user, m17Find(Environment::class, $id('environment'))),
        'application.update' => (new ApplicationPolicy)->update($user, m17Find(Application::class, $id('application'))),
        'application.delete' => (new ApplicationPolicy)->delete($user, m17Find(Application::class, $id('application'))),
        'application.uploadBackup' => (new ApplicationPolicy)->uploadBackup($user, m17Find(Application::class, $id('application'))),
        'application.deploy' => (new ApplicationPolicy)->deploy($user, m17Find(Application::class, $id('application'))),
        'application.viewSensitive' => (new ApplicationPolicy)->viewSensitive($user, m17Find(Application::class, $id('application'))),
        'application.manageEnvironment' => (new ApplicationPolicy)->manageEnvironment($user, m17Find(Application::class, $id('application'))),
        'applicationPreview.view' => (new ApplicationPreviewPolicy)->view($user, m17Find(ApplicationPreview::class, $id('application_preview'))),
        'applicationPreview.create' => (new ApplicationPreviewPolicy)->create($user),
        'applicationPreview.update' => (new ApplicationPreviewPolicy)->update($user, m17Find(ApplicationPreview::class, $id('application_preview'))),
        'applicationPreview.delete' => (new ApplicationPreviewPolicy)->delete($user, m17Find(ApplicationPreview::class, $id('application_preview'))),
        'applicationPreview.deploy' => (new ApplicationPreviewPolicy)->deploy($user, m17Find(ApplicationPreview::class, $id('application_preview'))),
        'applicationSetting.view' => (new ApplicationSettingPolicy)->view($user, m17Find(ApplicationSetting::class, $id('application_setting'))),
        'applicationSetting.update' => (new ApplicationSettingPolicy)->update($user, m17Find(ApplicationSetting::class, $id('application_setting'))),
        'database.view' => (new DatabasePolicy)->view($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'database.createInEnvironment' => (new DatabasePolicy)->create($user, m17Find(Environment::class, $id('environment'))),
        'database.update' => (new DatabasePolicy)->update($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'database.delete' => (new DatabasePolicy)->delete($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'database.deploy' => (new DatabasePolicy)->deploy($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'database.manage' => (new DatabasePolicy)->manage($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'database.uploadBackup' => (new DatabasePolicy)->uploadBackup($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'database.manageBackups' => (new DatabasePolicy)->manageBackups($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'database.viewSensitive' => (new DatabasePolicy)->viewSensitive($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'database.manageEnvironment' => (new DatabasePolicy)->manageEnvironment($user, m17Find(StandalonePostgresql::class, $id('database'))),
        'service.view' => (new ServicePolicy)->view($user, m17Find(Service::class, $id('service'))),
        'service.update' => (new ServicePolicy)->update($user, m17Find(Service::class, $id('service'))),
        'service.delete' => (new ServicePolicy)->delete($user, m17Find(Service::class, $id('service'))),
        'service.stop' => (new ServicePolicy)->stop($user, m17Find(Service::class, $id('service'))),
        'service.viewSensitive' => (new ServicePolicy)->viewSensitive($user, m17Find(Service::class, $id('service'))),
        'service.manageEnvironment' => (new ServicePolicy)->manageEnvironment($user, m17Find(Service::class, $id('service'))),
        'service.uploadBackup' => (new ServicePolicy)->uploadBackup($user, m17Find(Service::class, $id('service'))),
        'service.deploy' => (new ServicePolicy)->deploy($user, m17Find(Service::class, $id('service'))),
        'serviceApplication.view' => (new ServiceApplicationPolicy)->view($user, m17Find(ServiceApplication::class, $id('service_application'))),
        'serviceApplication.update' => (new ServiceApplicationPolicy)->update($user, m17Find(ServiceApplication::class, $id('service_application'))),
        'serviceApplication.deploy' => (new ServiceApplicationPolicy)->deploy($user, m17Find(ServiceApplication::class, $id('service_application'))),
        'serviceApplication.delete' => (new ServiceApplicationPolicy)->delete($user, m17Find(ServiceApplication::class, $id('service_application'))),
        'serviceDatabase.view' => (new ServiceDatabasePolicy)->view($user, m17Find(ServiceDatabase::class, $id('service_database'))),
        'serviceDatabase.update' => (new ServiceDatabasePolicy)->update($user, m17Find(ServiceDatabase::class, $id('service_database'))),
        'serviceDatabase.deploy' => (new ServiceDatabasePolicy)->deploy($user, m17Find(ServiceDatabase::class, $id('service_database'))),
        'serviceDatabase.delete' => (new ServiceDatabasePolicy)->delete($user, m17Find(ServiceDatabase::class, $id('service_database'))),
        'serviceDatabase.manageBackups' => (new ServiceDatabasePolicy)->manageBackups($user, m17Find(ServiceDatabase::class, $id('service_database'))),
        'serviceDatabase.uploadBackup' => (new ServiceDatabasePolicy)->uploadBackup($user, m17Find(ServiceDatabase::class, $id('service_database'))),
        'environmentVariable.view' => (new EnvironmentVariablePolicy)->view($user, m17Find(EnvironmentVariable::class, $id('environment_variable'))),
        'environmentVariable.viewSensitive' => (new EnvironmentVariablePolicy)->viewSensitive($user, m17Find(EnvironmentVariable::class, $id('environment_variable'))),
        'environmentVariable.update' => (new EnvironmentVariablePolicy)->update($user, m17Find(EnvironmentVariable::class, $id('environment_variable'))),
        'environmentVariable.delete' => (new EnvironmentVariablePolicy)->delete($user, m17Find(EnvironmentVariable::class, $id('environment_variable'))),
        'environmentVariable.manageEnvironment' => (new EnvironmentVariablePolicy)->manageEnvironment($user, m17Find(EnvironmentVariable::class, $id('environment_variable'))),
        'sharedEnvironmentVariable.view' => (new SharedEnvironmentVariablePolicy)->view($user, m17Find(SharedEnvironmentVariable::class, $id('shared_variable'))),
        'sharedEnvironmentVariable.viewSensitive' => (new SharedEnvironmentVariablePolicy)->viewSensitive($user, m17Find(SharedEnvironmentVariable::class, $id('shared_variable'))),
        'sharedEnvironmentVariable.update' => (new SharedEnvironmentVariablePolicy)->update($user, m17Find(SharedEnvironmentVariable::class, $id('shared_variable'))),
        'sharedEnvironmentVariable.delete' => (new SharedEnvironmentVariablePolicy)->delete($user, m17Find(SharedEnvironmentVariable::class, $id('shared_variable'))),
        'resourceCreate.useTeamCredentials' => (new ResourceCreatePolicy)->useTeamCredentials($user),
        'resourceCreate.useBuildServers' => (new ResourceCreatePolicy)->useBuildServers($user),
        'scheduledTask.view' => (new ScheduledTaskPolicy)->view($user, m17Find(ScheduledTask::class, $id('scheduled_task'))),
        'scheduledTask.update' => (new ScheduledTaskPolicy)->update($user, m17Find(ScheduledTask::class, $id('scheduled_task'))),
        'scheduledTask.delete' => (new ScheduledTaskPolicy)->delete($user, m17Find(ScheduledTask::class, $id('scheduled_task'))),
        'server.view' => (new ServerPolicy)->view($user, m17Find(Server::class, $id('server'))),
        'server.viewSharedVariables' => (new ServerPolicy)->viewSharedVariables($user, m17Find(Server::class, $id('server'))),
        'server.create' => (new ServerPolicy)->create($user),
        'server.placeResource' => (new ServerPolicy)->placeResource($user, m17Find(Server::class, $id('server'))),
        'server.update' => (new ServerPolicy)->update($user, m17Find(Server::class, $id('server'))),
        'server.transfer' => (new ServerPolicy)->transfer($user, m17Find(Server::class, $id('server'))),
        'server.delete' => (new ServerPolicy)->delete($user, m17Find(Server::class, $id('server'))),
        'server.manageProxy' => (new ServerPolicy)->manageProxy($user, m17Find(Server::class, $id('server'))),
        'privateKey.view' => (new PrivateKeyPolicy)->view($user, m17Find(PrivateKey::class, $id('private_key'))),
        'privateKey.create' => (new PrivateKeyPolicy)->create($user),
        'privateKey.update' => (new PrivateKeyPolicy)->update($user, m17Find(PrivateKey::class, $id('private_key'))),
        'privateKey.delete' => (new PrivateKeyPolicy)->delete($user, m17Find(PrivateKey::class, $id('private_key'))),
        's3Storage.view' => (new S3StoragePolicy)->view($user, m17Find(S3Storage::class, $id('s3_storage'))),
        's3Storage.update' => (new S3StoragePolicy)->update($user, m17Find(S3Storage::class, $id('s3_storage'))),
        's3Storage.delete' => (new S3StoragePolicy)->delete($user, m17Find(S3Storage::class, $id('s3_storage'))),
        'integrationToken.view' => (new IntegrationTokenPolicy)->view($user, m17Find(IntegrationToken::class, $id('integration_token'))),
        'integrationToken.viewAny' => (new IntegrationTokenPolicy)->viewAny($user),
        'integrationToken.update' => (new IntegrationTokenPolicy)->update($user, m17Find(IntegrationToken::class, $id('integration_token'))),
        'apiToken.view' => (new ApiTokenPolicy)->view($user, m17Find(PersonalAccessToken::class, $id('api_token'))),
        'apiToken.update' => (new ApiTokenPolicy)->update($user, m17Find(PersonalAccessToken::class, $id('api_token'))),
        'apiToken.delete' => (new ApiTokenPolicy)->delete($user, m17Find(PersonalAccessToken::class, $id('api_token'))),
        'apiToken.useRoot' => (new ApiTokenPolicy)->useRootPermissions($user),
        'apiToken.useWrite' => (new ApiTokenPolicy)->useWritePermissions($user),
        'apiToken.useDeploy' => (new ApiTokenPolicy)->useDeployPermissions($user),
        'gitApp.view' => m17GitAppPolicy($id('git_app'), 'view', $user),
        'gitApp.update' => m17GitAppPolicy($id('git_app'), 'update', $user),
        'gitApp.delete' => m17GitAppPolicy($id('git_app'), 'delete', $user),
        'gitApp.create' => (new GithubAppPolicy)->create($user),
        'gitApp.makeSystemWide' => (new GithubAppPolicy)->makeSystemWide($user),
        'cloudProviderToken.view' => (new CloudProviderTokenPolicy)->view($user, m17Find(CloudProviderToken::class, $id('cloud_provider_token'))),
        'cloudProviderToken.viewAny' => (new CloudProviderTokenPolicy)->viewAny($user),
        'cloudProviderToken.update' => (new CloudProviderTokenPolicy)->update($user, m17Find(CloudProviderToken::class, $id('cloud_provider_token'))),
        'cloudInitScript.view' => (new CloudInitScriptPolicy)->view($user, m17Find(CloudInitScript::class, $id('cloud_init_script'))),
        'cloudInitScript.update' => (new CloudInitScriptPolicy)->update($user, m17Find(CloudInitScript::class, $id('cloud_init_script'))),
        'tag.view' => (new TagPolicy)->view($user, m17Find(Tag::class, $id('tag'))),
        'tag.create' => (new TagPolicy)->create($user),
        'tag.update' => (new TagPolicy)->update($user, m17Find(Tag::class, $id('tag'))),
        'tag.delete' => (new TagPolicy)->delete($user, m17Find(Tag::class, $id('tag'))),
        'notification.view' => (new NotificationPolicy)->view($user, m17Find(DiscordNotificationSettings::class, $ids['discord_notification'])),
        'notification.update' => (new NotificationPolicy)->update($user, m17Find(DiscordNotificationSettings::class, $ids['discord_notification'])),
        'instanceSettings.view' => (new InstanceSettingsPolicy)->view($user, m17Find(InstanceSettings::class, 0)),
        'instanceSettings.update' => (new InstanceSettingsPolicy)->update($user, m17Find(InstanceSettings::class, 0)),
        'docker.view' => (new StandaloneDockerPolicy)->view($user, m17Find(StandaloneDocker::class, $id('destination'))),
        'docker.update' => (new StandaloneDockerPolicy)->update($user, m17Find(StandaloneDocker::class, $id('destination'))),
        default => throw new RuntimeException("The recorder has no case for '{$ability}'."),
    };
}

/**
 * Loads a fixture row without the visibility scope of the access grants: the
 * policy is what decides, not the scope that hides rows from list queries.
 */
function m17Find(string $model, int|string $id): mixed
{
    return $model::withoutGlobalScope(\App\Models\Scopes\VisibleThroughAccessGrants::class)->findOrFail($id);
}

function m17GitAppPolicy(int $id, string $ability, User $user): mixed
{
    $app = GithubApp::find($id);
    $policy = new GithubAppPolicy;
    if ($app === null) {
        $app = GitlabApp::find($id);
        $policy = new GitlabAppPolicy;
    }
    if ($app === null) {
        $app = GiteaApp::find($id);
        $policy = new GiteaAppPolicy;
    }
    if ($app === null) {
        throw new RuntimeException("No git source has id {$id}.");
    }

    return $policy->{$ability}($user, $app);
}
