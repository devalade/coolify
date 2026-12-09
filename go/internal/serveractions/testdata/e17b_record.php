<?php

/**
 * Records the expected transcripts of tests/Fixtures/golden/server-actions-e17b.
 *
 * These are the server actions that E-17 left: StartLogDrain, ConfigureTrafficAnalytics,
 * DeleteServer and UpdateCoolify. CheckUpdates is already recorded by the
 * server-checks fixtures. The script runs the real PHP actions through the same
 * recording transports that tests/Golden/Support/GoldenHarness.php documents,
 * so the expected files come from the PHP code, not from the Go port.
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *   php go/internal/serveractions/testdata/e17b_record.php
 */

use App\Actions\Server\ConfigureTrafficAnalytics;
use App\Actions\Server\DeleteServer;
use App\Actions\Server\StartLogDrain;
use App\Actions\Server\UpdateCoolify;
use App\Jobs\RestartProxyJob;
use App\Models\CloudProviderToken;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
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

$root = dirname(__DIR__, 4);
$fixtureDirectory = $root.'/tests/Fixtures/golden/server-actions-e17b';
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
    Cache::flush();
    Illuminate\Support\Once::flush();
    // Every case registers its own HTTP replies, and Laravel's fake callbacks
    // accumulate on the factory. A fresh factory keeps the cases apart.
    Http::swap(new \Illuminate\Http\Client\Factory(app('events')));

    $instance = $fixture['instance'] ?? [];
    config([
        'constants.coolify.version' => $fixture['versions']['coolify'] ?? '4.0.0-golden',
        'constants.coolify.helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden',
        'constants.coolify.base_config_path' => '/data/coolify',
        'constants.coolify.versions_url' => $instance['versions_url'] ?? 'https://cdn.example.com/coolify/versions.json',
        'constants.coolify.upgrade_script_url' => $instance['upgrade_script_url'] ?? 'https://cdn.example.com/coolify/upgrade.sh',
        'constants.ssh.mux_enabled' => false,
    ]);
    // get_versions_data() reads this cache first, so the Sentinel version and the
    // upgrade script URL do not depend on the checkout's storage/app/versions.json.
    Cache::put('coolify:versions', [
        'coolify' => ['version' => $fixture['versions']['coolify'] ?? '4.0.0-golden'],
        'sentinel' => ['version' => '1.1.5-golden'],
        'upgrade_script_url' => $instance['upgrade_script_url'] ?? 'https://cdn.example.com/coolify/upgrade.sh',
    ], 3600);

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
    Http::fake(function ($request) use (&$requests, &$recording, $fixture) {
        if ($recording) {
            $requests[] = array_filter(['method' => $request->method(), 'url' => $request->url(), 'body' => $request->body()], fn ($value) => $value !== '');
        }
        foreach ($fixture['http_replies'] ?? [] as $reply) {
            if (str_contains($request->method().' '.$request->url(), $reply['match'])) {
                return Http::response($reply['body'] ?? '', $reply['status'] ?? 200);
            }
        }

        return Http::response('', 200);
    });
    // The traffic analytics action restarts the proxy through a queued job. It is
    // recorded by the database test; here only the calls that the action makes
    // itself belong to the transcript.
    Queue::fake([RestartProxyJob::class]);

    Carbon::setTestNow(Carbon::parse($fixture['now']));

    $instanceSettings = createInstanceSettings($fixture);
    $server = createServer($fixture);
    $tokens = createCloudProviderTokens($fixture, $server);
    // UpdateCoolify works on the localhost server (id 0), which createServer()
    // writes when the fixture has no server of its own.
    if ($server === null) {
        $server = Server::query()->whereKey(0)->firstOrFail();
    }

    $error = null;
    $recording = true;
    try {
        operation($fixture, $server, $instanceSettings, $tokens);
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
 */
function createInstanceSettings(array $fixture): InstanceSettings
{
    $instance = $fixture['instance'] ?? [];

    return InstanceSettings::forceCreate([
        'id' => 0,
        'helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden',
        'docker_registry_url' => $instance['registry_url'] ?? 'docker.io',
        'fqdn' => null,
        ...$instance['settings'] ?? [],
    ]);
}

/**
 * @param  array<string, mixed>  $fixture
 */
function createServer(array $fixture): ?Server
{
    $team = Team::forceCreate(['name' => 'Golden Team', 'personal_team' => false]);
    $privateKey = PrivateKey::factory()->create(['team_id' => $team->id]);

    if (! isset($fixture['server'])) {
        $localhost = new Server;
        $localhost->forceFill([
            'id' => 0,
            'uuid' => 'goldenserver000000000000',
            'name' => 'localhost',
            'ip' => 'host.docker.internal',
            'user' => 'root',
            'port' => 22,
            'team_id' => $team->id,
            'private_key_id' => $privateKey->id,
        ])->save();
        $localhost->settings->forceFill([
            'is_reachable' => true,
            'is_usable' => true,
            'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
        ])->saveQuietly();

        return null;
    }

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
        'hetzner_server_id' => $serverFixture['hetzner_server_id'] ?? null,
        'vultr_instance_id' => $serverFixture['vultr_instance_id'] ?? null,
        'digitalocean_droplet_id' => $serverFixture['digitalocean_droplet_id'] ?? null,
        'hostinger_virtual_machine_id' => $serverFixture['hostinger_virtual_machine_id'] ?? null,
        'server_metadata' => $serverFixture['server_metadata'] ?? null,
    ])->save();
    $server->proxy->set('type', $serverFixture['proxy'] ?? 'NONE');
    if (! empty($serverFixture['proxy_configuration'])) {
        $server->proxy->set('last_saved_proxy_configuration', $serverFixture['proxy_configuration']);
    }
    $server->save();
    $server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
        ...$serverFixture['settings'] ?? [],
    ])->saveQuietly();
    $server = $server->fresh();

    if (! empty($fixture['log_drain']['networks'])) {
        $project = Project::forceCreate(['uuid' => 'goldenproject000000001', 'name' => 'Golden Project', 'team_id' => $team->id]);
        $environment = Environment::query()->where('project_id', $project->id)->where('name', 'production')->first()
            ?? Environment::forceCreate(['name' => 'production', 'project_id' => $project->id]);
        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
        foreach (array_unique($fixture['log_drain']['networks']) as $network) {
            $networkDestination = StandaloneDocker::forceCreate([
                'uuid' => 'goldendest'.substr(md5($network), 0, 12),
                'name' => 'golden-'.$network,
                'server_id' => $server->id,
                'network' => $network,
            ]);
            Service::factory()->create([
                'environment_id' => $environment->id,
                'server_id' => $server->id,
                'destination_id' => $networkDestination->id,
                'destination_type' => $networkDestination->getMorphClass(),
                'connect_to_docker_network' => true,
            ]);
        }
    }

    // UpdateCoolify works on the localhost server (id 0).
    return $server;
}

/**
 * @param  array<string, mixed>  $fixture
 * @return array<int, CloudProviderToken>
 */
function createCloudProviderTokens(array $fixture, ?Server $server): array
{
    $tokenFixture = $fixture['cloud_provider_token'] ?? null;
    if (! $tokenFixture || $server === null) {
        return [];
    }

    $token = CloudProviderToken::forceCreate([
        'id' => $tokenFixture['id'],
        'team_id' => $server->team_id,
        'provider' => $tokenFixture['provider'],
        'token' => $tokenFixture['token'],
        'name' => 'golden-'.$tokenFixture['provider'],
    ]);
    $server->forceFill(['cloud_provider_token_id' => $token->id])->saveQuietly();

    return [$token->id => $token];
}

/**
 * @param  array<string, mixed>  $fixture
 * @param  array<int, CloudProviderToken>  $tokens
 */
function operation(array $fixture, Server $server, InstanceSettings $instanceSettings, array $tokens): void
{
    $delete = $fixture['delete'] ?? [];

    switch ($fixture['operation']) {
        case 'server.log-drain-start':
            StartLogDrain::run($server);
            break;
        case 'server.traffic-analytics':
            ConfigureTrafficAnalytics::run($server, (bool) $fixture['traffic_analytics']['enable']);
            break;
        case 'server.delete':
            DeleteServer::run(
                serverId: $server->id,
                deleteFromHetzner: (bool) ($delete['delete_from_hetzner'] ?? false),
                deleteFromVultr: (bool) ($delete['delete_from_vultr'] ?? false),
                deleteFromDigitalOcean: (bool) ($delete['delete_from_digitalocean'] ?? false),
                deleteFromHostinger: (bool) ($delete['delete_from_hostinger'] ?? false),
                removeResourcesFromServer: (bool) ($delete['remove_resources_from_server'] ?? true),
            );
            break;
        case 'server.update-coolify':
            UpdateCoolify::run((bool) ($fixture['update']['manual'] ?? true));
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
