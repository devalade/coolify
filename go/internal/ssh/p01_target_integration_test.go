package ssh_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	ssh "app/internal/ssh"
)

// TestP01AgainstSSHTarget is the P-01 gate: a real connection, a shared
// connection, a streamed batch, a timeout, a large stdin write, and host key
// verification against e2e/ssh-target.sh. It skips when the target is not
// started, so the suite stays runnable without Docker.
func TestP01AgainstSSHTarget(t *testing.T) {
	host := os.Getenv("SSH_TARGET_HOST")
	keyPath := os.Getenv("SSH_TARGET_KEY_FILE")
	if host == "" || keyPath == "" {
		t.Skip("needs an SSH target: eval \"$(go/internal/ssh/testdata/target-env.sh)\"")
	}

	user := envOr("SSH_TARGET_USER", "root")
	port, err := strconv.Atoi(envOr("SSH_TARGET_PORT", "22"))
	if err != nil {
		t.Fatalf("SSH_TARGET_PORT: %v", err)
	}

	options := p01Options(t)
	runner := ssh.NewRunner(options)

	uuid := fmt.Sprintf("p01-%d", time.Now().UnixNano())
	target := ssh.Target{
		UUID:    uuid,
		Host:    host,
		Port:    port,
		User:    user,
		KeyPath: keyPath,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	multiplexed, err := runner.EnsureMultiplexed(ctx, target)
	if err != nil {
		t.Fatalf("ensure multiplexed connection: %v", err)
	}
	if !multiplexed {
		t.Fatal("the shared connection was not established")
	}
	if _, err := os.Stat(filepath.Join(options.MuxDir, "mux_"+uuid)); err != nil {
		t.Fatalf("control socket: %v", err)
	}
	if !runner.ConnectionHealthy(ctx, target) {
		t.Fatal("the shared connection is not healthy")
	}
	defer func() {
		if err := runner.RemoveMux(ctx, target); err != nil {
			t.Errorf("remove the shared connection: %v", err)
		}
	}()

	var (
		linesMutex sync.Mutex
		lines      []string
	)
	result, err := runner.Run(ctx, target, []string{
		`echo "hello p01"`,
		`printf 'one\ntwo\n'`,
	}, ssh.RunOptions{
		OnLine: func(stream ssh.Stream, line string) {
			linesMutex.Lock()
			lines = append(lines, string(stream)+":"+line)
			linesMutex.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("run batch: %v", err)
	}
	if !strings.Contains(result.Stdout, "hello p01") || !strings.Contains(result.Stdout, "one\ntwo") {
		t.Fatalf("stdout = %q", result.Stdout)
	}
	linesMutex.Lock()
	joined := strings.Join(lines, "\n")
	linesMutex.Unlock()
	for _, want := range []string{"stdout:hello p01", "stdout:one", "stdout:two"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("streamed lines %q do not contain %q", joined, want)
		}
	}

	result, err = runner.Run(ctx, target, []string{`echo oops >&2`, `exit 7`}, ssh.RunOptions{})
	if err == nil {
		t.Fatal("a remote failure must be an error")
	}
	var commandError *ssh.CommandError
	if !errors.As(err, &commandError) {
		t.Fatalf("error = %v, want CommandError", err)
	}
	if commandError.ExitCode != 7 || result.ExitCode != 7 {
		t.Fatalf("exit code = %d and %d, want 7", commandError.ExitCode, result.ExitCode)
	}
	if !strings.Contains(commandError.Error(), "oops") {
		t.Fatalf("error message = %q", commandError.Error())
	}

	start := time.Now()
	_, err = runner.Run(ctx, target, []string{"sleep 20"}, ssh.RunOptions{Timeout: time.Second, MaxAttempts: 1})
	var timeoutError *ssh.TimeoutError
	if !errors.As(err, &timeoutError) {
		t.Fatalf("error = %v, want TimeoutError", err)
	}
	if timeoutError.Timeout != time.Second {
		t.Fatalf("timeout = %s, want 1s", timeoutError.Timeout)
	}
	if elapsed := time.Since(start); elapsed > 8*time.Second {
		t.Fatalf("the timeout took %s", elapsed)
	}

	content := strings.Repeat("p01 line that goes through stdin\n", 8000)
	remotePath := "/tmp/p01-" + uuid
	if err := runner.WriteFile(ctx, target, remotePath, content); err != nil {
		t.Fatalf("write a large file: %v", err)
	}
	sum := sha256.Sum256([]byte(content))
	result, err = runner.Run(ctx, target, []string{"sha256sum " + remotePath + " | cut -d' ' -f1"}, ssh.RunOptions{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatalf("read back the large file: %v", err)
	}
	if result.Stdout != hex.EncodeToString(sum[:]) {
		t.Fatalf("remote sha256 = %q, want %q", result.Stdout, hex.EncodeToString(sum[:]))
	}
	if _, err := runner.Run(ctx, target, []string{"rm -f " + remotePath}, ssh.RunOptions{}); err != nil {
		t.Fatalf("remove the test file: %v", err)
	}

	hostKey, err := runner.ScanHostKey(ctx, target)
	if err != nil {
		t.Fatalf("scan the host key: %v", err)
	}
	if !strings.HasPrefix(hostKey, "ssh-") && !strings.HasPrefix(hostKey, "ecdsa-") {
		t.Fatalf("host key = %q", hostKey)
	}

	enforceOptions := options
	enforceOptions.HostKeyChecking = ssh.ModeEnforce
	enforceRunner := ssh.NewRunner(enforceOptions)
	pinned := target
	pinned.UUID = uuid + "-pinned"
	pinned.HostKey = hostKey
	pinned.HostKeyCheckEnforced = true
	defer func() {
		_ = enforceRunner.RemoveMux(ctx, pinned)
	}()
	if _, err := enforceRunner.Run(ctx, pinned, []string{`echo "pinned key"`}, ssh.RunOptions{}); err != nil {
		t.Fatalf("connect with the pinned host key: %v", err)
	}

	wrong := pinned
	wrong.UUID = uuid + "-wrong"
	wrong.HostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHUpkUwhNPH+HB5kdmyqHGNcl4mIGP2tpamI0zvbXvru"
	_, err = enforceRunner.Run(ctx, wrong, []string{"true"}, ssh.RunOptions{MaxAttempts: 1})
	if err == nil {
		t.Fatal("a changed host key must be refused in enforce mode")
	}
	var refused *ssh.CommandError
	if !errors.As(err, &refused) || refused.Stderr != ssh.HostKeyChangedMessage {
		t.Fatalf("error = %v, want the changed host key message", err)
	}
}

func p01Options(t *testing.T) ssh.Options {
	t.Helper()

	// The control socket lives in a short path: a Unix socket name cannot be
	// longer than about 104 bytes, and t.TempDir() is already long on macOS.
	dir, err := os.MkdirTemp("/tmp", "p01-ssh")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	options := ssh.DefaultOptions()
	options.MuxDir = filepath.Join(dir, "mux")
	options.KnownHostsDir = filepath.Join(dir, "known_hosts")
	options.MuxPersistTime = 30 * time.Second
	options.MuxHealthCheckTimeout = 3 * time.Second
	options.MuxEstablishTimeout = 15 * time.Second
	options.ConnectionTimeout = 5 * time.Second
	options.CommandTimeout = 20 * time.Second
	options.MaxRetries = 2
	options.RetryBaseDelay = 200 * time.Millisecond
	options.RetryMaxDelay = time.Second

	return options
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}

	return fallback
}
