// Package phpserialize reads and writes the value of a PHP serialize()d
// string.
//
// Laravel's Encrypter::encrypt() serializes every value before it encrypts it,
// so a column written with encrypt() decrypts to bytes such as
// `s:16:"JBSWY3DPEHPK3PXP";`. Crypt::decrypt() unserializes those bytes again;
// internal/phpcrypt deliberately returns them unchanged. Use this package for
// the columns that hold an encrypted string, such as users.two_factor_secret.
package phpserialize

import (
	"fmt"
	"strconv"
	"strings"
)

// String returns the serialized form of value, as serialize() writes a string.
func String(value string) string {
	return "s:" + strconv.Itoa(len(value)) + `:"` + value + `";`
}

// ParseString unwraps a serialize()d string. A value that is not in that shape
// is returned unchanged, so a column written by a plain encryptString() read
// keeps working.
func ParseString(value string) (string, error) {
	if !strings.HasPrefix(value, `s:`) {
		return value, nil
	}

	rest := value[2:]
	colon := strings.Index(rest, `:"`)
	if colon < 0 {
		return "", fmt.Errorf("phpserialize: %q is not a serialized string", value)
	}

	length, err := strconv.Atoi(rest[:colon])
	if err != nil || length < 0 {
		return "", fmt.Errorf("phpserialize: %q has no string length", value)
	}

	body := rest[colon+2:]
	if len(body) < length+2 || !strings.HasSuffix(body, `";`) {
		return "", fmt.Errorf("phpserialize: %q is shorter than its length %d", value, length)
	}

	return body[:length], nil
}
