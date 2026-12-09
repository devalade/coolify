package database

import (
	"fmt"
	"strings"
	"unicode/utf16"
)

// e10PHPJSONString encodes a string the way PHP's json_encode does with
// JSON_UNESCAPED_SLASHES: quotes, backslashes and control characters are
// escaped, a slash stays, and every other non-ASCII character becomes a \u
// escape (a surrogate pair above the basic plane).
func e10PHPJSONString(value string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, char := range value {
		switch char {
		case '"':
			out.WriteString(`\"`)
		case '\\':
			out.WriteString(`\\`)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			switch {
			case char < 0x20:
				fmt.Fprintf(&out, `\u%04x`, char)
			case char < 0x80:
				out.WriteRune(char)
			case char > 0xffff:
				high, low := utf16.EncodeRune(char)
				fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
			default:
				fmt.Fprintf(&out, `\u%04x`, char)
			}
		}
	}
	out.WriteByte('"')

	return out.String()
}
