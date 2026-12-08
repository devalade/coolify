<?php

/**
 * Records the HTTP exchanges and the results of the PHP cloud provider
 * services into the JSON fixtures the Go port replays.
 *
 * Run from the repository root:
 *   php go/internal/cloud/testdata/x01/record.php
 *
 * It needs the PHP app's vendor directory. Every scenario runs the real
 * service against a scripted HTTP client, so a fixture changes only when the
 * PHP behavior changes.
 */

declare(strict_types=1);

require getenv('COOLIFY_VENDOR') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

$basePath = getenv('COOLIFY_BASE_PATH') ?: dirname(__DIR__, 5);

$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Exceptions\CloudProviderApiException;
use App\Exceptions\RateLimitException;
use App\Services\DigitalOceanService;
use App\Services\HetznerService;
use App\Services\HostingerService;
use App\Services\VultrService;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Sleep;

config([
    'app.key' => 'base64:'.base64_encode('x01cloudprovider0123456789abc'),
    'cache.default' => 'array',
]);

Sleep::fake();

$dir = __DIR__;

function x01Write(string $name, mixed $value): void
{
    global $dir;

    $json = json_encode($value, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    file_put_contents($dir.'/'.$name, $json."\n");
    fwrite(STDERR, "wrote {$name}\n");
}

/** Request headers the port must reproduce; transport noise is dropped. */
function x01RequestHeaders(array $headers): array|object
{
    $dropped = ['user-agent', 'host', 'content-length', 'accept-encoding', 'connection'];

    $kept = [];
    foreach ($headers as $name => $values) {
        if (in_array(strtolower($name), $dropped, true)) {
            continue;
        }
        $kept[strtolower($name)] = is_array($values) ? end($values) : $values;
    }
    ksort($kept);

    return $kept === [] ? new stdClass : $kept;
}

/**
 * Runs $call against a scripted HTTP client and returns the recorded exchanges
 * and the result.
 *
 * The fake is installed once: Laravel's Http::fake() merges callbacks instead
 * of replacing them, so the queue has to live in the script's globals.
 */
function x01Record(string $name, array $responses, callable $call): array
{
    $GLOBALS['x01Responses'] = $responses;
    $GLOBALS['x01Exchanges'] = [];

    $want = null;
    $error = null;
    try {
        $want = $call();
    } catch (Throwable $exception) {
        $error = ['class' => $exception::class, 'message' => $exception->getMessage(), 'code' => $exception->getCode()];

        if ($exception instanceof CloudProviderApiException) {
            $error['provider'] = $exception->provider;
            $error['status'] = $exception->status;
            $error['error_code'] = $exception->errorCode;
            $error['invalid_fields'] = $exception->invalidFields;
            $error['safe_message'] = $exception->safeMessage();
        }
        if ($exception instanceof RateLimitException) {
            $error['retry_after'] = $exception->retryAfter;
        }
    }

    return [
        'name' => $name,
        'exchanges' => $GLOBALS['x01Exchanges'],
        'want' => $want,
        'error' => $error,
    ];
}

function x01Json(?array $body, int $status = 200, array $headers = []): array
{
    return [
        'status' => $status,
        'headers' => ['Content-Type' => 'application/json'] + $headers,
        'body' => $body === null ? '' : json_encode($body, JSON_UNESCAPED_SLASHES),
    ];
}

$GLOBALS['x01Responses'] = [];
$GLOBALS['x01Exchanges'] = [];

Http::fake(function ($request) {
    $spec = $GLOBALS['x01Responses'][count($GLOBALS['x01Exchanges'])] ?? null;

    if ($spec === null) {
        throw new RuntimeException("unexpected request: {$request->method()} {$request->url()}");
    }

    $GLOBALS['x01Exchanges'][] = [
        'method' => $request->method(),
        'url' => $request->url(),
        'headers' => x01RequestHeaders($request->headers()),
        'body' => $request->body(),
        'status' => $spec['status'],
        'response_headers' => $spec['headers'],
        'response_body' => $spec['body'],
    ];

    return Http::response($spec['body'], $spec['status'], $spec['headers']);
});

$scenarios = [];

$hetzner = fn (): HetznerService => new HetznerService('hetzner-secret');
$digitalOcean = fn (): DigitalOceanService => new DigitalOceanService('do-secret');
$vultr = fn (): VultrService => new VultrService('vultr-secret');
$hostinger = fn (): HostingerService => new HostingerService('hostinger-secret');

// ---------------------------------------------------------------------------
// Hetzner
// ---------------------------------------------------------------------------

$scenarios[] = x01Record('hetzner_locations_paginated', [
    x01Json(['locations' => [['id' => 1, 'name' => 'fsn1']], 'meta' => ['pagination' => ['next_page' => 2]]]),
    x01Json(['locations' => [['id' => 2, 'name' => 'nbg1']], 'meta' => ['pagination' => ['next_page' => null]]]),
], fn () => $hetzner()->getLocations());

$serverTypes = [
    ['id' => 1, 'name' => 'deprecated-type', 'deprecated' => true, 'locations' => [['name' => 'fsn1', 'available' => true]]],
    ['id' => 2, 'name' => 'cx22', 'deprecated' => false, 'locations' => [
        ['name' => 'fsn1', 'available' => true],
        ['name' => 'nbg1', 'available' => false],
        ['name' => 'hel1', 'deprecation' => ['announced' => '2026-01-01']],
    ]],
    ['id' => 3, 'name' => 'out-of-stock', 'deprecated' => false, 'locations' => [['name' => 'ash', 'available' => false]]],
    ['id' => 4, 'name' => 'mixed', 'deprecated' => false, 'locations' => [
        ['name' => 'fsn1', 'available' => true],
        ['name' => 'ash', 'available' => false],
    ]],
];

$scenarios[] = x01Record('hetzner_server_types_filter', [
    x01Json(['server_types' => $serverTypes, 'meta' => ['pagination' => ['next_page' => null]]]),
], fn () => $hetzner()->getServerTypes());

$scenarios[] = x01Record('hetzner_server_types_location_out_of_stock', [
    x01Json(['server_types' => $serverTypes, 'meta' => ['pagination' => ['next_page' => null]]]),
], fn () => $hetzner()->getServerTypes('ash', true));

$createServerParams = [
    'name' => 'coolify-1',
    'server_type' => 'cx22',
    'image' => 'ubuntu-24.04',
    'location' => 'fsn1',
    'start_after_create' => true,
];
$scenarios[] = x01Record('hetzner_create_server', [
    x01Json(['server' => [
        'id' => 42,
        'status' => 'initializing',
        'public_net' => ['ipv4' => ['ip' => '1.2.3.4'], 'ipv6' => ['ip' => '2a01:4f8:c016:bd23::/64']],
    ]]),
], fn () => $hetzner()->createServer($createServerParams));

$scenarios[] = x01Record('hetzner_upload_ssh_key', [
    x01Json(['ssh_key' => ['id' => 7, 'name' => 'coolify', 'public_key' => 'ssh-ed25519 AAAAC3Nza coolify']]),
], fn () => $hetzner()->uploadSshKey('coolify', 'ssh-ed25519 AAAAC3Nza coolify'));

$scenarios[] = x01Record('hetzner_get_server', [
    x01Json(['server' => ['id' => 42, 'status' => 'running']]),
], fn () => $hetzner()->getServer(42));

$scenarios[] = x01Record('hetzner_images_system_type', [
    x01Json(['images' => [['id' => 1, 'name' => 'ubuntu-24.04']], 'meta' => ['pagination' => ['next_page' => null]]]),
], fn () => $hetzner()->getImages());

$scenarios[] = x01Record('hetzner_delete_server', [
    x01Json([]),
], fn () => $hetzner()->deleteServer(42));

$scenarios[] = x01Record('hetzner_rate_limit_retry_after', [
    x01Json(['error' => ['code' => 'rate_limit_exceeded', 'message' => 'rate limit exceeded']], 429, ['Retry-After' => '17']),
    x01Json(['error' => ['code' => 'rate_limit_exceeded', 'message' => 'rate limit exceeded']], 429, ['Retry-After' => '17']),
    x01Json(['error' => ['code' => 'rate_limit_exceeded', 'message' => 'rate limit exceeded']], 429, ['Retry-After' => '17']),
], fn () => $hetzner()->getServers());

$scenarios[] = x01Record('hetzner_validation_error', [
    x01Json(['error' => [
        'code' => 'invalid_input',
        'message' => 'invalid input in field name',
        'details' => ['fields' => [['name' => 'name'], ['name' => 'ssh_keys[0]']]],
    ]], 422),
], fn () => $hetzner()->createServer($createServerParams));

$scenarios[] = x01Record('hetzner_server_error_get_retries', [
    x01Json(['error' => ['code' => 'service_error', 'message' => 'down']], 500),
    x01Json(['locations' => [['id' => 1, 'name' => 'fsn1']], 'meta' => ['pagination' => ['next_page' => null]]]),
], fn () => $hetzner()->getLocations());

$scenarios[] = x01Record('hetzner_server_error_post_not_retried', [
    x01Json(['error' => ['code' => 'service_error', 'message' => 'down']], 500),
], fn () => $hetzner()->createServer($createServerParams));

$serversForIp = [
    'servers' => [
        ['id' => 7, 'status' => 'running', 'public_net' => ['ipv4' => ['ip' => '1.2.3.4'], 'ipv6' => ['ip' => '2a01:4f8:c016:bd23::/64']]],
        ['id' => 8, 'status' => 'running', 'public_net' => ['ipv4' => ['ip' => '5.6.7.8'], 'ipv6' => ['ip' => '2a01:4f8:aaaa:bbbb::/64']]],
    ],
    'meta' => ['pagination' => ['next_page' => null]],
];

$scenarios[] = x01Record('hetzner_find_server_by_ipv6_network', [
    x01Json($serversForIp),
], fn () => $hetzner()->findServerByIp('2A01:04F8:C016:BD23::0009'));

$scenarios[] = x01Record('hetzner_find_server_by_ipv4', [
    x01Json($serversForIp),
], fn () => $hetzner()->findServerByIp(' 5.6.7.8 '));

$scenarios[] = x01Record('hetzner_find_server_by_ip_missing', [
    x01Json($serversForIp),
], fn () => $hetzner()->findServerByIp('9.9.9.9'));

// ---------------------------------------------------------------------------
// DigitalOcean
// ---------------------------------------------------------------------------

$scenarios[] = x01Record('digitalocean_regions_filtered_paginated', [
    x01Json([
        'regions' => [
            ['slug' => 'nyc1', 'available' => true],
            ['slug' => 'sfo1', 'available' => false],
        ],
        'links' => ['pages' => ['next' => 'https://api.digitalocean.com/v2/regions?page=2&per_page=50']],
    ]),
    x01Json([
        'regions' => [['slug' => 'fra1', 'available' => true], ['slug' => 'ams9', 'available' => false]],
        'links' => ['pages' => []],
    ]),
], fn () => $digitalOcean()->getRegions());

$scenarios[] = x01Record('digitalocean_sizes_filtered', [
    x01Json([
        'sizes' => [['slug' => 's-1vcpu-1gb'], ['slug' => 's-2vcpu-2gb'], ['slug' => 'gone']],
        'links' => ['pages' => []],
    ]),
], fn () => $digitalOcean()->getSizes());

$scenarios[] = x01Record('digitalocean_images_public_only', [
    x01Json([
        'images' => [
            ['id' => 1, 'slug' => 'ubuntu-24-04-x64', 'public' => true],
            ['id' => 2, 'slug' => 'private-image', 'public' => false],
        ],
        'links' => ['pages' => []],
    ]),
], fn () => $digitalOcean()->getImages());

$dropletParams = [
    'name' => 'coolify-1',
    'region' => 'fra1',
    'size' => 's-1vcpu-1gb',
    'image' => 'ubuntu-24-04-x64',
    'ssh_keys' => [123],
];
$scenarios[] = x01Record('digitalocean_create_droplet', [
    x01Json(['droplet' => ['id' => 99, 'status' => 'new']]),
], fn () => $digitalOcean()->createDroplet($dropletParams));

$scenarios[] = x01Record('digitalocean_get_droplet', [
    x01Json(['droplet' => [
        'id' => 99,
        'status' => 'active',
        'networks' => [
            'v4' => [['ip_address' => '10.0.0.2', 'type' => 'private'], ['ip_address' => '5.6.7.8', 'type' => 'public']],
            'v6' => [['ip_address' => '2001:db8::2', 'type' => 'public']],
        ],
    ]]),
], fn () => $digitalOcean()->getDroplet(99));

$dropletNetworks = [
    'id' => 99,
    'networks' => [
        'v4' => [['ip_address' => '5.6.7.8', 'type' => 'public']],
        'v6' => [['ip_address' => '2001:db8::2', 'type' => 'public']],
    ],
];
$scenarios[] = x01Record('digitalocean_public_ip_preference', [], fn () => [
    'ipv4' => $digitalOcean()->getPublicIpAddress($dropletNetworks),
    'ipv6_when_v4_disabled' => $digitalOcean()->getPublicIpAddress($dropletNetworks, false),
    'none_when_both_disabled' => $digitalOcean()->getPublicIpAddress($dropletNetworks, false, false),
]);

$scenarios[] = x01Record('digitalocean_find_droplet_by_ip', [
    x01Json([
        'droplets' => [
            ['id' => 98, 'networks' => ['v4' => [['ip_address' => '5.5.5.5']], 'v6' => []]],
            ['id' => 99, 'networks' => ['v4' => [['ip_address' => '5.6.7.8']], 'v6' => [['ip_address' => '2001:db8::2']]]],
        ],
        'links' => ['pages' => []],
    ]),
], fn () => $digitalOcean()->findDropletByIp('2001:db8::2'));

$scenarios[] = x01Record('digitalocean_rate_limit', [
    x01Json(['id' => 'too_many_requests', 'message' => 'API Rate limit exceeded'], 429, ['Retry-After' => '12']),
    x01Json(['id' => 'too_many_requests', 'message' => 'API Rate limit exceeded'], 429, ['Retry-After' => '12']),
    x01Json(['id' => 'too_many_requests', 'message' => 'API Rate limit exceeded'], 429, ['Retry-After' => '12']),
], fn () => $digitalOcean()->getAccount());

$scenarios[] = x01Record('digitalocean_not_found', [
    x01Json(['id' => 'not_found', 'message' => 'The resource you requested could not be found.'], 404),
    x01Json(['id' => 'not_found', 'message' => 'The resource you requested could not be found.'], 404),
    x01Json(['id' => 'not_found', 'message' => 'The resource you requested could not be found.'], 404),
], fn () => $digitalOcean()->getDroplet(99));

$scenarios[] = x01Record('digitalocean_create_droplet_retried_on_rejection', [
    x01Json(['id' => 'unprocessable_entity', 'message' => 'Invalid size'], 422),
    x01Json(['id' => 'unprocessable_entity', 'message' => 'Invalid size'], 422),
    x01Json(['id' => 'unprocessable_entity', 'message' => 'Invalid size'], 422),
], fn () => $digitalOcean()->createDroplet($dropletParams));

$scenarios[] = x01Record('digitalocean_upload_ssh_key', [
    x01Json(['ssh_key' => ['id' => 123, 'name' => 'coolify', 'public_key' => 'ssh-ed25519 AAAAC3Nza coolify']]),
], fn () => $digitalOcean()->uploadSshKey('coolify', 'ssh-ed25519 AAAAC3Nza coolify'));

$scenarios[] = x01Record('digitalocean_wait_for_public_ip', [
    x01Json(['droplet' => ['id' => 99, 'status' => 'new', 'networks' => ['v4' => [], 'v6' => []]]]),
    x01Json(['droplet' => ['id' => 99, 'status' => 'active', 'networks' => [
        'v4' => [['ip_address' => '5.6.7.8', 'type' => 'public']],
        'v6' => [],
    ]]]),
], fn () => $digitalOcean()->waitForPublicIp(['id' => 99, 'networks' => ['v4' => [], 'v6' => []]], attempts: 2));

$scenarios[] = x01Record('digitalocean_delete_droplet', [
    x01Json(null, 204),
], fn () => $digitalOcean()->deleteDroplet(99));

// ---------------------------------------------------------------------------
// Vultr
// ---------------------------------------------------------------------------

$scenarios[] = x01Record('vultr_plans_cursor_pagination', [
    x01Json([
        'plans' => [['id' => 'vc2-1c-1gb']],
        'meta' => ['links' => ['next' => 'https://api.vultr.com/v2/plans?cursor=cursor-2&per_page=100']],
    ]),
    x01Json([
        'plans' => [['id' => 'vc2-2c-2gb']],
        'meta' => ['links' => ['next' => '']],
    ]),
], fn () => $vultr()->getPlans());

$instanceParams = [
    'region' => 'fra',
    'plan' => 'vc2-1c-1gb',
    'os_id' => 1743,
    'label' => 'coolify-1',
    'user_data' => "#!/bin/bash\necho hi\n",
];
$scenarios[] = x01Record('vultr_create_instance_base64', [
    x01Json(['instance' => ['id' => 'cb676a46-66fd-4dfb-b839-443f2e6c0b60', 'status' => 'pending']]),
], fn () => $vultr()->createInstance($instanceParams));

$instanceForIp = ['id' => 'i-1', 'power_status' => 'running', 'status' => 'active', 'main_ip' => '0.0.0.0', 'v6_main_ip' => '2001:db8::5'];
$scenarios[] = x01Record('vultr_public_ip_logic', [], fn () => [
    'ipv6_when_v4_unusable' => $vultr()->getPublicIp($instanceForIp),
    'ipv6_disabled' => $vultr()->getPublicIp($instanceForIp, false, false),
    'ipv4' => $vultr()->getPublicIp(['id' => 'i-2', 'main_ip' => '5.6.7.9', 'v6_main_ip' => '::']),
]);

$scenarios[] = x01Record('vultr_get_instance', [
    x01Json(['instance' => ['id' => 'i-1', 'status' => 'active', 'main_ip' => '5.6.7.9']]),
], fn () => $vultr()->getInstance('i-1'));

$scenarios[] = x01Record('vultr_upload_ssh_key', [
    x01Json(['ssh_key' => ['id' => 'key-1', 'name' => 'coolify', 'ssh_key' => 'ssh-ed25519 AAAAC3Nza coolify']]),
], fn () => $vultr()->uploadSshKey('coolify', 'ssh-ed25519 AAAAC3Nza coolify'));

$scenarios[] = x01Record('vultr_rate_limit', [
    x01Json(['error' => 'rate limited'], 429, ['Retry-After' => '9']),
    x01Json(['error' => 'rate limited'], 429, ['Retry-After' => '9']),
    x01Json(['error' => 'rate limited'], 429, ['Retry-After' => '9']),
], fn () => $vultr()->getRegions());

$scenarios[] = x01Record('vultr_api_error', [
    x01Json(['error' => 'Invalid plan'], 400),
    x01Json(['error' => 'Invalid plan'], 400),
    x01Json(['error' => 'Invalid plan'], 400),
], fn () => $vultr()->createInstance($instanceParams));

$scenarios[] = x01Record('vultr_find_instance_by_ip', [
    x01Json([
        'instances' => [
            ['id' => 'i-1', 'main_ip' => '5.6.7.9', 'v6_main_ip' => '::'],
            ['id' => 'i-2', 'main_ip' => '0.0.0.0', 'v6_main_ip' => '2001:db8::5'],
        ],
        'meta' => ['links' => ['next' => '']],
    ]),
], fn () => $vultr()->findInstanceByIp('2001:db8::5'));

// ---------------------------------------------------------------------------
// Hostinger
// ---------------------------------------------------------------------------

$scenarios[] = x01Record('hostinger_catalog_filter', [
    x01Json([
        ['id' => 'hostinger-vps-kvm1', 'name' => 'KVM 1'],
        ['id' => 'hostinger-vps-kvm2', 'name' => 'KVM 2'],
        ['id' => 'hostinger-vps-game-panel-1', 'name' => 'Game Panel 1'],
        'not-an-item',
    ]),
], fn () => $hostinger()->getCatalogItems());

$purchaseParams = [
    'item_id' => 'hostinger-vps-kvm1',
    'setup' => ['hostname' => 'coolify-1', 'template_id' => 1000, 'public_key_ids' => [3]],
];
$scenarios[] = x01Record('hostinger_purchase_strips_short_hostname', [
    x01Json([]),
    x01Json(['virtual_machine' => ['id' => 5, 'state' => 'running', 'ipv4' => [['address' => '5.6.7.9']]]]),
], fn () => $hostinger()->purchaseVirtualMachine($purchaseParams));

$scenarios[] = x01Record('hostinger_purchase_pending_payment', [
    x01Json([]),
    x01Json(['id' => 88, 'subscription_id' => 'sub-1', 'status' => 'pending', 'message' => '']),
], fn () => $hostinger()->purchaseVirtualMachine($purchaseParams));

$scenarios[] = x01Record('hostinger_attach_public_keys', [
    x01Json(['data' => [['id' => 3], ['id' => 4]]]),
], fn () => $hostinger()->attachPublicKeys(5, ['3', '4']));

$virtualMachineForIp = ['id' => 5, 'ipv4' => [['address' => ''], ['address' => '5.6.7.9']], 'ipv6' => [['address' => '2001:db8::9']]];
$scenarios[] = x01Record('hostinger_public_ip', [], fn () => [
    'ipv4' => $hostinger()->getPublicIpAddress($virtualMachineForIp),
    'ipv6' => $hostinger()->getPublicIpAddress(['id' => 6, 'ipv4' => [], 'ipv6' => [['address' => '2001:db8::9']]]),
    'none' => $hostinger()->getPublicIpAddress(['id' => 7, 'ipv4' => [], 'ipv6' => []]),
]);

$scenarios[] = x01Record('hostinger_get_virtual_machine', [
    x01Json(['id' => 5, 'state' => 'running']),
], fn () => $hostinger()->getVirtualMachine(5));

$scenarios[] = x01Record('hostinger_api_error', [
    x01Json(['error' => 'VPS is already running'], 422),
], fn () => $hostinger()->startVirtualMachine(5));

$scenarios[] = x01Record('hostinger_start_virtual_machine', [
    x01Json(['id' => 5, 'state' => 'starting']),
], fn () => $hostinger()->startVirtualMachine(5));

$scenarios[] = x01Record('hostinger_disable_auto_renewal', [
    x01Json(['id' => 'sub-1', 'auto_renewal' => false]),
], fn () => $hostinger()->disableAutoRenewal('sub-1'));

$scenarios[] = x01Record('hostinger_find_virtual_machine_by_ip', [
    x01Json([
        ['id' => 5, 'ipv4' => [['address' => '5.6.7.9']], 'ipv6' => []],
        ['id' => 6, 'ipv4' => [], 'ipv6' => [['address' => '2001:db8::9']]],
    ]),
], fn () => $hostinger()->findVirtualMachineByIp('2001:db8::9'));

x01Write('scenarios.json', ['scenarios' => $scenarios]);
