<?php

/**
 * Generates cases.json from the PHP proxy actions.
 *
 * Run from the repository root:
 *
 *   php go/internal/proxy/testdata/e14/gen_cases.php
 *
 * Every expected value (a decision, an error message or a recorded shell script) comes from
 * the PHP implementation; the Go test only replays the inputs.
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
\Illuminate\Support\Carbon::setTestNow(\Carbon\CarbonImmutable::parse('2026-01-01T00:00:00Z'));

require __DIR__.'/../../../../../tests/Golden/Support/GoldenDecoder.php';

use App\Actions\Proxy\CheckProxy;
use App\Actions\Proxy\DeleteTraefikAcmeBackup;
use App\Actions\Proxy\ListTraefikAcmeBackups;
use App\Actions\Proxy\RestoreTraefikAcmeBackup;
use App\Actions\Proxy\SaveProxyConfiguration;
use App\Actions\Proxy\SaveTraefikAcmeFile;
use App\Jobs\CheckTraefikVersionForServerJob;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Tests\Golden\Support\GoldenDecoder;

Artisan::call('migrate', ['--force' => true]);

$cases = [
    'check' => [],
    'port_scripts' => [],
    'save' => [],
    'version' => [],
    'acme' => [],
];

$processes = [];
$recording = false;

$fake = function (array $replies) use (&$processes, &$recording) {
    Process::fake(function ($process) use (&$processes, &$recording, $replies) {
        $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
        $input = is_string($process->input) ? $process->input : null;
        if (! $recording) {
            return Process::result();
        }
        $processes[] = ['command' => $command, 'input' => $input, 'uploads' => recordUploads($command)];

        foreach ($replies as $reply) {
            if (str_contains($command."\n".$input, $reply['match'])) {
                return Process::result(output: $reply['stdout'] ?? '', errorOutput: $reply['stderr'] ?? '', exitCode: $reply['exit_code'] ?? 0);
            }
        }

        return Process::result();
    });
};

$baseConfig = <<<'YAML'
services:
    traefik:
        container_name: coolify-proxy
        image: 'traefik:v3.8'
        ports:
            - '80:80'
YAML;

$noPortsConfig = <<<'YAML'
services:
    traefik:
        container_name: coolify-proxy
        image: 'traefik:v3.8'
YAML;

$variablePortsConfig = <<<'YAML'
services:
    traefik:
        container_name: coolify-proxy
        image: 'traefik:v3.8'
        ports:
            - '${HTTP_PORT}:80'
YAML;

$specificHostConfig = <<<'YAML'
services:
    traefik:
        container_name: coolify-proxy
        image: 'traefik:v3.8'
        ports:
            - '100.64.0.1:443:443'
YAML;

function e14Server(array $options = []): Server
{
    $server = new Server;
    $server->forceFill([
        'uuid' => $options['uuid'] ?? 'goldenserver000000000009',
        'name' => $options['name'] ?? 'golden-server',
        'ip' => $options['ip'] ?? '10.0.0.1',
        'user' => 'root',
        'port' => 22,
        'team_id' => $options['team_id'],
        'private_key_id' => $options['private_key_id'],
    ])->save();
    $server->proxy = ['type' => $options['proxy'] ?? 'TRAEFIK', 'status' => $options['status'] ?? 'exited', 'force_stop' => $options['force_stop'] ?? false];
    if (isset($options['configuration'])) {
        $server->proxy->last_saved_proxy_configuration = $options['configuration'];
    }
    if (isset($options['outdated'])) {
        $server->traefik_outdated_info = $options['outdated'];
    }
    $server->save();
    $server->settings->forceFill([
        'is_reachable' => $options['functional'] ?? true,
        'is_usable' => $options['functional'] ?? true,
        'force_disabled' => false,
        'ssh_host_key' => 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl',
        'server_role' => $options['role'] ?? 'both',
        'is_swarm_manager' => $options['swarm'] ?? false,
        'is_cloudflare_tunnel' => $options['cloudflare'] ?? false,
        'docker_version' => '27.0.1',
    ])->saveQuietly();

    return $server->fresh();
}

function e14Transaction(callable $run)
{
    DB::beginTransaction();
    try {
        return $run();
    } finally {
        DB::rollBack();
        Server::flushIdentityMap();
    }
}

function e14DecodedCalls(array $processes): array
{
    $transcript = GoldenDecoder::decode($processes, ['10.0.0.1' => 'golden-server']);

    return $transcript['calls'];
}

function recordUploads(string $command): array
{
    if (! preg_match('/(?:^|\s)scp\s/', $command) || ! str_contains($command, ' -- ')) {
        return [];
    }
    $source = GoldenDecoder::shellWords(substr($command, strpos($command, ' -- ') + 4))[0] ?? '';

    return is_file($source) ? [$source => (string) file_get_contents($source)] : [];
}

function e14CreateTeam(): array
{
    InstanceSettings::forceCreate(['id' => 0, 'helper_version' => '1.0.0-golden']);
    $team = Team::forceCreate(['name' => 'Golden Team', 'personal_team' => false]);

    return [$team, PrivateKey::factory()->create(['team_id' => $team->id])];
}

// --- CheckProxy decisions and the port check script -----------------------------------------
$checkCases = [
    ['name' => 'not-functional', 'functional' => false, 'want' => false],
    ['name' => 'build-server', 'role' => 'build', 'want' => false],
    ['name' => 'none-not-ui', 'proxy' => 'NONE', 'want' => false],
    ['name' => 'none-ui', 'proxy' => 'NONE', 'from_ui' => true, 'want' => false, 'error' => 'Proxy should not run. You selected the Custom Proxy.'],
    ['name' => 'running', 'status' => 'running', 'configuration' => $baseConfig, 'want' => false],
    ['name' => 'cloudflare', 'cloudflare' => true, 'configuration' => $baseConfig, 'want' => false],
    ['name' => 'swarm-running', 'swarm' => true, 'status' => 'running', 'want' => false],
    ['name' => 'swarm-exited', 'swarm' => true, 'status' => 'exited', 'want' => true],
    ['name' => 'no-ports', 'configuration' => $noPortsConfig, 'want' => false],
    ['name' => 'variable-ports', 'configuration' => $variablePortsConfig, 'publishes_only_unchecked' => true, 'want' => true],
    ['name' => 'port-free', 'configuration' => $baseConfig, 'host_addresses_by_port' => ['80' => null], 'conflicts' => ['80' => false], 'replies' => [['match' => 'ss -Htuln', 'stdout' => 'port_free']], 'want' => true],
    ['name' => 'port-conflict', 'configuration' => $baseConfig, 'host_addresses_by_port' => ['80' => null], 'conflicts' => ['80' => true], 'replies' => [['match' => 'ss -Htuln', 'stdout' => 'port_conflict|0.0.0.0:80']], 'want' => false],
    ['name' => 'port-conflict-ui', 'configuration' => $baseConfig, 'host_addresses_by_port' => ['80' => null], 'conflicts' => ['80' => true], 'from_ui' => true, 'replies' => [['match' => 'ss -Htuln', 'stdout' => 'port_conflict|0.0.0.0:80']], 'want' => false, 'error' => "Port 80 is in use.<br>You must stop the process using this port.<br><br>Docs: <a target='_blank' class='dark:text-white hover:underline' href='https://coolify.io/docs'>https://coolify.io/docs</a><br>Discord: <a target='_blank' class='dark:text-white hover:underline' href='https://coolify.io/discord'>https://coolify.io/discord</a>"],
    ['name' => 'port-specific-host', 'configuration' => $specificHostConfig, 'host_addresses_by_port' => ['443' => ['100.64.0.1']], 'conflicts' => ['443' => false], 'replies' => [['match' => 'ss -Htuln', 'stdout' => 'port_free']], 'want' => true],
];

foreach ($checkCases as $case) {
    $cases['check'][] = e14Transaction(function () use ($case, $fake, &$processes, &$recording) {
        [$team, $key] = e14CreateTeam();
        $server = e14Server([
            'team_id' => $team->id,
            'private_key_id' => $key->id,
            'proxy' => $case['proxy'] ?? 'TRAEFIK',
            'status' => $case['status'] ?? 'exited',
            'functional' => $case['functional'] ?? true,
            'role' => $case['role'] ?? 'both',
            'swarm' => $case['swarm'] ?? false,
            'cloudflare' => $case['cloudflare'] ?? false,
            'configuration' => $case['configuration'] ?? null,
        ]);
        $replies = $case['replies'] ?? [];
        $replies[] = ['match' => 'docker inspect', 'stdout' => ($case['status'] ?? 'exited') === 'running' ? '{"State":{"Status":"running"}}' : '{"State":{"Status":"exited"}}'];
        $replies[] = ['match' => 'docker service ls', 'stdout' => ($case['status'] ?? 'exited') === 'running' ? '{"Replicas":"1/1"}' : '{"Replicas":"0/1"}'];
        $fake($replies);
        $processes = [];
        $recording = true;
        $want = false;
        $error = null;
        try {
            $want = CheckProxy::run($server, fromUI: $case['from_ui'] ?? false);
        } catch (Throwable $e) {
            $error = $e->getMessage();
        }
        $recording = false;
        $calls = e14DecodedCalls($processes);
        $scripts = [];
        foreach ($calls as $call) {
            if (($call['via'] ?? '') === 'batch' && str_contains($call['script'] ?? '', 'CONTAINER_ID')) {
                $scripts[] = $call['script'];
            }
        }

        return [
            'name' => $case['name'],
            'functional' => $case['functional'] ?? true,
            'build_server' => ($case['role'] ?? 'both') === 'build',
            'proxy_type' => $case['proxy'] ?? 'TRAEFIK',
            'force_stop' => $case['force_stop'] ?? false,
            'from_ui' => $case['from_ui'] ?? false,
            'swarm' => $case['swarm'] ?? false,
            'cloudflare' => $case['cloudflare'] ?? false,
            'status' => $case['status'] ?? 'exited',
            'host_addresses_by_port' => (object) ($case['host_addresses_by_port'] ?? []),
            'publishes_only_unchecked' => $case['publishes_only_unchecked'] ?? false,
            'conflicts' => (object) ($case['conflicts'] ?? []),
            'want' => $want,
            'error' => $error,
            'port_scripts' => $scripts,
        ];
    });
}

// --- SaveProxyConfiguration validation and commands -----------------------------------------
$saveCases = [
    ['name' => 'valid', 'configuration' => $baseConfig, 'want_error' => null],
    ['name' => 'caddy', 'proxy' => 'CADDY', 'configuration' => "services:\n    caddy:\n        container_name: coolify-proxy\n        image: 'lucaslorentz/caddy-docker-proxy:2.13-alpine'\n", 'want_error' => null],
    ['name' => 'invalid-ports', 'configuration' => "services:\n    traefik:\n        container_name: coolify-proxy\n        ports:\n            - 'not-a-port'\n", 'want_error' => 'Proxy ports must use Docker Compose port syntax with ports from 1 through 65535.'],
    ['name' => 'invalid-container', 'configuration' => "services:\n    traefik:\n        container_name: another-proxy\n        ports:\n            - '80:80'\n", 'want_error' => 'The traefik container_name must be coolify-proxy. Coolify uses this name to manage the proxy.'],
    ['name' => 'tagged-container', 'configuration' => "services:\n    traefik:\n        container_name: !reset coolify-proxy\n        ports:\n            - '80:80'\n", 'want_error' => null],
    ['name' => 'swarm-skips-container-name', 'swarm' => true, 'configuration' => "services:\n    traefik:\n        container_name: another-proxy\n        ports:\n            - '80:80'\n", 'want_error' => null],
];

foreach ($saveCases as $case) {
    $cases['save'][] = e14Transaction(function () use ($case, $fake, &$processes, &$recording) {
        [$team, $key] = e14CreateTeam();
        $server = e14Server([
            'team_id' => $team->id,
            'private_key_id' => $key->id,
            'proxy' => $case['proxy'] ?? 'TRAEFIK',
            'swarm' => $case['swarm'] ?? false,
        ]);
        $fake([]);
        $processes = [];
        $recording = true;
        $error = null;
        try {
            SaveProxyConfiguration::run($server, $case['configuration']);
        } catch (Throwable $e) {
            $error = $e->getMessage();
        }
        $recording = false;
        $scripts = [];
        foreach ($processes as $process) {
            if (is_string($process['input'])) {
                $scripts[] = rtrim($process['input'], "\n");
            }
        }

        return [
            'name' => $case['name'],
            'configuration' => $case['configuration'],
            'proxy' => $case['proxy'] ?? 'TRAEFIK',
            'swarm' => $case['swarm'] ?? false,
            'error' => $error,
            'scripts' => $scripts,
        ];
    });
}

// --- CheckTraefikVersionForServerJob --------------------------------------------------------
$versionCases = [
    ['name' => 'patch-update', 'current' => '3.6.0', 'image' => 'traefik:v3.6', 'versions' => ['v3.6' => '3.6.2']],
    ['name' => 'up-to-date', 'current' => '3.6.2', 'image' => 'traefik:v3.6', 'versions' => ['v3.6' => '3.6.2']],
    ['name' => 'minor-upgrade', 'current' => '3.6.0', 'image' => 'traefik:v3.6', 'versions' => ['v3.6' => '3.6.2', 'v3.7' => '3.7.1']],
    ['name' => 'latest-tag', 'current' => '3.6.0', 'image' => 'traefik:latest', 'versions' => ['v3.6' => '3.6.2']],
    ['name' => 'no-version', 'current' => '', 'image' => '', 'versions' => ['v3.6' => '3.6.2']],
    ['name' => 'unparsed-version', 'current' => '3.6', 'image' => 'traefik:v3.6', 'versions' => ['v3.6' => '3.6.2']],
    ['name' => 'unknown-branch-newer', 'current' => '3.4.0', 'image' => 'traefik:v3.4', 'versions' => ['v3.6' => '3.6.2']],
    ['name' => 'unknown-branch-no-newer', 'current' => '3.9.0', 'image' => 'traefik:v3.9', 'versions' => ['v3.6' => '3.6.2']],
    ['name' => 'notified-patch', 'current' => '3.6.0', 'image' => 'traefik:v3.6', 'versions' => ['v3.6' => '3.6.2'], 'previous' => ['type' => 'patch_update', 'latest' => '3.6.2']],
    ['name' => 'notified-minor', 'current' => '3.6.0', 'image' => 'traefik:v3.6', 'versions' => ['v3.6' => '3.6.2', 'v3.7' => '3.7.1'], 'previous' => ['type' => 'minor_upgrade', 'upgrade_target' => 'v3.7']],
    ['name' => 'oci-fallback', 'current' => '', 'label' => 'v3.6.0', 'image' => 'traefik:v3.6', 'versions' => ['v3.6' => '3.6.2']],
];

foreach ($versionCases as $case) {
    $cases['version'][] = e14Transaction(function () use ($case, $fake, &$processes, &$recording) {
        [$team, $key] = e14CreateTeam();
        $server = e14Server([
            'team_id' => $team->id,
            'private_key_id' => $key->id,
            'status' => 'running',
            'outdated' => $case['previous'] ?? null,
        ]);
        Notification::fake();
        Queue::fake();
        $email = $team->emailNotificationSettings()->firstOrCreate([]);
        $email->forceFill(['use_instance_email_settings' => true, 'traefik_outdated_email_notifications' => true])->save();
        $replies = [];
        if ($case['current'] !== '') {
            $replies[] = ['match' => 'traefik version', 'stdout' => $case['current']];
        }
        if (isset($case['label'])) {
            $replies[] = ['match' => 'org.opencontainers.image.version', 'stdout' => $case['label']];
        }
        $replies[] = ['match' => 'docker inspect coolify-proxy --format', 'stdout' => $case['image']];
        $fake($replies);
        $processes = [];
        $recording = true;
        (new CheckTraefikVersionForServerJob($server, $case['versions']))->handle();
        $recording = false;
        $server->refresh();

        return [
            'name' => $case['name'],
            'current_version' => (string) $server->detected_traefik_version,
            'image_tag' => $case['image'],
            'versions' => $case['versions'],
            'previous' => $case['previous'] ?? null,
            'detected' => $server->detected_traefik_version,
            'outdated' => $server->traefik_outdated_info,
            'notified' => count(Notification::sentNotifications()) > 0,
        ];
    });
}

// --- GetProxyConfiguration: stored type, backfill and regeneration ---------------------------
$cases['configuration'] = e14Transaction(function () use ($baseConfig, $fake, &$processes, &$recording) {
    [$team, $key] = e14CreateTeam();
    $caddyConfig = "services:\n    caddy:\n        container_name: coolify-proxy\n        image: 'lucaslorentz/caddy-docker-proxy:2.13-alpine'\n";
    $counter = 0;

    $matchDefs = [
        ['proxy' => 'TRAEFIK', 'configuration' => $baseConfig],
        ['proxy' => 'CADDY', 'configuration' => $baseConfig],
        ['proxy' => 'CADDY', 'configuration' => $caddyConfig],
        ['proxy' => 'NGINX', 'configuration' => $baseConfig],
        ['proxy' => 'CUSTOM', 'configuration' => $baseConfig],
        ['proxy' => 'TRAEFIK', 'configuration' => 'services: [unclosed'],
    ];
    $matches = [];
    foreach ($matchDefs as $def) {
        $counter++;
        $server = e14Server([
            'uuid' => sprintf('goldenserver0000000001%02d', $counter),
            'team_id' => $team->id,
            'private_key_id' => $key->id,
            'proxy' => $def['proxy'],
            'configuration' => $def['configuration'],
        ]);
        $fake([]);
        $processes = [];
        $recording = true;
        try {
            $returned = \App\Actions\Proxy\GetProxyConfiguration::run($server);
            $error = null;
        } catch (Throwable $e) {
            $returned = null;
            $error = $e->getMessage();
        }
        $recording = false;
        $matches[] = [
            'name' => $def['proxy'].'-'.($returned === $def['configuration'] ? 'match' : 'mismatch'),
            'proxy_type' => $def['proxy'],
            'configuration' => $def['configuration'],
            'returned' => $returned,
            'want' => $returned === $def['configuration'],
            'error' => $error,
        ];
    }

    // Backfill: a server without a stored configuration reads the file from disk first.
    $counter++;
    $server = e14Server([
        'uuid' => sprintf('goldenserver0000000001%02d', $counter),
        'team_id' => $team->id,
        'private_key_id' => $key->id,
        'proxy' => 'TRAEFIK',
    ]);
    $fake([]);
    $processes = [];
    $recording = true;
    $returned = \App\Actions\Proxy\GetProxyConfiguration::run($server);
    $recording = false;
    $backfillScript = null;
    foreach (e14DecodedCalls($processes) as $call) {
        if (($call['via'] ?? '') === 'batch' && str_contains($call['script'] ?? '', 'stat -c %s')) {
            $backfillScript = $call['script'];
            break;
        }
    }

    // Too large: the read reports the marker instead of the file.
    $counter++;
    $server = e14Server([
        'uuid' => sprintf('goldenserver0000000001%02d', $counter),
        'team_id' => $team->id,
        'private_key_id' => $key->id,
        'proxy' => 'TRAEFIK',
    ]);
    $fake([['match' => 'head -c', 'stdout' => '__COOLIFY_PROXY_CONFIG_TOO_LARGE__']]);
    $processes = [];
    $recording = true;
    $tooLarge = null;
    try {
        \App\Actions\Proxy\GetProxyConfiguration::run($server);
    } catch (Throwable $e) {
        $tooLarge = $e->getMessage();
    }
    $recording = false;

    // Regenerate: force a new configuration and keep the flags the user added.
    $counter++;
    $custom = "services:\n    traefik:\n        container_name: coolify-proxy\n        image: 'traefik:v3.8'\n        ports:\n            - '80:80'\n        command:\n            - '--ping=true'\n            - '--experimental.plugins.coolify=true'\n";
    $server = e14Server([
        'uuid' => sprintf('goldenserver0000000001%02d', $counter),
        'team_id' => $team->id,
        'private_key_id' => $key->id,
        'proxy' => 'TRAEFIK',
        'configuration' => $custom,
    ]);
    $fake([]);
    $processes = [];
    $recording = true;
    $regenerated = \App\Actions\Proxy\GetProxyConfiguration::run($server, forceRegenerate: true);
    $recording = false;

    return [
        'matches' => $matches,
        'backfill_stored' => $returned,
        'backfill_script' => $backfillScript,
        'backfill_proxy_path' => $server->proxyPath(),
        'too_large_error' => $tooLarge,
        'regenerate_existing' => $custom,
        'regenerate_want' => $regenerated,
    ];
});

// --- ACME backups, restore, save and delete -------------------------------------------------
$cases['acme'] = e14Transaction(function () use ($baseConfig, $fake, &$processes, &$recording) {
    [$team, $key] = e14CreateTeam();
    $server = e14Server(['team_id' => $team->id, 'private_key_id' => $key->id, 'configuration' => $baseConfig]);
    \Illuminate\Support\Carbon::setTestNow(\Carbon\CarbonImmutable::parse('2026-01-01T00:00:00Z'));

    $listOutput = "acme.json.backup-20260101T000000Z-00000000 1234\nacme.json.backup-20251231T235959Z-ffffffff 42\nnot-a-backup 5\n";
    $fake([['match' => 'acme.json.backup-*', 'stdout' => $listOutput]]);
    $processes = [];
    $recording = true;
    $backups = ListTraefikAcmeBackups::run($server);
    $recording = false;

    $backupScript = ListTraefikAcmeBackups::backupCommands($server);
    $prune = ListTraefikAcmeBackups::pruneCommands($server);

    $fake([['match' => 'acme.json.backup-*', 'stdout' => $listOutput]]);
    $processes = [];
    $recording = true;
    RestoreTraefikAcmeBackup::run($server, 'acme.json.backup-20251231T235959Z-ffffffff');
    $recording = false;
    $restoreCalls = array_map(fn (array $call) => $call['script'] ?? '', e14DecodedCalls($processes));

    $fake([]);
    $processes = [];
    $recording = true;
    SaveTraefikAcmeFile::run($server, "{\"resolver\":{}}");
    $recording = false;
    $saveCalls = e14DecodedCalls($processes);

    $fake([['match' => 'acme.json.backup-*', 'stdout' => $listOutput]]);
    $processes = [];
    $recording = true;
    DeleteTraefikAcmeBackup::run($server, 'acme.json.backup-20251231T235959Z-ffffffff');
    $recording = false;
    $deleteCalls = array_map(fn (array $call) => $call['script'] ?? '', e14DecodedCalls($processes));

    $invalid = null;
    try {
        ListTraefikAcmeBackups::resolve($server, 'acme.json.backup-20250101T000000Z-aaaaaaaa');
    } catch (Throwable $e) {
        $invalid = $e->getMessage();
    }

    return [
        'list_output' => $listOutput,
        'list' => $backups,
        'backup_script' => $backupScript['script'],
        'backup_temporary_path' => $backupScript['temporary_path'],
        'prune' => $prune,
        'restore_calls' => $restoreCalls,
        'save_calls' => $saveCalls,
        'delete_calls' => $deleteCalls,
        'invalid_error' => $invalid,
    ];
});

file_put_contents(__DIR__.'/cases.json', json_encode($cases, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
echo "wrote cases.json\n";
