<?php

/**
 * Builds the source and GitHub runner rows the Go port must read, using the
 * real PHP models and their casts. The Go test inserts the raw attributes,
 * reads them through its models, compares the plain values, then asks
 * verify_rows.php to read the rows Go wrote back.
 *
 * Usage:
 *   php generate_rows.php /path/to/vendor/autoload.php > m12_rows.json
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

use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\GitlabApp;

$createdAt = '2026-01-02 03:04:05';
$startedAt = '2026-01-02 03:10:00';
$webhookToken = 'gitlab-webhook-token';

$github = new GithubApp;
$github->forceFill([
    'id' => 21,
    'uuid' => 'githupapppublicid0000001',
    'name' => 'Coolify CI',
    'organization' => 'Analytical-Engines',
    'api_url' => 'https://api.github.com',
    'html_url' => 'https://github.com',
    'custom_user' => 'git',
    'custom_port' => 22,
    'app_id' => 12345,
    'installation_id' => 67890,
    'client_id' => 'Iv1.abc123',
    'client_secret' => 'github-client-secret',
    'webhook_secret' => 'github-webhook-secret',
    'is_system_wide' => true,
    'is_public' => false,
    'private_key_id' => 4,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'contents' => 'read',
    'metadata' => 'read',
    'pull_requests' => 'write',
    'administration' => 'read',
    'organization_self_hosted_runners' => 'write',
    'actions' => 'write',
    'webhook_events' => ['workflow_job', 'push'],
    'runner_group_id' => 2,
    'deployments' => 'write',
    'installation_account' => 'analytical-engines',
]);

$gitlab = new GitlabApp;
$gitlab->forceFill([
    'id' => 22,
    'uuid' => 'gitlabapppublicid0000001',
    'name' => 'GitLab Source',
    'organization' => 'analytical-engines',
    'api_url' => 'https://gitlab.example.com',
    'html_url' => 'https://gitlab.example.com',
    'custom_port' => 2222,
    'custom_user' => 'git',
    'is_system_wide' => false,
    'is_public' => false,
    'app_id' => 111,
    'app_secret' => 'gitlab-app-secret',
    'oauth_id' => 222,
    'group_name' => 'analytical-engines',
    'public_key' => 'ssh-ed25519 AAAA gitlab',
    'webhook_token' => $webhookToken,
    'deploy_key_id' => 33,
    'private_key_id' => 4,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'client_id' => 'gitlab-client-id',
    'client_secret' => 'gitlab-client-secret',
    'access_token' => 'gitlab-access-token',
    'refresh_token' => 'gitlab-refresh-token',
    'expires_at' => 3600,
    'redirect_uri' => 'https://coolify.example.com/oauth/gitlab/callback',
]);

$gitea = new GiteaApp;
$gitea->forceFill([
    'id' => 23,
    'uuid' => 'giteaapppublicid0000001',
    'name' => 'Gitea Source',
    'organization' => 'Analytical-Engines, Example-Org',
    'api_url' => 'https://gitea.example.com/',
    'html_url' => 'https://gitea.example.com',
    'custom_port' => 22,
    'custom_user' => 'git',
    'is_system_wide' => false,
    'is_public' => false,
    'client_id' => 'gitea-client-id',
    'client_secret' => 'gitea-client-secret',
    'access_token' => 'gitea-access-token',
    'refresh_token' => 'gitea-refresh-token',
    'expires_at' => 7200,
    'redirect_uri' => 'https://coolify.example.com/oauth/gitea/callback',
    'webhook_secret' => 'gitea-webhook-secret',
    'private_key_id' => 4,
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$config = new GithubRunnerConfig;
$config->forceFill([
    'id' => 24,
    'uuid' => 'runnerconfigpublicid00001',
    'server_id' => 5,
    'github_app_id' => 21,
    'labels' => ['ubuntu-latest', 'Coolify'],
    'is_enabled' => true,
    'is_dedicated' => true,
    'allow_pull_requests' => true,
    'max_runners' => 4,
    'docker_mode' => 'dind',
    'runner_image' => 'ghcr.io/actions/actions-runner:2.320.0',
    'cpu_limit' => '2',
    'memory_limit' => '4g',
    'capacity_wait_timeout' => 90,
    'idle_timeout' => 15,
    'job_timeout' => 400,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$execution = new GithubRunnerExecution;
$execution->forceFill([
    'id' => 25,
    'uuid' => 'runnerexecutionpublicid0001',
    'github_app_id' => 21,
    'github_runner_config_id' => 24,
    'server_id' => 5,
    'status' => 'running',
    'trigger_workflow_job_id' => 777,
    'workflow_job_id' => 777,
    'workflow_job_html_url' => 'https://github.com/analytical-engines/app/actions/runs/1',
    'workflow_name' => 'CI',
    'job_name' => 'test',
    'repository_full_name' => 'analytical-engines/app',
    'labels' => ['ubuntu-latest'],
    'runner_name' => 'coolify-runner-abc',
    'runner_id' => 99,
    'conclusion' => null,
    'error_message' => null,
    'provision_attempts' => 1,
    'queued_at' => $createdAt,
    'ready_at' => $startedAt,
    'started_at' => $startedAt,
    'completed_at' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'is_pull_request' => true,
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

$payload = '{"action":"in_progress","workflow_job":{"id":777}}';

$rows = [
    'github_apps' => [
        'id' => 21,
        'raw' => $github->getAttributes(),
        'plain' => $plain([
            'name', 'organization', 'api_url', 'html_url', 'custom_user', 'custom_port',
            'app_id', 'installation_id', 'client_id', 'client_secret', 'webhook_secret',
            'is_system_wide', 'is_public', 'private_key_id', 'team_id', 'contents', 'metadata',
            'pull_requests', 'administration', 'organization_self_hosted_runners', 'actions',
            'webhook_events', 'runner_group_id', 'deployments', 'installation_account',
        ], $github),
    ],
    'gitlab_apps' => [
        'id' => 22,
        'raw' => $gitlab->getAttributes(),
        'plain' => $plain([
            'name', 'organization', 'api_url', 'html_url', 'custom_port', 'custom_user',
            'is_system_wide', 'is_public', 'app_id', 'app_secret', 'oauth_id', 'group_name',
            'public_key', 'deploy_key_id', 'private_key_id', 'team_id', 'client_id',
            'client_secret', 'access_token', 'refresh_token', 'expires_at', 'redirect_uri',
        ], $gitlab),
    ],
    'gitea_apps' => [
        'id' => 23,
        'raw' => $gitea->getAttributes(),
        'plain' => $plain([
            'name', 'organization', 'api_url', 'html_url', 'custom_port', 'custom_user',
            'is_system_wide', 'is_public', 'client_id', 'client_secret', 'access_token',
            'refresh_token', 'expires_at', 'redirect_uri', 'webhook_secret', 'private_key_id', 'team_id',
        ], $gitea),
    ],
    'github_runner_configs' => [
        'id' => 24,
        'raw' => $config->getAttributes(),
        'plain' => $plain([
            'server_id', 'github_app_id', 'labels', 'is_enabled', 'is_dedicated',
            'allow_pull_requests', 'max_runners', 'docker_mode', 'runner_image', 'cpu_limit',
            'memory_limit', 'capacity_wait_timeout', 'idle_timeout', 'job_timeout',
        ], $config),
    ],
    'github_runner_executions' => [
        'id' => 25,
        'raw' => $execution->getAttributes(),
        'plain' => $plain([
            'github_app_id', 'github_runner_config_id', 'server_id', 'status',
            'trigger_workflow_job_id', 'workflow_job_id', 'workflow_job_html_url', 'workflow_name',
            'job_name', 'repository_full_name', 'labels', 'runner_name', 'runner_id',
            'conclusion', 'error_message', 'provision_attempts', 'queued_at', 'ready_at',
            'started_at', 'completed_at', 'is_pull_request',
        ], $execution),
    ],
];

echo json_encode([
    'app_key' => $appKey,
    'rows' => $rows,
    'webhook_token' => $webhookToken,
    'gitea_payload' => $payload,
    'gitea_signature' => hash_hmac('sha256', $payload, 'gitea-webhook-secret'),
], JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR);
