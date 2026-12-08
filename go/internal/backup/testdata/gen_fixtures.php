<?php

/**
 * Generates fixtures.json from the PHP implementation of the backup helpers.
 *
 * Run from the repository root:
 *   php go/internal/backup/testdata/gen_fixtures.php
 *
 * Requires the PHP app's vendor directory. Set COOLIFY_PHP_AUTOLOAD (or
 * COOLIFY_VENDOR) to another checkout when needed.
 */

declare(strict_types=1);

error_reporting(E_ALL & ~E_DEPRECATED & ~E_USER_DEPRECATED);

require getenv('COOLIFY_PHP_AUTOLOAD')
    ?: getenv('COOLIFY_VENDOR')
    ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';

use App\Models\S3Storage;
use App\Models\Server;
use App\Services\RcloneTransfer;
use App\Support\BackupCompression;
use App\Support\ClickhouseBackupCommand;
use App\Support\DatabaseBackupFileValidator;
use App\Support\PostgresUser;
use Illuminate\Config\Repository;
use Illuminate\Container\Container;
use Illuminate\Foundation\Application as Laravel;
use Illuminate\Http\UploadedFile;

// RcloneTransfer::image() reads config().
$app = new Laravel(dirname(__DIR__, 4));
$app->instance('config', new Repository([
    'app' => ['env' => 'production'],
    'constants' => [
        'coolify' => [
            'version' => '4.6.0',
            'registry_url' => 'docker.io',
            'rclone_image' => 'docker.io/rclone/rclone:1.75.2@sha256:'.str_repeat('a', 64),
        ],
    ],
]));
Container::setInstance($app);

$dir = __DIR__;
$fixtures = [];

$tempFiles = [];
function p15TempFile(string $contents): string
{
    global $tempFiles;
    $path = tempnam(sys_get_temp_dir(), 'p15');
    file_put_contents($path, $contents);
    $tempFiles[] = $path;

    return $path;
}

function p15B64(string $contents): string
{
    return base64_encode($contents);
}

function p15Error(?string $message): ?string
{
    return $message;
}

// --- Backup compression ----------------------------------------------------

$fixtures['compression'] = [];
foreach ([null, '', 0, 25, 50, 75, 100, '50', ' 75 ', 'abc', 24, 101, -25, 1000] as $configured) {
    $percentage = BackupCompression::cpuPercentage($configured);
    $fixtures['compression'][] = [
        'configured' => $configured,
        'want_percentage' => $percentage,
        'want_command' => BackupCompression::compressorCommand($percentage),
    ];
}

// --- File extensions -------------------------------------------------------

$extensionNames = [
    'backup.sql',
    'backup.SQL',
    'backup.sql.gz',
    'backup.gz',
    'backup.zip',
    'backup.tar',
    'backup.tar.gz',
    'backup.tgz',
    'backup.dump',
    'backup.bak',
    'backup.bson',
    'backup.bson.gz',
    'backup.archive',
    'backup.archive.gz',
    'backup.bz2',
    'backup.xz',
    'backup.dmp',
    'backup.db',
    'backup.db.gz',
    'backup.sqlite',
    'backup.sqlite.gz',
    'backup.sqlite3',
    'backup.sqlite3.gz',
    'backup.php.bak',
    'backup.php.sql',
    'backup.sh.gz',
    'backup.sql.exe',
    'backup.sql.gz.exe',
    'backup',
    '',
    '.sql',
    '.backup.sql',
    'backup.tar.GZ',
    'my.backup.tar.gz',
    'backup.txt',
    'backup.js',
];

$fixtures['extensions'] = [];
foreach ($extensionNames as $name) {
    $extension = DatabaseBackupFileValidator::hasAllowedExtension($name);
    $fixtures['extensions'][] = [
        'name' => $name,
        'want_allowed' => $extension,
    ];
}

// --- Uploads ---------------------------------------------------------------

$tar = str_repeat("\0", 512);
$tar = substr_replace($tar, 'ustar', 257, 5);
$bsonOk = pack('V', 20).str_repeat('x', 16);
$bsonTooLong = pack('V', 100).str_repeat('x', 6);
$bsonTooShort = pack('V', 4).str_repeat('x', 6);

$uploadCases = [
    ['backup.sql', "SELECT 1;\n", 1024],
    ['backup.sql', "\x00\x01binary", 1024],
    ['backup.sql.gz', "\x1f\x8b\x08\x00rest", 1024],
    ['backup.sql.gz', 'SELECT 1;', 1024],
    ['backup.zip', "PK\x03\x04rest", 1024],
    ['backup.zip', "PK\x05\x06rest", 1024],
    ['backup.zip', 'not a zip', 1024],
    ['backup.tar', $tar, 1024],
    ['backup.tar', str_repeat("\0", 512), 1024],
    ['backup.dump', 'PGDMPrest', 1024],
    ['backup.bak', "plain text\n", 1024],
    ['backup.bak', "\x00binary", 1024],
    ['backup.bson', $bsonOk, 1024],
    ['backup.bson', $bsonTooLong, 1024],
    ['backup.bson', $bsonTooShort, 1024],
    ['backup.bson', 'abc', 1024],
    ['backup.db', "SQLite format 3\x00rest", 1024],
    ['backup.sqlite', 'not sqlite', 1024],
    ['backup.bz2', 'BZh9rest', 1024],
    ['backup.xz', "\xfd7zXZ\x00rest", 1024],
    ['backup.sql', str_repeat('a', 100), 10],
    ['backup.php.bak', "SELECT 1;\n", 1024],
    ['backup.sh.gz', "\x1f\x8brest", 1024],
    ['backup.txt', 'text', 1024],
    ['backup', 'text', 1024],
];

$fixtures['uploads'] = [];
foreach ($uploadCases as [$name, $contents, $maxBytes]) {
    $path = p15TempFile($contents);
    $file = new UploadedFile($path, $name, null, null, true);
    $fixtures['uploads'][] = [
        'name' => $name,
        'content' => p15B64($contents),
        'max_bytes' => $maxBytes,
        'want' => DatabaseBackupFileValidator::isUploadAllowed($file, $maxBytes),
    ];
}

// --- PostgreSQL restore scan (text) ---------------------------------------

$sqlCases = [
    "SELECT 1;\n",
    "INSERT INTO notes VALUES ('how to program');",
    "COPY t FROM stdin;\n1\thow to program\n\\.\n",
    "COPY t FROM stdin;\n1\t\\.\n\\.\n2\tto program\n",
    "\\! id\n",
    "SELECT 1;\n\\! id\n",
    "\\\\! no\n",
    "\\\\\\! yes\n",
    "\\o /tmp/out | sh\n",
    "\\o /tmp/out\n",
    "\\copy t from program 'id'\n",
    "\\copy t from 'file'\n",
    "\\setenv FOO bar\n",
    "\\e\n",
    "\\i file.sql\n",
    "\\include_relative x\n",
    "SELECT 'to' 'program';",
    "SELECT * FROM program;",
    "SELECT * FROM /* x */ program;",
    "SELECT * FROM -- x\n program;",
    "SELECT * FROM --x\nprogram;",
    "-- to program\nSELECT 1;",
    "lo_import('/tmp/x');",
    "lo_export('/tmp/x');",
    "ALTER SYSTEM SET x = 1;",
    "ALTER TABLE x SET y;",
    'PGDMPrest',
    "\\w /tmp/x `id`\n",
    "COPY t FROM stdin;\n\\! boom\n\\.\nSELECT 1;",
    "copy t to program 'x';",
    "COPY t FROM stdin;\n1\n",
    "\\gx | cat\n",
    "\\write /tmp/x | cat\n",
    "SELECT * FROM\tprogram;",
    "SELECT * FROM to program;",
    "ALTER SYSTEM RESET x;",
    "ALTER  SYSTEM\n\n\rSET x = 1;",
    "SELECT 1 FROM x TO program;",
    "SELECT 1 FROM nonexistent;",
    "\\out /tmp/x | cat\n",
    "\\!id\n",
    "\\!",
    "\\copy t TO stdout;",
    "\\pset format unaligned",
];

$fixtures['sql_contains'] = [];
foreach ($sqlCases as $sql) {
    $fixtures['sql_contains'][] = [
        'sql' => $sql,
        'want' => DatabaseBackupFileValidator::containsPostgresqlProgramExecution($sql),
    ];
}

// --- PostgreSQL restore scan (files) --------------------------------------

$fileCases = [
    ["SELECT 1;\n", false],
    ["SELECT * FROM `x`;\n", false],
    ["FROM PROGRAM 'id';\n", false],
    ["FROM PROGRAM 'id';\n", true],
    ["COPY t FROM stdin;\n1\thow to program\n\\.\n", true],
    ["COPY t FROM stdin;\n1\thow to program\n\\.\n", false],
    ["\\! id\n", false],
    ["\\! id\n", true],
];

$fixtures['sql_files'] = [];
foreach ($fileCases as [$contents, $gzip]) {
    $stored = $gzip ? gzencode($contents) : $contents;
    $path = p15TempFile($stored);
    $fixtures['sql_files'][] = [
        'name' => $gzip ? 'backup.sql.gz' : 'backup.sql',
        'content' => p15B64($stored),
        'gzip' => $gzip,
        'want' => DatabaseBackupFileValidator::fileContainsPostgresqlProgramExecution($path),
    ];
}

// --- ClickHouse backup -----------------------------------------------------

$clickhouseCases = [
    ['clickhouse-db', 'default', 'coolify-backup-20240102.tar', '/data/coolify/backups/', null],
    ['clickhouse-db', 'default', 'coolify-backup-20240102.tar', '/data/coolify/backups', null],
    ['clickhouse-db', 'my db', 'a.tar', '/backups', null],
    ['clickhouse-db', 'my;db', 'a.tar', '/backups', 'Invalid database name'],
    ['clickhouse-db', 'my$(db)', 'a.tar', '/backups', 'Invalid database name'],
    ["click'house", 'default', 'a.tar', '/backups', null],
    ['clickhouse-db', 'default', 'a/b.tar', '/backups', 'Invalid ClickHouse backup archive'],
    ['clickhouse-db', 'default', '..', '/backups', 'Invalid ClickHouse backup archive'],
    ['clickhouse-db', 'default', 'a b.tar', '/backups', 'Invalid ClickHouse backup archive'],
    ['clickhouse-db', 'default', 'a*.tar', '/backups', 'Invalid ClickHouse backup archive'],
    ["clickhouse-db", 'default', "a'b.tar", '/backups', 'Invalid ClickHouse backup archive'],
];

$fixtures['clickhouse'] = [];
foreach ($clickhouseCases as [$container, $database, $archive, $directory, $expectedError]) {
    $commands = null;
    $error = null;
    try {
        $commands = ClickhouseBackupCommand::make($container, $database, $archive, $directory);
    } catch (Throwable $exception) {
        $error = $exception->getMessage();
    }
    $fixtures['clickhouse'][] = [
        'container' => $container,
        'database' => $database,
        'archive' => $archive,
        'directory' => $directory,
        'want' => $commands,
        'want_error_prefix' => $expectedError,
        'error' => $error,
    ];
}

$fixtures['clickhouse_cleanup'] = [];
foreach ([
    ['clickhouse-db', 'coolify-backup-20240102.tar'],
    ["click'house", 'a.tar'],
    ['clickhouse-db', 'a/b.tar'],
    ['clickhouse-db', 'a b.tar'],
] as [$container, $archive]) {
    $command = null;
    $error = null;
    try {
        $command = ClickhouseBackupCommand::cleanup($container, $archive);
    } catch (Throwable $exception) {
        $error = $exception->getMessage();
    }
    $fixtures['clickhouse_cleanup'][] = [
        'container' => $container,
        'archive' => $archive,
        'want' => $command,
        'error' => $error,
    ];
}

// --- PostgreSQL user -------------------------------------------------------

$images = [
    null,
    '',
    'postgres',
    'postgres:16',
    'supabase/postgres',
    'supabase/postgres:15',
    'docker.io/supabase/postgres:15.1',
    'ghcr.io/supabase/postgres@sha256:abc',
    'my/supabase/postgresql',
    'supabase/postgres-extra',
    'supabase/postgres-x',
    'user/supabase/postgres',
    'mysupabase/postgres',
    'registry:5000/supabase/postgres',
];

$fixtures['postgres'] = [
    'is_supabase' => [],
    'client_host' => [],
    'from_env' => [],
];
foreach ($images as $image) {
    $fixtures['postgres']['is_supabase'][] = [
        'image' => $image,
        'want' => PostgresUser::isSupabaseImage($image),
    ];
    $fixtures['postgres']['client_host'][] = [
        'image' => $image,
        'want' => PostgresUser::clientHost($image),
    ];
}

$fixtures['postgres']['shell_expression'] = PostgresUser::shellExpression();

foreach ([
    [],
    ['POSTGRES_USER=admin'],
    ['PGUSER=u', 'POSTGRES_USER=admin'],
    ['POSTGRESQL_USERNAME=bitnami'],
    ['POSTGRES_USER=', 'PGUSER=pg'],
    [' POSTGRES_USER = spaced '],
    ['A=B=C'],
    ['POSTGRES_USER=admin=extra'],
    ['POSTGRES_USER', 'PGUSER=pg'],
    ["POSTGRES_USER=with space \n"],
    ['PGUSER=pg', 'POSTGRESQL_USERNAME=bit'],
    ['=', 'PGUSER=pg'],
] as $lines) {
    $fixtures['postgres']['from_env'][] = [
        'lines' => $lines,
        'want' => PostgresUser::fromEnvLines($lines),
    ];
}

// --- Rclone transfer -------------------------------------------------------

function p15Server(string $user): Server
{
    return new Server(['user' => $user]);
}

function p15Storage(string $type, ?string $endpoint): S3Storage
{
    return new S3Storage(['type' => $type, 'endpoint' => $endpoint]);
}

function p15Transfer(S3Storage $storage, string $container, string $user = 'root'): RcloneTransfer
{
    return new RcloneTransfer($storage, p15Server($user), $container);
}

$fixtures['rclone'] = ['download' => [], 'upload' => [], 'remove' => []];

$storages = [
    ['sftp', 'sftp://user@example.com:2222/backups/db'],
    ['ftps', 'ftps://example.com/base/'],
    ['webdav', 'https://dav.example.com/remote'],
    ['sftp', null],
];

foreach ($storages as [$type, $endpoint]) {
    $storage = p15Storage($type, $endpoint);
    $transfer = p15Transfer($storage, 'coolify-rclone-1');
    $fixtures['rclone']['download'][] = [
        'type' => $type,
        'endpoint' => $endpoint,
        'container' => 'coolify-rclone-1',
        'remote' => '/db/orders.sql.gz',
        'local' => '/data/coolify/backups/orders.sql.gz',
        'want' => $transfer->downloadCommand('/db/orders.sql.gz', '/data/coolify/backups/orders.sql.gz'),
    ];
    $fixtures['rclone']['upload'][] = [
        'type' => $type,
        'endpoint' => $endpoint,
        'container' => 'coolify-rclone-1',
        'local' => '/data/coolify/backups/orders.sql.gz',
        'remote' => 'dir/we*ird?.sql.gz',
        'want' => (new ReflectionMethod(RcloneTransfer::class, 'uploadCommand'))
            ->invoke($transfer, '/data/coolify/backups/orders.sql.gz', 'dir/we*ird?.sql.gz'),
    ];
}

foreach (['coolify-rclone-1', "coolify-rclone-'x"] as $container) {
    $transfer = p15Transfer(p15Storage('sftp', 'sftp://example.com/base'), $container);
    $fixtures['rclone']['remove'][] = [
        'container' => $container,
        'want' => $transfer->removeCommand(),
    ];
}

$fixtures['rclone']['image'] = [];
foreach ([
    ['docker.io', 'docker.io/rclone/rclone:1.75.2@sha256:'.str_repeat('a', 64)],
    ['ghcr.io', 'ghcr.io/rclone/rclone:1.75.2@sha256:'.str_repeat('b', 64)],
    ['docker.io', 'quay.io/example/rclone:1.0'],
    ['ghcr.io', 'docker.io/rclone/rclone:1.75.2'],
    ['docker.io', 'docker.io/rclone/rclone'],
] as [$registry, $image]) {
    $app['config']->set('constants.coolify.registry_url', $registry);
    $app['config']->set('constants.coolify.rclone_image', $image);
    $fixtures['rclone']['image'][] = [
        'configured_image' => $image,
        'registry' => $registry,
        'effective_registry' => coolifyRegistryUrl(),
        'want' => RcloneTransfer::image(),
    ];
}
$app['config']->set('constants.coolify.registry_url', 'docker.io');

$json = json_encode(
    $fixtures,
    JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE
);
if ($json === false) {
    fwrite(STDERR, 'encode fixtures: '.json_last_error_msg().PHP_EOL);
    exit(1);
}

file_put_contents($dir.'/fixtures.json', $json.PHP_EOL);

foreach ($tempFiles as $path) {
    @unlink($path);
}

echo 'wrote '.$dir.'/fixtures.json'.PHP_EOL;
