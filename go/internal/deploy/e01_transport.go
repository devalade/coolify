package deploy

import (
	"context"
	"fmt"
	"strings"
	"time"

	"app/internal/ssh"
)

// Transport runs the deployment commands on the server. The pipeline builds
// plain commands; a non-root server gets its sudo prefixes here, like the SSH
// runner does for every other engine.
type Transport interface {
	// Run runs a batch of shell lines in one remote shell. It is the
	// instant_remote_process() path, whose parser is parseCommandsByLineForSudo().
	Run(ctx context.Context, lines []string) (string, error)
	// RunCommand runs one command of execute_remote_command(), whose parser is
	// e01ParseLineForSudo(). The command still travels through the batch shell.
	RunCommand(ctx context.Context, command string) (string, error)
	// WriteFile writes content to a file on the server through stdin.
	WriteFile(ctx context.Context, path string, content string) error
	// WriteHelperFile writes content to a file inside the deployment helper
	// container, through `docker exec -i ... tee`.
	WriteHelperFile(ctx context.Context, container string, path string, content string) error
}

// SSHTransport is the production transport: the SSH runner of P-01.
type SSHTransport struct {
	Runner  *ssh.Runner
	Target  ssh.Target
	Timeout time.Duration
}

// Run runs the lines as one batch.
func (t SSHTransport) Run(ctx context.Context, lines []string) (string, error) {
	result, err := t.Runner.Run(ctx, t.Target, lines, ssh.RunOptions{Timeout: t.Timeout})
	if err != nil {
		return result.Stdout, t.wrap(result, err)
	}

	return result.Stdout, nil
}

// RunCommand runs one command, with the sudo prefixes of the job.
func (t SSHTransport) RunCommand(ctx context.Context, command string) (string, error) {
	line := command
	if t.Target.IsNonRoot() {
		line = SudoLineForCommand(line, t.Target.User)
	}
	result, err := t.Runner.Run(ctx, t.Target, []string{line}, ssh.RunOptions{Timeout: t.Timeout, NoSudo: true})
	if err != nil {
		return result.Stdout, t.wrap(result, err)
	}

	return result.Stdout, nil
}

func (t SSHTransport) wrap(result ssh.Result, err error) error {
	message := strings.TrimSpace(result.Stderr)
	if message == "" {
		message = err.Error()
	}

	return fmt.Errorf("run the deployment commands on %s: %s", t.Target.Host, message)
}

// WriteFile writes a host file. The path stays unquoted, like the command that
// PHP sends, so the golden transcripts of both stacks match byte for byte.
func (t SSHTransport) WriteFile(ctx context.Context, path string, content string) error {
	command := e01HostWriteCommand(path)
	if t.Target.IsNonRoot() {
		command = "sudo " + command
	}
	_, err := t.Runner.RunCommand(ctx, t.Target, command, content, ssh.RunOptions{Timeout: t.Timeout})

	return err
}

// WriteHelperFile writes a file inside the helper container.
func (t SSHTransport) WriteHelperFile(ctx context.Context, container string, path string, content string) error {
	command := e01HelperWriteCommand(container, path)
	if t.Target.IsNonRoot() {
		command = "sudo " + command
	}
	_, err := t.Runner.RunCommand(ctx, t.Target, command, content, ssh.RunOptions{Timeout: t.Timeout})

	return err
}

func e01HostWriteCommand(path string) string {
	return "tee " + path + " > /dev/null"
}

func e01HelperWriteCommand(container string, path string) string {
	return "docker exec -i " + container + " tee " + path + " > /dev/null"
}
