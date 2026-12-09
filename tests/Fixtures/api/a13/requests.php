<?php

/**
 * Requests of the resources, destinations, and tags area (task A-13).
 *
 * The cases follow the endpoints in the order the controllers run their
 * checks: the success, the 401 of a request without a token, the 403 of a
 * token without the ability, the 404 of another team's row, and the 422, 400,
 * and 409 bodies. The create and delete cases run in an order that keeps the
 * seeded rows usable: the swarm destination the create case makes is the one
 * the delete case removes, and the destination with an application stays
 * attached for the 409 case.
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

// A destination that is not found ends in a ModelNotFoundException, which PHP
// renders with a debug trace (absolute paths of this machine, call frames) in
// debug mode. The cases record the production shape instead: the message only.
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

$memberWrite = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.member_write}}',
    'Content-Type' => 'application/json',
];

$memberDelete = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.member_delete}}',
];

$sensitive = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.sensitive}}',
];

$otherRead = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.other_read}}',
];

$anonymous = [
    'Accept' => 'application/json',
];

return [
    // Resources.
    [
        'name' => 'list-resources',
        'method' => 'GET',
        'path' => '/api/v1/resources',
        'headers' => $read,
    ],
    [
        'name' => 'list-resources-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/resources',
        'headers' => $sensitive,
    ],
    [
        'name' => 'list-resources-no-token',
        'method' => 'GET',
        'path' => '/api/v1/resources',
        'headers' => $anonymous,
    ],
    [
        'name' => 'list-resources-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/resources',
        'headers' => $write,
    ],

    // Destinations.
    [
        'name' => 'list-destinations',
        'method' => 'GET',
        'path' => '/api/v1/destinations',
        'headers' => $read,
    ],
    [
        'name' => 'list-destinations-no-token',
        'method' => 'GET',
        'path' => '/api/v1/destinations',
        'headers' => $anonymous,
    ],
    [
        'name' => 'list-destinations-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/destinations',
        'headers' => $delete,
    ],
    [
        'name' => 'get-destination',
        'method' => 'GET',
        'path' => '/api/v1/destinations/{{ids.destination}}',
        'headers' => $read,
    ],
    [
        'name' => 'get-swarm-destination',
        'method' => 'GET',
        'path' => '/api/v1/destinations/{{ids.swarm_destination}}',
        'headers' => $read,
    ],
    [
        'name' => 'get-destination-other-team',
        'method' => 'GET',
        'path' => '/api/v1/destinations/{{ids.other_destination}}',
        'headers' => $read,
    ],
    [
        'name' => 'get-destination-not-found',
        'method' => 'GET',
        'path' => '/api/v1/destinations/a13-missing',
        'headers' => $read,
    ],
    [
        'name' => 'list-server-destinations',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/destinations',
        'headers' => $read,
    ],
    [
        'name' => 'list-server-destinations-other-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/destinations',
        'headers' => $read,
    ],
    [
        'name' => 'create-destination-missing-network',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/destinations',
        'headers' => $write,
        'body' => '{"name":"No Network"}',
    ],
    [
        'name' => 'create-destination-invalid-network',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/destinations',
        'headers' => $write,
        'body' => '{"network":"-bad network"}',
    ],
    [
        'name' => 'create-destination-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/destinations',
        'headers' => $write,
        'body' => '{"network":"a13-extra-net","driver":"overlay"}',
    ],
    [
        'name' => 'create-destination-reserved-network',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/destinations',
        'headers' => $write,
        'body' => '{"network":"bridge"}',
    ],
    [
        'name' => 'create-destination-wrong-type',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.swarm_server}}/destinations',
        'headers' => $write,
        'body' => '{"network":"a13-wrong-type-net","type":"standalone"}',
    ],
    [
        'name' => 'create-destination-standalone-server-unreachable',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/destinations',
        'headers' => $write,
        'body' => '{"network":"a13-standalone-net"}',
    ],
    [
        'name' => 'create-swarm-destination',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.swarm_server}}/destinations',
        'headers' => $write,
        'body' => '{"name":"Alpha Swarm Two","network":"a13-swarm-two-net","type":"swarm"}',
    ],
    [
        'name' => 'create-destination-duplicate',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.swarm_server}}/destinations',
        'headers' => $write,
        'body' => '{"network":"a13-swarm-two-net","type":"swarm"}',
    ],
    [
        'name' => 'create-destination-as-member',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.swarm_server}}/destinations',
        'headers' => $memberWrite,
        'body' => '{"network":"a13-member-net","type":"swarm"}',
    ],
    [
        'name' => 'create-destination-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.swarm_server}}/destinations',
        'headers' => $delete,
        'body' => '{"network":"a13-no-write-net","type":"swarm"}',
    ],
    [
        'name' => 'update-destination',
        'method' => 'PATCH',
        'path' => '/api/v1/destinations/{{ids.destination}}',
        'headers' => $write,
        'body' => '{"name":"Alpha Renamed"}',
    ],
    [
        'name' => 'update-destination-empty-name',
        'method' => 'PATCH',
        'path' => '/api/v1/destinations/{{ids.destination}}',
        'headers' => $write,
        'body' => '{"name":""}',
    ],
    [
        'name' => 'update-destination-extra-field',
        'method' => 'PATCH',
        'path' => '/api/v1/destinations/{{ids.destination}}',
        'headers' => $write,
        'body' => '{"name":"Alpha Renamed","network":"a13-other-net"}',
    ],
    [
        'name' => 'update-destination-not-found',
        'method' => 'PATCH',
        'path' => '/api/v1/destinations/a13-missing',
        'headers' => $write,
        'body' => '{"name":"Missing"}',
    ],
    [
        'name' => 'update-destination-other-team',
        'method' => 'PATCH',
        'path' => '/api/v1/destinations/{{ids.other_destination}}',
        'headers' => $write,
        'body' => '{"name":"Beta Renamed"}',
    ],
    [
        'name' => 'delete-destination-with-attached-resources',
        'method' => 'DELETE',
        'path' => '/api/v1/destinations/{{ids.destination}}',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-swarm-destination',
        'method' => 'DELETE',
        'path' => '/api/v1/destinations/{{ids.swarm_destination}}',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-destination-not-found',
        'method' => 'DELETE',
        'path' => '/api/v1/destinations/a13-missing',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-destination-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/destinations/{{ids.swarm_destination}}',
        'headers' => $write,
    ],

    // Tags.
    [
        'name' => 'list-tags',
        'method' => 'GET',
        'path' => '/api/v1/tags',
        'headers' => $read,
    ],
    [
        'name' => 'list-tags-no-token',
        'method' => 'GET',
        'path' => '/api/v1/tags',
        'headers' => $anonymous,
    ],
    [
        'name' => 'list-tags-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/tags',
        'headers' => $write,
    ],
    [
        'name' => 'create-tag',
        'method' => 'POST',
        'path' => '/api/v1/tags',
        'headers' => $write,
        'body' => '{"name":"  Staging  "}',
    ],
    [
        'name' => 'create-tag-duplicate',
        'method' => 'POST',
        'path' => '/api/v1/tags',
        'headers' => $write,
        'body' => '{"name":"staging"}',
    ],
    [
        'name' => 'create-tag-too-short',
        'method' => 'POST',
        'path' => '/api/v1/tags',
        'headers' => $write,
        'body' => '{"name":"a"}',
    ],
    [
        'name' => 'create-tag-sanitized-too-short',
        'method' => 'POST',
        'path' => '/api/v1/tags',
        'headers' => $write,
        'body' => '{"name":"<b>a</b>"}',
    ],
    [
        'name' => 'create-tag-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/tags',
        'headers' => $write,
        'body' => '{"name":"tagged","color":"red"}',
    ],
    [
        'name' => 'create-tag-as-member',
        'method' => 'POST',
        'path' => '/api/v1/tags',
        'headers' => $memberWrite,
        'body' => '{"name":"member-tag"}',
    ],
    [
        'name' => 'create-tag-without-write-ability',
        'method' => 'POST',
        'path' => '/api/v1/tags',
        'headers' => $read,
        'body' => '{"name":"no-write-tag"}',
    ],
    [
        'name' => 'update-tag',
        'method' => 'PATCH',
        'path' => '/api/v1/tags/{{ids.tag}}',
        'headers' => $write,
        'body' => '{"name":"Backend Updated"}',
    ],
    [
        'name' => 'update-tag-conflict',
        'method' => 'PATCH',
        'path' => '/api/v1/tags/{{ids.tag}}',
        'headers' => $write,
        'body' => '{"name":"frontend"}',
    ],
    [
        'name' => 'update-tag-not-found',
        'method' => 'PATCH',
        'path' => '/api/v1/tags/a13-missing',
        'headers' => $write,
        'body' => '{"name":"missing tag"}',
    ],
    [
        'name' => 'update-tag-other-team',
        'method' => 'PATCH',
        'path' => '/api/v1/tags/{{ids.other_tag}}',
        'headers' => $write,
        'body' => '{"name":"beta renamed"}',
    ],
    [
        'name' => 'delete-tag',
        'method' => 'DELETE',
        'path' => '/api/v1/tags/{{ids.delete_tag}}',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-tag-not-found',
        'method' => 'DELETE',
        'path' => '/api/v1/tags/a13-missing',
        'headers' => $delete,
    ],
    [
        'name' => 'delete-tag-as-member',
        'method' => 'DELETE',
        'path' => '/api/v1/tags/{{ids.tag}}',
        'headers' => $memberDelete,
    ],
    [
        'name' => 'list-tags-after-changes',
        'method' => 'GET',
        'path' => '/api/v1/tags',
        'headers' => $read,
    ],
];
