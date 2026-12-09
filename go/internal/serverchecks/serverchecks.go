// Package serverchecks holds the periodic checks Coolify runs against a managed
// server: its SSH connection, disk usage, available patches, container and
// proxy state, and plan limits.
//
// The checks are ports of the PHP jobs ServerConnectionCheckJob,
// ServerStorageCheckJob, ServerPatchCheckJob, ServerCheckJob,
// ServerLimitCheckJob and ServerManagerJob. They are split from the jobs so a
// golden test can drive the same remote commands with a recorded transport.
package serverchecks

import (
	"time"

	"app/internal/serverops"
)

// Executor is the remote transport of a check. It is the one the server
// operations already use, so one recorder serves both areas.
type Executor = serverops.Executor

// ExecOptions change one remote call.
type ExecOptions = serverops.ExecOptions

// Constants of ServerConnectionCheckJob.
const (
	// UnreachableThreshold is the number of consecutive failed checks before a
	// server is marked unreachable.
	UnreachableThreshold = 2
	// SSHAttempts is how many SSH attempts one check makes.
	SSHAttempts = 2
	// SSHTimeoutSeconds bounds one SSH attempt.
	SSHTimeoutSeconds = 10
	// SSHRetryDelaySeconds waits between the attempts of one check.
	SSHRetryDelaySeconds = 3
	// DockerTimeoutSeconds bounds each Docker version command.
	DockerTimeoutSeconds = 15
)

// SSHRetryDelay is SSHRetryDelaySeconds as a duration.
const SSHRetryDelay = SSHRetryDelaySeconds * time.Second

// OwnerMarkerPath is the file on the host that records the Coolify claim that
// manages it. The connection probe reads it in the same call as the reachability
// check.
const OwnerMarkerPath = "/data/coolify/transfer/owner.json"

// HostKeyMode is how a connection checks the host key of the server.
type HostKeyMode string

const (
	HostKeyWarn    HostKeyMode = "warn"
	HostKeyEnforce HostKeyMode = "enforce"
	HostKeyOff     HostKeyMode = "off"
)

// SleepFn waits between the attempts of one check. A nil value skips the wait,
// which a golden test needs so a failure case does not take three seconds.
type SleepFn func(time.Duration)

// remoteCommandWithTimeout bounds one remote command.
func remoteCommandWithTimeout(command string, seconds int) string {
	return "timeout -k 5s " + itoa(seconds) + "s " + command
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := ""
	for value > 0 {
		digits = string(rune('0'+value%10)) + digits
		value /= 10
	}

	return digits
}

// MaximumCheckSeconds is the worst-case run time of one connection check:
// every SSH attempt and delay, then the Docker and Compose commands.
func MaximumCheckSeconds() int {
	return SSHAttempts*SSHTimeoutSeconds + (SSHAttempts-1)*SSHRetryDelaySeconds + 2*DockerTimeoutSeconds
}
