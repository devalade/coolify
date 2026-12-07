package golden_test

import (
	"path/filepath"
	"testing"

	"app/tests/golden"
)

// TestDocumentWithoutCallsOrFilesIsAnEmptySequence pins the PHP behavior of an empty array:
// the dumped document keeps `[]`, it does not become `{}`.
func TestDocumentWithoutCallsOrFilesIsAnEmptySequence(t *testing.T) {
	dumped, err := golden.Dump(golden.Document{Operation: "x"}.Value())
	if err != nil {
		t.Fatal(err)
	}
	want := "operation: x\ncalls: []\nfiles: []\nhttp: []\nerror: null\n"
	if dumped != want {
		t.Fatalf("document:\nwant %q\ngot  %q", want, dumped)
	}
}

// TestLoadMergesAVariantByKey proves the merge rule the fixtures depend on: maps merge by key,
// other values replace.
func TestLoadMergesAVariantByKey(t *testing.T) {
	directory, err := golden.FixtureDir("databases")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "postgresql.yaml")

	base, err := golden.Load(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if user := base.Server.String("user"); user != "root" {
		t.Fatalf("base server user: want root, got %q", user)
	}
	if base.Database.Bool("enable_ssl") {
		t.Fatal("the base fixture must not enable ssl")
	}

	nonRoot, err := golden.Load(path, "non-root")
	if err != nil {
		t.Fatal(err)
	}
	if user := nonRoot.Server.String("user"); user != "ubuntu" {
		t.Fatalf("non-root variant: want ubuntu, got %q", user)
	}
	if name := nonRoot.Database.String("name"); name != "golden-postgres" {
		t.Fatalf("the variant dropped a base key: %q", name)
	}

	ssl, err := golden.Load(path, "ssl")
	if err != nil {
		t.Fatal(err)
	}
	if !ssl.Database.Bool("enable_ssl") {
		t.Fatal("the ssl variant must enable ssl")
	}
	if user := ssl.Server.String("user"); user != "root" {
		t.Fatalf("the ssl variant changed an unrelated key: %q", user)
	}
	if len(ssl.ServerReplies) != 2 {
		t.Fatalf("the ssl variant: want 2 scripted replies, got %d", len(ssl.ServerReplies))
	}

	if _, err := golden.Load(path, "unknown"); err == nil {
		t.Fatal("an unknown variant must fail")
	}
}
