package ssh

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The terminal server (docker/coolify-terminal/terminal-utils.js) reads the
// command with these two patterns. The output of TerminalCommand must match
// both, or the server refuses the session.
var (
	u16SSHArgs   = regexp.MustCompile(`ssh (.+?) '[^']+' << `)
	u16Heredoc   = regexp.MustCompile(`<< (\S+)`)
	u16HostMatch = regexp.MustCompile(`-- 'root'@'10\.0\.0\.5' `)
)

func TestU16TerminalCommandHasTheShapeTheTerminalServerParses(t *testing.T) {
	runner := NewRunner(p01TestOptions(t))

	command, err := runner.TerminalCommand(context.Background(), p01TestTarget(), "docker exec -it 'web' sh", 0)
	if err != nil {
		t.Fatalf("terminal command: %v", err)
	}

	if !u16SSHArgs.MatchString(command) {
		t.Fatalf("the ssh arguments cannot be parsed: %q", command)
	}
	if !u16HostMatch.MatchString(command) {
		t.Fatalf("the target host is not in the command: %q", command)
	}
	lines := strings.Split(command, "\n")
	if len(lines) != 3 {
		t.Fatalf("expected the ssh line, the command and the delimiter, got %d lines: %q", len(lines), command)
	}
	match := u16Heredoc.FindStringSubmatch(lines[0])
	if match == nil || !strings.HasPrefix(match[1], `\COOLIFY`) {
		t.Fatalf("the heredoc is not quoted: %q", lines[0])
	}
	if lines[1] != "docker exec -it 'web' sh" || lines[2] != strings.TrimPrefix(match[1], `\`) {
		t.Fatalf("the body or the end marker is wrong: %q", lines)
	}
	if strings.Contains(command, "ControlMaster") || strings.Contains(command, "ControlPath") {
		t.Fatalf("building the command must not multiplex: %q", command)
	}
	if strings.HasPrefix(command, "timeout ") {
		t.Fatalf("a zero timeout must not wrap the command: %q", command)
	}
}

func TestU16TerminalCommandNeverLetsTheBodyCloseItsHeredoc(t *testing.T) {
	runner := NewRunner(p01TestOptions(t))

	// A body that holds a line which looks like an end marker still gets its own marker.
	body := "echo hi\nCOOLIFY\nid"
	command, err := runner.TerminalCommand(context.Background(), p01TestTarget(), body, 0)
	if err != nil {
		t.Fatalf("terminal command: %v", err)
	}
	lines := strings.Split(command, "\n")
	marker := lines[len(lines)-1]
	if strings.Contains(body, marker) || !strings.HasPrefix(marker, "COOLIFY") || len(marker) < 20 {
		t.Fatalf("the end marker %q can occur in the body", marker)
	}
}

func TestU16TerminalCommandAppliesTheCommandTimeout(t *testing.T) {
	runner := NewRunner(p01TestOptions(t))

	command, err := runner.TerminalCommand(context.Background(), p01TestTarget(), "sh", 90*time.Second)
	if err != nil {
		t.Fatalf("terminal command: %v", err)
	}
	if !strings.HasPrefix(command, "timeout 90 ssh ") {
		t.Fatalf("the timeout is missing: %q", command)
	}
}
