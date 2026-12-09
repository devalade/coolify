package webauthn

import (
	"encoding/binary"
	"fmt"
	"math"
	"unicode/utf8"
)

// maxCBORDepth stops a nested payload from exhausting the stack.
const maxCBORDepth = 32

// decodeCBOR reads one CBOR item. It supports the major types a WebAuthn
// payload uses: unsigned and negative integers, byte and text strings, arrays,
// maps, tags, and the simple values. Indefinite-length items are refused.
func decodeCBOR(data []byte) (any, []byte, error) {
	return decodeCBORAt(data, 0)
}

func decodeCBORAt(data []byte, depth int) (any, []byte, error) {
	if depth > maxCBORDepth {
		return nil, nil, fmt.Errorf("webauthn: CBOR nests deeper than %d items", maxCBORDepth)
	}
	if len(data) == 0 {
		return nil, nil, fmt.Errorf("webauthn: the CBOR item is empty")
	}

	major := data[0] >> 5
	value, rest, err := cborLength(data[1:], data[0]&0x1f)
	if err != nil {
		return nil, nil, err
	}

	switch major {
	case 0:
		return value, rest, nil
	case 1:
		return -1 - int64(value), rest, nil
	case 2:
		bytes, after, err := cborTake(rest, value)
		if err != nil {
			return nil, nil, err
		}

		return bytes, after, nil
	case 3:
		text, after, err := cborTake(rest, value)
		if err != nil {
			return nil, nil, err
		}
		if !utf8.Valid(text) {
			return nil, nil, fmt.Errorf("webauthn: a CBOR text string is not UTF-8")
		}

		return string(text), after, nil
	case 4:
		if value > 1<<20 {
			return nil, nil, fmt.Errorf("webauthn: a CBOR array claims %d items", value)
		}
		items := make([]any, 0, min(value, 64))
		for range value {
			var item any
			item, rest, err = decodeCBORAt(rest, depth+1)
			if err != nil {
				return nil, nil, err
			}
			items = append(items, item)
		}

		return items, rest, nil
	case 5:
		if value > 1<<20 {
			return nil, nil, fmt.Errorf("webauthn: a CBOR map claims %d pairs", value)
		}
		pairs := make(map[any]any, min(value, 64))
		for range value {
			var key, item any
			key, rest, err = decodeCBORAt(rest, depth+1)
			if err != nil {
				return nil, nil, err
			}
			item, rest, err = decodeCBORAt(rest, depth+1)
			if err != nil {
				return nil, nil, err
			}
			pairs[cborKey(key)] = item
		}

		return pairs, rest, nil
	case 6:
		// A tag changes the meaning of its item, which no part of a WebAuthn
		// ceremony this code reads needs, so the item is returned as it is.
		return decodeCBORAt(rest, depth+1)
	case 7:
		switch value {
		case 20:
			return false, rest, nil
		case 21:
			return true, rest, nil
		case 22, 23:
			return nil, rest, nil
		}
		return nil, nil, fmt.Errorf("webauthn: unsupported CBOR simple value %d", value)
	}

	return nil, nil, fmt.Errorf("webauthn: unsupported CBOR major type %d", major)
}

// cborLength reads the length or value of a CBOR item head.
func cborLength(data []byte, additional byte) (uint64, []byte, error) {
	switch {
	case additional < 24:
		return uint64(additional), data, nil
	case additional == 24:
		if len(data) < 1 {
			return 0, nil, fmt.Errorf("webauthn: truncated CBOR head")
		}

		return uint64(data[0]), data[1:], nil
	case additional == 25:
		if len(data) < 2 {
			return 0, nil, fmt.Errorf("webauthn: truncated CBOR head")
		}

		return uint64(binary.BigEndian.Uint16(data)), data[2:], nil
	case additional == 26:
		if len(data) < 4 {
			return 0, nil, fmt.Errorf("webauthn: truncated CBOR head")
		}

		return uint64(binary.BigEndian.Uint32(data)), data[4:], nil
	case additional == 27:
		if len(data) < 8 {
			return 0, nil, fmt.Errorf("webauthn: truncated CBOR head")
		}

		return binary.BigEndian.Uint64(data), data[8:], nil
	}

	return 0, nil, fmt.Errorf("webauthn: indefinite-length CBOR items are not supported")
}

func cborTake(data []byte, length uint64) ([]byte, []byte, error) {
	if length > uint64(len(data)) {
		return nil, nil, fmt.Errorf("webauthn: truncated CBOR item")
	}

	return data[:length], data[length:], nil
}

// cborKey turns a decoded map key into a comparable Go value.
func cborKey(key any) any {
	switch value := key.(type) {
	case uint64:
		if value <= math.MaxInt64 {
			return int64(value)
		}
	case int64, string:
		return value
	}

	return fmt.Sprintf("%v", key)
}

func cborMap(value any) (map[any]any, error) {
	pairs, ok := value.(map[any]any)
	if !ok {
		return nil, fmt.Errorf("webauthn: the CBOR item is not a map")
	}

	return pairs, nil
}

func cborBytes(value any) ([]byte, error) {
	switch item := value.(type) {
	case []byte:
		return item, nil
	case string:
		return []byte(item), nil
	}

	return nil, fmt.Errorf("webauthn: the CBOR item is not a byte string")
}

func cborText(value any) (string, error) {
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("webauthn: the CBOR item is not a text string")
	}

	return text, nil
}

func cborInt(value any) (int64, error) {
	switch item := value.(type) {
	case int64:
		return item, nil
	case uint64:
		if item <= math.MaxInt64 {
			return int64(item), nil
		}
	}

	return 0, fmt.Errorf("webauthn: the CBOR item is not an integer")
}
