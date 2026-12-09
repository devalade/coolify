<?php

/**
 * Requests of the database update, backup, and action area (task A-11).
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = ['Accept' => 'application/json', 'Content-Type' => 'application/json'];

return [
    // Update: authorization and validation.
    [
        'name' => 'patch-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.read}}'],
        'body' => '{"name":"No Write"}',
    ],
    [
        'name' => 'patch-without-token',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json,
        'body' => '{"name":"No Token"}',
    ],
    [
        'name' => 'patch-unknown-database',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/a11-missing',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"name":"Missing Database"}',
    ],
    [
        'name' => 'patch-database-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres_other_team}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"name":"Other Team"}',
    ],
    [
        'name' => 'patch-without-json-content-type',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'text/plain', 'Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"name":"Not JSON"}',
    ],
    [
        'name' => 'patch-invalid-name',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"name":"Wrong Name!"}',
    ],
    [
        'name' => 'patch-unknown-field',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"unknown_field":"x"}',
    ],
    [
        'name' => 'patch-invalid-public-port',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"public_port":80}',
    ],
    [
        'name' => 'patch-invalid-limits-cpus',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"limits_cpus":"many"}',
    ],
    [
        'name' => 'patch-postgres-conf-not-base64',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"postgres_conf":"not base64!"}',
    ],

    // Update: one success per engine, and the read-back of the first.
    [
        'name' => 'patch-postgres',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"name":"Updated Postgres","description":"Updated PostgreSQL.","image":"postgres:17-alpine","limits_memory":"512M","limits_cpus":"1.5","limits_cpuset":"0-1","limits_memory_swappiness":10,"public_port_timeout":7200,"postgres_user":"app","postgres_password":"a11-new-password","postgres_db":"newdb","postgres_initdb_args":"--auth-host=scram-sha-256","postgres_host_auth_method":"scram-sha-256","postgres_conf":"bWF4X2Nvbm5lY3Rpb25zID0gMjAwCg==","health_check_enabled":false,"health_check_interval":30,"health_check_timeout":10,"health_check_retries":3,"health_check_start_period":20}',
    ],
    [
        'name' => 'get-postgres-after-update',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'patch-redis',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.redis}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"description":"Updated Redis.","limits_memory":"256M","redis_password":"a11-new-redis-password","redis_conf":"YXBwZW5kb25seSB5ZXM="}',
    ],
    [
        'name' => 'get-redis-after-update',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.redis}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'patch-clickhouse',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.clickhouse}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"description":"Updated Clickhouse.","clickhouse_admin_user":"admin","clickhouse_admin_password":"a11-new-clickhouse-password","health_check_interval":20}',
    ],
    [
        'name' => 'patch-mysql',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.mysql}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"mysql_user":"app2","mysql_password":"a11-new-mysql-password","mysql_root_password":"a11-new-mysql-root","mysql_database":"app2","mysql_conf":"W215c3FsZF0KcG9ydD0zMzA2"}',
    ],
    [
        'name' => 'patch-mariadb-invalid-identifier',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.mariadb}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"mariadb_user":"wrong user"}',
    ],
    [
        'name' => 'patch-mariadb',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.mariadb}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"mariadb_user":"app2","mariadb_password":"a11-new-mariadb-password","mariadb_root_password":"a11-new-mariadb-root","mariadb_database":"app2"}',
    ],
    [
        'name' => 'patch-mongodb',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.mongodb}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"mongo_initdb_root_username":"admin","mongo_initdb_root_password":"a11-new-mongo-password","mongo_initdb_database":"app2"}',
    ],
    [
        'name' => 'patch-keydb',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.keydb}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"keydb_password":"a11-new-keydb-password","keydb_conf":"c2VydmVyLXRocmVhZHM9NA=="}',
    ],
    [
        'name' => 'patch-dragonfly',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.dragonfly}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"dragonfly_password":"a11-new-dragonfly-password"}',
    ],
    [
        'name' => 'patch-sqlite-invalid-databases',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.sqlite}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"sqlite_databases":"app,../escape"}',
    ],
    [
        'name' => 'patch-sqlite',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.sqlite}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"sqlite_databases":"app2,third","limits_memory":"128M"}',
    ],

    // Update: the deploy and environment rules.
    [
        'name' => 'patch-is-public-needs-deploy',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"is_public":true}',
    ],
    [
        'name' => 'patch-instant-deploy',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.stopped_postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write_deploy}}'],
        'body' => '{"instant_deploy":true}',
    ],
    [
        'name' => 'patch-log-drain-not-enabled',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"is_log_drain_enabled":true}',
    ],
    [
        'name' => 'patch-public-port-already-used',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write_deploy}}'],
        'body' => '{"is_public":true,"public_port":6380}',
    ],
    [
        'name' => 'patch-environment-fields',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"redact_all_env_values_in_logs":false,"include_coolify_default_variables":false}',
    ],

    // Backups: read.
    [
        'name' => 'list-backups',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'list-backups-with-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'list-backups-unknown-database',
        'method' => 'GET',
        'path' => '/api/v1/databases/a11-missing/backups',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'list-backups-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres_other_team}}/backups',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],

    // Backups: create.
    [
        'name' => 'create-backup-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.read}}'],
        'body' => '{"frequency":"daily"}',
    ],
    [
        'name' => 'create-backup-missing-frequency',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"enabled":true}',
    ],
    [
        'name' => 'create-backup-invalid-frequency',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"every blue moon"}',
    ],
    [
        'name' => 'create-backup-postgres',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"hourly"}',
    ],
    [
        'name' => 'list-backups-on-backup-target',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'create-backup-with-save-s3-without-storage',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"daily","save_s3":true}',
    ],
    [
        'name' => 'create-backup-disable-local-without-s3',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"daily","disable_local_backup":true}',
    ],
    [
        'name' => 'create-backup-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"daily","unknown_field":"x"}',
    ],
    [
        'name' => 'create-backup-on-redis',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.redis}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"daily"}',
    ],
    [
        'name' => 'create-backup-backup-now-needs-deploy',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"daily","backup_now":true}',
    ],
    [
        'name' => 'create-backup-with-other-team-storage',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"daily","save_s3":true,"s3_storage_uuid":"{{ids.s3_other_team}}"}',
    ],
    [
        'name' => 'create-backup-with-s3',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.backup_target}}/backups',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"weekly","save_s3":true,"s3_storage_uuid":"{{ids.s3_two}}","s3_storage_uuids":["{{ids.s3_one}}","{{ids.s3_two}}"],"disable_local_backup":true,"database_backup_retention_amount_s3":5,"database_backup_retention_days_s3":30,"timeout":7200,"missing_backup_notification_days":2}',
    ],

    // Backups: update.
    [
        'name' => 'update-backup',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"monthly","enabled":false,"databases_to_backup":"app,reporting","database_backup_retention_amount_locally":7,"database_backup_retention_days_locally":14}',
    ],
    [
        'name' => 'update-backup-unknown',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/a11-missing-backup',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"daily"}',
    ],
    [
        'name' => 'update-backup-invalid-frequency',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"every blue moon"}',
    ],
    [
        'name' => 'update-backup-disable-local-without-s3',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"disable_local_backup":true}',
    ],
    [
        'name' => 'update-backup-save-s3-without-storage',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"save_s3":true}',
    ],
    [
        'name' => 'update-backup-backup-now-needs-deploy',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"backup_now":true}',
    ],
    [
        'name' => 'update-backup-s3',
        'method' => 'PATCH',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres_s3}}',
        'headers' => $json + ['Authorization' => 'Bearer {{tokens.write}}'],
        'body' => '{"frequency":"daily","s3_storage_uuid":"{{ids.s3_two}}","s3_storage_uuids":["{{ids.s3_two}}","{{ids.s3_one}}"],"disable_local_backup":true}',
    ],
    [
        'name' => 'list-backups-after-updates',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],

    // Backup executions.
    [
        'name' => 'list-executions',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}/executions',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'list-executions-with-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}/executions',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'list-executions-unknown-backup',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/a11-missing-backup/executions',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'delete-execution-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}/executions/{{ids.execution_two}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'delete-execution',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}/executions/{{ids.execution_two}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'list-executions-after-delete',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}/executions',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'delete-execution-unknown',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres}}/executions/a11-missing-execution',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'delete-backup-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres_s3}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'delete-backup',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/{{ids.backup_postgres_s3}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 'list-backups-after-delete',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'delete-backup-unknown',
        'method' => 'DELETE',
        'path' => '/api/v1/databases/{{ids.postgres}}/backups/a11-missing-backup',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],

    // Actions.
    [
        'name' => 'start-without-deploy-ability',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.stopped_postgres}}/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'start-already-running',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.postgres}}/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'start-unknown-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/a11-missing/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'start-database-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.postgres_other_team}}/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'start-stopped-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.stopped_postgres}}/start',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'stop-already-stopped',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.stopped_postgres}}/stop',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'stop-running-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.postgres}}/stop',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'restart-running-database',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.postgres}}/restart',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
    [
        'name' => 'restart-database-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/databases/{{ids.postgres_other_team}}/restart',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.deploy}}'],
    ],
];
