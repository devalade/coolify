package database

import "testing"

// TestE10PHPJSONStringKeepsPHPEscaping proves that the default database script
// of a MongoDB start encodes its values exactly as PHP's json_encode with
// JSON_UNESCAPED_SLASHES does. The expected strings come from PHP.
func TestE10PHPJSONStringKeepsPHPEscaping(t *testing.T) {
	cases := []struct {
		value    string
		expected string
	}{
		{"golden", `"golden"`},
		{"a/b", `"a/b"`},
		{`qu"ote`, `"qu\"ote"`},
		{`back\slash`, `"back\\slash"`},
		{"line\nbreak", `"line\nbreak"`},
		{"tab\there", `"tab\there"`},
		{"café", `"caf\u00e9"`},
		{"日本", `"\u65e5\u672c"`},
		{"emoji 😀", `"emoji \ud83d\ude00"`},
		{"ctrl\x01", `"ctrl\u0001"`},
	}

	for _, testCase := range cases {
		if encoded := e10PHPJSONString(testCase.value); encoded != testCase.expected {
			t.Errorf("e10PHPJSONString(%q) = %s, want %s", testCase.value, encoded, testCase.expected)
		}
	}
}
