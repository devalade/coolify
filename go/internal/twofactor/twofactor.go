// Package twofactor verifies the second factor of a Coolify account: the
// time-based one-time password (RFC 6238) and the recovery codes that Fortify
// stores in users.two_factor_secret and users.two_factor_recovery_codes.
//
// The parameters match the PHP application's pragmarx/google2fa defaults:
// SHA-1, six digits, a 30 second step, and a window of one step before and
// after the current one. Both columns hold Laravel-encrypted payloads; decrypt
// them with internal/phpcrypt before calling this package.
package twofactor

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// Digits is the length of a one-time password.
	Digits = 6
	// Period is the lifetime of a one-time password.
	Period = 30 * time.Second
	// Window is how many steps of drift Verify accepts on either side.
	Window = 1
	// SecretLength is the number of base32 characters Fortify asks Google2FA
	// for when it enables two-factor authentication on an account.
	SecretLength = 16
	// RecoveryCodeCount is how many recovery codes Fortify generates at once.
	RecoveryCodeCount = 8
	// NoStep is the used step of a code that was not used yet.
	NoStep int64 = -1
)

// generateCharset is Google2FA's VALID_FOR_B32_SCRAMBLED constant, the
// characters it draws new secrets from.
const generateCharset = "234567QWERTYUIOPASDFGHJKLZXCVBNM"

// recoveryCharset is Str::random's alphabet.
const recoveryCharset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

var (
	// ErrInvalidSecret reports a secret that is not base32.
	ErrInvalidSecret = errors.New("twofactor: the secret is not base32")
	// ErrInvalidCode reports a code that is not six digits.
	ErrInvalidCode = errors.New("twofactor: the code is not six digits")
)

// GenerateSecret returns a new base32 secret of length characters, drawing each
// character the way Google2FA's strPadBase32 does.
func GenerateSecret(length int) (string, error) {
	if length <= 0 {
		return "", fmt.Errorf("twofactor: invalid secret length %d", length)
	}

	var secret strings.Builder
	secret.Grow(length)
	for range length {
		index, err := u002RandomIndex(len(generateCharset))
		if err != nil {
			return "", err
		}
		secret.WriteByte(generateCharset[index])
	}

	return secret.String(), nil
}

// Code returns the one-time password of secret in the step that holds at.
func Code(secret string, at time.Time) (string, error) {
	return codeAtStep(secret, step(at))
}

// step is Google2FA's getTimestamp: the number of 30 second periods since the
// Unix epoch.
func step(at time.Time) int64 {
	return at.Unix() / int64(Period/time.Second)
}

func codeAtStep(secret string, step int64) (string, error) {
	key, err := decodeSecret(secret)
	if err != nil {
		return "", err
	}

	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))

	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)

	// Dynamic truncation, RFC 4226 section 5.3.
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff

	return fmt.Sprintf("%0*d", Digits, value%1_000_000), nil
}

// Verify reports the step whose code equals code at at. It accepts the current
// step and one step of drift on either side, and skips every step at or before
// usedStep so a code cannot be submitted twice. Pass NoStep for a code that was
// not used yet.
func Verify(secret, code string, at time.Time, usedStep int64) (int64, bool, error) {
	if len(code) != Digits {
		return NoStep, false, ErrInvalidCode
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return NoStep, false, ErrInvalidCode
		}
	}

	current := step(at)
	first := current - Window
	if usedStep != NoStep && usedStep+1 > first {
		first = usedStep + 1
	}

	for candidate := first; candidate <= current+Window; candidate++ {
		expected, err := codeAtStep(secret, candidate)
		if err != nil {
			return NoStep, false, err
		}
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return candidate, true, nil
		}
	}

	return NoStep, false, nil
}

// QRCodeURL returns the otpauth:// URL of secret, formatted as Google2FA's
// getQRCodeUrl formats it for an authenticator app.
func QRCodeURL(company, account, secret string) string {
	return "otpauth://totp/" +
		rawurlencode(company) + ":" + rawurlencode(account) +
		"?secret=" + secret +
		"&issuer=" + rawurlencode(company) +
		"&algorithm=SHA1" +
		"&digits=6" +
		"&period=30"
}

// rawurlencode escapes every byte PHP's rawurlencode escapes.
func rawurlencode(value string) string {
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.~"

	var encoded strings.Builder
	for i := range len(value) {
		b := value[i]
		if strings.IndexByte(unreserved, b) >= 0 {
			encoded.WriteByte(b)
			continue
		}
		fmt.Fprintf(&encoded, "%%%02X", b)
	}

	return encoded.String()
}

// RecoveryCode returns one code in Fortify's "xxxxxxxxxx-xxxxxxxxxx" shape.
func RecoveryCode() (string, error) {
	first, err := randomString(10)
	if err != nil {
		return "", err
	}
	second, err := randomString(10)
	if err != nil {
		return "", err
	}

	return first + "-" + second, nil
}

// RecoveryCodes returns count new recovery codes.
func RecoveryCodes(count int) ([]string, error) {
	codes := make([]string, 0, count)
	for range count {
		code, err := RecoveryCode()
		if err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}

	return codes, nil
}

// MatchesRecoveryCode reports the index of the recovery code that equals code,
// or -1. The comparison takes the same time whichever code matches.
func MatchesRecoveryCode(codes []string, code string) int {
	match := -1
	for index, candidate := range codes {
		if subtle.ConstantTimeCompare([]byte(candidate), []byte(code)) == 1 {
			match = index
		}
	}

	return match
}

func decodeSecret(secret string) ([]byte, error) {
	normalized := strings.ToUpper(strings.ReplaceAll(secret, " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(normalized)
	if err != nil || len(key) == 0 {
		return nil, ErrInvalidSecret
	}

	return key, nil
}

func randomString(length int) (string, error) {
	var value strings.Builder
	value.Grow(length)
	for range length {
		index, err := u002RandomIndex(len(recoveryCharset))
		if err != nil {
			return "", err
		}
		value.WriteByte(recoveryCharset[index])
	}

	return value.String(), nil
}

// u002RandomIndex returns a uniform index in [0, size) without modulo bias.
func u002RandomIndex(size int) (int, error) {
	limit := 256 - 256%size
	for {
		var b [1]byte
		if _, err := rand.Read(b[:]); err != nil {
			return 0, fmt.Errorf("twofactor: read randomness: %w", err)
		}
		if int(b[0]) < limit {
			return int(b[0]) % size, nil
		}
	}
}
