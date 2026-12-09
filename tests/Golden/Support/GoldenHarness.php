<?php

namespace Tests\Golden\Support;

use App\Actions\Database\FlushDatabase;
use App\Actions\Database\RestartDatabase;
use App\Actions\Database\StartDatabase;
use App\Actions\Database\StartDatabaseImport;
use App\Actions\Database\StopDatabase;
use App\Actions\Server\ValidateServer;
use App\Enums\ApplicationDeploymentStatus;
use App\Helpers\SslHelper;
use App\Jobs\ApplicationDeploymentJob;
use App\Jobs\DeleteResourceJob;
use App\Jobs\ServerCheckJob;
use App\Jobs\ServerConnectionCheckJob;
use App\Jobs\ServerPatchCheckJob;
use App\Jobs\ServerStorageCheckJob;
use App\Jobs\ValidateAndInstallServerJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\Server;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Support\DatabaseImport\DatabaseImportSource;
use Aws\S3\S3Client;
use Carbon\CarbonImmutable;
use Closure;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Filesystem\FilesystemAdapter;
use Illuminate\Http\Client\Request;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;
use League\Flysystem\AwsS3V3\AwsS3V3Adapter;
use League\Flysystem\FileAttributes;
use League\Flysystem\Filesystem;
use Symfony\Component\Yaml\Yaml;
use Throwable;

/**
 * The PHP adapter of the golden tests: fixture -> database state -> operation -> recorded transcript.
 *
 * A fixture describes the state before the operation in API and UI field names, with fixed ids,
 * passwords, versions and time. The adapter creates every row with its fixed id at creation time, so
 * the model hooks use the fixed values. It runs the operation through its real entry point, records
 * every process (all remote transports end in the Process facade) and every outbound HTTP request,
 * and returns a stack-neutral document.
 *
 * Another stack keeps tests/Fixtures/golden/ and rewrites only this class. GoldenDecoder,
 * GoldenNormalizer and GoldenComparator are pure and can be ported line by line.
 *
 * Fixture (tests/Fixtures/golden/<area>/<case>.yaml):
 *   operation       registry key: database.start, application.deploy (see operation())
 *   now             the fixed time of the run
 *   versions        coolify, helper (also the helper version that the instance fetched)
 *   team            name (default Golden Team)
 *   server          uuid, name, ip, user (root or a non-root user), port, proxy, settings (server setting fields)
 *   destination     network (default coolify)
 *   project         uuid, name, environment
 *   database        type (postgresql, mysql, mariadb, mongodb, redis, keydb, dragonfly, clickhouse), uuid, and
 *                   the fields of the database API (name, image, passwords, *_conf, enable_ssl, is_public,
 *                   public_port, limits_*), plus environment_variables: [{key, value}]
 *   application     uuid, name, and the fields of the application API (build_pack, git_repository, git_branch,
 *                   domains, ports_exposes, docker_registry_image_name, docker_registry_image_tag,
 *                   dockerfile_location, limits_*, health_check_*, ...)
 *   deployment      uuid, commit (default HEAD), pull_request_id (default 0): the queued deployment that
 *                   application.deploy runs
 *   preview         uuid, pull_request_id, pull_request_html_url, and the other fields of a preview deployment
 *                   (fqdn empty: Coolify generates it from the preview URL template)
 *   storage         uuid, name, type, bucket, endpoint, region, key, secret, use_path_style: the S3 storage of an
 *                   import from a storage. object_size and exists answer the object lookup of the storage, which
 *                   the adapter does not send to a provider.
 *   server_replies  [{match, stdout, stderr, exit_code}]: the first reply whose match is a substring of the
 *                   command or its stdin answers; other calls succeed with no output
 *   http_replies    [{match, status, body}]: match is a substring of "<METHOD> <url>"
 *   compare         exact (default) or semantic
 *   variants        name => overrides; each variant is its own case <case>-<name>. Maps merge by key,
 *                   other values replace.
 *
 * Expected output (tests/Fixtures/golden/<area>/expected/<case>.yaml):
 *   calls   in order: {via: batch, host, script} | {via: stdin, host, command, input} | {via: scp, host, upload}
 *           | {via: local, command, input}. A written file is <file <path>> in the script.
 *   files   '<host>:<path>' => the last content written; 'helper:<path>' is a file in the deployment helper
 *           container (written through docker exec)
 *   http    [{method, url, body}]
 *   error   null, the error that the user sees, or the exception class and message. For application.deploy:
 *           null when the deployment finished, else '<status>: <last log line>'
 */
final class GoldenHarness
{
    private const DATABASE_TYPES = [
        'postgresql' => StandalonePostgresql::class,
        'mysql' => StandaloneMysql::class,
        'mariadb' => StandaloneMariadb::class,
        'mongodb' => StandaloneMongodb::class,
        'redis' => StandaloneRedis::class,
        'keydb' => StandaloneKeydb::class,
        'dragonfly' => StandaloneDragonfly::class,
        'clickhouse' => StandaloneClickhouse::class,
    ];

    /** A fixed host key, so no command fetches the key of the server first. */
    private const SSH_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';

    /** @var list<array{command: string, input: ?string, uploads: array<string, string>}> */
    private array $processes = [];

    /** @var list<array{method: string, url: string, body?: string}> */
    private array $requests = [];

    private bool $recording = false;

    private ?Server $server = null;

    /**
     * @param  array<string, mixed>  $fixture
     */
    private function __construct(private readonly array $fixture) {}

    /**
     * Fixture cases of one area: one case per file, plus one per entry under `variants:`.
     *
     * @return array<string, array{0: string, 1: ?string}> case name => [fixture path, variant]
     */
    public static function cases(string $area): array
    {
        $cases = [];
        foreach (glob(self::fixtureDirectory($area).'/*.yaml') as $path) {
            $name = pathinfo($path, PATHINFO_FILENAME);
            $cases[$name] = [$path, null];
            foreach (array_keys(Yaml::parseFile($path)['variants'] ?? []) as $variant) {
                $cases["{$name}-{$variant}"] = [$path, $variant];
            }
        }

        return $cases;
    }

    public static function fixtureDirectory(string $area): string
    {
        return dirname(__DIR__, 2)."/Fixtures/golden/{$area}";
    }

    /**
     * Compares the document with expected/<case>.yaml next to the fixtures.
     *
     * exact: the YAML text of the whole document. semantic: YAML and JSON files parsed, one line per
     * difference (for a stack that writes the same files with other quoting or key order). Select it
     * with `compare: semantic` in the fixture or GOLDEN_COMPARE=semantic.
     * UPDATE_GOLDEN_SNAPSHOTS=1 writes the expected file. A missing expected file is written locally
     * and fails in CI.
     *
     * @param  array<string, mixed>  $document
     */
    public static function assertMatchesExpected(array $document, string $area, string $case, string $mode = 'exact'): void
    {
        $actual = Yaml::dump($document, 12, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE | Yaml::DUMP_COMPACT_NESTED_MAPPING);
        $expectedPath = self::fixtureDirectory($area)."/expected/{$case}.yaml";

        if (getenv('UPDATE_GOLDEN_SNAPSHOTS') || ! file_exists($expectedPath)) {
            if (! getenv('UPDATE_GOLDEN_SNAPSHOTS') && getenv('CI')) {
                test()->fail("Missing expected file {$expectedPath}. Run UPDATE_GOLDEN_SNAPSHOTS=1 locally and commit it.");
            }
            @mkdir(dirname($expectedPath), 0755, true);
            file_put_contents($expectedPath, $actual);
        }

        if ((getenv('GOLDEN_COMPARE') ?: $mode) === 'semantic') {
            expect(GoldenComparator::semanticDifferences(Yaml::parseFile($expectedPath), Yaml::parse($actual)))->toBe([]);

            return;
        }

        expect($actual)->toBe(file_get_contents($expectedPath));
    }

    /**
     * Loads a fixture with its variant merged in (maps merge by key, all other values replace).
     *
     * @return array<string, mixed>
     */
    public static function load(string $path, ?string $variant = null): array
    {
        $fixture = Yaml::parseFile($path);
        $overrides = $variant === null ? [] : ($fixture['variants'][$variant] ?? throw new \InvalidArgumentException("Unknown variant {$variant} in {$path}"));
        unset($fixture['variants']);

        return self::merge($fixture, $overrides);
    }

    /**
     * Runs the fixture and returns the golden document.
     *
     * @param  array<string, mixed>  $fixture
     * @return array<string, mixed>
     */
    public static function run(array $fixture): array
    {
        return (new self($fixture))->execute();
    }

    /**
     * @return array<string, mixed>
     */
    private function execute(): array
    {
        $this->fakeTransports();
        config([
            'constants.coolify.version' => $this->fixture['versions']['coolify'] ?? '4.0.0-golden',
            'constants.coolify.helper_version' => $this->fixture['versions']['helper'] ?? '1.0.0-golden',
            'constants.ssh.mux_enabled' => false,
        ]);
        test()->travelTo(CarbonImmutable::parse($this->fixture['now']));

        $server = $this->createServer();
        $this->server = $server;
        $resource = match (true) {
            isset($this->fixture['database']) => $this->createDatabase($server),
            isset($this->fixture['application']) => $this->createApplicationDeployment($server),
            default => null,
        };
        $operation = $this->operation($this->fixture['operation'], $resource);

        $error = null;
        $this->recording = true;
        // The import names its temporary paths after an operation uuid. A fixed one keeps the
        // transcript the same on every stack.
        if ($this->fixture['operation'] === 'database.import') {
            Str::createUuidsUsing(fn () => '11111111-1111-4111-8111-111111111111');
        }
        try {
            $result = $operation();
            if (is_string($result)) {
                $error = $result;
            }
        } catch (Throwable $e) {
            $error = class_basename($e).': '.$e->getMessage();
        } finally {
            Str::createUuidsNormally();
        }
        $this->recording = false;

        $transcript = GoldenNormalizer::normalize(
            GoldenDecoder::decode($this->processes, [$server->ip => $server->name]),
            $this->generatedIds(),
        );

        return [
            'operation' => $this->fixture['operation'],
            'calls' => $transcript['calls'],
            'files' => $transcript['files'],
            'http' => $this->requests,
            'error' => $error,
        ];
    }

    /**
     * The registry of operations: key => the entry point that the user action calls.
     */
    private function operation(string $key, ?Model $resource): Closure
    {
        return match ($key) {
            'database.start' => fn () => StartDatabase::run($resource->fresh()),
            'database.stop' => fn () => $this->stopDatabase($resource),
            'database.restart' => fn () => RestartDatabase::run($resource->fresh()),
            'database.flush' => fn () => FlushDatabase::run($resource->fresh()),
            'database.delete' => fn () => $this->deleteDatabase($resource),
            'database.import' => fn () => $this->importDatabase($resource),
            'application.deploy' => fn () => $this->deployApplication($resource),
            'server.validate' => fn () => $this->validateServer(),
            'server.install' => fn () => $this->validateAndInstallServer(),
            'server.connection-check' => fn () => $this->e16ServerConnectionCheck(),
            'server.storage-check' => fn () => $this->e16ServerStorageCheck(),
            'server.patch-check' => fn () => $this->e16ServerPatchCheck(),
            'server.check' => fn () => $this->e16ServerCheck(),
            default => throw new \InvalidArgumentException("Unknown golden operation {$key}"),
        };
    }

    /**
     * The Stop button. The action returns the message that the UI shows, which is not a failure.
     */
    private function stopDatabase(Model $database): ?string
    {
        $result = StopDatabase::run($database->fresh(), dockerCleanup: false);

        return $result === 'Database stopped successfully' ? null : $result;
    }

    /**
     * The Delete button: the database-specific remote cleanup of DeleteResourceJob (stop the
     * container, remove its configuration directory and its volumes). The Docker cleanup job is
     * off, because it is another engine with its own fixture.
     */
    private function deleteDatabase(Model $database): void
    {
        (new DeleteResourceJob($database, dockerCleanup: false))->handle();
    }

    /**
     * The import form: a backup that already exists on the server, or a completed upload that
     * Coolify staged. The upload content is part of the fixture, so the transcript is the same
     * on every stack.
     */
    private function importDatabase(Model $database): mixed
    {
        $fixture = $this->fixture['import'];
        if (($fixture['source'] ?? null) === 's3') {
            $this->createImportStorage();
        }
        $source = new DatabaseImportSource(
            type: $fixture['source'],
            uploadId: $fixture['upload_id'] ?? null,
            path: $fixture['path'] ?? null,
            s3StorageUuid: $fixture['s3_storage_uuid'] ?? null,
            dumpAll: $fixture['dump_all'] ?? false,
            replaceExisting: $fixture['replace_existing'] ?? false,
            keepOwners: $fixture['keep_owners'] ?? false,
            sqliteDatabase: $fixture['sqlite_database'] ?? null,
            restoreMysqlUsers: $fixture['restore_mysql_users'] ?? false,
        );

        if ($source->type === 'upload') {
            $staged = $source->uploadId
                ? "upload/imports/{$database->team()->id}/{$database->uuid}/{$source->uploadId}/restore"
                : "upload/{$database->uuid}/restore";
            Storage::put($staged, $fixture['content'] ?? '');
        }

        return StartDatabaseImport::run($database->fresh(), $source, (int) $database->team()->id);
    }

    /**
     * The S3 storage of an import from a storage, as the storage settings page saves it.
     */
    private function createImportStorage(): void
    {
        $fixture = $this->fixture['storage'] ?? [];

        S3Storage::forceCreate([
            'team_id' => $this->server->team_id,
            'uuid' => $fixture['uuid'],
            'name' => $fixture['name'],
            'type' => $fixture['type'] ?? 's3',
            'region' => $fixture['region'] ?? 'eu-west-1',
            'key' => $fixture['key'] ?? 'fixture-s3-key',
            'secret' => $fixture['secret'] ?? 'fixture-s3-secret',
            'bucket' => $fixture['bucket'] ?? 'golden-bucket',
            'endpoint' => $fixture['endpoint'],
            'use_path_style_endpoint' => $fixture['use_path_style'] ?? true,
            'skip_tls_verification' => $fixture['skip_tls_verification'] ?? false,
            'is_usable' => $fixture['is_usable'] ?? true,
        ]);
    }

    /**
     * The "Validate" button. Returns the error the user sees, or null when the
     * server passed, so the transcript stays the same on every stack.
     */
    private function validateServer(): ?string
    {
        try {
            ValidateServer::run($this->server);

            return null;
        } catch (Throwable $e) {
            return $this->serverUserMessage($e->getMessage());
        }
    }

    /**
     * The "Validate & install" button. The retry that the job queues runs in
     * this same script, so the queue is faked and the transcript shows the
     * install of this attempt.
     */
    private function validateAndInstallServer(): ?string
    {
        // The retry of the job waits 30 seconds and runs the same checks again.
        // Only that dispatch is faked; the install runs through CoolifyTask as
        // it does on a queue worker.
        Queue::fake([ValidateAndInstallServerJob::class]);

        $attempts = (int) ($this->fixture['server']['validation_attempts'] ?? 0);
        (new ValidateAndInstallServerJob($this->server, $attempts))->handle();

        return $this->serverUserMessage($this->server->fresh()->validation_logs);
    }

    /**
     * The scheduled SSH check of a server. The check dispatches events and
     * notifications; the queue and the notifier are faked, and the retry wait
     * of the two SSH attempts is skipped.
     */
    private function e16ServerConnectionCheck(): ?string
    {
        Queue::fake();
        Event::fake();
        Notification::fake();
        Sleep::fake();
        (new ServerConnectionCheckJob($this->server->fresh()))->handle();

        return null;
    }

    /**
     * The scheduled disk usage check of a server.
     */
    private function e16ServerStorageCheck(): ?string
    {
        Queue::fake();
        Event::fake();
        Notification::fake();
        Sleep::fake();
        (new ServerStorageCheckJob($this->server->fresh()))->handle();

        return null;
    }

    /**
     * The scheduled package update check of a server.
     */
    private function e16ServerPatchCheck(): ?string
    {
        Queue::fake();
        Event::fake();
        Notification::fake();
        Sleep::fake();
        (new ServerPatchCheckJob($this->server->fresh()))->handle();

        return null;
    }

    /**
     * The scheduled container and proxy check of a server.
     */
    private function e16ServerCheck(): ?string
    {
        Queue::fake();
        Event::fake();
        Notification::fake();
        Sleep::fake();
        (new ServerCheckJob($this->server->fresh()))->handle();

        return null;
    }

    /**
     * The message a person reads in the UI, as text: the stored log is HTML
     * (links, line breaks) and HTMLPurifier rewrites it, which another stack
     * does not have to reproduce byte for byte.
     */
    private function serverUserMessage(?string $message): ?string
    {
        if ($message === null) {
            return null;
        }
        $text = preg_replace('/<br\s*\/?>/i', ' ', $message);

        return trim(preg_replace('/\s+/', ' ', html_entity_decode(strip_tags($text), ENT_QUOTES | ENT_HTML5, 'UTF-8')));
    }

    private function createServer(): Server
    {
        InstanceSettings::forceCreate(['id' => 0, 'helper_version' => $this->fixture['versions']['helper'] ?? '1.0.0-golden']);
        $fixture = $this->fixture['server'];

        $team = Team::forceCreate([
            'name' => $this->fixture['team']['name'] ?? 'Golden Team',
            'personal_team' => false,
            ...array_filter(['id' => $this->fixture['team']['id'] ?? null], fn ($value) => $value !== null),
        ]);
        $key = PrivateKey::factory()->create(['team_id' => $team->id]);

        $server = new Server;
        $server->forceFill([
            'uuid' => $fixture['uuid'],
            'name' => $fixture['name'],
            'ip' => $fixture['ip'],
            'user' => $fixture['user'] ?? 'root',
            'port' => $fixture['port'] ?? 22,
            'team_id' => $team->id,
            'private_key_id' => $key->id,
        ])->save();
        $server->proxy->set('type', $fixture['proxy'] ?? 'TRAEFIK');
        $server->save();
        $server->settings->forceFill([
            'is_reachable' => true,
            'is_usable' => true,
            'ssh_host_key' => self::SSH_HOST_KEY,
            ...$fixture['settings'] ?? [],
        ])->saveQuietly();

        // A validated server has a CA certificate for database SSL.
        SslHelper::generateSslCertificate(commonName: 'Coolify CA Certificate', serverId: $server->id, isCaCertificate: true, validityDays: 10 * 365);

        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();
        if (isset($this->fixture['destination']['network'])) {
            $destination->forceFill(['network' => $this->fixture['destination']['network']])->save();
        }

        return $server->fresh();
    }

    private function createEnvironment(Server $server): Environment
    {
        $projectFixture = $this->fixture['project'];
        $project = new Project;
        $project->forceFill(['uuid' => $projectFixture['uuid'], 'name' => $projectFixture['name'], 'team_id' => $server->team_id])->save();
        $environmentName = $projectFixture['environment'] ?? 'production';

        return Environment::query()->where('project_id', $project->id)->where('name', $environmentName)->first()
            ?? Environment::forceCreate(['name' => $environmentName, 'project_id' => $project->id]);
    }

    /**
     * The application and its queued deployment, as the Deploy button or POST /api/v1/deploy leaves them.
     */
    private function createApplicationDeployment(Server $server): ApplicationDeploymentQueue
    {
        $environment = $this->createEnvironment($server);
        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

        $attributes = $this->fixture['application'];
        // The API field `domains` is the fqdn column.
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

        if (isset($this->fixture['preview'])) {
            $preview = new ApplicationPreview;
            $preview->forceFill([...$this->fixture['preview'], 'application_id' => $application->id])->save();
        }

        return ApplicationDeploymentQueue::create([
            'application_id' => $application->id,
            'deployment_uuid' => $this->fixture['deployment']['uuid'],
            'commit' => $this->fixture['deployment']['commit'] ?? 'HEAD',
            'pull_request_id' => $this->fixture['deployment']['pull_request_id'] ?? 0,
            'status' => ApplicationDeploymentStatus::QUEUED->value,
            'server_id' => $server->id,
            'destination_id' => $destination->id,
        ]);
    }

    /**
     * Runs the deployment job as the queue worker does: handle(), and failed() when it throws.
     * Jobs and notifications that the deployment dispatches are not run.
     */
    private function deployApplication(ApplicationDeploymentQueue $deployment): ?string
    {
        Queue::fake();
        Notification::fake();
        Sleep::fake();

        $job = new ApplicationDeploymentJob($deployment->id);
        try {
            $job->handle();
        } catch (Throwable $e) {
            $job->failed($e);
        }

        $deployment->refresh();
        if ($deployment->status === ApplicationDeploymentStatus::FINISHED->value) {
            return null;
        }
        // The last line that the user sees in the deployment log.
        $lastLine = collect(json_decode((string) $deployment->logs, true) ?: [])->where('hidden', false)->last();

        return $deployment->status.': '.trim((string) data_get($lastLine, 'output'));
    }

    private function createDatabase(Server $server): Model
    {
        $environment = $this->createEnvironment($server);
        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

        $attributes = $this->fixture['database'];
        $class = self::DATABASE_TYPES[$attributes['type']] ?? throw new \InvalidArgumentException("Unknown database type {$attributes['type']}");
        $variables = $attributes['environment_variables'] ?? [];
        $volumes = $attributes['persistent_storages'] ?? [];
        unset($attributes['type'], $attributes['environment_variables'], $attributes['persistent_storages']);

        /** @var Model $database */
        $database = new $class;
        $database->forceFill([
            ...$attributes,
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ])->save();

        foreach ($variables as $variable) {
            EnvironmentVariable::create([
                ...$variable,
                'resourceable_type' => $class,
                'resourceable_id' => $database->id,
            ]);
        }

        foreach ($volumes as $volume) {
            LocalPersistentVolume::forceCreate([
                ...$volume,
                'resource_type' => $class,
                'resource_id' => $database->id,
            ]);
        }

        return $database;
    }

    private function fakeTransports(): void
    {
        $this->fakeS3Storage();

        $replies = $this->fixture['server_replies'] ?? [];
        Process::fake(function (PendingProcess $process) use ($replies) {
            $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
            $input = is_string($process->input) ? $process->input : null;
            if (! $this->recording) {
                return Process::result();
            }
            $this->processes[] = ['command' => $command, 'input' => $input, 'uploads' => $this->uploads($command)];

            foreach ($replies as $reply) {
                if (str_contains($command."\n".$input, $reply['match'])) {
                    return Process::result(output: $reply['stdout'] ?? '', errorOutput: $reply['stderr'] ?? '', exitCode: $reply['exit_code'] ?? 0);
                }
            }

            return Process::result();
        });

        $httpReplies = $this->fixture['http_replies'] ?? [];
        Http::fake(function (Request $request) use ($httpReplies) {
            if ($this->recording) {
                $this->requests[] = array_filter(['method' => $request->method(), 'url' => $request->url(), 'body' => $request->body()], fn ($value) => $value !== '');
            }
            foreach ($httpReplies as $reply) {
                if (str_contains($request->method().' '.$request->url(), $reply['match'])) {
                    return Http::response($reply['body'] ?? '', $reply['status'] ?? 200);
                }
            }

            return Http::response('', 200);
        });
    }

    /**
     * Replaces the S3 driver of the fixture storage with one that answers the
     * object lookup from the fixture. A provider would answer it over the
     * network, which a transcript cannot repeat, and the presigned URL is still
     * signed by the real client, so the transcript keeps the real URL.
     */
    private function fakeS3Storage(): void
    {
        if (! isset($this->fixture['storage'])) {
            return;
        }
        $fixture = $this->fixture['storage'];
        $exists = $fixture['exists'] ?? true;
        $size = (int) ($fixture['object_size'] ?? 2048);

        Storage::extend('s3', function ($app, array $config) use ($exists, $size) {
            $client = new S3Client([
                'version' => 'latest',
                'region' => $config['region'] ?? 'us-east-1',
                'credentials' => $config['credentials'] ?? ['key' => $config['key'] ?? '', 'secret' => $config['secret'] ?? ''],
                'use_path_style_endpoint' => (bool) ($config['use_path_style_endpoint'] ?? false),
                ...($config['endpoint'] ?? null) !== null ? ['endpoint' => $config['endpoint']] : [],
            ]);
            $adapter = new class($client, $config['bucket'] ?? '', (bool) $exists, $size) extends AwsS3V3Adapter
            {
                public function __construct($client, string $bucket, private readonly bool $objectExists, private readonly int $objectSize)
                {
                    parent::__construct($client, $bucket, '', null);
                }

                public function fileExists(string $path): bool
                {
                    return $this->objectExists;
                }

                public function directoryExists(string $path): bool
                {
                    return false;
                }

                public function fileSize(string $path): FileAttributes
                {
                    return new FileAttributes($path, $this->objectSize);
                }
            };

            return new FilesystemAdapter(new Filesystem($adapter), $adapter, $config);
        });
    }

    /**
     * scp deletes its local temporary file after the call, so read it while the process runs.
     *
     * @return array<string, string>
     */
    private function uploads(string $command): array
    {
        if (! preg_match('/(?:^|\s)scp\s/', $command) || ! str_contains($command, ' -- ')) {
            return [];
        }
        $source = GoldenDecoder::shellWords(substr($command, strpos($command, ' -- ') + 4))[0] ?? '';

        return is_file($source) ? [$source => (string) file_get_contents($source)] : [];
    }

    /**
     * Ids that model hooks generated: every uuid in the database that the fixture does not contain.
     *
     * @return list<string>
     */
    private function generatedIds(): array
    {
        $fixtureText = Yaml::dump($this->fixture, 20);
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
     * @param  array<string, mixed>  $base
     * @param  array<string, mixed>  $overrides
     * @return array<string, mixed>
     */
    private static function merge(array $base, array $overrides): array
    {
        foreach ($overrides as $key => $value) {
            $base[$key] = is_array($value) && ! array_is_list($value) && is_array($base[$key] ?? null) && ! array_is_list($base[$key])
                ? self::merge($base[$key], $value)
                : $value;
        }

        return $base;
    }
}
