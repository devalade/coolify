<?php

/**
 * Records the expected transcript of the scheduled-tasks golden fixtures from
 * the real PHP job.
 *
 * The shared GoldenHarness has no scheduled-task operation, so this script
 * seeds the same rows the harness would, runs App\Jobs\ScheduledTaskJob with
 * the real models and the fake remote transport, and writes
 * tests/Fixtures/golden/scheduled-tasks/expected/<case>.yaml with the same
 * judge (GoldenDecoder, GoldenNormalizer, Symfony YAML).
 *
 * Run it from anywhere:
 *
 *     php go/tests/golden/testdata/j02/record.php
 *
 * It needs the throwaway Postgres at 127.0.0.1:55432 and the vendored PHP
 * packages. It never touches the Coolify application database.
 */

$root = dirname(__DIR__, 5);
$autoload = $root.'/vendor/autoload.php';
if (! is_file($autoload)) {
    fwrite(STDERR, "Missing {$autoload}; link the main checkout's vendor directory first.\n");
    exit(1);
}

foreach ([
    'APP_ENV' => 'testing',
    'APP_KEY' => 'base64:8VEfVNVkXQ9mH2L33WBWNMF4eQ0BWD5CTzB8mIxcl+k=',
    'APP_DEBUG' => 'true',
    'APP_URL' => 'http://localhost:8000',
    'DB_CONNECTION' => 'pgsql',
    'DB_HOST' => '127.0.0.1',
    'DB_PORT' => '55432',
    'DB_DATABASE' => 'coolify_j02_record',
    'DB_USERNAME' => 'postgres',
    'DB_PASSWORD' => 'pg',
    'CACHE_DRIVER' => 'array',
    'CACHE_STORE' => 'array',
    'QUEUE_CONNECTION' => 'sync',
    'MAIL_MAILER' => 'array',
    'BROADCAST_CONNECTION' => 'null',
    'SELF_HOSTED' => 'true',
] as $name => $value) {
    putenv("{$name}={$value}");
    $_ENV[$name] = $value;
    $_SERVER[$name] = $value;
}

require $autoload;
require $root.'/tests/Golden/Support/GoldenDecoder.php';
require $root.'/tests/Golden/Support/GoldenNormalizer.php';

use App\Jobs\ScheduledTaskJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Carbon\CarbonImmutable;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Str;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;

const SSH_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';

$fixtureDirectory = $root.'/tests/Fixtures/golden/scheduled-tasks';
$cases = glob($fixtureDirectory.'/*.yaml');
if ($cases === []) {
    fwrite(STDERR, "No scheduled-tasks fixtures in {$fixtureDirectory}\n");
    exit(1);
}

j02CreateDatabase('coolify_j02_record');
$app = require $root.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

config([
    'app.env' => 'testing',
    'app.key' => 'base64:8VEfVNVkXQ9mH2L33WBWNMF4eQ0BWD5CTzB8mIxcl+k=',
    'cache.default' => 'array',
    'database.default' => 'pgsql',
    'database.connections.pgsql' => [
        'driver' => 'pgsql',
        'host' => '127.0.0.1',
        'port' => '55432',
        'database' => 'coolify_j02_record',
        'username' => 'postgres',
        'password' => 'pg',
        'charset' => 'utf8',
        'prefix' => '',
        'search_path' => 'public',
        'sslmode' => 'prefer',
    ],
    'queue.default' => 'sync',
    'broadcast.default' => 'null',
]);
DB::purge();
Schema::connection('pgsql');

Notification::fake();
Queue::fake();
config(['constants.ssh.mux_enabled' => false]);

$recorded = [];
$recording = false;
$recordingReplies = [];
Process::fake(function (PendingProcess $process) use (&$recorded, &$recording, &$recordingReplies) {
    $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
    $input = is_string($process->input) ? $process->input : null;
    if (! $recording) {
        return Process::result();
    }
    $recorded[] = ['command' => $command, 'input' => $input, 'uploads' => []];

    foreach ($recordingReplies as $reply) {
        if (str_contains($command."\n".(string) $input, $reply['match'])) {
            return Process::result(
                output: $reply['stdout'] ?? '',
                errorOutput: $reply['stderr'] ?? '',
                exitCode: $reply['exit_code'] ?? 0,
            );
        }
    }

    return Process::result();
});
Http::fake(fn () => Http::response('', 200));

foreach ($cases as $path) {
    $case = basename($path, '.yaml');
    echo "recording {$case}\n";

    $fixture = Yaml::parseFile($path, flags: Yaml::PARSE_EXCEPTION_ON_INVALID_TYPE);
    j02ResetDatabase($root);
    CarbonImmutable::setTestNow(CarbonImmutable::parse($fixture['now']));
    Carbon\Carbon::setTestNow($fixture['now']);

    $server = j02SeedServer($fixture);
    if (($fixture['resource']['type'] ?? 'application') === 'service') {
        $task = j02SeedServiceTask($server, $fixture);
    } else {
        $task = j02SeedApplicationTask($server, $fixture);
    }

    Event::fake([\App\Events\ScheduledTaskDone::class]);
    $recorded = [];
    $recordingReplies = $fixture['server_replies'] ?? [];
    $recording = true;
    $error = null;
    try {
        (new ScheduledTaskJob($task->refresh()))->handle();
    } catch (Throwable $e) {
        $error = $e;
    } finally {
        $recording = false;
    }

    $execution = ScheduledTaskExecution::query()->where('scheduled_task_id', $task->id)->latest('id')->first();
    $expected = $fixture['expect'] ?? [];
    if ($execution === null) {
        throw new RuntimeException("{$case}: the job recorded no execution");
    }
    $wantStatus = $expected['status'] ?? null;
    if ($wantStatus !== null && $execution->status !== $wantStatus) {
        throw new RuntimeException("{$case}: execution status {$execution->status}, expected {$wantStatus} ({$execution->message})");
    }
    $wantMessage = $expected['message'] ?? null;
    if ($wantMessage !== null && $execution->message !== $wantMessage) {
        throw new RuntimeException("{$case}: execution message ".json_encode($execution->message).', expected '.json_encode($wantMessage));
    }

    $generatedIds = j02GeneratedIds($root, $fixture);
    $transcript = GoldenDecoder::decode($recorded, [$server->ip => $server->name]);
    $transcript = GoldenNormalizer::normalize($transcript, $generatedIds);

    $document = [
        'operation' => $fixture['operation'],
        'calls' => $transcript['calls'],
        'files' => $transcript['files'],
        'http' => [],
        'error' => $error === null ? null : class_basename($error).': '.$error->getMessage(),
    ];

    $flags = Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE | Yaml::DUMP_COMPACT_NESTED_MAPPING;
    $expectedPath = $fixtureDirectory.'/expected/'.$case.'.yaml';
    @mkdir(dirname($expectedPath), 0755, true);
    file_put_contents($expectedPath, Yaml::dump($document, 12, 2, $flags));
    echo "wrote {$expectedPath}\n";
}

j02DropDatabase('coolify_j02_record');

function j02DropDatabase(string $name): void
{
    $pdo = new PDO('pgsql:host=127.0.0.1;port=55432;dbname=postgres', 'postgres', 'pg');
    $pdo->exec('DROP DATABASE IF EXISTS "'.$name.'" WITH (FORCE)');
}

function j02CreateDatabase(string $name): void
{
    $pdo = new PDO('pgsql:host=127.0.0.1;port=55432;dbname=postgres', 'postgres', 'pg');
    $pdo->exec('DROP DATABASE IF EXISTS "'.$name.'" WITH (FORCE)');
    $pdo->exec('CREATE DATABASE "'.$name.'"');
}

function j02ResetDatabase(string $root): void
{
    $dsn = 'postgresql://postgres:pg@127.0.0.1:55432/coolify_j02_record';
    j02RunPsql($dsn, 'DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public;');
    j02RunPsql($dsn, '-f', $root.'/tests/Fixtures/schema/pgsql-schema.sql');
    DB::purge();
}

function j02RunPsql(string $dsn, string ...$arguments): void
{
    $command = 'psql '.escapeshellarg($dsn).' -q -v ON_ERROR_STOP=1';
    if ($arguments !== [] && $arguments[0] === '-f') {
        $command .= ' -f '.escapeshellarg($arguments[1]);
    } else {
        $command .= ' -c '.escapeshellarg($arguments[0]);
    }
    exec($command.' 2>&1', $output, $exitCode);
    if ($exitCode !== 0) {
        throw new RuntimeException('psql failed: '.implode("\n", $output));
    }
}

function j02SeedServer(array $fixture): Server
{
    InstanceSettings::forceCreate(['id' => 0, 'helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden']);
    $team = Team::forceCreate([
        'id' => $fixture['team']['id'] ?? 1,
        'name' => $fixture['team']['name'] ?? 'Golden Team',
        'personal_team' => false,
    ]);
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
    $server->proxy->set('type', $fixture['server']['proxy'] ?? 'TRAEFIK');
    $server->save();
    $server->settings->forceFill([
        'is_reachable' => true,
        'is_usable' => true,
        'ssh_host_key' => SSH_HOST_KEY,
        ...$fixture['server']['settings'] ?? [],
    ])->saveQuietly();

    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    if (isset($fixture['destination']['network'])) {
        $destination->forceFill(['network' => $fixture['destination']['network']])->save();
    }

    return $server->fresh();
}

function j02SeedApplicationTask(Server $server, array $fixture): ScheduledTask
{
    $projectFixture = $fixture['project'];
    $project = new Project;
    $project->forceFill([
        'uuid' => $projectFixture['uuid'],
        'name' => $projectFixture['name'],
        'team_id' => $server->team_id,
    ])->save();
    $environmentName = $projectFixture['environment'] ?? 'production';
    $environment = Environment::query()->where('project_id', $project->id)->where('name', $environmentName)->first()
        ?? Environment::forceCreate(['name' => $environmentName, 'project_id' => $project->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

    $resource = $fixture['resource'];
    $application = new Application;
    $application->forceFill([
        'uuid' => $resource['uuid'],
        'name' => $resource['name'],
        'git_repository' => '',
        'git_branch' => '',
        'build_pack' => $resource['build_pack'] ?? 'nixpacks',
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ])->save();

    return j02SeedTask($server, $fixture, ['application_id' => $application->id]);
}

function j02SeedServiceTask(Server $server, array $fixture): ScheduledTask
{
    $projectFixture = $fixture['project'];
    $project = new Project;
    $project->forceFill([
        'uuid' => $projectFixture['uuid'],
        'name' => $projectFixture['name'],
        'team_id' => $server->team_id,
    ])->save();
    $environmentName = $projectFixture['environment'] ?? 'production';
    $environment = Environment::query()->where('project_id', $project->id)->where('name', $environmentName)->first()
        ?? Environment::forceCreate(['name' => $environmentName, 'project_id' => $project->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

    $resource = $fixture['resource'];
    $service = new Service;
    $service->forceFill([
        'uuid' => $resource['uuid'],
        'name' => $resource['name'],
        'environment_id' => $environment->id,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => "services:\n  web:\n    image: nginx\n  db:\n    image: postgres\n",
    ])->save();

    foreach ($resource['applications'] ?? [] as $index => $row) {
        ServiceApplication::forceCreate([
            'uuid' => 'goldenserviceapp'.str_pad((string) ($index + 1), 6, '0', STR_PAD_LEFT),
            'name' => $row['name'],
            'status' => $row['status'],
            'service_id' => $service->id,
        ]);
    }
    foreach ($resource['databases'] ?? [] as $index => $row) {
        ServiceDatabase::forceCreate([
            'uuid' => 'goldenservicedb'.str_pad((string) ($index + 1), 7, '0', STR_PAD_LEFT),
            'name' => $row['name'],
            'status' => $row['status'],
            'service_id' => $service->id,
        ]);
    }

    return j02SeedTask($server, $fixture, ['service_id' => $service->id]);
}

function j02SeedTask(Server $server, array $fixture, array $owner): ScheduledTask
{
    $taskFixture = $fixture['task'];

    return ScheduledTask::forceCreate([
        'uuid' => $taskFixture['uuid'],
        'name' => $taskFixture['name'],
        'command' => $taskFixture['command'],
        'frequency' => $taskFixture['frequency'] ?? 'daily',
        'container' => $taskFixture['container'] ?? null,
        'use_shell' => $taskFixture['use_shell'] ?? true,
        'timeout' => $taskFixture['timeout'] ?? 300,
        'enabled' => true,
        'team_id' => $server->team_id,
        ...$owner,
    ]);
}

/**
 * Every uuid in the database that the fixture does not contain, as the golden
 * harness computes them.
 *
 * @return list<string>
 */
function j02GeneratedIds(string $root, array $fixture): array
{
    $fixtureText = Yaml::dump($fixture, 20);
    $ids = [];
    foreach (Schema::getTableListing() as $table) {
        if (! Schema::hasColumn($table, 'uuid')) {
            continue;
        }
        foreach (DB::table($table)->whereNotNull('uuid')->pluck('uuid') as $uuid) {
            if (! str_contains($fixtureText, (string) $uuid)) {
                $ids[] = (string) $uuid;
            }
        }
    }

    return array_values(array_unique($ids));
}
