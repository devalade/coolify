package terminalui

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestU16ConcurrentKeyWritesForOneKeyAllSucceed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keys", "ssh_key@u16")
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nfake\n-----END OPENSSH PRIVATE KEY-----"

	var wait sync.WaitGroup
	errs := make(chan error, 32)
	for range 32 {
		wait.Go(func() { errs <- u16WriteKeyFile(path, key) })
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("a concurrent write failed: %v", err)
		}
	}

	got, err := os.ReadFile(path)
	if err != nil || string(got) != key {
		t.Fatalf("key file = %q, %v", got, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode().Perm())
	}
	if info, _ := os.Stat(filepath.Dir(path)); info.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temp files were left behind: %v", entries)
	}
}
