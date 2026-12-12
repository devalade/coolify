package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// streamStderrLimit is how much of the stderr of a streamed command is kept
// for its error message.
const streamStderrLimit = 8 * 1024

// streamKillDelay is how long a killed command may take to close its pipes.
const streamKillDelay = 5 * time.Second

// RunStream runs a batch of command lines and writes their stdout to w as it
// arrives. Unlike Run it keeps no copy of the output and never retries: a file
// of a gigabyte must not sit in memory, and a retry after the first byte would
// send the start of the file twice. The write error of w, such as a browser
// that went away, stops the command.
func (r *Runner) RunStream(ctx context.Context, t Target, commands []string, w io.Writer, opts RunOptions) error {
	if len(commands) == 0 {
		return errors.New("ssh: no commands to run")
	}

	lines := make([]string, len(commands))
	copy(lines, commands)
	if t.IsNonRoot() && !opts.NoSudo {
		lines = SudoLines(lines, t.User)
	}
	command, err := r.batchCommand(ctx, t, opts.DisableMultiplexing)
	if err != nil {
		return err
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = r.options.CommandTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var stderr limitedBuffer
	cmd := exec.CommandContext(runCtx, "sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		// The group holds the ssh child, which would keep the pipes open.
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = streamKillDelay
	cmd.Stdin = strings.NewReader(BatchInput(strings.Join(lines, "\n")))
	cmd.Stdout = w
	cmd.Stderr = &stderr

	waitErr := cmd.Run()
	switch {
	case waitErr == nil:
		return nil
	case errors.Is(runCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		return &TimeoutError{Timeout: timeout}
	case ctx.Err() != nil:
		return &cancellationError{err: ctx.Err()}
	}

	var exitError *exec.ExitError
	if errors.As(waitErr, &exitError) {
		text := strings.TrimSpace(StripHostKeyChangedWarning(strings.TrimSpace(stderr.String())))
		if exitError.ExitCode() == 255 && IsHostKeyMismatch(stderr.String()) {
			return &CommandError{ExitCode: 255, Stderr: HostKeyChangedMessage}
		}

		return &CommandError{ExitCode: exitError.ExitCode(), Stderr: text}
	}

	return fmt.Errorf("stream the command output: %w", waitErr)
}

// limitedBuffer keeps the first streamStderrLimit bytes written to it.
type limitedBuffer struct {
	buffer bytes.Buffer
}

func (b *limitedBuffer) Write(chunk []byte) (int, error) {
	if room := streamStderrLimit - b.buffer.Len(); room > 0 {
		b.buffer.Write(chunk[:min(len(chunk), room)])
	}

	return len(chunk), nil
}

func (b *limitedBuffer) String() string { return b.buffer.String() }
