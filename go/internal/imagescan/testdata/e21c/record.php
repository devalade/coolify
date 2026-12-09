<?php

/**
 * Records what the PHP image scan jobs do, so the Go port proves the same
 * commands and the same stored values.
 *
 * Usage:
 *   php record.php /path/to/coolify/vendor/autoload.php > fixture.json
 *
 * It needs the task database (DB_DATABASE, default coolify_e21c) with the
 * schema of tests/Fixtures/schema/pgsql-schema.sql.
 */

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "pass the PHP app's vendor/autoload.php as the first argument\n");
    exit(1);
}
$base = dirname(__DIR__, 5);

$env = [
    'APP_KEY' => 'base64:'.base64_encode(str_repeat("\x07", 32)),
    'APP_ENV' => 'testing',
    'APP_DEBUG' => 'true',
    'APP_URL' => 'http://localhost',
    'DB_CONNECTION' => 'pgsql',
    'DB_HOST' => '127.0.0.1',
    'DB_PORT' => '55432',
    'DB_DATABASE' => getenv('DB_DATABASE') ?: 'coolify_e21c',
    'DB_USERNAME' => 'postgres',
    'DB_PASSWORD' => 'pg',
    'CACHE_STORE' => 'array',
    'QUEUE_CONNECTION' => 'sync',
    'SESSION_DRIVER' => 'array',
    'BROADCAST_CONNECTION' => 'log',
    'OTEL_SDK_DISABLED' => 'true',
    'SELF_HOSTED' => 'true',
];
foreach ($env as $key => $value) {
    $_ENV[$key] = $value;
    $_SERVER[$key] = $value;
    putenv("$key=$value");
}

require $autoload;
$app = require $base.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();
config(['database.default' => 'pgsql']);

use App\Enums\ImageScanStatus;
use App\Jobs\PrepareImageScannerJob;
use App\Jobs\RefreshImageScanSummariesJob;
use App\Jobs\ScanResourceImagesJob;
use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\Environment;
use App\Models\ImageScan;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\StandaloneDocker;
use Illuminate\Process\FakeProcessResult;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;

function resetDatabase(): void
{
    foreach ([
        'image_scans', 'image_sboms', 'server_host_scans', 'shared_environment_variables',
        'environment_variables', 'application_settings', 'applications', 'standalone_dockers',
        'standalone_dockers', 'environments', 'projects', 'servers', 'server_settings', 'private_keys', 'image_scan_policies',
        'image_scan_ignores', 'image_scan_notification_states', 'activity_log',
        'application_deployment_queues', 'teams',
    ] as $table) {
        DB::table($table)->delete();
    }
    DB::statement("SELECT setval('teams_id_seq', 1, false)");
    DB::statement("SELECT setval('servers_id_seq', 1, false)");
    DB::statement("SELECT setval('image_scans_id_seq', 1, false)");
    DB::statement("SELECT setval('image_sboms_id_seq', 1, false)");
    DB::statement("SELECT setval('applications_id_seq', 1, false)");
    DB::statement("SELECT setval('standalone_dockers_id_seq', 1, false)");
    DB::statement("SELECT setval('projects_id_seq', 1, false)");
    DB::statement("SELECT setval('environments_id_seq', 1, false)");
    DB::statement("SELECT setval('standalone_dockers_id_seq', 1, false)");
    Cache::flush();
    Queue::fake();
    Event::fake([App\Events\ImageScanUpdated::class, App\Events\ServerPatchCheckFinished::class]);
}

function seedTeam(): void
{
    DB::table('teams')->insert(['id' => 1, 'name' => 'Golden Team', 'personal_team' => false]);
    DB::statement("SELECT setval('teams_id_seq', 1, true)");
}

function seedServer(bool $scanEnabled = true): Server
{
    $key = openssl_pkey_new(['private_key_type' => OPENSSL_KEYTYPE_ED25519]);
    openssl_pkey_export($key, $pem);
    $privateKey = PrivateKey::query()->forceCreate(['uuid' => 'e21ckey000000000000001', 'name' => 'golden', 'private_key' => $pem, 'team_id' => 1]);
    $server = Server::query()->forceCreate([
        'uuid' => 'e21csrv000000000000001',
        'name' => 'scan-host',
        'ip' => '10.0.0.9',
        'port' => 22,
        'user' => 'root',
        'team_id' => 1,
        'private_key_id' => $privateKey->id,
    ]);
    ServerSetting::query()->updateOrCreate(['server_id' => $server->id], [
        'is_reachable' => true,
        'is_usable' => true,
        'is_image_scan_enabled' => $scanEnabled,
        'image_scan_memory_mb' => 1024,
        'image_scan_syft_timeout' => 600,
        'image_scan_grype_timeout' => 600,
        'image_scan_cpus' => 1,
    ]);
    if (StandaloneDocker::query()->where('server_id', $server->id)->doesntExist()) {
        DB::table('standalone_dockers')->insert([
            'uuid' => 'e21cnet000000000000001',
            'name' => 'golden-net',
            'network' => 'coolify',
            'server_id' => $server->id,
            'created_at' => now(),
            'updated_at' => now(),
        ]);
    }

    return $server->refresh()->load('settings');
}

function seedApplication(Server $server): Application
{
    $project = Project::query()->forceCreate(['uuid' => 'e21cprj000000000000001', 'name' => 'Golden', 'team_id' => 1]);
    $environment = Environment::query()->where('project_id', $project->id)->first();
    if ($environment === null) {
        DB::table('environments')->insert([
            'name' => 'production',
            'project_id' => $project->id,
            'uuid' => 'e21cenv000000000000001',
            'created_at' => now(),
            'updated_at' => now(),
        ]);
        $environment = Environment::query()->where('project_id', $project->id)->firstOrFail();
    }
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->first();
    $application = Application::query()->forceCreate([
        'uuid' => 'e21capp000000000000001',
        'name' => 'golden-app',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => StandaloneDocker::class,
        'build_pack' => 'dockerimage',
        'git_repository' => 'https://github.com/example/golden.git',
        'git_branch' => 'main',
        'docker_registry_image_name' => 'nginx',
        'docker_registry_image_tag' => '1.27',
        'ports_exposes' => '80',
        'http_basic_auth_bcrypt_cost' => 10,
        'http_basic_auth_argon2id_memory_cost' => 65536,
        'http_basic_auth_argon2id_time_cost' => 4,
    ]);
    ApplicationSetting::query()->updateOrCreate(['application_id' => $application->id], [
        'is_image_scan_enabled' => true,
        'image_builds_by_team' => false,
    ]);

    return $application->refresh()->load('settings');
}

function fakeProcess(array $replies): array
{
    $calls = [];
    Process::fake(function ($process) use ($replies, &$calls) {
        $command = is_array($process->command) ? implode("\n", $process->command) : $process->command;
        $input = $process->input;
        $text = $command."\n".(string) $input;
        $batch = $input === null ? '' : $input;
        $calls[] = $batch;
        foreach ($replies as $reply) {
            if (! str_contains($text, $reply['match'])) {
                continue;
            }

            return new FakeProcessResult(
                exitCode: $reply['exit_code'] ?? 0,
                output: $reply['stdout'] ?? '',
                errorOutput: $reply['stderr'] ?? '',
            );
        }

        return new FakeProcessResult(exitCode: 0, output: '');
    });

    return [function () use (&$calls) { return $calls; }];
}

function marker(string $step, int $code = 0, ?int $size = null): string
{
    return 'coolify-scan-exit '.$step.' '.$code.($size === null ? '' : ' '.$size);
}

function payload(string $body): string
{
    return "coolify-scan-payload\n".$body;
}

function normalizeCommands(array $calls): array
{
    $commands = array_values(array_filter($calls, fn (string $call) => $call !== ''));
    if ($commands === []) {
        return [];
    }
    preg_match('/coolify-scan-([a-z0-9]{8,32})/', implode("\n", $commands), $match);
    $run = $match[1] ?? '';

    return array_map(fn (string $command) => $run === '' ? $command : str_replace($run, 'e21crun0000000000000001', $command), $commands);
}

$imageID = 'sha256:'.str_repeat('a', 64);
$repoDigest = 'sha256:'.str_repeat('b', 64);
$syftRow = json_encode(['id' => 'pkg-1', 'name' => 'openssl', 'version' => '3.0.1', 'type' => 'deb', 'licenses' => ['Apache-2.0'], 'purl' => 'pkg:deb/openssl@3.0.1']);
$grypeRows = [
    json_encode(['eol' => null]),
    json_encode(['id' => 'CVE-2024-1', 'sev' => 'high', 'pkg' => 'openssl', 'ver' => '3.0.1', 'type' => 'deb', 'fix' => 'fixed', 'fixv' => ['3.0.2'], 'kev' => true, 'epss' => 0.01, 'risk' => 6.5, 'cvss' => [], 'rcvss' => [], 'ns' => 'debian:distro', 'mt' => 'exact-indirect-match', 'desc' => 'A problem in openssl.']),
    json_encode(['eol' => null]),
    json_encode(['id' => 'CVE-2024-2', 'sev' => 'low', 'pkg' => 'zlib', 'ver' => '1.3', 'type' => 'deb', 'fix' => 'wont-fix', 'kev' => false, 'cvss' => [], 'rcvss' => [], 'ns' => 'debian:distro', 'mt' => 'exact-indirect-match']),
];

$fixture = [];

// 1. The scanner preparation.
resetDatabase();
seedTeam();
$server = seedServer();
[$calls] = fakeProcess([
    ['match' => 'coolify-scan-exit pull-syft', 'stdout' => marker('pull-syft', 0)."\n".marker('pull-grype', 0)."\n".marker('pull-regctl', 0)."\n".marker('pull-init', 0)."\n".marker('db-volume', 0)],
    ['match' => 'coolify-scan-exit db-update', 'stdout' => marker('db-update', 0)],
    ['match' => 'coolify-scan-exit db-status', 'stdout' => marker('db-status', 0)."\n".payload('{"valid":true,"built":"2026-12-08T00:00:00Z"}')],
    ['match' => 'coolify-scan-exit scanner-images', 'stdout' => marker('scanner-images', 0)],
    ['match' => 'coolify-scan-exit disk-db', 'stdout' => marker('disk-db', 0, 512)."\n".marker('disk-sboms', 0, 128)],
]);
(new PrepareImageScannerJob($server))->handle();
$fixture['prepare-image-scanner'] = [
    'commands' => normalizeCommands($calls()),
    'state' => Cache::get(PrepareImageScannerJob::stateCacheKey($server)),
    'built_at' => Cache::get(PrepareImageScannerJob::builtAtCacheKey($server)),
    'disk_used' => PrepareImageScannerJob::diskUsedBytes($server),
];

// 2. "Scan now" of an application image.
resetDatabase();
seedTeam();
$server = seedServer();
$application = seedApplication($server);
[$calls] = fakeProcess([
    ['match' => 'df -P', 'stdout' => '1000000000000 1000000000000'],
    ['match' => 'coolify-scan-exit db-status', 'stdout' => marker('db-status', 0, 41)."\n".payload('{"valid":true,"built":"2026-12-08T00:00:00Z"}')],
    ['match' => 'coolify-scan-exit inspect', 'stdout' => marker('inspect', 0)."\n".payload($imageID.'|nginx@'.$repoDigest.'|linux/amd64|12345')],
    ['match' => 'coolify-scan-exit save', 'stdout' => marker('save', 0)."\n".marker('sbom', 0)],
    ['match' => 'coolify-scan-exit packages', 'stdout' => marker('packages', 0, strlen($syftRow))."\n".payload($syftRow)],
    ['match' => 'coolify-scan-exit grype', 'stdout' => marker('grype', 0, strlen(implode("\n", $grypeRows)))."\n".payload(implode("\n", $grypeRows))],
]);
(new ScanResourceImagesJob($application, null, ['nginx:1.27'], false, null, true))->handle();
$scan = ImageScan::query()->where('resource_type', $application->getMorphClass())->where('resource_id', $application->id)->first();
$fixture['scan-resource-images'] = [
    'commands' => normalizeCommands($calls()),
    'scan' => $scan === null ? null : [
        'image_id' => $scan->image_id,
        'image_ref' => $scan->image_ref,
        'repo_digest' => $scan->repo_digest,
        'status' => $scan->status?->value,
        'error_code' => $scan->error_code?->value,
        'summary' => array_intersect_key((array) $scan->summary, array_flip(['ignored', 'eol_distro', 'truncated'])),
        'findings' => $scan->findings,
    ],
    'progress_cleared' => Cache::get(App\Actions\ImageScan\ScanImage::progressCacheKey($application)) === null,
];

// 3. The summary refresh after a team-wide ignore.
resetDatabase();
seedTeam();
$server = seedServer();
$application = seedApplication($server);
$findings = [
    ['id' => 'CVE-2024-1', 'aliases' => ['GHSA-aaaa'], 'severity' => 'high', 'package' => 'openssl', 'version' => '3.0.1', 'type' => 'deb', 'fixState' => 'fixed', 'fixedIn' => '3.0.2', 'kev' => true, 'epss' => 0.02],
];
$scan = ImageScan::query()->forceCreate([
    'uuid' => 'e21cscn000000000000001',
    'server_id' => $server->id,
    'image_id' => $imageID,
    'repo_digest' => $repoDigest,
    'resource_type' => $application->getMorphClass(),
    'resource_id' => $application->id,
    'image_ref' => 'nginx:1.27',
    'status' => ImageScanStatus::Completed,
    'findings' => $findings,
    'summary' => ['ignored' => 0, 'eol_distro' => null, 'truncated' => false],
    'scanned_at' => now(),
]);
(new RefreshImageScanSummariesJob(1))->handle();
$scan = $scan->refresh();
$fixture['refresh-image-scan-summaries'] = [
    'summary' => $scan->summary,
];

echo json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
