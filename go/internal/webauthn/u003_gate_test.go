package webauthn_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"app/internal/webauthn"
)

// u003Fixture is fixtures.json, generated from the PHP WebAuthn code by
// testdata/u003/generate_fixtures.php.
type u003Fixture struct {
	RPID         string `json:"rp_id"`
	Origin       string `json:"origin"`
	AppKey       string `json:"app_key"`
	UserID       int64  `json:"user_id"`
	UserHandle   string `json:"user_handle"`
	Registration struct {
		OptionsBrowser    map[string]any `json:"options_browser"`
		OptionsSerialized string         `json:"options_serialized"`
		Credential        map[string]any `json:"credential"`
		StoredCredential  map[string]any `json:"stored_credential"`
	} `json:"registration"`
	Verification struct {
		OptionsBrowser        map[string]any `json:"options_browser"`
		OptionsSerialized     string         `json:"options_serialized"`
		Credential            map[string]any `json:"credential"`
		StoredCredentialAfter map[string]any `json:"stored_credential_after"`
	} `json:"verification"`
}

func u003LoadFixture(t *testing.T) u003Fixture {
	t.Helper()

	data, err := os.ReadFile("testdata/u003/fixtures.json")
	if err != nil {
		t.Fatalf("read the PHP fixture: %v", err)
	}
	var fixture u003Fixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode the PHP fixture: %v", err)
	}

	return fixture
}

// TestU003PHPFixtureRegistersAndLogsIn proves the gate of U0-03: a passkey the
// PHP code registered, with an assertion the PHP code signed, registers,
// verifies, and updates here.
func TestU003PHPFixtureRegistersAndLogsIn(t *testing.T) {
	fixture := u003LoadFixture(t)
	rp := webauthn.RelyingParty{ID: fixture.RPID, Origins: []string{fixture.Origin}}

	var creation webauthn.CreationOptions
	if err := json.Unmarshal([]byte(fixture.Registration.OptionsSerialized), &creation); err != nil {
		t.Fatalf("read the PHP creation options: %v", err)
	}
	var registration webauthn.CredentialPayload
	u003Encode(t, fixture.Registration.Credential, &registration)

	record, err := webauthn.ValidateRegistration(rp, creation, registration)
	if err != nil {
		t.Fatalf("validate the PHP registration: %v", err)
	}
	u003EqualJSON(t, "the stored credential", fixture.Registration.StoredCredential, record)

	var request webauthn.RequestOptions
	if err := json.Unmarshal([]byte(fixture.Verification.OptionsSerialized), &request); err != nil {
		t.Fatalf("read the PHP request options: %v", err)
	}
	var assertion webauthn.CredentialPayload
	u003Encode(t, fixture.Verification.Credential, &assertion)

	updated, err := webauthn.ValidateAssertion(rp, record, request, assertion)
	if err != nil {
		t.Fatalf("validate the PHP assertion: %v", err)
	}
	u003EqualJSON(t, "the verified credential", fixture.Verification.StoredCredentialAfter, updated)

	if _, err := webauthn.ValidateAssertion(rp, updated, request, assertion); err == nil {
		t.Fatal("a replayed assertion with an unchanged counter was accepted")
	}
}

func TestU003RefusesWrongChallengeOriginAndSignature(t *testing.T) {
	fixture := u003LoadFixture(t)
	rp := webauthn.RelyingParty{ID: fixture.RPID, Origins: []string{fixture.Origin}}

	var creation webauthn.CreationOptions
	if err := json.Unmarshal([]byte(fixture.Registration.OptionsSerialized), &creation); err != nil {
		t.Fatal(err)
	}
	var registration webauthn.CredentialPayload
	u003Encode(t, fixture.Registration.Credential, &registration)
	record, err := webauthn.ValidateRegistration(rp, creation, registration)
	if err != nil {
		t.Fatal(err)
	}

	var request webauthn.RequestOptions
	if err := json.Unmarshal([]byte(fixture.Verification.OptionsSerialized), &request); err != nil {
		t.Fatal(err)
	}
	var assertion webauthn.CredentialPayload
	u003Encode(t, fixture.Verification.Credential, &assertion)

	t.Run("challenge", func(t *testing.T) {
		other := request
		other.Challenge, err = webauthn.NewChallenge()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := webauthn.ValidateAssertion(rp, record, other, assertion); err == nil {
			t.Fatal("the assertion of another challenge was accepted")
		}
	})

	t.Run("origin", func(t *testing.T) {
		other := webauthn.RelyingParty{ID: rp.ID, Origins: []string{"https://evil.example.com"}}
		if _, err := webauthn.ValidateAssertion(other, record, request, assertion); err == nil {
			t.Fatal("the assertion of another origin was accepted")
		}
	})

	t.Run("signature", func(t *testing.T) {
		tampered := fixture.Verification.Credential
		response := tampered["response"].(map[string]any)
		response["signature"] = u003FlipBase64URL(t, response["signature"].(string))
		var broken webauthn.CredentialPayload
		u003Encode(t, tampered, &broken)
		if _, err := webauthn.ValidateAssertion(rp, record, request, broken); err == nil {
			t.Fatal("a tampered signature was accepted")
		}
	})
}

// TestU003PHPAcceptsAGoPasskey is the other direction: PHP reads the record Go
// stored and verifies a Go-signed assertion with it.
func TestU003PHPAcceptsAGoPasskey(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := u003PHPAutoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php to verify Go output against PHP")
	}

	origin := "https://coolify.example.com"
	rp := webauthn.RelyingParty{ID: "coolify.example.com", Origins: []string{origin}}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	credentialID := sha256.Sum256([]byte("u003 go credential"))
	userHandle := sha256.Sum256([]byte("u003 go user"))

	creation, err := webauthn.NewCreationOptions(rp, webauthn.User{
		Handle:      userHandle[:],
		Name:        "jane@example.com",
		DisplayName: "Jane Cooper",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	registration := u003RegistrationPayload(t, creation.Challenge, origin, credentialID[:], &key.PublicKey)
	record, err := webauthn.ValidateRegistration(rp, creation, registration)
	if err != nil {
		t.Fatalf("Go refused its own registration: %v", err)
	}

	request, err := webauthn.NewRequestOptions(rp, []webauthn.Descriptor{{Type: "public-key", ID: record.PublicKeyCredentialID}})
	if err != nil {
		t.Fatal(err)
	}
	assertion := u003AssertionPayload(t, request.Challenge, origin, credentialID[:], userHandle[:], key, 1)

	updated, err := webauthn.ValidateAssertion(rp, record, request, assertion)
	if err != nil {
		t.Fatalf("Go refused its own assertion: %v", err)
	}

	input, err := json.Marshal(map[string]any{
		"rp_id":                   rp.ID,
		"origin":                  origin,
		"registration_options":    creation,
		"registration_credential": registration,
		"verification_options":    request,
		"verification_credential": assertion,
	})
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(php, "testdata/u003/verify_go_output.php", autoload)
	cmd.Stdin = bytes.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("PHP refused a Go passkey: %v: %s", err, stderr.String())
	}

	var output struct {
		OK           bool   `json:"ok"`
		CredentialID string `json:"credential_id"`
		Counter      int    `json:"counter"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &output); err != nil {
		t.Fatalf("decode the PHP output: %v", err)
	}
	if !output.OK || output.CredentialID != updated.PublicKeyCredentialID || output.Counter != int(updated.Counter) {
		t.Fatalf("PHP verified %+v, want credential %s with counter %d", output, updated.PublicKeyCredentialID, updated.Counter)
	}
}

func TestU003ResolvesTheRelyingPartyLikePHP(t *testing.T) {
	fqdn := "https://coolify.example.com"
	cases := map[string]struct {
		fqdn   string
		appURL string
		host   string
		port   int
		secure bool
		want   *webauthn.RelyingParty
	}{
		"https fqdn": {fqdn, "http://localhost", "coolify.example.com", 443, true,
			&webauthn.RelyingParty{ID: "coolify.example.com", Origins: []string{"https://coolify.example.com"}}},
		"behind an http proxy": {fqdn, "http://localhost", "coolify.example.com", 80, false,
			&webauthn.RelyingParty{ID: "coolify.example.com", Origins: []string{"https://coolify.example.com"}}},
		"app url keeps its port": {"", "https://dev.example.ts.net:8443", "dev.example.ts.net", 8443, true,
			&webauthn.RelyingParty{ID: "dev.example.ts.net", Origins: []string{"https://dev.example.ts.net:8443"}}},
		"localhost uses the request origin": {"", "http://localhost", "localhost", 8000, false,
			&webauthn.RelyingParty{ID: "localhost", Origins: []string{"http://localhost:8000"}}},
		"fqdn on a custom port": {fqdn, "http://localhost", "coolify.example.com", 8443, true,
			&webauthn.RelyingParty{ID: "coolify.example.com", Origins: []string{"https://coolify.example.com", "https://coolify.example.com:8443"}}},
		"uppercase fqdn": {"https://Coolify.Example.com", "http://localhost", "coolify.example.com", 443, true,
			&webauthn.RelyingParty{ID: "coolify.example.com", Origins: []string{"https://coolify.example.com"}}},
		"http fqdn":    {"http://coolify.example.com", "http://localhost", "coolify.example.com", 80, false, nil},
		"raw ip":       {"", "https://203.0.113.10", "203.0.113.10", 443, true, nil},
		"another host": {fqdn, "http://localhost", "203.0.113.10", 8000, false, nil},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := webauthn.ResolveRelyingParty(c.fqdn, c.appURL, c.host, c.port, c.secure)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ResolveRelyingParty(%q, %q, %q, %d, %v) = %+v, want %+v",
					c.fqdn, c.appURL, c.host, c.port, c.secure, got, c.want)
			}
		})
	}
}

// u003RegistrationPayload builds the browser credential of a registration
// ceremony with the given key.
func u003RegistrationPayload(t *testing.T, challenge, origin string, credentialID []byte, public *ecdsa.PublicKey) webauthn.CredentialPayload {
	t.Helper()

	client := u003ClientData(t, "webauthn.create", challenge, origin)
	cose := u003COSEKey(t, public)
	authData := append([]byte{}, u003RPIDHash(origin)...)
	authData = append(authData, 0x45) // presence, verification, attested data
	authData = append(authData, 0, 0, 0, 0)
	authData = append(authData, make([]byte, 16)...)
	length := make([]byte, 2)
	binary.BigEndian.PutUint16(length, uint16(len(credentialID)))
	authData = append(authData, length...)
	authData = append(authData, credentialID...)
	authData = append(authData, cose...)

	attestation := u003CBOR(t, u003Map{
		{"fmt", "none"},
		{"attStmt", u003Map{}},
		{"authData", u003Bytes(authData)},
	})

	return webauthn.CredentialPayload{
		ID:    webauthn.Encode(credentialID),
		RawID: base64.StdEncoding.EncodeToString(credentialID),
		Type:  "public-key",
		Response: map[string]any{
			"clientDataJSON":    webauthn.Encode(client),
			"attestationObject": base64.StdEncoding.EncodeToString(attestation),
			"transports":        []string{"internal"},
		},
	}
}

// u003AssertionPayload builds the browser credential of an authentication
// ceremony signed with key.
func u003AssertionPayload(t *testing.T, challenge, origin string, credentialID, userHandle []byte, key *ecdsa.PrivateKey, counter uint32) webauthn.CredentialPayload {
	t.Helper()

	client := u003ClientData(t, "webauthn.get", challenge, origin)
	authData := append([]byte{}, u003RPIDHash(origin)...)
	authData = append(authData, 0x05) // presence, verification
	raw := make([]byte, 4)
	binary.BigEndian.PutUint32(raw, counter)
	authData = append(authData, raw...)

	digest := sha256.Sum256(client)
	signed := sha256.Sum256(append(append([]byte{}, authData...), digest[:]...))
	signature, err := ecdsa.SignASN1(rand.Reader, key, signed[:])
	if err != nil {
		t.Fatal(err)
	}

	return webauthn.CredentialPayload{
		ID:    webauthn.Encode(credentialID),
		RawID: base64.StdEncoding.EncodeToString(credentialID),
		Type:  "public-key",
		Response: map[string]any{
			"clientDataJSON":    webauthn.Encode(client),
			"authenticatorData": webauthn.Encode(authData),
			"signature":         webauthn.Encode(signature),
			"userHandle":        webauthn.Encode(userHandle),
		},
	}
}

func u003ClientData(t *testing.T, ceremony, challenge, origin string) []byte {
	t.Helper()

	return u003JSON(t, map[string]any{
		"type":        ceremony,
		"challenge":   challenge,
		"origin":      origin,
		"crossOrigin": false,
	})
}

func u003RPIDHash(origin string) []byte {
	host := origin[len("https://"):]
	digest := sha256.Sum256([]byte(host))

	return digest[:]
}

func u003COSEKey(t *testing.T, public *ecdsa.PublicKey) []byte {
	t.Helper()

	x := public.X.FillBytes(make([]byte, 32))
	y := public.Y.FillBytes(make([]byte, 32))

	return u003CBOR(t, u003Map{
		{int64(1), int64(2)},
		{int64(3), int64(-7)},
		{int64(-1), int64(1)},
		{int64(-2), u003Bytes(x)},
		{int64(-3), u003Bytes(y)},
	})
}

// u003Map is a CBOR map in insertion order; a Go map would not keep one.
type u003Map []u003Pair

type u003Pair struct {
	key   any
	value any
}

// u003Bytes marks a []byte as a CBOR byte string.
type u003Bytes []byte

func u003CBOR(t *testing.T, value any) []byte {
	t.Helper()

	encoded, err := u003EncodeCBOR(value)
	if err != nil {
		t.Fatalf("encode CBOR: %v", err)
	}

	return encoded
}

func u003EncodeCBOR(value any) ([]byte, error) {
	switch item := value.(type) {
	case u003Bytes:
		return append(u003Head(2, len(item)), item...), nil
	case []byte:
		return append(u003Head(2, len(item)), item...), nil
	case string:
		return append(u003Head(3, len(item)), item...), nil
	case int64:
		if item >= 0 {
			return u003Head(0, int(item)), nil
		}

		return u003Head(1, int(-1-item)), nil
	case int:
		return u003EncodeCBOR(int64(item))
	case u003Map:
		out := u003Head(5, len(item))
		for _, pair := range item {
			key, err := u003EncodeCBOR(pair.key)
			if err != nil {
				return nil, err
			}
			encoded, err := u003EncodeCBOR(pair.value)
			if err != nil {
				return nil, err
			}
			out = append(append(out, key...), encoded...)
		}

		return out, nil
	}

	return nil, fmt.Errorf("cannot encode %T as CBOR", value)
}

func u003Head(major, length int) []byte {
	switch {
	case length < 24:
		return []byte{byte(major<<5) | byte(length)}
	case length < 256:
		return []byte{byte(major<<5) | 24, byte(length)}
	case length < 65536:
		return []byte{byte(major<<5) | 25, byte(length >> 8), byte(length)}
	default:
		return []byte{byte(major<<5) | 26, byte(length >> 24), byte(length >> 16), byte(length >> 8), byte(length)}
	}
}

func u003JSON(t *testing.T, value any) []byte {
	t.Helper()

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return encoded
}

func u003Encode(t *testing.T, value any, target any) {
	t.Helper()

	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, target); err != nil {
		t.Fatalf("decode %T: %v", target, err)
	}
}

func u003EqualJSON(t *testing.T, label string, want any, got any) {
	t.Helper()

	wantJSON := u003Canonical(t, want)
	gotJSON := u003Canonical(t, got)
	if !bytes.Equal(wantJSON, gotJSON) {
		t.Fatalf("%s is\n%s\nwant\n%s", label, gotJSON, wantJSON)
	}
}

func u003Canonical(t *testing.T, value any) []byte {
	t.Helper()

	var generic any
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &generic); err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(generic)
	if err != nil {
		t.Fatal(err)
	}

	return canonical
}

func u003FlipBase64URL(t *testing.T, value string) string {
	t.Helper()

	decoded, err := webauthn.Decode(value)
	if err != nil {
		t.Fatal(err)
	}
	decoded[0] ^= 0xff

	return webauthn.Encode(decoded)
}

func u003PHPAutoload() string {
	if path := os.Getenv("COOLIFY_PHP_AUTOLOAD"); path != "" {
		return path
	}
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		candidate := filepath.Join(dir, "vendor", "autoload.php")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
