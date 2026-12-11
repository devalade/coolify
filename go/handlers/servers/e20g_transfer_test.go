package servers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/models"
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

// TestE20fAfterClaimQueuesTheValidationAndStartsTheChecklist is the gate of the E-20f import fix: the claim alone left the
// server without the facts of the host and without the finish checklist that PHP starts.
func TestE20fAfterClaimQueuesTheValidationAndStartsTheChecklist(t *testing.T) {
	var calls []string
	previousQueue, previousChecklist := e20fQueueValidation, e20fFinishChecklist
	e20fQueueValidation = func(_ context.Context, server *models.Server) error {
		calls = append(calls, "validate "+server.UUID)

		return nil
	}
	e20fFinishChecklist = func(_ context.Context, serverID int64) {
		calls = append(calls, "checklist")
		_ = serverID
	}
	t.Cleanup(func() { e20fQueueValidation, e20fFinishChecklist = previousQueue, previousChecklist })

	if err := e20fAfterClaim(context.Background(), &models.Server{ID: 3, UUID: "e20f-server"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "validate e20f-server,checklist" {
		t.Fatalf("calls = %v", calls)
	}

	calls = nil
	e20fQueueValidation = func(context.Context, *models.Server) error { return errors.New("queue down") }
	if err := e20fAfterClaim(context.Background(), &models.Server{ID: 3, UUID: "e20f-server"}); err == nil || len(calls) != 0 {
		t.Fatalf("a failed validation dispatch must fail the claim before the checklist: err = %v, calls = %v", err, calls)
	}
}

func TestE20fSplitAllowlistSeparatesHostNamesFromAddresses(t *testing.T) {
	hosts, addresses := e20gSplitAllowlist([]string{"coolify-minio", "10.221.1.0/24", "192.168.1.5", "db.internal"})
	if strings.Join(hosts, ",") != "coolify-minio,db.internal" {
		t.Fatalf("hosts = %v", hosts)
	}
	if strings.Join(addresses, ",") != "10.221.1.0/24,192.168.1.5" {
		t.Fatalf("addresses = %v", addresses)
	}
}
