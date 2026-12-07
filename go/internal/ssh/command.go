package ssh

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// remoteShellCommand runs the batch in bash when the server has it, and in sh
// otherwise. sshd starts it with the login shell of the SSH user, which can be
// fish or csh; neither can parse POSIX `if ... fi`.
const remoteShellCommand = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

// sshCommandPrefix is the local `ssh` invocation up to (not including) the
// destination. Multiplexing is used when it is enabled and its master answers.
func (r *Runner) sshCommandPrefix(ctx context.Context, t Target, disableMultiplexing bool) (string, error) {
	if t.ForceDisabled {
		return "", ErrServerDisabled
	}
	if err := t.Validate(); err != nil {
		return "", err
	}

	prefix := "ssh "
	if !disableMultiplexing && r.options.MuxEnabled {
		if multiplexed, err := r.EnsureMultiplexed(ctx, t); err == nil && multiplexed {
			prefix += r.multiplexingOptions(t)
		}
	}
	if t.CloudflareTunnel {
		prefix += "-o ProxyCommand='cloudflared access ssh --hostname %h' "
	}
	common, err := r.commonOptions(t)
	if err != nil {
		return "", err
	}

	return prefix + common, nil
}

// commonOptions are the options every connection of a server uses.
func (r *Runner) commonOptions(t Target) (string, error) {
	hostKeyOptions, err := r.hostKeyOptions(t)
	if err != nil {
		return "", err
	}

	options := "-i " + shellQuote(t.KeyPath) + " " +
		hostKeyOptions +
		"-o PasswordAuthentication=no " +
		"-o ConnectTimeout=" + strconv.Itoa(seconds(t.connectionTimeout(r.options))) + " " +
		"-o ServerAliveInterval=" + strconv.Itoa(seconds(t.serverInterval(r.options))) + " " +
		"-F /dev/null -o IdentitiesOnly=yes " +
		"-o ClearAllForwardings=yes -o ForwardAgent=no " +
		"-o RequestTTY=no " +
		"-o LogLevel=ERROR " +
		"-p " + shellQuote(strconv.Itoa(t.port())) + " "

	return options, nil
}

// batchCommand runs a command batch that arrives on stdin (see BatchInput).
func (r *Runner) batchCommand(ctx context.Context, t Target, disableMultiplexing bool) (string, error) {
	prefix, err := r.sshCommandPrefix(ctx, t, disableMultiplexing)
	if err != nil {
		return "", err
	}
	userAtHost, err := t.userAtHost()
	if err != nil {
		return "", err
	}

	return prefix + "-- " + userAtHost + " " + shellQuote(remoteShellCommand), nil
}

// stdinCommand runs one short remote command and leaves stdin free for data.
// Large content must go through stdin: Linux limits one exec argument to
// 128 KiB, and the batch command puts the whole script into one `sh -c`
// argument.
func (r *Runner) stdinCommand(ctx context.Context, t Target, remoteCommand string, disableMultiplexing bool) (string, error) {
	prefix, err := r.sshCommandPrefix(ctx, t, disableMultiplexing)
	if err != nil {
		return "", err
	}
	userAtHost, err := t.userAtHost()
	if err != nil {
		return "", err
	}

	return prefix + "-- " + userAtHost + " " + shellQuote(remoteCommand), nil
}

// BatchInput is the stdin for a batch command. A heredoc ends its content with
// a newline, so does this.
func BatchInput(command string) string {
	return command + "\n"
}

// multiplexingOptions share one connection to the server between commands.
func (r *Runner) multiplexingOptions(t Target) string {
	return "-o ControlMaster=auto " +
		"-o ControlPath=" + shellQuote(r.muxSocket(t)) + " " +
		"-o ControlPersist=" + strconv.Itoa(seconds(r.options.MuxPersistTime)) + " "
}

// shellQuote quotes one argument for sh, the way escapeshellarg does.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// seconds is a duration as the whole seconds that ssh options take. A positive
// duration never becomes 0, because ConnectTimeout=0 means "no timeout".
func seconds(duration time.Duration) int {
	if duration <= 0 {
		return 0
	}
	value := int(duration.Seconds())
	if value < 1 {
		return 1
	}

	return value
}
