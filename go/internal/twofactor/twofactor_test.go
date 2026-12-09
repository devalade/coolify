package twofactor_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"app/internal/phpcrypt"
	"app/internal/phpserialize"
	"app/internal/twofactor"
)

// phpFixture is values.json, written by testdata/generate.php with the PHP
// libraries the application uses.
type phpFixture struct {
	AppKey                 string   `json:"app_key"`
	Cipher                 string   `json:"cipher"`
	Secret                 string   `json:"secret"`
	EncryptedSecret        string   `json:"encrypted_secret"`
	RecoveryCodes          []string `json:"recovery_codes"`
	EncryptedRecoveryCodes string   `json:"encrypted_recovery_codes"`
	QRCodeURL              string   `json:"qr_code_url"`
	Codes                  []struct {
		Timestamp int64  `json:"timestamp"`
		Code      string `json:"code"`
	} `json:"codes"`
}

func loadPHPFixture(t *testing.T) phpFixture {
	t.Helper()

	contents, err := os.ReadFile("testdata/values.json")
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}

	var fixture phpFixture
	if err := json.Unmarshal(contents, &fixture); err != nil {
		t.Fatalf("decode the fixture: %v", err)
	}

	return fixture
}

// TestCodesMatchPHP is the parity gate of the package: every code Google2FA
// produced for the fixture secret is the code Go produces for the same step.
func TestCodesMatchPHP(t *testing.T) {
	fixture := loadPHPFixture(t)

	for _, want := range fixture.Codes {
		at := time.Unix(want.Timestamp, 0)
		got, err := twofactor.Code(fixture.Secret, at)
		if err != nil {
			t.Fatalf("code at %d: %v", want.Timestamp, err)
		}
		if got != want.Code {
			t.Errorf("code at %d = %s, want %s from PHP", want.Timestamp, got, want.Code)
		}

		step, ok, err := twofactor.Verify(fixture.Secret, want.Code, at, twofactor.NoStep)
		if err != nil {
			t.Fatalf("verify %s at %d: %v", want.Code, want.Timestamp, err)
		}
		if !ok {
			t.Fatalf("PHP code %s was not accepted at %d", want.Code, want.Timestamp)
		}

		// Fortify refuses a code whose step was already used.
		reused, ok, err := twofactor.Verify(fixture.Secret, want.Code, at, step)
		if err != nil {
			t.Fatalf("verify a reused code: %v", err)
		}
		if ok {
			t.Errorf("the code of step %d was accepted as step %d twice", step, reused)
		}
	}
}

func TestVerifyAcceptsOneStepOfDrift(t *testing.T) {
	fixture := loadPHPFixture(t)
	at := time.Unix(fixture.Codes[3].Timestamp, 0)
	code := fixture.Codes[3].Code

	for _, drift := range []time.Duration{-twofactor.Period, 0, twofactor.Period} {
		if _, ok, err := twofactor.Verify(fixture.Secret, code, at.Add(drift), twofactor.NoStep); err != nil || !ok {
			t.Errorf("code with %s of drift: ok = %v, err = %v, want accepted", drift, ok, err)
		}
	}

	if _, ok, _ := twofactor.Verify(fixture.Secret, code, at.Add(2*twofactor.Period), twofactor.NoStep); ok {
		t.Error("a code two steps old was accepted")
	}
}

func TestVerifyRejectsOtherCodes(t *testing.T) {
	fixture := loadPHPFixture(t)
	at := time.Unix(fixture.Codes[3].Timestamp, 0)

	if _, ok, err := twofactor.Verify(fixture.Secret, "000000", at, twofactor.NoStep); err != nil || ok {
		t.Errorf("a wrong code: ok = %v, err = %v", ok, err)
	}

	for _, code := range []string{"12345", "1234567", "12a456"} {
		if _, _, err := twofactor.Verify(fixture.Secret, code, at, twofactor.NoStep); err == nil {
			t.Errorf("%q was verified instead of rejected as malformed", code)
		}
	}
}

func TestQRCodeURLMatchesPHP(t *testing.T) {
	fixture := loadPHPFixture(t)

	got := twofactor.QRCodeURL("Coolify", "jane@example.com", fixture.Secret)
	if got != fixture.QRCodeURL {
		t.Errorf("QR code URL =\n  %s\nwant\n  %s", got, fixture.QRCodeURL)
	}
}

// TestDecryptsFortifyColumns proves the fixture columns are the payloads the
// handlers read, so a change in one without the other fails here.
func TestDecryptsFortifyColumns(t *testing.T) {
	fixture := loadPHPFixture(t)

	encrypter, err := phpcrypt.New(fixture.AppKey, nil, fixture.Cipher)
	if err != nil {
		t.Fatalf("build the encrypter: %v", err)
	}

	secret, err := u002DecryptColumn(encrypter, fixture.EncryptedSecret)
	if err != nil {
		t.Fatalf("decrypt the secret: %v", err)
	}
	if secret != fixture.Secret {
		t.Errorf("secret = %q, want %q", secret, fixture.Secret)
	}

	codes, err := u002DecryptColumn(encrypter, fixture.EncryptedRecoveryCodes)
	if err != nil {
		t.Fatalf("decrypt the recovery codes: %v", err)
	}
	var stored []string
	if err := json.Unmarshal([]byte(codes), &stored); err != nil {
		t.Fatalf("decode the recovery codes: %v", err)
	}
	if len(stored) != len(fixture.RecoveryCodes) {
		t.Fatalf("%d recovery codes, want %d", len(stored), len(fixture.RecoveryCodes))
	}
	for index, code := range stored {
		if code != fixture.RecoveryCodes[index] {
			t.Errorf("recovery code %d = %q, want %q", index, code, fixture.RecoveryCodes[index])
		}
	}
}

func TestGenerateSecret(t *testing.T) {
	secret, err := twofactor.GenerateSecret(twofactor.SecretLength)
	if err != nil {
		t.Fatalf("generate a secret: %v", err)
	}
	if len(secret) != twofactor.SecretLength {
		t.Fatalf("secret %q has %d characters, want %d", secret, len(secret), twofactor.SecretLength)
	}
	if strings.Trim(secret, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
		t.Fatalf("secret %q has characters outside base32", secret)
	}

	code, err := twofactor.Code(secret, time.Now())
	if err != nil {
		t.Fatalf("code of a new secret: %v", err)
	}
	if _, ok, err := twofactor.Verify(secret, code, time.Now(), twofactor.NoStep); err != nil || !ok {
		t.Fatalf("a new secret does not verify its own code: ok = %v, err = %v", ok, err)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes, err := twofactor.RecoveryCodes(twofactor.RecoveryCodeCount)
	if err != nil {
		t.Fatalf("generate recovery codes: %v", err)
	}
	if len(codes) != twofactor.RecoveryCodeCount {
		t.Fatalf("%d codes, want %d", len(codes), twofactor.RecoveryCodeCount)
	}

	shape := regexp.MustCompile(`^[A-Za-z0-9]{10}-[A-Za-z0-9]{10}$`)
	for _, code := range codes {
		if !shape.MatchString(code) {
			t.Errorf("recovery code %q is not in Fortify's shape", code)
		}
	}

	if twofactor.MatchesRecoveryCode(codes, codes[3]) != 3 {
		t.Errorf("the fourth code did not match at index 3")
	}
	if twofactor.MatchesRecoveryCode(codes, "not-a-recovery-code-here") != -1 {
		t.Error("an unknown code matched a recovery code")
	}
}

func TestSVG(t *testing.T) {
	svg, err := twofactor.SVG("otpauth://totp/Coolify:jane@example.com?secret=JBSWY3DPEHPK3PXP", 192)
	if err != nil {
		t.Fatalf("render the QR code: %v", err)
	}
	if !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, `width="192"`) {
		t.Errorf("unexpected SVG: %.80s", svg)
	}
}

// u002DecryptColumn decrypts a column Laravel's encrypt() wrote, which holds a
// serialize()d string.
func u002DecryptColumn(encrypter *phpcrypt.Encrypter, column string) (string, error) {
	plaintext, err := encrypter.DecryptString(column)
	if err != nil {
		return "", err
	}

	return phpserialize.ParseString(plaintext)
}
