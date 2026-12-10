<?php

/**
 * Requests of the MCP tool area (task X-04b).
 *
 * One call per tool, through POST /mcp, as an MCP client sends it. The cases
 * use the seeded resources, and the tools that need a server or a provider
 * answer their deterministic validation or not-found path.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$headers = [
    'Accept' => 'application/json, text/event-stream',
    'Content-Type' => 'application/json',
];

$tokens = [
    'full' => $headers + ['Authorization' => 'Bearer {{tokens.full}}'],
    'read' => $headers + ['Authorization' => 'Bearer {{tokens.read}}'],
    'deploy' => $headers + ['Authorization' => 'Bearer {{tokens.deploy}}'],
    'sensitive' => $headers + ['Authorization' => 'Bearer {{tokens.sensitive}}'],
    'other' => $headers + ['Authorization' => 'Bearer {{tokens.other}}'],
];

$call = static function (string $token, string $tool, array $arguments = []) use ($tokens): array {
    return [
        'name' => str_replace('_', '-', $tool.'-'.($arguments['action'] ?? 'call')),
        'method' => 'POST',
        'path' => '/mcp',
        'headers' => $tokens[$token],
        'body' => json_encode([
            'jsonrpc' => '2.0',
            'id' => 1,
            'method' => 'tools/call',
            'params' => ['name' => $tool, 'arguments' => (object) $arguments],
        ], JSON_UNESCAPED_SLASHES),
    ];
};

$project = '{{project}}';
$environment = '{{environment}}';
$server = '{{server}}';
$destination = '{{destination}}';
$application = '{{application}}';
$service = '{{service}}';
$serviceApplication = '{{service_application}}';
$serviceDatabase = '{{service_database}}';
$database = '{{database}}';
$backup = '{{backup}}';
$task = '{{task}}';
$githubApp = '{{github_app}}';

return [
    $call('full', 'cloud_provider', ['action' => 'list_tokens']),
    $call('full', 'create_application', ['action' => 'public']),
    $call('full', 'create_database', ['action' => 'postgresql']),
    $call('full', 'create_service', ['action' => 'template']),
    $call('full', 'docker_cleanup', ['action' => 'get', 'uuid' => $server]),
    $call('read', 'get_application_preview', ['action' => 'get', 'uuid' => $application, 'pull_request_id' => 12]),
    $call('read', 'get_database_import', ['action' => 'get', 'resource' => 'database', 'uuid' => $database, 'activity_id' => 'missing']),
    $call('sensitive', 'get_env_values', ['action' => 'list', 'resource' => 'application', 'uuid' => $application]),
    $call('read', 'get_vulnerabilities', ['action' => 'list']),
    $call('read', 'list_audit_events', ['action' => 'list', 'data' => ['source' => 'ui']]),
    $call('read', 'list_rollback_images', ['action' => 'list', 'uuid' => $application]),
    $call('full', 'manage_application', ['action' => 'update', 'uuid' => 'x04bmissing', 'data' => ['name' => 'x']]),
    $call('full', 'manage_backup', ['action' => 'create', 'uuid' => 'x04bmissing', 'data' => ['frequency' => '0 0 * * *']]),
    $call('full', 'manage_cloudflare_tunnel', ['action' => 'get', 'uuid' => 'x04bmissing']),
    $call('full', 'manage_database', ['action' => 'update', 'uuid' => 'x04bmissing', 'data' => ['name' => 'x']]),
    $call('full', 'manage_destination', ['action' => 'update', 'uuid' => 'x04bmissing', 'data' => ['name' => 'x']]),
    $call('full', 'manage_dns', ['action' => 'status', 'resource' => 'application', 'uuid' => $application]),
    $call('full', 'manage_env', ['action' => 'create', 'resource' => 'application', 'uuid' => 'x04bmissing', 'data' => ['key' => 'X04B', 'value' => '1']]),
    $call('read', 'manage_git_source', ['action' => 'list', 'resource' => 'github']),
    $call('full', 'manage_image_scanning', ['action' => 'get_server', 'uuid' => $server]),
    $call('read', 'manage_integration_tokens', ['action' => 'list']),
    $call('read', 'manage_notifications', ['action' => 'get', 'resource' => 'discord']),
    $call('full', 'manage_preview', ['action' => 'create', 'uuid' => 'x04bmissing', 'data' => ['pull_request_id' => 1]]),
    $call('read', 'manage_private_key', ['action' => 'list']),
    $call('full', 'manage_project', ['action' => 'create', 'data' => []]),
    $call('full', 'manage_proxy', ['action' => 'get', 'uuid' => $server]),
    $call('sensitive', 'manage_registry', ['action' => 'list', 'uuid' => 'x04bmissing']),
    $call('read', 'manage_s3_storage', ['action' => 'list']),
    $call('full', 'manage_scheduled_task', ['action' => 'create', 'resource' => 'application', 'uuid' => 'x04bmissing', 'data' => ['name' => 'x', 'command' => 'x', 'frequency' => '0 0 * * *']]),
    $call('read', 'manage_secret_manager', ['action' => 'get', 'resource' => 'application', 'uuid' => $application]),
    $call('full', 'manage_server', ['action' => 'update', 'uuid' => 'x04bmissing', 'data' => ['name' => 'x']]),
    $call('full', 'manage_service', ['action' => 'update', 'uuid' => 'x04bmissing', 'data' => ['name' => 'x']]),
    $call('full', 'manage_shared_env', ['action' => 'create', 'resource' => 'team', 'data' => []]),
    $call('full', 'manage_storage', ['action' => 'create', 'resource' => 'application', 'uuid' => 'x04bmissing', 'data' => ['type' => 'persistent', 'name' => 'x', 'mount_path' => '/x']]),
    $call('full', 'manage_tags', ['action' => 'create', 'data' => []]),
    $call('full', 'rollback_application', ['action' => 'rollback', 'uuid' => 'x04bmissing', 'data' => ['commit' => 'abc'], 'confirm' => true]),
    $call('read', 'get_destination', ['uuid' => $destination]),
    $call('read', 'get_environment', ['project_uuid' => $project, 'environment_name_or_uuid' => 'production']),
    $call('read', 'get_server_domains', ['uuid' => $server]),
    $call('read', 'get_server_resources', ['uuid' => $server]),
    $call('read', 'get_server_metrics', ['server_uuid' => $server]),
    $call('read', 'get_service_application', ['service_uuid' => $service, 'uuid' => $serviceApplication]),
    $call('read', 'get_service_database', ['service_uuid' => $service, 'uuid' => $serviceDatabase]),
    $call('read', 'list_application_previews', ['uuid' => $application]),
    $call('read', 'list_backup_executions', ['database_uuid' => $database, 'scheduled_backup_uuid' => $backup]),
    $call('read', 'list_database_backups', ['uuid' => $database]),
    $call('read', 'list_github_apps', []),
    $call('read', 'list_github_repositories', ['github_app_uuid' => $githubApp]),
    $call('read', 'list_github_branches', ['github_app_uuid' => $githubApp, 'owner' => 'example', 'repo' => 'mcp-app']),
    $call('read', 'list_resource_tags', ['resource' => 'application', 'uuid' => $application]),
    $call('read', 'list_resources', []),
    $call('read', 'list_scheduled_tasks', ['resource' => 'application', 'uuid' => $application]),
    $call('read', 'list_scheduled_task_executions', ['resource' => 'application', 'uuid' => $application, 'task_uuid' => $task]),
    $call('read', 'list_service_applications', ['uuid' => $service]),
    $call('read', 'list_service_databases', ['uuid' => $service]),
    $call('read', 'list_service_templates', ['per_page' => 5]),
    $call('read', 'list_storages', ['resource' => 'application', 'uuid' => $application]),
    $call('read', 'list_unhealthy_resources', ['sample_only' => true]),
    $call('deploy', 'control', ['resource' => 'application', 'action' => 'bogus', 'uuid' => $application]),
    $call('deploy', 'deploy', []),
    $call('deploy', 'cancel_deployment', ['uuid' => 'x04bmissing']),
    $call('sensitive', 'get_logs', ['resource' => 'application', 'uuid' => $application]),
];
