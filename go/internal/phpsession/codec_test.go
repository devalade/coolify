package phpsession

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCodecRoundTripsTheValuesASessionHolds(t *testing.T) {
	values := map[string]any{
		"string":  `quotes " and a newline` + "\n",
		"unicode": "caf\u00e9 \u2603",
		"int":     int64(7),
		"float":   1.5,
		"true":    true,
		"false":   false,
		"null":    nil,
		"list":    []any{"one", int64(2), map[string]any{"deep": true}},
		"map":     map[string]any{"b": []any{}, "a": "x"},
	}

	encoded, err := encodePHP(values)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	decoded, err := decodePHP(encoded)
	if err != nil {
		t.Fatalf("decode %q: %v", encoded, err)
	}

	if !reflect.DeepEqual(decoded, values) {
		t.Fatalf("the round trip gave %#v, want %#v", decoded, values)
	}
}

// The PHP session can hold an object, such as a flashed ViewErrorBag, and a
// binary string. The codec keeps those bytes so PHP reads the same value back.
func TestCodecKeepsPHPObjectsOpaque(t *testing.T) {
	const stored = `a:1:{s:6:"errors";O:31:"Illuminate\Support\ViewErrorBag":1:{s:4:"bags";a:0:{}}}`

	decoded, err := decodePHP(stored)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	object := decoded.(map[string]any)["errors"].(map[string]any)
	if object[opaqueKey] != `O:31:"Illuminate\Support\ViewErrorBag":1:{s:4:"bags";a:0:{}}` {
		t.Fatalf("the object is kept as %v", object)
	}

	encoded, err := encodePHP(decoded)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if encoded != stored {
		t.Fatalf("the object came back as %q, want %q", encoded, stored)
	}
}

func TestCodecReadsAListAndAMapApart(t *testing.T) {
	list, err := decodePHP(`a:2:{i:0;s:1:"a";i:1;s:1:"b";}`)
	if err != nil || !reflect.DeepEqual(list, []any{"a", "b"}) {
		t.Fatalf("the list decoded as %#v, %v", list, err)
	}

	mapping, err := decodePHP(`a:1:{s:1:"k";s:1:"v";}`)
	if err != nil || !reflect.DeepEqual(mapping, map[string]any{"k": "v"}) {
		t.Fatalf("the map decoded as %#v, %v", mapping, err)
	}
}

// A session JSON number must stay an integer when PHP reads it back, or a user
// ID arrives as 42.0.
func TestCodecWritesJSONNumbersAsPHPIntegers(t *testing.T) {
	encoded, err := encodePHP(map[string]any{"id": json.Number("42")})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if encoded != `a:1:{s:2:"id";i:42;}` {
		t.Fatalf("the number was written as %q", encoded)
	}
}

func TestCodecRefusesWhatItCannotRead(t *testing.T) {
	for _, stored := range []string{"", `a:1:{`, `R:1;`, `x`} {
		if _, err := decodePHP(stored); err == nil {
			t.Fatalf("the codec read %q", stored)
		}
	}
}
