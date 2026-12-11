package containerfiles

import (
	"context"
	"errors"
	"io"
	"os"

	"app/internal/ssh"
)

// SSHRunner is the Remote implementation on top of the SSH runner of P-01.
// Wheel: the runner applies sudo for a non-root server, exactly as
// instant_remote_process() does in PHP.
type SSHRunner struct {
	Runner *ssh.Runner
	Target ssh.Target
}

// RunLines runs the lines as one batch script.
func (r SSHRunner) RunLines(ctx context.Context, lines []string, options RemoteOptions) (string, error) {
	result, err := r.Runner.Run(ctx, r.Target, lines, ssh.RunOptions{
		Timeout: options.Timeout,
		NoSudo:  options.NoSudo,
	})
	if err != nil && !(options.IgnoreErrors && !errors.Is(err, ssh.ErrServerDisabled)) {
		return result.Stdout, err
	}

	return result.Stdout, nil
}

// RunCommand runs one command and passes input on its stdin.
func (r SSHRunner) RunCommand(ctx context.Context, command, input string, options RemoteOptions) (string, error) {
	result, err := r.Runner.RunCommand(ctx, r.Target, command, input, ssh.RunOptions{
		Timeout: options.Timeout,
		NoSudo:  options.NoSudo,
	})
	if err != nil && !(options.IgnoreErrors && !errors.Is(err, ssh.ErrServerDisabled)) {
		return result.Stdout, err
	}

	return result.Stdout, nil
}

// Stream passes the output of the command to write as it arrives. The SSH
// runner also keeps the output for its result, so a caller that streams a file
// larger than the download cap needs a transport without that buffer.
func (r SSHRunner) Stream(ctx context.Context, lines []string, write func([]byte) error, options RemoteOptions) error {
	var writeErr error
	_, err := r.Runner.Run(ctx, r.Target, lines, ssh.RunOptions{
		Timeout: options.Timeout,
		NoSudo:  options.NoSudo,
		OnOutput: func(stream ssh.Stream, chunk []byte) {
			if stream != ssh.StreamStdout || writeErr != nil {
				return
			}
			writeErr = write(chunk)
		},
	})
	if writeErr != nil {
		return writeErr
	}

	return err
}

// Upload writes the local file to the server with `tee`. PHP stages it with
// scp; both leave the SSH user's file in the staging directory for docker cp.
// The file goes to the SSH stdin in small blocks, never as one string: a backup
// can be 10 GiB.
func (r SSHRunner) Upload(ctx context.Context, localPath, remotePath string) error {
	open := func() (io.ReadCloser, error) { return os.Open(localPath) }
	_, err := r.Runner.RunCommandReader(ctx, r.Target, "tee "+ShellArgument(remotePath)+" > /dev/null", open, ssh.RunOptions{})

	return err
}
