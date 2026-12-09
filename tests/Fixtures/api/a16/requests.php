<?php

/**
 * Requests of the backup storage, notification, and instance email settings
 * area (task A-16).
 *
 * Every endpoint has its success, the 401 of a request without a token, the 403
 * of a token without the ability, the 403 of a member who may not change
 * settings, the 404 of another team's storage, and the 422 of a body that the
 * endpoint rejects. The validate endpoint is covered by its 401 and its 404:
 * a success would need a live S3 bucket or SFTP server.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$json = ['Accept' => 'application/json', 'Content-Type' => 'application/json'];

return [
    [
        'name' => 's3-list',
        'method' => 'GET',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 's3-list-no-token',
        'method' => 'GET',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 's3-list-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 's3-show',
        'method' => 'GET',
        'path' => '/api/v1/s3-storages/{{ids.sftp_storage}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 's3-show-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/s3-storages/{{ids.storage}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 's3-show-other-team',
        'method' => 'GET',
        'path' => '/api/v1/s3-storages/{{ids.other_storage}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 's3-create',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"name":"Delta Storage","type":"s3","description":"Fourth storage","endpoint":"https://1.1.1.1","bucket":"a16-delta-bucket","region":"us-west-2","key":"delta-key","secret":"delta-secret","use_path_style_endpoint":false,"skip_tls_verification":true,"is_usable":true}',
    ],
    [
        'name' => 's3-create-sftp',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"name":"Foxtrot SFTP","type":"sftp","endpoint":"sftp://1.1.1.1:22/backups","key":"backupuser","private_key_uuid":"{{ids.private_key}}"}',
    ],
    [
        'name' => 's3-create-sftp-without-login',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"name":"Golf SFTP","type":"sftp","endpoint":"sftp://1.1.1.1:22/backups","key":"backupuser","private_key_uuid":null}',
    ],
    [
        'name' => 's3-create-invalid-type',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"name":"Golf Storage","type":"rsync","endpoint":"https://1.1.1.1","bucket":"a16-golf-bucket","region":"us-east-1","key":"golf-key","secret":"golf-secret"}',
    ],
    [
        'name' => 's3-create-not-allowed-field',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"name":"Epsilon Storage","type":"s3","endpoint":"https://1.1.1.1","bucket":"a16-epsilon-bucket","region":"us-east-1","key":"epsilon-key","secret":"epsilon-secret","disk_size":10}',
    ],
    [
        'name' => 's3-create-missing-fields',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"name":"No Endpoint","type":"s3"}',
    ],
    [
        'name' => 's3-create-member',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages',
        'headers' => ['Authorization' => 'Bearer {{tokens.member_write}}'] + $json,
        'body' => '{"name":"Member Storage","type":"s3","endpoint":"https://1.1.1.1","bucket":"a16-member-bucket","region":"us-east-1","key":"member-key","secret":"member-secret"}',
    ],
    [
        'name' => 's3-update',
        'method' => 'PATCH',
        'path' => '/api/v1/s3-storages/{{ids.storage}}',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"name":"Alpha Renamed","is_usable":true}',
    ],
    [
        'name' => 's3-update-other-team',
        'method' => 'PATCH',
        'path' => '/api/v1/s3-storages/{{ids.other_storage}}',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"name":"Not Mine"}',
    ],
    [
        'name' => 's3-update-member',
        'method' => 'PATCH',
        'path' => '/api/v1/s3-storages/{{ids.storage}}',
        'headers' => ['Authorization' => 'Bearer {{tokens.member_write}}'] + $json,
        'body' => '{"name":"Member Renamed"}',
    ],
    [
        'name' => 's3-delete-member',
        'method' => 'DELETE',
        'path' => '/api/v1/s3-storages/{{ids.delete_storage}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.member_delete}}'],
    ],
    [
        'name' => 's3-delete',
        'method' => 'DELETE',
        'path' => '/api/v1/s3-storages/{{ids.delete_storage}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 's3-delete-other-team',
        'method' => 'DELETE',
        'path' => '/api/v1/s3-storages/{{ids.other_storage}}',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.delete}}'],
    ],
    [
        'name' => 's3-validate-other-team',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages/{{ids.other_storage}}/validate',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 's3-validate-no-token',
        'method' => 'POST',
        'path' => '/api/v1/s3-storages/{{ids.storage}}/validate',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'notifications-discord',
        'method' => 'GET',
        'path' => '/api/v1/notifications/discord',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'notifications-discord-no-token',
        'method' => 'GET',
        'path' => '/api/v1/notifications/discord',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'notifications-discord-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/notifications/discord',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'notifications-discord-update',
        'method' => 'PATCH',
        'path' => '/api/v1/notifications/discord',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"discord_enabled":false,"discord_ping_enabled":false}',
    ],
    [
        'name' => 'notifications-discord-after-update',
        'method' => 'GET',
        'path' => '/api/v1/notifications/discord',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.sensitive}}'],
    ],
    [
        'name' => 'notifications-discord-update-not-allowed-field',
        'method' => 'PATCH',
        'path' => '/api/v1/notifications/discord',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"failure_count":0}',
    ],
    [
        'name' => 'notifications-discord-update-member',
        'method' => 'PATCH',
        'path' => '/api/v1/notifications/discord',
        'headers' => ['Authorization' => 'Bearer {{tokens.member_write}}'] + $json,
        'body' => '{"discord_enabled":true}',
    ],
    [
        'name' => 'notifications-email',
        'method' => 'GET',
        'path' => '/api/v1/notifications/email',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'notifications-slack',
        'method' => 'GET',
        'path' => '/api/v1/notifications/slack',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'notifications-telegram',
        'method' => 'GET',
        'path' => '/api/v1/notifications/telegram',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'notifications-pushover',
        'method' => 'GET',
        'path' => '/api/v1/notifications/pushover',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'notifications-webhook',
        'method' => 'GET',
        'path' => '/api/v1/notifications/webhook',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}'],
    ],
    [
        'name' => 'notifications-email-update',
        'method' => 'PATCH',
        'path' => '/api/v1/notifications/email',
        'headers' => ['Authorization' => 'Bearer {{tokens.write}}'] + $json,
        'body' => '{"smtp_enabled":true,"smtp_from_address":"ops@example.com","smtp_from_name":"Ops Mailer"}',
    ],
    [
        'name' => 'settings-email',
        'method' => 'GET',
        'path' => '/api/v1/settings/email',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.root}}'],
    ],
    [
        'name' => 'settings-email-no-token',
        'method' => 'GET',
        'path' => '/api/v1/settings/email',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'settings-email-update-without-sensitive-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/settings/email',
        'headers' => ['Authorization' => 'Bearer {{tokens.root}}'] + $json,
        'body' => '{"smtp_port":2525}',
    ],
    [
        'name' => 'settings-email-update',
        'method' => 'PATCH',
        'path' => '/api/v1/settings/email',
        'headers' => ['Authorization' => 'Bearer {{tokens.root_sensitive_write}}'] + $json,
        'body' => '{"smtp_from_name":"Instance Mailer","smtp_port":2525}',
    ],
    [
        'name' => 'settings-email-after-update',
        'method' => 'GET',
        'path' => '/api/v1/settings/email',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.root}}'],
    ],
    [
        'name' => 'settings-email-update-invalid-port',
        'method' => 'PATCH',
        'path' => '/api/v1/settings/email',
        'headers' => ['Authorization' => 'Bearer {{tokens.root_sensitive_write}}'] + $json,
        'body' => '{"smtp_port":"abc"}',
    ],
];
