package phpserialize_test

import (
	"testing"

	"app/internal/phpserialize"
)

func TestParseString(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  string
	}{
		{name: "a base32 secret", value: `s:16:"JBSWY3DPEHPK3PXP";`, want: "JBSWY3DPEHPK3PXP"},
		{name: "a JSON array", value: `s:13:"["a","b","c"]";`, want: `["a","b","c"]`},
		{name: "an empty string", value: `s:0:"";`, want: ""},
		{name: "a value with quotes", value: `s:8:"a"b"c"d;";`, want: `a"b"c"d;`},
		{name: "a plain value", value: "JBSWY3DPEHPK3PXP", want: "JBSWY3DPEHPK3PXP"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got, err := phpserialize.ParseString(test.value)
			if err != nil {
				t.Fatalf("parse %q: %v", test.value, err)
			}
			if got != test.want {
				t.Errorf("parse %q = %q, want %q", test.value, got, test.want)
			}
		})
	}
}

func TestParseStringRejectsATruncatedValue(t *testing.T) {
	for _, value := range []string{`s:16:"JBSW";`, `s:x:"a";`, `s:4:"abc`} {
		if _, err := phpserialize.ParseString(value); err == nil {
			t.Errorf("%q parsed instead of failing", value)
		}
	}
}

func TestStringRoundTrips(t *testing.T) {
	for _, value := range []string{"", "JBSWY3DPEHPK3PXP", `["byCHoIoPih-umu3e7IWWP"]`, `a"b"c`} {
		encoded := phpserialize.String(value)
		decoded, err := phpserialize.ParseString(encoded)
		if err != nil {
			t.Fatalf("parse %q: %v", encoded, err)
		}
		if decoded != value {
			t.Errorf("%q round-tripped to %q", value, decoded)
		}
	}
}
