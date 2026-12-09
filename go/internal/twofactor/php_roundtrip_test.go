package twofactor_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	"app/internal/phpcrypt"
	"app/internal/phpserialize"
	"app/internal/twofactor"
)

// TestPHPDecryptsTheColumnsGoWrites is the other half of the fixture check: an
// account that sets up two-factor authentication on Go must still read on PHP,
// so PHP decrypts the columns Go writes and verifies the code Go shows.
func TestPHPDecryptsTheColumnsGoWrites(t *testing.T) {
	php, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php is not on PATH")
	}
	autoload := os.Getenv("COOLIFY_PHP_AUTOLOAD")
	if autoload == "" {
		t.Skip("set COOLIFY_PHP_AUTOLOAD to the PHP app's vendor/autoload.php to verify Go output against PHP")
	}

	fixture := loadPHPFixture(t)
	encrypter, err := phpcrypt.New(fixture.AppKey, nil, fixture.Cipher)
	if err != nil {
		t.Fatalf("build the encrypter: %v", err)
	}

	secret, err := twofactor.GenerateSecret(twofactor.SecretLength)
	if err != nil {
		t.Fatalf("generate a secret: %v", err)
	}
	codes, err := twofactor.RecoveryCodes(twofactor.RecoveryCodeCount)
	if err != nil {
		t.Fatalf("generate recovery codes: %v", err)
	}

	encryptedSecret, err := encrypter.EncryptString(phpserialize.String(secret))
	if err != nil {
		t.Fatalf("encrypt the secret: %v", err)
	}
	encodedCodes, err := json.Marshal(codes)
	if err != nil {
		t.Fatalf("encode the recovery codes: %v", err)
	}
	encryptedCodes, err := encrypter.EncryptString(phpserialize.String(string(encodedCodes)))
	if err != nil {
		t.Fatalf("encrypt the recovery codes: %v", err)
	}

	at := time.Unix(fixture.Codes[3].Timestamp, 0)
	code, err := twofactor.Code(secret, at)
	if err != nil {
		t.Fatalf("code of the generated secret: %v", err)
	}

	input, err := json.Marshal(map[string]any{
		"app_key":                  fixture.AppKey,
		"cipher":                   fixture.Cipher,
		"encrypted_secret":         encryptedSecret,
		"encrypted_recovery_codes": encryptedCodes,
		"code":                     code,
		"timestamp":                at.Unix(),
	})
	if err != nil {
		t.Fatalf("encode the PHP input: %v", err)
	}

	cmd := exec.Command(php, "testdata/verify_payloads.php", autoload)
	cmd.Stdin = bytes.NewReader(input)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("php verify: %v: %s", err, stderr.String())
	}

	var output struct {
		Secret        string   `json:"secret"`
		RecoveryCodes []string `json:"recovery_codes"`
		CodeValid     bool     `json:"code_valid"`
		Error         *string  `json:"error"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &output); err != nil {
		t.Fatalf("decode the PHP output: %v (%s)", err, stdout.String())
	}
	if output.Error != nil {
		t.Fatalf("php could not read the Go columns: %s", *output.Error)
	}

	if output.Secret != secret {
		t.Errorf("php read the secret as %q, want %q", output.Secret, secret)
	}
	if len(output.RecoveryCodes) != len(codes) {
		t.Fatalf("php read %d recovery codes, want %d", len(output.RecoveryCodes), len(codes))
	}
	for index, want := range codes {
		if output.RecoveryCodes[index] != want {
			t.Errorf("php read recovery code %d as %q, want %q", index, output.RecoveryCodes[index], want)
		}
	}
	if !output.CodeValid {
		t.Error("php rejected the one-time password Go generated")
	}
}
