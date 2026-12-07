<?php

/**
 * Builds the M-04 model rows (cloud provider tokens, cloud-init scripts, DNS
 * zones, managed DNS records and their references) with the real PHP models
 * and casts. The Go test inserts the raw attributes, reads them through its
 * models, updates them, and asks verify_rows.php to read the rows back through
 * these same models.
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

require $autoload;

$basePath = dirname($autoload, 2);
$app = require $basePath.'/bootstrap/app.php';
$app->make(Illuminate\Contracts\Console\Kernel::class)->bootstrap();

use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\DnsProviderZone;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\ManagedDnsRecordReference;
use App\Models\Server;
use App\Models\Team;

$createdAt = '2026-02-03 04:05:06';

$team = new Team;
$team->forceFill([
    'id' => 9,
    'name' => 'Analytical Engines Team',
    'description' => 'Owns the DNS records',
    'personal_team' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$integrationToken = new IntegrationToken;
$integrationToken->forceFill([
    'id' => 21,
    'uuid' => 'integrationtoken00021',
    'team_id' => 9,
    'provider' => 'cloudflare',
    'name' => 'Edge token',
    'token' => 'cf-secret',
    'capabilities' => ['dns'],
    'metadata' => ['automatic_dns' => true],
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$hetznerToken = new CloudProviderToken;
$hetznerToken->forceFill([
    'id' => 31,
    'uuid' => 'cloudtokenpublicid0031',
    'team_id' => 9,
    'provider' => 'hetzner',
    'token' => 'hetzner-secret',
    'name' => 'Hetzner account',
    'description' => 'Main account',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$digitalOceanToken = new CloudProviderToken;
$digitalOceanToken->forceFill([
    'id' => 32,
    'uuid' => 'cloudtokenpublicid0032',
    'team_id' => 9,
    'provider' => 'digitalocean',
    'token' => 'do-secret',
    'name' => null,
    'description' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$dockerScript = new CloudInitScript;
$dockerScript->forceFill([
    'id' => 41,
    'uuid' => 'cloudinitpublicid0041',
    'team_id' => 9,
    'name' => 'Docker host',
    'script' => "#cloud-config\npackages:\n  - docker.io\n",
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$plainScript = new CloudInitScript;
$plainScript->forceFill([
    'id' => 42,
    'uuid' => 'cloudinitpublicid0042',
    'team_id' => 9,
    'name' => 'Plain host',
    'script' => "#cloud-config\n",
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$primaryZone = new DnsProviderZone;
$primaryZone->forceFill([
    'id' => 51,
    'uuid' => 'dnszonepublicid0051',
    'integration_token_id' => 21,
    'provider_zone_id' => 'zone-abc',
    'name' => 'example.com',
    'account_id' => 'acct-1',
    'account_name' => 'Example account',
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$secondaryZone = new DnsProviderZone;
$secondaryZone->forceFill([
    'id' => 52,
    'uuid' => 'dnszonepublicid0052',
    'integration_token_id' => 21,
    'provider_zone_id' => 'zone-def',
    'name' => 'example.org',
    'account_id' => null,
    'account_name' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$appRecord = new ManagedDnsRecord;
$appRecord->forceFill([
    'id' => 61,
    'uuid' => 'dnsrecordpublicid0061',
    'team_id' => 9,
    'integration_token_id' => 21,
    'dns_provider_zone_id' => 51,
    'provider_record_id' => 'rec-1',
    'type' => 'A',
    'name' => 'app.example.com',
    'content' => '203.0.113.10',
    'owned' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$cdnRecord = new ManagedDnsRecord;
$cdnRecord->forceFill([
    'id' => 62,
    'uuid' => 'dnsrecordpublicid0062',
    'team_id' => 9,
    'integration_token_id' => 21,
    'dns_provider_zone_id' => 51,
    'provider_record_id' => 'rec-2',
    'type' => 'CNAME',
    'name' => 'www.example.com',
    'content' => 'app.example.com',
    'owned' => false,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$apiRecord = new ManagedDnsRecord;
$apiRecord->forceFill([
    'id' => 63,
    'uuid' => 'dnsrecordpublicid0063',
    'team_id' => 9,
    'integration_token_id' => 21,
    'dns_provider_zone_id' => 52,
    'provider_record_id' => 'rec-3',
    'type' => 'A',
    'name' => 'api.example.org',
    'content' => '198.51.100.10',
    'owned' => true,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$applicationReference = new ManagedDnsRecordReference;
$applicationReference->forceFill([
    'id' => 71,
    'managed_dns_record_id' => 61,
    'resource_type' => 'App\\Models\\Application',
    'resource_id' => 5,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$serviceReference = new ManagedDnsRecordReference;
$serviceReference->forceFill([
    'id' => 72,
    'managed_dns_record_id' => 61,
    'resource_type' => 'App\\Models\\ServiceApplication',
    'resource_id' => 8,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
]);

$cloudServer = new Server;
$cloudServer->forceFill([
    'id' => 81,
    'uuid' => 'serverpublicid00000081',
    'name' => 'Cloud one',
    'ip' => '203.0.113.81',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 4,
    'cloud_provider_token_id' => 31,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
]);

$deletedCloudServer = new Server;
$deletedCloudServer->forceFill([
    'id' => 82,
    'uuid' => 'serverpublicid00000082',
    'name' => 'Cloud two, deleted',
    'ip' => '203.0.113.82',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 4,
    'cloud_provider_token_id' => 31,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
    'deleted_at' => $createdAt,
]);

$localServer = new Server;
$localServer->forceFill([
    'id' => 83,
    'uuid' => 'serverpublicid00000083',
    'name' => 'Local one',
    'ip' => '203.0.113.83',
    'port' => 22,
    'user' => 'root',
    'team_id' => 9,
    'private_key_id' => 4,
    'cloud_provider_token_id' => null,
    'created_at' => $createdAt,
    'updated_at' => $createdAt,
    'unreachable_count' => 0,
    'sentinel_updated_at' => $createdAt,
    'is_validating' => false,
]);

$plain = static function (array $keys, $model): array {
    $values = [];
    foreach ($keys as $key) {
        $values[$key] = $model->{$key};
    }

    return $values;
};

$rows = [
    'cloud_provider_tokens' => [
        'id' => 31,
        'raw' => $hetznerToken->getAttributes(),
        'plain' => $plain([
            'uuid', 'team_id', 'provider', 'token', 'name', 'description',
        ], $hetznerToken),
    ],
    'cloud_init_scripts' => [
        'id' => 41,
        'raw' => $dockerScript->getAttributes(),
        'plain' => $plain(['uuid', 'team_id', 'name', 'script'], $dockerScript),
    ],
    'dns_provider_zones' => [
        'id' => 51,
        'raw' => $primaryZone->getAttributes(),
        'plain' => $plain([
            'uuid', 'integration_token_id', 'provider_zone_id', 'name', 'account_id', 'account_name',
        ], $primaryZone),
    ],
    'managed_dns_records' => [
        'id' => 61,
        'raw' => $appRecord->getAttributes(),
        'plain' => $plain([
            'uuid', 'team_id', 'integration_token_id', 'dns_provider_zone_id',
            'provider_record_id', 'type', 'name', 'content', 'owned',
        ], $appRecord),
    ],
    'managed_dns_record_references' => [
        'id' => 71,
        'raw' => $applicationReference->getAttributes(),
        'plain' => $plain(['managed_dns_record_id', 'resource_type', 'resource_id'], $applicationReference),
    ],
];

echo json_encode(
    [
        'app_key' => $appKey,
        'rows' => $rows,
        'extra' => [
            'teams' => [
                ['id' => 9, 'raw' => $team->getAttributes()],
            ],
            'integration_tokens' => [
                ['id' => 21, 'raw' => $integrationToken->getAttributes()],
            ],
            'cloud_provider_tokens' => [
                ['id' => 32, 'raw' => $digitalOceanToken->getAttributes()],
            ],
            'cloud_init_scripts' => [
                ['id' => 42, 'raw' => $plainScript->getAttributes()],
            ],
            'dns_provider_zones' => [
                ['id' => 52, 'raw' => $secondaryZone->getAttributes()],
            ],
            'managed_dns_records' => [
                ['id' => 62, 'raw' => $cdnRecord->getAttributes()],
                ['id' => 63, 'raw' => $apiRecord->getAttributes()],
            ],
            'managed_dns_record_references' => [
                ['id' => 72, 'raw' => $serviceReference->getAttributes()],
            ],
            'servers' => [
                ['id' => 81, 'raw' => $cloudServer->getAttributes()],
                ['id' => 82, 'raw' => $deletedCloudServer->getAttributes()],
                ['id' => 83, 'raw' => $localServer->getAttributes()],
            ],
        ],
    ],
    JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR
);
