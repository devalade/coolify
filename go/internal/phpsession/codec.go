package phpsession

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrSerialize reports a value that this codec cannot read or write.
var ErrSerialize = errors.New("php serialize")

// opaqueKey marks a PHP value that this codec keeps as raw bytes, such as a
// flashed ViewErrorBag object. The bytes travel through the JSON session and
// PHP reads the same value back.
const opaqueKey = "__php_serialized"

// encodePHP serializes a session attribute array the way PHP's serialize()
// does. Values are the nested map, list, and scalar shapes a JSON session
// holds.
func encodePHP(value any) (string, error) {
	var out strings.Builder
	if err := writePHP(&out, value); err != nil {
		return "", err
	}

	return out.String(), nil
}

func writePHP(out *strings.Builder, value any) error {
	switch value := value.(type) {
	case nil:
		out.WriteString("N;")
	case bool:
		if value {
			out.WriteString("b:1;")
		} else {
			out.WriteString("b:0;")
		}
	case string:
		writePHPString(out, value)
	case json.Number:
		if integer, err := value.Int64(); err == nil {
			fmt.Fprintf(out, "i:%d;", integer)
		} else if decimal, err := value.Float64(); err == nil {
			writePHPFloat(out, decimal)
		} else {
			return fmt.Errorf("%w: the number %q", ErrSerialize, value)
		}
	case int:
		fmt.Fprintf(out, "i:%d;", value)
	case int64:
		fmt.Fprintf(out, "i:%d;", value)
	case float64:
		writePHPFloat(out, value)
	case []string:
		items := make([]any, len(value))
		for i, item := range value {
			items[i] = item
		}
		return writePHP(out, items)
	case []any:
		fmt.Fprintf(out, "a:%d:{", len(value))
		for i, item := range value {
			fmt.Fprintf(out, "i:%d;", i)
			if err := writePHP(out, item); err != nil {
				return err
			}
		}
		out.WriteString("}")
	case map[string]any:
		if raw, ok := opaque(value); ok {
			out.WriteString(raw)

			return nil
		}

		keys := make([]string, 0, len(value))
		for key := range value {
			keys = append(keys, key)
		}
		slices.Sort(keys)

		fmt.Fprintf(out, "a:%d:{", len(keys))
		for _, key := range keys {
			writePHPString(out, key)
			if err := writePHP(out, value[key]); err != nil {
				return err
			}
		}
		out.WriteString("}")
	default:
		return fmt.Errorf("%w: cannot write a %T", ErrSerialize, value)
	}

	return nil
}

// opaque returns the raw serialized bytes held by a value that decodePHP could
// not model.
func opaque(value map[string]any) (string, bool) {
	if len(value) != 1 {
		return "", false
	}

	raw, ok := value[opaqueKey].(string)

	return raw, ok
}

// writePHPString writes the bytes as they are: PHP stores the byte length and
// reads that many bytes, so quotes and newlines need no escaping.
func writePHPString(out *strings.Builder, value string) {
	out.WriteString("s:")
	out.WriteString(strconv.Itoa(len(value)))
	out.WriteString(`:"`)
	out.WriteString(value)
	out.WriteString(`";`)
}

func writePHPFloat(out *strings.Builder, value float64) {
	switch {
	case math.IsNaN(value):
		out.WriteString("d:NAN;")
	case math.IsInf(value, 1):
		out.WriteString("d:INF;")
	case math.IsInf(value, -1):
		out.WriteString("d:-INF;")
	default:
		fmt.Fprintf(out, "d:%s;", strconv.FormatFloat(value, 'g', -1, 64))
	}
}

// decodePHP reads the subset of PHP's serialize() format a session holds:
// arrays, strings, integers, floats, booleans, and null. Objects are kept as
// raw bytes through opaqueKey so PHP reads them back unchanged.
func decodePHP(text string) (any, error) {
	decoder := phpDecoder{text: text}

	value, err := decoder.value(false)
	if err != nil {
		return nil, err
	}
	if decoder.pos != len(text) {
		return nil, fmt.Errorf("%w: %d bytes left after the value", ErrSerialize, len(text)-decoder.pos)
	}

	return value, nil
}

type phpDecoder struct {
	text string
	pos  int
}

func (d *phpDecoder) value(inOpaque bool) (any, error) {
	if d.pos >= len(d.text) {
		return nil, fmt.Errorf("%w: the value ends early", ErrSerialize)
	}

	switch kind := d.text[d.pos]; kind {
	case 'N':
		d.pos++
		if err := d.expect(";"); err != nil {
			return nil, err
		}

		return nil, nil
	case 'b':
		raw, err := d.scalar('b')
		if err != nil {
			return nil, err
		}

		return raw == "1", nil
	case 'i':
		raw, err := d.scalar('i')
		if err != nil {
			return nil, err
		}
		integer, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: the integer %q", ErrSerialize, raw)
		}

		return integer, nil
	case 'd':
		raw, err := d.scalar('d')
		if err != nil {
			return nil, err
		}

		return parsePHPFloat(raw)
	case 's':
		return d.stringValue()
	case 'a':
		return d.arrayValue(inOpaque)
	case 'O':
		return d.objectValue()
	case 'R', 'r':
		if !inOpaque {
			return nil, fmt.Errorf("%w: unserialize references are not supported", ErrSerialize)
		}
		_, err := d.scalar(kind)

		return nil, err
	case 'E':
		return d.enumValue()
	default:
		return nil, fmt.Errorf("%w: the type %q", ErrSerialize, kind)
	}
}

// scalar reads "<kind>:<content>;" and returns content.
func (d *phpDecoder) scalar(kind byte) (string, error) {
	if d.text[d.pos] != kind {
		return "", fmt.Errorf("%w: expected %q", ErrSerialize, string(kind))
	}
	d.pos++
	if err := d.expect(":"); err != nil {
		return "", err
	}

	start := d.pos
	for d.pos < len(d.text) && d.text[d.pos] != ';' {
		d.pos++
	}
	if d.pos >= len(d.text) {
		return "", fmt.Errorf("%w: %q does not end", ErrSerialize, string(kind))
	}

	raw := d.text[start:d.pos]
	d.pos++

	return raw, nil
}

func (d *phpDecoder) stringValue() (any, error) {
	start := d.pos
	if err := d.kind('s'); err != nil {
		return nil, err
	}
	length, err := d.intUntil(':')
	if err != nil {
		return nil, err
	}
	if err := d.expect(`"`); err != nil {
		return nil, err
	}
	if d.pos+length > len(d.text) {
		return nil, fmt.Errorf("%w: a string of %d bytes is truncated", ErrSerialize, length)
	}
	value := d.text[d.pos : d.pos+length]
	d.pos += length
	if err := d.expect(`";`); err != nil {
		return nil, err
	}
	if !utf8.ValidString(value) {
		return map[string]any{opaqueKey: d.text[start:d.pos]}, nil
	}

	return value, nil
}

func (d *phpDecoder) arrayValue(inOpaque bool) (any, error) {
	if err := d.kind('a'); err != nil {
		return nil, err
	}
	count, err := d.intUntil(':')
	if err != nil {
		return nil, err
	}
	if err := d.expect("{"); err != nil {
		return nil, err
	}

	entries := make([][2]any, 0, count)
	list := true
	for i := range count {
		key, err := d.value(inOpaque)
		if err != nil {
			return nil, err
		}
		value, err := d.value(inOpaque)
		if err != nil {
			return nil, err
		}
		if index, ok := key.(int64); !ok || index != int64(i) {
			list = false
		}
		entries = append(entries, [2]any{key, value})
	}
	if err := d.expect("}"); err != nil {
		return nil, err
	}

	if list {
		items := make([]any, len(entries))
		for i, entry := range entries {
			items[i] = entry[1]
		}

		return items, nil
	}

	items := make(map[string]any, len(entries))
	for _, entry := range entries {
		items[fmt.Sprint(entry[0])] = entry[1]
	}

	return items, nil
}

// objectValue keeps the whole object, including any references in it, as raw
// bytes. Its members are walked only to find where the object ends.
func (d *phpDecoder) objectValue() (any, error) {
	start := d.pos
	if err := d.kind('O'); err != nil {
		return nil, err
	}
	classLength, err := d.intUntil(':')
	if err != nil {
		return nil, err
	}
	if err := d.expect(`"`); err != nil {
		return nil, err
	}
	if d.pos+classLength > len(d.text) {
		return nil, fmt.Errorf("%w: an object class name is truncated", ErrSerialize)
	}
	d.pos += classLength
	if err := d.expect(`":`); err != nil {
		return nil, err
	}
	count, err := d.intUntil(':')
	if err != nil {
		return nil, err
	}
	if err := d.expect("{"); err != nil {
		return nil, err
	}
	for range count {
		if _, err := d.value(true); err != nil {
			return nil, err
		}
		if _, err := d.value(true); err != nil {
			return nil, err
		}
	}
	if err := d.expect("}"); err != nil {
		return nil, err
	}

	return map[string]any{opaqueKey: d.text[start:d.pos]}, nil
}

// enumValue keeps a PHP 8.1 enum as raw bytes.
func (d *phpDecoder) enumValue() (any, error) {
	start := d.pos
	if _, err := d.scalar('E'); err != nil {
		return nil, err
	}

	return map[string]any{opaqueKey: d.text[start:d.pos]}, nil
}

// kind reads "<kind>:".
func (d *phpDecoder) kind(kind byte) error {
	if d.pos >= len(d.text) || d.text[d.pos] != kind {
		return fmt.Errorf("%w: expected %q", ErrSerialize, string(kind))
	}
	d.pos++

	return d.expect(":")
}

// intUntil reads a decimal integer and then the byte sep.
func (d *phpDecoder) intUntil(sep byte) (int, error) {
	start := d.pos
	for d.pos < len(d.text) && d.text[d.pos] != sep {
		d.pos++
	}
	if d.pos >= len(d.text) {
		return 0, fmt.Errorf("%w: a length or count does not end", ErrSerialize)
	}
	raw := d.text[start:d.pos]
	d.pos++

	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%w: %q is not a length or count", ErrSerialize, raw)
	}

	return value, nil
}

func (d *phpDecoder) expect(text string) error {
	if !strings.HasPrefix(d.text[d.pos:], text) {
		return fmt.Errorf("%w: expected %q at byte %d", ErrSerialize, text, d.pos)
	}
	d.pos += len(text)

	return nil
}

func parsePHPFloat(raw string) (float64, error) {
	switch raw {
	case "NAN":
		return math.NaN(), nil
	case "INF":
		return math.Inf(1), nil
	case "-INF":
		return math.Inf(-1), nil
	}

	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: the float %q", ErrSerialize, raw)
	}

	return value, nil
}
