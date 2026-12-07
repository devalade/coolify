<?php

/**
 * Builds the M-05 model rows (applications, their settings, previews, and
 * deployment queue) with the real PHP models and their casts. The Go test
 * inserts the raw attributes, reads them through its models, updates them,
 * creates rows through Go, and asks verify_rows.php to read all of it back.
 *
 * Usage:
 *   php generate_rows.php /path/to/vendor/autoload.php > php_rows.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$appKey = 'base64:'.base64_encode(random_bytes(32));
putenv('APP_KEY='.$appKey);
$_ENV['APP_KEY'] = $appKey;
$_SERVER['APP_KEY'] = $appKey;
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\ApplicationSetting;
use App\Models\Environment;
use App\Models\GithubApp;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;

$createdAt = '2026-12-06 10:11:12';
$prior = '2026-12-05 08:09:10';

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'description' => 'Owns the applications',
    'personal_team' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$project = new Project;
$project->forceFill([
    'id' => 21,
    'uuid' => 'projectpublicid000021',
    'name' => 'Storefront',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$environment = new Environment;
$environment->forceFill([
    'id' => 31,
    'name' => 'production',
    'project_id' => 21,
    'uuid' => 'environmentpublicid00031',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$server = new Server;
$server->forceFill([
    'id' => 12,
    'uuid' => 'serverpublicid00000012',
    'name' => 'Primary',
    'ip' => '10.0.0.5',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 0,
    'proxy' => ['type' => 'TRAEFIK'],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'sentinel_updated_at' => $createdAt,
]);

$secondServer = new Server;
$secondServer->forceFill([
    'id' => 13,
    'uuid' => 'serverpublicid00000013',
    'name' => 'Replica',
    'ip' => '10.0.0.6',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 0,
    'proxy' => ['type' => 'TRAEFIK'],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'sentinel_updated_at' => $createdAt,
]);

$destination = new StandaloneDocker;
$destination->forceFill([
    'id' => 21,
    'uuid' => 'destinationpublicid00021',
    'name' => 'coolify',
    'network' => 'coolify',
    'server_id' => 12,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$secondDestination = new StandaloneDocker;
$secondDestination->forceFill([
    'id' => 22,
    'uuid' => 'destinationpublicid00022',
    'name' => 'coolify-replica',
    'network' => 'coolify-replica',
    'server_id' => 13,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$source = new GithubApp;
$source->forceFill([
    'id' => 3,
    'uuid' => 'githubapppublicid00003',
    'name' => 'Acme GitHub App',
    'api_url' => 'https://api.github.com',
    'html_url' => 'https://github.com',
    'is_public' => false,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$application = new Application;
// The status setter and getter read the additional servers relation, which a
// row built with forceFill has not loaded and an in-memory database cannot
// answer. Set the same relation the database would give it.
$application->setRelation('additional_servers', collect());
$application->forceFill([
    'id' => 101,
    'uuid' => 'applicationpublicid0101',
    'name' => 'Storefront',
    'description' => 'The shop',
    'fqdn' => 'https://shop.example.com,https://www.shop.example.com:8443',
    'domain_port_overrides' => ['https://www.shop.example.com' => 8443],
    'noindex_domains' => ['https://shop.example.com'],
    'domain_dns_statuses' => ['https://shop.example.com' => ['status' => 'ok', 'checked_at' => '2026-12-06T00:00:00Z']],
    'docker_compose_image_overrides' => ['web' => 'nginx:alpine'],
    'git_repository' => 'acme/storefront',
    'git_branch' => 'main',
    'git_commit_sha' => 'abc123def456',
    'build_pack' => 'nixpacks',
    'base_directory' => '/app',
    'publish_directory' => '/dist',
    'ports_exposes' => '3000,3001',
    'ports_mappings' => '8080:80,8443:443',
    'health_check_enabled' => true,
    'health_check_path' => '/health',
    'health_check_interval' => 7,
    'limits_memory' => '512m',
    'status' => 'running (healthy)',
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 21,
    'source_type' => 'App\\Models\\GithubApp',
    'source_id' => 3,
    'environment_id' => 31,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'last_online_at' => $createdAt,
    'manual_webhook_secret_github' => 'github-secret-101',
    'manual_webhook_secret_gitlab' => 'gitlab-secret-101',
    'manual_webhook_secret_bitbucket' => 'bitbucket-secret-101',
    'manual_webhook_secret_gitea' => 'gitea-secret-101',
    'http_basic_auth_password' => 'basic-secret-101',
    'git_https_password' => 'git-secret-101',
    'is_http_basic_auth_enabled' => true,
    'http_basic_auth_username' => 'shop',
    'http_basic_auth_hash_algorithm' => 'argon2id',
    'custom_nginx_configuration' => 'server { listen 80; }',
    'custom_network_aliases' => ['api', 'worker'],
    'watch_paths' => "src/**\n!src/docs/**",
    'restart_count' => 2,
    'max_restart_count' => 4,
    'restart_limit_reached' => false,
    'container_present' => true,
    'last_restart_at' => $prior,
    'last_restart_type' => 'crash',
    'is_maintenance_enabled' => true,
    'maintenance_page' => '<html>back soon</html>',
    'redirect' => 'both',
    'compose_parsing_version' => '5',
]);

$legacy = new Application;
$legacy->setRelation('additional_servers', collect());
$legacy->forceFill([
    'id' => 102,
    'uuid' => 'applicationpublicid0102',
    'name' => 'Legacy',
    'git_repository' => 'acme/legacy',
    'git_branch' => 'main',
    'git_commit_sha' => 'HEAD',
    'build_pack' => 'dockercompose',
    'docker_compose_raw' => "services:\n  web:\n    image: nginx",
    'docker_compose_domains' => '{"web":{"domain":"https://legacy.example.com"}}',
    'status' => 'exited:unhealthy',
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 21,
    'private_key_id' => 0,
    'environment_id' => 31,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'last_online_at' => $prior,
    'deleted_at' => $createdAt,
    'restart_limit_reached' => true,
    'container_present' => true,
    'max_restart_count' => 2,
]);

$worker = new Application;
$worker->setRelation('additional_servers', collect());
$worker->forceFill([
    'id' => 103,
    'uuid' => 'applicationpublicid0103',
    'name' => 'Worker',
    'git_repository' => 'acme/worker',
    'git_branch' => 'trunk',
    'git_commit_sha' => 'HEAD',
    'build_pack' => 'dockerfile',
    'dockerfile' => 'FROM alpine',
    'dockerfile_location' => '/Dockerfile',
    'status' => 'exited:unhealthy',
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 21,
    'private_key_id' => 7,
    'environment_id' => 31,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'last_online_at' => $prior,
    'container_present' => true,
    'restart_limit_reached' => false,
]);

$settings = new ApplicationSetting;
$settings->forceFill([
    'id' => 201,
    'application_id' => 101,
    'is_git_submodules_enabled' => false,
    'is_auto_deploy_enabled' => true,
    'is_force_https_enabled' => false,
    'is_preview_deployments_enabled' => false,
    'is_pr_deployments_public_enabled' => true,
    'is_log_drain_enabled' => true,
    'is_gpu_enabled' => true,
    'gpu_driver' => 'nvidia',
    'gpu_count' => '2',
    'gpu_device_ids' => '0,1',
    'gpu_options' => 'capabilities=compute,utility',
    'is_stripprefix_enabled' => false,
    'is_gzip_enabled' => false,
    'is_build_server_enabled' => true,
    'redact_all_env_values_in_logs' => false,
    'image_builds_by_team' => true,
    'docker_images_to_keep' => 5,
    'is_image_scan_enabled' => false,
    'traefik_certificate_resolver' => 'letsencrypt',
    'custom_container_name_prefix' => 'shop',
    'stop_grace_period' => 45,
    'rolling_update_drain_seconds' => 400,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$legacySettings = new ApplicationSetting;
$legacySettings->forceFill([
    'id' => 202,
    'application_id' => 102,
    'is_preview_deployments_enabled' => true,
    'is_pr_deployments_public_enabled' => true,
    'is_image_scan_enabled' => true,
    'stop_grace_period' => null,
    'rolling_update_drain_seconds' => 0,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$workerSettings = new ApplicationSetting;
$workerSettings->forceFill([
    'id' => 203,
    'application_id' => 103,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

// The is_static setter publishes port 80 on a saved application, so the row is
// filled with the raw attribute the database would hold instead.
$settings->setRawAttributes(array_merge($settings->getAttributes(), ['is_static' => true]));
$legacySettings->setRawAttributes(array_merge($legacySettings->getAttributes(), ['is_static' => false]));
$workerSettings->setRawAttributes(array_merge($workerSettings->getAttributes(), ['is_static' => false]));

$preview = new ApplicationPreview;
$preview->forceFill([
    'id' => 301,
    'uuid' => 'previewpublicid00301',
    'application_id' => 101,
    'pull_request_id' => 7,
    'pull_request_html_url' => 'https://github.com/acme/storefront/pull/7',
    'pull_request_issue_comment_id' => '99',
    'fqdn' => 'https://7.shop.example.com:9443',
    'status' => 'running:healthy',
    'git_type' => 'github',
    'domain_dns_statuses' => ['https://7.shop.example.com' => ['status' => 'ok']],
    'domain_port_overrides' => ['https://7.shop.example.com' => 9443],
    'keeps_production_values' => true,
    'is_same_repository' => true,
    'max_restart_count' => 3,
    'restart_count' => 1,
    'last_online_at' => $createdAt,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$secondPreview = new ApplicationPreview;
$secondPreview->forceFill([
    'id' => 302,
    'uuid' => 'previewpublicid00302',
    'application_id' => 101,
    'pull_request_id' => 8,
    'pull_request_html_url' => 'https://github.com/acme/storefront/pull/8',
    'fqdn' => null,
    'status' => 'exited',
    'keeps_production_values' => false,
    'is_same_repository' => false,
    'max_restart_count' => 0,
    'restart_count' => 0,
    'last_online_at' => $prior,
    'created_at' => $prior,
    'updated_at' => $prior,
]);

$deletedPreview = new ApplicationPreview;
$deletedPreview->forceFill([
    'id' => 303,
    'uuid' => 'previewpublicid00303',
    'application_id' => 101,
    'pull_request_id' => 9,
    'pull_request_html_url' => 'https://github.com/acme/storefront/pull/9',
    'status' => 'exited',
    'max_restart_count' => 0,
    'restart_count' => 0,
    'last_online_at' => $prior,
    'created_at' => $prior,
    'updated_at' => $prior,
    'deleted_at' => $createdAt,
]);

$deployment = new ApplicationDeploymentQueue;
$deployment->forceFill([
    'id' => 401,
    'application_id' => '101',
    'deployment_uuid' => 'deploy-401',
    'pull_request_id' => 0,
    'force_rebuild' => false,
    'commit' => 'abc123def456',
    'status' => 'finished',
    'is_webhook' => true,
    'created_at' => $prior,
    'updated_at' => $createdAt,
    'logs' => json_encode([
        ['name' => 'build', 'output' => 'line one'],
        ['name' => 'deploy', 'output' => 'done'],
    ]),
    'server_id' => 12,
    'application_name' => 'Storefront',
    'server_name' => 'Primary',
    'deployment_url' => 'https://coolify.example.com/deploy/401',
    'destination_id' => '21',
    'only_this_server' => false,
    'rollback' => false,
    'commit_message' => 'Fix <script> & ship',
    'is_api' => true,
    'is_mcp' => false,
    'finished_at' => $createdAt,
    'deploy_started_at' => $prior,
    'configuration_snapshot' => ['build_pack' => 'nixpacks', 'fqdn' => 'https://shop.example.com'],
    'configuration_diff' => [['key' => 'fqdn', 'old' => null, 'new' => 'https://shop.example.com']],
    'scan_gate_result' => ['blocked' => true, 'error' => 'critical CVE'],
]);

$queued = new ApplicationDeploymentQueue;
$queued->forceFill([
    'id' => 402,
    'application_id' => '101',
    'deployment_uuid' => 'deploy-402',
    'pull_request_id' => 7,
    'commit' => 'def789',
    'status' => 'queued',
    'is_webhook' => false,
    'created_at' => $prior,
    'updated_at' => $prior,
    'commit_message' => null,
    'is_api' => false,
    'is_mcp' => false,
    'scan_gate_result' => ['error' => 'scanner down'],
]);

$failed = new ApplicationDeploymentQueue;
$failed->forceFill([
    'id' => 403,
    'application_id' => '102',
    'deployment_uuid' => 'deploy-403',
    'pull_request_id' => 0,
    'commit' => 'aaa111',
    'status' => 'failed',
    'is_webhook' => false,
    'created_at' => $prior,
    'updated_at' => $prior,
    'finished_at' => $prior,
    'is_api' => false,
    'is_mcp' => false,
    'scan_gate_result' => ['blocked' => false],
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

// The status accessor reads the additional servers relation, which a row built
// with forceFill has not loaded and an in-memory database cannot answer. Set the
// same relation the database would give it.
$application->setRelation('additional_servers', collect());
$legacy->setRelation('additional_servers', collect());
$worker->setRelation('additional_servers', collect([
    (object) ['pivot' => (object) ['status' => 'running:healthy']],
]));

$rows = [
    'teams' => [
        ['id' => 9, 'raw' => $team->getAttributes(), 'plain' => $plain(['name'], $team)],
    ],
    'projects' => [
        ['id' => 21, 'raw' => $project->getAttributes(), 'plain' => $plain(['uuid', 'name', 'team_id'], $project)],
    ],
    'environments' => [
        ['id' => 31, 'raw' => $environment->getAttributes(), 'plain' => $plain(['uuid', 'name', 'project_id'], $environment)],
    ],
    'servers' => [
        ['id' => 12, 'raw' => $server->getAttributes(), 'plain' => $plain(['uuid', 'name', 'ip', 'port', 'user'], $server)],
        ['id' => 13, 'raw' => $secondServer->getAttributes(), 'plain' => $plain(['uuid', 'name', 'ip', 'port', 'user'], $secondServer)],
    ],
    'standalone_dockers' => [
        ['id' => 21, 'raw' => $destination->getAttributes(), 'plain' => $plain(['uuid', 'name', 'network', 'server_id'], $destination)],
        ['id' => 22, 'raw' => $secondDestination->getAttributes(), 'plain' => $plain(['uuid', 'name', 'network', 'server_id'], $secondDestination)],
    ],
    'github_apps' => [
        ['id' => 3, 'raw' => $source->getAttributes(), 'plain' => $plain(['uuid', 'name', 'is_public', 'team_id'], $source)],
    ],
    'applications' => [
        [
            'id' => 101,
            'raw' => $application->getAttributes(),
            'plain' => $plain([
                'uuid', 'name', 'description', 'fqdn', 'domain_port_overrides', 'noindex_domains',
                'domain_dns_statuses', 'docker_compose_image_overrides', 'git_repository',
                'git_branch', 'git_commit_sha', 'build_pack', 'base_directory',
                'publish_directory', 'ports_exposes', 'ports_mappings', 'health_check_enabled',
                'health_check_path', 'health_check_interval', 'limits_memory', 'status',
                'destination_type', 'destination_id', 'source_type', 'source_id',
                'private_key_id', 'environment_id', 'created_at', 'updated_at', 'last_online_at',
                'manual_webhook_secret_github', 'manual_webhook_secret_gitlab',
                'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea',
                'http_basic_auth_password', 'git_https_password', 'is_http_basic_auth_enabled',
                'http_basic_auth_username', 'http_basic_auth_hash_algorithm',
                'custom_nginx_configuration', 'custom_network_aliases', 'watch_paths',
                'restart_count', 'max_restart_count', 'restart_limit_reached', 'container_present',
                'last_restart_at', 'last_restart_type', 'is_maintenance_enabled',
                'maintenance_page', 'redirect', 'compose_parsing_version',
            ], $application),
        ],
        [
            'id' => 102,
            'raw' => $legacy->getAttributes(),
            'plain' => $plain([
                'uuid', 'name', 'fqdn', 'git_repository', 'build_pack', 'docker_compose_raw',
                'docker_compose_domains', 'status', 'destination_type', 'destination_id',
                'private_key_id', 'environment_id', 'deleted_at', 'restart_limit_reached',
                'container_present', 'max_restart_count',
            ], $legacy),
        ],
        [
            'id' => 103,
            'raw' => $worker->getAttributes(),
            'plain' => $plain([
                'uuid', 'name', 'git_repository', 'git_branch', 'git_commit_sha', 'build_pack',
                'dockerfile', 'dockerfile_location', 'status', 'destination_type',
                'destination_id', 'private_key_id', 'environment_id', 'container_present',
                'restart_limit_reached',
            ], $worker),
        ],
    ],
    'application_settings' => [
        [
            'id' => 201,
            'raw' => $settings->getAttributes(),
            'plain' => $plain([
                'application_id', 'is_static', 'is_git_submodules_enabled', 'is_auto_deploy_enabled',
                'is_force_https_enabled', 'is_preview_deployments_enabled',
                'is_pr_deployments_public_enabled', 'is_log_drain_enabled', 'is_gpu_enabled',
                'gpu_driver', 'gpu_count', 'gpu_device_ids', 'gpu_options',
                'is_stripprefix_enabled', 'is_gzip_enabled', 'is_build_server_enabled',
                'redact_all_env_values_in_logs', 'image_builds_by_team', 'docker_images_to_keep',
                'is_image_scan_enabled', 'traefik_certificate_resolver',
                'custom_container_name_prefix', 'stop_grace_period',
                'rolling_update_drain_seconds', 'created_at', 'updated_at',
            ], $settings),
        ],
        [
            'id' => 202,
            'raw' => $legacySettings->getAttributes(),
            'plain' => $plain([
                'application_id', 'is_static', 'is_preview_deployments_enabled',
                'is_pr_deployments_public_enabled', 'is_image_scan_enabled',
                'stop_grace_period', 'rolling_update_drain_seconds',
            ], $legacySettings),
        ],
        [
            'id' => 203,
            'raw' => $workerSettings->getAttributes(),
            'plain' => $plain(['application_id', 'is_image_scan_enabled', 'is_static'], $workerSettings),
        ],
    ],
    'application_previews' => [
        [
            'id' => 301,
            'raw' => $preview->getAttributes(),
            'plain' => $plain([
                'uuid', 'application_id', 'pull_request_id', 'pull_request_html_url',
                'pull_request_issue_comment_id', 'fqdn', 'status', 'git_type',
                'domain_dns_statuses', 'domain_port_overrides', 'keeps_production_values',
                'is_same_repository', 'max_restart_count', 'restart_count', 'last_online_at',
                'created_at', 'updated_at', 'deleted_at',
            ], $preview),
        ],
        [
            'id' => 302,
            'raw' => $secondPreview->getAttributes(),
            'plain' => $plain([
                'uuid', 'application_id', 'pull_request_id', 'pull_request_html_url', 'fqdn',
                'status', 'keeps_production_values', 'is_same_repository', 'max_restart_count',
                'restart_count', 'last_online_at', 'deleted_at',
            ], $secondPreview),
        ],
        [
            'id' => 303,
            'raw' => $deletedPreview->getAttributes(),
            'plain' => $plain(['uuid', 'application_id', 'pull_request_id', 'status', 'deleted_at'], $deletedPreview),
        ],
    ],
    'application_deployment_queues' => [
        [
            'id' => 401,
            'raw' => $deployment->getAttributes(),
            'plain' => $plain([
                'application_id', 'deployment_uuid', 'pull_request_id', 'force_rebuild', 'commit',
                'status', 'is_webhook', 'logs', 'server_id', 'application_name', 'server_name',
                'deployment_url', 'destination_id', 'only_this_server', 'rollback',
                'commit_message', 'is_api', 'is_mcp', 'finished_at', 'deploy_started_at',
                'configuration_snapshot', 'configuration_diff', 'scan_gate_result',
                'created_at', 'updated_at',
            ], $deployment),
        ],
        [
            'id' => 402,
            'raw' => $queued->getAttributes(),
            'plain' => $plain([
                'application_id', 'deployment_uuid', 'pull_request_id', 'commit', 'status',
                'commit_message', 'is_api', 'is_mcp', 'scan_gate_result',
            ], $queued),
        ],
        [
            'id' => 403,
            'raw' => $failed->getAttributes(),
            'plain' => $plain([
                'application_id', 'deployment_uuid', 'pull_request_id', 'commit', 'status',
                'finished_at', 'scan_gate_result',
            ], $failed),
        ],
    ],
];

echo json_encode(['app_key' => $appKey, 'rows' => $rows], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES);
