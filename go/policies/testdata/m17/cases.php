<?php

/**
 * The cases the M-17 recorder evaluates. Each case names a user, the session
 * team of the request, an optional API token, a policy ability, and the ids of
 * its arguments in the seed output.
 *
 * @return list<array{name: string, user: int, team: int, token: int|null, ability: string, args: array<string, string>}>
 */

declare(strict_types=1);

function m17Case(string $name, int $user, string $ability, array $args = [], ?int $token = null, int $team = 10): array
{
    return compact('name', 'user', 'team', 'token', 'ability', 'args');
}

$owner = 20;
$admin = 21;
$flat = 22;
$projectMember = 23;
$environmentMember = 24;
$resourceMember = 25;
$outsider = 26;
$rootOwner = 27;

return [
    // Team
    m17Case('owner views the team', $owner, 'team.view'),
    m17Case('outsider views the team', $outsider, 'team.view'),
    m17Case('owner updates the team', $owner, 'team.update'),
    m17Case('admin updates the team', $admin, 'team.update'),
    m17Case('member updates the team', $flat, 'team.update'),
    m17Case('owner deletes the team', $owner, 'team.delete'),
    m17Case('admin deletes the team', $admin, 'team.delete'),
    m17Case('outsider updates the team', $outsider, 'team.update'),
    m17Case('outsider deletes the team', $outsider, 'team.delete'),
    m17Case('outsider manages the members', $outsider, 'team.manageMembers'),
    m17Case('owner manages the members', $owner, 'team.manageMembers'),
    m17Case('member views the admin panel', $flat, 'team.viewAdmin'),
    m17Case('member without grants reads the team variables', $flat, 'team.viewSharedVariables'),
    m17Case('project member reads the team variables', $projectMember, 'team.viewSharedVariables'),
    m17Case('resource member reads the team variables', $resourceMember, 'team.viewSharedVariables'),

    // Project
    m17Case('owner opens project A', $owner, 'project.view', ['project' => 'projects.a']),
    m17Case('project member opens project A', $projectMember, 'project.view', ['project' => 'projects.a']),
    m17Case('project member opens project B', $projectMember, 'project.view', ['project' => 'projects.b']),
    m17Case('environment member opens project A', $environmentMember, 'project.view', ['project' => 'projects.a']),
    m17Case('resource member opens project B', $resourceMember, 'project.view', ['project' => 'projects.b']),
    m17Case('flat member opens project B', $flat, 'project.view', ['project' => 'projects.b']),
    m17Case('outsider opens project A', $outsider, 'project.view', ['project' => 'projects.a']),
    m17Case('project member updates project A', $projectMember, 'project.update', ['project' => 'projects.a']),
    m17Case('environment member updates project A', $environmentMember, 'project.update', ['project' => 'projects.a']),
    m17Case('project member deletes project A', $projectMember, 'project.delete', ['project' => 'projects.a']),
    m17Case('owner deletes project B', $owner, 'project.delete', ['project' => 'projects.b']),
    m17Case('owner creates a project', $owner, 'project.create'),
    m17Case('flat member creates a project', $flat, 'project.create'),
    m17Case('project member creates a project', $projectMember, 'project.create'),
    m17Case('project member reads the project variables', $projectMember, 'project.viewSharedVariables', ['project' => 'projects.a']),
    m17Case('environment member reads the project variables', $environmentMember, 'project.viewSharedVariables', ['project' => 'projects.a']),
    m17Case('project member reads the variables of project B', $projectMember, 'project.viewSharedVariables', ['project' => 'projects.b']),

    // Environment
    m17Case('owner opens environment A', $owner, 'environment.view', ['environment' => 'environments.a']),
    m17Case('environment member opens environment A', $environmentMember, 'environment.view', ['environment' => 'environments.a']),
    m17Case('project member opens environment A', $projectMember, 'environment.view', ['environment' => 'environments.a']),
    m17Case('project member opens environment B', $projectMember, 'environment.view', ['environment' => 'environments.b']),
    m17Case('resource member opens environment B', $resourceMember, 'environment.view', ['environment' => 'environments.b']),
    m17Case('outsider opens environment A', $outsider, 'environment.view', ['environment' => 'environments.a']),
    m17Case('flat member opens environment A', $flat, 'environment.view', ['environment' => 'environments.a']),
    m17Case('environment member updates environment A', $environmentMember, 'environment.update', ['environment' => 'environments.a']),
    m17Case('project member updates environment A', $projectMember, 'environment.update', ['environment' => 'environments.a']),
    m17Case('environment member deletes environment A', $environmentMember, 'environment.delete', ['environment' => 'environments.a']),
    m17Case('owner creates an environment in project A', $owner, 'environment.createInProject', ['project' => 'projects.a']),
    m17Case('project member creates an environment in project A', $projectMember, 'environment.createInProject', ['project' => 'projects.a']),
    m17Case('environment member creates an environment in project A', $environmentMember, 'environment.createInProject', ['project' => 'projects.a']),

    // Application
    m17Case('owner opens application A', $owner, 'application.view', ['application' => 'applications.a']),
    m17Case('project member opens application A', $projectMember, 'application.view', ['application' => 'applications.a']),
    m17Case('environment member opens application A', $environmentMember, 'application.view', ['application' => 'applications.a']),
    m17Case('project member opens application B', $projectMember, 'application.view', ['application' => 'applications.b']),
    m17Case('resource member opens application B', $resourceMember, 'application.view', ['application' => 'applications.b']),
    m17Case('resource member opens application A', $resourceMember, 'application.view', ['application' => 'applications.a']),
    m17Case('resource member updates application B', $resourceMember, 'application.update', ['application' => 'applications.b']),
    m17Case('environment member updates application A', $environmentMember, 'application.update', ['application' => 'applications.a']),
    m17Case('environment member deletes application A', $environmentMember, 'application.delete', ['application' => 'applications.a']),
    m17Case('project member deletes application A', $projectMember, 'application.delete', ['application' => 'applications.a']),
    m17Case('owner uploads a backup for application A', $owner, 'application.uploadBackup', ['application' => 'applications.a']),
    m17Case('environment member uploads a backup for application A', $environmentMember, 'application.uploadBackup', ['application' => 'applications.a']),
    m17Case('project member uploads a backup for application A', $projectMember, 'application.uploadBackup', ['application' => 'applications.a']),
    m17Case('resource member deploys application B', $resourceMember, 'application.deploy', ['application' => 'applications.b']),
    m17Case('environment member deploys application A', $environmentMember, 'application.deploy', ['application' => 'applications.a']),
    m17Case('flat member deploys application A', $flat, 'application.deploy', ['application' => 'applications.a']),
    m17Case('project member reads the secrets of application A', $projectMember, 'application.viewSensitive', ['application' => 'applications.a']),
    m17Case('environment member reads the secrets of application A', $environmentMember, 'application.viewSensitive', ['application' => 'applications.a']),
    m17Case('environment member manages the variables of application A', $environmentMember, 'application.manageEnvironment', ['application' => 'applications.a']),
    m17Case('project member manages the variables of application A', $projectMember, 'application.manageEnvironment', ['application' => 'applications.a']),

    // Application preview and settings
    m17Case('owner opens the preview', $owner, 'applicationPreview.view', ['application_preview' => 'application_preview']),
    m17Case('project member opens the preview', $projectMember, 'applicationPreview.view', ['application_preview' => 'application_preview']),
    m17Case('resource member opens the preview', $resourceMember, 'applicationPreview.view', ['application_preview' => 'application_preview']),
    m17Case('environment member updates the preview', $environmentMember, 'applicationPreview.update', ['application_preview' => 'application_preview']),
    m17Case('project member updates the preview', $projectMember, 'applicationPreview.update', ['application_preview' => 'application_preview']),
    m17Case('resource member deploys the preview', $resourceMember, 'applicationPreview.deploy', ['application_preview' => 'application_preview']),
    m17Case('owner creates a preview', $owner, 'applicationPreview.create'),
    m17Case('flat member creates a preview', $flat, 'applicationPreview.create'),
    m17Case('owner opens the settings of application A', $owner, 'applicationSetting.view', ['application_setting' => 'application_settings.a']),
    m17Case('project member opens the settings of application A', $projectMember, 'applicationSetting.view', ['application_setting' => 'application_settings.a']),
    m17Case('environment member updates the settings of application A', $environmentMember, 'applicationSetting.update', ['application_setting' => 'application_settings.a']),
    m17Case('project member updates the settings of application A', $projectMember, 'applicationSetting.update', ['application_setting' => 'application_settings.a']),

    // Database
    m17Case('owner opens database A', $owner, 'database.view', ['database' => 'databases.a']),
    m17Case('environment member opens database A', $environmentMember, 'database.view', ['database' => 'databases.a']),
    m17Case('project member opens database A', $projectMember, 'database.view', ['database' => 'databases.a']),
    m17Case('outsider opens database A', $outsider, 'database.view', ['database' => 'databases.a']),
    m17Case('root owner opens the instance database', $rootOwner, 'database.view', ['database' => 'databases.instance'], team: 0),
    m17Case('team owner opens the instance database', $owner, 'database.view', ['database' => 'databases.instance']),
    m17Case('root owner updates the instance database', $rootOwner, 'database.update', ['database' => 'databases.instance'], team: 0),
    m17Case('owner deploys database A', $owner, 'database.deploy', ['database' => 'databases.a']),
    m17Case('environment member deploys database A', $environmentMember, 'database.deploy', ['database' => 'databases.a']),
    m17Case('project member deploys database A', $projectMember, 'database.deploy', ['database' => 'databases.a']),
    m17Case('environment member manages database A', $environmentMember, 'database.manage', ['database' => 'databases.a']),
    m17Case('flat member manages database A', $flat, 'database.manage', ['database' => 'databases.a']),
    m17Case('project member uploads a backup for database A', $projectMember, 'database.uploadBackup', ['database' => 'databases.a']),
    m17Case('environment member uploads a backup for database A', $environmentMember, 'database.uploadBackup', ['database' => 'databases.a']),
    m17Case('environment member manages the variables of database A', $environmentMember, 'database.manageEnvironment', ['database' => 'databases.a']),
    m17Case('project member reads the secrets of database A', $projectMember, 'database.viewSensitive', ['database' => 'databases.a']),
    m17Case('environment member reads the secrets of database A', $environmentMember, 'database.viewSensitive', ['database' => 'databases.a']),
    m17Case('owner creates a database in environment A', $owner, 'database.createInEnvironment', ['environment' => 'environments.a']),
    m17Case('project member creates a database in environment A', $projectMember, 'database.createInEnvironment', ['environment' => 'environments.a']),

    // Service
    m17Case('owner opens service A', $owner, 'service.view', ['service' => 'services.a']),
    m17Case('environment member opens service A', $environmentMember, 'service.view', ['service' => 'services.a']),
    m17Case('project member opens service A', $projectMember, 'service.view', ['service' => 'services.a']),
    m17Case('resource member opens service A', $resourceMember, 'service.view', ['service' => 'services.a']),
    m17Case('environment member stops service A', $environmentMember, 'service.stop', ['service' => 'services.a']),
    m17Case('project member stops service A', $projectMember, 'service.stop', ['service' => 'services.a']),
    m17Case('environment member reads the secrets of service A', $environmentMember, 'service.viewSensitive', ['service' => 'services.a']),
    m17Case('project member reads the secrets of service A', $projectMember, 'service.viewSensitive', ['service' => 'services.a']),
    m17Case('environment member uploads a backup for service A', $environmentMember, 'service.uploadBackup', ['service' => 'services.a']),
    m17Case('environment member updates service A', $environmentMember, 'service.update', ['service' => 'services.a']),
    m17Case('project member deletes service A', $projectMember, 'service.delete', ['service' => 'services.a']),

    // Service application and database
    m17Case('owner opens the service application', $owner, 'serviceApplication.view', ['service_application' => 'service_application']),
    m17Case('environment member updates the service application', $environmentMember, 'serviceApplication.update', ['service_application' => 'service_application']),
    m17Case('project member updates the service application', $projectMember, 'serviceApplication.update', ['service_application' => 'service_application']),
    m17Case('environment member deploys the service application', $environmentMember, 'serviceApplication.deploy', ['service_application' => 'service_application']),
    m17Case('environment member deletes the service database', $environmentMember, 'serviceDatabase.delete', ['service_database' => 'service_database']),
    m17Case('project member deletes the service database', $projectMember, 'serviceDatabase.delete', ['service_database' => 'service_database']),
    m17Case('environment member uploads a backup for the service database', $environmentMember, 'serviceDatabase.uploadBackup', ['service_database' => 'service_database']),

    // Environment variables
    m17Case('owner opens a variable of application A', $owner, 'environmentVariable.view', ['environment_variable' => 'environment_variables.a']),
    m17Case('project member opens a variable of application A', $projectMember, 'environmentVariable.view', ['environment_variable' => 'environment_variables.a']),
    m17Case('project member reads a value of application A', $projectMember, 'environmentVariable.viewSensitive', ['environment_variable' => 'environment_variables.a']),
    m17Case('environment member reads a value of application A', $environmentMember, 'environmentVariable.viewSensitive', ['environment_variable' => 'environment_variables.a']),
    m17Case('environment member updates a variable of application A', $environmentMember, 'environmentVariable.update', ['environment_variable' => 'environment_variables.a']),
    m17Case('project member updates a variable of application A', $projectMember, 'environmentVariable.update', ['environment_variable' => 'environment_variables.a']),
    m17Case('environment member manages the variables of application A', $environmentMember, 'environmentVariable.manageEnvironment', ['environment_variable' => 'environment_variables.a']),

    // Shared environment variables
    m17Case('owner opens the team variable', $owner, 'sharedEnvironmentVariable.view', ['shared_variable' => 'shared_variables.team']),
    m17Case('project member opens the team variable', $projectMember, 'sharedEnvironmentVariable.view', ['shared_variable' => 'shared_variables.team']),
    m17Case('flat member opens the team variable', $flat, 'sharedEnvironmentVariable.view', ['shared_variable' => 'shared_variables.team']),
    m17Case('environment member reads the team variable', $environmentMember, 'sharedEnvironmentVariable.viewSensitive', ['shared_variable' => 'shared_variables.team']),
    m17Case('owner reads the team variable', $owner, 'sharedEnvironmentVariable.viewSensitive', ['shared_variable' => 'shared_variables.team']),
    m17Case('project member opens the project variable', $projectMember, 'sharedEnvironmentVariable.view', ['shared_variable' => 'shared_variables.project']),
    m17Case('environment member opens the project variable', $environmentMember, 'sharedEnvironmentVariable.view', ['shared_variable' => 'shared_variables.project']),
    m17Case('owner updates the project variable', $owner, 'sharedEnvironmentVariable.update', ['shared_variable' => 'shared_variables.project']),
    m17Case('project member updates the project variable', $projectMember, 'sharedEnvironmentVariable.update', ['shared_variable' => 'shared_variables.project']),
    m17Case('owner opens the environment variable', $owner, 'sharedEnvironmentVariable.view', ['shared_variable' => 'shared_variables.environment']),
    m17Case('project member opens the environment variable', $projectMember, 'sharedEnvironmentVariable.view', ['shared_variable' => 'shared_variables.environment']),
    m17Case('environment member updates the environment variable', $environmentMember, 'sharedEnvironmentVariable.update', ['shared_variable' => 'shared_variables.environment']),
    m17Case('owner updates the server variable', $owner, 'sharedEnvironmentVariable.update', ['shared_variable' => 'shared_variables.server']),
    m17Case('environment member updates the server variable', $environmentMember, 'sharedEnvironmentVariable.update', ['shared_variable' => 'shared_variables.server']),

    // Resource creation
    m17Case('owner uses a team credential', $owner, 'resourceCreate.useTeamCredentials'),
    m17Case('project member uses a team credential', $projectMember, 'resourceCreate.useTeamCredentials'),
    m17Case('environment member uses a team credential', $environmentMember, 'resourceCreate.useTeamCredentials'),
    m17Case('owner uses a build server', $owner, 'resourceCreate.useBuildServers'),
    m17Case('environment member uses a build server', $environmentMember, 'resourceCreate.useBuildServers'),

    // Scheduled tasks
    m17Case('owner opens the task of application A', $owner, 'scheduledTask.view', ['scheduled_task' => 'scheduled_tasks.application']),
    m17Case('project member opens the task of application A', $projectMember, 'scheduledTask.view', ['scheduled_task' => 'scheduled_tasks.application']),
    m17Case('resource member opens the task of application A', $resourceMember, 'scheduledTask.view', ['scheduled_task' => 'scheduled_tasks.application']),
    m17Case('environment member updates the task of application A', $environmentMember, 'scheduledTask.update', ['scheduled_task' => 'scheduled_tasks.application']),
    m17Case('project member updates the task of application A', $projectMember, 'scheduledTask.update', ['scheduled_task' => 'scheduled_tasks.application']),
    m17Case('environment member deletes the task of application A', $environmentMember, 'scheduledTask.delete', ['scheduled_task' => 'scheduled_tasks.application']),
    m17Case('owner opens the task of the service', $owner, 'scheduledTask.view', ['scheduled_task' => 'scheduled_tasks.service']),
    m17Case('project member opens the task of the service', $projectMember, 'scheduledTask.view', ['scheduled_task' => 'scheduled_tasks.service']),
    m17Case('resource member opens the task of the service', $resourceMember, 'scheduledTask.view', ['scheduled_task' => 'scheduled_tasks.service']),

    // Server
    m17Case('owner opens server A', $owner, 'server.view', ['server' => 'servers.a']),
    m17Case('outsider opens server A', $outsider, 'server.view', ['server' => 'servers.a']),
    m17Case('owner reads the server variables', $owner, 'server.viewSharedVariables', ['server' => 'servers.a']),
    m17Case('project member reads the server variables', $projectMember, 'server.viewSharedVariables', ['server' => 'servers.a']),
    m17Case('owner updates server A', $owner, 'server.update', ['server' => 'servers.a']),
    m17Case('admin updates server A', $admin, 'server.update', ['server' => 'servers.a']),
    m17Case('flat member updates server A', $flat, 'server.update', ['server' => 'servers.a']),
    m17Case('owner transfers server A', $owner, 'server.transfer', ['server' => 'servers.a']),
    m17Case('admin transfers server A', $admin, 'server.transfer', ['server' => 'servers.a']),
    m17Case('owner deletes server A', $owner, 'server.delete', ['server' => 'servers.a']),
    m17Case('owner manages the proxy of server A', $owner, 'server.manageProxy', ['server' => 'servers.a']),
    m17Case('project member manages the proxy of server A', $projectMember, 'server.manageProxy', ['server' => 'servers.a']),
    m17Case('owner places a resource on server A', $owner, 'server.placeResource', ['server' => 'servers.a']),
    m17Case('project member places a resource on server A', $projectMember, 'server.placeResource', ['server' => 'servers.a']),
    m17Case('environment member places a resource on server A', $environmentMember, 'server.placeResource', ['server' => 'servers.a']),
    m17Case('resource member places a resource on server A', $resourceMember, 'server.placeResource', ['server' => 'servers.a']),
    m17Case('flat member places a resource on server A', $flat, 'server.placeResource', ['server' => 'servers.a']),
    m17Case('environment member places a resource on the Coolify host', $environmentMember, 'server.placeResource', ['server' => 'servers.root']),
    m17Case('team owner places a resource on the Coolify host', $owner, 'server.placeResource', ['server' => 'servers.root']),
    m17Case('root owner places a resource on the Coolify host', $rootOwner, 'server.placeResource', ['server' => 'servers.root'], team: 0),

    // Private keys
    m17Case('owner opens a server key', $owner, 'privateKey.view', ['private_key' => 'private_keys.a']),
    m17Case('outsider opens a server key', $outsider, 'privateKey.view', ['private_key' => 'private_keys.a']),
    m17Case('owner updates a server key', $owner, 'privateKey.update', ['private_key' => 'private_keys.a']),
    m17Case('flat member updates a server key', $flat, 'privateKey.update', ['private_key' => 'private_keys.a']),
    m17Case('outsider updates a server key', $outsider, 'privateKey.update', ['private_key' => 'private_keys.a']),
    m17Case('root owner opens the system key', $rootOwner, 'privateKey.view', ['private_key' => 'private_keys.root'], team: 0),
    m17Case('team owner opens the system key', $owner, 'privateKey.view', ['private_key' => 'private_keys.root']),
    m17Case('root owner updates the system key', $rootOwner, 'privateKey.update', ['private_key' => 'private_keys.root'], team: 0),
    m17Case('root owner creates a key', $rootOwner, 'privateKey.create', team: 0),
    m17Case('flat member creates a key', $flat, 'privateKey.create'),

    // S3 storage
    m17Case('owner opens the S3 storage', $owner, 's3Storage.view', ['s3_storage' => 's3_storage']),
    m17Case('outsider opens the S3 storage', $outsider, 's3Storage.view', ['s3_storage' => 's3_storage']),
    m17Case('owner updates the S3 storage', $owner, 's3Storage.update', ['s3_storage' => 's3_storage']),
    m17Case('flat member updates the S3 storage', $flat, 's3Storage.update', ['s3_storage' => 's3_storage']),
    m17Case('outsider updates the S3 storage', $outsider, 's3Storage.update', ['s3_storage' => 's3_storage']),
    m17Case('outsider deletes the S3 storage', $outsider, 's3Storage.delete', ['s3_storage' => 's3_storage']),

    // Integration tokens
    m17Case('owner opens the integration token', $owner, 'integrationToken.view', ['integration_token' => 'integration_token']),
    m17Case('flat member opens the integration token', $flat, 'integrationToken.view', ['integration_token' => 'integration_token']),
    m17Case('owner lists the integration tokens', $owner, 'integrationToken.viewAny'),
    m17Case('flat member lists the integration tokens', $flat, 'integrationToken.viewAny'),
    m17Case('owner updates the integration token', $owner, 'integrationToken.update', ['integration_token' => 'integration_token']),

    // API tokens
    m17Case('owner opens the token of a member', $owner, 'apiToken.view', ['api_token' => 'tokens.600']),
    m17Case('flat member opens their token', $flat, 'apiToken.view', ['api_token' => 'tokens.600']),
    m17Case('flat member opens the token of another member', $flat, 'apiToken.view', ['api_token' => 'tokens.601']),
    m17Case('flat member updates their token', $flat, 'apiToken.update', ['api_token' => 'tokens.600']),
    m17Case('flat member deletes their token', $flat, 'apiToken.delete', ['api_token' => 'tokens.600']),
    m17Case('project member hands out write permissions', $projectMember, 'apiToken.useWrite'),
    m17Case('project member hands out root permissions', $projectMember, 'apiToken.useRoot'),
    m17Case('resource member hands out deploy permissions', $resourceMember, 'apiToken.useDeploy'),
    m17Case('environment member hands out write permissions', $environmentMember, 'apiToken.useWrite'),
    m17Case('flat member hands out write permissions', $flat, 'apiToken.useWrite'),
    m17Case('admin hands out write permissions', $admin, 'apiToken.useWrite'),

    // Git sources
    m17Case('owner opens the GitHub source', $owner, 'gitApp.view', ['git_app' => 'github_app']),
    m17Case('outsider opens the GitHub source', $outsider, 'gitApp.view', ['git_app' => 'github_app']),
    m17Case('flat member updates the GitHub source', $flat, 'gitApp.update', ['git_app' => 'github_app']),
    m17Case('owner updates the GitHub source', $owner, 'gitApp.update', ['git_app' => 'github_app']),
    m17Case('outsider opens the shared GitLab source', $outsider, 'gitApp.view', ['git_app' => 'gitlab_app']),
    m17Case('owner updates the shared GitLab source', $owner, 'gitApp.update', ['git_app' => 'gitlab_app']),
    m17Case('root owner updates the shared GitLab source', $rootOwner, 'gitApp.update', ['git_app' => 'gitlab_app'], team: 0),
    m17Case('owner creates a git source', $owner, 'gitApp.create'),
    m17Case('flat member creates a git source', $flat, 'gitApp.create'),
    m17Case('root owner shares a git source', $rootOwner, 'gitApp.makeSystemWide', team: 0),
    m17Case('owner shares a git source', $owner, 'gitApp.makeSystemWide'),

    // Cloud provider tokens and cloud-init scripts
    m17Case('owner opens the cloud token', $owner, 'cloudProviderToken.view', ['cloud_provider_token' => 'cloud_provider_token']),
    m17Case('flat member opens the cloud token', $flat, 'cloudProviderToken.view', ['cloud_provider_token' => 'cloud_provider_token']),
    m17Case('owner updates the cloud token', $owner, 'cloudProviderToken.update', ['cloud_provider_token' => 'cloud_provider_token']),
    m17Case('flat member lists the cloud tokens', $flat, 'cloudProviderToken.viewAny'),
    m17Case('owner opens the cloud-init script', $owner, 'cloudInitScript.view', ['cloud_init_script' => 'cloud_init_script']),
    m17Case('flat member updates the cloud-init script', $flat, 'cloudInitScript.update', ['cloud_init_script' => 'cloud_init_script']),

    // Tags
    m17Case('owner opens tag A', $owner, 'tag.view', ['tag' => 'tags.a']),
    m17Case('outsider opens tag A', $outsider, 'tag.view', ['tag' => 'tags.a']),
    m17Case('owner creates a tag', $owner, 'tag.create'),
    m17Case('flat member creates a tag', $flat, 'tag.create'),
    m17Case('owner updates tag A', $owner, 'tag.update', ['tag' => 'tags.a']),
    m17Case('flat member updates tag A', $flat, 'tag.update', ['tag' => 'tags.a']),

    // Notification settings
    m17Case('owner opens the notification settings', $owner, 'notification.view'),
    m17Case('outsider opens the notification settings', $outsider, 'notification.view'),
    m17Case('owner updates the notification settings', $owner, 'notification.update'),
    m17Case('flat member updates the notification settings', $flat, 'notification.update'),

    // Instance settings
    m17Case('root owner opens the instance settings', $rootOwner, 'instanceSettings.view', team: 0),
    m17Case('team owner opens the instance settings', $owner, 'instanceSettings.view'),
    m17Case('root owner updates the instance settings', $rootOwner, 'instanceSettings.update', team: 0),

    // Docker destinations
    m17Case('owner opens the destination', $owner, 'docker.view', ['destination' => 'destinations.a']),
    m17Case('outsider opens the destination', $outsider, 'docker.view', ['destination' => 'destinations.a']),
    m17Case('owner updates the destination', $owner, 'docker.update', ['destination' => 'destinations.a']),
    m17Case('flat member updates the destination', $flat, 'docker.update', ['destination' => 'destinations.a']),

    // The API token of the request narrows the member access
    m17Case('flat member opens project A with a token for project B', $flat, 'project.view', ['project' => 'projects.a'], token: 605),
    m17Case('flat member opens project B with a token for project B', $flat, 'project.view', ['project' => 'projects.b'], token: 605),
    m17Case('project member opens project A with a token for project A', $projectMember, 'project.view', ['project' => 'projects.a'], token: 601),
    m17Case('project member opens project A with a token for project B', $projectMember, 'project.view', ['project' => 'projects.a'], token: 605),
    m17Case('project member updates project A with a team-wide write token', $projectMember, 'project.update', ['project' => 'projects.a'], token: 603),
    m17Case('project member opens application A with a token for project A', $projectMember, 'application.view', ['application' => 'applications.a'], token: 601),
    m17Case('environment member updates application A with a token for environment A', $environmentMember, 'application.update', ['application' => 'applications.a'], token: 602),
    m17Case('environment member deploys application A with a token for environment A', $environmentMember, 'application.deploy', ['application' => 'applications.a'], token: 602),
    m17Case('resource member opens application B with a token for application B', $resourceMember, 'application.view', ['application' => 'applications.b'], token: 604),
    m17Case('resource member deploys application B with a token for application B', $resourceMember, 'application.deploy', ['application' => 'applications.b'], token: 604),
    m17Case('flat member reads the team variables with a token for project B', $flat, 'team.viewSharedVariables', token: 605),
];
