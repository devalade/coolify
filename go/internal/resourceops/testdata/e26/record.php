<?php

/**
 * Records the expected transcript of the resource-delete golden fixtures from
 * the real PHP jobs.
 *
 * The shared GoldenHarness has no resource-delete operation, so this script
 * seeds the same rows the harness would, runs App\Jobs\DeleteResourceJob and
 * App\Jobs\RemoveContainerJob with the real models and the fake remote
 * transport, and writes tests/Fixtures/golden/resource-delete/expected/<case>.yaml
 * with the same judge (GoldenDecoder, GoldenNormalizer, Symfony YAML).
 *
 * Run it from anywhere:
 *
 *     php go/internal/resourceops/testdata/e26/record.php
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
    'DB_DATABASE' => 'coolify_e26_record',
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

use App\Jobs\DeleteResourceJob;
use App\Jobs\RemoveContainerJob;
use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\Team;
use Carbon\CarbonImmutable;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;

const SSH_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';

const E26_DATABASE_TYPES = [
    'postgresql' => StandalonePostgresql::class,
    'mysql' => StandaloneMysql::class,
    'mariadb' => StandaloneMariadb::class,
    'mongodb' => StandaloneMongodb::class,
    'redis' => StandaloneRedis::class,
    'keydb' => StandaloneKeydb::class,
    'dragonfly' => StandaloneDragonfly::class,
    'clickhouse' => StandaloneClickhouse::class,
    'sqlite' => StandaloneSqlite::class,
];

$fixtureDirectory = $root.'/tests/Fixtures/golden/resource-delete';
$cases = glob($fixtureDirectory.'/*.yaml');
if ($cases === []) {
    fwrite(STDERR, "No resource-delete fixtures in {$fixtureDirectory}\n");
    exit(1);
}

e26CreateDatabase('coolify_e26_record');
$app = require $root.'/bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();

config([
    'app.env' => 'testing',
    'app.key' => 'base64:8VEfVNVkXQ9mH2L33WBWNMF4eQ0BWD5CTzB8mIxcl+k=',
    'cache.default' => 'array',
    'database.default' => 'pgsql',
    'database.connections.pgsql' => [
        'driver' => 'pgsql',
        'host' => '127.0.0.1',
        'port' => '55432',
        'database' => 'coolify_e26_record',
        'username' => 'postgres',
        'password' => 'pg',
        'charset' => 'utf8',
        'prefix' => '',
        'search_path' => 'public',
        'sslmode' => 'prefer',
    ],
    'queue.default' => 'sync',
    'broadcast.default' => 'null',
    'constants.ssh.mux_enabled' => false,
]);
DB::purge();
Schema::connection('pgsql');

Notification::fake();
Queue::fake();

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
    $variants = array_keys(Yaml::parseFile($path)['variants'] ?? []);
    foreach ([null, ...$variants] as $variant) {
        $name = $variant === null ? $case : "{$case}-{$variant}";
        echo "recording {$name}\n";

        $fixture = e26Load($path, $variant);
        e26ResetDatabase($root);
        CarbonImmutable::setTestNow(CarbonImmutable::parse($fixture['now']));

        $server = e26SeedServer($fixture);

        $recorded = [];
        $recordingReplies = $fixture['server_replies'] ?? [];
        $recording = true;
        $error = null;
        try {
            e26Run($fixture, $server);
        } catch (Throwable $e) {
            $error = $e;
        } finally {
            $recording = false;
        }

        $generatedIds = e26GeneratedIds($fixture);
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
        $expectedPath = $fixtureDirectory.'/expected/'.$name.'.yaml';
        @mkdir(dirname($expectedPath), 0755, true);
        file_put_contents($expectedPath, Yaml::dump($document, 12, 2, $flags));
        echo "wrote {$expectedPath}\n";
    }
}

e26DropDatabase('coolify_e26_record');

/**
 * @return array<string, mixed>
 */
function e26Load(string $path, ?string $variant): array
{
    $fixture = Yaml::parseFile($path, flags: Yaml::PARSE_EXCEPTION_ON_INVALID_TYPE);
    $overrides = $variant === null ? [] : ($fixture['variants'][$variant] ?? throw new RuntimeException("unknown variant {$variant}"));
    unset($fixture['variants']);

    return e26Merge($fixture, $overrides);
}

/**
 * @param  array<string, mixed>  $base
 * @param  array<string, mixed>  $overrides
 * @return array<string, mixed>
 */
function e26Merge(array $base, array $overrides): array
{
    foreach ($overrides as $key => $value) {
        $base[$key] = is_array($value) && ! array_is_list($value) && is_array($base[$key] ?? null) && ! array_is_list($base[$key])
            ? e26Merge($base[$key], $value)
            : $value;
    }

    return $base;
}

/**
 * @param  array<string, mixed>  $fixture
 */
function e26Run(array $fixture, Server $server): void
{
    switch ($fixture['operation']) {
        case 'container.remove':
            $job = new RemoveContainerJob($server->id, $fixture['container']);

            break;
        case 'resource.delete':
            $resource = e26Resource($fixture, $server);
            $options = $fixture['options'] ?? [];
            $job = new DeleteResourceJob(
                $resource,
                deleteVolumes: $options['delete_volumes'] ?? true,
                deleteConnectedNetworks: $options['delete_connected_networks'] ?? true,
                deleteConfigurations: $options['delete_configurations'] ?? true,
                dockerCleanup: false,
                deleteFromCoolifyOnly: $options['delete_from_coolify_only'] ?? false,
                deleteBackups: $options['delete_backups'] ?? false,
            );

            break;
        default:
            throw new RuntimeException("unknown operation {$fixture['operation']}");
    }

    $job->handle();
}

/**
 * @param  array<string, mixed>  $fixture
 */
function e26Resource(array $fixture, Server $server): Model
{
    $environment = e26SeedEnvironment($server, $fixture);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
    $kind = $fixture['resource']['kind'] ?? 'application';

    if ($kind === 'preview') {
        $application = e26SeedApplication($fixture, $environment, $destination, preview: true);

        return ApplicationPreview::query()->where('application_id', $application->id)->firstOrFail();
    }
    if ($kind === 'database') {
        return e26SeedDatabase($fixture, $environment, $destination);
    }
    if ($kind === 'service') {
        return e26SeedService($fixture, $environment, $destination);
    }

    return e26SeedApplication($fixture, $environment, $destination);
}

function e26SeedEnvironment(Server $server, array $fixture): Environment
{
    $projectFixture = $fixture['project'];
    $project = new Project;
    $project->forceFill(['uuid' => $projectFixture['uuid'], 'name' => $projectFixture['name'], 'team_id' => $server->team_id])->save();
    $environmentName = $projectFixture['environment'] ?? 'production';

    return Environment::query()->where('project_id', $project->id)->where('name', $environmentName)->first()
        ?? Environment::forceCreate(['name' => $environmentName, 'project_id' => $project->id]);
}

function e26SeedApplication(array $fixture, Environment $environment, StandaloneDocker $destination, bool $preview = false): Application
{
    $attributes = $fixture['application'];
    if (array_key_exists('domains', $attributes)) {
        $attributes['fqdn'] = $attributes['domains'];
        unset($attributes['domains']);
    }

    $application = new Application;
    $application->forceFill([
        'git_repository' => '',
        'git_branch' => '',
        ...$attributes,
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ])->save();

    foreach ($fixture['persistent_storages'] ?? [] as $storage) {
        LocalPersistentVolume::forceCreate([
            'name' => $storage['name'],
            'mount_path' => $storage['mount_path'],
            'resource_type' => Application::class,
            'resource_id' => $application->id,
        ]);
    }

    if ($preview) {
        ApplicationPreview::forceCreate([
            ...$fixture['preview'],
            'application_id' => $application->id,
        ]);
    }

    return $application;
}

function e26SeedDatabase(array $fixture, Environment $environment, StandaloneDocker $destination): Model
{
    $attributes = $fixture['database'];
    $class = E26_DATABASE_TYPES[$attributes['type']] ?? throw new RuntimeException("unknown database type {$attributes['type']}");
    unset($attributes['type']);

    $database = new $class;
    $database->forceFill([
        ...$attributes,
        'environment_id' => $environment->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ])->save();

    foreach ($fixture['persistent_storages'] ?? [] as $storage) {
        // A standalone database creates its own volume row, so the fixture
        // only names it for the stack-neutral side.
        if ($database->persistentStorages()->where('name', $storage['name'])->exists()) {
            continue;
        }
        LocalPersistentVolume::forceCreate([
            'name' => $storage['name'],
            'mount_path' => $storage['mount_path'],
            'resource_type' => $class,
            'resource_id' => $database->id,
        ]);
    }

    return $database;
}

function e26SeedService(array $fixture, Environment $environment, StandaloneDocker $destination): Service
{
    $serviceFixture = $fixture['service'];
    $service = new Service;
    $service->forceFill([
        'uuid' => $serviceFixture['uuid'],
        'name' => $serviceFixture['name'],
        'environment_id' => $environment->id,
        'server_id' => $destination->server_id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => $serviceFixture['docker_compose_raw'],
        'connect_to_docker_network' => $serviceFixture['connect_to_docker_network'] ?? false,
    ])->save();

    $parts = [];
    foreach ($serviceFixture['applications'] ?? [] as $row) {
        $application = ServiceApplication::forceCreate([
            'uuid' => $row['uuid'],
            'name' => $row['name'],
            'fqdn' => $row['fqdn'] ?? null,
            'service_id' => $service->id,
        ]);
        $parts[$row['name']] = $application;
    }
    foreach ($serviceFixture['databases'] ?? [] as $row) {
        $database = ServiceDatabase::forceCreate([
            'uuid' => $row['uuid'],
            'name' => $row['name'],
            'service_id' => $service->id,
        ]);
        $parts[$row['name']] = $database;
    }

    foreach ($fixture['persistent_storages'] ?? [] as $storage) {
        $owner = $parts[$storage['owner'] ?? ''] ?? $service->applications()->first();
        LocalPersistentVolume::forceCreate([
            'name' => $storage['name'],
            'mount_path' => $storage['mount_path'],
            'resource_type' => $owner::class,
            'resource_id' => $owner->id,
        ]);
    }

    return $service;
}

function e26SeedServer(array $fixture): Server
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

/**
 * @param  array<string, mixed>  $fixture
 * @return list<string>
 */
function e26GeneratedIds(array $fixture): array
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

function e26DropDatabase(string $name): void
{
    $pdo = new PDO('pgsql:host=127.0.0.1;port=55432;dbname=postgres', 'postgres', 'pg');
    $pdo->exec('DROP DATABASE IF EXISTS "'.$name.'" WITH (FORCE)');
}

function e26CreateDatabase(string $name): void
{
    $pdo = new PDO('pgsql:host=127.0.0.1;port=55432;dbname=postgres', 'postgres', 'pg');
    $pdo->exec('DROP DATABASE IF EXISTS "'.$name.'" WITH (FORCE)');
    $pdo->exec('CREATE DATABASE "'.$name.'"');
}

function e26ResetDatabase(string $root): void
{
    $dsn = 'postgresql://postgres:pg@127.0.0.1:55432/coolify_e26_record';
    e26RunPsql($dsn, 'DROP SCHEMA IF EXISTS public CASCADE; CREATE SCHEMA public;');
    e26RunPsql($dsn, '-f', $root.'/tests/Fixtures/schema/pgsql-schema.sql');
    DB::purge();
}

function e26RunPsql(string $dsn, string ...$arguments): void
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
