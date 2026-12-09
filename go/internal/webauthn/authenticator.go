package webauthn

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
)

// Authenticator data flags.
const (
	flagUserPresent    = 0x01
	flagUserVerified   = 0x04
	flagBackupEligible = 0x08
	flagBackedUp       = 0x10
	flagAttestedData   = 0x40
	flagExtensions     = 0x80
)

type authenticatorData struct {
	rpIDHash      []byte
	flags         byte
	counter       uint32
	aaguid        []byte
	credentialID  []byte
	credentialKey []byte
}

func (d authenticatorData) userPresent() bool  { return d.flags&flagUserPresent != 0 }
func (d authenticatorData) userVerified() bool { return d.flags&flagUserVerified != 0 }
func (d authenticatorData) backupEligible() bool {
	return d.flags&flagBackupEligible != 0
}
func (d authenticatorData) backedUp() bool { return d.flags&flagBackedUp != 0 }

// parseAuthenticatorData reads the binary authenticator data of a ceremony. A
// registration carries the attested credential data, an assertion does not.
func parseAuthenticatorData(raw []byte) (authenticatorData, error) {
	var data authenticatorData

	if len(raw) < 37 {
		return data, invalidf("Unable to verify passkey. Please try again.")
	}

	data.rpIDHash = raw[:32]
	data.flags = raw[32]
	data.counter = binary.BigEndian.Uint32(raw[33:37])
	rest := raw[37:]

	if data.flags&flagAttestedData != 0 {
		if len(rest) < 18 {
			return data, invalidf("Unable to verify passkey. Please try again.")
		}
		data.aaguid = rest[:16]
		length := int(binary.BigEndian.Uint16(rest[16:18]))
		rest = rest[18:]
		if len(rest) < length {
			return data, invalidf("Unable to verify passkey. Please try again.")
		}
		data.credentialID = rest[:length]
		rest = rest[length:]

		key, after, err := decodeCBOR(rest)
		if err != nil {
			return data, invalidf("Unable to verify passkey. Please try again.")
		}
		if _, err := cborMap(key); err != nil {
			return data, invalidf("Unable to verify passkey. Please try again.")
		}
		data.credentialKey = rest[:len(rest)-len(after)]
		rest = after
	}

	if data.flags&flagExtensions != 0 {
		_, after, err := decodeCBOR(rest)
		if err != nil {
			return data, invalidf("Unable to verify passkey. Please try again.")
		}
		rest = after
	}

	if len(rest) != 0 {
		return data, invalidf("Unable to verify passkey. Please try again.")
	}

	return data, nil
}

// checkClientData reads a clientDataJSON: the ceremony type, the challenge
// this stack issued, and an origin the relying party allows.
func checkClientData(encoded, ceremony string, challenge string, rp RelyingParty) ([]byte, error) {
	raw, err := Decode(encoded)
	if err != nil {
		return nil, invalidf("Unable to verify passkey. Please try again.")
	}

	var data clientData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, invalidf("Unable to verify passkey. Please try again.")
	}
	if data.Type != ceremony {
		return nil, invalidf("Unable to verify passkey. Please try again.")
	}

	issued, err := Decode(challenge)
	if err != nil || len(issued) == 0 {
		return nil, invalidf("Unable to verify passkey. Please try again.")
	}
	answered, err := Decode(data.Challenge)
	if err != nil || subtle.ConstantTimeCompare(issued, answered) != 1 {
		return nil, invalidf("Unable to verify passkey. Please try again.")
	}

	if !rp.Allows(data.Origin) {
		return nil, invalidf("Unable to verify passkey. Please try again.")
	}

	return raw, nil
}

// checkRelyingParty compares the authenticator's hash of the relying party
// identifier with this stack's.
func checkRelyingParty(data authenticatorData, rpID string) error {
	expected := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(expected[:], data.rpIDHash) != 1 {
		return invalidf("Unable to verify passkey. Please try again.")
	}

	return nil
}

// verifySignature checks an assertion signature with the public key of the
// stored credential. The two algorithms the application offers are supported:
// ES256 and RS256.
func verifySignature(coseKey, signed, signature []byte) error {
	key, _, err := decodeCBOR(coseKey)
	if err != nil {
		return invalidf("Unable to verify passkey. Please try again.")
	}
	pairs, err := cborMap(key)
	if err != nil {
		return invalidf("Unable to verify passkey. Please try again.")
	}

	algorithm, _ := cborInt(pairs[int64(3)])
	digest := sha256.Sum256(signed)

	switch algorithm {
	case AlgorithmES256:
		x, err := cborBytes(pairs[int64(-2)])
		if err != nil {
			return invalidf("Unable to verify passkey. Please try again.")
		}
		y, err := cborBytes(pairs[int64(-3)])
		if err != nil {
			return invalidf("Unable to verify passkey. Please try again.")
		}
		public := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !ecdsa.VerifyASN1(public, digest[:], signature) {
			return invalidf("Unable to verify passkey. Please try again.")
		}

		return nil
	case AlgorithmRS256:
		modulus, err := cborBytes(pairs[int64(-1)])
		if err != nil {
			return invalidf("Unable to verify passkey. Please try again.")
		}
		exponent, err := cborBytes(pairs[int64(-2)])
		if err != nil {
			return invalidf("Unable to verify passkey. Please try again.")
		}
		public := &rsa.PublicKey{N: new(big.Int).SetBytes(modulus), E: int(bytesToInt(exponent))}
		if err := rsa.VerifyPKCS1v15(public, crypto.SHA256, digest[:], signature); err != nil {
			return invalidf("Unable to verify passkey. Please try again.")
		}

		return nil
	}

	return invalidf("Unable to verify passkey. Please try again.")
}

// keyAlgorithm returns the COSE algorithm of a stored public key, refusing one
// the application does not offer.
func keyAlgorithm(coseKey []byte) (int64, error) {
	key, _, err := decodeCBOR(coseKey)
	if err != nil {
		return 0, invalidf("Unable to register passkey. Please try again.")
	}
	pairs, err := cborMap(key)
	if err != nil {
		return 0, invalidf("Unable to register passkey. Please try again.")
	}

	algorithm, err := cborInt(pairs[int64(3)])
	if err != nil {
		return 0, invalidf("Unable to register passkey. Please try again.")
	}

	return algorithm, nil
}

// checkUserHandle compares the handle an authenticator fills a discoverable
// login with against the one stored on the credential.
func checkUserHandle(stored string, answered []byte) error {
	if len(answered) == 0 {
		return nil
	}
	expected, err := Decode(stored)
	if err != nil || subtle.ConstantTimeCompare(expected, answered) != 1 {
		return invalidf("This passkey can no longer be used. Please remove it from your account and register a new one.")
	}

	return nil
}

// formUUID writes 16 bytes as the dashed lowercase UUID a PHP Uuid normalizes
// to.
func formUUID(value []byte) string {
	if len(value) != 16 {
		return strings.Repeat("0", 8) + "-0000-0000-0000-" + strings.Repeat("0", 12)
	}

	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16])
}

func bytesToInt(value []byte) uint64 {
	var result uint64
	for _, item := range value {
		result = result<<8 | uint64(item)
	}

	return result
}
