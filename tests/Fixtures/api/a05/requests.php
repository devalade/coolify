<?php

/**
 * Requests of the Sentinel and server settings area (task A-05).
 *
 * Reads come before writes. The state-changing cases come after the reads of
 * the same server: the Sentinel settings update changes the row that the GET
 * returned, the Cloudflare cases enable and then disable the tunnel, and the
 * image scanning cases turn the scanner on and off.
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
$memberRead = [
    'Accept' => 'application/json',
    'Authorization' => 'Bearer {{tokens.member_read}}',
];
$guest = ['Accept' => 'application/json'];

$json = static fn (array $value): string => (string) json_encode($value, JSON_UNESCAPED_SLASHES);

return [
    // Sentinel settings ------------------------------------------------------
    [
        'name' => 'get-server-sentinel',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-sentinel-sensitive',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $sensitive,
    ],
    [
        'name' => 'get-server-sentinel-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $guest,
    ],
    [
        'name' => 'get-server-sentinel-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'get-server-sentinel-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/sentinel',
        'headers' => $read,
    ],
    [
        'name' => 'update-server-sentinel',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $writeDeploy,
        'body' => $json([
            'is_metrics_enabled' => true,
            'is_sentinel_debug_enabled' => true,
            'sentinel_metrics_refresh_rate_seconds' => 30,
            'sentinel_metrics_history_days' => 14,
            'sentinel_push_interval_seconds' => 120,
            'sentinel_custom_url' => 'https://sentinel-a05.example.com',
            'traffic_topn' => 100,
            'traffic_sample_threshold' => 5,
            'traffic_retention_1h_days' => 7,
            'traffic_retention_1d_days' => 180,
            'is_geoip_enabled' => false,
            'geoip_refresh_days' => 60,
            'traffic_ip_mode' => 'anonymized',
        ]),
    ],
    [
        'name' => 'update-server-sentinel-sensitive',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write_deploy_sensitive}}',
            'Content-Type' => 'application/json',
        ],
        'body' => $json([
            'sentinel_token' => 'a05.sentinel-token_2',
            'sentinel_custom_url' => 'https://sentinel-a05.example.com/push',
            'geoip_maxmind_license_key' => 'a05-geoip-key-2',
        ]),
    ],
    [
        'name' => 'get-server-sentinel-sensitive-after-update',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $sensitive,
    ],
    [
        'name' => 'update-server-sentinel-clears-nullable',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{tokens.write_deploy_sensitive}}',
            'Content-Type' => 'application/json',
        ],
        'body' => $json([
            'sentinel_custom_url' => '',
            'geoip_maxmind_license_key' => '',
        ]),
    ],
    [
        'name' => 'update-server-sentinel-invalid',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $writeDeploy,
        'body' => $json([
            'is_metrics_enabled' => 'maybe',
            'sentinel_metrics_refresh_rate_seconds' => 0,
            'sentinel_push_interval_seconds' => 5,
            'sentinel_custom_url' => 'not a url',
            'traffic_topn' => 5000,
            'traffic_retention_1h_days' => 400,
            'geoip_refresh_days' => 0,
            'traffic_ip_mode' => 'sometimes',
            'unexpected' => true,
        ]),
    ],
    [
        'name' => 'update-server-sentinel-invalid-token',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $writeDeploy,
        'body' => $json(['sentinel_token' => 'bad token!']),
    ],
    [
        'name' => 'update-server-sentinel-empty',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $writeDeploy,
        'body' => '{}',
    ],
    [
        'name' => 'update-server-sentinel-without-write',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $read,
        'body' => $json(['is_metrics_enabled' => true]),
    ],
    [
        'name' => 'update-server-sentinel-without-deploy',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => $write,
        'body' => $json(['is_metrics_enabled' => true]),
    ],
    [
        'name' => 'update-server-sentinel-without-token',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.server}}/sentinel',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => $json(['is_metrics_enabled' => true]),
    ],
    [
        'name' => 'update-server-sentinel-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.other_server}}/sentinel',
        'headers' => $writeDeploy,
        'body' => $json(['is_metrics_enabled' => true]),
    ],

    // Cloudflare tunnel ------------------------------------------------------
    [
        'name' => 'get-server-cloudflare-tunnel',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-cloudflare-tunnel-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel',
        'headers' => $guest,
    ],
    [
        'name' => 'get-server-cloudflare-tunnel-without-read-ability',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel',
        'headers' => ['Accept' => 'application/json', 'Authorization' => 'Bearer {{tokens.write}}'],
    ],
    [
        'name' => 'get-server-cloudflare-tunnel-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/cloudflare-tunnel',
        'headers' => $read,
    ],
    [
        'name' => 'update-server-cloudflare-tunnel-missing-field',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel',
        'headers' => $write,
        'body' => $json(['unexpected' => true]),
    ],
    [
        'name' => 'update-server-cloudflare-tunnel-invalid',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel',
        'headers' => $write,
        'body' => $json(['is_cloudflare_tunnel' => 'yes']),
    ],
    [
        'name' => 'update-server-cloudflare-tunnel-localhost',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.local_server}}/cloudflare-tunnel',
        'headers' => $write,
        'body' => $json(['is_cloudflare_tunnel' => true]),
    ],
    [
        'name' => 'update-server-cloudflare-tunnel-without-write',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel',
        'headers' => $read,
        'body' => $json(['is_cloudflare_tunnel' => true]),
    ],
    [
        'name' => 'update-server-cloudflare-tunnel-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.other_server}}/cloudflare-tunnel',
        'headers' => $write,
        'body' => $json(['is_cloudflare_tunnel' => true]),
    ],
    [
        'name' => 'update-server-cloudflare-tunnel-without-token',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => $json(['is_cloudflare_tunnel' => true]),
    ],
    [
        'name' => 'update-server-cloudflare-tunnel-enable',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel',
        'headers' => $write,
        'body' => $json(['is_cloudflare_tunnel' => true]),
    ],
    [
        'name' => 'enable-server-cloudflare-tunnel',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel/enable',
        'headers' => $write,
    ],
    [
        'name' => 'disable-server-cloudflare-tunnel',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel/disable',
        'headers' => $write,
    ],
    [
        'name' => 'disable-server-cloudflare-tunnel-without-previous-ip',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.cloudflare_noprev_server}}/cloudflare-tunnel/disable',
        'headers' => $write,
    ],
    [
        'name' => 'enable-server-cloudflare-tunnel-localhost',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.local_server}}/cloudflare-tunnel/enable',
        'headers' => $write,
    ],
    [
        'name' => 'enable-server-cloudflare-tunnel-of-another-team',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.other_server}}/cloudflare-tunnel/enable',
        'headers' => $write,
    ],
    [
        'name' => 'enable-server-cloudflare-tunnel-without-token',
        'method' => 'POST',
        'path' => '/api/v1/servers/{{ids.cloudflare_server}}/cloudflare-tunnel/enable',
        'headers' => $guest,
    ],

    // Image scanning ---------------------------------------------------------
    [
        'name' => 'get-server-image-scanning',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $read,
    ],
    [
        'name' => 'get-server-image-scanning-as-member',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $memberRead,
    ],
    [
        'name' => 'get-server-image-scanning-without-token',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $guest,
    ],
    [
        'name' => 'get-server-image-scanning-of-another-team',
        'method' => 'GET',
        'path' => '/api/v1/servers/{{ids.other_server}}/image-scanning',
        'headers' => $read,
    ],
    [
        'name' => 'update-server-image-scanning-limits',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $write,
        'body' => $json([
            'image_scan_memory_mb' => 2048,
            'image_scan_syft_timeout' => 1200,
            'image_scan_grype_timeout' => 300,
            'image_scan_cpus' => 2,
        ]),
    ],
    [
        'name' => 'update-server-image-scanning-invalid',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $write,
        'body' => $json([
            'image_scan_memory_mb' => 16384,
            'image_scan_syft_timeout' => 100,
            'image_scan_cpus' => 16,
            'image_scan_grype_timeout' => 'soon',
            'unexpected' => true,
        ]),
    ],
    [
        'name' => 'update-server-image-scanning-no-fields',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $write,
        'body' => $json(['unexpected' => true]),
    ],
    [
        'name' => 'update-server-image-scanning-without-write',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $read,
        'body' => $json(['is_image_scan_enabled' => true]),
    ],
    [
        'name' => 'update-server-image-scanning-of-another-team',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.other_server}}/image-scanning',
        'headers' => $write,
        'body' => $json(['is_image_scan_enabled' => true]),
    ],
    [
        'name' => 'update-server-image-scanning-without-token',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => $json(['is_image_scan_enabled' => true]),
    ],
    [
        'name' => 'update-server-image-scanning-transferred-server',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.transferred_server}}/image-scanning',
        'headers' => $write,
        'body' => $json(['is_image_scan_enabled' => true]),
    ],
    [
        'name' => 'update-server-image-scanning-enable',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $write,
        'body' => $json(['is_image_scan_enabled' => true]),
    ],
    [
        'name' => 'update-server-image-scanning-disable',
        'method' => 'PATCH',
        'path' => '/api/v1/servers/{{ids.scan_server}}/image-scanning',
        'headers' => $write,
        'body' => $json(['is_image_scan_enabled' => false]),
    ],

    // Sentinel push ----------------------------------------------------------
    [
        'name' => 'sentinel-push-without-token',
        'method' => 'POST',
        'path' => '/api/v1/sentinel/push',
        'headers' => ['Accept' => 'application/json', 'Content-Type' => 'application/json'],
        'body' => $json(['containers' => []]),
    ],
    [
        'name' => 'sentinel-push-invalid-token',
        'method' => 'POST',
        'path' => '/api/v1/sentinel/push',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer not-an-encrypted-value',
            'Content-Type' => 'application/json',
        ],
        'body' => $json(['containers' => []]),
    ],
    [
        'name' => 'sentinel-push-unknown-server',
        'method' => 'POST',
        'path' => '/api/v1/sentinel/push',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{sentinel.unknown_server_token}}',
            'Content-Type' => 'application/json',
        ],
        'body' => $json(['containers' => []]),
    ],
    [
        'name' => 'sentinel-push-server-not-functional',
        'method' => 'POST',
        'path' => '/api/v1/sentinel/push',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{sentinel.not_functional_token}}',
            'Content-Type' => 'application/json',
        ],
        'body' => $json(['containers' => []]),
    ],
    [
        'name' => 'sentinel-push-token-mismatch',
        'method' => 'POST',
        'path' => '/api/v1/sentinel/push',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{sentinel.mismatch_token}}',
            'Content-Type' => 'application/json',
        ],
        'body' => $json(['containers' => []]),
    ],
    [
        'name' => 'sentinel-push-invalid-payload',
        'method' => 'POST',
        'path' => '/api/v1/sentinel/push',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{sentinel.token}}',
            'Content-Type' => 'application/json',
        ],
        'body' => $json(['containers' => 'everywhere']),
    ],
    [
        'name' => 'sentinel-push',
        'method' => 'POST',
        'path' => '/api/v1/sentinel/push',
        'headers' => [
            'Accept' => 'application/json',
            'Authorization' => 'Bearer {{sentinel.token}}',
            'Content-Type' => 'application/json',
        ],
        'body' => $json([
            'containers' => [],
            'snapshot' => ['complete' => true],
            'filesystem_usage_root' => ['used_percentage' => 10],
        ]),
    ],
];
