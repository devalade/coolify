<?php

/**
 * Builds the M-11 model rows (scheduled tasks, their executions, the scheduler
 * state and deliveries, and Docker cleanup executions) with the real PHP
 * models and their casts. The Go test inserts the raw attributes, reads them
 * through its models, updates them, creates rows through Go, and asks
 * verify_rows.php to read all of it back.
 *
 * Usage:
 *   php generate_rows.php /path/to/vendor/autoload.php > php_rows.json
 */

declare(strict_types=1);

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}

$appKey = 'base64:'.base64_encode(random_bytes(32));
putenv('APP_KEY='.$appKey);
$_ENV['APP_KEY'] = $appKey;
$_SERVER['APP_KEY'] = $appKey;
$_ENV['APP_ENV'] = $_SERVER['APP_ENV'] = 'testing';
$_ENV['APP_URL'] = $_SERVER['APP_URL'] = 'https://coolify.example.com';

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\Application;
use App\Models\DockerCleanupExecution;
use App\Models\Environment;
use App\Models\NotificationThrottle;
use App\Models\Project;
use App\Models\ScheduledJobDelivery;
use App\Models\ScheduledJobState;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;

$newer = '2026-12-07 06:00:00';
$middle = '2026-12-06 06:00:00';
$older = '2026-12-05 06:00:00';

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'personal_team' => true,
    'created_at' => $older,
    'updated_at' => $older,
]);

$project = new Project;
$project->forceFill([
    'id' => 21,
    'uuid' => 'projectpublicid000021',
    'name' => 'Storefront',
    'team_id' => 9,
    'created_at' => $older,
    'updated_at' => $older,
]);

$environment = new Environment;
$environment->forceFill([
    'id' => 31,
    'uuid' => 'environmentpublicid00031',
    'name' => 'production',
    'project_id' => 21,
    'created_at' => $older,
    'updated_at' => $older,
]);

$server = new Server;
$server->forceFill([
    'id' => 12,
    'uuid' => 'serverpublicid00000012',
    'name' => 'Primary',
    'ip' => '10.0.0.5',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 0,
    'proxy' => ['type' => 'TRAEFIK'],
    'created_at' => $older,
    'updated_at' => $older,
    'sentinel_updated_at' => $older,
]);

$destination = new StandaloneDocker;
$destination->forceFill([
    'id' => 21,
    'uuid' => 'destinationpublicid00021',
    'name' => 'coolify',
    'network' => 'coolify',
    'server_id' => 12,
    'created_at' => $older,
    'updated_at' => $older,
]);

$application = new Application;
$application->setRelation('additional_servers', collect());
$application->forceFill([
    'id' => 101,
    'uuid' => 'applicationpublicid0101',
    'name' => 'Worker',
    'git_repository' => 'acme/worker',
    'git_branch' => 'main',
    'git_commit_sha' => 'HEAD',
    'build_pack' => 'nixpacks',
    'status' => 'running:healthy',
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 21,
    'environment_id' => 31,
    'created_at' => $older,
    'updated_at' => $older,
    'last_online_at' => $older,
]);

$service = new Service;
$service->forceFill([
    'id' => 151,
    'uuid' => 'servicepublicid000151',
    'name' => 'Worker stack',
    'environment_id' => 31,
    'server_id' => 12,
    'destination_type' => 'App\\Models\\StandaloneDocker',
    'destination_id' => 21,
    'docker_compose_raw' => "services:\n  worker:\n    image: alpine",
    'created_at' => $older,
    'updated_at' => $older,
]);

$applicationTask = new ScheduledTask;
$applicationTask->forceFill([
    'id' => 601,
    'uuid' => 'scheduledtaskpublic0601',
    'enabled' => true,
    'name' => 'Nightly report',
    'command' => 'php artisan report:nightly',
    'frequency' => '0 3 * * *',
    'container' => 'app',
    'timeout' => 300,
    'use_shell' => true,
    'team_id' => 9,
    'application_id' => 101,
    'consecutive_failures' => 3,
    'failing_since' => $middle,
    'disabled_reason' => null,
    'created_at' => $middle,
    'updated_at' => $middle,
]);

$serviceTask = new ScheduledTask;
$serviceTask->forceFill([
    'id' => 602,
    'uuid' => 'scheduledtaskpublic0602',
    'enabled' => true,
    'name' => 'Worker ping',
    'command' => 'php artisan worker:ping --arg="a b"',
    'frequency' => '*/5 * * * *',
    'container' => null,
    'timeout' => 60,
    'use_shell' => false,
    'team_id' => 9,
    'service_id' => 151,
    'consecutive_failures' => 9,
    'failing_since' => '2026-12-01 00:00:00',
    'disabled_reason' => null,
    'created_at' => $older,
    'updated_at' => $older,
]);

$disabledTask = new ScheduledTask;
$disabledTask->forceFill([
    'id' => 603,
    'uuid' => 'scheduledtaskpublic0603',
    'enabled' => false,
    'name' => 'Broken backup',
    'command' => 'backup --all',
    'frequency' => '*/10 * * * *',
    'container' => 'worker',
    'timeout' => 120,
    'use_shell' => true,
    'team_id' => 9,
    'application_id' => 101,
    'consecutive_failures' => 5,
    'failing_since' => '2026-12-04 05:06:07',
    'disabled_reason' => 'Disabled automatically after 10 failed runs in a row since 2026-12-04 05:06:07 UTC.',
    'created_at' => $newer,
    'updated_at' => $newer,
]);

$executions = [
    701 => (new ScheduledTaskExecution)->forceFill([
        'id' => 701,
        'uuid' => 'scheduledexecutionpublic0701',
        'status' => 'success',
        'message' => 'report sent',
        'scheduled_task_id' => 601,
        'retry_count' => 1,
        'duration' => 12.5,
        'error_details' => null,
        'started_at' => $middle,
        'finished_at' => $middle,
        'created_at' => $middle,
        'updated_at' => $middle,
    ]),
    702 => (new ScheduledTaskExecution)->forceFill([
        'id' => 702,
        'uuid' => 'scheduledexecutionpublic0702',
        'status' => 'failed',
        'message' => 'boom',
        'scheduled_task_id' => 601,
        'retry_count' => 2,
        'duration' => null,
        'error_details' => 'exit status 1',
        'worker_host' => 'old-worker',
        'created_at' => $newer,
        'updated_at' => $newer,
    ]),
    703 => (new ScheduledTaskExecution)->forceFill([
        'id' => 703,
        'uuid' => 'scheduledexecutionpublic0703',
        'status' => 'skipped',
        'message' => null,
        'scheduled_task_id' => 601,
        'retry_count' => 0,
        'created_at' => $older,
        'updated_at' => $older,
    ]),
    704 => (new ScheduledTaskExecution)->forceFill([
        'id' => 704,
        'uuid' => 'scheduledexecutionpublic0704',
        'status' => 'running',
        'scheduled_task_id' => 602,
        'retry_count' => 0,
        'started_at' => $newer,
        'worker_host' => 'old-worker',
        'created_at' => $newer,
        'updated_at' => $newer,
    ]),
];

$state = new ScheduledJobState;
$state->forceFill([
    'id' => 801,
    'uuid' => 'scheduledjobstatepublic0801',
    'schedule_key' => 'scheduled-task-601',
    'last_scheduled_for' => '2026-12-07T06:00:00.000000Z',
    'created_at' => $older,
    'updated_at' => $older,
]);

$delivery = new ScheduledJobDelivery;
$delivery->forceFill([
    'id' => 851,
    'uuid' => 'scheduledjobdeliverypublic0851',
    'schedule_key' => 'scheduled-task-601',
    'scheduled_for' => '2026-12-07T06:00:00.000000Z',
    'job_type' => 'scheduled-task',
    'resource_id' => 601,
    'payload' => ['task_id' => 601, 'occurrence' => 'abc'],
    'status' => 'pending',
    'claim_token' => null,
    'enqueued_at' => null,
    'started_at' => null,
    'created_at' => $middle,
    'updated_at' => $middle,
]);

$runningCleanup = new DockerCleanupExecution;
$runningCleanup->forceFill([
    'id' => 901,
    'uuid' => 'dockercleanuppublicic0901',
    'status' => 'running',
    'message' => null,
    'cleanup_log' => '[{"command":"docker container prune -f","output":"Total reclaimed space: 0B"}]',
    'server_id' => 12,
    'created_at' => $middle,
    'updated_at' => $middle,
]);

$finishedCleanup = new DockerCleanupExecution;
$finishedCleanup->forceFill([
    'id' => 902,
    'uuid' => 'dockercleanuppublicic0902',
    'status' => 'success',
    'message' => 'No cleanup needed for Primary',
    'cleanup_log' => null,
    'server_id' => 12,
    'finished_at' => $newer,
    'created_at' => $older,
    'updated_at' => $older,
]);

$throttles = [
    (new NotificationThrottle)->forceFill([
        'id' => 1,
        'notifiable_type' => 'App\\Models\\ScheduledTask',
        'notifiable_id' => 601,
        'notification' => 'App\\Notifications\\ScheduledTask\\TaskFailed',
        'sent_at' => $newer,
    ]),
    (new NotificationThrottle)->forceFill([
        'id' => 2,
        'notifiable_type' => 'App\\Models\\ScheduledTask',
        'notifiable_id' => 603,
        'notification' => 'App\\Notifications\\ScheduledTask\\TaskFailed',
        'sent_at' => $newer,
    ]),
];

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

$rows = [
    'teams' => [
        ['id' => 9, 'raw' => $team->getAttributes(), 'plain' => $plain(['name'], $team)],
    ],
    'projects' => [
        ['id' => 21, 'raw' => $project->getAttributes(), 'plain' => $plain(['uuid', 'name', 'team_id'], $project)],
    ],
    'environments' => [
        ['id' => 31, 'raw' => $environment->getAttributes(), 'plain' => $plain(['uuid', 'name', 'project_id'], $environment)],
    ],
    'servers' => [
        ['id' => 12, 'raw' => $server->getAttributes(), 'plain' => $plain(['uuid', 'name'], $server)],
    ],
    'server_settings' => [],
    'standalone_dockers' => [
        ['id' => 21, 'raw' => $destination->getAttributes(), 'plain' => $plain(['uuid', 'name', 'server_id'], $destination)],
    ],
    'applications' => [
        ['id' => 101, 'raw' => $application->getAttributes(), 'plain' => $plain(['uuid', 'name', 'environment_id'], $application)],
    ],
    'services' => [
        ['id' => 151, 'raw' => $service->getAttributes(), 'plain' => $plain([
            'uuid', 'name', 'environment_id', 'server_id', 'destination_type', 'destination_id',
        ], $service)],
    ],
    'scheduled_tasks' => [
        [
            'id' => 601,
            'raw' => $applicationTask->getAttributes(),
            'plain' => $plain([
                'uuid', 'enabled', 'name', 'command', 'frequency', 'container', 'timeout',
                'use_shell', 'team_id', 'application_id', 'service_id', 'consecutive_failures',
                'failing_since', 'disabled_reason', 'created_at',
            ], $applicationTask),
        ],
        [
            'id' => 602,
            'raw' => $serviceTask->getAttributes(),
            'plain' => $plain([
                'uuid', 'enabled', 'name', 'command', 'frequency', 'container', 'timeout',
                'use_shell', 'team_id', 'application_id', 'service_id', 'consecutive_failures',
                'failing_since', 'disabled_reason', 'created_at',
            ], $serviceTask),
        ],
        [
            'id' => 603,
            'raw' => $disabledTask->getAttributes(),
            'plain' => $plain([
                'uuid', 'enabled', 'name', 'command', 'frequency', 'container', 'timeout',
                'use_shell', 'team_id', 'application_id', 'service_id', 'consecutive_failures',
                'failing_since', 'disabled_reason', 'created_at',
            ], $disabledTask),
        ],
    ],
    'scheduled_task_executions' => array_values(array_map(static fn (ScheduledTaskExecution $execution): array => [
        'id' => $execution->id,
        'raw' => $execution->getAttributes(),
        'plain' => $plain([
            'uuid', 'status', 'message', 'scheduled_task_id', 'retry_count', 'duration',
            'error_details', 'worker_host', 'started_at', 'finished_at', 'created_at',
        ], $execution),
    ], $executions)),
    'scheduled_job_states' => [
        ['id' => 801, 'raw' => $state->getAttributes(), 'plain' => $plain([
            'uuid', 'schedule_key', 'last_scheduled_for',
        ], $state)],
    ],
    'scheduled_job_deliveries' => [
        ['id' => 851, 'raw' => $delivery->getAttributes(), 'plain' => $plain([
            'uuid', 'schedule_key', 'scheduled_for', 'job_type', 'resource_id', 'payload',
            'status', 'claim_token', 'enqueued_at', 'started_at',
        ], $delivery)],
    ],
    'docker_cleanup_executions' => [
        ['id' => 901, 'raw' => $runningCleanup->getAttributes(), 'plain' => $plain([
            'uuid', 'status', 'message', 'cleanup_log', 'server_id', 'finished_at', 'created_at',
        ], $runningCleanup)],
        ['id' => 902, 'raw' => $finishedCleanup->getAttributes(), 'plain' => $plain([
            'uuid', 'status', 'message', 'cleanup_log', 'server_id', 'finished_at', 'created_at',
        ], $finishedCleanup)],
    ],
    'notification_throttles' => array_map(static fn (NotificationThrottle $throttle): array => [
        'id' => $throttle->id,
        'raw' => $throttle->getAttributes(),
    ], $throttles),
];

echo json_encode(['app_key' => $appKey, 'rows' => $rows], JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES);
