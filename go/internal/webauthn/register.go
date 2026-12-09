package webauthn

import (
	"crypto/subtle"
)

// ValidateRegistration checks a registration ceremony and returns the
// credential record to store, as the PHP attestation validator does.
func ValidateRegistration(rp RelyingParty, options CreationOptions, payload CredentialPayload) (CredentialRecord, error) {
	var record CredentialRecord

	credentialID, err := payload.CredentialID()
	if err != nil {
		return record, err
	}

	var response AttestationResponse
	if err := payload.ResponseInto(&response); err != nil {
		return record, err
	}

	if _, err := checkClientData(response.ClientDataJSON, "webauthn.create", options.Challenge, rp); err != nil {
		return record, err
	}

	attestation, err := decodeBase64(response.AttestationObject)
	if err != nil {
		return record, invalidf("Unable to register passkey. Please try again.")
	}
	object, _, err := decodeCBOR(attestation)
	if err != nil {
		return record, invalidf("Unable to register passkey. Please try again.")
	}
	pairs, err := cborMap(object)
	if err != nil {
		return record, invalidf("Unable to register passkey. Please try again.")
	}

	format, err := cborText(pairs["fmt"])
	if err != nil || format != "none" {
		return record, invalidf("Unable to register passkey. Please try again.")
	}
	statement, err := cborMap(pairs["attStmt"])
	if err != nil || len(statement) != 0 {
		return record, invalidf("Unable to register passkey. Please try again.")
	}

	raw, err := cborBytes(pairs["authData"])
	if err != nil {
		return record, invalidf("Unable to register passkey. Please try again.")
	}
	data, err := parseAuthenticatorData(raw)
	if err != nil {
		return record, err
	}
	if len(data.credentialID) == 0 || len(data.credentialKey) == 0 {
		return record, invalidf("There is no attested credential data.")
	}
	if err := checkRelyingParty(data, rp.ID); err != nil {
		return record, err
	}
	if !data.userPresent() {
		return record, invalidf("User was not present.")
	}
	if options.AuthenticatorSelection.UserVerification == "required" && !data.userVerified() {
		return record, invalidf("User authentication required.")
	}
	if subtle.ConstantTimeCompare(credentialID, data.credentialID) != 1 {
		return record, invalidf("Invalid credential format.")
	}
	if len(credentialID) > 1023 {
		return record, invalidf("Credential ID too long.")
	}
	if err := checkAllowedAlgorithm(data.credentialKey, options.PubKeyCredParams); err != nil {
		return record, err
	}
	if err := checkBackupBits(data); err != nil {
		return record, err
	}

	backupEligible := data.backupEligible()
	backupStatus := data.backedUp()
	verified := data.userVerified()

	record = CredentialRecord{
		PublicKeyCredentialID: Encode(credentialID),
		Type:                  "public-key",
		Transports:            append([]string{}, response.Transports...),
		AttestationType:       format,
		TrustPath:             []any{},
		AAGUID:                formUUID(data.aaguid),
		CredentialPublicKey:   Encode(data.credentialKey),
		UserHandle:            options.User.ID,
		Counter:               data.counter,
		BackupEligible:        &backupEligible,
		BackupStatus:          &backupStatus,
		UVInitialized:         &verified,
	}

	return record, nil
}

// checkAllowedAlgorithm refuses a credential whose algorithm the relying party
// did not offer.
func checkAllowedAlgorithm(coseKey []byte, parameters []Parameter) error {
	algorithm, err := keyAlgorithm(coseKey)
	if err != nil {
		return err
	}

	allowed := parameters
	if len(allowed) == 0 {
		allowed = []Parameter{{Alg: AlgorithmES256}, {Alg: AlgorithmRS256}}
	}
	for _, parameter := range allowed {
		if int64(parameter.Alg) == algorithm {
			return nil
		}
	}

	return invalidf("Unable to register passkey. Please try again.")
}

// checkBackupBits refuses authenticator data that claims a backup without being
// eligible for one, as CheckBackupBitsAreConsistent does.
func checkBackupBits(data authenticatorData) error {
	if !data.backupEligible() && data.backedUp() {
		return invalidf("Backup up bit is set but the backup is not eligible.")
	}

	return nil
}
