package dbname

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// f13NamePattern is the database name rule of the PHP fixtures: a lowercase
// identifier that starts with a letter or an underscore.
var f13NamePattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

func TestNameCarriesTheCheckoutSuffix(t *testing.T) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root, ok := f13FindRoot(workingDirectory)
	if !ok {
		t.Fatal("the repository root was not found from the package directory")
	}
	if f13Root() != root {
		t.Fatalf("f13Root() = %q, want %q", f13Root(), root)
	}

	name := Name("coolify_m01")
	suffix := f13Suffix(root)
	if name != "coolify_m01_"+suffix {
		t.Fatalf("Name(coolify_m01) = %q, want the checkout suffix %q", name, suffix)
	}
	if !f13NamePattern.MatchString(name) {
		t.Fatalf("database %q does not match the PHP fixture name rule", name)
	}
	if len(suffix) != 2*f13SuffixBytes {
		t.Fatalf("the suffix %q is not %d hex bytes", suffix, f13SuffixBytes)
	}
}

func TestNameSeparatesCheckouts(t *testing.T) {
	first := f13Suffix("/checkouts/coolify-f13")
	second := f13Suffix("/checkouts/coolify-f99")
	if first == second {
		t.Fatalf("two checkouts share the suffix %q", first)
	}
	if f13Suffix("/checkouts/coolify-f13") != first {
		t.Fatal("the suffix of one checkout changed between calls")
	}
}

func TestNameShortensALongBase(t *testing.T) {
	base := strings.Repeat("a", f13MaxIdentifier)
	name := Name(base)
	if len(name) > f13MaxIdentifier {
		t.Fatalf("database %q is %d bytes, over the Postgres limit", name, len(name))
	}
	if !f13NamePattern.MatchString(name) {
		t.Fatalf("database %q does not match the PHP fixture name rule", name)
	}
}

func TestURLReplacesOnlyTheDatabase(t *testing.T) {
	url := URL("postgres://postgres:pg@127.0.0.1:55432/coolify?sslmode=disable")
	if !strings.HasPrefix(url, "postgres://postgres:pg@127.0.0.1:55432/coolify_") {
		t.Fatalf("URL() = %q, want a per-checkout database on the same server", url)
	}
	if !strings.HasSuffix(url, "?sslmode=disable") {
		t.Fatalf("URL() = %q, want the query kept", url)
	}
	if URL("postgres://postgres:pg@127.0.0.1:55432") != "postgres://postgres:pg@127.0.0.1:55432" {
		t.Fatal("a URL without a database changed")
	}
}
