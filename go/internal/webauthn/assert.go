package webauthn

import (
	"bytes"
	"crypto/sha256"
)

// ValidateAssertion checks an authentication ceremony against the stored
// credential and returns the record with its updated signature counter and
// backup state, as the PHP assertion validator does.
func ValidateAssertion(rp RelyingParty, record CredentialRecord, options RequestOptions, payload CredentialPayload) (CredentialRecord, error) {
	credentialID, err := payload.CredentialID()
	if err != nil {
		return record, err
	}
	storedID, err := record.CredentialID()
	if err != nil {
		return record, invalidf("Unable to verify passkey. Please try again.")
	}
	if !bytes.Equal(credentialID, storedID) {
		return record, invalidf("Unable to verify passkey. Please try again.")
	}
	if err := u003CheckAllowedCredentials(credentialID, options.AllowCredentials); err != nil {
		return record, err
	}

	var response AssertionResponse
	if err := payload.ResponseInto(&response); err != nil {
		return record, err
	}

	userHandle, err := Decode(response.UserHandle)
	if err != nil {
		userHandle = nil
	}
	if err := checkUserHandle(record.UserHandle, userHandle); err != nil {
		return record, err
	}

	rawClientData, err := checkClientData(response.ClientDataJSON, "webauthn.get", options.Challenge, rp)
	if err != nil {
		return record, err
	}

	rawAuthData, err := Decode(response.AuthenticatorData)
	if err != nil {
		return record, invalidf("Unable to verify passkey. Please try again.")
	}
	data, err := parseAuthenticatorData(rawAuthData)
	if err != nil {
		return record, err
	}

	rpID := options.RPID
	if rpID == "" {
		rpID = rp.ID
	}
	if err := checkRelyingParty(data, rpID); err != nil {
		return record, err
	}
	if !data.userPresent() {
		return record, invalidf("User was not present.")
	}
	if options.UserVerification == "required" && !data.userVerified() {
		return record, invalidf("User authentication required.")
	}
	if err := checkBackupBits(data); err != nil {
		return record, err
	}

	signature, err := Decode(response.Signature)
	if err != nil {
		return record, invalidf("Unable to verify passkey. Please try again.")
	}
	publicKey, err := Decode(record.CredentialPublicKey)
	if err != nil {
		return record, invalidf("Unable to verify passkey. Please try again.")
	}
	digest := sha256.Sum256(rawClientData)
	signed := append(append([]byte{}, rawAuthData...), digest[:]...)
	if err := verifySignature(publicKey, signed, signature); err != nil {
		return record, err
	}

	if record.BackupEligible != nil && *record.BackupEligible != data.backupEligible() {
		return record, invalidf("The backup eligibility flag does not match the value recorded for the credential.")
	}

	if data.counter != 0 || record.Counter != 0 {
		if data.counter <= record.Counter {
			return record, invalidf("Invalid counter.")
		}
	}

	backupEligible := data.backupEligible()
	backupStatus := data.backedUp()
	if record.BackupEligible == nil {
		record.BackupEligible = &backupEligible
	}
	record.BackupStatus = &backupStatus
	if record.UVInitialized != nil && !*record.UVInitialized {
		verified := data.userVerified()
		record.UVInitialized = &verified
	}
	record.Counter = data.counter

	return record, nil
}

// u003CheckAllowedCredentials refuses a credential the request did not name.
func u003CheckAllowedCredentials(credentialID []byte, allowed []Descriptor) error {
	if len(allowed) == 0 {
		return nil
	}

	for _, descriptor := range allowed {
		id, err := Decode(descriptor.ID)
		if err != nil {
			continue
		}
		if bytes.Equal(id, credentialID) {
			return nil
		}
	}

	return invalidf("The credential ID is not allowed.")
}
