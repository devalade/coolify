package hash

import (
	"encoding/json"
	"os"
	"testing"
)

type phpFixture struct {
	GeneratedBy string    `json:"generated_by"`
	PHPVersion  string    `json:"php_version"`
	Cases       []phpCase `json:"cases"`
}

type phpCase struct {
	Name      string `json:"name"`
	Password  string `json:"password"`
	Hash      string `json:"hash"`
	PHPVerify bool   `json:"php_verify"`
}

func TestVerifyMatchesPHP(t *testing.T) {
	raw, err := os.ReadFile("testdata/hashes.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var fixture phpFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	if len(fixture.Cases) == 0 {
		t.Fatal("fixture has no cases")
	}

	verified := 0
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if got := Verify(c.Password, c.Hash); got != c.PHPVerify {
				t.Errorf("Verify(%q, %q) = %t, PHP password_verify() = %t", c.Password, c.Hash, got, c.PHPVerify)
			}
		})

		if c.PHPVerify {
			verified++
		}
	}

	if verified < 5 {
		t.Fatalf("fixture has %d passing cases, want at least 5", verified)
	}
}

func TestVerifyRejectsNULByte(t *testing.T) {
	// password_hash('abc', PASSWORD_BCRYPT, ['cost' => 4]) from PHP 8.4.
	const abc = "$2y$04$wneny.zYNqFX3WMwTU8YpuKky6gdIeEm/tRkzJnqFgwDiTiZw/j9u"

	if !Verify("abc", abc) {
		t.Fatal("Verify(\"abc\") = false, want true")
	}

	if Verify("abc\x00def", abc) {
		t.Fatal("Verify accepted a NUL byte, which would match a prefix of the password")
	}
}

func TestCost(t *testing.T) {
	// password_hash('correct horse battery staple', PASSWORD_BCRYPT, ['cost' => 12]) from PHP 8.4.
	const hash12 = "$2y$12$d.xddOD0OzA23/9MasrZne0sRdi6TIu6VxDH2UyePkCCjcAb0WSbe"

	cost, err := Cost(hash12)
	if err != nil {
		t.Fatalf("Cost: %v", err)
	}

	if cost != 12 {
		t.Fatalf("Cost = %d, want 12", cost)
	}

	if _, err := Cost("$2a$12$d.xddOD0OzA23/9MasrZne0sRdi6TIu6VxDH2UyePkCCjcAb0WSbe"); err != nil {
		t.Fatalf("Cost($2a$ hash): %v", err)
	}

	if _, err := Cost("$2Y$12$d.xddOD0OzA23/9MasrZne0sRdi6TIu6VxDH2UyePkCCjcAb0WSbe"); err == nil {
		t.Fatal("Cost accepted an uppercase prefix, want an error")
	}
}

func TestNeedsRehash(t *testing.T) {
	const hash12 = "$2y$12$d.xddOD0OzA23/9MasrZne0sRdi6TIu6VxDH2UyePkCCjcAb0WSbe"

	if NeedsRehash(hash12, 12) {
		t.Error("NeedsRehash($2y$ hash at the configured cost) = true, want false")
	}

	if !NeedsRehash(hash12, 10) {
		t.Error("NeedsRehash($2y$ hash at another cost) = false, want true")
	}

	if !NeedsRehash("$2a$12$d.xddOD0OzA23/9MasrZne0sRdi6TIu6VxDH2UyePkCCjcAb0WSbe", 12) {
		t.Error("NeedsRehash($2a$ hash) = false, want true")
	}

	if !NeedsRehash("not-a-hash", 12) {
		t.Error("NeedsRehash(not a hash) = false, want true")
	}
}
