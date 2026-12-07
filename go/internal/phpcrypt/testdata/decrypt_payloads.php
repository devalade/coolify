<?php

/**
 * Decrypts payloads written by the Go port with the real Laravel Encrypter.
 *
 * Reads {"app_key": "...", "cipher": "...", "payloads": ["...", ...]} from
 * stdin and writes {"plaintexts": ["...", ...]} to stdout. It exits non-zero
 * with the decryption error on stdout as {"error": "..."} when a payload is
 * rejected.
 *
 * Usage:
 *   php decrypt_payloads.php /path/to/vendor/autoload.php < input.json
 */

declare(strict_types=1);

use Illuminate\Encryption\Encrypter;

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}
require $autoload;

try {
    $input = json_decode(stream_get_contents(STDIN), true, 512, JSON_THROW_ON_ERROR);
    $rawKey = str_starts_with($input['app_key'], 'base64:')
        ? base64_decode(substr($input['app_key'], 7), true)
        : $input['app_key'];

    $encrypter = new Encrypter($rawKey, $input['cipher']);

    $plaintexts = [];
    foreach ($input['payloads'] as $payload) {
        $plaintexts[] = $encrypter->decryptString($payload);
    }

    echo json_encode(['plaintexts' => $plaintexts], JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
} catch (Throwable $e) {
    fwrite(STDERR, json_encode(['error' => $e->getMessage()], JSON_THROW_ON_ERROR));
    exit(1);
}
