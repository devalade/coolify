<?php

/**
 * Writes scripts.json from the real PHP DatabaseImportCommandBuilder, so the Go
 * builder is compared with the PHP output and not with itself.
 *
 *     php generate_scripts.php
 *
 * The packages come from a checkout that has vendor/.
 */
$root = dirname(__DIR__, 5);
$autoload = $root.'/vendor/autoload.php';
if (! is_file($autoload)) {
    fwrite(STDERR, "run composer install or link vendor/ from the main checkout\n");
    exit(1);
}

require $autoload;

use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneSqlite;
use App\Support\DatabaseImport\DatabaseImportCommandBuilder;

$builder = new DatabaseImportCommandBuilder;

// The real models, because the builder reads the image only from a Model and
// resolves the SQLite file through databaseFilePath().
$resources = [
    'postgresql' => (new StandalonePostgresql)->forceFill(['image' => 'postgres:18-alpine']),
    'mysql' => (new StandaloneMysql)->forceFill(['image' => 'mysql:8.4']),
    'mariadb' => (new StandaloneMariadb)->forceFill(['image' => 'mariadb:11']),
    'mongodb' => (new StandaloneMongodb)->forceFill(['image' => 'mongo:8.0']),
    'sqlite' => (new StandaloneSqlite)->forceFill(['image' => 'sqlite:3', 'sqlite_databases' => 'database.sqlite']),
];

$restore = [];
foreach ($resources as $name => $resource) {
    foreach ([
        'single' => ['dump_all' => false, 'replace_existing' => false, 'keep_owners' => false],
        'dump-all' => ['dump_all' => true, 'replace_existing' => false, 'keep_owners' => false],
        'replace' => ['dump_all' => false, 'replace_existing' => true, 'keep_owners' => false],
        'keep-owners' => ['dump_all' => false, 'replace_existing' => false, 'keep_owners' => true],
    ] as $label => $options) {
        if ($label === 'replace' && in_array($name, ['sqlite', 'mongodb'], true)) {
            $options = ['dump_all' => false, 'replace_existing' => true, 'keep_owners' => false];
        }
        if ($label === 'dump-all' && ! in_array($name, ['postgresql', 'mysql', 'mariadb'], true)) {
            continue;
        }
        if ($label === 'keep-owners' && $name !== 'postgresql') {
            continue;
        }

        $script = $builder->buildRestoreCommand(
            $resource,
            '/tmp/restore_11111111-1111-4111-8111-111111111111',
            dumpAll: $options['dump_all'],
            replaceExisting: $options['replace_existing'],
            keepOwners: $options['keep_owners'],
            sqliteDatabase: $name === 'sqlite' ? 'database.sqlite' : null,
            restoreMysqlUsers: in_array($name, ['mysql', 'mariadb'], true) && $label === 'dump-all',
        );

        $restore[] = [
            'name' => $name.'-'.$label,
            'resource' => $name,
            'path' => '/tmp/restore_11111111-1111-4111-8111-111111111111',
            'dump_all' => $options['dump_all'],
            'replace_existing' => $options['replace_existing'],
            'keep_owners' => $options['keep_owners'],
            'restore_mysql_users' => in_array($name, ['mysql', 'mariadb'], true) && $label === 'dump-all',
            'script' => normalizeSuffix($script),
        ];
    }
}

$scan = [];
foreach (['postgresql', 'mysql'] as $name) {
    $resource = $resources[$name];
    foreach (['single', 'dump-all'] as $label) {
        $command = $builder->buildPostgresRestoreScanScript(
            $resource,
            '/tmp/restore_11111111-1111-4111-8111-111111111111',
        );
        $scan[] = [
            'name' => $name.'-'.$label,
            'resource' => $name,
            'dump_all' => $label === 'dump-all',
            'script' => $command,
            'safety' => $builder->buildPostgresSafetyCommand(
                $resource,
                'goldenpostgres0000000001',
                '/tmp/restore_11111111-1111-4111-8111-111111111111',
            ),
        ];
    }
}

$normalize = [];
foreach ([
    'plain' => ['/tmp/restore_11111111-1111-4111-8111-111111111111', '/tmp/restore.prepared'],
    'quoted' => ["/tmp/a b'c", "/tmp/out'dir"],
] as $name => [$source, $target]) {
    $normalize[] = ['name' => $name, 'source' => $source, 'target' => $target, 'script' => $builder->buildNormalizeScript($source, $target)];
}

$supports = [];
foreach ($resources as $name => $resource) {
    $supports[] = ['name' => $name, 'supports' => $builder->supports($resource), 'type' => $builder->databaseType($resource)];
}

$data = [
    'restore' => $restore,
    'scan' => $scan,
    'normalize' => $normalize,
    'supports' => $supports,
];

file_put_contents(__DIR__.'/scripts.json', json_encode($data, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");

echo 'wrote scripts.json ('.count($restore).' restore, '.count($scan).' scan, '.count($normalize)." normalize)\n";

function normalizeSuffix(string $script): string
{
    return preg_replace('/coolify_restore_(new|old)_[0-9a-f]{32}/', 'coolify_restore_$1_<suffix>', $script);
}
