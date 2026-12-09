package backup

import (
	"context"
	"fmt"
	"strings"
	"time"

	"app/internal/ssh"
)

// E18SSHTransport is the production transport of the backup engine. Every
// backup command runs without SSH multiplexing, as the PHP job disables it,
// and it runs once: a replayed dump would write into the same file.
type E18SSHTransport struct {
	Runner  *ssh.Runner
	Target  ssh.Target
	Timeout time.Duration
}

// Run runs the lines as one batch on the server of the target.
func (t E18SSHTransport) Run(ctx context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	result, err := t.Runner.Run(ctx, t.Target, lines, ssh.RunOptions{
		Timeout:             t.Timeout,
		DisableMultiplexing: true,
		MaxAttempts:         1,
	})
	if err != nil {
		message := strings.TrimSpace(result.Stderr)
		if message == "" {
			message = err.Error()
		}

		return result.Stdout, fmt.Errorf("run the backup commands on %s: %s", t.Target.Host, message)
	}

	return result.Stdout, nil
}

// RunWithInput runs one remote command and writes input on its stdin, for the
// storage credentials that must not appear in the arguments of a process.
func (t E18SSHTransport) RunWithInput(ctx context.Context, lines []string, input string) (string, error) {
	if len(lines) != 1 {
		return "", fmt.Errorf("run a stdin command: %d lines, want one", len(lines))
	}
	result, err := t.Runner.RunCommand(ctx, t.Target, lines[0], input, ssh.RunOptions{
		Timeout:             t.Timeout,
		DisableMultiplexing: true,
		MaxAttempts:         1,
	})
	if err != nil {
		message := strings.TrimSpace(result.Stderr)
		if message == "" {
			message = err.Error()
		}

		return result.Stdout, fmt.Errorf("run the backup stdin command on %s: %s", t.Target.Host, message)
	}

	return result.Stdout, nil
}
