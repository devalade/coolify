<?php

/**
 * Requests of the scheduled tasks and storage backups area (task A-14).
 *
 * The cases follow the endpoints in the order the controllers run their
 * checks: the success, the 401 of a request without a token, the 403 of a
 * token without the ability, the 404 of another team's row, and the 422
 * bodies. The create, update, and delete cases run in an order that keeps the
 * seeded rows usable: the task a create case makes is the one a later update
 * and delete case changes, and the volume a put case creates is deleted by the
 * delete case of that volume.
 *
 * The execute and run endpoints queue a job. This area records their refusals
 * (an ability the token lacks, a row that does not exist) but not their queued
 * success, because a synchronous job would contact a server that this fixture
 * does not provide; A-08, E-01, and E-19 cover the queued work.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

config(['app.debug' => false]);

$read = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.read}}',
];

$write = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.write}}',
    'Content-Type' => 'application/json',
];

$delete = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.delete}}',
];

$deploy = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.deploy}}',
    'Content-Type' => 'application/json',
];

$sensitive = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.sensitive}}',
];

$memberRead = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.member_read}}',
];

$anonymous = [
    'Accept' => 'application/json',
];

return [
    // Scheduled tasks of an application.
    [
        'name' => 'list-app-tasks',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $read,
    ],
    [
        'name' => 'list-app-tasks-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $sensitive,
    ],
    [
        'name' => 'list-app-tasks-no-token',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $anonymous,
    ],
    [
        'name' => 'list-app-tasks-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $write,
    ],
    [
        'name' => 'list-app-tasks-other-team',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.other_application}}/scheduled-tasks',
        'headers' => $read,
    ],
    [
        'name' => 'list-app-tasks-as-member',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $memberRead,
    ],

    // Scheduled tasks of a service.
    [
        'name' => 'list-service-tasks',
        'method' => 'GET',
        'path' => '/api/v1/services/{{ids.service}}/scheduled-tasks',
        'headers' => $read,
    ],
    [
        'name' => 'list-service-tasks-other-team',
        'method' => 'GET',
        'path' => '/api/v1/services/{{ids.application}}/scheduled-tasks',
        'headers' => $read,
    ],

    // Create.
    [
        'name' => 'create-task-validation',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $write,
        'body' => '{"name":"a14-incomplete-task"}',
    ],
    [
        'name' => 'create-task-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $write,
        'body' => '{"name":"a14-extra-task","command":"echo extra","frequency":"0 1 * * *","enabled":false,"priority":5}',
    ],
    [
        'name' => 'create-task-invalid-frequency',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $write,
        'body' => '{"name":"a14-bad-cron","command":"echo bad","frequency":"every five minutes","enabled":false}',
    ],
    [
        'name' => 'create-task-requires-deploy',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $write,
        'body' => '{"name":"a14-enabled-task","command":"echo enabled","frequency":"0 7 * * *"}',
    ],
    [
        'name' => 'create-task-disabled',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $write,
        'body' => '{"name":"a14-created-task","command":"echo created","frequency":"0 8 * * *","container":"web","timeout":120,"use_shell":false,"enabled":false}',
    ],
    [
        'name' => 'create-task-defaults',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $deploy,
        'body' => '{"name":"a14-default-task","command":"echo defaults","frequency":"hourly"}',
    ],
    [
        'name' => 'create-task-as-member',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $memberRead,
        'body' => '{"name":"a14-member-task","command":"echo member","frequency":"0 9 * * *","enabled":false}',
    ],

    // Update.
    [
        'name' => 'update-task',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.task}}',
        'headers' => $deploy,
        'body' => '{"name":"a14-renamed-task","frequency":"0 10 * * *"}',
    ],
    [
        'name' => 'update-task-invalid-frequency',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.task}}',
        'headers' => $write,
        'body' => '{"frequency":"sometimes"}',
    ],
    [
        'name' => 'update-task-extra-field',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.task}}',
        'headers' => $write,
        'body' => '{"name":"a14-renamed-task","priority":1}',
    ],
    [
        'name' => 'update-task-not-found',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/a14-missing-task',
        'headers' => $write,
        'body' => '{"name":"a14-missing"}',
    ],
    [
        'name' => 'update-task-requires-deploy',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.disabled_task}}',
        'headers' => $write,
        'body' => '{"enabled":true}',
    ],
    [
        'name' => 'update-task-disabled-ok',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.disabled_task}}',
        'headers' => $write,
        'body' => '{"name":"a14-disabled-renamed"}',
    ],
    [
        'name' => 'update-task-without-write',
        'method' => 'PATCH',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.task}}',
        'headers' => $read,
        'body' => '{"name":"a14-read-only"}',
    ],

    // Executions.
    [
        'name' => 'list-executions',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.task}}/executions',
        'headers' => $read,
    ],
    [
        'name' => 'list-executions-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.task}}/executions',
        'headers' => $sensitive,
    ],
    [
        'name' => 'list-executions-not-found',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/a14-missing-task/executions',
        'headers' => $read,
    ],
    [
        'name' => 'list-executions-other-app',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.other_application}}/scheduled-tasks/{{ids.task}}/executions',
        'headers' => $read,
    ],
    [
        'name' => 'list-service-executions',
        'method' => 'GET',
        'path' => '/api/v1/services/{{ids.service}}/scheduled-tasks/{{ids.service_task}}/executions',
        'headers' => $read,
    ],

    // Execute.
    [
        'name' => 'execute-task-without-deploy',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.task}}/execute',
        'headers' => $write,
    ],
    [
        'name' => 'execute-task-not-found',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/a14-missing-task/execute',
        'headers' => $deploy,
    ],

    // Delete.
    [
        'name' => 'delete-task-not-found',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/a14-missing-task',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-task-without-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.disabled_task}}',
        'headers' => $write,
    ],
    [
        'name' => 'delete-task',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks/{{ids.disabled_task}}',
        'headers' => $delete,
    ],
    [
        'name' => 'list-app-tasks-after-changes',
        'method' => 'GET',
        'path' => '/api/v1/applications/{{ids.application}}/scheduled-tasks',
        'headers' => $read,
    ],

    // Storage backup schedules of an application.
    [
        'name' => 'set-app-volume-backup',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume_new}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *"}',
    ],
    [
        'name' => 'set-app-volume-backup-s3',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *","save_s3":true,"s3_storage_uuids":["{{ids.s3_secondary}}","{{ids.s3}}"]}',
    ],
    [
        'name' => 'set-app-volume-backup-s3-primary',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *","save_s3":true,"s3_storage_uuid":"{{ids.s3}}","s3_storage_uuids":["{{ids.s3_secondary}}","{{ids.s3}}"]}',
    ],
    [
        'name' => 'set-app-volume-backup-s3-unusable',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *","save_s3":true,"s3_storage_uuid":"{{ids.s3_unusable}}"}',
    ],
    [
        'name' => 'set-app-volume-backup-s3-other-team',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *","save_s3":true,"s3_storage_uuid":"{{ids.s3_other_team}}"}',
    ],
    [
        'name' => 'set-app-volume-backup-s3-not-in-list',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *","save_s3":true,"s3_storage_uuid":"{{ids.s3}}","s3_storage_uuids":["{{ids.s3_secondary}}"]}',
    ],
    [
        'name' => 'set-app-volume-backup-disable-local-without-s3',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *","disable_local_backup":true}',
    ],
    [
        'name' => 'set-app-volume-backup-invalid-frequency',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"whenever"}',
    ],
    [
        'name' => 'set-app-volume-backup-extra-field',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *","priority":3}',
    ],
    [
        'name' => 'set-app-volume-backup-file-storage',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.file}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *"}',
    ],
    [
        'name' => 'set-app-volume-backup-not-found-storage',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/a14-missing-storage/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *"}',
    ],
    [
        'name' => 'set-app-volume-backup-other-app',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.other_application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *"}',
    ],
    [
        'name' => 'set-app-volume-backup-without-write',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $read,
        'body' => '{"frequency":"0 6 * * *"}',
    ],
    [
        'name' => 'set-app-volume-backup-stop-during-without-deploy',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 6 * * *","stop_during_backup":true}',
    ],
    [
        'name' => 'set-app-volume-backup-retention',
        'method' => 'PUT',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $deploy,
        'body' => '{"frequency":"every_minute","enabled":false,"stop_during_backup":true,"retention_amount_locally":4,"retention_days_locally":30,"retention_max_storage_locally":1.5,"retention_amount_s3":2,"retention_days_s3":10,"retention_max_storage_s3":2.5,"timeout":600,"missing_backup_notification_days":3}',
    ],

    // Storage backup schedules of a service.
    [
        'name' => 'set-service-volume-backup',
        'method' => 'PUT',
        'path' => '/api/v1/services/{{ids.service}}/storages/{{ids.service_volume}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 7 * * *"}',
    ],
    [
        'name' => 'set-service-directory-backup',
        'method' => 'PUT',
        'path' => '/api/v1/services/{{ids.service}}/storages/{{ids.service_directory}}/backups',
        'headers' => $write,
        'body' => '{"frequency":"0 8 * * *","save_s3":true,"s3_storage_uuid":"{{ids.s3}}"}',
    ],

    // Run a backup.
    [
        'name' => 'run-backup-without-deploy',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups/run',
        'headers' => $write,
    ],
    [
        'name' => 'run-backup-no-schedule',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.file}}/backups/run',
        'headers' => $deploy,
    ],
    [
        'name' => 'run-backup-not-found-storage',
        'method' => 'POST',
        'path' => '/api/v1/applications/{{ids.application}}/storages/a14-missing-storage/backups/run',
        'headers' => $deploy,
    ],

    // Delete a storage backup schedule.
    [
        'name' => 'delete-backup-running',
        'method' => 'DELETE',
        'path' => '/api/v1/services/{{ids.service}}/storages/{{ids.service_directory}}/backups',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-backup',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.directory}}/backups',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-backup-no-schedule',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.file}}/backups',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-backup-not-found-storage',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/storages/a14-missing-storage/backups',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-backup-without-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $write,
    ],
    [
        'name' => 'delete-backup-other-app',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.other_application}}/storages/{{ids.volume}}/backups',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-backup-volume',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume}}/backups',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-backup-created-volume',
        'method' => 'DELETE',
        'path' => '/api/v1/applications/{{ids.application}}/storages/{{ids.volume_new}}/backups',
        'headers' => $delete,
    ],
];
