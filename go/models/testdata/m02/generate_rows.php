<?php

/**
 * Builds the M-02 model rows with the real PHP models and their casts.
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

use App\Models\Environment;
use App\Models\Project;
use App\Models\ProjectSetting;
use App\Models\ResourceLink;
use App\Models\Star;
use App\Models\Tag;
use App\Models\UserChangelogRead;

$createdAt = '2026-05-06 07:08:09';

$project = new Project;
$project->forceFill([
    'id' => 21,
    'uuid' => 'projectpublicid123456789',
    'name' => '<b>Analytical Engine</b>',
    'description' => ' <i>Notes</i> ',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'icon_path' => 'projects/engine.png',
    'icon_storage_type' => 'local',
    'canvas_position' => ['x' => 40, 'y' => 80],
]);

$otherProject = new Project;
$otherProject->forceFill([
    'id' => 22,
    'uuid' => 'projectpublicid987654321',
    'name' => 'zeta Engine',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$setting = new ProjectSetting;
$setting->forceFill([
    'id' => 23,
    'project_id' => 21,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherSetting = new ProjectSetting;
$otherSetting->forceFill([
    'id' => 24,
    'project_id' => 22,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$environment = new Environment;
$environment->forceFill([
    'id' => 31,
    'name' => ' Production / EU ',
    'project_id' => 21,
    'uuid' => 'environmentpublicid12345',
    'description' => ' <i>Env Notes</i> ',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'canvas_positions' => ['application:1' => ['x' => 10, 'y' => 20]],
]);

$staging = new Environment;
$staging->forceFill([
    'id' => 32,
    'name' => 'Staging',
    'project_id' => 21,
    'uuid' => 'environmentpublicid23456',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$development = new Environment;
$development->forceFill([
    'id' => 33,
    'name' => 'Development',
    'project_id' => 21,
    'uuid' => 'environmentpublicid34567',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherEnvironment = new Environment;
$otherEnvironment->forceFill([
    'id' => 34,
    'name' => 'production',
    'project_id' => 22,
    'uuid' => 'environmentpublicid45678',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$tag = new Tag;
$tag->forceFill([
    'id' => 41,
    'uuid' => 'tagpublicid123456789012',
    'name' => 'BACKEND',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$otherTag = new Tag;
$otherTag->forceFill([
    'id' => 42,
    'uuid' => 'tagpublicid234567890123',
    'name' => 'API',
    'team_id' => 9,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$star = new Star;
$star->forceFill([
    'id' => 51,
    'user_id' => 7,
    'starrable_type' => 'App\\Models\\Application',
    'starrable_id' => 99,
    'position' => 2,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$link = new ResourceLink;
$link->forceFill([
    'id' => 61,
    'uuid' => 'resourcelinkpublicid1234',
    'environment_id' => 31,
    'source_type' => 'App\\Models\\Application',
    'source_id' => 99,
    'target_type' => 'App\\Models\\Service',
    'target_id' => 100,
    'label' => 'App -> Service',
    'created_by' => 7,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$changelogRead = new UserChangelogRead;
$changelogRead->forceFill([
    'id' => 71,
    'user_id' => 7,
    'release_tag' => 'v4.5.0',
    'read_at' => '2026-11-01 09:00:00',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

$rows = [
    'projects' => [
        [
            'id' => 21,
            'raw' => $project->getAttributes(),
            'plain' => $plain(['uuid', 'name', 'description', 'team_id', 'icon_path', 'icon_storage_type', 'canvas_position'], $project),
        ],
        [
            'id' => 22,
            'raw' => $otherProject->getAttributes(),
            'plain' => $plain(['uuid', 'name', 'description', 'team_id'], $otherProject),
        ],
    ],
    'project_settings' => [
        [
            'id' => 23,
            'raw' => $setting->getAttributes(),
            'plain' => $plain(['project_id'], $setting),
        ],
        [
            'id' => 24,
            'raw' => $otherSetting->getAttributes(),
            'plain' => $plain(['project_id'], $otherSetting),
        ],
    ],
    'environments' => [
        [
            'id' => 31,
            'raw' => $environment->getAttributes(),
            'plain' => $plain(['name', 'project_id', 'uuid', 'description', 'canvas_positions'], $environment),
        ],
        [
            'id' => 32,
            'raw' => $staging->getAttributes(),
            'plain' => $plain(['name', 'project_id', 'uuid'], $staging),
        ],
        [
            'id' => 33,
            'raw' => $development->getAttributes(),
            'plain' => $plain(['name', 'project_id', 'uuid'], $development),
        ],
        [
            'id' => 34,
            'raw' => $otherEnvironment->getAttributes(),
            'plain' => $plain(['name', 'project_id', 'uuid'], $otherEnvironment),
        ],
    ],
    'tags' => [
        [
            'id' => 41,
            'raw' => $tag->getAttributes(),
            'plain' => $plain(['uuid', 'name', 'team_id'], $tag),
        ],
        [
            'id' => 42,
            'raw' => $otherTag->getAttributes(),
            'plain' => $plain(['uuid', 'name', 'team_id'], $otherTag),
        ],
    ],
    'stars' => [
        [
            'id' => 51,
            'raw' => $star->getAttributes(),
            'plain' => $plain(['user_id', 'starrable_type', 'starrable_id', 'position'], $star),
        ],
    ],
    'resource_links' => [
        [
            'id' => 61,
            'raw' => $link->getAttributes(),
            'plain' => $plain([
                'uuid', 'environment_id', 'source_type', 'source_id',
                'target_type', 'target_id', 'label', 'created_by',
            ], $link),
        ],
    ],
    'user_changelog_reads' => [
        [
            'id' => 71,
            'raw' => $changelogRead->getAttributes(),
            'plain' => $plain(['user_id', 'release_tag'], $changelogRead),
        ],
    ],
];

echo json_encode(
    ['app_key' => $appKey, 'rows' => $rows],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
