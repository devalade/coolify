// Package dbname names the databases the test suites create, so that two
// checkouts on one Postgres never drop or recreate each other's database.
//
// Before task F-13 every suite used a fixed name such as coolify_m01. A second
// checkout running go test ./... dropped and recreated that same database while
// the first checkout was using it, so a test failed with "database already
// exists" or "connection to server was lost". Name appends a suffix derived
// from the checkout path: one checkout keeps one name across runs, and two
// checkouts never share one.
package dbname

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// f13MaxIdentifier is the longest Postgres identifier, in bytes.
	f13MaxIdentifier = 63
	// f13SuffixBytes is the length of the checkout hash, in bytes.
	f13SuffixBytes = 6
)

// Name returns base with a suffix derived from this checkout, for example
// coolify_m01_3f2a9c1b4d5e. When the checkout cannot be found it returns base
// unchanged, so a test still runs with the shared name.
func Name(base string) string {
	suffix := f13Suffix(f13Root())
	if suffix == "" {
		return base
	}
	if len(base)+1+len(suffix) > f13MaxIdentifier {
		base = base[:f13MaxIdentifier-1-len(suffix)]
	}

	return base + "_" + suffix
}

// URL returns databaseURL with its database name replaced by Name. A URL
// without a database, or one that cannot be parsed, is returned unchanged.
func URL(databaseURL string) string {
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		return databaseURL
	}
	name := strings.TrimPrefix(parsed.Path, "/")
	if name == "" {
		return databaseURL
	}
	parsed.Path = "/" + Name(name)

	return parsed.String()
}

// f13Root returns the repository root: the directory that holds
// tests/Fixtures/schema/pgsql-schema.sql. Tests run with their package
// directory as the working directory, so the walk starts there; the source
// location is the fallback.
func f13Root() string {
	if workingDirectory, err := os.Getwd(); err == nil {
		if root, ok := f13FindRoot(workingDirectory); ok {
			return root
		}
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		if root, ok := f13FindRoot(filepath.Dir(file)); ok {
			return root
		}
	}

	return ""
}

func f13FindRoot(start string) (string, bool) {
	for candidate := start; ; candidate = filepath.Dir(candidate) {
		if _, err := os.Stat(filepath.Join(candidate, "tests", "Fixtures", "schema", "pgsql-schema.sql")); err == nil {
			return candidate, true
		}
		if candidate == filepath.Dir(candidate) {
			return "", false
		}
	}
}

func f13Suffix(root string) string {
	if root == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(root))

	return hex.EncodeToString(sum[:f13SuffixBytes])
}
