package phpcrypt_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"app/internal/phpcrypt"
)

type fixture struct {
	Cipher       string         `json:"cipher"`
	AppKey       string         `json:"app_key"`
	PreviousKeys []string       `json:"previous_keys"`
	Values       []fixtureValue `json:"values"`
}

type fixtureValue struct {
	Plaintext string `json:"plaintext"`
	Payload   string `json:"payload"`
	Key       string `json:"key"`
}

func loadFixture(t *testing.T) fixture {
	t.Helper()

	contents, err := os.ReadFile("testdata/values.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var f fixture
	if err := json.Unmarshal(contents, &f); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	if len(f.Values) != 20 {
		t.Fatalf("fixture has %d values, want 20", len(f.Values))
	}

	return f
}

func newEncrypter(t *testing.T, f fixture) *phpcrypt.Encrypter {
	t.Helper()

	e, err := phpcrypt.New(f.AppKey, f.PreviousKeys, f.Cipher)
	if err != nil {
		t.Fatalf("new encrypter: %v", err)
	}

	return e
}

func TestDecryptsPayloadsWrittenByPHP(t *testing.T) {
	f := loadFixture(t)
	e := newEncrypter(t, f)

	for i, value := range f.Values {
		got, err := e.DecryptString(value.Payload)
		if err != nil {
			t.Fatalf("value %d decrypted with %s: %v", i, value.Key, err)
		}
		if got != value.Plaintext {
			t.Fatalf("value %d decrypted with %s to %q, want %q", i, value.Key, got, value.Plaintext)
		}
	}
}

func TestFlagsOldKeyValuesAndDecryptsThemWithPreviousKeys(t *testing.T) {
	f := loadFixture(t)
	e := newEncrypter(t, f)

	currentOnly, err := phpcrypt.New(f.AppKey, nil, f.Cipher)
	if err != nil {
		t.Fatalf("new current-only encrypter: %v", err)
	}

	for i, value := range f.Values {
		wantOld := value.Key != "app"
		if got := e.UsesPreviousKey(value.Payload); got != wantOld {
			t.Fatalf("value %d written with %s: UsesPreviousKey = %v, want %v", i, value.Key, got, wantOld)
		}

		_, err := currentOnly.DecryptString(value.Payload)
		if wantOld && !errors.Is(err, phpcrypt.ErrMACInvalid) {
			t.Fatalf("value %d written with %s decrypted with the current key only: %v", i, value.Key, err)
		}
		if !wantOld && err != nil {
			t.Fatalf("value %d written with the current key failed to decrypt without previous keys: %v", i, err)
		}
	}
}

func TestRejectsATamperedPayload(t *testing.T) {
	f := loadFixture(t)
	e := newEncrypter(t, f)

	decoded, err := base64.StdEncoding.DecodeString(f.Values[0].Payload)
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}

	var envelope map[string]string
	if err := json.Unmarshal(decoded, &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}

	ciphertext, err := base64.StdEncoding.DecodeString(envelope["value"])
	if err != nil {
		t.Fatalf("decode ciphertext: %v", err)
	}
	ciphertext[0] ^= 0xff
	envelope["value"] = base64.StdEncoding.EncodeToString(ciphertext)

	tampered, err := json.Marshal(envelope)
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}

	_, err = e.DecryptString(base64.StdEncoding.EncodeToString(tampered))
	if !errors.Is(err, phpcrypt.ErrMACInvalid) {
		t.Fatalf("decrypt tampered payload: %v, want ErrMACInvalid", err)
	}
}

func TestRejectsValuesThatAreNotEncryptedEnvelopes(t *testing.T) {
	f := loadFixture(t)
	e := newEncrypter(t, f)

	for _, value := range []string{"", "legacy-plaintext-token", "{}", "eyJmb28iOiJiYXIifQ=="} {
		if phpcrypt.AppearsEncrypted(value) {
			t.Fatalf("AppearsEncrypted(%q) = true, want false", value)
		}
		if _, err := e.DecryptString(value); err == nil {
			t.Fatalf("DecryptString(%q) succeeded, want an error", value)
		}
		if e.UsesPreviousKey(value) {
			t.Fatalf("UsesPreviousKey(%q) = true, want false", value)
		}
	}
}

func TestEncryptsPayloadsThatPHPDecrypts(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}

	autoload := phpAutoload()
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php to verify Go output against PHP")
	}

	f := loadFixture(t)
	e := newEncrypter(t, f)

	var plaintexts, payloads []string
	for _, value := range f.Values {
		payload, err := e.EncryptString(value.Plaintext)
		if err != nil {
			t.Fatalf("encrypt %q: %v", value.Plaintext, err)
		}
		if !phpcrypt.AppearsEncrypted(payload) {
			t.Fatalf("go payload for %q is not an encrypted envelope", value.Plaintext)
		}
		plaintexts = append(plaintexts, value.Plaintext)
		payloads = append(payloads, payload)
	}

	input, err := json.Marshal(map[string]any{
		"app_key":  f.AppKey,
		"cipher":   f.Cipher,
		"payloads": payloads,
	})
	if err != nil {
		t.Fatalf("encode php input: %v", err)
	}

	cmd := exec.Command(php, "testdata/decrypt_payloads.php", autoload)
	cmd.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("php decrypt: %v: %s", err, stderr.String())
	}

	var output struct {
		Plaintexts []string `json:"plaintexts"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &output); err != nil {
		t.Fatalf("decode php output: %v", err)
	}
	if len(output.Plaintexts) != len(plaintexts) {
		t.Fatalf("php returned %d plaintexts, want %d", len(output.Plaintexts), len(plaintexts))
	}
	for i := range plaintexts {
		if output.Plaintexts[i] != plaintexts[i] {
			t.Fatalf("php decrypted value %d to %q, want %q", i, output.Plaintexts[i], plaintexts[i])
		}
	}
}

func TestRoundTripsItsOwnPayloads(t *testing.T) {
	f := loadFixture(t)
	e := newEncrypter(t, f)

	for _, value := range f.Values {
		payload, err := e.EncryptString(value.Plaintext)
		if err != nil {
			t.Fatalf("encrypt: %v", err)
		}
		got, err := e.DecryptString(payload)
		if err != nil {
			t.Fatalf("decrypt: %v", err)
		}
		if got != value.Plaintext {
			t.Fatalf("round trip gave %q, want %q", got, value.Plaintext)
		}
	}
}

func TestRejectsAKeyThatDoesNotFitTheCipher(t *testing.T) {
	if _, err := phpcrypt.New(base64Encode("short"), nil, "AES-256-CBC"); !errors.Is(err, phpcrypt.ErrUnsupportedCipher) {
		t.Fatalf("short key: %v, want ErrUnsupportedCipher", err)
	}
	if _, err := phpcrypt.New(base64Encode(repeat("k", 32)), nil, "AES-256-GCM"); !errors.Is(err, phpcrypt.ErrUnsupportedCipher) {
		t.Fatalf("gcm cipher: %v, want ErrUnsupportedCipher", err)
	}
	if _, err := phpcrypt.ParseKey("base64:not base64!"); err == nil {
		t.Fatal("ParseKey accepted an invalid base64 key")
	}
}

func phpAutoload() string {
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

func base64Encode(value string) string {
	return "base64:" + base64.StdEncoding.EncodeToString([]byte(value))
}

func repeat(value string, count int) string {
	return string(bytes.Repeat([]byte(value), count))
}
