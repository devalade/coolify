<?php

/**
 * Records the E-14 proxy golden fixtures from the PHP app.
 *
 * Run from the repository root, after linking the main checkout's vendor directory:
 *
 *   php go/internal/proxy/testdata/e14/record.php
 *
 * It boots the PHP app with an in-memory SQLite database, replays each fixture in
 * tests/Fixtures/golden/proxy/, records every remote process, and writes the expected transcript
 * with the same GoldenDecoder, GoldenNormalizer and YAML dump as tests/Golden.
 */

declare(strict_types=1);

$coolifyRoot = getenv('COOLIFY_ROOT') ?: '/Users/macuser/Works/opensource/coollabsio/coolify';

putenv('APP_ENV=testing');
putenv('APP_KEY=base64:'.base64_encode(str_repeat('a', 32)));
putenv('DB_CONNECTION=testing');
putenv('DB_DATABASE=:memory:');
putenv('CACHE_DRIVER=array');
putenv('SESSION_DRIVER=array');
putenv('QUEUE_CONNECTION=sync');
putenv('BROADCAST_CONNECTION=null');
$_ENV['APP_ENV'] = 'testing';

require $coolifyRoot.'/vendor/autoload.php';
require __DIR__.'/deterministic.php';

$app = require $coolifyRoot.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();
config(['constants.ssh.mux_enabled' => false]);

require __DIR__.'/../../../../../tests/Golden/Support/GoldenDecoder.php';
require __DIR__.'/../../../../../tests/Golden/Support/GoldenNormalizer.php';
require __DIR__.'/../../../../../tests/Golden/Support/GoldenHarness.php';

use App\Actions\Proxy\StartProxy;
use App\Actions\Proxy\StopProxy;
use App\Jobs\CoolifyTask;
use App\Jobs\RestartProxyJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;

const SSH_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';

/** @var list<array{command: string, input: ?string, uploads: array<string, string>}> */
$processes = [];
$recording = false;

Illuminate\Support\Facades\Artisan::call('migrate', ['--force' => true]);

$root = dirname(__DIR__, 5);
$fixtureDir = $root.'/tests/Fixtures/golden/proxy';

foreach (glob($fixtureDir.'/*.yaml') as $path) {
    $name = pathinfo($path, PATHINFO_FILENAME);
    $variants = array_keys(Yaml::parseFile($path)['variants'] ?? []);
    $cases = [$name => null];
    foreach ($variants as $variant) {
        $cases["{$name}-{$variant}"] = $variant;
    }

    foreach ($cases as $case => $variant) {
        $fixture = Tests\Golden\Support\GoldenHarness::load($path, $variant);
        DB::beginTransaction();
        \Illuminate\Support\Carbon::setTestNow(\Carbon\CarbonImmutable::parse($fixture['now']));
        Queue::fake();
        Process::fake(function ($process) use (&$processes, &$recording, $fixture) {
            $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
            $input = is_string($process->input) ? $process->input : null;
            if (! $recording) {
                return Process::result();
            }
            $processes[] = ['command' => $command, 'input' => $input, 'uploads' => recordUploads($command)];

            foreach ($fixture['server_replies'] ?? [] as $reply) {
                if (str_contains($command."\n".$input, $reply['match'])) {
                    return Process::result(output: $reply['stdout'] ?? '', errorOutput: $reply['stderr'] ?? '', exitCode: $reply['exit_code'] ?? 0);
                }
            }

            return Process::result();
        });

        $server = recordServer($fixture);
        $error = null;
        $processes = [];
        $recording = true;
        try {
            match ($fixture['operation']) {
                'proxy.start' => StartProxy::run($server, async: false, force: $fixture['force'] ?? false),
                'proxy.stop' => StopProxy::run($server, forceStop: true, timeout: 30),
                'proxy.restart' => (function () use ($server) {
                    (new RestartProxyJob($server))->handle();
                    foreach (Queue::pushedJobs()[CoolifyTask::class] ?? [] as $pushed) {
                        $pushed['job']->handle();
                    }
                })(),
                default => throw new \InvalidArgumentException('Unknown proxy operation '.$fixture['operation']),
            };
        } catch (Throwable $e) {
            $error = class_basename($e).': '.$e->getMessage();
        }
        $recording = false;

        $transcript = GoldenNormalizer::normalize(
            GoldenDecoder::decode($processes, [$fixture['server']['ip'] => $fixture['server']['name']]),
            recordGeneratedIds($fixture),
        );

        $document = [
            'operation' => $fixture['operation'],
            'calls' => $transcript['calls'],
            'files' => $transcript['files'],
            'http' => [],
            'error' => $error,
        ];

        $expectedPath = $fixtureDir.'/expected/'.$case.'.yaml';
        @mkdir(dirname($expectedPath), 0755, true);
        file_put_contents($expectedPath, Yaml::dump($document, 12, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE | Yaml::DUMP_COMPACT_NESTED_MAPPING));
        echo "wrote {$expectedPath}\n";

        DB::rollBack();
        Server::flushIdentityMap();
    }
}

function recordUploads(string $command): array
{
    if (! preg_match('/(?:^|\s)scp\s/', $command) || ! str_contains($command, ' -- ')) {
        return [];
    }
    $source = GoldenDecoder::shellWords(substr($command, strpos($command, ' -- ') + 4))[0] ?? '';

    return is_file($source) ? [$source => (string) file_get_contents($source)] : [];
}

function recordServer(array $fixture): Server
{
    InstanceSettings::forceCreate(['id' => 0, 'helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden']);
    $team = Team::forceCreate(['name' => $fixture['team']['name'] ?? 'Golden Team', 'personal_team' => false]);
    $key = PrivateKey::factory()->create(['team_id' => $team->id]);

    $server = new Server;
    $server->forceFill([
        'uuid' => $fixture['server']['uuid'],
        'name' => $fixture['server']['name'],
        'ip' => $fixture['server']['ip'],
        'user' => $fixture['server']['user'] ?? 'root',
        'port' => $fixture['server']['port'] ?? 22,
        'team_id' => $team->id,
        'private_key_id' => $key->id,
    ])->save();

    $server->proxy = $fixture['server']['proxy_state'] ?? [];
    $server->proxy->type = $fixture['server']['proxy'] ?? 'TRAEFIK';
    $server->save();

    $server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => SSH_HOST_KEY,
        'is_swarm_manager' => $fixture['server']['swarm'] ?? false,
        ...$fixture['server']['settings'] ?? [],
    ])->saveQuietly();

    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    if (isset($fixture['destination']['network'])) {
        $destination->forceFill(['network' => $fixture['destination']['network']])->save();
    }

    return $server->fresh();
}

function recordGeneratedIds(array $fixture): array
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
