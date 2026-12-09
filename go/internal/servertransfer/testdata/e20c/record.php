<?php

/**
 * Records the import of the recorded E-20b bundle with the real PHP importer,
 * so the Go port of ServerTransferImporter can be checked row for row.
 *
 * Run from go/ with the throwaway Postgres on 127.0.0.1:55432:
 *
 *   COOLIFY_PHP_AUTOLOAD=/path/to/coolify/vendor/autoload.php \
 *   php internal/servertransfer/testdata/e20c/record.php
 *
 * The script creates its own database (coolify_e20c_php), loads the PHP schema,
 * seeds the rows that a target instance already has (two teams and the instance
 * settings), imports the bundle of testdata/e20b/fixture.json, and writes
 * fixture.json next to itself: the seed rows, the bundle, and every row that
 * the import left in the database.
 *
 * The claim runs after the import transaction; it writes over SSH and binds
 * Sentinel, which belongs to E-20e. The script replaces the claimer with one
 * that refuses, so the recorded rows are the import's own.
 *
 * A DNS record that the source owns would make the importer call the Cloudflare
 * API after the transaction. The script drops the ownership comment first, so
 * the record is imported unowned and no network call happens. The provider
 * adoption belongs to E-20e.
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Set COOLIFY_PHP_AUTOLOAD to the vendor/autoload.php of a Coolify checkout.\n");
    exit(1);
}

$appKey = 'base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=';
$database = 'coolify_e20c_php';
$host = getenv('E20C_DB_HOST') ?: '127.0.0.1';
$port = getenv('E20C_DB_PORT') ?: '55432';
$user = getenv('E20C_DB_USER') ?: 'postgres';
$password = getenv('E20C_DB_PASSWORD') ?: 'pg';

$admin = new PDO("pgsql:host={$host};port={$port};dbname=postgres", $user, $password, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
$admin->exec('drop database if exists '.$database);
$admin->exec('create database '.$database);

$schema = file_get_contents(__DIR__.'/../../../../../tests/Fixtures/schema/pgsql-schema.sql');
$schema = implode("\n", array_filter(explode("\n", $schema), fn (string $line): bool => ! str_starts_with(ltrim($line), '\\')));

$pdo = new PDO("pgsql:host={$host};port={$port};dbname={$database}", $user, $password, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
$pdo->exec($schema);

putenv('APP_KEY='.$appKey);
putenv('APP_ENV=testing');
putenv('APP_NAME=Coolify');
putenv('APP_URL=https://coolify-a.test');
putenv('APP_ID=e20c-target');
putenv('DB_CONNECTION=pgsql');
putenv('DB_HOST='.$host);
putenv('DB_PORT='.$port);
putenv('DB_DATABASE='.$database);
putenv('DB_USERNAME='.$user);
putenv('DB_PASSWORD='.$password);
putenv('CACHE_STORE=array');
putenv('QUEUE_CONNECTION=sync');
putenv('SESSION_DRIVER=array');
putenv('SELF_HOSTED=true');

require $autoload;

$app = require dirname($autoload, 2).'/bootstrap/app.php';
$kernel = $app->make(Illuminate\Contracts\Console\Kernel::class);
$kernel->bootstrap();

use App\Models\Server;
use App\Services\ServerTransfer\ServerTransferClaimer;
use App\Services\ServerTransfer\ServerTransferImporter;
use Illuminate\Support\Facades\DB;

/** The rows the target instance already has before an import. */
$seed = [
    'teams' => [
        ['id' => 1, 'name' => 'Acme', 'personal_team' => false, 'custom_server_limit' => 10],
        ['id' => 2, 'name' => 'Other', 'personal_team' => false, 'custom_server_limit' => 10],
    ],
    'instance_settings' => [
        ['id' => 0, 'fqdn' => 'https://coolify-a.test', 'instance_name' => 'Coolify', 'is_api_enabled' => true],
    ],
];

$pending = [];
foreach ($seed as $table => $rows) {
    foreach ($rows as $row) {
        $pending[] = [$table, $row];
    }
}
while ($pending !== []) {
    $next = [];
    $progress = false;
    foreach ($pending as [$table, $row]) {
        try {
            DB::table($table)->insert($row);
            $progress = true;
        } catch (Illuminate\Database\QueryException $exception) {
            if ($exception->getCode() !== '23503') {
                throw $exception;
            }
            $next[] = [$table, $row];
        }
    }
    if (! $progress) {
        throw new RuntimeException('The seed rows have a foreign key that no table provides.');
    }
    $pending = $next;
}

// The claim is E-20e. A claimer that refuses keeps the recorded rows to the
// import transaction and its post-commit warnings.
$app->instance(ServerTransferClaimer::class, new class extends ServerTransferClaimer
{
    public function claim(Server $server): array
    {
        throw new RuntimeException('claim disabled by the E-20c recorder');
    }
});

$fixturePath = __DIR__.'/../e20b/fixture.json';
$bundle = json_decode(file_get_contents($fixturePath), true, flags: JSON_THROW_ON_ERROR)['bundle'];

// No network call after the transaction: the record is imported unowned.
foreach ($bundle['managed_dns_records'] as $index => $record) {
    unset($bundle['managed_dns_records'][$index]['ownership_comment']);
}

// The bundle validation resolves the endpoint hosts. The recorded fixture uses
// example.com as the placeholder host, as the tests do.
foreach ($bundle['s3_storages'] as $index => $storage) {
    $bundle['s3_storages'][$index]['endpoint'] = 'https://example.com';
}

// The recorded legacy key is not loadable, and an import refuses a key that
// does not load. A weak 1024-bit RSA key is the case that allowLegacyKey
// accepts; the importer recomputes its fingerprint from the material.
$weakPair = openssl_pkey_new(['private_key_bits' => 1024, 'private_key_type' => OPENSSL_KEYTYPE_RSA]);
openssl_pkey_export($weakPair, $weakKey);
foreach ($bundle['private_keys'] as $index => $keyPayload) {
    if ($keyPayload['uuid'] === 'e20bkey0000000000000004') {
        $bundle['private_keys'][$index]['private_key'] = $weakKey;
    }
}

$result = $app->make(ServerTransferImporter::class)->import(
    $bundle,
    teamId: 1,
    dryRun: false,
    preserveUuids: true,
    adoptMode: true,
);

/**
 * The tables the importer writes, in the order it creates their rows.
 *
 * @var array<string, string> table => ORDER BY clause
 */
$tables = [
    'private_keys' => 'id',
    'github_apps' => 'id',
    'gitlab_apps' => 'id',
    'gitea_apps' => 'id',
    's3_storages' => 'id',
    'cloud_provider_tokens' => 'id',
    'integration_tokens' => 'id',
    'servers' => 'id',
    'server_settings' => 'id',
    'standalone_dockers' => 'id',
    'swarm_dockers' => 'id',
    'shared_environment_variables' => 'id',
    'github_runner_configs' => 'id',
    'projects' => 'id',
    'project_settings' => 'id',
    'environments' => 'id',
    'applications' => 'id',
    'application_settings' => 'id',
    'application_previews' => 'id',
    'environment_variables' => 'id',
    'local_persistent_volumes' => 'id',
    'local_file_volumes' => 'id',
    'scheduled_tasks' => 'id',
    'tags' => 'id',
    'taggables' => 'tag_id, taggable_type, taggable_id',
    'scheduled_database_backups' => 'id',
    'scheduled_database_backup_s3_storage' => 'scheduled_database_backup_id, s3_storage_id',
    'services' => 'id',
    'service_applications' => 'id',
    'service_databases' => 'id',
    'standalone_postgresqls' => 'id',
    'standalone_mysqls' => 'id',
    'standalone_mariadbs' => 'id',
    'standalone_mongodbs' => 'id',
    'standalone_redis' => 'id',
    'standalone_keydbs' => 'id',
    'standalone_dragonflies' => 'id',
    'standalone_clickhouses' => 'id',
    'standalone_sqlites' => 'id',
    'resource_links' => 'id',
    'dns_provider_zones' => 'id',
    'managed_dns_records' => 'id',
    'managed_dns_record_references' => 'id',
    'ssl_certificates' => 'id',
    'image_scan_policies' => 'id',
    'image_scan_ignores' => 'id',
    'scheduled_volume_backups' => 'id',
    'scheduled_volume_backup_s3_storage' => 'scheduled_volume_backup_id, s3_storage_id',
];

// row_to_json gives the rows the same JSON form that the Go test reads with
// the same query, so a value compares equal across the two stacks.
$rows = [];
foreach ($tables as $table => $order) {
    $records = DB::select('select row_to_json(t)::text as row from (select * from "'.$table.'" order by '.$order.') t');
    $rows[$table] = array_map(fn (stdClass $record): array => json_decode($record->row, true, flags: JSON_THROW_ON_ERROR), $records);
}

$fixture = [
    'app_key' => $appKey,
    'rows' => $seed,
    'bundle' => $bundle,
    'expected' => $rows,
    'import_result' => [
        'server_uuid' => $result['server_uuid'],
        'created' => $result['created'],
        'warnings' => $result['warnings'],
    ],
];

file_put_contents(__DIR__.'/fixture.json', json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");

echo 'wrote fixture.json: '.count($rows)." tables, server {$result['server_uuid']}\n";
echo 'warnings: '.count($result['warnings'])."\n";
