<?php

/**
 * Requests of the version area (task A-00).
 *
 * GET /api/v1/version is the smallest endpoint of the REST API, so it proves
 * the harness end to end: one success, the 401 of a request without a token,
 * and the 403 of a token without the read ability.
 *
 * `{{tokens.read}}` is replaced with the token the seed inserted. The order of
 * this list is the order the cases run in.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

return [
    [
        'name' => 'version-valid-token',
        'method' => 'GET',
        'path' => '/api/v1/version',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.read}}',
        ],
    ],
    [
        'name' => 'version-no-token',
        'method' => 'GET',
        'path' => '/api/v1/version',
        'headers' => [
            'Accept' => 'application/json',
        ],
    ],
    [
        'name' => 'version-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/version',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.deploy}}',
        ],
    ],
];
