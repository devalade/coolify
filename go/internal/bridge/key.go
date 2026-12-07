package bridge

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"

	"app/internal/phpcrypt"
)

var (
	// ErrSignature reports a body that the key did not sign.
	ErrSignature = errors.New("bridge: the signature is invalid")
	// ErrClockSkew reports a timestamp outside the accepted window, which a
	// replay of an old request also is.
	ErrClockSkew = errors.New("bridge: the timestamp is outside the accepted window")
)

// DefaultMaxSkew is how old a signature may be. The sender signs each retry
// again, so a request that waits in a proxy is the only thing this bounds.
const DefaultMaxSkew = 5 * time.Minute

// Key is the HMAC key of the bridge, derived from APP_KEY so both applications
// already share it. The derivation keeps the encryption key itself out of a
// second primitive.
type Key struct {
	subkey []byte
}

// NewKey derives the bridge key from a Laravel APP_KEY value.
func NewKey(appKey string) (*Key, error) {
	raw, err := phpcrypt.ParseKey(appKey)
	if err != nil {
		return nil, fmt.Errorf("app key: %w", err)
	}
	if len(raw) == 0 {
		return nil, errors.New("bridge: APP_KEY is empty")
	}

	mac := hmac.New(sha256.New, raw)
	mac.Write([]byte("coolify-go-bridge/" + Version))

	return &Key{subkey: mac.Sum(nil)}, nil
}

// Sign returns the lower-case hex HMAC of the canonical string.
func (k *Key) Sign(timestamp int64, body []byte) string {
	return hex.EncodeToString(k.mac(timestamp, body))
}

// Verify checks the signature and the timestamp window. maxSkew <= 0 uses
// DefaultMaxSkew.
func (k *Key) Verify(timestamp int64, body []byte, signature string, now time.Time, maxSkew time.Duration) error {
	if maxSkew <= 0 {
		maxSkew = DefaultMaxSkew
	}

	age := now.Sub(time.Unix(timestamp, 0))
	if age < 0 {
		age = -age
	}
	if age > maxSkew {
		return fmt.Errorf("%w: %s is %s old, the limit is %s", ErrClockSkew, time.Unix(timestamp, 0).UTC().Format(time.RFC3339), age.Round(time.Second), maxSkew)
	}

	given, err := hex.DecodeString(signature)
	if err != nil {
		return ErrSignature
	}
	if !hmac.Equal(given, k.mac(timestamp, body)) {
		return ErrSignature
	}

	return nil
}

// Canonical is the string that is signed: the scheme version, the unix
// timestamp and the SHA-256 of the exact body bytes. App\Support\GoJobBridge
// builds the same string.
func Canonical(timestamp int64, body []byte) string {
	sum := sha256.Sum256(body)

	return Version + "\n" + strconv.FormatInt(timestamp, 10) + "\n" + hex.EncodeToString(sum[:])
}

func (k *Key) mac(timestamp int64, body []byte) []byte {
	mac := hmac.New(sha256.New, k.subkey)
	mac.Write([]byte(Canonical(timestamp, body)))

	return mac.Sum(nil)
}
