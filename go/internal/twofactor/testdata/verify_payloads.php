<?php

/**
 * Decrypts the two-factor columns Go wrote and checks its one-time password,
 * so the Go port of the setup flow is verified against the PHP libraries the
 * application uses.
 *
 * Reads JSON on stdin: app_key, cipher, encrypted_secret,
 * encrypted_recovery_codes, code, timestamp. Writes JSON on stdout: secret,
 * recovery_codes, code_valid, error.
 */

$autoload = $argv[1] ?? getenv('COOLIFY_PHP_AUTOLOAD');
require $autoload;

use Illuminate\Encryption\Encrypter;
use PragmaRX\Google2FA\Google2FA;

$input = json_decode(stream_get_contents(STDIN), true);
$encrypter = new Encrypter(base64_decode(substr($input['app_key'], 7)), $input['cipher']);

$output = ['secret' => null, 'recovery_codes' => null, 'code_valid' => false, 'error' => null];

try {
    $secret = $encrypter->decrypt($input['encrypted_secret']);
    $codes = json_decode($encrypter->decrypt($input['encrypted_recovery_codes']), true);
    $output['secret'] = $secret;
    $output['recovery_codes'] = $codes;
    $output['code_valid'] = (new Google2FA())->oathTotp($secret, intdiv((int) $input['timestamp'], 30)) === $input['code'];
} catch (Throwable $error) {
    $output['error'] = $error->getMessage();
}

echo json_encode($output);
