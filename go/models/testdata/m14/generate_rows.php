<?php

/**
 * Builds the M-14 model rows (image scans, their SBOMs, ignores, policies, and
 * notification states) with the real PHP models and their casts. The Go test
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

use App\Models\ApplicationDeploymentQueue;
use App\Models\ImageSbom;
use App\Models\ImageScan;
use App\Models\ImageScanIgnore;
use App\Models\ImageScanNotificationState;
use App\Models\ImageScanPolicy;
use App\Models\Server;
use App\Models\Team;

$createdAt = '2026-12-06 10:11:12';
$prior = '2026-12-05 08:09:10';
$digest = 'sha256:'.str_repeat('a', 64);

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'personal_team' => true,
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

$deployment = new ApplicationDeploymentQueue;
$deployment->forceFill([
    'id' => 401,
    'application_id' => '101',
    'deployment_uuid' => 'deploy-401',
    'pull_request_id' => 0,
    'force_rebuild' => false,
    'commit' => 'abc123def456',
    'status' => 'finished',
    'is_webhook' => false,
    'created_at' => $prior,
    'updated_at' => $createdAt,
    'is_api' => false,
    'is_mcp' => false,
    'finished_at' => $createdAt,
]);

$sbom = new ImageSbom;
$sbom->forceFill([
    'id' => 61,
    'server_id' => 12,
    'image_id' => 'sha256:bbbb',
    'platform' => 'linux/amd64',
    'packages' => [
        ['name' => 'openssl', 'version' => '3.0.11', 'type' => 'deb'],
        ['name' => 'bash', 'version' => '5.2.15', 'type' => 'deb'],
    ],
    'packages_truncated' => true,
    'last_used_at' => $createdAt,
]);

$scan = new ImageScan;
$scan->forceFill([
    'id' => 71,
    'uuid' => 'imagescanpublicid00071',
    'server_id' => 12,
    'image_sbom_id' => 61,
    'image_id' => 'sha256:bbbb',
    'repo_digest' => $digest,
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 101,
    'image_ref' => 'ghcr.io/acme/shop:1.2.3',
    'deployment_queue_id' => 401,
    'status' => 'completed',
    'error_context' => ['step' => 'grype'],
    'summary' => ['critical' => 1, 'high' => 2],
    'findings' => [
        ['vulnerability_id' => 'CVE-2026-1234', 'severity' => 'critical', 'package' => 'openssl'],
        ['vulnerability_id' => 'CVE-2026-5678', 'severity' => 'high', 'package' => 'bash'],
    ],
    'candidates' => [
        'status' => 'ok',
        'checked_at' => '2026-12-06T10:11:12Z',
        'entries' => [
            ['ref' => 'ghcr.io/acme/shop:1.2.4', 'better' => true, 'kind' => 'line'],
            ['ref' => 'ghcr.io/acme/shop:1.2.3@'.$digest, 'better' => true, 'kind' => 'same_tag'],
            ['ref' => 'ghcr.io/acme/shop:1.2.3', 'better' => true, 'kind' => 'same_tag'],
            ['ref' => 'docker.io/other/shop:1.2.4', 'better' => true, 'kind' => 'line'],
            ['ref' => 'ghcr.io/acme/shop:1.2.5', 'better' => false, 'kind' => 'line'],
            ['ref' => 'not a ref', 'better' => true, 'kind' => 'line'],
        ],
    ],
    'base_image_ref' => 'docker.io/library/nginx:1.27',
    'builds_image' => true,
    'is_baseline' => false,
    'grype_db_built_at' => $prior,
    'scanned_at' => $createdAt,
    'created_at' => $prior,
    'updated_at' => $createdAt,
]);

$legacyScan = new ImageScan;
$legacyScan->forceFill([
    'id' => 72,
    'uuid' => 'imagescanpublicid00072',
    'server_id' => 12,
    'image_id' => 'sha256:cccc',
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 102,
    'image_ref' => 'ghcr.io/acme/shop:1.2.2',
    'status' => 'failed',
    'error_code' => 'timeout',
    'error_context' => ['step' => 'grype', 'server' => '10.0.0.5'],
    'candidates' => [
        ['ref' => 'ghcr.io/acme/shop:1.2.0', 'better' => true, 'kind' => 'line'],
    ],
    'builds_image' => false,
    'is_baseline' => true,
    'created_at' => $prior,
    'updated_at' => $prior,
]);

$teamIgnore = new ImageScanIgnore;
$teamIgnore->forceFill([
    'id' => 81,
    'uuid' => 'imagescanignorepublicid81',
    'team_id' => 9,
    'resource_type' => null,
    'resource_id' => null,
    'vulnerability_id' => 'CVE-2026-1234',
    'package' => null,
    'reason' => 'Accepted risk',
    'expires_at' => null,
    'created_by' => 5,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$expiredIgnore = new ImageScanIgnore;
$expiredIgnore->forceFill([
    'id' => 82,
    'uuid' => 'imagescanignorepublicid82',
    'team_id' => 9,
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 101,
    'vulnerability_id' => null,
    'package' => 'openssl',
    'reason' => 'Waiting for the base image update',
    'expires_at' => '2020-01-01 00:00:00',
    'created_by' => null,
    'created_at' => $prior,
    'updated_at' => $prior,
]);

$instancePolicy = new ImageScanPolicy;
$instancePolicy->forceFill([
    'id' => 91,
    'uuid' => 'imagescanpolicypublicid91',
    'scope_type' => null,
    'scope_id' => null,
    'gate_mode' => 'on',
    'on_scan_error' => 'block',
    'count_medium' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$teamPolicy = new ImageScanPolicy;
$teamPolicy->forceFill([
    'id' => 92,
    'uuid' => 'imagescanpolicypublicid92',
    'scope_type' => 'App\\Models\\Team',
    'scope_id' => 9,
    'gate_mode' => null,
    'on_scan_error' => 'deploy',
    'count_medium' => null,
    'created_at' => $prior,
    'updated_at' => $prior,
]);

$state = new ImageScanNotificationState;
$state->forceFill([
    'id' => 95,
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 101,
    'team_id' => 9,
    'notified_ids' => ['CVE-2026-1234'],
    'notified_candidates' => ['ghcr.io/acme/shop:1.2.4'],
    'digest_ids' => ['CVE-2026-5678'],
    'check_reported' => true,
    'held_digests' => 2,
    'is_baseline' => false,
    'baseline_deployment_queue_id' => 401,
    'created_at' => $prior,
    'updated_at' => $createdAt,
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

$scanKeys = [
    'uuid', 'server_id', 'image_sbom_id', 'image_id', 'repo_digest', 'resource_type',
    'resource_id', 'image_ref', 'deployment_queue_id', 'status', 'error_code',
    'error_context', 'summary', 'findings', 'candidates', 'base_image_ref',
    'builds_image', 'is_baseline', 'grype_db_built_at', 'scanned_at', 'created_at',
];

$rows = [
    'teams' => [
        ['id' => 9, 'raw' => $team->getAttributes(), 'plain' => $plain(['name'], $team)],
    ],
    'servers' => [
        ['id' => 12, 'raw' => $server->getAttributes(), 'plain' => $plain(['uuid', 'name', 'ip'], $server)],
    ],
    'application_deployment_queues' => [
        ['id' => 401, 'raw' => $deployment->getAttributes(), 'plain' => $plain(['deployment_uuid', 'status'], $deployment)],
    ],
    'image_sboms' => [
        [
            'id' => 61,
            'raw' => $sbom->getAttributes(),
            'plain' => $plain(['server_id', 'image_id', 'platform', 'packages', 'packages_truncated', 'last_used_at'], $sbom),
        ],
    ],
    'image_scans' => [
        ['id' => 71, 'raw' => $scan->getAttributes(), 'plain' => $plain($scanKeys, $scan)],
        ['id' => 72, 'raw' => $legacyScan->getAttributes(), 'plain' => $plain($scanKeys, $legacyScan)],
    ],
    'image_scan_ignores' => [
        [
            'id' => 81,
            'raw' => $teamIgnore->getAttributes(),
            'plain' => $plain([
                'uuid', 'team_id', 'resource_type', 'resource_id', 'vulnerability_id',
                'package', 'reason', 'expires_at', 'created_by', 'created_at',
            ], $teamIgnore),
        ],
        [
            'id' => 82,
            'raw' => $expiredIgnore->getAttributes(),
            'plain' => $plain([
                'uuid', 'team_id', 'resource_type', 'resource_id', 'vulnerability_id',
                'package', 'reason', 'expires_at', 'created_by',
            ], $expiredIgnore),
        ],
    ],
    'image_scan_policies' => [
        [
            'id' => 91,
            'raw' => $instancePolicy->getAttributes(),
            'plain' => $plain([
                'uuid', 'scope_type', 'scope_id', 'gate_mode', 'on_scan_error', 'count_medium',
            ], $instancePolicy),
        ],
        [
            'id' => 92,
            'raw' => $teamPolicy->getAttributes(),
            'plain' => $plain([
                'uuid', 'scope_type', 'scope_id', 'gate_mode', 'on_scan_error', 'count_medium',
            ], $teamPolicy),
        ],
    ],
    'image_scan_notification_states' => [
        [
            'id' => 95,
            'raw' => $state->getAttributes(),
            'plain' => $plain([
                'resource_type', 'resource_id', 'team_id', 'notified_ids', 'notified_candidates',
                'digest_ids', 'check_reported', 'held_digests', 'is_baseline',
                'baseline_deployment_queue_id',
            ], $state),
        ],
    ],
];

echo json_encode(['app_key' => $appKey, 'rows' => $rows], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES);
