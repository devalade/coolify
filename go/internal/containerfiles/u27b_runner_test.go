package containerfiles_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"app/internal/containerfiles"
	"app/internal/ssh"
)

// TestU27bSSHRunnerUploadStreamsTheFile proves that the memory of an upload
// does not grow with the file. A fake `ssh` counts the bytes of its stdin; the
// file is 256 MiB (sparse, so the test needs no disk) and the whole run may
// allocate far less than one copy of it. Reading the file into a string would
// allocate it twice.
func TestU27bSSHRunnerUploadStreamsTheFile(t *testing.T) {
	const size = 256 << 20

	dir := t.TempDir()
	countFile := filepath.Join(dir, "count")
	argsFile := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > " + argsFile + "\nwc -c > " + countFile + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatalf("write the fake ssh: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	backup := filepath.Join(dir, "backup.sql")
	if err := os.WriteFile(backup, nil, 0o600); err != nil {
		t.Fatalf("create the backup: %v", err)
	}
	if err := os.Truncate(backup, size); err != nil {
		t.Fatalf("size the backup: %v", err)
	}

	options := ssh.DefaultOptions()
	options.MuxEnabled = false
	options.KnownHostsDir = filepath.Join(dir, "known_hosts")
	options.MaxRetries = 1
	runner := containerfiles.SSHRunner{
		Runner: ssh.NewRunner(options),
		Target: ssh.Target{UUID: "u27b", Host: "192.0.2.1", User: "root", KeyPath: filepath.Join(dir, "key")},
	}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := runner.Upload(context.Background(), backup, "/tmp/database-import-test"); err != nil {
		t.Fatalf("upload: %v", err)
	}
	runtime.ReadMemStats(&after)

	received, err := os.ReadFile(countFile)
	if err != nil {
		t.Fatalf("read the byte count: %v", err)
	}
	if got, _ := strconv.ParseInt(strings.TrimSpace(string(received)), 10, 64); got != size {
		t.Fatalf("the server received %s bytes, want %d", strings.TrimSpace(string(received)), size)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read the ssh arguments: %v", err)
	}
	if !strings.Contains(string(args), "tee '/tmp/database-import-test' > /dev/null") {
		t.Fatalf("the remote command is not tee of the path: %s", args)
	}

	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 16<<20 {
		t.Fatalf("a %d MiB upload allocated %d MiB; it must stream", size>>20, allocated>>20)
	}
}

func TestU27bSSHRunnerUploadReportsAMissingFile(t *testing.T) {
	options := ssh.DefaultOptions()
	options.MuxEnabled = false
	options.KnownHostsDir = t.TempDir()
	runner := containerfiles.SSHRunner{
		Runner: ssh.NewRunner(options),
		Target: ssh.Target{UUID: "u27b", Host: "192.0.2.1", User: "root", KeyPath: "/nonexistent/key"},
	}

	err := runner.Upload(context.Background(), filepath.Join(t.TempDir(), "gone"), "/tmp/x")
	if err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("upload of a missing file: got %v", err)
	}
}

// u27bCancelRemote cancels the context while the file is on its way and, like
// the SSH runner, refuses every later call on a canceled context.
type u27bCancelRemote struct {
	cancel   context.CancelFunc
	accepted []string
}

func (r *u27bCancelRemote) RunLines(ctx context.Context, lines []string, _ containerfiles.RemoteOptions) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	script := strings.Join(lines, "\n")
	r.accepted = append(r.accepted, script)
	if strings.HasPrefix(script, "mktemp") {
		return "/tmp/coolify-upload-AbCdEfGhIj\n", nil
	}

	return "", nil
}

func (r *u27bCancelRemote) RunCommand(context.Context, string, string, containerfiles.RemoteOptions) (string, error) {
	return "", nil
}

func (r *u27bCancelRemote) Upload(context.Context, string, string) error {
	r.cancel()

	return context.Canceled
}

func (r *u27bCancelRemote) Stream(context.Context, []string, func([]byte) error, containerfiles.RemoteOptions) error {
	return nil
}

func TestU27bServiceUploadRemovesTheStagingDirectoryWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	remote := &u27bCancelRemote{cancel: cancel}
	service := &containerfiles.Service{Container: "db", Remote: remote}

	err := service.Upload(ctx, filepath.Join(t.TempDir(), "backup"), "/tmp/backup")

	if err == nil {
		t.Fatal("a canceled upload must fail")
	}
	removed := false
	for _, call := range remote.accepted {
		removed = removed || strings.Contains(call, "rm -rf '/tmp/coolify-upload-AbCdEfGhIj'")
	}
	if !removed {
		t.Fatalf("the staging directory stays on the server: %q", remote.accepted)
	}
}
