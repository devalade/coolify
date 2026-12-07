package versions

import (
	"strings"
)

// Compare orders two version strings with the rules of PHP's version_compare.
// It returns -1 when a is lower, 0 when both are equal and 1 when a is higher.
func Compare(a, b string) int {
	if a == "" || b == "" {
		switch {
		case a == "" && b == "":
			return 0
		case a == "":
			return -1
		default:
			return 1
		}
	}

	return compareCanonical(prepare(a), prepare(b))
}

// AtLeast reports whether a is the same as or higher than b.
func AtLeast(a, b string) bool {
	return Compare(a, b) >= 0
}

// Higher reports whether a is higher than b.
func Higher(a, b string) bool {
	return Compare(a, b) > 0
}

// Lower reports whether a is lower than b.
func Lower(a, b string) bool {
	return Compare(a, b) < 0
}

func compareCanonical(a, b string) int {
	partsA := strings.Split(a, ".")
	partsB := strings.Split(b, ".")

	for i := 0; i < len(partsA) && i < len(partsB); i++ {
		if partsA[i] == "" || partsB[i] == "" {
			break
		}

		if c := compareSlot(partsA[i], partsB[i]); c != 0 {
			return c
		}
	}

	switch {
	case len(partsA) < len(partsB):
		return compareRemainder(partsB, len(partsA)) * -1
	case len(partsA) > len(partsB):
		return compareRemainder(partsA, len(partsB))
	}

	return 0
}

// compareRemainder scores the segments that only the longer version has. PHP
// treats an extra numeric segment as newer and an extra named segment as older.
func compareRemainder(parts []string, start int) int {
	for i := start; i < len(parts); i++ {
		if parts[i] == "" {
			continue
		}
		if isDigit(parts[i][0]) {
			return 1
		}
		return compareVersions(parts[i], "#N#")
	}

	return 0
}

func compareVersions(a, b string) int {
	return compareCanonical(prepare(a), prepare(b))
}

// prepare leaves a slot string that starts with a hash alone, as PHP does.
func prepare(version string) string {
	if strings.HasPrefix(version, "#") {
		return version
	}

	return canonicalize(version)
}

func compareSlot(a, b string) int {
	switch {
	case isDigit(a[0]) && isDigit(b[0]):
		return compareNumeric(a, b)
	case !isDigit(a[0]) && !isDigit(b[0]):
		return compareSpecial(a, b)
	case isDigit(a[0]):
		return compareSpecial("#N#", b)
	default:
		return compareSpecial(a, "#N#")
	}
}

func compareNumeric(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")

	if len(a) != len(b) {
		return sign(len(a) - len(b))
	}

	return sign(strings.Compare(a, b))
}

type specialForm struct {
	prefix string
	order  int
}

// PHP matches special forms by prefix, longest form first, and gives an
// unknown form the order of dev (-1).
var specialForms = []specialForm{
	{"dev", 0},
	{"alpha", 1},
	{"a", 1},
	{"beta", 2},
	{"b", 2},
	{"RC", 3},
	{"rc", 3},
	{"#", 4},
	{"pl", 5},
	{"p", 5},
}

func compareSpecial(a, b string) int {
	foundA, foundB := -1, -1

	for _, form := range specialForms {
		if strings.HasPrefix(a, form.prefix) {
			foundA = form.order
			break
		}
	}
	for _, form := range specialForms {
		if strings.HasPrefix(b, form.prefix) {
			foundB = form.order
			break
		}
	}

	return sign(foundA - foundB)
}

// canonicalize ports php_canonicalize_version: separators become dots, runs of
// digits and letters are split, and other punctuation is dropped.
func canonicalize(version string) string {
	if version == "" {
		return ""
	}

	var out strings.Builder
	out.WriteByte(version[0])
	lastWritten := version[0]
	previous := version[0]

	for i := 1; i < len(version); i++ {
		current := version[i]

		switch {
		case current == '-' || current == '_' || current == '+':
			if lastWritten != '.' {
				out.WriteByte('.')
				lastWritten = '.'
			}
		case (isNamed(previous) && isDigit(current)) || (isDigit(previous) && isNamed(current)):
			if lastWritten != '.' {
				out.WriteByte('.')
				lastWritten = '.'
			}
			out.WriteByte(current)
			lastWritten = current
		case !isAlphaNumeric(current):
			if lastWritten != '.' {
				out.WriteByte('.')
				lastWritten = '.'
			}
		default:
			out.WriteByte(current)
			lastWritten = current
		}

		previous = current
	}

	return strings.TrimSuffix(out.String(), ".")
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// isNamed reports a letter-like character, the counterpart of PHP's isndig.
func isNamed(c byte) bool {
	return !isDigit(c) && c != '.'
}

func isAlphaNumeric(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	default:
		return 0
	}
}
