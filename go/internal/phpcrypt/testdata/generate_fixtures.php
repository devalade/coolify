<?php

/**
 * Generates testdata/values.json with payloads written by the real Laravel
 * Encrypter, so the Go port is checked against PHP output and not against
 * itself.
 *
 * Usage:
 *   php generate_fixtures.php /path/to/vendor/autoload.php
 */

declare(strict_types=1);

use Illuminate\Encryption\Encrypter;

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
if (! is_string($autoload) || ! is_file($autoload)) {
    fwrite(STDERR, "Pass the path to the PHP app's vendor/autoload.php as the first argument.\n");
    exit(1);
}
require $autoload;

$cipher = 'AES-256-CBC';
$appKey = 'base64:ievBP46MTBoK2eCaXTh3L2R3/upnYGMijnkoc0NH66M=';
$previousKeys = [
    'base64:5hUkuc5Tsym1nWBfvKbfMT/Szqop6bOaAUeAEZZM+yU=',
    'base64:SGLL36BcRjG3So9gSs4iKuNJpdoPvTr4Ek87NTINyfg=',
];

$keyToBytes = static function (string $key): string {
    return str_starts_with($key, 'base64:')
        ? base64_decode(substr($key, 7), true)
        : $key;
};

$current = new Encrypter($keyToBytes($appKey), $cipher);
$writers = [
    'app' => $current,
    'previous-1' => new Encrypter($keyToBytes($previousKeys[0]), $cipher),
    'previous-2' => new Encrypter($keyToBytes($previousKeys[1]), $cipher),
];

$plaintexts = [
    'app' => [
        '',
        'a',
        'password',
        'postgres://user:secret@db:5432/app',
        'clé-secrète-éàüñ',
        '🔐 secrets 🚀',
        '{"nested":{"a":[1,2,3]},"b":true}',
        '123456789012345',
        '1234567890123456',
        '12345678901234567',
        str_repeat('x', 1000),
        "line one\nline two\r\nline three\t",
        "nul\x00byte",
        'base64 chars +/= end',
    ],
    'previous-1' => [
        '"quoted" \\ backslash',
        "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----\n",
        "<script>alert('x')</script>&",
        '{"server_uuid":"abc-123"}',
    ],
    'previous-2' => [
        str_repeat('0123456789abcdef', 250),
        '   ',
    ],
];

$values = [];
foreach ($plaintexts as $keyName => $list) {
    foreach ($list as $plaintext) {
        $values[] = [
            'plaintext' => $plaintext,
            'payload' => $writers[$keyName]->encryptString($plaintext),
            'key' => $keyName,
        ];
    }
}

if (count($values) !== 20) {
    fwrite(STDERR, "Expected 20 fixture values, built ".count($values).".\n");
    exit(1);
}

$fixture = [
    'cipher' => $cipher,
    'app_key' => $appKey,
    'previous_keys' => $previousKeys,
    'values' => $values,
];

$encoded = json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR);
file_put_contents(__DIR__.'/values.json', $encoded.PHP_EOL);
echo "Wrote ".count($values)." values to testdata/values.json\n";
