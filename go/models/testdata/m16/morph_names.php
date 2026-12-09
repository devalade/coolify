<?php

/**
 * Prints the morph class name and table of every model that Coolify stores in
 * a polymorphic type column. The Go morph map must match this output, because
 * the app registers no morph map and the rows hold the class names.
 *
 * Usage:
 *   php morph_names.php /path/to/vendor/autoload.php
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

$classes = [
    App\Models\Application::class,
    App\Models\ApplicationPreview::class,
    App\Models\Service::class,
    App\Models\ServiceApplication::class,
    App\Models\ServiceDatabase::class,
    App\Models\StandalonePostgresql::class,
    App\Models\StandaloneMysql::class,
    App\Models\StandaloneMariadb::class,
    App\Models\StandaloneMongodb::class,
    App\Models\StandaloneRedis::class,
    App\Models\StandaloneKeydb::class,
    App\Models\StandaloneDragonfly::class,
    App\Models\StandaloneClickhouse::class,
    App\Models\StandaloneSqlite::class,
    App\Models\LocalFileVolume::class,
    App\Models\LocalPersistentVolume::class,
    App\Models\Server::class,
    App\Models\Team::class,
    App\Models\User::class,
    App\Models\StandaloneDocker::class,
    App\Models\SwarmDocker::class,
    App\Models\GithubApp::class,
    App\Models\GitlabApp::class,
    App\Models\GiteaApp::class,
];

$morphs = [];
foreach ($classes as $class) {
    $model = new $class;
    $morphs[$model->getMorphClass()] = [
        'morph' => $model->getMorphClass(),
        'table' => $model->getTable(),
    ];
}

echo json_encode($morphs, JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR), "\n";
