package containerfiles_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"app/internal/containerfiles"
	"app/internal/ssh"
)

func u10bStreamRunner(t *testing.T, fakeSSH string) (containerfiles.SSHRunner, string) {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fakeSSH), 0o755); err != nil {
		t.Fatalf("write the fake ssh: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	options := ssh.DefaultOptions()
	options.MuxEnabled = false
	options.KnownHostsDir = filepath.Join(dir, "known_hosts")
	options.MaxRetries = 3

	return containerfiles.SSHRunner{
		Runner: ssh.NewRunner(options),
		Target: ssh.Target{UUID: "u10b", Host: "192.0.2.1", User: "root", KeyPath: filepath.Join(dir, "key")},
	}, dir
}

// TestU10bStreamKeepsNoCopyOfTheOutput proves that a download of 256 MiB passes
// through in small blocks: the runner keeps no copy and the whole run allocates
// far less than the file.
func TestU10bStreamKeepsNoCopyOfTheOutput(t *testing.T) {
	const size = 256 << 20

	runner, _ := u10bStreamRunner(t, "#!/bin/sh\nhead -c 268435456 /dev/zero\n")

	var received int64
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err := runner.Stream(context.Background(), []string{"cat -- /big"}, func(chunk []byte) error {
		received += int64(len(chunk))

		return nil
	}, containerfiles.RemoteOptions{})
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if received != size {
		t.Fatalf("received %d bytes, want %d", received, size)
	}
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 16<<20 {
		t.Fatalf("a %d MiB download allocated %d MiB; it must stream", size>>20, allocated>>20)
	}
}

// TestU10bStreamNeverRetries proves that a failure after output has started is
// reported once: a retry would send the start of the file twice.
func TestU10bStreamNeverRetries(t *testing.T) {
	runner, dir := u10bStreamRunner(t, "#!/bin/sh\necho x >> \"$(dirname \"$0\")/calls\"\nprintf partial\necho 'Connection refused' >&2\nexit 255\n")

	var received strings.Builder
	err := runner.Stream(context.Background(), []string{"cat -- /f"}, func(chunk []byte) error {
		received.Write(chunk)

		return nil
	}, containerfiles.RemoteOptions{})

	var failure *ssh.CommandError
	if !errors.As(err, &failure) || failure.ExitCode != 255 {
		t.Fatalf("stream error = %v, want a command error with exit 255", err)
	}
	if received.String() != "partial" {
		t.Fatalf("received %q, want the output of one attempt", received.String())
	}
	calls, readErr := os.ReadFile(filepath.Join(dir, "calls"))
	if readErr != nil || strings.Count(string(calls), "x") != 1 {
		t.Fatalf("ssh ran %q times, want once (%v)", calls, readErr)
	}
}

// TestU10bStreamStopsWhenTheWriterFails proves that a browser that went away
// stops the remote command instead of letting it run to the end.
func TestU10bStreamStopsWhenTheWriterFails(t *testing.T) {
	runner, _ := u10bStreamRunner(t, "#!/bin/sh\nhead -c 1073741824 /dev/zero\n")

	gone := errors.New("the browser went away")
	err := runner.Stream(context.Background(), []string{"cat -- /big"}, func([]byte) error { return gone }, containerfiles.RemoteOptions{})
	if err == nil {
		t.Fatal("stream: want an error when the writer fails")
	}
}
