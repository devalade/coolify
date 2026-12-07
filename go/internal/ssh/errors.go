package ssh

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// HostKeyChangedMessage is the error that a changed host key reports. The
// original OpenSSH warning names the fingerprint and is not shown to the user.
const HostKeyChangedMessage = "The SSH host key of this server changed, so Coolify did not connect. An admin must check the new key on the Security page of the server."

// ErrServerDisabled is returned for a force-disabled server, such as the
// archive of a transferred server.
var ErrServerDisabled = errors.New("Server is disabled.")

// ErrHostKeyUnavailable is returned in enforce mode when no host key is pinned
// yet, so a connection would have nothing to verify the server against.
var ErrHostKeyUnavailable = errors.New("SSH connection failed: Coolify could not read the SSH host key of the server")

// ErrMuxLockTimeout is returned when another process holds the connection lock
// for longer than the configured wait.
var ErrMuxLockTimeout = errors.New("SSH multiplexing lock timeout")

// CommandError is a remote command that ran and exited non-zero. Its message
// is the stderr that the caller would show, as excludeCertainErrors() does.
type CommandError struct {
	ExitCode int
	Stderr   string
}

func (e *CommandError) Error() string {
	message := strings.TrimSpace(e.Stderr)
	if message == "" {
		return fmt.Sprintf("SSH command failed with exit code: %d", e.ExitCode)
	}

	return message
}

// TimeoutError is a command that did not finish before its timeout. The code
// 124 matches the `timeout` binary and tells the retry policy that the remote
// command may already have run.
type TimeoutError struct {
	Timeout time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("The command on the server timed out after %d seconds.", int(e.Timeout.Seconds()))
}

// Code returns the exit code that the PHP port uses for a timeout.
func (e *TimeoutError) Code() int {
	return 124
}

// cancellationError is a command that the caller stopped. Its context error is
// kept so errors.Is works against context.Canceled and context.DeadlineExceeded.
type cancellationError struct {
	err error
}

func (e *cancellationError) Error() string {
	return "the SSH command was cancelled: " + e.err.Error()
}

func (e *cancellationError) Unwrap() error {
	return e.err
}
