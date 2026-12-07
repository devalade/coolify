package versions_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"app/internal/versions"
)

type versionCase struct {
	A       string `json:"a"`
	B       string `json:"b"`
	Compare int    `json:"compare"`
}

func TestCompareMatchesPHPVersionCompare(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("testdata", "version_compare.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var cases []versionCase
	if err := json.Unmarshal(content, &cases); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	for _, c := range cases {
		got := versions.Compare(c.A, c.B)
		if got != c.Compare {
			t.Fatalf("Compare(%q, %q) = %d, PHP says %d", c.A, c.B, got, c.Compare)
		}
		if got != 0 {
			if reversed := versions.Compare(c.B, c.A); reversed != -got {
				t.Fatalf("Compare(%q, %q) = %d, not the reverse of %d", c.B, c.A, reversed, got)
			}
		}
	}
}

func TestVersionPredicates(t *testing.T) {
	tests := []struct {
		a       string
		b       string
		atLeast bool
		higher  bool
		lower   bool
	}{
		{a: "4.6.0", b: "4.6.0", atLeast: true},
		{a: "4.6.1", b: "4.6.0", atLeast: true, higher: true},
		{a: "4.5.9", b: "4.6.0", lower: true},
	}

	for _, test := range tests {
		if got := versions.AtLeast(test.a, test.b); got != test.atLeast {
			t.Errorf("AtLeast(%q, %q) = %v, want %v", test.a, test.b, got, test.atLeast)
		}
		if got := versions.Higher(test.a, test.b); got != test.higher {
			t.Errorf("Higher(%q, %q) = %v, want %v", test.a, test.b, got, test.higher)
		}
		if got := versions.Lower(test.a, test.b); got != test.lower {
			t.Errorf("Lower(%q, %q) = %v, want %v", test.a, test.b, got, test.lower)
		}
	}
}
