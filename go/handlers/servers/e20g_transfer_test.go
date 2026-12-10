package servers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestE20gImportOptionsWireTheClaimAndTheIconStorage is the gate of the third
// and fourth E-20g fixes: the import handler passed neither option, so the
// source instance saw "claimed": false and a project icon never moved.
func TestE20gImportOptionsWireTheClaimAndTheIconStorage(t *testing.T) {
	options := e20gImportOptions(context.Background(), 7, map[string]any{
		"dry_run":        false,
		"preserve_uuids": true,
	}, "https://coolify.test", "4.0.0")

	if options.Claim == nil {
		t.Fatal("the import options pass no claim, so the import never answers claimed: true")
	}
	if options.StoreProjectIcon == nil {
		t.Fatal("the import options pass no icon storage, so a project icon is lost")
	}
	if options.TeamID != 7 || options.InstanceURL != "https://coolify.test" || options.InstanceVersion != "4.0.0" {
		t.Fatalf("the import options lost a field: %+v", options)
	}
	if !options.PreserveUUIDs || !options.AdoptMode || options.DryRun {
		t.Fatalf("the import flags are wrong: %+v", options)
	}
}

// TestE20gStoreProjectIconWritesTheJPEGOfTheProject proves the storage writes
// the path that the project row keeps.
func TestE20gStoreProjectIconWritesTheJPEGOfTheProject(t *testing.T) {
	root := t.TempDir()

	path, storageType, err := e20gWriteProjectIcon(root, "e20gproject", []byte("jpeg-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	if path != "project-icons/e20gproject/icon.jpg" || storageType != "local" {
		t.Fatalf("path = %q, storage type = %q", path, storageType)
	}
	contents, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("read the stored icon: %v", err)
	}
	if string(contents) != "jpeg-bytes" {
		t.Fatalf("stored icon = %q", contents)
	}
}

// TestE20gStoreProjectIconRefusesAUUIDThatLeavesItsDirectory proves the UUID
// stays a single path segment.
func TestE20gStoreProjectIconRefusesAUUIDThatLeavesItsDirectory(t *testing.T) {
	_, _, err := e20gWriteProjectIcon(t.TempDir(), "../../etc", []byte("jpeg-bytes"))
	if err == nil || !strings.Contains(err.Error(), "UUID") {
		t.Fatalf("a path UUID was accepted: %v", err)
	}
}
