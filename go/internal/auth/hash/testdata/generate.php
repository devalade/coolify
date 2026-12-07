<?php

declare(strict_types=1);

/*
 * Generates hashes.json, the fixture behind TestVerifyMatchesPHP.
 *
 * Usage:
 *   php generate.php [path/to/vendor/autoload.php]
 *
 * With the Coolify autoloader it hashes with Laravel's BcryptHasher, the code
 * the PHP application logs users in with. Without it, it falls back to
 * password_hash(), which is the function BcryptHasher calls, so the hashes
 * have the same format either way. Each case records PHP's own
 * password_verify() result; the Go test asserts Verify() agrees with it.
 */

$autoload = $argv[1] ?? '';

if ($autoload === '') {
    $autoload = getenv('COOLIFY_VENDOR_AUTOLOAD') ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
}

$make = static fn (string $password, int $cost): string => password_hash($password, PASSWORD_BCRYPT, ['cost' => $cost]);
$generator = 'PHP password_hash()';

if (is_file($autoload)) {
    require $autoload;

    if (class_exists(Illuminate\Hashing\BcryptHasher::class)) {
        $make = static fn (string $password, int $cost): string => (new Illuminate\Hashing\BcryptHasher(['rounds' => $cost]))->make($password);
        $generator = 'Illuminate\\Hashing\\BcryptHasher';
    }
}

$cases = [];
$add = static function (string $name, string $password, string $hash) use (&$cases): void {
    $cases[] = [
        'name' => $name,
        'password' => $password,
        'hash' => $hash,
        'php_verify' => password_verify($password, $hash),
    ];
};

$plain = 'correct horse battery staple';

// One hash at the production cost proves a cost-12 hash verifies; the other
// cases use cost 4 so the fixture test stays fast.
$add('bcrypt-12-plain', $plain, $make($plain, 12));

$hash = $make($plain, 4);
$add('bcrypt-04-plain', $plain, $hash);
$add('bcrypt-10-plain', $plain, $make($plain, 10));
$add('bcrypt-04-empty-password', '', $make('', 4));
$add('bcrypt-04-unicode', 'pässwörd🔒', $make('pässwörd🔒', 4));
$add('bcrypt-04-wrong-password', 'Correct horse battery staple', $hash);
$add('bcrypt-04-trailing-space', $plain.' ', $hash);
$add('bcrypt-04-prefix-of-password', 'correct horse', $hash);
$add('bcrypt-legacy-2a', $plain, '$2a$'.substr($hash, 4));
$add('bcrypt-legacy-2b', $plain, '$2b$'.substr($hash, 4));

$bytes72 = str_repeat('a', 72);
$add('bcrypt-72-bytes', $bytes72, $make($bytes72, 4));
$add('bcrypt-72-bytes-plus-suffix', $bytes72.'ignored', $make($bytes72, 4));
$add('bcrypt-100-bytes', str_repeat('x', 100), $make(str_repeat('x', 100), 4));
$add('bcrypt-100-bytes-first-72', str_repeat('x', 72), $make(str_repeat('x', 100), 4));

$add('malformed-empty-hash', $plain, '');
$add('malformed-plain-text', 'secret', 'secret');
$add('malformed-no-salt', $plain, substr($hash, 0, 7));
$add('malformed-truncated', $plain, substr($hash, 0, 50));
$add('malformed-cost-03', $plain, '$2y$03$'.substr($hash, 7));
$add('malformed-cost-32', $plain, '$2y$32$'.substr($hash, 7));
$add('malformed-uppercase-prefix', $plain, '$2Y$'.substr($hash, 4));
$add('malformed-trailing-newline', $plain, $hash."\n");
$add('malformed-trailing-space', $plain, $hash.' ');
$add('malformed-changed-digest', $plain, substr_replace($hash, $hash[40] === 'A' ? 'B' : 'A', 40, 1));

$fixture = [
    'generated_by' => $generator,
    'php_version' => PHP_VERSION,
    'cases' => $cases,
];

$json = json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
file_put_contents(__DIR__.'/hashes.json', $json.PHP_EOL);

echo 'Wrote '.count($cases)." cases with {$generator} on PHP ".PHP_VERSION.PHP_EOL;
