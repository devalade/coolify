<?php

/**
 * Builds the M-06 model rows (environment variables, shared variables, local
 * file and persistent volumes, and secret manager links) with the real PHP
 * models and their casts. The Go test inserts the raw attributes, reads them
 * through its models, updates them, creates rows through Go, and asks
 * verify_rows.php to read all of it back.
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
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\IntegrationToken;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Project;
use App\Models\SecretManagerLink;
use App\Models\SharedEnvironmentVariable;
use App\Models\Team;

$createdAt = '2026-12-06 10:11:12';
$version = config('constants.coolify.version');

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'description' => 'Owns the resources',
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

$application = new Application;
$application->setRelation('additional_servers', collect());
$application->forceFill([
    'id' => 101,
    'uuid' => 'applicationpublicid0101',
    'name' => 'Storefront',
    'git_repository' => 'acme/storefront',
    'git_branch' => 'main',
    'build_pack' => 'nixpacks',
    'environment_id' => 31,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$compose = new Application;
$compose->setRelation('additional_servers', collect());
$compose->forceFill([
    'id' => 102,
    'uuid' => 'applicationpublicid0102',
    'name' => 'Compose',
    'git_repository' => 'acme/compose',
    'git_branch' => 'main',
    'build_pack' => 'dockercompose',
    'docker_compose_raw' => "services:\n  web:\n    image: nginx",
    'environment_id' => 31,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$variable = static function (int $id, array $attributes) use ($createdAt, $version): EnvironmentVariable {
    $variable = new EnvironmentVariable;
    $variable->forceFill(array_merge([
        'id' => $id,
        'uuid' => 'environmentvariable'.str_pad((string) $id, 10, '0', STR_PAD_LEFT),
        'version' => $version,
        'created_at' => $createdAt,
        'updated_at' => $createdAt,
    ], $attributes));

    return $variable;
};

$appName = $variable(501, [
    'key' => 'APP_NAME',
    'value' => 'Storefront',
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$multiline = $variable(502, [
    'key' => 'MULTILINE_FILE',
    'value' => "line one\nline two",
    'is_multiline' => true,
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$sharedReference = $variable(503, [
    'key' => 'SHARED_REF',
    'value' => '{{team.DATABASE_PASSWORD}}',
    'is_shared' => true,
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$magic = $variable(504, [
    'key' => 'SERVICE_PASSWORD_DB',
    'value' => 'generated',
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 102,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$previewName = $variable(505, [
    'key' => 'APP_NAME',
    'value' => 'Storefront',
    'is_preview' => true,
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$buildpackControl = $variable(506, [
    'key' => 'NIXPACKS_NODE_VERSION',
    'value' => '22',
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$lockedReference = $variable(507, [
    'key' => 'LOCKED_REF',
    'value' => '{{team.LOCKED_SECRET}}',
    'is_shared' => true,
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$requiredEmpty = $variable(508, [
    'key' => 'REQUIRED_EMPTY',
    'value' => '',
    'is_required' => true,
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$reference = $variable(509, [
    'key' => 'REF',
    'value' => '$APP_NAME',
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$trimmed = $variable(510, [
    'key' => 'TRIMMED',
    'value' => "  spaced value  \n",
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);
$legacyNull = $variable(511, [
    'key' => 'LEGACY_NULL',
    'value' => null,
    'preserve_compose_null' => true,
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'is_runtime' => true,
    'is_buildtime' => true,
]);

$shared = static function (int $id, array $attributes) use ($createdAt, $version): SharedEnvironmentVariable {
    $shared = new SharedEnvironmentVariable;
    $shared->forceFill(array_merge([
        'id' => $id,
        'version' => $version,
        'created_at' => $createdAt,
        'updated_at' => $createdAt,
    ], $attributes));

    return $shared;
};

$teamVariable = $shared(601, [
    'key' => 'DATABASE_PASSWORD',
    'value' => 's3cr3t',
    'type' => 'team',
    'team_id' => 9,
]);
$projectVariable = $shared(602, [
    'key' => 'PROJECT_TOKEN',
    'value' => 'project-token',
    'type' => 'project',
    'team_id' => 9,
    'project_id' => 21,
]);
$lockedVariable = $shared(603, [
    'key' => 'LOCKED_SECRET',
    'value' => 'locked-value',
    'type' => 'team',
    'team_id' => 9,
    'is_shown_once' => true,
]);

$file = new LocalFileVolume;
$file->forceFill([
    'id' => 701,
    'uuid' => 'localfilevolume000701',
    'fs_path' => 'config/app.conf',
    'mount_path' => '/etc/app.conf',
    'content' => 'listen 80;',
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 101,
    'is_preview_suffix_enabled' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);
$directory = new LocalFileVolume;
$directory->forceFill([
    'id' => 702,
    'uuid' => 'localfilevolume000702',
    'fs_path' => '/etc/ssl',
    'content' => null,
    'is_directory' => true,
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 101,
    'is_preview_suffix_enabled' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$persistent = new LocalPersistentVolume;
$persistent->forceFill([
    'id' => 801,
    'uuid' => 'localpersistentvolum801',
    'name' => '  data  ',
    'mount_path' => 'var/lib/data',
    'host_path' => 'mnt/data',
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 101,
    'is_preview_suffix_enabled' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);
$uploads = new LocalPersistentVolume;
$uploads->forceFill([
    'id' => 802,
    'uuid' => 'localpersistentvolum802',
    'name' => 'uploads',
    'mount_path' => '/uploads',
    'host_path' => null,
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 101,
    'is_preview_suffix_enabled' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);
$duplicate = new LocalPersistentVolume;
$duplicate->forceFill([
    'id' => 803,
    'uuid' => 'localpersistentvolum803',
    'name' => '  data  ',
    'mount_path' => '/data',
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 101,
    'is_preview_suffix_enabled' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$token = new IntegrationToken;
$token->forceFill([
    'id' => 901,
    'uuid' => 'integrationtoken00901',
    'team_id' => 9,
    'provider' => 'doppler',
    'name' => 'Doppler',
    'token' => 'dp.st.secret',
    'capabilities' => ['secrets'],
    'metadata' => ['timeout' => 30],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$link = new SecretManagerLink;
$link->forceFill([
    'id' => 1001,
    'uuid' => 'secretmanagerlink1001',
    'resourceable_type' => 'App\\Models\\Application',
    'resourceable_id' => 101,
    'integration_token_id' => 901,
    'settings' => ['project' => 'shop', 'config' => 'dev'],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    $attributes = $model->getAttributes();
    foreach ($keys as $key) {
        // A column that the row does not set reads NULL in memory even when
        // the database fills its default, so only the set columns are listed.
        if (! array_key_exists($key, $attributes)) {
            continue;
        }
        $values[$key] = $model->{$key};
    }

    return $values;
};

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
    'applications' => [
        [
            'id' => 101,
            'raw' => $application->getAttributes(),
            'plain' => $plain(['uuid', 'name', 'git_repository', 'git_branch', 'build_pack', 'environment_id'], $application),
        ],
        [
            'id' => 102,
            'raw' => $compose->getAttributes(),
            'plain' => $plain(['uuid', 'name', 'git_repository', 'git_branch', 'build_pack', 'environment_id'], $compose),
        ],
    ],
    'environment_variables' => [
        ['id' => 501, 'raw' => $appName->getAttributes(), 'plain' => $plain([
            'key', 'value', 'is_preview', 'is_shared', 'is_multiline', 'is_literal', 'is_runtime',
            'is_buildtime', 'is_required', 'is_shown_once', 'uses_legacy_escaping',
            'preserve_compose_null', 'version', 'resourceable_type', 'resourceable_id', 'comment',
        ], $appName)],
        ['id' => 502, 'raw' => $multiline->getAttributes(), 'plain' => $plain(['key', 'value', 'is_multiline', 'is_shared'], $multiline)],
        ['id' => 503, 'raw' => $sharedReference->getAttributes(), 'plain' => $plain(['key', 'value', 'is_shared'], $sharedReference)],
        ['id' => 504, 'raw' => $magic->getAttributes(), 'plain' => $plain(['key', 'value', 'resourceable_id'], $magic)],
        ['id' => 505, 'raw' => $previewName->getAttributes(), 'plain' => $plain(['key', 'value', 'is_preview'], $previewName)],
        ['id' => 506, 'raw' => $buildpackControl->getAttributes(), 'plain' => $plain(['key', 'value'], $buildpackControl)],
        ['id' => 507, 'raw' => $lockedReference->getAttributes(), 'plain' => $plain(['key', 'value', 'is_shared'], $lockedReference)],
        ['id' => 508, 'raw' => $requiredEmpty->getAttributes(), 'plain' => $plain(['key', 'value', 'is_required'], $requiredEmpty)],
        ['id' => 509, 'raw' => $reference->getAttributes(), 'plain' => $plain(['key', 'value'], $reference)],
        ['id' => 510, 'raw' => $trimmed->getAttributes(), 'plain' => $plain(['key', 'value'], $trimmed)],
        ['id' => 511, 'raw' => $legacyNull->getAttributes(), 'plain' => $plain(['key', 'value', 'preserve_compose_null'], $legacyNull)],
    ],
    'shared_environment_variables' => [
        ['id' => 601, 'raw' => $teamVariable->getAttributes(), 'plain' => $plain(['key', 'value', 'type', 'team_id', 'project_id', 'environment_id', 'server_id', 'is_shown_once', 'is_multiline', 'is_literal', 'version', 'comment'], $teamVariable)],
        ['id' => 602, 'raw' => $projectVariable->getAttributes(), 'plain' => $plain(['key', 'value', 'type', 'team_id', 'project_id'], $projectVariable)],
        ['id' => 603, 'raw' => $lockedVariable->getAttributes(), 'plain' => $plain(['key', 'value', 'type', 'team_id', 'is_shown_once'], $lockedVariable)],
    ],
    'local_file_volumes' => [
        ['id' => 701, 'raw' => $file->getAttributes(), 'plain' => $plain([
            'uuid', 'fs_path', 'fs_path_hash', 'mount_path', 'content', 'resource_type', 'resource_id',
            'is_directory', 'is_host_file', 'is_based_on_git', 'is_preview_suffix_enabled', 'chown', 'chmod',
            'variable_fs_path',
        ], $file)],
        ['id' => 702, 'raw' => $directory->getAttributes(), 'plain' => $plain(['uuid', 'fs_path', 'fs_path_hash', 'content', 'is_directory'], $directory)],
    ],
    'local_persistent_volumes' => [
        ['id' => 801, 'raw' => $persistent->getAttributes(), 'plain' => $plain([
            'uuid', 'name', 'mount_path', 'host_path', 'container_id', 'resource_type', 'resource_id',
            'is_preview_suffix_enabled', 'standalone_sqlite_id', 'ignores_compose_driver_options',
        ], $persistent)],
        ['id' => 802, 'raw' => $uploads->getAttributes(), 'plain' => $plain(['uuid', 'name', 'mount_path', 'host_path'], $uploads)],
        ['id' => 803, 'raw' => $duplicate->getAttributes(), 'plain' => $plain(['uuid', 'name', 'mount_path'], $duplicate)],
    ],
    'integration_tokens' => [
        ['id' => 901, 'raw' => $token->getAttributes(), 'plain' => $plain(['uuid', 'team_id', 'provider', 'name', 'token'], $token)],
    ],
    'secret_manager_links' => [
        ['id' => 1001, 'raw' => $link->getAttributes(), 'plain' => $plain([
            'uuid', 'resourceable_type', 'resourceable_id', 'integration_token_id', 'settings',
        ], $link)],
    ],
];

echo json_encode([
    'app_key' => $appKey,
    'version' => $version,
    'rows' => $rows,
], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES);
