<?php

/**
 * Records the golden transcripts of the service actions (E-13).
 *
 * It boots the real PHP Laravel app from the main checkout (vendor and base
 * path), seeds the fixture state, runs the real action through recording
 * transports, and writes tests/Fixtures/golden/services/expected/<case>.yaml
 * in the format that tests/Golden/Support/GoldenHarness.php defines.
 *
 * Usage, from the repository root, with the PHP checkout that has a vendor
 * directory:
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *     php go/internal/serviceops/testdata/record.php start
 *     php go/internal/serviceops/testdata/record.php start non-root
 *     php go/internal/serviceops/testdata/record.php delete
 *
 * The second argument is a variant of the fixture.
 *
 * Fixture keys, on top of the documented server/project/server_replies ones:
 *   operation               service.start|restart|stop|delete
 *   service.uuid            the service uuid
 *   service.name            the service name
 *   service.docker_compose_raw   the raw Compose file
 *   service.connect_to_docker_network
 *   service.environment_variables: [{key, value}]
 *   service.applications: [{uuid, name}]   existing parts (a previous start)
 *   service.databases: [{uuid, name}]
 *   service.persistent_volumes: [{name, mount_path}]  volumes of the first part
 *
 * Operations:
 *   service.start     StartService::run()
 *   service.restart   RestartService::run(pullLatestImages: false)
 *   service.stop      StopService::run()
 *   service.delete    StartService's job path: StopService with connected
 *                     networks, DeleteService::cleanupRemote, deleteLocal
 *
 * Deviations from a bare run of the PHP tests, so the transcript stays about
 * the service:
 *   - CleanupDocker (the Docker cleanup job, E-17), ScanResourceImagesJob
 *     (E-21) and ServerFilesFromServerJob (E-25) are faked. They are
 *     `dispatchAfterStop`/`dispatchAfterStart` calls of other tasks.
 *   - The Compose environment file is written to a random `<id>.env.tmp` and
 *     then moved. The id is not a database id, so the shared normalizer does
 *     not know it; this script and the Go test replace it with <env.tmp>.
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD')
    ?: throw new RuntimeException('set COOLIFY_PHP_AUTOLOAD to the vendor/autoload.php of the PHP checkout');
$mainCheckout = dirname(dirname($autoload));
$repoRoot = dirname(__DIR__, 4);

$_ENV['APP_ENV'] = 'testing';
$_ENV['APP_KEY'] = 'base64:'.base64_encode(str_repeat('a', 32));
$_ENV['DB_CONNECTION'] = 'testing';
$_ENV['CACHE_DRIVER'] = 'array';
$_ENV['QUEUE_CONNECTION'] = 'sync';
$_ENV['SESSION_DRIVER'] = 'array';
$_ENV['BROADCAST_DRIVER'] = 'null';
$_ENV['MAIL_MAILER'] = 'array';
$_SERVER = array_merge($_SERVER, $_ENV);
foreach ($_ENV as $key => $value) {
    putenv("{$key}={$value}");
}

require $autoload;
require $repoRoot.'/tests/Golden/Support/GoldenDecoder.php';
require $repoRoot.'/tests/Golden/Support/GoldenNormalizer.php';

use App\Actions\Service\DeleteService;
use App\Actions\Service\RestartService;
use App\Actions\Service\StartService;
use App\Actions\Service\StopService;
use App\Jobs\ScanResourceImagesJob;
use App\Jobs\ServerFilesFromServerJob;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Carbon\CarbonImmutable;
use Illuminate\Http\Client\Request;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Sleep;
use Lorisleiva\Actions\Decorators\JobDecorator;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;

$app = require $mainCheckout.'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

Artisan::call('migrate:fresh', ['--force' => true]);

$name = $argv[1] ?? throw new InvalidArgumentException('fixture name required');
$variant = $argv[2] ?? null;
$fixturePath = $repoRoot."/tests/Fixtures/golden/services/{$name}.yaml";
$case = $variant === null ? $name : "{$name}-{$variant}";
$fixture = loadFixture($fixturePath, $variant);

$processes = [];
$requests = [];
$recording = false;

Process::fake(function (PendingProcess $process) use (&$processes, &$recording, $fixture) {
    $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
    $input = is_string($process->input) ? $process->input : null;
    if (! $recording) {
        return Process::result();
    }
    $processes[] = ['command' => $command, 'input' => $input, 'uploads' => []];
    foreach ($fixture['server_replies'] ?? [] as $reply) {
        if (str_contains($command."\n".$input, $reply['match'])) {
            return Process::result(
                output: $reply['stdout'] ?? '',
                errorOutput: $reply['stderr'] ?? '',
                exitCode: $reply['exit_code'] ?? 0,
            );
        }
    }

    return Process::result();
});

Http::fake(function (Request $request) use (&$requests, &$recording, $fixture) {
    if ($recording) {
        $requests[] = array_filter([
            'method' => $request->method(),
            'url' => $request->url(),
            'body' => $request->body(),
        ], fn ($value) => $value !== '');
    }
    foreach ($fixture['http_replies'] ?? [] as $reply) {
        if (str_contains($request->method().' '.$request->url(), $reply['match'])) {
            return Http::response($reply['body'] ?? '', $reply['status'] ?? 200);
        }
    }

    return Http::response('', 200);
});

Queue::fake([
    JobDecorator::class,
    ScanResourceImagesJob::class,
    ServerFilesFromServerJob::class,
]);
Sleep::fake();
CarbonImmutable::setTestNow(CarbonImmutable::parse($fixture['now']));

config([
    'constants.coolify.version' => $fixture['versions']['coolify'] ?? '4.0.0-golden',
    'constants.coolify.helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden',
    'constants.ssh.mux_enabled' => false,
]);

$server = createServer($fixture);
$service = createService($fixture, $server);

$error = null;
$recording = true;
try {
    $result = runOperation($fixture['operation'], $service);
    if (is_string($result)) {
        $error = $result;
    }
} catch (Throwable $e) {
    $error = class_basename($e).': '.$e->getMessage();
    if (getenv('E13_TRACE')) {
        fwrite(STDERR, $e->getTraceAsString().PHP_EOL);
    }
}
$recording = false;

$transcript = GoldenNormalizer::normalize(
    GoldenDecoder::decode($processes, [$server->ip => $server->name]),
    generatedIds($fixture),
);
$transcript = normalizeServiceTranscript($transcript);

$document = [
    'operation' => $fixture['operation'],
    'calls' => $transcript['calls'],
    'files' => $transcript['files'],
    'http' => $requests,
    'error' => $error,
];

$expectedPath = $repoRoot."/tests/Fixtures/golden/services/expected/{$case}.yaml";
@mkdir(dirname($expectedPath), 0755, true);
file_put_contents($expectedPath, Yaml::dump(
    $document,
    12,
    2,
    Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE | Yaml::DUMP_COMPACT_NESTED_MAPPING,
));

echo "wrote {$expectedPath}".PHP_EOL;

function runOperation(string $operation, Service $service): mixed
{
    return match ($operation) {
        'service.start' => StartService::run($service->fresh()),
        'service.restart' => RestartService::run($service->fresh(), false),
        'service.stop' => StopService::run($service->fresh()),
        // The Delete button goes through DeleteResourceJob: stop, remove the
        // containers and volumes, then the local rows.
        'service.delete' => deleteService($service),
        default => throw new InvalidArgumentException("Unknown golden operation {$operation}"),
    };
}

function deleteService(Service $service): mixed
{
    StopService::run($service->fresh(), true, false);
    $deleter = app(DeleteService::class);
    $deleter->cleanupRemote($service->fresh(), true, true, true);
    $deleter->deleteLocal($service);

    return null;
}

/**
 * @param  array<string, mixed>  $fixture
 */
function createServer(array $fixture): Server
{
    InstanceSettings::forceCreate(['id' => 0, 'helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden']);

    $team = Team::forceCreate(['name' => $fixture['team']['name'] ?? 'Golden Team', 'personal_team' => false]);
    $key = PrivateKey::factory()->create(['team_id' => $team->id]);

    $configuration = $fixture['server'];
    $server = new Server;
    $server->forceFill([
        'uuid' => $configuration['uuid'],
        'name' => $configuration['name'],
        'ip' => $configuration['ip'],
        'user' => $configuration['user'] ?? 'root',
        'port' => $configuration['port'] ?? 22,
        'team_id' => $team->id,
        'private_key_id' => $key->id,
    ])->save();
    $server->proxy->set('type', $configuration['proxy'] ?? 'TRAEFIK');
    $server->save();
    $server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
        ...$configuration['settings'] ?? [],
    ])->saveQuietly();

    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    if (isset($fixture['destination']['network'])) {
        $destination->forceFill(['network' => $fixture['destination']['network']])->save();
    }

    return $server->fresh();
}

/**
 * @param  array<string, mixed>  $fixture
 */
function createService(array $fixture, Server $server): Service
{
    $projectConfiguration = $fixture['project'];
    $project = new Project;
    $project->forceFill([
        'uuid' => $projectConfiguration['uuid'],
        'name' => $projectConfiguration['name'],
        'team_id' => $server->team_id,
    ])->save();
    $environmentName = $projectConfiguration['environment'] ?? 'production';
    $environment = Environment::query()
        ->where('project_id', $project->id)
        ->where('name', $environmentName)
        ->first()
        ?? Environment::forceCreate(['name' => $environmentName, 'project_id' => $project->id]);

    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $configuration = $fixture['service'];
    $variables = $configuration['environment_variables'] ?? [];
    $volumes = $configuration['persistent_volumes'] ?? [];
    $applications = $configuration['applications'] ?? [];
    $databases = $configuration['databases'] ?? [];
    unset(
        $configuration['environment_variables'],
        $configuration['persistent_volumes'],
        $configuration['applications'],
        $configuration['databases'],
    );

    $service = new Service;
    $service->forceFill([
        ...$configuration,
        'server_id' => $server->id,
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ])->save();

    foreach ($variables as $variable) {
        EnvironmentVariable::create([
            'key' => $variable['key'],
            'value' => $variable['value'] ?? null,
            'resourceable_type' => Service::class,
            'resourceable_id' => $service->id,
        ]);
    }

    // A stop, restart or delete runs on a service that a start parsed before:
    // the parts already exist in the database with their own uuids.
    foreach ($applications as $application) {
        ServiceApplication::forceCreate([
            'uuid' => $application['uuid'],
            'name' => $application['name'],
            'service_id' => $service->id,
        ]);
    }
    foreach ($databases as $database) {
        ServiceDatabase::forceCreate([
            'uuid' => $database['uuid'],
            'name' => $database['name'],
            'service_id' => $service->id,
        ]);
    }

    if ($volumes !== []) {
        $owner = $service->applications()->first() ?? throw new RuntimeException('the fixture needs an application for its volumes');
        foreach ($volumes as $volume) {
            LocalPersistentVolume::create([
                'name' => $volume['name'],
                'mount_path' => $volume['mount_path'] ?? '/data',
                'resource_type' => $owner->getMorphClass(),
                'resource_id' => $owner->id,
            ]);
        }
    }

    return $service->fresh();
}

/**
 * @return array<string, mixed>
 */
function loadFixture(string $path, ?string $variant): array
{
    $fixture = Yaml::parseFile($path);
    $overrides = $variant === null
        ? []
        : ($fixture['variants'][$variant] ?? throw new InvalidArgumentException("Unknown variant {$variant}"));
    unset($fixture['variants']);

    return mergeFixture($fixture, $overrides);
}

/**
 * @param  array<string, mixed>  $base
 * @param  array<string, mixed>  $overrides
 * @return array<string, mixed>
 */
function mergeFixture(array $base, array $overrides): array
{
    foreach ($overrides as $key => $value) {
        $base[$key] = is_array($value) && ! array_is_list($value) && is_array($base[$key] ?? null) && ! array_is_list($base[$key])
            ? mergeFixture($base[$key], $value)
            : $value;
    }

    return $base;
}

/**
 * @param  array<string, mixed>  $fixture
 * @return list<string>
 */
function generatedIds(array $fixture): array
{
    $fixtureText = Yaml::dump($fixture, 20);
    $ids = [];
    foreach (Schema::getTableListing() as $table) {
        if (Schema::hasColumn($table, 'uuid')) {
            foreach (DB::table($table)->whereNotNull('uuid')->pluck('uuid') as $uuid) {
                if (! str_contains($fixtureText, (string) $uuid)) {
                    $ids[] = (string) $uuid;
                }
            }
        }
    }

    return $ids;
}

/**
 * The Compose environment file is written to a random name, then moved. Its
 * name is not a database id, so the shared normalizer does not know it; both
 * stacks replace it with <env.tmp>.
 *
 * @param  array{calls: list<array<string, string>>, files: array<string, string>}  $transcript
 * @return array{calls: list<array<string, string>>, files: array<string, string>}
 */
function normalizeServiceTranscript(array $transcript): array
{
    $replace = fn (string $value): string => preg_replace('/[a-z0-9]{24}\.env\.tmp/', '<env.tmp>', $value);
    $transcript['calls'] = array_map(fn (array $call) => array_map($replace, $call), $transcript['calls']);
    $files = [];
    foreach ($transcript['files'] as $path => $content) {
        $files[$replace($path)] = $replace($content);
    }
    ksort($files);

    return ['calls' => $transcript['calls'], 'files' => $files];
}
