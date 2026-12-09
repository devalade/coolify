<?php

/**
 * Writes values.json: TOTP codes, a QR URL and Fortify-encrypted two-factor
 * columns produced by the PHP libraries the application uses, so the Go port
 * is checked against real PHP output.
 *
 * Run from the repository root:
 *
 *   COOLIFY_PHP_AUTOLOAD=/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php \
 *       php go/internal/twofactor/testdata/generate.php
 */

$autoload = getenv('COOLIFY_PHP_AUTOLOAD')
    ?: '/Users/macuser/Works/opensource/coollabsio/coolify/vendor/autoload.php';
require $autoload;

use Illuminate\Encryption\Encrypter;
use Laravel\Fortify\RecoveryCode;
use PragmaRX\Google2FA\Google2FA;

$appKey = 'base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=';
$encrypter = new Encrypter(base64_decode(substr($appKey, 7)), 'aes-256-cbc');
$google2fa = new Google2FA();

$secret = 'JBSWY3DPEHPK3PXP';
$company = 'Coolify';
$account = 'jane@example.com';

$codes = [];
foreach ([0, 1, 9061, 59920000, 59920001] as $counter) {
    $codes[] = [
        'timestamp' => $counter * 30,
        'code' => $google2fa->oathTotp($secret, $counter),
    ];
}

$recoveryCodes = [];
for ($i = 0; $i < 8; $i++) {
    $recoveryCodes[] = RecoveryCode::generate();
}

$fixture = [
    'app_key' => $appKey,
    'cipher' => 'aes-256-cbc',
    'secret' => $secret,
    'encrypted_secret' => $encrypter->encrypt($secret),
    'recovery_codes' => $recoveryCodes,
    'encrypted_recovery_codes' => $encrypter->encrypt(json_encode($recoveryCodes)),
    'qr_code_url' => $google2fa->getQRCodeUrl($company, $account, $secret),
    'codes' => $codes,
];

// The VENDOR lines carry a random IV: remove it so regenerating the fixture is
// a no-op in git.
file_put_contents(__DIR__.'/values.json', json_encode($fixture, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");

echo "wrote values.json\n";
