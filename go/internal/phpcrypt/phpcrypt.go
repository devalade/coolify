// Package phpcrypt reads and writes the encrypted payloads of the Laravel PHP
// application.
//
// A payload is base64(JSON{iv,value,mac,tag}) around AES-CBC ciphertext, with
// the MAC being HMAC-SHA256 over the base64 iv and value. The app key is the
// Laravel APP_KEY value, preferably "base64:..." encoded. Previous keys
// (APP_PREVIOUS_KEYS) decrypt values that were written before a key rotation.
package phpcrypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrInvalidPayload reports a value that is not a Laravel encrypted envelope.
	ErrInvalidPayload = errors.New("phpcrypt: invalid payload")
	// ErrMACInvalid reports an envelope whose MAC does not match any configured key.
	ErrMACInvalid = errors.New("phpcrypt: the MAC is invalid")
	// ErrDecrypt reports a valid MAC with ciphertext that does not decrypt.
	ErrDecrypt = errors.New("phpcrypt: could not decrypt the data")
	// ErrTagUnsupported reports a non-empty AEAD tag on a CBC payload.
	ErrTagUnsupported = errors.New("phpcrypt: the cipher algorithm does not support AEAD tags")
	// ErrUnsupportedCipher reports a cipher that is not ported or a key that does not fit it.
	ErrUnsupportedCipher = errors.New("phpcrypt: unsupported cipher or key length")
)

type cipherSpec struct {
	name    string
	keySize int
}

// Coolify pins app.cipher to AES-256-CBC. AES-128-CBC needs no extra code and
// is accepted so a rotated config does not fail for a reason of our making.
var ciphers = map[string]cipherSpec{
	"aes-128-cbc": {name: "AES-128-CBC", keySize: 16},
	"aes-256-cbc": {name: "AES-256-CBC", keySize: 32},
}

// Encrypter decrypts with the current key and every previous key, and encrypts
// with the current key only, like Illuminate\Encryption\Encrypter.
type Encrypter struct {
	cipher       cipherSpec
	key          []byte
	previousKeys [][]byte
}

// New builds an Encrypter from the raw APP_KEY value, the raw
// APP_PREVIOUS_KEYS values, and the app.cipher name.
func New(appKey string, previousKeys []string, cipherName string) (*Encrypter, error) {
	spec, ok := ciphers[strings.ToLower(strings.TrimSpace(cipherName))]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedCipher, cipherName)
	}

	key, err := ParseKey(appKey)
	if err != nil {
		return nil, fmt.Errorf("app key: %w", err)
	}
	if len(key) != spec.keySize {
		return nil, fmt.Errorf("%w: %s needs a %d-byte key, got %d", ErrUnsupportedCipher, spec.name, spec.keySize, len(key))
	}

	e := &Encrypter{cipher: spec, key: key}
	for i, previous := range previousKeys {
		previousKey, err := ParseKey(previous)
		if err != nil {
			return nil, fmt.Errorf("previous key %d: %w", i+1, err)
		}
		if len(previousKey) != spec.keySize {
			return nil, fmt.Errorf("%w: %s needs a %d-byte previous key, got %d", ErrUnsupportedCipher, spec.name, spec.keySize, len(previousKey))
		}
		e.previousKeys = append(e.previousKeys, previousKey)
	}

	return e, nil
}

// ParseKey returns the raw bytes of an APP_KEY value, decoding the "base64:"
// prefix the way Laravel's EncryptionServiceProvider does.
func ParseKey(value string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(value, "base64:")
	if !ok {
		return []byte(value), nil
	}

	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode base64 key: %w", err)
	}

	return key, nil
}

// HasPreviousKeys reports whether any APP_PREVIOUS_KEYS value is configured.
func (e *Encrypter) HasPreviousKeys() bool {
	return len(e.previousKeys) > 0
}

// EncryptString encrypts a plaintext with the current key, like
// Crypt::encryptString.
func (e *Encrypter) EncryptString(plaintext string) (string, error) {
	block, err := aes.NewCipher(e.key)
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}

	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return "", fmt.Errorf("generate iv: %w", err)
	}

	padding := aes.BlockSize - len(plaintext)%aes.BlockSize
	ciphertext := make([]byte, len(plaintext)+padding)
	copy(ciphertext, plaintext)
	for i := len(plaintext); i < len(ciphertext); i++ {
		ciphertext[i] = byte(padding)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, ciphertext)

	p := payload{
		IV:    base64.StdEncoding.EncodeToString(iv),
		Value: base64.StdEncoding.EncodeToString(ciphertext),
	}
	p.MAC = e.mac(p.IV, p.Value, e.key)

	encoded, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("encode payload: %w", err)
	}

	return base64.StdEncoding.EncodeToString(encoded), nil
}

// DecryptString decrypts a payload with the current key or any previous key,
// like Crypt::decryptString. A payload written from a PHP serialized value
// returns its serialized bytes unchanged.
func (e *Encrypter) DecryptString(value string) (string, error) {
	return e.decryptWithKeys(value, append([][]byte{e.key}, e.previousKeys...))
}

// UsesPreviousKey reports whether value is an encrypted envelope that the
// current key cannot decrypt. It is the check ReencryptWithAppKey uses to find
// values written before a key rotation.
func (e *Encrypter) UsesPreviousKey(value string) bool {
	if !AppearsEncrypted(value) {
		return false
	}

	_, err := e.decryptWithKeys(value, [][]byte{e.key})

	return err != nil
}

// AppearsEncrypted reports whether value looks like a Laravel encrypted
// envelope, without checking that a configured key can decrypt it.
func AppearsEncrypted(value string) bool {
	decoded, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil {
		return false
	}

	var p rawPayload
	if err := json.Unmarshal(decoded, &p); err != nil {
		return false
	}

	return p.IV != nil && p.Value != nil && p.MAC != nil
}

type payload struct {
	IV    string `json:"iv"`
	Value string `json:"value"`
	MAC   string `json:"mac"`
	Tag   string `json:"tag"`
}

type rawPayload struct {
	IV    *string `json:"iv"`
	Value *string `json:"value"`
	MAC   *string `json:"mac"`
	Tag   *string `json:"tag"`
}

func (e *Encrypter) decryptWithKeys(value string, keys [][]byte) (string, error) {
	p, err := e.parse(value)
	if err != nil {
		return "", err
	}

	if p.Tag != "" {
		return "", ErrTagUnsupported
	}

	macValid := false
	for _, key := range keys {
		if !macEqual(e.mac(p.IV, p.Value, key), p.MAC) {
			continue
		}
		macValid = true

		plaintext, err := e.decryptValue(p, key)
		if err == nil {
			return plaintext, nil
		}
	}

	if !macValid {
		return "", ErrMACInvalid
	}

	return "", ErrDecrypt
}

func (e *Encrypter) parse(value string) (payload, error) {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return payload{}, fmt.Errorf("%w: decode base64: %w", ErrInvalidPayload, err)
	}

	var raw rawPayload
	if err := json.Unmarshal(decoded, &raw); err != nil {
		return payload{}, fmt.Errorf("%w: decode json: %w", ErrInvalidPayload, err)
	}
	if raw.IV == nil || raw.Value == nil || raw.MAC == nil {
		return payload{}, ErrInvalidPayload
	}

	iv, err := base64.StdEncoding.Strict().DecodeString(*raw.IV)
	if err != nil || len(iv) != aes.BlockSize {
		return payload{}, ErrInvalidPayload
	}

	p := payload{IV: *raw.IV, Value: *raw.Value, MAC: *raw.MAC}
	if raw.Tag != nil {
		p.Tag = *raw.Tag
	}

	return p, nil
}

func (e *Encrypter) decryptValue(p payload, key []byte) (string, error) {
	iv, err := base64.StdEncoding.DecodeString(p.IV)
	if err != nil {
		return "", ErrInvalidPayload
	}

	ciphertext, err := base64.StdEncoding.DecodeString(p.Value)
	if err != nil || len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return "", ErrDecrypt
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("create cipher: %w", err)
	}

	plaintext := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plaintext, ciphertext)

	if err := unpad(plaintext); err != nil {
		return "", ErrDecrypt
	}

	return string(plaintext[:len(plaintext)-int(plaintext[len(plaintext)-1])]), nil
}

func (e *Encrypter) mac(iv, value string, key []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(iv))
	mac.Write([]byte(value))

	return hex.EncodeToString(mac.Sum(nil))
}

func macEqual(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}

func unpad(plaintext []byte) error {
	size := int(plaintext[len(plaintext)-1])
	if size == 0 || size > aes.BlockSize || size > len(plaintext) {
		return ErrDecrypt
	}
	for _, b := range plaintext[len(plaintext)-size:] {
		if int(b) != size {
			return ErrDecrypt
		}
	}

	return nil
}
