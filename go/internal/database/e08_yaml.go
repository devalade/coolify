package database

import (
	"encoding/base64"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Entry is one key/value pair of an OrderedMap.
type Entry struct {
	Key   string
	Value any
}

// OrderedMap is a mapping whose key order is part of the output. Coolify dumps
// its generated Compose files with Symfony's YAML dumper, which keeps the
// insertion order of a PHP array, so a Go map cannot stand in for it.
type OrderedMap []Entry

// Set replaces the value of key in place, or appends it.
func (m *OrderedMap) Set(key string, value any) {
	for i := range *m {
		if (*m)[i].Key == key {
			(*m)[i].Value = value

			return
		}
	}

	*m = append(*m, Entry{Key: key, Value: value})
}

// Delete removes key when it exists.
func (m *OrderedMap) Delete(key string) {
	for i := range *m {
		if (*m)[i].Key == key {
			*m = append((*m)[:i], (*m)[i+1:]...)

			return
		}
	}
}

// DumpYAML renders a value the way Symfony's Yaml::dump does, with the given
// indentation and inline level. Coolify calls Yaml::dump($compose, 10) for a
// database Compose file (indent 4) and Yaml::dump($compose, 4, 2) for the
// database proxy (indent 2).
func DumpYAML(value any, indent, inline int) (string, error) {
	dumper := &e08Dumper{indentation: indent}
	output := dumper.dump(value, inline, 0)

	return output, dumper.err
}

type e08Dumper struct {
	indentation int
	err         error
}

func (d *e08Dumper) fail(format string, args ...any) string {
	if d.err == nil {
		d.err = fmt.Errorf(format, args...)
	}

	return ""
}

func (d *e08Dumper) dump(value any, inline, indent int) string {
	prefix := strings.Repeat(" ", indent)
	entries, isMap, isCollection := e08Entries(value)
	if !isCollection || inline <= 0 || len(entries) == 0 {
		return prefix + d.inline(value)
	}

	var out strings.Builder
	endsWithNewline := true
	emit := func(chunk string) {
		if out.Len() > 0 && !endsWithNewline {
			out.WriteString("\n")
		}
		out.WriteString(chunk)
		endsWithNewline = strings.HasSuffix(chunk, "\n")
	}

	for _, entry := range entries {
		head := "-"
		if isMap {
			head = d.inline(entry.key) + ":"
		}
		head = prefix + head

		if d.willBeInlined(entry.value, inline) {
			emit(head + " " + d.dump(entry.value, inline-1, 0) + "\n")

			continue
		}
		emit(head + "\n" + d.dump(entry.value, inline-1, indent+d.indentation))
	}

	return out.String()
}

type e08Entry struct {
	key   string
	value any
}

func e08Entries(value any) (entries []e08Entry, isMap bool, ok bool) {
	switch node := value.(type) {
	case OrderedMap:
		entries = make([]e08Entry, 0, len(node))
		for _, pair := range node {
			entries = append(entries, e08Entry{key: pair.Key, value: pair.Value})
		}

		return entries, true, true
	case []any:
		entries = make([]e08Entry, 0, len(node))
		for _, item := range node {
			entries = append(entries, e08Entry{value: item})
		}

		return entries, false, true
	}

	return nil, false, false
}

// willBeInlined is Symfony's `$inline - 1 <= 0 || !is_array($value) || !$value`.
func (d *e08Dumper) willBeInlined(value any, inline int) bool {
	if inline-1 <= 0 {
		return true
	}
	entries, _, isCollection := e08Entries(value)

	return !isCollection || len(entries) == 0
}

func (d *e08Dumper) inline(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case bool:
		if typed {
			return "true"
		}

		return "false"
	case int:
		return strconv.Itoa(typed)
	case int32:
		return strconv.FormatInt(int64(typed), 10)
	case int64:
		return strconv.FormatInt(typed, 10)
	case uint64:
		return strconv.FormatUint(typed, 10)
	case float64:
		return e08FloatText(typed)
	case string:
		return d.stringValue(typed)
	case OrderedMap:
		if len(typed) == 0 {
			return "{}"
		}
		parts := make([]string, 0, len(typed))
		for _, pair := range typed {
			parts = append(parts, d.stringValue(pair.Key)+": "+d.inline(pair.Value))
		}

		return "{ " + strings.Join(parts, ", ") + " }"
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			parts = append(parts, d.inline(item))
		}

		return "[" + strings.Join(parts, ", ") + "]"
	}

	return d.fail("database: cannot dump a value of type %T", value)
}

func (d *e08Dumper) stringValue(value string) string {
	if e08IsNumericString(value) && !strings.ContainsAny(value, "\f\n\r\t\v") {
		return "'" + value + "'"
	}
	if value == "" {
		return "''"
	}
	if e08IsBinaryString(value) {
		return "!!binary " + base64.StdEncoding.EncodeToString([]byte(value))
	}
	if e08RequiresDoubleQuoting(value) {
		return e08EscapeWithDoubleQuotes(value)
	}
	if e08RequiresSingleQuoting(value) {
		singleQuoted := "'" + strings.ReplaceAll(value, "'", "''") + "'"
		if !strings.Contains(value, "'") {
			return singleQuoted
		}
		doubleQuoted := e08EscapeWithDoubleQuotes(value)
		if len(doubleQuoted) < len(singleQuoted) {
			return doubleQuoted
		}

		return singleQuoted
	}
	if e08IsNumericScalar(value) || e08IsTimestampScalar(value) {
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}

	return value
}

func e08FloatText(value float64) string {
	if math.IsNaN(value) {
		return ".NaN"
	}
	if math.IsInf(value, 1) {
		return ".Inf"
	}
	if math.IsInf(value, -1) {
		return "-.Inf"
	}
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}

	return text
}

func e08IsBinaryString(value string) bool {
	if !utf8.ValidString(value) {
		return true
	}
	for i := 0; i < len(value); i++ {
		char := value[i]
		if char <= 0x06 || (char >= 0x0e && char <= 0x1a) || (char >= 0x1c && char <= 0x1f) {
			return true
		}
	}

	return false
}

func e08RequiresDoubleQuoting(value string) bool {
	for i := 0; i < len(value); i++ {
		char := value[i]
		switch {
		case char < 0x20, char == 0x7f:
			return true
		case char == 0xc2 && i+1 < len(value) && (value[i+1] == 0x85 || value[i+1] == 0xa0):
			return true
		case char == 0xe2 && i+2 < len(value) && value[i+1] == 0x80 && (value[i+2] == 0xa8 || value[i+2] == 0xa9):
			return true
		}
	}

	return false
}

func e08RequiresSingleQuoting(value string) bool {
	switch strings.ToLower(value) {
	case "null", "~", "true", "false", "y", "n", "yes", "no", "on", "off", ".inf", ".nan", "...":
		return true
	}
	if value != "" {
		first, _ := utf8.DecodeRuneInString(value)
		if strings.ContainsRune("-?|<>=!%@`", first) || unicode.Is(unicode.Zs, first) || first == '\ufeff' {
			return true
		}
	}
	for _, char := range value {
		if unicode.IsSpace(char) || strings.ContainsRune("'\":{}[],&*#?", char) {
			return true
		}
	}

	return false
}

func e08EscapeWithDoubleQuotes(value string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, char := range value {
		switch char {
		case '\\':
			out.WriteString(`\\`)
		case '"':
			out.WriteString(`\"`)
		case 0x00:
			out.WriteString(`\0`)
		case 0x07:
			out.WriteString(`\a`)
		case 0x08:
			out.WriteString(`\b`)
		case 0x09:
			out.WriteString(`\t`)
		case 0x0a:
			out.WriteString(`\n`)
		case 0x0b:
			out.WriteString(`\v`)
		case 0x0c:
			out.WriteString(`\f`)
		case 0x0d:
			out.WriteString(`\r`)
		case 0x1b:
			out.WriteString(`\e`)
		case 0x7f:
			out.WriteString(`\x7f`)
		case 0x85:
			out.WriteString(`\N`)
		case 0xa0:
			out.WriteString(`\_`)
		case 0x2028:
			out.WriteString(`\L`)
		case 0x2029:
			out.WriteString(`\P`)
		default:
			if char < 0x20 {
				fmt.Fprintf(&out, `\x%02x`, char)

				continue
			}
			out.WriteRune(char)
		}
	}
	out.WriteByte('"')

	return out.String()
}

var e08NumericStringPattern = regexp.MustCompile(`^[ \t\n\r\f\v]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\f\v]*$`)

// e08IsNumericString mirrors PHP's is_numeric for strings.
func e08IsNumericString(value string) bool {
	return e08NumericStringPattern.MatchString(value)
}

var (
	e08NumericScalarPattern   = regexp.MustCompile(`^[+-]?[0-9][0-9_]*(\.[0-9_]+)?$`)
	e08OctalScalarPattern     = regexp.MustCompile(`^[+-]?0o[0-7_]+$`)
	e08HexScalarPattern       = regexp.MustCompile(`^0x[0-9a-fA-F_]+$`)
	e08TimestampScalarPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:([Tt]|[ \t]+)[0-9]{1,2}:[0-9]{2}:[0-9]{2}(\.[0-9]*)?([ \t]*(Z|[-+][0-9]{1,2}(:[0-9]{2})?))?)?$`)
)

func e08IsNumericScalar(value string) bool {
	return e08NumericScalarPattern.MatchString(value) || e08OctalScalarPattern.MatchString(value) || e08HexScalarPattern.MatchString(value)
}

func e08IsTimestampScalar(value string) bool {
	return e08TimestampScalarPattern.MatchString(value)
}
