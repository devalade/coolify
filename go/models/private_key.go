package models

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// MinStrongRSABits is the smallest RSA key that still gives 128-bit security.
const MinStrongRSABits = 3072

// ErrInvalidPrivateKey is returned when a submitted key cannot be loaded.
var ErrInvalidPrivateKey = errors.New("the private key is invalid")

// ErrDuplicatePrivateKey is returned when a team already holds this key.
var ErrDuplicatePrivateKey = errors.New("this private key already exists")

// PrivateKey is an SSH key that Coolify uses to reach servers and git
// providers. Only the fingerprint and the encrypted key are stored.
type PrivateKey struct {
	ID           int64                    `json:"id"`
	UUID         string                   `json:"uuid"`
	Name         string                   `json:"name"`
	Description  *string                  `json:"description"`
	PrivateKey   *crypt.Encrypted[string] `json:"-"`
	IsGitRelated bool                     `json:"is_git_related" db:",default"`
	TeamID       int64                    `json:"team_id"`
	CreatedAt    *time.Time               `json:"created_at"`
	UpdatedAt    *time.Time               `json:"updated_at"`
	Fingerprint  *string                  `json:"fingerprint"`

	// AllowLegacyKey accepts any key that can be loaded, which a server
	// transfer sets because the key already works on the source.
	AllowLegacyKey bool `json:"-" db:"-"`

	Servers []Server `json:"servers,omitzero" model:"has_many"`
}

// PrivateKeyInfo is the type and size of a key.
type PrivateKeyInfo struct {
	Type string
	Bits int
}

// Creating gives the row its UUID, formats the key, and stores its
// fingerprint.
func (k *PrivateKey) Creating(ctx context.Context) error {
	k.UUID = ensurePublicID(k.UUID)

	return k.prepare(ctx, nil, true)
}

// Updating keeps the stored key and fingerprint in step with a changed key.
func (k *PrivateKey) Updating(ctx context.Context, values db.Values) error {
	return k.prepare(ctx, values, false)
}

// prepare formats the key that a write carries, computes its fingerprint, and
// refuses a key that the team already holds. Only a new or changed key is
// validated, so an older weak key can still be renamed.
func (k *PrivateKey) prepare(ctx context.Context, values db.Values, creating bool) error {
	key, fromValues := "", false
	if values != nil {
		if raw, present := values["private_key"]; present {
			fromValues = true
			switch value := raw.(type) {
			case string:
				key = value
			case crypt.Encrypted[string]:
				key = value.Value
			}
		}
	}
	if key == "" && !fromValues && k.PrivateKey != nil {
		key = k.PrivateKey.Value
	}
	if key == "" {
		return ErrInvalidPrivateKey
	}

	formatted := FormatPrivateKey(key)
	changed := creating
	if !creating && k.PrivateKey != nil {
		changed = normalizePrivateKey(formatted) != normalizePrivateKey(k.PrivateKey.Value)
	}
	if changed {
		if message := PrivateKeyValidationError(formatted, !k.AllowLegacyKey); message != "" {
			return fmt.Errorf("%w: %s", ErrInvalidPrivateKey, message)
		}
	}
	fingerprint, err := GenerateFingerprint(formatted)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPrivateKey, err)
	}

	if fromValues {
		values["private_key"] = formatted
		values["fingerprint"] = fingerprint
	} else {
		k.PrivateKey = &crypt.Encrypted[string]{Value: formatted}
		k.Fingerprint = &fingerprint
	}

	teamID := k.TeamID
	if fromValues {
		if value, ok := int64Value(values["team_id"]); ok {
			teamID = value
		}
	}
	var excludeID *int64
	if !creating {
		// A stored row can have id 0 (the key of the Coolify host), so the
		// exclusion follows the save, not a non-zero key, or the row would
		// report itself as a duplicate.
		excludeID = &k.ID
	}
	duplicate, err := FingerprintExists(ctx, &fingerprint, excludeID, &teamID)
	if err != nil {
		return fmt.Errorf("check the fingerprint of private key %d: %w", k.ID, err)
	}
	if duplicate {
		return ErrDuplicatePrivateKey
	}

	return nil
}

// FormatPrivateKey trims a key and ends it with a newline, the form that SSH
// readers expect.
func FormatPrivateKey(privateKey string) string {
	key := strings.TrimSpace(privateKey)
	if !strings.HasSuffix(key, "\n") {
		key += "\n"
	}

	return key
}

// normalizePrivateKey is the form that compares two keys, so CRLF line endings
// do not make an unchanged key look new.
func normalizePrivateKey(privateKey string) string {
	return strings.ReplaceAll(FormatPrivateKey(privateKey), "\r\n", "\n")
}

// GenerateFingerprint returns the SHA256 fingerprint that phpseclib stores,
// without its "SHA256:" prefix.
func GenerateFingerprint(privateKey string) (string, error) {
	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		return "", err
	}

	return strings.TrimPrefix(ssh.FingerprintSHA256(signer.PublicKey()), "SHA256:"), nil
}

// GenerateMD5Fingerprint returns the legacy MD5 fingerprint of a key.
func GenerateMD5Fingerprint(privateKey string) (string, error) {
	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		return "", err
	}

	return ssh.FingerprintLegacyMD5(signer.PublicKey()), nil
}

// ExtractPublicKey returns the OpenSSH public key of a private key, or nil
// when the key cannot be loaded. The trailing space matches the PHP accessor.
func ExtractPublicKey(privateKey string) *string {
	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		return nil
	}
	public := strings.TrimSuffix(string(ssh.MarshalAuthorizedKey(signer.PublicKey())), "\n") + " "

	return &public
}

// PublicKey returns the public key of the private key, or the message the PHP
// accessor shows when the key cannot be loaded.
func (k *PrivateKey) PublicKey() string {
	if public := ExtractPublicKey(k.plain()); public != nil {
		return *public
	}

	return "Error loading private key"
}

// PublicKeyBody returns the key type and key data, without a comment, which
// finds the line in authorized_keys.
func (k *PrivateKey) PublicKeyBody() (string, error) {
	public := ExtractPublicKey(k.plain())
	if public == nil {
		return "", ErrInvalidPrivateKey
	}
	fields := strings.Fields(*public)
	if len(fields) < 2 {
		return "", ErrInvalidPrivateKey
	}

	return strings.Join(fields[:2], " "), nil
}

// AuthorizedKeysLine returns the authorized_keys line that Coolify adds. The
// comment names the instance and the key, without the word "coolify", which
// old install scripts remove.
func (k *PrivateKey) AuthorizedKeysLine(instance string) (string, error) {
	body, err := k.PublicKeyBody()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(instance))

	return fmt.Sprintf("%s cpk:%s:%s", body, hex.EncodeToString(sum[:])[:12], k.UUID), nil
}

// KeyInfo returns the type and size of a key, or nil when the key cannot be
// loaded.
func KeyInfo(privateKey string) *PrivateKeyInfo {
	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		return nil
	}

	switch key := signer.PublicKey().(type) {
	case ssh.CryptoPublicKey:
		switch public := key.CryptoPublicKey().(type) {
		case ed25519.PublicKey:
			return &PrivateKeyInfo{Type: "ed25519", Bits: 256}
		case *rsa.PublicKey:
			return &PrivateKeyInfo{Type: "rsa", Bits: public.N.BitLen()}
		case *ecdsa.PublicKey:
			return &PrivateKeyInfo{Type: "ecdsa", Bits: public.Curve.Params().BitSize}
		}
	}

	return nil
}

// IsWeak reports whether the key is too weak for current attacks and should be
// rotated: DSA, or RSA below 3072 bits.
func (k *PrivateKey) IsWeak() bool {
	key := k.plain()
	if strings.Contains(key, "DSA PRIVATE KEY") {
		return true
	}
	info := KeyInfo(key)
	if info == nil {
		return false
	}
	if info.Type == "dsa" {
		return true
	}

	return info.Type == "rsa" && info.Bits < MinStrongRSABits
}

// TeamHasWeakKeys reports whether any key of the team should be rotated. The
// PHP model caches this per team; the query is cheap and stays uncached until
// a cache layer covers it.
func TeamHasWeakKeys(ctx context.Context, teamID int64) (bool, error) {
	keys, err := model.Query[PrivateKey]().WhereEq("team_id", teamID).Get(ctx)
	if err != nil {
		return false, err
	}
	for i := range keys {
		if keys[i].IsWeak() {
			return true, nil
		}
	}

	return false, nil
}

// PrivateKeyValidationError returns why a private key cannot be used, or "" when it is
// valid. Without strict, only checks that the key can be loaded.
func PrivateKeyValidationError(privateKey string, strict bool) string {
	if strings.Contains(privateKey, "DSA PRIVATE KEY") {
		return "DSA keys are not supported. Use an Ed25519 or RSA key."
	}

	signer, err := ssh.ParsePrivateKey([]byte(privateKey))
	if err != nil {
		return "The private key is invalid. Paste an unencrypted private key, not a public key or a certificate."
	}
	if !strict {
		return ""
	}
	if !strings.HasPrefix(strings.TrimSpace(privateKey), "-----BEGIN ") {
		return `PuTTY and other key formats are not supported. Paste the key in OpenSSH or PEM format. It starts with "-----BEGIN".`
	}

	switch key := signer.PublicKey().(type) {
	case ssh.CryptoPublicKey:
		switch public := key.CryptoPublicKey().(type) {
		case *rsa.PublicKey:
			if public.N.BitLen() < 2048 {
				return "RSA keys must have at least 2048 bits."
			}
		case *ecdsa.PublicKey:
			switch public.Curve.Params().Name {
			case "P-256", "P-384", "P-521":
			default:
				return unsupportedKeyMessage
			}
		case ed25519.PublicKey:
		default:
			return unsupportedKeyMessage
		}
	default:
		return unsupportedKeyMessage
	}

	return ""
}

const unsupportedKeyMessage = "This key type is not supported. Use an Ed25519, ECDSA (nistp256, nistp384, or nistp521), or RSA key."

// FingerprintExists reports whether another key with this fingerprint exists
// in the team. Without a fingerprint or a team id nothing can match.
func FingerprintExists(ctx context.Context, fingerprint *string, excludeID, teamID *int64) (bool, error) {
	if fingerprint == nil || teamID == nil {
		return false, nil
	}

	query := model.Query[PrivateKey]().
		WhereEq("team_id", *teamID).
		WhereEq("fingerprint", *fingerprint)
	if excludeID != nil {
		query = query.Where("id", "!=", *excludeID)
	}

	return query.Exists(ctx)
}

// plain returns the decrypted key, or "" when the column is NULL.
func (k *PrivateKey) plain() string {
	if k.PrivateKey == nil {
		return ""
	}

	return k.PrivateKey.Value
}

// int64Value reads the integer forms that db.Values and JSON carry.
func int64Value(value any) (int64, bool) {
	switch value := value.(type) {
	case int:
		return int64(value), true
	case int32:
		return int64(value), true
	case int64:
		return value, true
	case float64:
		return int64(value), true
	}

	return 0, false
}
