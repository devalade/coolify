<?php

/*
 * Writes events.json: the name, channels, and payload that the PHP
 * application broadcasts for each event in app/Events.
 *
 * The Go test go/events/f12_parity_test.go compares each Go event with this
 * file, so the port is checked against Laravel's own broadcast code rather
 * than against a second Go implementation.
 *
 * Run it with the PHP application's autoloader:
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *     php go/events/testdata/f12/gen.php
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
require $autoload;

// The two encrypted payloads need the encrypter the container binds; a random
// key is enough because the fixture records their shape, not their ciphertext.
$container = new Illuminate\Container\Container;
$container->instance('encrypter', new Illuminate\Encryption\Encrypter(random_bytes(32), 'aes-256-cbc'));
Illuminate\Container\Container::setInstance($container);

use App\Events\ApplicationConfigurationChanged;
use App\Events\ApplicationStatusChanged;
use App\Events\ApplicationStopFailed;
use App\Events\BackupCreated;
use App\Events\CloudflareTunnelChanged;
use App\Events\CloudflareTunnelConfigured;
use App\Events\DatabaseImportFinished;
use App\Events\DatabaseProxyStopped;
use App\Events\DatabaseStatusChanged;
use App\Events\DnsRecordConfigurationFinished;
use App\Events\DockerCleanupDone;
use App\Events\FileStorageChanged;
use App\Events\ImageScanUpdated;
use App\Events\ProxyStatusChanged;
use App\Events\ProxyStatusChangedUI;
use App\Events\RestoreJobFinished;
use App\Events\S3RestoreJobFinished;
use App\Events\ScheduledTaskDone;
use App\Events\SentinelRestarted;
use App\Events\SentinelSynchronized;
use App\Events\ServerPackagesUpdateFinished;
use App\Events\ServerPatchCheckFinished;
use App\Events\ServerReachabilityChanged;
use App\Events\ServerValidated;
use App\Events\ServiceChecked;
use App\Events\ServiceStartFinished;
use App\Events\ServiceStatusChanged;
use App\Events\TestEvent;
use App\Events\TransferFinishChanged;
use App\Models\DockerCleanupExecution;
use App\Models\Server;
use Illuminate\Broadcasting\BroadcastEvent;

function f12Server(): Server
{
    $server = new Server;
    $server->uuid = 'srv-uuid';
    $server->team_id = 3;
    $server->id = 9;

    return $server;
}

function f12CleanupExecution(): DockerCleanupExecution
{
    $execution = new DockerCleanupExecution;
    $execution->id = 55;
    $execution->server_id = 9;
    $execution->status = 'done';
    $execution->setRelation('server', f12Server());

    return $execution;
}

/** Reads what BroadcastEvent sends, without queueing or publishing it. */
function f12Broadcast(object $event): array
{
    $eventName = method_exists($event, 'broadcastAs') ? $event->broadcastAs() : get_class($event);
    $channels = array_map(fn ($channel) => $channel->name, $event->broadcastOn());

    $payload = null;
    if ($event instanceof Illuminate\Contracts\Broadcasting\ShouldBroadcast
        || $event instanceof Illuminate\Contracts\Broadcasting\ShouldBroadcastNow) {
        $broadcast = new BroadcastEvent($event);
        $payload = Closure::bind(
            fn ($event) => $this->getPayloadFromEvent($event),
            $broadcast,
            BroadcastEvent::class,
        )($event);
    }

    return ['name' => $eventName, 'channels' => $channels, 'payload' => $payload];
}

$events = [
    new ApplicationConfigurationChanged(1),
    new ApplicationStatusChanged(1),
    new ApplicationStopFailed(1, 'app-uuid', 'The driver failed.'),
    new BackupCreated(1),
    new CloudflareTunnelChanged(['serverId' => 9]),
    new CloudflareTunnelConfigured(1),
    new DatabaseImportFinished(['databaseUuid' => 'db-uuid']),
    new DatabaseProxyStopped(1),
    new DatabaseStatusChanged(42),
    new DnsRecordConfigurationFinished(1, 'application', 'app-uuid', 'example.test', false, 'cloudflare', 'The record exists.', [
        'zone_id' => 4,
        'record_id' => 'rec-1',
        'current' => '1.2.3.4',
        'proposed' => '5.6.7.8',
    ]),
    new DockerCleanupDone(f12CleanupExecution()),
    new FileStorageChanged(1),
    new ImageScanUpdated(1, 'app-uuid', 'scan-uuid'),
    new ImageScanUpdated(1, 'app-uuid', 'scan-uuid', false),
    new ProxyStatusChanged(['server_id' => 9, 'team_id' => 3]),
    new ProxyStatusChangedUI(1, 77),
    new RestoreJobFinished([]),
    new S3RestoreJobFinished([]),
    new ScheduledTaskDone(1),
    new SentinelRestarted(f12Server(), '1.2.3'),
    new SentinelSynchronized(f12Server()),
    new ServerPackagesUpdateFinished(['server_uuid' => 'srv-uuid', 'packages' => []]),
    new ServerPatchCheckFinished(1, 'srv-uuid'),
    new ServerValidated(1, 'srv-uuid'),
    new ServiceChecked(1),
    new ServiceStartFinished(['service_id' => 12, 'team_id' => 3]),
    new ServiceStatusChanged(1),
    new TestEvent(1),
    new TransferFinishChanged(f12Server()),
];

$out = [];
$encrypted = [
    ApplicationStopFailed::class,
    DnsRecordConfigurationFinished::class,
];
foreach ($events as $event) {
    $short = substr(strrchr(get_class($event), '\\'), 1);
    if ($event instanceof Illuminate\Contracts\Broadcasting\ShouldBroadcast
        || $event instanceof Illuminate\Contracts\Broadcasting\ShouldBroadcastNow) {
        $entry = ['go' => $short] + f12Broadcast($event);
        if (in_array(get_class($event), $encrypted, true)) {
            // The ciphertext has a random IV, so the file records the shape.
            $entry['payload']['payload'] = '<encrypted>';
        }
        $out[] = $entry;
    } else {
        $out[] = ['go' => $short, 'name' => null, 'channels' => [], 'payload' => null];
    }
}

$encoded = json_encode(['events' => $out], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
file_put_contents(__DIR__.'/events.json', $encoded);
echo $encoded;
