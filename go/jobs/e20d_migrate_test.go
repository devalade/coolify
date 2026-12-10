package jobs

import (
	"testing"
	"time"

	"app/internal/servertransfer"
)

// TestE20dMigrateJobOptions proves that a transfer job gets the one attempt,
// the high queue, and the timeout of the PHP job.
func TestE20dMigrateJobOptions(t *testing.T) {
	options := MigrateServerToInstance{}.JobOptions()
	if options.Queue != "go-high" {
		t.Fatalf("queue = %q, want go-high", options.Queue)
	}
	if options.Tries != 1 {
		t.Fatalf("tries = %d, want 1", options.Tries)
	}
	if options.Timeout != servertransfer.MigrationTimeoutSeconds*time.Second {
		t.Fatalf("timeout = %s, want %s", options.Timeout, servertransfer.MigrationTimeoutSeconds*time.Second)
	}
}
