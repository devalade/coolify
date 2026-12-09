<?php

/**
 * Round-trips the morph type columns between PHP and Go for M-16.
 *
 * Mode `seed` inserts an application and an environment variable through the
 * query builder, with the type that PHP's getMorphClass() produces, and prints
 * the rows' ids. Mode `verify` reads the environment variable that Go wrote
 * and checks that PHP resolves it to the same application.
 *
 * Usage:
 *   php morph_roundtrip.php /path/to/vendor/autoload.php seed < config.json
 *   php morph_roundtrip.php /path/to/vendor/autoload.php verify < config.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$mode = $argv[2] ?? '';
if (! in_array($mode, ['seed', 'verify'], true)) {
    fwrite(STDERR, "Pass seed or verify as the second argument.\n");
    exit(1);
}

$input = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);

$appKey = 'base64:'.base64_encode(random_bytes(32));
putenv('APP_KEY='.$appKey);
$_ENV['APP_KEY'] = $appKey;
$_SERVER['APP_KEY'] = $appKey;
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

config(['database.default' => 'pgsql']);
config(['database.connections.pgsql' => array_merge(
    config('database.connections.pgsql'),
    ['url' => null],
    $input['database']
)]);
Illuminate\Support\Facades\DB::purge('pgsql');

$now = '2026-12-08 09:10:11';

if ($mode === 'seed') {
    Illuminate\Support\Facades\DB::table('teams')->insert([
        'id' => 9,
        'name' => 'Morph map team',
        'created_at' => $now,
        'updated_at' => $now,
    ]);
    Illuminate\Support\Facades\DB::table('projects')->insert([
        'id' => 21,
        'uuid' => 'projectpublicid000021',
        'name' => 'Morph map project',
        'team_id' => 9,
        'created_at' => $now,
        'updated_at' => $now,
    ]);
    Illuminate\Support\Facades\DB::table('environments')->insert([
        'id' => 31,
        'uuid' => 'environmentpublicid00031',
        'name' => 'production',
        'project_id' => 21,
        'created_at' => $now,
        'updated_at' => $now,
    ]);
    Illuminate\Support\Facades\DB::table('applications')->insert([
        'id' => 101,
        'uuid' => 'applicationpublicid0101',
        'name' => 'Storefront',
        'git_repository' => 'acme/storefront',
        'git_branch' => 'main',
        'build_pack' => 'nixpacks',
        'environment_id' => 31,
        'status' => 'running:healthy',
        'created_at' => $now,
        'updated_at' => $now,
    ]);

    $morph = (new App\Models\Application)->getMorphClass();
    Illuminate\Support\Facades\DB::table('environment_variables')->insert([
        'id' => 501,
        'uuid' => 'environmentvariable000000501',
        'key' => 'APP_NAME',
        'value' => null,
        'resourceable_type' => $morph,
        'resourceable_id' => 101,
        'created_at' => $now,
        'updated_at' => $now,
    ]);

    echo json_encode([
        'morph' => $morph,
        'application_id' => 101,
        'environment_variable_id' => 501,
    ], JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR), "\n";

    exit(0);
}

$id = (int) ($input['environment_variable_id'] ?? 0);
$variable = App\Models\EnvironmentVariable::find($id);
if ($variable === null) {
    fwrite(STDERR, "environment variable {$id} is missing\n");
    exit(1);
}

$expectedMorph = (new App\Models\Application)->getMorphClass();
if ($variable->resourceable_type !== $expectedMorph) {
    fwrite(STDERR, "resourceable_type is {$variable->resourceable_type}, want {$expectedMorph}\n");
    exit(1);
}

$resource = $variable->resourceable;
if (! $resource instanceof App\Models\Application || $resource->id !== 101) {
    fwrite(STDERR, 'resourceable does not resolve to application 101: '.get_debug_type($resource)."\n");
    exit(1);
}

echo json_encode([
    'morph' => $variable->resourceable_type,
    'resolved' => $resource->getMorphClass(),
], JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR), "\n";
