package favicon

import (
	"encoding/json"
	"os"
	"testing"
)

type x05Fixtures struct {
	URLs      []x05URL     `json:"urls"`
	Addresses []x05Address `json:"addresses"`
}

type x05URL struct {
	URL        string  `json:"url"`
	DNSStatus  *string `json:"dns_status"`
	ExpectedIP *string `json:"expected_ip"`
	Favicon    *string `json:"favicon"`
}

type x05Address struct {
	Address string `json:"address"`
	Public  bool   `json:"public"`
}

func x05Load(t *testing.T) x05Fixtures {
	t.Helper()

	data, err := os.ReadFile("testdata/fixtures.json")
	if err != nil {
		t.Fatalf("read fixtures: %v", err)
	}

	var fixtures x05Fixtures
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatalf("decode fixtures: %v", err)
	}

	return fixtures
}

func x05Value(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func TestURLFixturesMatchPHP(t *testing.T) {
	fixtures := x05Load(t)
	if len(fixtures.URLs) == 0 {
		t.Fatal("no favicon fixtures")
	}

	for _, testCase := range fixtures.URLs {
		got := URL(testCase.URL, x05Value(testCase.DNSStatus), x05Value(testCase.ExpectedIP))
		if got != x05Value(testCase.Favicon) {
			t.Errorf("URL(%q, %q, %q) = %q, want %q",
				testCase.URL, x05Value(testCase.DNSStatus), x05Value(testCase.ExpectedIP), got, x05Value(testCase.Favicon))
		}
	}
}

func TestAddressFixturesMatchPHP(t *testing.T) {
	fixtures := x05Load(t)
	if len(fixtures.Addresses) == 0 {
		t.Fatal("no address fixtures")
	}

	for _, testCase := range fixtures.Addresses {
		if got := isPublicAddress(testCase.Address); got != testCase.Public {
			t.Errorf("isPublicAddress(%q) = %t, want %t", testCase.Address, got, testCase.Public)
		}
	}
}
