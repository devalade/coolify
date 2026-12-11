package database_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/internal/database"
)

const u27bOperation = "11111111-1111-4111-8111-111111111111"

// u27bTransport fails every call on a canceled context, as the SSH runner
// does, and records the calls that it accepted.
type u27bTransport struct {
	copyFails func(cancel context.CancelFunc) error
	runFails  bool
	cancel    context.CancelFunc
	accepted  []string
	refused   []string
}

func (t *u27bTransport) Run(ctx context.Context, lines []string) (string, error) {
	script := strings.Join(lines, "\n")
	if ctx.Err() != nil {
		t.refused = append(t.refused, script)

		return "", ctx.Err()
	}
	t.accepted = append(t.accepted, script)
	if t.runFails && strings.Contains(script, "base64 -d") {
		t.cancel()

		return "", context.Canceled
	}

	return "", nil
}

func (t *u27bTransport) Copy(context.Context, string, string) error {
	if t.copyFails == nil {
		return nil
	}

	return t.copyFails(t.cancel)
}

func u27bUploadFixture(t *testing.T) (database.ImportResource, database.ImportOptions) {
	t.Helper()
	backup := filepath.Join(t.TempDir(), "backup.sql")
	if err := os.WriteFile(backup, []byte("CREATE TABLE t (id int);\n"), 0o600); err != nil {
		t.Fatalf("write the backup: %v", err)
	}

	return database.ImportResource{
			Type:      "standalone-postgresql",
			UUID:      "goldenpostgres0000000001",
			Status:    "running:healthy",
			Container: "goldenpostgres0000000001",
			Server:    database.Server{IP: "10.0.0.1", User: "root", IsFunctional: true},
			Network:   "coolify",
			ServerID:  1,
		}, database.ImportOptions{
			OperationID: u27bOperation,
			UploadPath:  backup,
			HelperImage: "ghcr.io/coollabsio/coolify-helper:test",
		}
}

func u27bRemovesTheServerFile(calls []string) bool {
	for _, call := range calls {
		if strings.Contains(call, "rm -f '/tmp/database-import-"+u27bOperation+"'") {
			return true
		}
	}

	return false
}

// A copy that is canceled half way leaves a partial file in /tmp of the server.
func TestU27bImportRemovesThePartialFileOfACanceledCopy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	transport := &u27bTransport{cancel: cancel, copyFails: func(cancel context.CancelFunc) error {
		cancel()

		return context.Canceled
	}}
	resource, options := u27bUploadFixture(t)

	_, err := database.ImportDatabase(ctx, transport, resource, database.ImportSource{Type: "upload"}, options)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled copy: got %v", err)
	}
	if !u27bRemovesTheServerFile(transport.accepted) {
		t.Fatalf("the partial file stays on the server; accepted %q, refused %q", transport.accepted, transport.refused)
	}
	if len(transport.refused) != 0 {
		t.Fatalf("the cleanup ran on the canceled context: %q", transport.refused)
	}
}

// Any other failure of the copy removes the partial file too.
func TestU27bImportRemovesThePartialFileOfAFailedCopy(t *testing.T) {
	transport := &u27bTransport{copyFails: func(context.CancelFunc) error { return errors.New("broken pipe") }}
	resource, options := u27bUploadFixture(t)

	_, err := database.ImportDatabase(context.Background(), transport, resource, database.ImportSource{Type: "upload"}, options)

	if err == nil || !strings.Contains(err.Error(), "broken pipe") {
		t.Fatalf("a failed copy: got %v", err)
	}
	if !u27bRemovesTheServerFile(transport.accepted) {
		t.Fatalf("the partial file stays on the server: %q", transport.accepted)
	}
}

// A restore that is canceled after the copy still removes the staged file,
// stops the restore and removes the files in the container.
func TestU27bImportCleansUpAfterACanceledRestore(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	transport := &u27bTransport{cancel: cancel, runFails: true}
	resource, options := u27bUploadFixture(t)

	_, err := database.ImportDatabase(ctx, transport, resource, database.ImportSource{Type: "upload"}, options)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled restore: got %v", err)
	}
	if !u27bRemovesTheServerFile(transport.accepted) {
		t.Fatalf("the staged file stays on the server; accepted %q, refused %q", transport.accepted, transport.refused)
	}
	cleanup := transport.accepted[len(transport.accepted)-1]
	if !strings.Contains(cleanup, "kill") {
		t.Fatalf("the cleanup after a cancellation must also stop the restore: %q", cleanup)
	}
}
