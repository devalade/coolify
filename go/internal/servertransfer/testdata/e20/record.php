<?php

/**
 * Records ServerTransferBundle::validate() for a table of bundles, so the Go port
 * can be checked against the real PHP implementation.
 *
 * Run from go/:
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php php internal/servertransfer/testdata/e20/record.php
 *
 * The script writes bundles.json next to itself. A fixed fake APP_KEY lets the
 * rule that logs blocked endpoints run without a local .env.
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Set COOLIFY_PHP_AUTOLOAD to the vendor/autoload.php of a Coolify checkout.\n");
    exit(1);
}
if (! getenv('APP_KEY')) {
    putenv('APP_KEY=base64:'.base64_encode(str_repeat('a', 32)));
}
if (! getenv('APP_ENV')) {
    putenv('APP_ENV=testing');
}
require $autoload;

$app = require dirname($autoload, 2).'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

use App\Services\ServerTransfer\ServerTransferBundle;

function e20MinimalBundle(): array
{
    return ServerTransferBundle::wrap([
        'private_key' => ['private_key' => 'x'],
        'server' => ['uuid' => 'srv-1', 'name' => 'web', 'ip' => '10.0.0.1', 'port' => 22, 'user' => 'root'],
        'destinations' => [],
        'projects' => [],
    ]);
}

$cases = [];

$cases['empty'] = [];

$cases['minimal_valid'] = e20MinimalBundle();

$newer = e20MinimalBundle();
$newer['coolify_version'] = '99.0.0';
$cases['version_newer'] = $newer;

$missingVersion = e20MinimalBundle();
unset($missingVersion['coolify_version']);
$cases['version_missing'] = $missingVersion;

$older = e20MinimalBundle();
$older['coolify_version'] = '4.0.0';
$cases['version_older'] = $older;

$badVersion = e20MinimalBundle();
$badVersion['coolify_version'] = '4.7.11';
$cases['version_newer_patch'] = $badVersion;

$badSchema = e20MinimalBundle();
$badSchema['schema_version'] = 99;
$cases['schema_wrong'] = $badSchema;

$noExportId = e20MinimalBundle();
unset($noExportId['export_id']);
$cases['export_id_missing'] = $noExportId;

$missingServerField = e20MinimalBundle();
unset($missingServerField['server']['user']);
$cases['server_field_missing'] = $missingServerField;

$blankPrivateKey = e20MinimalBundle();
$blankPrivateKey['private_key']['private_key'] = "  \n ";
$cases['private_key_blank'] = $blankPrivateKey;

$noDestinations = e20MinimalBundle();
unset($noDestinations['destinations']);
$cases['destinations_missing'] = $noDestinations;

$noProjects = e20MinimalBundle();
unset($noProjects['projects']);
$cases['projects_missing'] = $noProjects;

$unsafeId = e20MinimalBundle();
$unsafeId['volume_backups'] = [['s3_storage_uuids' => ['ok', '../../x']]];
$cases['id_unsafe'] = $unsafeId;

$tooMany = e20MinimalBundle();
$tooMany['destinations'] = array_fill(0, 1001, ['uuid' => 'd', 'network' => 'coolify']);
$cases['limit_destinations'] = $tooMany;

$badNetwork = e20MinimalBundle();
$badNetwork['destinations'] = [['uuid' => 'd', 'network' => 'bad network;']];
$cases['destination_network'] = $badNetwork;

$goodNetwork = e20MinimalBundle();
$goodNetwork['destinations'] = [['uuid' => 'd', 'network' => 'coolify.1']];
$cases['destination_network_ok'] = $goodNetwork;

$badGit = e20MinimalBundle();
$badGit['github_apps'] = [['uuid' => 'g', 'html_url' => 'ftp://github.example.com', 'api_url' => 'not a url']];
$cases['git_source_urls'] = $badGit;

$goodGit = e20MinimalBundle();
$goodGit['github_apps'] = [['uuid' => 'g', 'html_url' => 'https://github.example.com', 'api_url' => 'http://github.example.com/api']];
$cases['git_source_urls_ok'] = $goodGit;

$cases['ssl_names_bad'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['ssl_certificates'] = [
        ['common_name' => 'a$b', 'subject_alternative_names' => ['DNS:control-name']],
        ['common_name' => 'database', 'subject_alternative_names' => ["DNS:abc\ndef"]],
        ['common_name' => 'database', 'subject_alternative_names' => 'DNS:abc'],
        ['common_name' => 'db production', 'is_ca_certificate' => false, 'subject_alternative_names' => []],
    ];

    return $bundle;
})();

$cases['ssl_names_ok'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['ssl_certificates'] = [
        ['common_name' => 'Coolify CA Certificate', 'is_ca_certificate' => true, 'subject_alternative_names' => null],
        ['common_name' => 'k8s0wsc8kg4w8ckks4ss0wcc', 'subject_alternative_names' => ['DNS:k8s0wsc8kg4w8ckks4ss0wcc', 'IP:10.0.0.5']],
        ['common_name' => null],
    ];

    return $bundle;
})();

$cases['ssl_paths_bad'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['ssl_certificates'] = [
        ['configuration_dir' => '/etc/$(id)', 'mount_path' => "/data/a\nb"],
    ];

    return $bundle;
})();

$s3Cases = [
    's3_loopback' => [['endpoint' => 'http://127.0.0.1:9000', 'bucket' => 'backups'], 'endpoint'],
    's3_private' => [['endpoint' => 'http://10.0.0.5:9000', 'bucket' => 'backups'], 'endpoint'],
    's3_localhost' => [['endpoint' => 'http://localhost:9000', 'bucket' => 'backups'], 'endpoint'],
    's3_missing_endpoint' => [['bucket' => 'backups'], 'endpoint'],
    's3_invalid_bucket' => [['endpoint' => 'https://93.184.216.34', 'bucket' => '../backups'], 'bucket'],
    's3_missing_bucket' => [['endpoint' => 'https://93.184.216.34'], 'bucket'],
    's3_loopback_sftp' => [['type' => 'sftp', 'endpoint' => 'sftp://127.0.0.1:22/backups'], 'endpoint'],
    's3_wrong_scheme' => [['type' => 'sftp', 'endpoint' => 'http://93.184.216.34/backups'], 'endpoint'],
    's3_link_local' => [['endpoint' => 'http://169.254.169.254', 'bucket' => 'backups'], 'endpoint'],
];
foreach ($s3Cases as $name => [$storage, $field]) {
    $bundle = e20MinimalBundle();
    $bundle['s3_storages'] = [$storage];
    $cases[$name] = $bundle;
}

$cases['s3_ok'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['s3_storages'] = [
        ['endpoint' => 'https://93.184.216.34', 'bucket' => 'backups'],
        ['type' => 'sftp', 'endpoint' => 'sftp://93.184.216.34:2222/backups', 'bucket' => '/backups'],
    ];

    return $bundle;
})();

$cases['volume_backup_cron_bad'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['volume_backups'] = [['uuid' => 'v', 'frequency' => 'not a cron']];

    return $bundle;
})();

$cases['volume_backup_cron_ok'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['volume_backups'] = [['uuid' => 'v', 'frequency' => 'daily']];

    return $bundle;
})();

$portCases = [
    'ports_none' => ['ports_mappings' => null, 'public_port' => null],
    'ports_empty' => ['ports_mappings' => ''],
    'ports_list' => ['ports_mappings' => '5432:5432,8080:80'],
    'ports_spaces_trailing_comma' => ['ports_mappings' => '5432:5432, 8080:80,'],
    'ports_container_only' => ['ports_mappings' => '5432'],
    'ports_ip_range_protocol' => ['ports_mappings' => '127.0.0.1:8000-8010:8000-8010/udp,[::1]::80'],
    'ports_public_low' => ['public_port' => 543],
    'ports_public_digit_string' => ['public_port' => '5432'],
    'ports_shell' => ['ports_mappings' => '5432:5432; rm -rf /'],
    'ports_yaml' => ['ports_mappings' => "5432:5432\nprivileged: true"],
    'ports_letters' => ['ports_mappings' => 'abc:def'],
    'ports_array' => ['ports_mappings' => ['5432:5432']],
    'ports_public_zero' => ['public_port' => 0],
    'ports_public_high' => ['public_port' => 70000],
    'ports_public_text' => ['public_port' => '5432; id'],
];
foreach ($portCases as $name => $attributes) {
    $bundle = e20MinimalBundle();
    $bundle['projects'] = [['environments' => [['databases' => [['attributes' => $attributes]]]]]];
    $cases[$name] = $bundle;
}

$cases['compose_domains_bad'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['projects'] = [['environments' => [['applications' => [[
        'attributes' => ['docker_compose_domains' => json_encode(['web' => ['domain' => 'ftp://app.example.com']])],
        'previews' => [['docker_compose_domains' => json_encode(['web' => ['domain' => 'https://pr-1.example.com,ftp://pr-1.example.com']])]],
    ]]]]]];

    return $bundle;
})();

$cases['compose_domains_ok'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['projects'] = [['environments' => [['applications' => [[
        'attributes' => ['docker_compose_domains' => json_encode(['web' => ['domain' => 'https://app.example.com'], 'db' => ['domain' => '']])],
    ]]]]]];

    return $bundle;
})();

$cases['application_domains_bad'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['projects'] = [['environments' => [['applications' => [[
        'attributes' => ['fqdn' => 'ftp://app.example.com,https://ok.example.com'],
    ]]]]]];

    return $bundle;
})();

$cases['storage_paths_bad'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['projects'] = [['environments' => [['applications' => [[
        'attributes' => [],
        'persistent_storages' => [['mount_path' => '/data`whoami`', 'host_path' => '/srv/$HOME']],
        'file_storages' => [['fs_path' => '/tmp/a|b', 'mount_path' => '/app/c;d']],
    ]]]]]];

    return $bundle;
})();

$cases['scheduled_task_bad'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['projects'] = [['environments' => [['applications' => [[
        'scheduled_tasks' => [[
            'command' => null,
            'container' => '-bad name',
            'frequency' => 'sometimes',
            'disabled_reason' => str_repeat('x', 1001),
        ]],
    ]]]]]];

    return $bundle;
})();

$cases['scheduled_task_ok'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['projects'] = [['environments' => [['applications' => [[
        'scheduled_tasks' => [[
            'command' => 'php artisan inspire',
            'container' => 'app-1',
            'frequency' => '*/5 * * * *',
            'disabled_reason' => null,
        ]],
    ]]]]]];

    return $bundle;
})();

$cases['scheduled_backup_bad'] = (function () {
    $bundle = e20MinimalBundle();
    $bundle['projects'] = [['environments' => [['databases' => [[
        'attributes' => [],
        'scheduled_backups' => [['frequency' => 'whenever', 'databases_to_backup' => 'db1;drop']],
    ]]]]]];

    return $bundle;
})();

$result = [];
foreach ($cases as $name => $bundle) {
    $validation = ServerTransferBundle::validate($bundle);
    $result[] = [
        'name' => $name,
        'bundle' => $bundle,
        'valid' => $validation['valid'],
        'errors' => $validation['errors'],
        'warnings' => $validation['warnings'],
    ];
}

$settingsUrl = route('settings.advanced').'#endpoint-section';

file_put_contents(
    __DIR__.'/bundles.json',
    json_encode([
        'instance_version' => (string) config('constants.coolify.version'),
        'settings_url' => $settingsUrl,
        'allow_private_networks' => false,
        'cases' => $result,
    ], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE)."\n"
);

echo 'wrote '.count($result)." cases\n";
