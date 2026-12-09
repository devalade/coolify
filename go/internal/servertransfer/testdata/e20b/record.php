<?php

/**
 * Records the export of a seeded server with the real PHP exporter, so the Go
 * port of ServerTransferExporter can be checked bundle for bundle.
 *
 * Run from go/ with a throwaway Postgres on 127.0.0.1:55432:
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *   php internal/servertransfer/testdata/e20b/record.php
 *
 * The script creates its own database (coolify_e20b_php), loads the PHP schema,
 * inserts the seed rows, runs ServerTransferExporter::export(), and writes
 * fixture.json next to itself. fixture.json holds the same rows, so the Go test
 * seeds an identical database and compares the two bundles.
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Set COOLIFY_PHP_AUTOLOAD to the vendor/autoload.php of a Coolify checkout.\n");
    exit(1);
}

$appKey = 'base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=';
$database = 'coolify_e20b_php';
$host = getenv('E20B_DB_HOST') ?: '127.0.0.1';
$port = getenv('E20B_DB_PORT') ?: '55432';
$user = getenv('E20B_DB_USER') ?: 'postgres';
$password = getenv('E20B_DB_PASSWORD') ?: 'pg';

$admin = new PDO("pgsql:host={$host};port={$port};dbname=postgres", $user, $password, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
$admin->exec('drop database if exists '.$database);
$admin->exec('create database '.$database);

$schema = file_get_contents(__DIR__.'/../../../../../tests/Fixtures/schema/pgsql-schema.sql');
$schema = implode("\n", array_filter(explode("\n", $schema), fn (string $line): bool => ! str_starts_with(ltrim($line), '\\')));

$pdo = new PDO("pgsql:host={$host};port={$port};dbname={$database}", $user, $password, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
$pdo->exec($schema);

putenv('APP_KEY='.$appKey);
putenv('APP_ENV=testing');
putenv('APP_NAME=Acme Cloud');
putenv('APP_URL=https://app.example.com');
putenv('APP_ID=e20b-instance');
putenv('DB_CONNECTION=pgsql');
putenv('DB_HOST='.$host);
putenv('DB_PORT='.$port);
putenv('DB_DATABASE='.$database);
putenv('DB_USERNAME='.$user);
putenv('DB_PASSWORD='.$password);
putenv('CACHE_STORE=array');
putenv('QUEUE_CONNECTION=sync');
putenv('SESSION_DRIVER=array');

require $autoload;

$app = require dirname($autoload, 2).'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

use App\Models\Application;
use App\Models\Server;
use App\Services\ServerTransfer\ServerTransferExporter;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;

/**
 * The seed rows of the fixture, table by table.
 */
function e20bSeed(string $privateKey, string $otherKey): array
{
    $standalone = 'App\\Models\\StandaloneDocker';
    $swarm = 'App\\Models\\SwarmDocker';
    $application = 'App\\Models\\Application';
    $preview = 'App\\Models\\ApplicationPreview';
    $service = 'App\\Models\\Service';
    $serviceApplication = 'App\\Models\\ServiceApplication';
    $serviceDatabase = 'App\\Models\\ServiceDatabase';
    $postgres = 'App\\Models\\StandalonePostgresql';
    $serverMorph = 'App\\Models\\Server';
    $teamMorph = 'App\\Models\\Team';
    $github = 'App\\Models\\GithubApp';
    $gitlab = 'App\\Models\\GitlabApp';
    $gitea = 'App\\Models\\GiteaApp';
    $persistentVolume = 'App\\Models\\LocalPersistentVolume';
    $fileVolume = 'App\\Models\\LocalFileVolume';

    $encrypt = fn (string $value): array => ['@encrypt' => $value];
    $encryptSerialized = fn (string $value): array => ['@encrypt_serialized' => $value];

    return [
        'teams' => [
            ['id' => 1, 'name' => 'Acme', 'personal_team' => false],
            ['id' => 2, 'name' => 'Other', 'personal_team' => false],
        ],
        'instance_settings' => [
            ['id' => 0, 'fqdn' => 'https://source.example.com', 'instance_name' => 'Acme Cloud'],
        ],
        'private_keys' => [
            ['id' => 1, 'uuid' => 'e20bkey0000000000000001', 'name' => 'host-key', 'private_key' => $encrypt($privateKey), 'is_git_related' => false, 'team_id' => 1, 'fingerprint' => 'SHA256:server'],
            ['id' => 2, 'uuid' => 'e20bkey0000000000000002', 'name' => 'app-key', 'private_key' => $encrypt($privateKey), 'is_git_related' => true, 'team_id' => 1, 'fingerprint' => 'SHA256:app'],
            ['id' => 3, 'uuid' => 'e20bkey0000000000000003', 'name' => 'sftp-key', 'private_key' => $encrypt($privateKey), 'is_git_related' => false, 'team_id' => 1, 'fingerprint' => 'SHA256:sftp'],
            ['id' => 4, 'uuid' => 'e20bkey0000000000000004', 'name' => 'legacy-key', 'private_key' => $encrypt('not-a-private-key'), 'is_git_related' => true, 'team_id' => 1, 'fingerprint' => 'SHA256:legacy'],
        ],
        'servers' => [
            [
                'id' => 1, 'uuid' => 'e20bserver000000000001', 'name' => 'web-1',
                'description' => 'Primary host', 'ip' => '203.0.113.10', 'port' => 2222, 'user' => 'root',
                'team_id' => 1, 'private_key_id' => 1, 'cloud_provider_token_id' => 1,
                'proxy' => json_encode(['type' => 'TRAEFIK', 'redirect_enabled' => false, 'http_port' => 80]),
                'proxy_error_page' => 'maintenance',
                'swarm_cluster' => null,
                'hetzner_server_id' => 4242,
                'vultr_instance_id' => 'vultr-1',
                'digitalocean_droplet_id' => 5150,
                'hostinger_virtual_machine_id' => 9001,
            ],
        ],
        'server_settings' => [
            [
                'id' => 1, 'server_id' => 1, 'wildcard_domain' => '*.example.com',
                'is_reachable' => true, 'is_usable' => true, 'is_build_server' => false,
                'server_role' => 'deployment', 'is_cloudflare_tunnel' => true,
                'cloudflare_tunnel_integration_token_id' => 1,
                'docker_cleanup_frequency' => '0 2 * * *', 'docker_cleanup_threshold' => 80,
                'server_disk_usage_notification_threshold' => 85,
                'docker_version' => '27.3.1', 'docker_version_checked_at' => '2026-12-08 09:00:00',
                'compose_version' => '2.29.1', 'compose_version_checked_at' => '2026-12-08 09:00:00',
                'logdrain_custom_config' => $encrypt('{"url":"https://logs.example.com"}'),
                'geoip_maxmind_license_key' => $encrypt('maxmind-secret'),
                'traffic_ip_mode' => 'full',
                'image_scan_cpus' => 1.5,
                'is_ssh_host_key_check_enforced' => true,
                'ssh_host_key' => 'ssh-ed25519 AAAA',
                'ssh_host_key_source' => 'scan',
                'ssh_host_key_trusted_at' => '2026-12-01 08:00:00',
            ],
        ],
        'standalone_dockers' => [
            ['id' => 1, 'uuid' => 'e20bdocker0000000000001', 'server_id' => 1, 'name' => 'network-1', 'network' => 'coolify'],
            ['id' => 2, 'uuid' => 'e20bdocker0000000000002', 'server_id' => 1, 'name' => 'network-2', 'network' => 'coolify-2'],
        ],
        'swarm_dockers' => [
            ['id' => 1, 'uuid' => 'e20bswarm00000000000001', 'server_id' => 1, 'name' => 'swarm-1', 'network' => 'swarm-network'],
        ],
        'cloud_provider_tokens' => [
            ['id' => 1, 'uuid' => 'e20bcloud00000000000001', 'team_id' => 1, 'provider' => 'hetzner', 'token' => $encrypt('hetzner-token'), 'name' => 'hetzner-main', 'description' => 'Cloud token'],
        ],
        'integration_tokens' => [
            ['id' => 1, 'uuid' => 'e20btoken00000000000001', 'team_id' => 1, 'provider' => 'cloudflare', 'name' => 'tunnel-token', 'token' => $encrypt('cloudflare-token'), 'capabilities' => json_encode(['tunnel']), 'metadata' => null],
            ['id' => 2, 'uuid' => 'e20btoken00000000000002', 'team_id' => 1, 'provider' => 'cloudflare', 'name' => 'dns-token', 'token' => $encrypt('dns-token'), 'capabilities' => json_encode(['dns']), 'metadata' => json_encode(['account' => 'acme'])],
            ['id' => 3, 'uuid' => 'e20btoken00000000000003', 'team_id' => 2, 'provider' => 'cloudflare', 'name' => 'other-team-token', 'token' => $encrypt('other-token'), 'capabilities' => json_encode(['dns']), 'metadata' => null],
        ],
        'dns_provider_zones' => [
            ['id' => 1, 'uuid' => 'e20bzone000000000000001', 'integration_token_id' => 2, 'provider_zone_id' => 'zone-1', 'name' => 'example.com', 'account_id' => 'acct-1', 'account_name' => 'Acme'],
            ['id' => 2, 'uuid' => 'e20bzone000000000000002', 'integration_token_id' => 3, 'provider_zone_id' => 'zone-2', 'name' => 'other.example', 'account_id' => 'acct-2', 'account_name' => 'Other'],
        ],
        'managed_dns_records' => [
            ['id' => 1, 'uuid' => 'e20bdns0000000000000001', 'team_id' => 1, 'integration_token_id' => 2, 'dns_provider_zone_id' => 1, 'provider_record_id' => 'rec-1', 'type' => 'A', 'name' => 'app.example.com', 'content' => '203.0.113.10', 'owned' => true],
            ['id' => 2, 'uuid' => 'e20bdns0000000000000002', 'team_id' => 1, 'integration_token_id' => 2, 'dns_provider_zone_id' => 1, 'provider_record_id' => 'rec-2', 'type' => 'A', 'name' => 'shared.example.com', 'content' => '203.0.113.11', 'owned' => true],
            ['id' => 3, 'uuid' => 'e20bdns0000000000000003', 'team_id' => 1, 'integration_token_id' => 3, 'dns_provider_zone_id' => 2, 'provider_record_id' => 'rec-3', 'type' => 'A', 'name' => 'foreign.example.com', 'content' => '203.0.113.12', 'owned' => true],
        ],
        'managed_dns_record_references' => [
            ['id' => 1, 'managed_dns_record_id' => 1, 'resource_type' => $serverMorph, 'resource_id' => 1],
            ['id' => 2, 'managed_dns_record_id' => 2, 'resource_type' => $application, 'resource_id' => 1],
            ['id' => 3, 'managed_dns_record_id' => 2, 'resource_type' => $application, 'resource_id' => 2],
            ['id' => 4, 'managed_dns_record_id' => 3, 'resource_type' => $application, 'resource_id' => 1],
        ],
        'github_apps' => [
            ['id' => 1, 'uuid' => 'e20bghapp00000000000001', 'team_id' => 1, 'private_key_id' => 2, 'name' => 'acme-app', 'organization' => 'acme', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'custom_user' => 'git', 'custom_port' => 22, 'app_id' => 101, 'installation_id' => 202, 'installation_account' => 'acme', 'client_id' => 'gh-client', 'client_secret' => $encrypt('gh-secret'), 'webhook_secret' => $encrypt('gh-webhook'), 'is_system_wide' => false, 'is_public' => true, 'contents' => 'read', 'metadata' => 'read', 'pull_requests' => 'write', 'deployments' => 'write', 'administration' => 'read', 'organization_self_hosted_runners' => 'write', 'actions' => 'read', 'webhook_events' => json_encode(['push', 'pull_request']), 'runner_group_id' => 7],
            ['id' => 2, 'uuid' => 'e20bghapp00000000000002', 'team_id' => 1, 'private_key_id' => null, 'name' => 'system-app', 'organization' => 'acme', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'custom_user' => 'git', 'custom_port' => 22, 'app_id' => 103, 'installation_id' => 204, 'client_id' => 'gh-system', 'is_system_wide' => true, 'is_public' => false],
        ],
        'gitlab_apps' => [
            ['id' => 1, 'uuid' => 'e20bglapp00000000000001', 'team_id' => 1, 'private_key_id' => 2, 'name' => 'gitlab-main', 'organization' => 'acme', 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'custom_port' => 22, 'custom_user' => 'git', 'is_system_wide' => false, 'is_public' => false, 'app_id' => 301, 'app_secret' => $encrypt('gl-app-secret'), 'oauth_id' => 302, 'client_id' => 'gl-client', 'client_secret' => $encrypt('gl-secret'), 'access_token' => $encrypt('gl-access'), 'refresh_token' => $encrypt('gl-refresh'), 'expires_at' => 1799999999, 'redirect_uri' => 'https://source.example.com/webhooks/source/gitlab/redirect', 'group_name' => 'acme', 'public_key' => 'ssh-rsa AAAA', 'webhook_token' => 'gl-webhook', 'deploy_key_id' => 303],
        ],
        'gitea_apps' => [
            ['id' => 1, 'uuid' => 'e20bgtapp00000000000001', 'team_id' => 1, 'private_key_id' => 4, 'name' => 'gitea-main', 'organization' => 'acme', 'api_url' => 'https://gitea.example.com/api/v1', 'html_url' => 'https://gitea.example.com', 'custom_port' => 3000, 'custom_user' => 'git', 'is_system_wide' => false, 'is_public' => true, 'client_id' => 'gt-client', 'client_secret' => $encrypt('gt-secret'), 'access_token' => $encrypt('gt-access'), 'refresh_token' => $encrypt('gt-refresh'), 'expires_at' => 1799999998, 'redirect_uri' => 'https://source.example.com/webhooks/source/gitea/redirect', 'webhook_secret' => $encrypt('gt-webhook')],
        ],
        's3_storages' => [
            ['id' => 1, 'uuid' => 'e20bs300000000000000001', 'team_id' => 1, 'name' => 'backup-bucket', 'description' => 'Backups', 'region' => 'eu-central-1', 'key' => $encrypt('s3-key'), 'secret' => $encrypt('s3-secret'), 'bucket' => 'acme-backups', 'endpoint' => 'https://s3.example.com', 'use_path_style_endpoint' => true, 'type' => 's3', 'is_usable' => true, 'skip_tls_verification' => false],
            ['id' => 2, 'uuid' => 'e20bs300000000000000002', 'team_id' => 1, 'name' => 'archive-bucket', 'region' => 'us-east-1', 'key' => $encrypt('s3-key-2'), 'secret' => $encrypt('s3-secret-2'), 'bucket' => 'acme-archive', 'endpoint' => 'https://s3.example.com', 'use_path_style_endpoint' => false, 'type' => 's3', 'is_usable' => true],
            ['id' => 3, 'uuid' => 'e20bs300000000000000003', 'team_id' => 1, 'name' => 'sftp-store', 'region' => 'us-east-1', 'key' => $encrypt(''), 'secret' => $encrypt(''), 'bucket' => null, 'endpoint' => 'sftp://backup.example.com:22', 'use_path_style_endpoint' => true, 'type' => 'sftp', 'private_key_id' => 3, 'sftp_host_key' => 'ssh-ed25519 AAAA', 'is_usable' => true],
        ],
        'projects' => [
            ['id' => 1, 'uuid' => 'e20bproject00000000001', 'team_id' => 1, 'name' => 'Acme Platform', 'description' => 'Main project', 'icon_path' => 'project-icons/e20bproject00000000001/icon.jpg'],
        ],
        'environments' => [
            ['id' => 1, 'uuid' => 'e20benv000000000000001', 'project_id' => 1, 'name' => 'production', 'description' => 'Live', 'canvas_positions' => json_encode(['e20bapp0000000000000001' => ['x' => 10, 'y' => 20], 'e20bapp0000000000000002' => ['x' => 30, 'y' => 40]])],
        ],
        'applications' => [
            [
                'id' => 1, 'uuid' => 'e20bapp0000000000000001', 'name' => 'api', 'fqdn' => 'https://api.example.com',
                'git_repository' => 'acme/api', 'git_branch' => 'main', 'git_commit_sha' => 'abc123',
                'build_pack' => 'nixpacks', 'static_image' => 'ghcr.io/acme/api:latest',
                'ports_exposes' => '3000', 'ports_mappings' => '8080:3000',
                'environment_id' => 1, 'destination_type' => $standalone, 'destination_id' => 1,
                'source_type' => $github, 'source_id' => 1, 'private_key_id' => 2,
                'status' => 'running:healthy', 'is_http_basic_auth_enabled' => true,
                'http_basic_auth_username' => 'admin', 'http_basic_auth_password' => $encrypt('basic-secret'),
                'manual_webhook_secret_github' => $encrypt('wh-github'),
                'manual_webhook_secret_gitlab' => $encrypt('wh-gitlab'),
                'manual_webhook_secret_bitbucket' => $encrypt('wh-bitbucket'),
                'manual_webhook_secret_gitea' => $encrypt('wh-gitea'),
                'dockerfile' => "FROM node:22\nCMD [\"node\", \"server.js\"]",
                'custom_labels' => 'traefik.enable=true',
                'is_maintenance_enabled' => true, 'maintenance_page' => '<p>Back soon</p>',
                'health_check_enabled' => true, 'health_check_path' => '/health', 'health_check_response_text' => 'OK',
                'noindex_domains' => json_encode(['api.example.com']),
                'domain_port_overrides' => json_encode(['api.example.com' => 3000]),
                'docker_compose_domains' => null,
                'compose_parsing_version' => '5', 'preview_url_template' => '{{pr_id}}.{{domain}}',
            ],
            [
                'id' => 2, 'uuid' => 'e20bapp0000000000000002', 'name' => 'legacy', 'fqdn' => 'https://legacy.example.com',
                'git_repository' => 'acme/legacy', 'git_branch' => 'main', 'build_pack' => 'nixpacks',
                'environment_id' => 1, 'destination_type' => $standalone, 'destination_id' => 99,
                'source_type' => null, 'source_id' => null, 'status' => 'exited:unhealthy',
            ],
            [
                'id' => 3, 'uuid' => 'e20bapp0000000000000003', 'name' => 'worker', 'fqdn' => null,
                'git_repository' => 'acme/worker', 'git_branch' => 'main', 'build_pack' => 'railpack',
                'environment_id' => 1, 'destination_type' => $standalone, 'destination_id' => 2,
                'source_type' => $github, 'source_id' => 2, 'status' => 'running',
            ],
            [
                'id' => 4, 'uuid' => 'e20bapp0000000000000004', 'name' => 'dashboard', 'fqdn' => 'https://dashboard.example.com',
                'git_repository' => 'acme/dashboard', 'git_branch' => 'main', 'build_pack' => 'dockerfile',
                'environment_id' => 1, 'destination_type' => $swarm, 'destination_id' => 1,
                'source_type' => $gitlab, 'source_id' => 1, 'status' => 'running',
            ],
            [
                'id' => 5, 'uuid' => 'e20bapp0000000000000005', 'name' => 'docs', 'fqdn' => 'https://docs.example.com',
                'git_repository' => 'acme/docs', 'git_branch' => 'main', 'build_pack' => 'static',
                'environment_id' => 1, 'destination_type' => $standalone, 'destination_id' => 1,
                'source_type' => $gitea, 'source_id' => 1, 'private_key_id' => 4, 'status' => 'running',
            ],
        ],
        'application_settings' => [
            ['id' => 1, 'application_id' => 1, 'is_auto_deploy_enabled' => true, 'is_preview_deployments_enabled' => true, 'is_gzip_enabled' => true, 'is_stripprefix_enabled' => false, 'docker_images_to_keep' => 5, 'is_env_sorting_enabled' => true, 'is_container_label_readonly_enabled' => false, 'is_preserve_repository_enabled' => true],
            ['id' => 2, 'application_id' => 2, 'is_auto_deploy_enabled' => false],
            ['id' => 3, 'application_id' => 3, 'is_auto_deploy_enabled' => false],
            ['id' => 4, 'application_id' => 4, 'is_auto_deploy_enabled' => false],
            ['id' => 5, 'application_id' => 5, 'is_auto_deploy_enabled' => false],
        ],
        'application_previews' => [
            ['id' => 1, 'uuid' => 'e20bpreview00000000001', 'application_id' => 1, 'pull_request_id' => 12, 'pull_request_html_url' => 'https://github.com/acme/api/pull/12', 'pull_request_issue_comment_id' => '4711', 'fqdn' => 'https://pr-12.api.example.com', 'status' => 'running', 'git_type' => 'github', 'docker_registry_image_tag' => 'pr-12', 'keeps_production_values' => true, 'is_same_repository' => true, 'max_restart_count' => 3],
        ],
        'environment_variables' => [
            ['id' => 1, 'uuid' => 'e20benvvar000000000001', 'key' => 'APP_KEY', 'value' => $encryptSerialized('base64:secret'), 'resourceable_type' => $application, 'resourceable_id' => 1, 'is_preview' => false, 'is_literal' => true, 'is_runtime' => true, 'is_buildtime' => true, 'is_shown_once' => true, 'is_shared' => true, 'is_required' => false, 'order' => 1, 'comment' => 'App key', 'version' => '4.7.10', 'uses_legacy_escaping' => false, 'preserve_compose_null' => false],
            ['id' => 2, 'uuid' => 'e20benvvar000000000002', 'key' => 'TEAM_URL', 'value' => $encryptSerialized('https://{{team.SHARED_TOKEN}}.example.com'), 'resourceable_type' => $application, 'resourceable_id' => 1, 'is_preview' => false, 'is_literal' => false, 'order' => 2],
            ['id' => 3, 'uuid' => 'e20benvvar000000000003', 'key' => 'PREVIEW_ONLY', 'value' => $encryptSerialized('preview'), 'resourceable_type' => $application, 'resourceable_id' => 1, 'is_preview' => true, 'is_literal' => false],
            ['id' => 4, 'uuid' => 'e20benvvar000000000004', 'key' => 'DB_URL', 'value' => $encryptSerialized('postgres://db'), 'resourceable_type' => $postgres, 'resourceable_id' => 1, 'is_preview' => false, 'is_literal' => false],
            ['id' => 5, 'uuid' => 'e20benvvar000000000005', 'key' => 'SERVICE_MODE', 'value' => $encryptSerialized('production'), 'resourceable_type' => $service, 'resourceable_id' => 1, 'is_preview' => false, 'is_literal' => false],
            ['id' => 6, 'uuid' => 'e20benvvar000000000006', 'key' => 'SVC_APP', 'value' => $encryptSerialized('ui'), 'resourceable_type' => $serviceApplication, 'resourceable_id' => 1, 'is_preview' => false, 'is_literal' => false],
        ],
        'shared_environment_variables' => [
            ['id' => 1, 'key' => 'SERVER_REGION', 'value' => $encrypt('eu-central'), 'type' => 'server', 'team_id' => 1, 'server_id' => 1, 'is_multiline' => false, 'is_literal' => false, 'is_shown_once' => false, 'version' => '4.7.10'],
            ['id' => 2, 'key' => 'COOLIFY_SERVER_UUID', 'value' => $encrypt('ignored'), 'type' => 'server', 'team_id' => 1, 'server_id' => 1],
            ['id' => 3, 'key' => 'SHARED_TOKEN', 'value' => $encrypt('team-secret'), 'type' => 'team', 'team_id' => 1, 'is_multiline' => false, 'is_literal' => true, 'comment' => 'Team token', 'version' => '4.7.9'],
            ['id' => 4, 'key' => 'UNUSED_TOKEN', 'value' => $encrypt('unused'), 'type' => 'team', 'team_id' => 1],
            ['id' => 5, 'key' => 'PROJECT_FLAG', 'value' => $encrypt('on'), 'type' => 'project', 'team_id' => 1, 'project_id' => 1],
            ['id' => 6, 'key' => 'ENV_FLAG', 'value' => $encrypt('live'), 'type' => 'environment', 'team_id' => 1, 'project_id' => 1, 'environment_id' => 1],
            ['id' => 7, 'key' => 'MISSING_TOKEN', 'value' => $encrypt('missing-but-present'), 'type' => 'team', 'team_id' => 1],
        ],
        'local_persistent_volumes' => [
            ['id' => 1, 'uuid' => 'e20bvolume000000000001', 'name' => 'api-data', 'mount_path' => '/app/data', 'host_path' => null, 'resource_type' => $application, 'resource_id' => 1, 'is_preview_suffix_enabled' => true, 'ignores_compose_driver_options' => false],
            ['id' => 2, 'uuid' => 'e20bvolume000000000002', 'name' => 'pg-data', 'mount_path' => '/var/lib/postgresql/data', 'host_path' => '/data/pg', 'resource_type' => $postgres, 'resource_id' => 1],
            ['id' => 3, 'uuid' => 'e20bvolume000000000003', 'name' => 'preview-data', 'mount_path' => '/app/preview', 'resource_type' => $preview, 'resource_id' => 1],
            ['id' => 4, 'uuid' => 'e20bvolume000000000004', 'name' => 'svc-data', 'mount_path' => '/var/lib/svc', 'resource_type' => $serviceApplication, 'resource_id' => 1],
        ],
        'local_file_volumes' => [
            ['id' => 1, 'uuid' => 'e20bfile00000000000001', 'fs_path' => '/data/config/api.json', 'mount_path' => '/app/config.json', 'content' => $encrypt('{"debug":false}'), 'resource_type' => $application, 'resource_id' => 1, 'is_directory' => false, 'chown' => '1000:1000', 'chmod' => '0644', 'is_based_on_git' => true, 'fs_path_hash' => 'hash-1'],
            ['id' => 2, 'uuid' => 'e20bfile00000000000002', 'fs_path' => '/data/config/db.conf', 'mount_path' => '/etc/db.conf', 'content' => $encrypt('shared_buffers=256MB'), 'resource_type' => $postgres, 'resource_id' => 1, 'is_directory' => false, 'fs_path_hash' => 'hash-2'],
        ],
        'scheduled_volume_backups' => [
            ['id' => 1, 'uuid' => 'e20bvbackup000000000001', 'backupable_type' => $persistentVolume, 'backupable_id' => 1, 'team_id' => 1, 's3_storage_id' => 2, 'frequency' => '0 3 * * *', 'enabled' => true, 'save_s3' => true, 'disable_local_backup' => false, 'stop_during_backup' => true, 'retention_amount_locally' => 7, 'retention_days_locally' => 14, 'retention_max_storage_locally' => 5.5, 'retention_amount_s3' => 30, 'retention_days_s3' => 90, 'retention_max_storage_s3' => 100.25, 'timeout' => 3600, 'missing_backup_notification_days' => 2],
            ['id' => 2, 'uuid' => 'e20bvbackup000000000002', 'backupable_type' => $fileVolume, 'backupable_id' => 2, 'team_id' => 1, 's3_storage_id' => null, 'frequency' => 'daily', 'enabled' => true, 'save_s3' => false, 'disable_local_backup' => true],
        ],
        'scheduled_volume_backup_s3_storage' => [
            ['id' => 1, 'scheduled_volume_backup_id' => 1, 's3_storage_id' => 1],
            ['id' => 2, 'scheduled_volume_backup_id' => 1, 's3_storage_id' => 2],
        ],
        'scheduled_tasks' => [
            ['id' => 1, 'uuid' => 'e20btask00000000000001', 'name' => 'cron-job', 'command' => 'php artisan schedule:run', 'frequency' => '* * * * *', 'container' => 'api-abc', 'timeout' => 300, 'use_shell' => true, 'enabled' => true, 'team_id' => 1, 'application_id' => 1, 'service_id' => null],
            ['id' => 2, 'uuid' => 'e20btask00000000000002', 'name' => 'cleanup', 'command' => 'rm -rf /tmp/*', 'frequency' => '0 4 * * *', 'container' => null, 'timeout' => 60, 'use_shell' => false, 'enabled' => true, 'disabled_reason' => 'Disabled until next release', 'team_id' => 1, 'application_id' => null, 'service_id' => 1],
        ],
        'tags' => [
            ['id' => 1, 'uuid' => 'e20btag000000000000001', 'name' => 'production', 'team_id' => 1],
            ['id' => 2, 'uuid' => 'e20btag000000000000002', 'name' => 'public', 'team_id' => 1],
        ],
        'taggables' => [
            ['tag_id' => 1, 'taggable_type' => $application, 'taggable_id' => 1],
            ['tag_id' => 2, 'taggable_type' => $application, 'taggable_id' => 1],
            ['tag_id' => 1, 'taggable_type' => $postgres, 'taggable_id' => 1],
            ['tag_id' => 2, 'taggable_type' => $service, 'taggable_id' => 1],
        ],
        'scheduled_database_backups' => [
            ['id' => 1, 'uuid' => 'e20bdbbackup00000000001', 'team_id' => 1, 'description' => 'Nightly', 'enabled' => true, 'save_s3' => true, 'frequency' => '0 1 * * *', 'database_type' => $postgres, 'database_id' => 1, 's3_storage_id' => 1, 'databases_to_backup' => 'app_db,analytics', 'dump_all' => false, 'database_backup_retention_amount_locally' => 5, 'database_backup_retention_days_locally' => 10, 'database_backup_retention_max_storage_locally' => 2.5, 'database_backup_retention_amount_s3' => 20, 'database_backup_retention_days_s3' => 60, 'database_backup_retention_max_storage_s3' => 50.75, 'timeout' => 7200, 'disable_local_backup' => false, 'missing_backup_notification_days' => 1],
        ],
        'scheduled_database_backup_s3_storage' => [
            ['id' => 1, 'scheduled_database_backup_id' => 1, 's3_storage_id' => 1],
            ['id' => 2, 'scheduled_database_backup_id' => 1, 's3_storage_id' => 2],
        ],
        'standalone_postgresqls' => [
            ['id' => 1, 'uuid' => 'e20bpostgres0000000001', 'name' => 'app-db', 'description' => 'Application database', 'postgres_user' => 'app', 'postgres_password' => $encrypt('db-password'), 'postgres_db' => 'app_db', 'status' => 'running:healthy', 'image' => 'postgres:16', 'is_public' => true, 'public_port' => 5432, 'ports_mappings' => '5432:5432', 'destination_type' => $standalone, 'destination_id' => 1, 'environment_id' => 1, 'enable_ssl' => true, 'ssl_mode' => 'require', 'include_coolify_default_variables' => true, 'limits_memory' => '512m'],
        ],
        'services' => [
            ['id' => 1, 'uuid' => 'e20bservice00000000001', 'name' => 'stack', 'description' => 'A compose stack', 'environment_id' => 1, 'server_id' => 1, 'destination_type' => $standalone, 'destination_id' => 1, 'docker_compose' => "services:\n  ui:\n    image: nginx\n", 'docker_compose_raw' => "services:\n  ui:\n    image: nginx\n", 'service_type' => 'compose', 'config_hash' => 'svc-hash', 'connect_to_docker_network' => true, 'is_maintenance_enabled' => false, 'include_coolify_default_variables' => true],
        ],
        'service_applications' => [
            ['id' => 1, 'uuid' => 'e20bsvcapp000000000001', 'service_id' => 1, 'name' => 'ui', 'human_name' => 'UI', 'description' => 'Frontend', 'fqdn' => 'https://ui.example.com', 'ports' => '80', 'exposes' => '80', 'status' => 'running', 'exclude_from_status' => false, 'required_fqdn' => true, 'image' => 'nginx:1.27', 'is_log_drain_enabled' => false, 'is_include_timestamps' => true, 'is_gzip_enabled' => true, 'is_stripprefix_enabled' => true, 'traefik_certificate_resolver' => 'letsencrypt'],
        ],
        'service_databases' => [
            ['id' => 1, 'uuid' => 'e20bsvcdb0000000000001', 'service_id' => 1, 'name' => 'cache', 'human_name' => 'Cache', 'description' => 'Redis', 'ports' => '6379', 'exposes' => '6379', 'status' => 'running', 'exclude_from_status' => false, 'image' => 'redis:7', 'is_public' => false, 'custom_type' => 'redis', 'public_port_timeout' => 5],
        ],
        'resource_links' => [
            ['id' => 1, 'uuid' => 'e20blink00000000000001', 'environment_id' => 1, 'source_type' => $application, 'source_id' => 1, 'target_type' => $postgres, 'target_id' => 1, 'label' => 'reads', 'created_by' => null],
            ['id' => 2, 'uuid' => 'e20blink00000000000002', 'environment_id' => 1, 'source_type' => $application, 'source_id' => 1, 'target_type' => $application, 'target_id' => 2, 'label' => 'calls', 'created_by' => null],
        ],
        'ssl_certificates' => [
            ['id' => 1, 'server_id' => 1, 'ssl_certificate' => $encrypt("-----BEGIN CERTIFICATE-----\nCA\n-----END CERTIFICATE-----"), 'ssl_private_key' => $encrypt("-----BEGIN PRIVATE KEY-----\nCAKEY\n-----END PRIVATE KEY-----"), 'configuration_dir' => '/data/coolify/proxy/certs/ca-1', 'mount_path' => '/etc/ssl/ca-1', 'common_name' => 'Acme CA', 'subject_alternative_names' => json_encode([]), 'valid_until' => '2030-01-01 00:00:00', 'is_ca_certificate' => true, 'resource_type' => null, 'resource_id' => null],
            ['id' => 2, 'server_id' => 1, 'ssl_certificate' => $encrypt("-----BEGIN CERTIFICATE-----\nAPP\n-----END CERTIFICATE-----"), 'ssl_private_key' => $encrypt("-----BEGIN PRIVATE KEY-----\nAPPKEY\n-----END PRIVATE KEY-----"), 'configuration_dir' => '/data/coolify/proxy/certs/app-1', 'mount_path' => '/etc/ssl/app-1', 'common_name' => 'api.example.com', 'subject_alternative_names' => json_encode(['DNS:www.example.com', 'IP:203.0.113.10']), 'valid_until' => '2027-06-30 12:00:00', 'is_ca_certificate' => false, 'resource_type' => $application, 'resource_id' => 1],
        ],
        'image_scan_policies' => [
            ['id' => 1, 'uuid' => 'e20bpolicy000000000001', 'scope_type' => null, 'scope_id' => null, 'gate_mode' => 'off', 'on_scan_error' => 'deploy', 'count_medium' => false],
            ['id' => 2, 'uuid' => 'e20bpolicy000000000002', 'scope_type' => $teamMorph, 'scope_id' => 1, 'gate_mode' => 'strict', 'on_scan_error' => 'block', 'count_medium' => true],
            ['id' => 3, 'uuid' => 'e20bpolicy000000000003', 'scope_type' => $serverMorph, 'scope_id' => 1, 'gate_mode' => null, 'on_scan_error' => 'deploy', 'count_medium' => null],
            ['id' => 4, 'uuid' => 'e20bpolicy000000000004', 'scope_type' => $application, 'scope_id' => 3, 'gate_mode' => 'on', 'on_scan_error' => null, 'count_medium' => false],
        ],
        'image_scan_ignores' => [
            ['id' => 1, 'uuid' => 'e20bignore000000000001', 'team_id' => 1, 'resource_type' => $application, 'resource_id' => 1, 'vulnerability_id' => 'CVE-2026-0001', 'package' => 'openssl', 'reason' => 'Not reachable', 'expires_at' => '2027-01-01 00:00:00', 'created_by' => null],
            ['id' => 2, 'uuid' => 'e20bignore000000000002', 'team_id' => 1, 'resource_type' => null, 'resource_id' => null, 'vulnerability_id' => 'CVE-2026-0002', 'package' => 'zlib', 'reason' => 'Team wide'],
        ],
        'github_runner_configs' => [
            ['id' => 1, 'uuid' => 'e20brunner000000000001', 'server_id' => 1, 'github_app_id' => 1, 'labels' => json_encode(['self-hosted', 'gpu']), 'is_enabled' => true, 'is_dedicated' => true, 'allow_pull_requests' => true, 'max_runners' => 4, 'docker_mode' => 'dind', 'runner_image' => 'ghcr.io/actions/actions-runner:2.320.0', 'cpu_limit' => '2', 'memory_limit' => '4g', 'capacity_wait_timeout' => 120, 'idle_timeout' => 10, 'job_timeout' => 90],
        ],
        'application_deployment_queues' => [
            ['id' => 1, 'application_id' => '1', 'deployment_uuid' => 'e20bdeployrun0000001', 'pull_request_id' => 12, 'github_deployment_id' => 555, 'github_deployment_state' => 'active', 'status' => 'finished'],
        ],
        'secret_manager_links' => [
            ['id' => 1, 'uuid' => 'e20bsecret00000000001', 'resourceable_type' => $application, 'resourceable_id' => 1, 'integration_token_id' => 2, 'settings' => json_encode(['path' => 'acme/api', 'project' => 'acme'])],
            ['id' => 2, 'uuid' => 'e20bsecret00000000002', 'resourceable_type' => $postgres, 'resourceable_id' => 1, 'integration_token_id' => 2, 'settings' => null],
        ],
    ];
}

/** Resolves the @encrypt placeholders and inserts the seed rows. */
function e20bInsert(array $seed): array
{
    $resolve = function ($value) use (&$resolve) {
        if (is_array($value) && array_key_exists('@encrypt', $value)) {
            return Crypt::encryptString($value['@encrypt']);
        }
        if (is_array($value) && array_key_exists('@encrypt_serialized', $value)) {
            return Crypt::encrypt($value['@encrypt_serialized']);
        }
        if (is_array($value)) {
            foreach ($value as $key => $item) {
                $value[$key] = $resolve($item);
            }
        }

        return $value;
    };

    $resolved = $resolve($seed);

    // Parents come before the rows that point at them; a row whose parent is
    // not there yet waits for the next pass. Each row is inserted alone because
    // the rows of one table carry different columns.
    $pending = [];
    foreach ($resolved as $table => $rows) {
        foreach ($rows as $row) {
            $pending[] = [$table, $row];
        }
    }
    while ($pending !== []) {
        $next = [];
        $progress = false;
        foreach ($pending as [$table, $row]) {
            try {
                DB::table($table)->insert($row);
                $progress = true;
            } catch (Illuminate\Database\QueryException $exception) {
                if ($exception->getCode() !== '23503') {
                    throw $exception;
                }
                $next[] = [$table, $row];
            }
        }
        if (! $progress) {
            throw new RuntimeException('The seed rows have a foreign key that no table provides: '.json_encode(array_map(fn (array $item): string => $item[0], $next)));
        }
        $pending = $next;
    }

    return $resolved;
}

$keyPair = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
openssl_pkey_export($keyPair, $privateKey);
$secondPair = openssl_pkey_new(['private_key_bits' => 2048, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
openssl_pkey_export($secondPair, $otherKey);

$rows = e20bInsert(e20bSeed($privateKey, $otherKey));

$server = Server::findOrFail(1);
$bundle = (new ServerTransferExporter)->export($server);
$bundle['export_id'] = 'e20b-fixture';
$bundle['exported_at'] = '2026-12-09T10:30:00+00:00';

$fixture = [
    'app_key' => $appKey,
    'rows' => $rows,
    'bundle' => $bundle,
];

file_put_contents(__DIR__.'/fixture.json', json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");

echo "wrote fixture.json with ".count($rows)." tables\n";
