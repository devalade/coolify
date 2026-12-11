package servers

import (
	"go/parser"
	"go/token"
	"regexp"
	"testing"
)

// The run ID names the scan files on the server and is checked by
// NewScannerCommands, so it must be 8 to 32 of a-z0-9.
func TestU24RunIDIsLowercaseAndDiffers(t *testing.T) {
	pattern := regexp.MustCompile(`^[a-z0-9]{24}$`)
	seen := map[string]bool{}
	for range 50 {
		id := u24RunID()
		if !pattern.MatchString(id) {
			t.Fatalf("run id %q does not match %s", id, pattern)
		}
		if seen[id] {
			t.Fatalf("run id %q came twice", id)
		}
		seen[id] = true
	}
}

// The ID is not a secret, but it must not come from a seeded generator: the
// file takes it from crypto/rand.
func TestU24ImageScanningDoesNotUseMathRand(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "u24_image_scanning.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range file.Imports {
		if spec.Path.Value == `"math/rand"` || spec.Path.Value == `"math/rand/v2"` {
			t.Fatalf("u24_image_scanning.go imports %s", spec.Path.Value)
		}
	}
}
