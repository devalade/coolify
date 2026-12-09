<?php

/**
 * Generates the U0-03 passkey fixtures from the real PHP WebAuthn code the
 * application uses (web-auth/webauthn-lib 5.3 through laravel/passkeys).
 *
 * Run from go/:
 *
 *   php internal/webauthn/testdata/u003/generate_fixtures.php <vendor/autoload.php>
 *
 * The output, fixtures.json, holds:
 *  - the relying party and the user handle the PHP model derives,
 *  - registration options as PHP serializes them for the session and as PHP
 *    sends them to the browser,
 *  - the browser credential a PHP-validating authenticator would send, and the
 *    CredentialRecord PHP stores for it,
 *  - the same for an assertion that logs that passkey in.
 *
 * The authenticator is simulated with a fixed P-256 key, so a regenerated
 * fixture differs only when the PHP code or the inputs change.
 */

declare(strict_types=1);

use Cose\Algorithms;
use Symfony\Component\Serializer\Normalizer\AbstractObjectNormalizer;
use Symfony\Component\Serializer\SerializerInterface;
use Webauthn\AttestationStatement\AttestationStatementSupportManager;
use Webauthn\AttestationStatement\NoneAttestationStatementSupport;
use Webauthn\AuthenticatorAssertionResponseValidator;
use Webauthn\AuthenticatorAttestationResponseValidator;
use Webauthn\AuthenticatorSelectionCriteria;
use Webauthn\CeremonyStep\CeremonyStepManagerFactory;
use Webauthn\Denormalizer\WebauthnSerializerFactory;
use Webauthn\PublicKeyCredential;
use Webauthn\PublicKeyCredentialCreationOptions;
use Webauthn\PublicKeyCredentialDescriptor;
use Webauthn\PublicKeyCredentialParameters;
use Webauthn\PublicKeyCredentialRequestOptions;
use Webauthn\PublicKeyCredentialRpEntity;
use Webauthn\PublicKeyCredentialUserEntity;

require $argv[1] ?? __DIR__.'/../../../../../vendor/autoload.php';

const RP_ID = 'coolify.example.com';
const ORIGIN = 'https://'.RP_ID;
const APP_KEY = 'base64:MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=';
const USER_ID = 1;
const USER_EMAIL = 'jane@example.com';
const USER_NAME = 'Jane Cooper';

// A fixed P-256 key for the simulated authenticator. Test material only.
const PRIVATE_KEY_PEM = <<<'PEM'
-----BEGIN EC PRIVATE KEY-----
MHcCAQEEIDHhd5mogJgvLHkIZpKdbckUtfjOOLu4WeDi2UR/JminoAoGCCqGSM49
AwEHoUQDQgAEBMCjb3DzOmJwqB5LqBSnNtd8aUCC5AdPoEpUikaZWM/GSxSGZJQ2
shm93lPhKX/2F7FInn3VPh1KSFO6yUXCkA==
-----END EC PRIVATE KEY-----
PEM;

function b64url(string $bytes): string
{
    return rtrim(strtr(base64_encode($bytes), '+/', '-_'), '=');
}

function b64url_decode(string $value): string
{
    return base64_decode(strtr($value, '-_', '+/'), true) ?: '';
}

final readonly class CborMap
{
    public function __construct(public array $pairs)
    {
    }
}

final readonly class CborBytes
{
    public function __construct(public string $bytes)
    {
    }
}

function cbor_head(int $major, int $value): string
{
    if ($value < 24) {
        return chr(($major << 5) | $value);
    }
    if ($value < 256) {
        return chr(($major << 5) | 24).chr($value);
    }
    if ($value < 65536) {
        return chr(($major << 5) | 25).pack('n', $value);
    }

    return chr(($major << 5) | 26).pack('N', $value);
}

function cbor_encode(mixed $value): string
{
    if ($value instanceof CborBytes) {
        return cbor_head(2, strlen($value->bytes)).$value->bytes;
    }
    if ($value instanceof CborMap) {
        $out = cbor_head(5, count($value->pairs));
        foreach ($value->pairs as [$key, $item]) {
            $out .= cbor_encode($key).cbor_encode($item);
        }

        return $out;
    }
    if (is_int($value)) {
        return $value >= 0 ? cbor_head(0, $value) : cbor_head(1, -1 - $value);
    }
    if (is_string($value)) {
        return cbor_head(3, strlen($value)).$value;
    }
    if (is_array($value)) {
        if (array_is_list($value)) {
            $out = cbor_head(4, count($value));
            foreach ($value as $item) {
                $out .= cbor_encode($item);
            }

            return $out;
        }
        $pairs = [];
        foreach ($value as $key => $item) {
            $pairs[] = [$key, $item];
        }

        return cbor_encode(new CborMap($pairs));
    }
    throw new RuntimeException('cannot encode '.get_debug_type($value).' as CBOR');
}

/** @return array{x: string, y: string, key: OpenSSLAsymmetricKey} */
function ecKey(): array
{
    $key = openssl_pkey_get_private(PRIVATE_KEY_PEM);
    if ($key === false) {
        throw new RuntimeException('the fixture private key does not parse');
    }
    $details = openssl_pkey_get_details($key);

    return ['x' => $details['ec']['x'], 'y' => $details['ec']['y'], 'key' => $key];
}

function coseEs256(string $x, string $y): string
{
    return cbor_encode(new CborMap([
        [1, 2],          // kty: EC2
        [3, -7],         // alg: ES256
        [-1, 1],         // crv: P-256
        [-2, new CborBytes($x)],
        [-3, new CborBytes($y)],
    ]));
}

function authData(string $credentialId, string $coseKey, int $counter, int $flags): string
{
    return hash('sha256', RP_ID, true)
        .chr($flags)
        .pack('N', $counter)
        .str_repeat("\0", 16) // zero AAGUID: the "unknown" sentinel
        .pack('n', strlen($credentialId))
        .$credentialId
        .$coseKey;
}

function clientData(string $type, string $challenge): string
{
    return json_encode([
        'type' => $type,
        'challenge' => b64url($challenge),
        'origin' => ORIGIN,
        'crossOrigin' => false,
    ], JSON_THROW_ON_ERROR);
}

function browserCredential(string $credentialId, array $response): array
{
    return [
        'id' => b64url($credentialId),
        'rawId' => base64_encode($credentialId),
        'type' => 'public-key',
        'response' => $response,
        'clientExtensionResults' => [],
        'authenticatorAttachment' => 'platform',
    ];
}

function toBrowser(SerializerInterface $serializer, mixed $data): array
{
    return $serializer->normalize($data, 'json', [AbstractObjectNormalizer::SKIP_NULL_VALUES => true]);
}

$manager = AttestationStatementSupportManager::create();
$manager->add(NoneAttestationStatementSupport::create());
$serializer = (new WebauthnSerializerFactory($manager))->create();

$factory = new CeremonyStepManagerFactory;
$factory->setAllowedOrigins([ORIGIN]);
$factory->setAttestationStatementSupportManager($manager);

$handle = hash_hmac('sha256', 'users|'.USER_ID, APP_KEY);

function registrationFixture(SerializerInterface $serializer, CeremonyStepManagerFactory $factory, string $handle, string $seed, string $challengeSeed): array
{
    $credentialId = hash('sha256', $seed, true);
    $key = ecKey();
    $coseKey = coseEs256($key['x'], $key['y']);
    $challenge = hash('sha256', $challengeSeed, true);

    $options = PublicKeyCredentialCreationOptions::create(
        rp: PublicKeyCredentialRpEntity::create(name: RP_ID, id: RP_ID),
        user: PublicKeyCredentialUserEntity::create(USER_EMAIL, $handle, USER_NAME),
        challenge: $challenge,
        pubKeyCredParams: [
            PublicKeyCredentialParameters::create('public-key', Algorithms::COSE_ALGORITHM_ES256),
            PublicKeyCredentialParameters::create('public-key', Algorithms::COSE_ALGORITHM_RS256),
        ],
        authenticatorSelection: AuthenticatorSelectionCriteria::create(
            authenticatorAttachment: null,
            userVerification: AuthenticatorSelectionCriteria::USER_VERIFICATION_REQUIREMENT_REQUIRED,
            residentKey: AuthenticatorSelectionCriteria::RESIDENT_KEY_REQUIREMENT_REQUIRED,
        ),
        attestation: PublicKeyCredentialCreationOptions::ATTESTATION_CONVEYANCE_PREFERENCE_NONE,
        excludeCredentials: [],
        timeout: 60000,
    );

    $credential = browserCredential($credentialId, [
        'clientDataJSON' => b64url(clientData('webauthn.create', $challenge)),
        'attestationObject' => base64_encode(cbor_encode(new CborMap([
            ['fmt', 'none'],
            ['attStmt', new CborMap([])],
            ['authData', new CborBytes(authData($credentialId, $coseKey, 0, 0x45))],
        ]))),
        'transports' => ['internal'],
    ]);

    $parsed = $serializer->deserialize(
        json_encode($credential, JSON_THROW_ON_ERROR),
        PublicKeyCredential::class,
        'json',
    );
    $record = AuthenticatorAttestationResponseValidator::create($factory->creationCeremony())
        ->check($parsed->response, $options, RP_ID);

    return [
        'options_browser' => toBrowser($serializer, $options),
        'options_serialized' => $serializer->serialize($options, 'json'),
        'credential' => $credential,
        'stored_credential' => json_decode($serializer->serialize($record, 'json'), true, flags: JSON_THROW_ON_ERROR),
        'record' => $record,
        'credential_id' => $credentialId,
        'key' => $key,
    ];
}

$primary = registrationFixture($serializer, $factory, $handle, 'u003-fixture-credential', 'u003-registration-challenge');
$alternative = registrationFixture($serializer, $factory, $handle, 'u003-second-credential', 'u003-second-registration-challenge');

// Assertion of the primary passkey.
$loginChallenge = hash('sha256', 'u003-login-challenge', true);

$requestOptions = PublicKeyCredentialRequestOptions::create(
    challenge: $loginChallenge,
    rpId: RP_ID,
    allowCredentials: [PublicKeyCredentialDescriptor::create('public-key', $primary['credential_id'])],
    userVerification: AuthenticatorSelectionCriteria::USER_VERIFICATION_REQUIREMENT_REQUIRED,
    timeout: 60000,
);

$assertionAuthData = hash('sha256', RP_ID, true).chr(0x05).pack('N', 1);
$assertionClientData = clientData('webauthn.get', $loginChallenge);
openssl_sign($assertionAuthData.hash('sha256', $assertionClientData, true), $signature, $primary['key']['key'], OPENSSL_ALGO_SHA256);

$assertionCredential = browserCredential($primary['credential_id'], [
    'clientDataJSON' => b64url($assertionClientData),
    'authenticatorData' => b64url($assertionAuthData),
    'signature' => b64url($signature),
    'userHandle' => b64url($handle),
]);

$parsedAssertion = $serializer->deserialize(
    json_encode($assertionCredential, JSON_THROW_ON_ERROR),
    PublicKeyCredential::class,
    'json',
);
$verified = AuthenticatorAssertionResponseValidator::create($factory->requestCeremony())
    ->check($primary['record'], $parsedAssertion->response, $requestOptions, RP_ID, $primary['record']->userHandle);

$fixtures = [
    'rp_id' => RP_ID,
    'origin' => ORIGIN,
    'app_key' => APP_KEY,
    'user_id' => USER_ID,
    'user_handle' => $handle,
    'registration' => [
        'options_browser' => $primary['options_browser'],
        'options_serialized' => $primary['options_serialized'],
        'credential' => $primary['credential'],
        'stored_credential' => $primary['stored_credential'],
    ],
    'registration_alt' => [
        'options_browser' => $alternative['options_browser'],
        'options_serialized' => $alternative['options_serialized'],
        'credential' => $alternative['credential'],
        'stored_credential' => $alternative['stored_credential'],
    ],
    'verification' => [
        'options_browser' => toBrowser($serializer, $requestOptions),
        'options_serialized' => $serializer->serialize($requestOptions, 'json'),
        'credential' => $assertionCredential,
        'stored_credential_after' => json_decode($serializer->serialize($verified, 'json'), true, flags: JSON_THROW_ON_ERROR),
    ],
];

file_put_contents(
    __DIR__.'/fixtures.json',
    json_encode($fixtures, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR)."\n",
);

echo "wrote fixtures.json\n";
