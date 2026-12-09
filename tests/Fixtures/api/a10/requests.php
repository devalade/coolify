<?php

/**
 * Requests of the databases area (task A-10): list, read, and create.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

return [
    [
        'name' => 'list-databases',
        'method' => 'GET',
        'path' => '/api/v1/databases',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'list-databases-with-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/databases',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.sensitive}}',
        ],
    ],
    [
        'name' => 'get-database-by-uuid',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'get-database-by-uuid-unknown',
        'method' => 'GET',
        'path' => '/api/v1/databases/a10-missing',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'get-database-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres_other_team}}',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'list-databases-without-token',
        'method' => 'GET',
        'path' => '/api/v1/databases',
        'headers' => [
            'Accept' => 'application/json',
        ],
    ],
    [
        'name' => 'create-postgresql-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-postgres"}',
    ],
    [
        'name' => 'create-postgresql',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-postgres","postgres_user":"app","postgres_password":"created-postgres-password","postgres_db":"app"}',
    ],
    [
        'name' => 'create-postgresql-unknown-project',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-missing-project","environment_name":"production"}',
    ],
    [
        'name' => 'create-postgresql-unknown-environment',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"staging"}',
    ],
    [
        'name' => 'create-postgresql-unknown-server',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-missing-server","project_uuid":"a10-project","environment_name":"production"}',
    ],
    [
        'name' => 'create-postgresql-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","unknown_field":"x"}',
    ],
    [
        'name' => 'create-postgresql-invalid-name',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"Wrong Name!"}',
    ],
    [
        'name' => 'create-redis',
        'method' => 'POST',
        'path' => '/api/v1/databases/redis',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-redis"}',
    ],
    [
        'name' => 'create-mariadb',
        'method' => 'POST',
        'path' => '/api/v1/databases/mariadb',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-mariadb"}',
    ],
    [
        'name' => 'create-sqlite',
        'method' => 'POST',
        'path' => '/api/v1/databases/sqlite',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-sqlite","sqlite_databases":"app,second"}',
    ],
    [
        'name' => 'create-mysql',
        'method' => 'POST',
        'path' => '/api/v1/databases/mysql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-mysql"}',
    ],
    [
        'name' => 'create-mongodb',
        'method' => 'POST',
        'path' => '/api/v1/databases/mongodb',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-mongodb"}',
    ],
    [
        'name' => 'create-keydb',
        'method' => 'POST',
        'path' => '/api/v1/databases/keydb',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-keydb"}',
    ],
    [
        'name' => 'create-dragonfly',
        'method' => 'POST',
        'path' => '/api/v1/databases/dragonfly',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-dragonfly"}',
    ],
    [
        'name' => 'create-clickhouse',
        'method' => 'POST',
        'path' => '/api/v1/databases/clickhouse',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production","name":"created-clickhouse"}',
    ],
    [
        'name' => 'create-postgresql-on-build-server',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"{{ids.build_server}}","project_uuid":"a10-project","environment_name":"production"}',
    ],
    [
        'name' => 'create-postgresql-multiple-destinations-without-uuid',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"{{ids.multi_server}}","project_uuid":"a10-project","environment_name":"production"}',
    ],
    [
        'name' => 'create-postgresql-multiple-destinations-with-uuid',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'application/json',
        ],
        'body' => '{"server_uuid":"{{ids.multi_server}}","project_uuid":"a10-project","environment_name":"production","destination_uuid":"{{ids.destination_two}}","name":"created-on-second-destination"}',
    ],
    [
        'name' => 'create-postgresql-without-json-content-type',
        'method' => 'POST',
        'path' => '/api/v1/databases/postgresql',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write}}',
            'Content-Type' => 'text/plain',
        ],
        'body' => '{"server_uuid":"a10-server","project_uuid":"a10-project","environment_name":"production"}',
    ],
    [
        'name' => 'list-databases-after-creates',
        'method' => 'GET',
        'path' => '/api/v1/databases',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'get-database-by-uuid-with-sensitive-token',
        'method' => 'GET',
        'path' => '/api/v1/databases/{{ids.postgres}}',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.sensitive}}',
        ],
    ],
];
