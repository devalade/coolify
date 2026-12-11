package ssh

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TerminalCommand is SshMultiplexingHelper::generateSshCommand() for the web
// terminal: the local `ssh` line followed by the remote command as a quoted
// heredoc. The terminal server parses this text, checks the host and the
// options against its allow list, and starts the PTY from it. It never
// multiplexes: the terminal server drops the control options anyway, and
// building the command must not open a connection.
//
// A commandTimeout above zero puts `timeout N` in front of ssh; zero leaves
// the session unbounded, as config('constants.terminal.command_timeout') does.
func (r *Runner) TerminalCommand(ctx context.Context, t Target, remoteCommand string, commandTimeout time.Duration) (string, error) {
	prefix, err := r.sshCommandPrefix(ctx, t, true)
	if err != nil {
		return "", err
	}
	userAtHost, err := t.userAtHost()
	if err != nil {
		return "", err
	}

	delimiter, err := terminalDelimiter(remoteCommand)
	if err != nil {
		return "", err
	}
	if timeout := seconds(commandTimeout); timeout > 0 {
		prefix = "timeout " + strconv.Itoa(timeout) + " " + prefix
	}

	return prefix + "-- " + userAtHost + " " + shellQuote(remoteShellCommand) + " << \\" + delimiter + "\n" +
		remoteCommand + "\n" +
		delimiter, nil
}

// terminalDelimiter picks a heredoc end marker that does not occur in the
// command, so the command cannot close its own heredoc.
func terminalDelimiter(command string) (string, error) {
	for range 8 {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return "", fmt.Errorf("ssh: draw a heredoc delimiter: %w", err)
		}
		delimiter := "COOLIFY" + strings.ToUpper(hex.EncodeToString(raw))
		if !strings.Contains(command, delimiter) {
			return delimiter, nil
		}
	}

	return "", fmt.Errorf("ssh: no free heredoc delimiter")
}
