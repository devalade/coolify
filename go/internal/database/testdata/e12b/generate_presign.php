<?php

/**
 * Writes presign.json from the real AWS SDK signer that the PHP import uses,
 * so the Go presigner is compared with the PHP output and not with itself.
 *
 *     php generate_presign.php
 *
 * The packages come from a checkout that has vendor/.
 */
$root = dirname(__DIR__, 5);
$autoload = $root.'/vendor/autoload.php';
if (! is_file($autoload)) {
    fwrite(STDERR, "run composer install or link vendor/ from the main checkout\n");
    exit(1);
}

require $autoload;

use Aws\Credentials\Credentials;
use Aws\Signature\S3SignatureV4;
use GuzzleHttp\Psr7\Request;

// 2026-01-01T00:00:00Z, the time of the golden fixtures.
$startTime = 1767225600;
$key = 'data/coolify/backups/databases/golden-1/golden-postgres-goldenpostgres0000000001/dump.sql';

$cases = [
    'path-style' => [
        'endpoint' => 'https://93.184.216.34',
        'path_style' => true,
        'url' => 'https://93.184.216.34/golden-bucket/'.$key,
    ],
    'endpoint-path' => [
        'endpoint' => 'https://s3.example.com/storage/v1/s3',
        'path_style' => true,
        'url' => 'https://s3.example.com/storage/v1/s3/golden-bucket/'.$key,
    ],
    'virtual-hosted' => [
        'endpoint' => 'https://s3.example.com',
        'path_style' => false,
        'url' => 'https://golden-bucket.s3.example.com/'.$key,
    ],
];

$presigned = [];
foreach ($cases as $name => $case) {
    $signer = new S3SignatureV4('s3', 'eu-west-1');
    $request = new Request('GET', $case['url']);
    $signed = $signer->presign(
        $request,
        new Credentials('fixture-s3-key', 'fixture-s3-secret'),
        '+86400 seconds',
        ['start_time' => $startTime],
    );

    $presigned[] = [
        'name' => $name,
        'bucket' => 'golden-bucket',
        'endpoint' => $case['endpoint'],
        'path_style' => $case['path_style'],
        'key' => $key,
        'url' => (string) $signed->getUri(),
    ];
}

file_put_contents(
    __DIR__.'/presign.json',
    json_encode(['now' => $startTime, 'ttl_seconds' => 86400, 'cases' => $presigned], JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n",
);
