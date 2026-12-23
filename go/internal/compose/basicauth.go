package compose

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// defaultBcryptCost is the cost that password_hash() uses when the application
// stores none.
const defaultBcryptCost = 10

// argon2idThreads, argon2idKeyLength and argon2idSaltLength are the defaults of
// password_hash(PASSWORD_ARGON2ID).
const (
	argon2idThreads    = 1
	argon2idKeyLength  = 32
	argon2idSaltLength = 16
)

// BasicAuth is the HTTP basic auth of an application. The proxy checks the
// password against a hash that is made when the labels are generated.
type BasicAuth struct {
	Username string
	Password string
	// BcryptCost is the cost factor, or 0 for the default.
	BcryptCost int
	// Argon2id hashes with Argon2id instead of bcrypt, for a Caddy proxy that
	// supports it.
	Argon2id *Argon2idOptions
}

// Argon2idOptions are the memory (KiB) and time cost of an Argon2id hash.
type Argon2idOptions struct {
	MemoryCost uint32
	TimeCost   uint32
}

// lockedHash is what a label carries when hashing failed. No password matches
// it, so the proxy refuses every request instead of serving the site without
// the protection that was asked for.
const lockedHash = "!"

// passwordHash is password_hash() with PASSWORD_BCRYPT or PASSWORD_ARGON2ID. An
// error keeps the site locked, as lockedHash says.
func (b BasicAuth) passwordHash() string {
	hashed, err := b.hash()
	if err != nil {
		return lockedHash
	}

	return hashed
}

func (b BasicAuth) hash() (string, error) {
	if b.Argon2id != nil {
		return argon2idHash(b.Password, *b.Argon2id)
	}
	cost := b.BcryptCost
	if cost == 0 {
		cost = defaultBcryptCost
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(b.Password), cost)
	if err != nil {
		return "", fmt.Errorf("hash the basic auth password with bcrypt: %w", err)
	}

	return "$2y$" + strings.TrimPrefix(string(hashed), "$2a$"), nil
}

func argon2idHash(password string, options Argon2idOptions) (string, error) {
	salt := make([]byte, argon2idSaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("make the Argon2id salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, options.TimeCost, options.MemoryCost, argon2idThreads, argon2idKeyLength)
	encoding := base64.RawStdEncoding

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, options.MemoryCost, options.TimeCost, argon2idThreads, encoding.EncodeToString(salt), encoding.EncodeToString(key)), nil
}
