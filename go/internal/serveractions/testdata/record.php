<?php

/**
 * Records the expected transcripts of tests/Fixtures/golden/server-actions.
 *
 * The golden harness of the PHP test suite knows only the operations that the
 * PHP tests run. This script runs the same PHP actions through the same
 * recording transports for the operations of E-17, using the format that
 * tests/Golden/Support/GoldenHarness.php documents.
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *   php go/internal/serveractions/testdata/record.php
 *
 * The app is the main checkout (the one that has the vendor directory), so the
 * expected files come from the PHP code, not from the Go port.
 */

use App\Actions\Server\AuthorizedKeys;
use App\Actions\Server\CleanupDocker;
use App\Actions\Server\ConfigureCloudflared;
use App\Actions\Server\StartSentinel;
use App\Actions\Server\StopSentinel;
use App\Actions\Server\UpdateCloudflared;
use App\Enums\ApplicationDeploymentStatus;
use App\Jobs\CheckAndStartSentinelJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;

putenv('APP_ENV=testing');
putenv('APP_KEY=base64:8VEfVNVkXQ9mH2L33WBWNMF4eQ0BWD5CTzB8mIxcl+k=');
putenv('DB_CONNECTION=testing');
putenv('CACHE_DRIVER=array');
putenv('QUEUE_CONNECTION=sync');
putenv('SESSION_DRIVER=array');
putenv('MAIL_MAILER=array');
putenv('BROADCAST_DRIVER=null');
putenv('APP_DEBUG=true');

$autoload = getenv('COOLIFY_PHP_AUTOLOAD') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
$checkout = dirname(dirname($autoload));
require $autoload;
$app = require $checkout.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

config([
    'constants.coolify.version' => '4.0.0-golden',
    'constants.coolify.helper_version' => '1.0.0-golden',
    'constants.ssh.mux_enabled' => false,
]);

$root = dirname(__DIR__, 4);
$fixtureDirectory = $root.'/tests/Fixtures/golden/server-actions';
$expectedDirectory = $fixtureDirectory.'/expected';
@mkdir($expectedDirectory, 0755, true);

foreach (glob($fixtureDirectory.'/*.yaml') as $path) {
    $fixture = Yaml::parseFile($path);
    $variants = $fixture['variants'] ?? [];
    unset($fixture['variants']);
    $cases = [pathinfo($path, PATHINFO_FILENAME) => $fixture];
    foreach ($variants as $name => $overrides) {
        $cases[pathinfo($path, PATHINFO_FILENAME).'-'.$name] = merge($fixture, $overrides);
    }
    foreach ($cases as $case => $data) {
        $document = run($data);
        $actual = Yaml::dump($document, 12, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE | Yaml::DUMP_COMPACT_NESTED_MAPPING);
        file_put_contents($expectedDirectory.'/'.$case.'.yaml', $actual);
        echo $case, "\n";
    }
}

/**
 * @param  array<string, mixed>  $fixture
 * @return array<string, mixed>
 */
function run(array $fixture): array
{
    Artisan::call('migrate:fresh', ['--force' => true]);
    Illuminate\Support\Facades\Cache::flush();
    Illuminate\Support\Facades\Event::fake([App\Events\CloudflareTunnelChanged::class]);

    $processes = [];
    $requests = [];
    $recording = false;

    Process::fake(function (PendingProcess $process) use (&$processes, &$recording, $fixture) {
        $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
        $input = is_string($process->input) ? $process->input : null;
        if ($recording) {
            $processes[] = ['command' => $command, 'input' => $input, 'uploads' => []];
        }
        foreach ($fixture['server_replies'] ?? [] as $reply) {
            if (str_contains($command."\n".(string) $input, $reply['match'])) {
                return Process::result(output: $reply['stdout'] ?? '', errorOutput: $reply['stderr'] ?? '', exitCode: $reply['exit_code'] ?? 0);
            }
        }

        return Process::result();
    });
    Http::fake(function ($request) use (&$requests, &$recording) {
        if ($recording) {
            $requests[] = array_filter(['method' => $request->method(), 'url' => $request->url(), 'body' => $request->body()], fn ($value) => $value !== '');
        }

        return Http::response('', 200);
    });

    Carbon::setTestNow(Carbon::parse($fixture['now']));

    [$server, $keys, $applications] = createServer($fixture);

    $error = null;
    $recording = true;
    try {
        operation($fixture, $server, $keys, $applications);
    } catch (Throwable $e) {
        // The ported actions return their user-facing message, so the transcript
        // compares that text instead of the PHP class name.
        $error = $e->getMessage();
    }
    $recording = false;

    $transcript = GoldenNormalizer::normalize(
        GoldenDecoder::decode($processes, [$server->ip => $server->name]),
        [],
    );

    return [
        'operation' => $fixture['operation'],
        'calls' => $transcript['calls'],
        'files' => $transcript['files'],
        'http' => $requests,
        'error' => $error,
    ];
}

/**
 * @param  array<string, mixed>  $fixture
 * @return array{0: Server, 1: array<string, PrivateKey>, 2: array<int, Application>}
 */
function createServer(array $fixture): array
{
    InstanceSettings::forceCreate([
        'id' => 0,
        'helper_version' => '1.0.0-golden',
        'docker_registry_url' => 'docker.io',
        'fqdn' => null,
    ]);
    $team = Team::forceCreate(['name' => 'Golden Team', 'personal_team' => false]);

    $keys = [];
    foreach ($fixture['keys'] ?? [] as $name => $key) {
        $keys[$name] = PrivateKey::forceCreate([
            'uuid' => $key['uuid'],
            'name' => 'golden-'.$name,
            'team_id' => $team->id,
            'private_key' => $key['private_key'],
        ]);
    }
    $privateKey = $keys['old'] ?? PrivateKey::factory()->create(['team_id' => $team->id]);

    $serverFixture = $fixture['server'];
    $server = new Server;
    $server->forceFill([
        'uuid' => $serverFixture['uuid'],
        'name' => $serverFixture['name'],
        'ip' => $serverFixture['ip'],
        'user' => $serverFixture['user'] ?? 'root',
        'port' => $serverFixture['port'] ?? 22,
        'team_id' => $team->id,
        'private_key_id' => $privateKey->id,
    ])->save();
    $server->proxy->set('type', $serverFixture['proxy'] ?? 'NONE');
    $server->save();
    $server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
        ...$serverFixture['settings'] ?? [],
    ])->saveQuietly();

    if (isset($serverFixture['sentinel_waiting_since'])) {
        $server->forceFill(['sentinel_waiting_since' => Carbon::parse($serverFixture['sentinel_waiting_since'])])->save();
    }
    if (isset($serverFixture['sentinel_updated_at'])) {
        $server->forceFill(['sentinel_updated_at' => Carbon::parse($serverFixture['sentinel_updated_at'])])->save();
    }
    $server = $server->fresh();

    $applications = [];
    if (! empty($fixture['applications'])) {
        $project = Project::forceCreate(['uuid' => 'goldenproject000000001', 'name' => 'Golden Project', 'team_id' => $team->id]);
        $environment = Environment::query()->where('project_id', $project->id)->where('name', 'production')->first()
            ?? Environment::forceCreate(['name' => 'production', 'project_id' => $project->id]);
        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

        foreach ($fixture['applications'] as $application) {
            $app = Application::factory()->create([
                'uuid' => $application['uuid'],
                'name' => $application['name'] ?? 'golden-app',
                'environment_id' => $environment->id,
                'destination_id' => $destination->id,
                'destination_type' => $destination->getMorphClass(),
            ]);
            $app->settings->forceFill(['docker_images_to_keep' => $application['docker_images_to_keep'] ?? 2])->save();
            $applications[] = $app;

            foreach ($fixture['deployments'] ?? [] as $deployment) {
                ApplicationDeploymentQueue::create([
                    'application_id' => $app->id,
                    'deployment_uuid' => $deployment['uuid'],
                    'commit' => 'HEAD',
                    'pull_request_id' => 0,
                    'status' => ApplicationDeploymentStatus::QUEUED->value,
                    'server_id' => $server->id,
                    'destination_id' => $destination->id,
                ]);
            }
        }
    }

    return [$server->fresh(), $keys, $applications];
}

/**
 * @param  array<string, mixed>  $fixture
 * @param  array<string, PrivateKey>  $keys
 * @param  array<int, Application>  $applications
 */
function operation(array $fixture, Server $server, array $keys, array $applications): void
{
    switch ($fixture['operation']) {
        case 'server.keys-add':
            AuthorizedKeys::add($server, $keys['new'], $keys['old']);
            break;
        case 'server.keys-undo-add':
            AuthorizedKeys::undoAdd($server, $keys['new'], $keys['old']);
            break;
        case 'server.keys-remove':
            AuthorizedKeys::remove($server, $keys['old']);
            break;
        case 'server.cloudflared-configure':
            ConfigureCloudflared::run($server, $fixture['tunnel']['token'], $fixture['tunnel']['ssh_domain']);
            break;
        case 'server.cloudflared-update':
            UpdateCloudflared::run($server);
            break;
        case 'server.sentinel-start':
            StartSentinel::run(
                server: $server,
                restart: (bool) ($fixture['sentinel']['restart'] ?? false),
                latestVersion: $fixture['sentinel']['latest_version'],
            );
            break;
        case 'server.sentinel-stop':
            StopSentinel::run($server);
            break;
        case 'server.sentinel-check':
            (new CheckAndStartSentinelJob($server))->handle();
            break;
        case 'server.cleanup':
            CleanupDocker::run(
                server: $server,
                deleteUnusedVolumes: (bool) ($fixture['cleanup']['delete_unused_volumes'] ?? false),
                deleteUnusedNetworks: (bool) ($fixture['cleanup']['delete_unused_networks'] ?? false),
                onlyAboveThreshold: (bool) ($fixture['cleanup']['only_above_threshold'] ?? false),
            );
            break;
        default:
            throw new InvalidArgumentException('Unknown operation '.$fixture['operation']);
    }
}

/**
 * @param  array<string, mixed>  $base
 * @param  array<string, mixed>  $overrides
 * @return array<string, mixed>
 */
function merge(array $base, array $overrides): array
{
    foreach ($overrides as $key => $value) {
        $base[$key] = is_array($value) && ! array_is_list($value) && is_array($base[$key] ?? null) && ! array_is_list($base[$key])
            ? merge($base[$key], $value)
            : $value;
    }

    return $base;
}
