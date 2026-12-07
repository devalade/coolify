package golden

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

// The flags the PHP harness dumps with: indent 2, inline level 12,
// Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK | DUMP_EMPTY_ARRAY_AS_SEQUENCE | DUMP_COMPACT_NESTED_MAPPING.
const (
	dumperIndent = 2
	dumperInline = 12
)

// Dump renders a document value as the YAML that Symfony's Yaml::dump writes for the golden harness.
// The output is compared byte for byte with the committed expected transcripts, so the quoting and
// block decisions follow Symfony\Component\Yaml\Dumper and Inline.
func Dump(value any) (string, error) {
	d := &dumper{}
	output := d.dump(value, dumperInline, 0)

	return output, d.err
}

type dumper struct {
	err error
}

func (d *dumper) fail(format string, args ...any) string {
	if d.err == nil {
		d.err = fmt.Errorf(format, args...)
	}

	return ""
}

func (d *dumper) dump(value any, inline, indent int) string {
	prefix := strings.Repeat(" ", indent)
	entries, isMap, isCollection := entriesOf(value)
	if !isCollection || inline <= 0 || len(entries) == 0 {
		return prefix + d.inline(value)
	}

	compactNestedMapping := !isMap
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

		if text, isText := entry.value.(string); isText && canBeLiteralBlock(text) {
			emit(head + " |" + blockIndentationIndicator(text) + blockChompingIndicator(text) + blockScalarLines(text, prefix))

			continue
		}

		switch {
		case isInlineValue(entry.value, inline):
			emit(head + " " + d.dump(entry.value, inline-1, 0) + "\n")
		case compactNestedMapping && isMapValue(entry.value):
			nested := strings.Repeat(" ", indent+2)
			emit(head + " " + strings.TrimPrefix(d.dump(entry.value, inline-1, indent+2), nested))
		default:
			emit(head + "\n" + d.dump(entry.value, inline-1, indent+dumperIndent))
		}
	}

	return out.String()
}

type entry struct {
	key   string
	value any
}

func entriesOf(value any) (entries []entry, isMap bool, ok bool) {
	switch node := value.(type) {
	case Map:
		entries = make([]entry, 0, len(node))
		for _, pair := range node {
			entries = append(entries, entry{key: pair.Key, value: pair.Value})
		}

		return entries, true, true
	case []any:
		entries = make([]entry, 0, len(node))
		for _, item := range node {
			entries = append(entries, entry{value: item})
		}

		return entries, false, true
	}

	return nil, false, false
}

func isInlineValue(value any, inline int) bool {
	if inline-1 <= 0 {
		return true
	}
	entries, _, isCollection := entriesOf(value)

	return !isCollection || len(entries) == 0
}

func isMapValue(value any) bool {
	_, isMap := value.(Map)

	return isMap
}

func (d *dumper) inline(value any) string {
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
	case int64:
		return strconv.FormatInt(typed, 10)
	case uint64:
		return strconv.FormatUint(typed, 10)
	case float64:
		return floatText(typed)
	case string:
		return d.stringValue(typed)
	case Map:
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

	return d.fail("golden: cannot dump a value of type %T", value)
}

func (d *dumper) stringValue(value string) string {
	if isNumericString(value) && !strings.ContainsAny(value, "\f\n\r\t\v") {
		return "'" + value + "'"
	}
	if value == "" {
		return "''"
	}
	if isBinaryString(value) {
		return "!!binary " + base64.StdEncoding.EncodeToString([]byte(value))
	}
	if requiresDoubleQuoting(value) {
		return escapeWithDoubleQuotes(value)
	}
	if requiresSingleQuoting(value) {
		singleQuoted := escapeWithSingleQuotes(value)
		if !strings.Contains(value, "'") {
			return singleQuoted
		}
		// Symfony takes the shorter of the two quoted forms.
		doubleQuoted := escapeWithDoubleQuotes(value)
		if len(doubleQuoted) < len(singleQuoted) {
			return doubleQuoted
		}

		return singleQuoted
	}
	if isNumericScalar(value) || isTimestampScalar(value) {
		return escapeWithSingleQuotes(value)
	}

	return value
}

func floatText(value float64) string {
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
		// A whole float must keep its type.
		text += ".0"
	}

	return text
}

func canBeLiteralBlock(value string) bool {
	if !strings.Contains(value, "\n") || !utf8.ValidString(value) {
		return false
	}
	for i := 0; i < len(value); i++ {
		char := value[i]
		switch {
		case char >= 0x00 && char <= 0x08, char >= 0x0b && char <= 0x1f, char == 0x7f:
			return false
		case char == 0xc2 && i+1 < len(value) && value[i+1] == 0x85:
			return false
		case char == 0xe2 && i+2 < len(value) && value[i+1] == 0x80 && (value[i+2] == 0xa8 || value[i+2] == 0xa9):
			return false
		}
	}

	return true
}

func blockChompingIndicator(value string) string {
	if value == "\n" || (len(value) >= 2 && value[len(value)-2:] == "\n\n") {
		return "+"
	}
	if strings.HasSuffix(value, "\n") {
		return ""
	}

	return "-"
}

func blockIndentationIndicator(value string) string {
	for _, line := range strings.Split(value, "\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, " ") {
			return strconv.Itoa(dumperIndent)
		}

		return ""
	}

	return ""
}

func blockScalarLines(value, prefix string) string {
	var out strings.Builder
	for _, row := range strings.Split(value, "\n") {
		if row == "" {
			out.WriteString("\n")

			continue
		}
		out.WriteString("\n" + prefix + strings.Repeat(" ", dumperIndent) + row)
	}

	return out.String()
}

func isBinaryString(value string) bool {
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

func requiresDoubleQuoting(value string) bool {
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

func requiresSingleQuoting(value string) bool {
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

func escapeWithSingleQuotes(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func escapeWithDoubleQuotes(value string) string {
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

var numericStringPattern = regexp.MustCompile(`^[ \t\n\r\f\v]*[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?[ \t\n\r\f\v]*$`)

// isNumericString mirrors PHP's is_numeric for strings.
func isNumericString(value string) bool {
	return numericStringPattern.MatchString(value)
}

var (
	numericScalarPattern   = regexp.MustCompile(`^[+-]?[0-9][0-9_]*(\.[0-9_]+)?$`)
	octalScalarPattern     = regexp.MustCompile(`^[+-]?0o[0-7_]+$`)
	hexScalarPattern       = regexp.MustCompile(`^0x[0-9a-fA-F_]+$`)
	timestampScalarPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:([Tt]|[ \t]+)[0-9]{1,2}:[0-9]{2}:[0-9]{2}(\.[0-9]*)?([ \t]*(Z|[-+][0-9]{1,2}(:[0-9]{2})?))?)?$`)
)

// isNumericScalar matches the decimal, octal and hexadecimal forms that Symfony quotes so a parser
// does not read them as numbers.
func isNumericScalar(value string) bool {
	return numericScalarPattern.MatchString(value) || octalScalarPattern.MatchString(value) || hexScalarPattern.MatchString(value)
}

func isTimestampScalar(value string) bool {
	return timestampScalarPattern.MatchString(value)
}
