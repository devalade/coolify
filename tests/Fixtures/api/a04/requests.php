<?php

/**
 * Requests of the server subsystem area (task A-04).
 *
 * The order is the order the cases run in. The reads come before the writes,
 * and a write that changes state (the proxy type of the second server, the log
 * drain type) comes after the cases that need the previous state. The registry
 * endpoints run last: their list case is fine after the other writes.
 *
 * `{{a.b}}` is replaced with seed['a']['b'].
 *
 * @var array<string, mixed> $seed
 */

declare(strict_types=1);

$read = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.read}}',
];
$write = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.write}}',
    'Content-Type' => 'application/json',
];
$deploy = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.deploy}}',
    'Content-Type' => 'application/json',
];
$writeDeploy = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.write_deploy}}',
    'Content-Type' => 'application/json',
];
$sensitive = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.sensitive}}',
];
$delete = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.delete}}',
];

$json = static fn (array $value): string => (string) json_encode($value, JSON_UNESCAPED_SLASHES);

return [
    // Proxy -----------------------------------------------------------------
    [
        'name' => 'get-server-proxy',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-proxy-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => $sensitive,
    ],
    [
        'name' => 'get-server-proxy-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'get-server-proxy-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'get-server-proxy-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/proxy',
        'headers' => $read,
    ],
    [
        'name' => 'update-server-proxy',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => $writeDeploy,
        'body' => $json([
            'redirect_enabled' => false,
            'redirect_url' => null,
            'proxy_error_page' => '<html><body>Not here</body></html>',
            'generate_exact_labels' => true,
            'traefik_certificate_resolver' => 'letsencrypt-prod',
        ]),
    ],
    [
        'name' => 'update-server-proxy-invalid',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => $writeDeploy,
        'body' => $json([
            'redirect_enabled' => 'maybe',
            'traefik_certificate_resolver' => 'not a resolver',
            'unexpected' => true,
        ]),
    ],
    [
        'name' => 'update-server-proxy-invalid-type',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => $writeDeploy,
        'body' => $json(['proxy_type' => 'apache']),
    ],
    [
        'name' => 'update-server-proxy-type-without-deploy',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.none_server}}/proxy',
        'headers' => $write,
        'body' => $json(['proxy_type' => 'none']),
    ],
    [
        'name' => 'update-server-proxy-type',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.none_server}}/proxy',
        'headers' => $writeDeploy,
        'body' => $json(['proxy_type' => 'none']),
    ],
    [
        'name' => 'update-server-proxy-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.other_server}}/proxy',
        'headers' => $writeDeploy,
        'body' => $json(['redirect_enabled' => true]),
    ],
    [
        'name' => 'update-server-proxy-without-write-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.read}}', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'update-server-proxy-without-token',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/proxy',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'save-server-proxy-configuration-without-deploy',
        'method' => 'PUT',
        'path' => '/api/v1/servers/{{ids.server}}/proxy/configuration',
        'headers' => $write,
        'body' => $json(['configuration' => "services:\n  traefik:\n    image: traefik:v3.1\n"]),
    ],
    [
        'name' => 'save-server-proxy-configuration-not-functional',
        'method' => 'PUT',
        'path' => '/api/v1/servers/{{ids.server}}/proxy/configuration',
        'headers' => $writeDeploy,
        'body' => $json(['configuration' => "services:\n  traefik:\n    image: traefik:v3.1\n"]),
    ],
    [
        'name' => 'save-server-proxy-configuration-invalid-encoding',
        'method' => 'PUT',
        'path' => '/api/v1/servers/{{ids.server}}/proxy/configuration',
        'headers' => $writeDeploy,
        'body' => $json(['configuration' => '/w==']),
    ],
    [
        'name' => 'save-server-proxy-configuration-missing',
        'method' => 'PUT',
        'path' => '/api/v1/servers/{{ids.server}}/proxy/configuration',
        'headers' => $writeDeploy,
        'body' => '{}',
    ],
    [
        'name' => 'save-server-proxy-configuration-of-another-team',
        'method' => 'PUT',
        'path' => '/api/v1/servers/{{ids.other_server}}/proxy/configuration',
        'headers' => $writeDeploy,
        'body' => $json(['configuration' => "services:\n  traefik:\n    image: traefik:v3.1\n"]),
    ],
    [
        'name' => 'save-server-proxy-configuration-without-token',
        'method' => 'PUT',
        'path' => '/api/v1/servers/{{ids.server}}/proxy/configuration',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'restart-server-proxy-not-functional',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/proxy/restart',
        'headers' => $deploy,
    ],
    [
        'name' => 'restart-server-proxy-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/proxy/restart',
        'headers' => $deploy,
    ],
    [
        'name' => 'restart-server-proxy-without-deploy',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/proxy/restart',
        'headers' => $read,
    ],
    [
        'name' => 'restart-server-proxy-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/proxy/restart',
        'headers' => ['Accept' => 'application/json'],
    ],

    // Docker cleanup --------------------------------------------------------
    [
        'name' => 'get-docker-cleanup',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => $read,
    ],
    [
        'name' => 'get-docker-cleanup-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'get-docker-cleanup-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'get-docker-cleanup-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/docker-cleanup',
        'headers' => $read,
    ],
    [
        'name' => 'list-docker-cleanup-executions',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup/executions',
        'headers' => $read,
    ],
    [
        'name' => 'update-docker-cleanup',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => $writeDeploy,
        'body' => $json([
            'docker_cleanup_frequency' => '0 3 * * *',
            'docker_cleanup_threshold' => 75,
            'force_docker_cleanup' => true,
            'delete_unused_networks' => false,
            'disable_application_image_retention' => true,
        ]),
    ],
    [
        'name' => 'update-docker-cleanup-volume-without-deploy',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => $write,
        'body' => $json(['delete_unused_volumes' => true]),
    ],
    [
        'name' => 'update-docker-cleanup-volume',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => $writeDeploy,
        'body' => $json(['delete_unused_volumes' => true]),
    ],
    [
        'name' => 'update-docker-cleanup-invalid',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => $writeDeploy,
        'body' => $json(['docker_cleanup_threshold' => 0, 'unexpected' => true]),
    ],
    [
        'name' => 'update-docker-cleanup-invalid-cron',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => $writeDeploy,
        'body' => $json(['docker_cleanup_frequency' => 'not-a-cron']),
    ],
    [
        'name' => 'update-docker-cleanup-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.other_server}}/docker-cleanup',
        'headers' => $writeDeploy,
        'body' => $json(['docker_cleanup_threshold' => 70]),
    ],
    [
        'name' => 'update-docker-cleanup-without-token',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'run-docker-cleanup',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup/run',
        'headers' => $writeDeploy,
        'body' => $json(['delete_unused_networks' => false]),
    ],
    [
        'name' => 'run-docker-cleanup-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/docker-cleanup/run',
        'headers' => $writeDeploy,
        'body' => '{}',
    ],
    [
        'name' => 'run-docker-cleanup-without-ability',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup/run',
        'headers' => $read,
        'body' => '{}',
    ],
    [
        'name' => 'run-docker-cleanup-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/docker-cleanup/run',
        'headers' => ['Accept' => 'application/json'],
        'body' => '{}',
    ],

    // Log drains ------------------------------------------------------------
    [
        'name' => 'get-log-drains',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $read,
    ],
    [
        'name' => 'get-log-drains-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $sensitive,
    ],
    [
        'name' => 'get-log-drains-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'get-log-drains-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'get-log-drains-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/log-drains',
        'headers' => $read,
    ],
    [
        'name' => 'update-log-drains',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $writeDeploy,
        'body' => $json([
            'is_logdrain_axiom_enabled' => true,
            'logdrain_axiom_dataset_name' => 'coolify-updated',
            'logdrain_axiom_api_key' => 'a04-axiom-key-2',
            'logdrain_newrelic_base_uri' => 'https://log-api.eu.newrelic.com',
            'logdrain_cloudwatch_stream_prefix' => 'a04-updated-',
        ]),
    ],
    [
        'name' => 'update-log-drains-invalid',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $writeDeploy,
        'body' => $json(['is_logdrain_newrelic_enabled' => 'yes', 'unexpected' => 'value']),
    ],
    [
        'name' => 'update-log-drains-cloudwatch-conflict',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $writeDeploy,
        'body' => $json(['is_logdrain_cloudwatch_enabled' => true]),
    ],
    [
        'name' => 'update-log-drains-cloudwatch',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $writeDeploy,
        'body' => $json([
            'is_logdrain_axiom_enabled' => false,
            'is_logdrain_cloudwatch_enabled' => true,
            'logdrain_cloudwatch_region' => 'eu-west-1',
            'logdrain_cloudwatch_group' => '/coolify/a04',
        ]),
    ],
    [
        'name' => 'update-log-drains-invalid-custom',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $writeDeploy,
        'body' => $json([
            'is_logdrain_custom_enabled' => true,
            'logdrain_custom_config' => "[INPUT]\n    Name lua\n",
        ]),
    ],
    [
        'name' => 'update-log-drains-invalid-hostname',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $writeDeploy,
        'body' => $json(['logdrain_axiom_domain' => 'bad host']),
    ],
    [
        'name' => 'update-log-drains-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.other_server}}/log-drains',
        'headers' => $writeDeploy,
        'body' => $json(['logdrain_cloudwatch_stream_prefix' => 'x-']),
    ],
    [
        'name' => 'update-log-drains-without-ability',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $read,
        'body' => '{}',
    ],
    [
        'name' => 'update-log-drains-without-deploy',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => $write,
        'body' => '{}',
    ],
    [
        'name' => 'update-log-drains-without-token',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/log-drains',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],

    // Docker registries -----------------------------------------------------
    [
        'name' => 'list-registries',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/registries',
        'headers' => $sensitive,
    ],
    [
        'name' => 'list-registries-without-sensitive-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/registries',
        'headers' => $read,
    ],
    [
        'name' => 'list-registries-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/registries',
        'headers' => ['Accept' => 'application/json'],
    ],
    [
        'name' => 'list-registries-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/registries',
        'headers' => $sensitive,
    ],
    [
        'name' => 'login-registry-not-functional',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/registries',
        'headers' => $writeDeploy,
        'body' => $json(['registry' => 'ghcr.io', 'username' => 'octocat', 'password' => 'registry-token']),
    ],
    [
        'name' => 'login-registry-invalid',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/registries',
        'headers' => $writeDeploy,
        'body' => $json(['registry' => 'https://bad_registry/x', 'username' => 'octo cat', 'password' => '']),
    ],
    [
        'name' => 'login-registry-extra-field',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/registries',
        'headers' => $writeDeploy,
        'body' => $json(['registry' => 'ghcr.io', 'username' => 'octocat', 'password' => 'registry-token', 'unexpected' => 'x']),
    ],
    [
        'name' => 'login-registry-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/registries',
        'headers' => $writeDeploy,
        'body' => $json(['registry' => 'ghcr.io', 'username' => 'octocat', 'password' => 'registry-token']),
    ],
    [
        'name' => 'login-registry-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/registries',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => '{}',
    ],
    [
        'name' => 'check-registry-not-functional',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/registries/ghcr.io/check',
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-registry-invalid',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/registries/Bad_Registry/check',
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-registry-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/registries/ghcr.io/check',
        'headers' => $writeDeploy,
    ],
    [
        'name' => 'check-registry-without-ability',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.server}}/registries/ghcr.io/check',
        'headers' => $read,
    ],
    [
        'name' => 'logout-registry-not-functional',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.server}}/registries/ghcr.io',
        'headers' => $delete,
    ],
    [
        'name' => 'logout-registry-invalid',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.server}}/registries/Bad_Registry',
        'headers' => $delete,
    ],
    [
        'name' => 'logout-registry-of-another-team',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.other_server}}/registries/ghcr.io',
        'headers' => $delete,
    ],
    [
        'name' => 'logout-registry-without-delete-ability',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.server}}/registries/ghcr.io',
        'headers' => $read,
    ],
    [
        'name' => 'logout-registry-without-token',
        'method' => 'DELETE',
        'path' => '/api/v1/servers/{{ids.server}}/registries/ghcr.io',
        'headers' => ['Accept' => 'application/json'],
    ],
];
