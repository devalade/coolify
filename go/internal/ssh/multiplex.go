package ssh

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// muxSocket is the control socket of the shared connection of a server.
func (r *Runner) muxSocket(t Target) string {
	return filepath.Join(r.options.MuxDir, "mux_"+t.UUID)
}

// EnsureMultiplexed makes sure that a reusable shared connection exists and
// reports whether commands should use it. A connection that cannot be made is
// not an error: the caller falls back to a direct connection.
func (r *Runner) EnsureMultiplexed(ctx context.Context, t Target) (bool, error) {
	if !r.options.MuxEnabled {
		return false, nil
	}
	if t.ForceDisabled {
		return false, ErrServerDisabled
	}

	if r.connectionIsReusable(ctx, t) {
		return true, nil
	}

	release, err := r.locks.acquire(ctx, "ssh_mux_lock_"+t.UUID, r.options.MuxLockTimeout)
	if err != nil {
		return false, nil
	}
	defer release()

	if r.connectionIsReusable(ctx, t) {
		return true, nil
	}

	check, timedOut := r.runMuxControl(ctx, t, "check")
	if !timedOut && check.ExitCode == 0 {
		return r.refreshMultiplexedConnection(ctx, t)
	}

	// A wedged master accepts on its socket but never answers, and a new
	// connection would hang on it too. Remove the socket so a fresh one binds.
	if timedOut {
		_ = os.Remove(r.muxSocket(t))
	}

	return r.EstablishNewMultiplexedConnection(ctx, t)
}

// EstablishNewMultiplexedConnection starts a shared connection. It is not
// `ssh -fN`: when another process holds the control socket, ssh disables
// multiplexing and an `-fN` connection then stays open forever. This form runs
// `true` and exits; only a master that ControlPersist moves to the background
// stays.
func (r *Runner) EstablishNewMultiplexedConnection(ctx context.Context, t Target) (bool, error) {
	if t.ForceDisabled {
		return false, ErrServerDisabled
	}
	if err := os.MkdirAll(r.options.MuxDir, 0o700); err != nil {
		return false, fmt.Errorf("create the SSH mux directory: %w", err)
	}
	userAtHost, err := t.userAtHost()
	if err != nil {
		return false, err
	}
	common, err := r.commonOptions(t)
	if err != nil {
		return false, err
	}

	command := "ssh -o ControlMaster=auto -o ControlPath=" + shellQuote(r.muxSocket(t)) +
		" -o ControlPersist=" + strconv.Itoa(seconds(r.options.MuxPersistTime)) + " "
	if t.CloudflareTunnel {
		command += "-o ProxyCommand='cloudflared access ssh --hostname %h' "
	}
	command += common + "-- " + userAtHost + " true"

	result := runLocal(ctx, command, strings.NewReader(""), r.options.MuxEstablishTimeout, nil, nil)
	if result.StartErr != nil {
		return false, result.StartErr
	}

	return result.ExitCode == 0 && !result.TimedOut, nil
}

// refreshMultiplexedConnection replaces a master that exists but does not
// serve commands.
func (r *Runner) refreshMultiplexedConnection(ctx context.Context, t Target) (bool, error) {
	if err := r.RemoveMux(ctx, t); err != nil {
		return false, err
	}

	return r.EstablishNewMultiplexedConnection(ctx, t)
}

// ConnectionHealthy runs a real round trip through the master. If the master
// is gone, ssh connects directly, so it needs the same options as every other
// connection; ControlMaster=no keeps it from becoming a master itself.
func (r *Runner) ConnectionHealthy(ctx context.Context, t Target) bool {
	if t.ForceDisabled {
		return false
	}
	userAtHost, err := t.userAtHost()
	if err != nil {
		return false
	}
	common, err := r.commonOptions(t)
	if err != nil {
		return false
	}

	command := "ssh -o ControlMaster=no -o ControlPath=" + shellQuote(r.muxSocket(t)) + " "
	if t.CloudflareTunnel {
		command += "-o ProxyCommand='cloudflared access ssh --hostname %h' "
	}
	command += common + "-- " + userAtHost + ` 'echo "health_check_ok"'`

	timeout := max(r.options.MuxHealthCheckTimeout, t.connectionTimeout(r.options))
	result := runLocal(ctx, command, strings.NewReader(""), timeout, nil, nil)

	// A master that refuses new sessions (sshd MaxSessions, often filled by
	// commands that still run after their local client was killed) prints a
	// mux_client_ error and then connects directly.
	if strings.Contains(result.Stderr, "mux_client_") {
		return false
	}

	return result.ExitCode == 0 && strings.Contains(result.Stdout, "health_check_ok")
}

// RemoveMux stops the shared connection of a server. A master that does not
// stop must not stay reusable under the old user, address, or port; without its
// socket it is an orphan that the cleanup job reaps.
func (r *Runner) RemoveMux(ctx context.Context, t Target) error {
	stop, timedOut := r.runMuxControl(ctx, t, "stop")
	if !timedOut && stop.ExitCode == 0 {
		return nil
	}
	if err := os.Remove(r.muxSocket(t)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return nil
}

// runMuxControl runs `ssh -O <operation>` against the socket. It returns
// timedOut when the master did not answer in time.
func (r *Runner) runMuxControl(ctx context.Context, t Target, operation string) (localResult, bool) {
	command, err := r.muxControlCommand(t, operation)
	if err != nil {
		return localResult{ExitCode: -1, StartErr: err}, false
	}

	result := runLocal(ctx, command, strings.NewReader(""), r.options.MuxHealthCheckTimeout, nil, nil)

	return result, result.TimedOut
}

func (r *Runner) muxControlCommand(t Target, operation string) (string, error) {
	userAtHost, err := t.userAtHost()
	if err != nil {
		return "", err
	}

	command := "ssh -F /dev/null -O " + operation + " -o ControlPath=" + shellQuote(r.muxSocket(t)) + " "
	if t.CloudflareTunnel {
		command += "-o ProxyCommand='cloudflared access ssh --hostname %h' "
	}

	return command + "-- " + userAtHost, nil
}

func (r *Runner) masterConnectionExists(ctx context.Context, t Target) bool {
	check, timedOut := r.runMuxControl(ctx, t, "check")

	return !timedOut && check.ExitCode == 0
}

func (r *Runner) connectionIsReusable(ctx context.Context, t Target) bool {
	if !r.masterConnectionExists(ctx, t) {
		return false
	}
	if r.options.MuxHealthCheckEnabled && !r.ConnectionHealthy(ctx, t) {
		return false
	}

	return true
}
