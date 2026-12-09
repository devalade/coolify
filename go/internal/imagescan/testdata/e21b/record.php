<?php

/**
 * Records what the PHP image scan actions do, so the Go port proves the same
 * commands and the same stored rows.
 *
 * Usage:
 *   php record.php /path/to/coolify/vendor/autoload.php > fixture.json
 *
 * It needs the task database (DB_DATABASE, default coolify_e21b) with the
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
    'DB_DATABASE' => getenv('DB_DATABASE') ?: 'coolify_e21b',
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

use App\Actions\ImageScan\RefreshCandidates;
use App\Actions\ImageScan\ScanHostPackages;
use App\Actions\ImageScan\ScanImage;
use App\Actions\ImageScan\SetServerImageScanning;
use App\Enums\ImageScanStatus;
use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\Environment;
use App\Models\ImageSbom;
use App\Models\ImageScan;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\ServerHostScan;
use App\Models\ServerSetting;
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
        'environments', 'projects', 'servers', 'server_settings', 'private_keys', 'image_scan_policies',
        'activity_log', 'application_deployment_queues', 'teams',
    ] as $table) {
        DB::table($table)->delete();
    }
    DB::statement("SELECT setval('teams_id_seq', 1, false)");
    DB::statement("SELECT setval('servers_id_seq', 1, false)");
    DB::statement("SELECT setval('image_scans_id_seq', 1, false)");
    DB::statement("SELECT setval('image_sboms_id_seq', 1, false)");
    DB::statement("SELECT setval('server_host_scans_id_seq', 1, false)");
    DB::statement("SELECT setval('applications_id_seq', 1, false)");
    Cache::flush();
    Queue::fake();
    Event::fake([App\Events\ImageScanUpdated::class]);
}

function seedTeam(): void
{
    DB::table('teams')->insert(['id' => 1, 'name' => 'Golden Team', 'personal_team' => false]);
    DB::statement("SELECT setval('teams_id_seq', 1, true)");
}

function seedKey(): PrivateKey
{
    $key = openssl_pkey_new(['private_key_type' => OPENSSL_KEYTYPE_ED25519]);
    openssl_pkey_export($key, $pem);

    return PrivateKey::query()->forceCreate(['uuid' => 'e21bkey000000000000001', 'name' => 'golden', 'private_key' => $pem, 'team_id' => 1]);
}

function seedServer(bool $scanEnabled = true): Server
{
    $key = seedKey();
    $server = Server::query()->forceCreate([
        'uuid' => 'e21bsrv000000000000001',
        'name' => 'scan-host',
        'ip' => '10.0.0.9',
        'port' => 22,
        'user' => 'root',
        'team_id' => 1,
        'private_key_id' => $key->id,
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

    return $server->refresh()->load('settings');
}

function seedApplication(Server $server): Application
{
    $project = Project::query()->forceCreate(['uuid' => 'e21bprj000000000000001', 'name' => 'Golden', 'team_id' => 1]);
    $environment = Environment::query()->where('project_id', $project->id)->first();
    $destination = App\Models\StandaloneDocker::query()->where('server_id', $server->id)->first();
    $application = Application::query()->forceCreate([
        'uuid' => 'e21bapp000000000000001',
        'name' => 'golden-app',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => App\Models\StandaloneDocker::class,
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

/**
 * @param  list<array{match: string, stdout?: string, stderr?: string, exit_code?: int}>  $replies
 * @return array{0: Closure, 1: array<int, string>}
 */
function fakeProcess(array $replies): array
{
    $calls = [];
    Process::fake(function ($process) use ($replies, &$calls) {
        $command = is_array($process->command) ? implode("\n", $process->command) : $process->command;
        $input = $process->input;
        $text = $command."\n".$input;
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

    return [function () use (&$calls) { return $calls; }, &$calls];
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
    preg_match('/coolify-scan-([a-z0-9]{8,32})/', $commands[0], $match);
    $run = $match[1] ?? '';

    return array_map(fn (string $command) => $run === '' ? $command : str_replace($run, 'e21brun0000000000000001', $command), $commands);
}

$imageID = 'sha256:'.str_repeat('a', 64);
$repoDigest = 'sha256:'.str_repeat('b', 64);
$nextDigest = 'sha256:'.str_repeat('c', 64);
$syftRow = json_encode(['id' => 'pkg-1', 'name' => 'openssl', 'version' => '3.0.1', 'type' => 'deb', 'licenses' => ['Apache-2.0'], 'purl' => 'pkg:deb/openssl@3.0.1']);
$grypeRows = [
    json_encode(['eol' => null]),
    json_encode(['id' => 'CVE-2024-1', 'sev' => 'high', 'pkg' => 'openssl', 'ver' => '3.0.1', 'type' => 'deb', 'fix' => 'fixed', 'fixv' => ['3.0.2'], 'kev' => true, 'epss' => 0.01, 'risk' => 6.5, 'cvss' => [], 'rcvss' => [], 'ns' => 'debian:distro', 'mt' => 'exact-indirect-match', 'desc' => 'A problem in openssl.']),
    json_encode(['eol' => null]),
    json_encode(['id' => 'CVE-2024-2', 'sev' => 'low', 'pkg' => 'zlib', 'ver' => '1.3', 'type' => 'deb', 'fix' => 'wont-fix', 'kev' => false, 'cvss' => [], 'rcvss' => [], 'ns' => 'debian:distro', 'mt' => 'exact-indirect-match']),
];

$fixture = [];

// 1. The host scan.
resetDatabase();
seedTeam();
$server = seedServer();
[$calls] = fakeProcess([
    ['match' => 'df -P -B1', 'stdout' => '1000000000000 1000000000000'],
    ['match' => 'coolify-scan-exit packages-size', 'stdout' => marker('packages-size', 0, 2048)],
    ['match' => 'coolify-scan-exit copy', 'stdout' => marker('copy', 0)."\n".marker('sbom', 0)],
    ['match' => 'coolify-scan-exit grype', 'stdout' => marker('grype', 0, strlen(implode("\n", $grypeRows)))."\n".payload(implode("\n", $grypeRows))],
    ['match' => 'uname -r', 'stdout' => '6.8.0-45-generic'],
    ['match' => 'coolify-scan-exit db-status', 'stdout' => marker('db-status', 0, 41)."\n".payload('{"valid":true,"built":"2026-12-08T00:00:00Z"}')],
]);
$hostResult = ScanHostPackages::run($server);
$hostScan = ServerHostScan::query()->where('server_id', $server->id)->first();
$fixture['scan-host-packages'] = [
    'result' => $hostResult,
    'commands' => normalizeCommands($calls()),
    'host_scan' => $hostScan === null ? null : [
        'error_code' => $hostScan->error_code,
        'error_context' => $hostScan->error_context,
        'summary' => $hostScan->summary,
        'findings' => $hostScan->findings,
        'findings_truncated' => $hostScan->findings_truncated,
        'grype_db_built_at' => $hostScan->grype_db_built_at?->toIso8601String(),
        'scanned_at' => $hostScan->scanned_at?->toIso8601String(),
    ],
];

// 2. The image scan.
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
$scan = ScanImage::run($server, $application, 'nginx:1.27');
$scanRow = ImageScan::query()->where('resource_type', $application->getMorphClass())->where('resource_id', $application->id)->first();
$sbom = ImageSbom::query()->where('server_id', $server->id)->where('image_id', $imageID)->first();
$fixture['scan-image'] = [
    'scan' => [
        'image_id' => $scanRow?->image_id,
        'image_ref' => $scanRow?->image_ref,
        'repo_digest' => $scanRow?->repo_digest,
        'status' => $scanRow?->status?->value,
        'error_code' => $scanRow?->error_code?->value,
        'builds_image' => $scanRow?->builds_image,
        'is_baseline' => $scanRow?->is_baseline,
        'summary' => $scanRow === null ? null : array_intersect_key((array) $scanRow->summary, array_flip(['ignored', 'eol_distro', 'truncated'])),
        'findings' => $scanRow?->findings,
        'grype_db_built_at' => $scanRow?->grype_db_built_at?->toIso8601String(),
        'scanned_at' => $scanRow?->scanned_at?->toIso8601String(),
    ],
    'sbom' => $sbom === null ? null : [
        'server_id' => $sbom->server_id,
        'image_id' => $sbom->image_id,
        'platform' => $sbom->platform,
        'packages' => $sbom->packages,
        'packages_truncated' => $sbom->packages_truncated,
    ],
    'commands' => normalizeCommands($calls()),
];

// 3. The version check of the same scan.
Queue::fake();
Cache::flush();
$scanRow = ImageScan::query()->where('resource_type', $application->getMorphClass())->where('resource_id', $application->id)->first();
$scanRow->forceFill(['repo_digest' => $repoDigest, 'status' => ImageScanStatus::Completed, 'summary' => ['ignored' => 0, 'eol_distro' => null, 'truncated' => false]])->save();
ImageSbom::query()->where('server_id', $server->id)->where('image_id', $imageID)->update(['platform' => 'linux/amd64']);
[$calls] = fakeProcess([
    ['match' => 'df -P', 'stdout' => '1000000000000 1000000000000'],
    ['match' => 'coolify-scan-exit tags', 'stdout' => marker('tags', 0, 12)."\n".payload("1.26\n1.27\n1.28")],
    ['match' => '1.28', 'stdout' => marker('digest', 0, strlen($nextDigest))."\n".payload($nextDigest)],
    ['match' => 'coolify-scan-exit digest', 'stdout' => marker('digest', 0, strlen($repoDigest))."\n".payload($repoDigest)],
    ['match' => 'coolify-scan-exit inspect', 'stdout' => marker('inspect', 0)."\n".payload($imageID.'|nginx@'.$repoDigest.'|linux/amd64|12345')],
    ['match' => 'coolify-scan-exit sbom', 'stdout' => marker('sbom', 0)],
    ['match' => 'coolify-scan-exit packages', 'stdout' => marker('packages', 0, strlen($syftRow))."\n".payload($syftRow)],
    ['match' => 'coolify-scan-exit grype', 'stdout' => marker('grype', 0, 0)."\n".payload('')],
]);
RefreshCandidates::run($scanRow->refresh());
$scanRow->refresh();
$fixture['refresh-candidates'] = [
    'candidates' => $scanRow->candidates,
    'summary' => array_intersect_key((array) $scanRow->summary, array_flip(['ignored', 'eol_distro', 'truncated'])),
    'commands' => normalizeCommands($calls()),
];

// 4. Turning the scan of the server on and off.
resetDatabase();
seedTeam();
$server = seedServer(false);
Queue::fake();
Cache::flush();
SetServerImageScanning::run($server, true);
$fixture['set-scanning-enabled'] = [
    'enabled' => (bool) $server->refresh()->settings->is_image_scan_enabled,
    'state' => Cache::get(App\Jobs\PrepareImageScannerJob::stateCacheKey($server)),
    'queued' => (int) Queue::size(),
];
SetServerImageScanning::run($server, false);
$fixture['set-scanning-disabled'] = [
    'enabled' => (bool) $server->refresh()->settings->is_image_scan_enabled,
    'state' => Cache::get(App\Jobs\PrepareImageScannerJob::stateCacheKey($server)),
];

$fixture['image_id'] = $imageID;
$fixture['repo_digest'] = $repoDigest;
$fixture['next_digest'] = $nextDigest;

echo json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE), "\n";
