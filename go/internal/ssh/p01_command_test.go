package ssh

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func p01TestOptions(t *testing.T) Options {
	t.Helper()

	options := DefaultOptions()
	options.MuxEnabled = false
	options.MuxDir = t.TempDir()
	options.KnownHostsDir = t.TempDir()

	return options
}

func p01TestTarget() Target {
	return Target{
		UUID:    "srv1",
		Host:    "10.0.0.5",
		Port:    22,
		User:    "root",
		KeyPath: "/keys/ssh_key@srv1",
	}
}

func TestP01BatchCommandMatchesThePHPOptions(t *testing.T) {
	runner := NewRunner(p01TestOptions(t))

	command, err := runner.batchCommand(context.Background(), p01TestTarget(), false)
	if err != nil {
		t.Fatalf("batch command: %v", err)
	}

	for _, fragment := range []string{
		"ssh ",
		"-i '/keys/ssh_key@srv1' ",
		"-o StrictHostKeyChecking=no",
		"-o UserKnownHostsFile=/dev/null",
		"-o PasswordAuthentication=no",
		"-o ConnectTimeout=10",
		"-o ServerAliveInterval=20",
		"-F /dev/null",
		"-o IdentitiesOnly=yes",
		"-o ClearAllForwardings=yes",
		"-o RequestTTY=no",
		"-o LogLevel=ERROR",
		"-p '22'",
		"-- 'root'@'10.0.0.5' 'sh -c \"if command -v bash",
	} {
		if !strings.Contains(command, fragment) {
			t.Fatalf("command %q does not contain %q", command, fragment)
		}
	}
	if strings.Contains(command, "ControlMaster") {
		t.Fatalf("a disabled multiplexer must not add a control option: %q", command)
	}
}

func TestP01PinnedHostKeyUsesTheSyncedKnownHostsFile(t *testing.T) {
	options := p01TestOptions(t)
	runner := NewRunner(options)

	target := p01TestTarget()
	target.HostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHUpkUwhNPH+HB5kdmyqHGNcl4mIGP2tpamI0zvbXvru"

	command, err := runner.batchCommand(context.Background(), target, false)
	if err != nil {
		t.Fatalf("batch command: %v", err)
	}
	expectedFile := filepath.Join(options.KnownHostsDir, "known_hosts_srv1_")
	for _, fragment := range []string{
		"-o HostKeyAlias='coolify-srv1'",
		"-o UserKnownHostsFile='" + expectedFile,
		"-o StrictHostKeyChecking=no",
	} {
		if !strings.Contains(command, fragment) {
			t.Fatalf("command %q does not contain %q", command, fragment)
		}
	}

	target.HostKeyCheckEnforced = true
	command, err = runner.batchCommand(context.Background(), target, false)
	if err != nil {
		t.Fatalf("enforced batch command: %v", err)
	}
	if !strings.Contains(command, "-o StrictHostKeyChecking=yes") {
		t.Fatalf("enforce mode must verify the pinned key: %q", command)
	}
}

func TestP01EnforceModeNeedsAPinnedHostKey(t *testing.T) {
	options := p01TestOptions(t)
	options.HostKeyChecking = ModeEnforce
	runner := NewRunner(options)

	_, err := runner.batchCommand(context.Background(), p01TestTarget(), false)
	if !errors.Is(err, ErrHostKeyUnavailable) {
		t.Fatalf("error = %v, want ErrHostKeyUnavailable", err)
	}
}

func TestP01OffModeTrustsEveryHostKey(t *testing.T) {
	options := p01TestOptions(t)
	options.HostKeyChecking = ModeOff
	runner := NewRunner(options)

	target := p01TestTarget()
	target.HostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHUpkUwhNPH+HB5kdmyqHGNcl4mIGP2tpamI0zvbXvru"
	target.HostKeyCheckEnforced = true

	command, err := runner.batchCommand(context.Background(), target, false)
	if err != nil {
		t.Fatalf("batch command: %v", err)
	}
	if !strings.Contains(command, "-o StrictHostKeyChecking=no") || !strings.Contains(command, "-o UserKnownHostsFile=/dev/null") {
		t.Fatalf("off mode must not verify the server: %q", command)
	}
}

func TestP01CloudflareTunnelAndArguments(t *testing.T) {
	runner := NewRunner(p01TestOptions(t))

	target := p01TestTarget()
	target.CloudflareTunnel = true
	target.Port = 0
	target.Host = "2001:db8::1"

	command, err := runner.batchCommand(context.Background(), target, false)
	if err != nil {
		t.Fatalf("batch command: %v", err)
	}
	if !strings.Contains(command, `-o ProxyCommand='cloudflared access ssh --hostname %h'`) {
		t.Fatalf("cloudflare tunnel option is missing: %q", command)
	}
	if !strings.Contains(command, "-p '22'") {
		t.Fatalf("a missing port must default to 22: %q", command)
	}
}

func TestP01RejectsUnsafeAndDisabledTargets(t *testing.T) {
	runner := NewRunner(p01TestOptions(t))

	unsafe := p01TestTarget()
	unsafe.User = "-oProxyCommand=evil"
	if _, err := runner.batchCommand(context.Background(), unsafe, false); err == nil {
		t.Fatal("a user that starts with a dash must be rejected")
	}

	disabled := p01TestTarget()
	disabled.ForceDisabled = true
	if _, err := runner.batchCommand(context.Background(), disabled, false); !errors.Is(err, ErrServerDisabled) {
		t.Fatalf("error = %v, want ErrServerDisabled", err)
	}
}

func TestP01BatchInputEndsWithNewline(t *testing.T) {
	if got := BatchInput("echo one\necho two"); got != "echo one\necho two\n" {
		t.Fatalf("batch input = %q", got)
	}
}

func TestP01ShellQuote(t *testing.T) {
	if got := shellQuote("a'b"); got != `'a'\''b'` {
		t.Fatalf("shell quote = %q", got)
	}
}
