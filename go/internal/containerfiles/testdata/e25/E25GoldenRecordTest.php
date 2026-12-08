<?php

/**
 * Records the golden fixtures of E-25 (container files, file browser, downloads)
 * from the real PHP services, so the Go port can be held to the same commands
 * and the same results.
 *
 * It is a PHPUnit test class so it runs with the app's testing environment
 * (in-memory SQLite, RefreshDatabase), exactly like tests/Golden. It reads the
 * fixtures in tests/Fixtures/golden/container-files/*.yaml of this worktree,
 * runs each case through App\Services\ContainerFilesystemService, decodes the
 * recorded processes with the shared GoldenDecoder and writes:
 *
 *   go/internal/containerfiles/testdata/e25/recordings.json
 *
 * Run it from the main PHP checkout (the go.mod vendor target of the brief):
 *
 *   cd /Users/macuser/Works/opensource/coollabsio/coolify
 *   vendor/bin/phpunit \
 *     /path/to/worktree/go/internal/containerfiles/testdata/e25/E25GoldenRecordTest.php
 *
 * No PHP code or PHP test in the repository is modified.
 */

use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Services\ContainerFilesystemService;
use App\Services\FileDownloadStorageService;
use Carbon\CarbonImmutable;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenDecoder;
use Tests\Golden\Support\GoldenNormalizer;
use Tests\TestCase;

final class E25GoldenRecordTest extends TestCase
{
    use RefreshDatabase;

    private const SSH_HOST_KEY = 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl';

    /** @var list<array{command: string, input: ?string, uploads: array<string, string>}> */
    private array $processes = [];

    private bool $recording = false;

    private string $case = '';

    public function test_it_records_every_container_files_fixture(): void
    {
        $root = dirname(__DIR__, 5);
        $directory = $root.'/tests/Fixtures/golden/container-files';
        $recordings = [];

        $files = glob($directory.'/*.yaml');
        sort($files);
        $this->assertNotEmpty($files, 'no fixtures found in '.$directory);

        foreach ($files as $file) {
            $base = Yaml::parseFile($file);
            $variants = $base['variants'] ?? [];
            unset($base['variants']);

            $cases = [basename($file, '.yaml') => $base];
            foreach ($variants as $name => $overrides) {
                $cases[basename($file, '.yaml').'-'.$name] = $this->merge($base, $overrides);
            }

            foreach ($cases as $name => $fixture) {
                $this->case = $name;
                $recordings[$name] = $this->record($fixture);
            }
        }

        $path = __DIR__.'/recordings.json';
        file_put_contents($path, json_encode($recordings, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
        $this->assertFileExists($path);
    }

    /**
     * The fixture merge of the harness: maps merge by key, other values replace.
     */
    private function merge(array $base, array $overrides): array
    {
        foreach ($overrides as $key => $value) {
            if (is_array($value) && isset($base[$key]) && is_array($base[$key]) && ! array_is_list($value)) {
                $base[$key] = $this->merge($base[$key], $value);
            } else {
                $base[$key] = $value;
            }
        }

        return $base;
    }

    /**
     * @return array<string, mixed>
     */
    private function record(array $fixture): array
    {
        $this->processes = [];
        $this->fakeTransports($fixture['server_replies'] ?? []);

        config([
            'constants.coolify.version' => $fixture['versions']['coolify'] ?? '4.0.0-golden',
            'constants.coolify.helper_version' => $fixture['versions']['helper'] ?? '1.0.0-golden',
            'constants.ssh.mux_enabled' => false,
        ]);
        $this->travelTo(CarbonImmutable::parse($fixture['now']));

        $server = $this->createServer($fixture);
        $service = new ContainerFilesystemService($server, $fixture['container'] ?? 'app-abc', (bool) ($fixture['use_helper'] ?? false));

        $result = null;
        $error = null;
        $this->recording = true;
        try {
            $result = $this->runOperation($service, $fixture);
        } catch (Throwable $exception) {
            $error = class_basename($exception).': '.$exception->getMessage();
        }
        $this->recording = false;

        $transcript = GoldenNormalizer::normalize(
            GoldenDecoder::decode($this->processes, [$server->ip => $server->name]),
            [],
        );

        $download = new ContainerFilesystemService($server, $fixture['container'] ?? 'app-abc', false);
        $downloadHelper = new ContainerFilesystemService($server, $fixture['container'] ?? 'app-abc', true);
        $safely = function (callable $build) {
            try {
                return $build();
            } catch (Throwable) {
                return null;
            }
        };

        $commands = [
            'download_dir' => $safely(fn () => $download->buildDownloadCommand('/var/www/html', true)),
            'download_file' => $safely(fn () => $download->buildDownloadCommand('/var/www/html/index.php', false)),
            'download_helper_dir' => $safely(fn () => $downloadHelper->buildDownloadCommand('/var/www/html', true)),
            'download_helper_file' => $safely(fn () => $downloadHelper->buildDownloadCommand('/var/www/html/index.php', false)),
            'host_file_size' => FileDownloadStorageService::buildHostFileSizeCommand('/data/coolify/backups/db.dump'),
            'host_file_upload' => FileDownloadStorageService::buildHostFileUploadCommand(
                '/data/coolify/backups/db.dump',
                'https://downloads.example.com/bucket/key?X-Amz-Signature=deadbeef',
                ['Content-Type' => 'application/octet-stream'],
            ),
            'curl_headers' => FileDownloadStorageService::curlHeaderArgs(['Content-Type' => 'application/octet-stream', 'Content-Disposition' => 'attachment; filename="db.dump"']),
            'content_disposition' => FileDownloadStorageService::contentDisposition('héllo wörld.tar.gz'),
            'content_disposition_fallback' => FileDownloadStorageService::contentDisposition('---'),
        ];

        return [
            'operation' => $fixture['operation'],
            'calls' => $transcript['calls'],
            'files' => (object) $transcript['files'],
            'http' => [],
            'error' => $error,
            'result' => $result,
            'commands' => $commands,
            'parsers' => [
                'legacy_five_fields' => $service->parseListing("dir\t4096\t1735785000\t755\tassets\nfile\t12\t1735785001\t644\tindex.php\n"),
                'legacy_four_fields' => $service->parseListing("directory\t4096\t1735785000\tassets\nregular file\t12\t1735785001\tindex.php\n"),
                'odd_rows' => $service->parseListing("\n.\t4096\t1\t755\t.\n..\t4096\t1\t755\t..\none field\ntwo\tfields\n./nested/file.txt\t5\t7\t600\troot\troot\t./ignored-dir\n"),
                'process_status' => $service->parseProcessStatus("Name:\tphp\nUid:\t33\t33\t33\t33\nGid:\t33\t33\t33\t33\nGroups:\t33 82 0\nCapPrm:\t00000000a80425fb\n"),
                'process_status_invalid' => (function () use ($service) {
                    try {
                        $service->parseProcessStatus("Name:\tphp\nUid:\tx\n");

                        return null;
                    } catch (Throwable $exception) {
                        return class_basename($exception).': '.$exception->getMessage();
                    }
                })(),
            ],
        ];
    }

    private function runOperation(ContainerFilesystemService $service, array $fixture): mixed
    {
        $path = (string) ($fixture['path'] ?? '/var/www/html');

        return match ($fixture['operation']) {
            'container.files.list' => array_map(fn ($entry) => [
                'name' => $entry->name,
                'type' => $entry->type,
                'size' => $entry->size,
                'mtime' => $entry->mtime,
                'perms' => $entry->perms,
                'owner' => $entry->owner,
                'group' => $entry->group,
            ], $service->list($path)),
            'container.files.read' => $service->read($path),
            'container.files.write' => $service->write($path, (string) ($fixture['content'] ?? '')),
            'container.files.mkdir' => $service->makeDirectory($path),
            'container.files.create' => $service->createFile($path),
            'container.files.chmod' => $service->chmod($path, (string) ($fixture['mode'] ?? '644')),
            'container.files.rename' => $service->rename($path, (string) ($fixture['to'] ?? $path.'.new')),
            'container.files.delete' => $service->delete($path),
            'container.files.default-root' => $service->defaultRoot(),
            'container.files.download-info' => $service->downloadInfo($path),
            'container.files.upload-to-s3' => $service->uploadToS3(
                $path,
                (bool) ($fixture['is_dir'] ?? true),
                (string) ($fixture['url'] ?? 'https://downloads.example.com/key'),
                $fixture['headers'] ?? [],
            ),
            default => throw new InvalidArgumentException('unknown operation '.$fixture['operation']),
        };
    }

    private function fakeTransports(array $replies): void
    {
        Process::fake(function (PendingProcess $process) use ($replies) {
            $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
            $input = is_string($process->input) ? $process->input : null;
            if (! $this->recording) {
                return Process::result();
            }
            $this->processes[] = ['command' => $command, 'input' => $input, 'uploads' => []];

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
    }

    private function createServer(array $fixture): Server
    {
        $values = $fixture['server'];
        InstanceSettings::query()->firstOrCreate(['id' => 0], ['helper_version' => '1.0.0-golden']);
        DB::table('instance_settings')->where('id', 0)->update(['helper_version' => '1.0.0-golden', 'docker_registry_url' => 'docker.io']);

        $team = Team::forceCreate(['name' => ($fixture['team']['name'] ?? 'Golden Team').' '.$this->case, 'personal_team' => false]);
        $key = PrivateKey::factory()->create(['team_id' => $team->id]);

        $server = new Server;
        $server->forceFill([
            'uuid' => $values['uuid'].'-'.$this->case,
            'name' => $values['name'],
            'ip' => $values['ip'],
            'user' => $values['user'] ?? 'root',
            'port' => $values['port'] ?? 22,
            'team_id' => $team->id,
            'private_key_id' => $key->id,
        ])->save();
        $server->proxy->set('type', $values['proxy'] ?? 'TRAEFIK');
        $server->save();
        $server->settings->forceFill([
            'is_reachable' => true,
            'is_usable' => true,
            'ssh_host_key' => self::SSH_HOST_KEY,
        ])->saveQuietly();

        return $server;
    }
}
