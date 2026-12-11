package ssh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"time"
)

// Stream is one of the two output streams of a command.
type Stream string

const (
	StreamStdout Stream = "stdout"
	StreamStderr Stream = "stderr"
)

// Result is the completed output of a command. Stdout and Stderr are trimmed
// and valid UTF-8, like sanitize_utf8_text() and trim() in the PHP helper.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// RunOptions change one run. The zero value applies sudo on a non-root server,
// uses the configured command timeout, and follows the retry policy.
type RunOptions struct {
	Timeout             time.Duration
	DisableMultiplexing bool
	NoSudo              bool
	MaxAttempts         int
	OnOutput            func(stream Stream, chunk []byte)
	OnLine              func(stream Stream, line string)
}

// Run runs a batch of command lines. The lines are joined and sent to the
// remote shell on stdin, so their secrets never appear in a command line on the
// Coolify host and their size is not limited to 128 KiB.
func (r *Runner) Run(ctx context.Context, t Target, commands []string, opts RunOptions) (Result, error) {
	if len(commands) == 0 {
		return Result{}, errors.New("ssh: no commands to run")
	}

	lines := make([]string, len(commands))
	copy(lines, commands)
	if t.IsNonRoot() && !opts.NoSudo {
		lines = SudoLines(lines, t.User)
	}
	script := strings.Join(lines, "\n")

	return r.runWithRetry(ctx, opts, func() (Result, error) {
		command, err := r.batchCommand(ctx, t, opts.DisableMultiplexing)
		if err != nil {
			return Result{}, err
		}

		return r.runOnce(ctx, t, command, strings.NewReader(BatchInput(script)), opts)
	})
}

// RunCommand runs one short remote command and passes input on stdin. The
// command is not split or prefixed with sudo; add `sudo` yourself for a
// non-root server.
func (r *Runner) RunCommand(ctx context.Context, t Target, remoteCommand, input string, opts RunOptions) (Result, error) {
	if strings.TrimSpace(remoteCommand) == "" {
		return Result{}, errors.New("ssh: the remote command is empty")
	}

	return r.runWithRetry(ctx, opts, func() (Result, error) {
		command, err := r.stdinCommand(ctx, t, remoteCommand, opts.DisableMultiplexing)
		if err != nil {
			return Result{}, err
		}

		return r.runOnce(ctx, t, command, strings.NewReader(input), opts)
	})
}

// RunCommandReader is RunCommand for input that is too large to hold in
// memory: open is called for every attempt and the reader that it returns is
// copied to stdin in small blocks, then closed. A retry after a lost
// connection opens the input again, so the remote command always sees the
// whole input from the start.
func (r *Runner) RunCommandReader(ctx context.Context, t Target, remoteCommand string, open func() (io.ReadCloser, error), opts RunOptions) (Result, error) {
	if strings.TrimSpace(remoteCommand) == "" {
		return Result{}, errors.New("ssh: the remote command is empty")
	}

	return r.runWithRetry(ctx, opts, func() (Result, error) {
		command, err := r.stdinCommand(ctx, t, remoteCommand, opts.DisableMultiplexing)
		if err != nil {
			return Result{}, err
		}
		input, err := open()
		if err != nil {
			return Result{}, fmt.Errorf("ssh: open the input of the remote command: %w", err)
		}
		defer input.Close()

		return r.runOnce(ctx, t, command, input, opts)
	})
}

// WriteFile writes content to a file on a server through SSH stdin, so the
// content never becomes part of a command line and is not limited by the 128
// KiB per-argument limit of Linux. A non-root SSH user writes with `sudo tee`
// because Coolify directories such as /data/coolify are root-only.
func (r *Runner) WriteFile(ctx context.Context, t Target, path, content string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("ssh: the remote file path is empty")
	}

	command := "tee " + shellQuote(path) + " > /dev/null"
	if t.IsNonRoot() {
		command = "sudo " + command
	}
	_, err := r.RunCommand(ctx, t, command, content, RunOptions{})

	return err
}

func (r *Runner) runOnce(ctx context.Context, t Target, command string, input io.Reader, opts RunOptions) (Result, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = r.options.CommandTimeout
	}

	stdout := newLineWriter(StreamStdout, opts)
	stderr := newLineWriter(StreamStderr, opts)

	raw := runLocal(ctx, command, input, timeout, stdout, stderr)
	stdout.Close()
	stderr.Close()

	result := Result{
		Stdout:   sanitizeTrim(raw.Stdout),
		Stderr:   sanitizeTrim(raw.Stderr),
		ExitCode: raw.ExitCode,
	}

	if raw.StartErr != nil {
		return result, fmt.Errorf("start ssh: %w", raw.StartErr)
	}
	if raw.TimedOut {
		result.ExitCode = (&TimeoutError{Timeout: timeout}).Code()

		return result, &TimeoutError{Timeout: timeout}
	}
	if raw.Canceled {
		ctxErr := ctx.Err()
		if ctxErr == nil {
			ctxErr = context.Canceled
		}

		return result, &cancellationError{err: ctxErr}
	}
	if raw.ExitCode == 0 {
		return result, nil
	}

	stderrText := strings.TrimSpace(StripHostKeyChangedWarning(strings.TrimSpace(raw.Stderr)))
	if raw.ExitCode == 255 && IsHostKeyMismatch(raw.Stderr) {
		return result, &CommandError{ExitCode: raw.ExitCode, Stderr: HostKeyChangedMessage}
	}

	return result, &CommandError{ExitCode: raw.ExitCode, Stderr: stderrText}
}

// runWithRetry applies the SSH retry policy of SshRetryable: only a failure of
// the connection is retried, because the remote command may not have run. A
// command that already ran keeps its exit code and result.
func (r *Runner) runWithRetry(ctx context.Context, opts RunOptions, attempt func() (Result, error)) (Result, error) {
	limit := opts.MaxAttempts
	if limit <= 0 {
		limit = r.options.MaxRetries
	}

	var (
		result  Result
		lastErr error
	)
	for try := 0; ; try++ {
		result, lastErr = attempt()
		if lastErr == nil {
			return result, nil
		}
		if ctx.Err() != nil {
			return result, ctx.Err()
		}

		attemptLimit := limit
		if isHandshakeError(lastErr) {
			attemptLimit = max(attemptLimit, r.options.HandshakeMaxRetries)
		}
		if !isRetryable(lastErr) || try >= attemptLimit-1 {
			return result, lastErr
		}

		delay := r.retryDelay(try)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return result, ctx.Err()
		}
	}
}

// retryDelay is the exponential backoff of the PHP helper.
func (r *Runner) retryDelay(attempt int) time.Duration {
	delay := time.Duration(float64(r.options.RetryBaseDelay) * math.Pow(r.options.RetryMultiplier, float64(attempt)))
	if delay > r.options.RetryMaxDelay {
		return r.options.RetryMaxDelay
	}

	return delay
}

// isRetryable reports whether a failure came from the SSH connection and not
// from the remote command. ssh exits with 255 for its own errors; any other
// non-zero exit code comes from the remote command, whose output can contain
// words such as "Connection refused" (a failed S3 upload, for example).
func isRetryable(err error) bool {
	var commandError *CommandError
	if errors.As(err, &commandError) {
		if commandError.ExitCode > 0 && commandError.ExitCode != 255 {
			return false
		}

		return containsRetryablePattern(commandError.Error())
	}

	var timeoutError *TimeoutError
	if errors.As(err, &timeoutError) {
		return false
	}

	var cancelled *cancellationError
	if errors.As(err, &cancelled) {
		return false
	}

	return containsRetryablePattern(err.Error())
}

func isHandshakeError(err error) bool {
	message := err.Error()

	return strings.Contains(message, "kex_exchange_identification") ||
		strings.Contains(message, "ssh_exchange_identification")
}

func containsRetryablePattern(message string) bool {
	lower := strings.ToLower(message)
	for _, pattern := range sshRetryablePatterns {
		if strings.Contains(lower, pattern) {
			return true
		}
	}

	return false
}

// sshRetryablePatterns is the connection failure list of SshRetryable.
var sshRetryablePatterns = []string{
	"kex_exchange_identification",
	"connection reset by peer",
	"connection refused",
	"connection timed out",
	"connection closed by remote host",
	"ssh_exchange_identification",
	"bad file descriptor",
	"broken pipe",
	"no route to host",
	"network is unreachable",
	"host is down",
	"no buffer space available",
	"connection reset by",
	"permission denied, please try again",
	"received disconnect from",
	"disconnected from",
	"connection to .* closed",
	"ssh: connect to host .* port .*: connection",
	"lost connection",
	"timeout, server not responding",
	"cannot assign requested address",
	"network is down",
	"operation timed out",
	"connection closed unexpectedly",
	"remote host closed connection",
	"authentication failed",
	"too many authentication failures",
	"ssh command failed with exit code: 255",
}

// lineWriter collects one stream and reports complete lines. A chunk split in
// the middle of a line (and a secret split across chunks) is only reported once
// its line is complete. The stderr stream also hides the changed host key
// warning, while Result.Stderr keeps it for the error message.
type lineWriter struct {
	mutex   sync.Mutex
	stream  Stream
	options RunOptions
	filter  *HostKeyFilter
	pending string
}

func newLineWriter(stream Stream, options RunOptions) *lineWriter {
	writer := &lineWriter{stream: stream, options: options}
	if stream == StreamStderr {
		writer.filter = &HostKeyFilter{}
	}

	return writer
}

func (w *lineWriter) Write(chunk []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	text := string(chunk)
	visible := text
	if w.filter != nil {
		visible = w.filter.Filter(text, false)
	}
	if visible != "" && w.options.OnOutput != nil {
		w.options.OnOutput(w.stream, []byte(visible))
	}

	w.pending += visible
	for {
		end := strings.IndexByte(w.pending, '\n')
		if end < 0 {
			break
		}
		line := strings.TrimSuffix(strings.TrimSuffix(w.pending[:end], "\r"), "\n")
		if w.options.OnLine != nil {
			w.options.OnLine(w.stream, line)
		}
		w.pending = w.pending[end+1:]
	}

	return len(chunk), nil
}

// Close reports the last line that did not end with a newline.
func (w *lineWriter) Close() {
	w.mutex.Lock()
	defer w.mutex.Unlock()

	if w.filter != nil {
		if visible := w.filter.Filter("", true); visible != "" && w.options.OnOutput != nil {
			w.options.OnOutput(w.stream, []byte(visible))
		}
	}
	if w.pending != "" && w.options.OnLine != nil {
		w.options.OnLine(w.stream, strings.TrimSuffix(w.pending, "\r"))
	}
	w.pending = ""
}

// sanitizeTrim makes the output valid UTF-8 and trims it. Build output can mix
// binary data with text, which must not break a JSON log line.
func sanitizeTrim(value string) string {
	return strings.TrimSpace(strings.ToValidUTF8(value, "\uFFFD"))
}
