<?php

/**
 * Records the golden fixtures of E-19 (volume backups, recovery, clone) from
 * the real PHP jobs, so the Go port can be held to the same commands and the
 * same results.
 *
 * It is a PHPUnit test class so it runs with the app's testing environment
 * (in-memory SQLite, RefreshDatabase), exactly like tests/Golden. It reads the
 * fixtures in tests/Fixtures/golden/volume-backups/*.yaml of this worktree,
 * runs each case through the real job, decodes the recorded processes with the
 * shared GoldenDecoder and writes:
 *
 *   go/internal/volumeops/testdata/e19/recordings.json
 *
 * Run it from the main PHP checkout:
 *
 *   cd /Users/macuser/Works/opensource/coollabsio/coolify
 *   vendor/bin/phpunit \
 *     /path/to/worktree/go/internal/volumeops/testdata/e19/E19GoldenRecordTest.php
 *
 * No PHP code or PHP test in the repository is modified.
 */

use App\Jobs\CheckMissingVolumeBackupsJob;
use App\Jobs\HostPathCloneJob;
use App\Jobs\VolumeBackupJob;
use App\Jobs\VolumeBackupRecoveryJob;
use App\Jobs\VolumeCloneJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\VolumeBackupS3Replica;
use Carbon\CarbonImmutable;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Sleep;
use PHPUnit\Framework\Attributes\DataProvider;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;
use Tests\TestCase;

final class E19GoldenRecordTest extends TestCase
{
    use RefreshDatabase;

    private const SSH_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';

    /** @var list<array{command: string, input: ?string, uploads: array<string, string>}> */
    private array $processes = [];

    private bool $recording = false;

    private string $case = '';

    private int $nextId = 1;

    public static function setUpBeforeClass(): void
    {
        $directory = __DIR__.'/recordings';
        foreach (glob($directory.'/*.json') ?: [] as $file) {
            unlink($file);
        }
        @mkdir($directory, 0755, true);
    }

    /**
     * One case per fixture file, and one per entry under `variants:`. Each case runs in its own test,
     * so the database is fresh and fixed ids do not collide.
     *
     * @return array<string, array{0: string, 1: array<string, mixed>}>
     */
    public static function cases(): array
    {
        $directory = dirname(__DIR__, 5).'/tests/Fixtures/golden/volume-backups';
        $cases = [];

        foreach (glob($directory.'/*.yaml') ?: [] as $file) {
            $base = Yaml::parseFile($file);
            $variants = $base['variants'] ?? [];
            unset($base['variants']);
            $name = basename($file, '.yaml');

            $cases[$name] = [$name, $base];
            foreach ($variants as $variant => $overrides) {
                $cases[$name.'-'.$variant] = [$name.'-'.$variant, self::mergeFixture($base, $overrides)];
            }
        }

        return $cases;
    }

    /**
     * @param  array<string, mixed>  $fixture
     */
    #[DataProvider('cases')]
    public function test_it_records_one_volume_backup_fixture(string $name, array $fixture): void
    {
        $this->case = $name;
        $recording = $this->e19Record($fixture);

        $path = __DIR__."/recordings/{$name}.json";
        file_put_contents($path, json_encode($recording, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
        $this->assertFileExists($path);
    }

    /**
     * The fixture merge of the harness: maps merge by key, other values replace.
     */
    private static function mergeFixture(array $base, array $overrides): array
    {
        foreach ($overrides as $key => $value) {
            if (is_array($value) && isset($base[$key]) && is_array($base[$key]) && ! array_is_list($value)) {
                $base[$key] = self::mergeFixture($base[$key], $value);
            } else {
                $base[$key] = $value;
            }
        }

        return $base;
    }

    /**
     * @return array<string, mixed>
     */
    private function e19Record(array $fixture): array
    {
        $this->processes = [];
        $this->e19FakeTransports($fixture['server_replies'] ?? []);

        config([
            'constants.coolify.version' => $fixture['versions']['coolify'] ?? '4.0.0-golden',
            'constants.coolify.helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden',
            'constants.ssh.mux_enabled' => false,
        ]);
        $this->travelTo(CarbonImmutable::parse($fixture['now']));

        [$server, $application] = $this->e19CreateApplication($fixture);
        $backup = $this->e19CreateBackup($fixture, $application, $server->team_id);
        $target = $backup->backupable;

        Event::fake([\App\Events\BackupCreated::class]);
        Notification::fake();
        Queue::fake();
        Sleep::fake();

        $result = null;
        $error = null;
        $this->recording = true;
        try {
            $result = $this->e19RunOperation($fixture, $backup, $server, $target);
        } catch (Throwable $exception) {
            $error = class_basename($exception).': '.$exception->getMessage();
        }
        $this->recording = false;

        $execution = $backup->fresh()->executions()->orderByDesc('created_at')->orderByDesc('id')->first();
        // The backup job creates its execution; the recovery job recovers the row of the fixture.
        $generatedIds = $fixture['operation'] === 'volume.backup' && $execution ? [(string) $execution->uuid] : [];
        $transcript = GoldenNormalizer::normalize(
            GoldenDecoder::decode($this->processes, [$server->ip => $server->name]),
            $generatedIds,
        );

        return [
            'operation' => $fixture['operation'],
            'calls' => $transcript['calls'],
            'files' => (object) $transcript['files'],
            'http' => [],
            'error' => $error,
            'result' => $result,
            'state' => $this->e19BackupResult($backup, $target),
        ];
    }

    private function e19RunOperation(array $fixture, ScheduledVolumeBackup $backup, Server $server, mixed $target): mixed
    {
        return match ($fixture['operation']) {
            'volume.backup' => $this->e19RunBackup($backup),
            'volume.recovery' => $this->e19RunRecovery($backup),
            'volume.clone' => $this->e19RunVolumeClone($fixture, $server),
            'volume.hostpath-clone' => $this->e19RunHostPathClone($fixture, $server),
            'volume.missing-backups' => $this->e19RunMissingBackups(),
            default => throw new InvalidArgumentException('unknown operation '.$fixture['operation']),
        };
    }

    /**
     * Runs the backup as the queue worker does: handle(), and failed() when it throws.
     */
    private function e19RunBackup(ScheduledVolumeBackup $backup): mixed
    {
        $job = new VolumeBackupJob($backup);
        try {
            $job->handle();
        } catch (Throwable $exception) {
            $job->failed($exception);
            throw $exception;
        }

        return null;
    }

    private function e19RunRecovery(ScheduledVolumeBackup $backup): mixed
    {
        $execution = $backup->executions()->orderByDesc('created_at')->orderByDesc('id')->firstOrFail();
        $error = null;
        try {
            VolumeBackupRecoveryJob::recoverWithBounds($execution);
        } catch (Throwable $exception) {
            $error = class_basename($exception).': '.$exception->getMessage();
        }

        return ['recovery_error' => $error];
    }

    private function e19RunVolumeClone(array $fixture, Server $server): mixed
    {
        $source = $fixture['clone']['source'];
        $target = $fixture['clone']['target'];
        $persistentVolume = LocalPersistentVolume::query()->where('uuid', $fixture['storage']['uuid'])->firstOrFail();

        $targetServer = $fixture['clone']['remote'] ?? false
            ? $this->e19CreateServer([...$fixture, 'server' => $fixture['clone']['target_server']])
            : $server;

        (new VolumeCloneJob($source, $target, $server, $targetServer, $persistentVolume))->handle();

        return [
            'ignores_compose_driver_options' => (bool) $persistentVolume->fresh()->ignores_compose_driver_options,
            'target_server_target' => $fixture['clone']['remote'] ?? false,
        ];
    }

    private function e19RunHostPathClone(array $fixture, Server $server): mixed
    {
        $targetServer = $fixture['clone']['remote'] ?? false
            ? $this->e19CreateServer([...$fixture, 'server' => $fixture['clone']['target_server']])
            : $server;

        (new HostPathCloneJob(
            $fixture['clone']['source'],
            $fixture['clone']['target'],
            $server,
            $targetServer,
        ))->handle();

        return ['target_server_target' => $fixture['clone']['remote'] ?? false];
    }

    private function e19RunMissingBackups(): mixed
    {
        (new CheckMissingVolumeBackupsJob)->handle();

        $notified = [];
        foreach (Notification::sentNotifications() as $byTeam) {
            foreach ($byTeam as $byNotification) {
                foreach (array_keys($byNotification) as $notification) {
                    $notified[] = class_basename($notification);
                }
            }
        }
        sort($notified);

        return ['notified' => $notified];
    }

    /**
     * The rows that a backup leaves behind, as the UI shows them.
     *
     * @return array<string, mixed>
     */
    private function e19BackupResult(ScheduledVolumeBackup $backup, mixed $target): array
    {
        $backup = $backup->fresh();
        $execution = $backup->executions()->orderByDesc('created_at')->orderByDesc('id')->first();
        $localDeleted = $backup->executions()
            ->where('local_storage_deleted', true)
            ->orderBy('id')
            ->pluck('id')
            ->all();

        return [
            'retention_local_deleted' => $localDeleted,
            'remaining_executions' => $backup->executions()->orderBy('id')->pluck('id')->all(),
            'target_type' => $backup->targetType(),
            'target_name' => $backup->targetName(),
            'source_path' => $backup->fresh()->sourcePath(),
            'status' => $execution?->status,
            'message' => $execution?->message,
            'size' => $execution?->size,
            'filename' => $execution?->filename,
            'local_storage_deleted' => $execution ? (bool) $execution->local_storage_deleted : null,
            's3_cleanup_pending' => $execution ? (bool) $execution->s3_cleanup_pending : null,
            'stop_recovery_pending' => $execution ? (bool) $execution->stop_recovery_pending : null,
            'stop_container_ids' => $execution?->stop_container_ids,
            'recovery_error' => $execution?->recovery_error,
            'recovery_needs_attention' => $execution ? (bool) $execution->recovery_needs_attention : null,
            'finished_at' => $execution?->finished_at?->toIso8601ZuluString(),
        ];
    }

    /**
     * @param  array<string, mixed>  $fixture
     */
    private function e19CreateServer(array $fixture): Server
    {
        $values = $fixture['server'];
        $case = $this->case;

        InstanceSettings::forceCreate([
            'id' => 0,
            'helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden',
            'docker_registry_url' => 'docker.io',
        ]);

        $team = Team::forceCreate([
            'id' => $fixture['team']['id'] ?? $this->nextId++,
            'name' => ($fixture['team']['name'] ?? 'Golden Team'),
            'personal_team' => false,
        ]);
        $team->emailNotificationSettings()->firstOrCreate([])->forceFill([
            'use_instance_email_settings' => true,
            'backup_failure_email_notifications' => true,
            'backup_success_email_notifications' => true,
        ])->save();
        $key = PrivateKey::factory()->create(['team_id' => $team->id, 'uuid' => "e19-key-{$case}"]);

        $server = new Server;
        $server->forceFill([
            'uuid' => $values['uuid'],
            'name' => $values['name'],
            'ip' => $values['ip'],
            'user' => $values['user'] ?? 'root',
            'port' => $values['port'] ?? 22,
            'team_id' => $team->id,
            'private_key_id' => $key->id,
        ])->save();
        $server->proxy->set('type', $values['proxy'] ?? 'TRAEFIK');
        $server->save();
        $server->settings()->firstOrCreate([])->forceFill([
            'is_reachable' => true,
            'is_usable' => true,
            'ssh_host_key' => self::SSH_HOST_KEY,
        ])->saveQuietly();

        return $server->refresh();
    }

    /**
     * @param  array<string, mixed>  $fixture
     * @return array{0: Server, 1: Application}
     */
    private function e19CreateApplication(array $fixture): array
    {
        $server = $this->e19CreateServer($fixture);
        $projectFixture = $fixture['project'];

        $project = new Project;
        $project->forceFill([
            'uuid' => $projectFixture['uuid'],
            'name' => $projectFixture['name'],
            'team_id' => $server->team_id,
        ])->save();
        $environmentName = $projectFixture['environment'] ?? 'production';
        $environment = Environment::query()
            ->where('project_id', $project->id)
            ->where('name', $environmentName)
            ->first()
            ?? Environment::forceCreate([
                'name' => $environmentName,
                'project_id' => $project->id,
                'uuid' => 'e19env0000000000000001',
            ]);
        $destination = StandaloneDocker::query()->where('server_id', $server->id)->firstOrFail();

        $application = new Application;
        $application->forceFill([
            'uuid' => $fixture['application']['uuid'],
            'name' => $fixture['application']['name'],
            'build_pack' => 'nixpacks',
            'ports_exposes' => '3000',
            'git_repository' => '',
            'git_branch' => '',
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ])->save();

        return [$server->fresh(), $application->fresh()];
    }

    /**
     * @param  array<string, mixed>  $fixture
     */
    private function e19CreateStorage(array $fixture, Application $application): LocalPersistentVolume|LocalFileVolume
    {
        $values = $fixture['storage'];
        $case = $this->case;

        if (($values['kind'] ?? 'volume') === 'directory') {
            $volume = new LocalFileVolume;
            $volume->forceFill([
                'uuid' => $values['uuid'],
                'fs_path' => $values['fs_path'] ?? '.',
                'mount_path' => $values['mount_path'] ?? '/var/www/html/data',
                'is_directory' => true,
                'is_host_file' => false,
                'resource_type' => $application->getMorphClass(),
                'resource_id' => $application->id,
            ])->save();

            return $volume;
        }

        $volume = new LocalPersistentVolume;
        $volume->forceFill([
            'uuid' => $values['uuid'],
            'name' => $values['name'],
            'mount_path' => $values['mount_path'] ?? '/var/lib/app',
            'host_path' => $values['host_path'] ?? null,
            'resource_type' => $application->getMorphClass(),
            'resource_id' => $application->id,
        ])->save();

        return $volume;
    }

    /**
     * @param  array<string, mixed>  $fixture
     */
    private function e19CreateBackup(array $fixture, Application $application, int $teamId): ScheduledVolumeBackup
    {
        $target = $this->e19CreateStorage($fixture, $application);
        $values = $fixture['backup'] ?? [];
        $retention = $values['retention'] ?? [];

        $backup = ScheduledVolumeBackup::forceCreate([
            'id' => $values['id'] ?? $this->nextId++,
            'uuid' => $values['uuid'] ?? "e19-backup-{$this->case}",
            'backupable_type' => $target->getMorphClass(),
            'backupable_id' => $target->id,
            'team_id' => $teamId,
            'frequency' => $values['frequency'] ?? '0 0 * * *',
            'enabled' => $values['enabled'] ?? true,
            'save_s3' => $values['save_s3'] ?? false,
            'disable_local_backup' => $values['disable_local_backup'] ?? false,
            'stop_during_backup' => $values['stop_during_backup'] ?? false,
            'retention_amount_locally' => $retention['amount_local'] ?? 0,
            'retention_days_locally' => $retention['days_local'] ?? 0,
            'retention_max_storage_locally' => $retention['max_local'] ?? 0,
            'retention_amount_s3' => $retention['amount_s3'] ?? 0,
            'retention_days_s3' => $retention['days_s3'] ?? 0,
            'retention_max_storage_s3' => $retention['max_s3'] ?? 0,
            'timeout' => $values['timeout'] ?? 3600,
            'missing_backup_notification_days' => $values['missing_backup_notification_days'] ?? 0,
            'created_at' => isset($values['created_at']) ? CarbonImmutable::parse($values['created_at']) : null,
            'updated_at' => isset($values['created_at']) ? CarbonImmutable::parse($values['created_at']) : null,
        ]);

        foreach ($values['prior_executions'] ?? [] as $prior) {
            ScheduledVolumeBackupExecution::forceCreate([
                'id' => $prior['id'],
                'uuid' => $prior['uuid'],
                'scheduled_volume_backup_id' => $backup->id,
                'status' => $prior['status'] ?? 'success',
                'message' => $prior['message'] ?? null,
                'filename' => $prior['filename'] ?? null,
                'size' => $prior['size'] ?? 0,
                'local_storage_deleted' => $prior['local_storage_deleted'] ?? false,
                's3_uploaded' => $prior['s3_uploaded'] ?? null,
                's3_cleanup_pending' => $prior['s3_cleanup_pending'] ?? false,
                'stop_container_ids' => $prior['stop_container_ids'] ?? null,
                'stop_recovery_pending' => $prior['stop_recovery_pending'] ?? false,
                'recovery_last_attempt_at' => $prior['recovery_last_attempt_at'] ?? null,
                'recovery_error' => $prior['recovery_error'] ?? null,
                'recovery_needs_attention' => $prior['recovery_needs_attention'] ?? false,
                'finished_at' => $prior['finished_at'] ?? null,
                'created_at' => CarbonImmutable::parse($prior['created_at']),
                'updated_at' => CarbonImmutable::parse($prior['created_at']),
            ]);
        }

        foreach ($values['s3_replicas'] ?? [] as $replica) {
            $storage = $this->e19CreateS3Storage($fixture, $replica);
            VolumeBackupS3Replica::forceCreate([
                'id' => $replica['id'],
                'execution_id' => $replica['execution_id'],
                's3_storage_id' => $storage->id,
                's3_uploaded' => $replica['s3_uploaded'] ?? false,
                's3_storage_deleted' => $replica['s3_storage_deleted'] ?? false,
            ]);
        }

        return $backup->fresh();
    }

    private function e19CreateS3Storage(array $fixture, array $values): S3Storage
    {
        return S3Storage::forceCreate([
            'id' => $values['storage_id'] ?? $this->nextId++,
            'uuid' => $values['storage_uuid'] ?? "e19-s3-{$this->case}",
            'name' => 'golden-s3',
            'team_id' => $fixture['team']['id'] ?? 1,
            'endpoint' => 'https://s3.example.com',
            'bucket' => 'backups',
            'region' => 'us-east-1',
            'key' => 'golden-key',
            'secret' => 'golden-secret',
        ]);
    }

    private function e19FakeTransports(array $replies): void
    {
        Process::fake(function (PendingProcess $process) use ($replies) {
            $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
            $input = is_string($process->input) ? $process->input : null;
            if ($this->recording) {
                $this->processes[] = ['command' => $command, 'input' => $input, 'uploads' => $this->e19Uploads($command)];
            }

            foreach ($replies as $reply) {
                if (str_contains($command."\n".($input ?? ''), (string) $reply['match'])) {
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
    }

    /**
     * scp deletes its local temporary file after the call, so read it while the process runs.
     *
     * @return array<string, string>
     */
    private function e19Uploads(string $command): array
    {
        if (! preg_match('/(?:^|\s)scp\s/', $command) || ! str_contains($command, ' -- ')) {
            return [];
        }
        $source = GoldenDecoder::shellWords(substr($command, strpos($command, ' -- ') + 4))[0] ?? '';

        return is_file($source) ? [$source => (string) file_get_contents($source)] : [];
    }


}
