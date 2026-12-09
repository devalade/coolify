<?php

/**
 * Verifies a Go-registered passkey the way the PHP application would: it runs
 * the attestation ceremony on the Go-generated options and credential, then
 * the assertion ceremony on the stored record and a Go-signed assertion.
 *
 * Reads one JSON object on stdin and exits non-zero when PHP refuses either
 * ceremony. Used by TestU003PHPAcceptsAGoPasskey.
 */

declare(strict_types=1);

use Webauthn\AttestationStatement\AttestationStatementSupportManager;
use Webauthn\AttestationStatement\NoneAttestationStatementSupport;
use Webauthn\AuthenticatorAssertionResponseValidator;
use Webauthn\AuthenticatorAttestationResponseValidator;
use Webauthn\CeremonyStep\CeremonyStepManagerFactory;
use Webauthn\CredentialRecord;
use Webauthn\Denormalizer\WebauthnSerializerFactory;
use Webauthn\PublicKeyCredential;
use Webauthn\PublicKeyCredentialCreationOptions;
use Webauthn\PublicKeyCredentialRequestOptions;

require $argv[1] ?? __DIR__.'/../../../../../vendor/autoload.php';

$input = json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR);

$manager = AttestationStatementSupportManager::create();
$manager->add(NoneAttestationStatementSupport::create());
$serializer = (new WebauthnSerializerFactory($manager))->create();

$factory = new CeremonyStepManagerFactory;
$factory->setAllowedOrigins([$input['origin']]);
$factory->setAttestationStatementSupportManager($manager);

$creationOptions = $serializer->denormalize($input['registration_options'], PublicKeyCredentialCreationOptions::class, 'json');
$registration = $serializer->deserialize(json_encode($input['registration_credential']), PublicKeyCredential::class, 'json');
$record = AuthenticatorAttestationResponseValidator::create($factory->creationCeremony())
    ->check($registration->response, $creationOptions, $input['rp_id']);

$requestOptions = $serializer->denormalize($input['verification_options'], PublicKeyCredentialRequestOptions::class, 'json');
$assertion = $serializer->deserialize(json_encode($input['verification_credential']), PublicKeyCredential::class, 'json');
$updated = AuthenticatorAssertionResponseValidator::create($factory->requestCeremony())
    ->check($record, $assertion->response, $requestOptions, $input['rp_id'], $record->userHandle);

echo json_encode([
    'ok' => true,
    'credential_id' => rtrim(strtr(base64_encode($record->publicKeyCredentialId), '+/', '-_'), '='),
    'counter' => $updated->counter,
], JSON_THROW_ON_ERROR);
