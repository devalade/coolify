// Package webauthn reads and writes the WebAuthn payloads of the Coolify
// passkey login: it generates the creation and request options, validates the
// authenticator responses, and keeps the credential record in the JSON shape
// the PHP application stores, so a passkey registered on either stack works on
// the other during the move.
package webauthn

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/db"
)

// Timeout is config('passkeys.timeout'): how many milliseconds the browser may
// spend on a ceremony.
const Timeout = 60000

// Session keys of the pending options, as the PHP application names them.
const (
	RegistrationOptionsKey = "passkey.registration_options"
	VerificationOptionsKey = "passkey.verification_options"
)

// Algorithms the application offers, as the passkeys package advertises them:
// ES256 (ECDSA P-256), then RS256 (RSA) for older Windows Hello authenticators.
const (
	AlgorithmES256 = -7
	AlgorithmRS256 = -257
)

// InvalidError is a credential a user can fix: a wrong challenge, an origin
// that does not match, a signature that does not verify. The message is what
// the page shows, as the PHP InvalidPasskeyException messages are.
type InvalidError struct {
	Message string
}

func (e *InvalidError) Error() string { return e.Message }

// MessageOf returns the user-facing message of err, or fallback when err is
// not an InvalidError.
func MessageOf(err error, fallback string) string {
	var invalid *InvalidError
	if errors.As(err, &invalid) {
		return invalid.Message
	}

	return fallback
}

func invalidf(format string, args ...any) error {
	return &InvalidError{Message: fmt.Sprintf(format, args...)}
}

// RelyingParty is a resolved relying party: the identifier the browser checks
// the credential against, and the origins allowed to run a ceremony.
type RelyingParty struct {
	ID      string
	Origins []string
}

// Allows reports whether origin is one of the relying party's origins.
func (rp RelyingParty) Allows(origin string) bool {
	for _, allowed := range rp.Origins {
		if allowed == origin {
			return true
		}
	}

	return false
}

// Descriptor names one credential, in the JSON shape the browser reads.
type Descriptor struct {
	Type       string   `json:"type"`
	ID         string   `json:"id"`
	Transports []string `json:"transports,omitempty"`
}

// Parameter is one public key algorithm the relying party accepts.
type Parameter struct {
	Type string `json:"type"`
	Alg  int    `json:"alg"`
}

// Selection is how the authenticator is asked to behave.
type Selection struct {
	AuthenticatorAttachment *string `json:"authenticatorAttachment,omitempty"`
	RequireResidentKey      *bool   `json:"requireResidentKey,omitempty"`
	UserVerification        string  `json:"userVerification"`
	ResidentKey             string  `json:"residentKey,omitempty"`
}

type rpEntity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type userEntity struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

// CreationOptions are PublicKeyCredentialCreationOptions, in the JSON shape
// the session holds.
type CreationOptions struct {
	Challenge              string       `json:"challenge"`
	Timeout                int          `json:"timeout"`
	RP                     rpEntity     `json:"rp"`
	User                   userEntity   `json:"user"`
	PubKeyCredParams       []Parameter  `json:"pubKeyCredParams"`
	AuthenticatorSelection Selection    `json:"authenticatorSelection"`
	Attestation            string       `json:"attestation"`
	ExcludeCredentials     []Descriptor `json:"excludeCredentials"`
	Hints                  []string     `json:"hints,omitempty"`
	Extensions             any          `json:"extensions,omitempty"`
}

// RequestOptions are PublicKeyCredentialRequestOptions, in the JSON shape the
// session holds.
type RequestOptions struct {
	Challenge        string       `json:"challenge"`
	Timeout          int          `json:"timeout"`
	RPID             string       `json:"rpId"`
	AllowCredentials []Descriptor `json:"allowCredentials"`
	UserVerification string       `json:"userVerification"`
	Hints            []string     `json:"hints,omitempty"`
	Extensions       any          `json:"extensions,omitempty"`
}

// User is the account a new passkey belongs to.
type User struct {
	Handle      []byte
	Name        string
	DisplayName string
}

// NewCreationOptions builds the options for registering a passkey, as
// GenerateRegistrationOptions does: a resident key, user verification
// required, no attestation, ES256 then RS256, the user's credentials excluded.
func NewCreationOptions(rp RelyingParty, user User, exclude []Descriptor) (CreationOptions, error) {
	challenge, err := NewChallenge()
	if err != nil {
		return CreationOptions{}, err
	}

	resident := true
	selection := Selection{
		RequireResidentKey: &resident,
		UserVerification:   "required",
		ResidentKey:        "required",
	}

	return CreationOptions{
		Challenge:              challenge,
		Timeout:                Timeout,
		RP:                     rpEntity{ID: rp.ID, Name: rp.ID},
		User:                   userEntity{ID: Encode(user.Handle), Name: user.Name, DisplayName: user.DisplayName},
		PubKeyCredParams:       []Parameter{{Type: "public-key", Alg: AlgorithmES256}, {Type: "public-key", Alg: AlgorithmRS256}},
		AuthenticatorSelection: selection,
		Attestation:            "none",
		ExcludeCredentials:     append([]Descriptor{}, exclude...),
	}, nil
}

// NewRequestOptions builds the options for signing in or confirming a
// password, as GenerateVerificationOptions does.
func NewRequestOptions(rp RelyingParty, allow []Descriptor) (RequestOptions, error) {
	challenge, err := NewChallenge()
	if err != nil {
		return RequestOptions{}, err
	}

	return RequestOptions{
		Challenge:        challenge,
		Timeout:          Timeout,
		RPID:             rp.ID,
		AllowCredentials: append([]Descriptor{}, allow...),
		UserVerification: "required",
	}, nil
}

// NewChallenge returns 32 random bytes encoded for a browser.
func NewChallenge() (string, error) {
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return "", fmt.Errorf("webauthn: generate a challenge: %w", err)
	}

	return Encode(challenge), nil
}

// CredentialRecord is the stored credential, with the field names of the PHP
// CredentialRecord normalizer so both stacks read the same row.
type CredentialRecord struct {
	PublicKeyCredentialID string         `json:"publicKeyCredentialId"`
	Type                  string         `json:"type"`
	Transports            []string       `json:"transports"`
	AttestationType       string         `json:"attestationType"`
	TrustPath             []any          `json:"trustPath"`
	AAGUID                string         `json:"aaguid"`
	CredentialPublicKey   string         `json:"credentialPublicKey"`
	UserHandle            string         `json:"userHandle"`
	Counter               uint32         `json:"counter"`
	OtherUI               map[string]any `json:"otherUI,omitempty"`
	BackupEligible        *bool          `json:"backupEligible,omitempty"`
	BackupStatus          *bool          `json:"backupStatus,omitempty"`
	UVInitialized         *bool          `json:"uvInitialized,omitempty"`
}

// ParseRecord reads a stored credential from its JSON column.
func ParseRecord(value any) (CredentialRecord, error) {
	var record CredentialRecord

	raw, err := json.Marshal(value)
	if err != nil {
		return record, fmt.Errorf("webauthn: encode the stored credential: %w", err)
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		return record, fmt.Errorf("webauthn: read the stored credential: %w", err)
	}

	return record, nil
}

// Column returns the record in the shape a json column takes.
func (r CredentialRecord) Column() db.JSON[map[string]any] {
	raw, _ := json.Marshal(r)
	var value map[string]any
	// The record is a struct this package wrote, so it always decodes.
	_ = json.Unmarshal(raw, &value)

	return db.NewJSON(value)
}

// CredentialID returns the raw credential identifier.
func (r CredentialRecord) CredentialID() ([]byte, error) {
	return Decode(r.PublicKeyCredentialID)
}

// CredentialPayload is the PublicKeyCredential a browser posts back.
type CredentialPayload struct {
	ID                      string         `json:"id"`
	RawID                   string         `json:"rawId"`
	Type                    string         `json:"type"`
	Response                map[string]any `json:"response"`
	ClientExtensionResults  any            `json:"clientExtensionResults,omitempty"`
	AuthenticatorAttachment string         `json:"authenticatorAttachment,omitempty"`
}

// AttestationResponse is the response of a registration ceremony.
type AttestationResponse struct {
	ClientDataJSON    string   `json:"clientDataJSON"`
	AttestationObject string   `json:"attestationObject"`
	Transports        []string `json:"transports"`
}

// AssertionResponse is the response of an authentication ceremony.
type AssertionResponse struct {
	ClientDataJSON    string `json:"clientDataJSON"`
	AuthenticatorData string `json:"authenticatorData"`
	Signature         string `json:"signature"`
	UserHandle        string `json:"userHandle"`
}

type clientData struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	Origin    string `json:"origin"`
}

// ResponseInto decodes the ceremony response into target.
func (p CredentialPayload) ResponseInto(target any) error {
	raw, err := json.Marshal(p.Response)
	if err != nil {
		return invalidf("Invalid credential format.")
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return invalidf("Invalid credential format.")
	}

	return nil
}

// CredentialID checks the posted identifier against its raw form, as the PHP
// PublicKeyCredential denormalizer does, and returns it.
func (p CredentialPayload) CredentialID() ([]byte, error) {
	if p.Type != "public-key" {
		return nil, invalidf("Invalid credential format.")
	}

	id, err := Decode(p.ID)
	if err != nil {
		return nil, invalidf("Invalid credential format.")
	}
	rawID, err := decodeBase64(p.RawID)
	if err != nil {
		return nil, invalidf("Invalid credential format.")
	}
	if len(id) == 0 || string(id) != string(rawID) {
		return nil, invalidf("Invalid credential format.")
	}

	return id, nil
}

func decodeBase64(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err == nil {
		return decoded, nil
	}

	return Decode(value)
}

// Encode writes bytes as unpadded base64url, as the PHP Base64UrlSafe helper
// does.
func Encode(value []byte) string {
	return base64.RawURLEncoding.EncodeToString(value)
}

// Decode reads unpadded base64url, tolerating the padding a browser may add.
func Decode(value string) ([]byte, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(value, "="))
	if err == nil {
		return decoded, nil
	}

	decoded, err = base64.URLEncoding.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("webauthn: %q is not base64url: %w", value, err)
	}

	return decoded, nil
}
