// Package hash verifies the bcrypt password hashes stored by the PHP
// application.
//
// Laravel hashes passwords with PHP's password_hash(), which writes $2y$
// bcrypt hashes. Rows written by older Laravel versions can carry the
// equivalent $2a$ or $2b$ prefix, which password_verify() still accepts.
// Verify matches password_verify() for those three formats.
//
// A bcrypt hash encodes only the first 72 bytes of a password, so PHP verifies
// a longer password against that prefix. Verify truncates the password to the
// same bytes before comparing.
package hash

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// MaxBytes is the number of password bytes bcrypt reads. Passwords longer
// than this verify against their first MaxBytes bytes.
const MaxBytes = 72

var errNotBcrypt = errors.New("hash: not a PHP bcrypt hash")

// Verify reports whether password matches hashed, a $2y$, $2a$, or $2b$
// bcrypt hash. It returns false when hashed is not a PHP bcrypt hash.
//
// A password that contains a NUL byte never matches. PHP refuses to hash a
// password with a NUL, and C bcrypt stops reading at the NUL, so accepting one
// would authenticate a prefix of the real password.
func Verify(password, hashed string) bool {
	if !isBcrypt(hashed) || strings.IndexByte(password, 0) >= 0 {
		return false
	}

	if len(password) > MaxBytes {
		password = password[:MaxBytes]
	}

	return bcrypt.CompareHashAndPassword([]byte(hashed), []byte(password)) == nil
}

// Cost returns the cost factor of hashed.
func Cost(hashed string) (int, error) {
	if !isBcrypt(hashed) {
		return 0, errNotBcrypt
	}

	cost, err := bcrypt.Cost([]byte(hashed))
	if err != nil {
		return 0, fmt.Errorf("hash: read cost: %w", err)
	}

	return cost, nil
}

// NeedsRehash reports whether hashed should be replaced by a new hash at
// rounds. A hash that is not $2y$, uses another cost factor, or is not a PHP
// bcrypt hash needs a rehash.
func NeedsRehash(hashed string, rounds int) bool {
	if !strings.HasPrefix(hashed, "$2y$") {
		return true
	}

	cost, err := Cost(hashed)

	return err != nil || cost != rounds
}

// isBcrypt reports whether hashed has the exact shape of a PHP bcrypt hash: a
// supported version prefix and 60 characters in total. bcrypt itself accepts
// other version bytes, so the prefix is checked here to agree with PHP.
func isBcrypt(hashed string) bool {
	if len(hashed) != 60 {
		return false
	}

	switch hashed[:4] {
	case "$2y$", "$2a$", "$2b$":
		return true
	}

	return false
}
