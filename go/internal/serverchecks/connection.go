package serverchecks

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"

	"app/internal/ssh"
)

// ProbeCommand checks that the server answers over SSH and reads the owner
// marker in the same call. The remote shell runs with `set -e`, so the missing
// file must not fail the probe.
func ProbeCommand() string {
	return "cat " + OwnerMarkerPath + " 2>/dev/null || true; ls -la / > /dev/null"
}

// DockerVersionCommand reads the Docker Engine version as JSON, bounded like
// every periodic Docker command.
func DockerVersionCommand() string {
	return remoteCommandWithTimeout("docker version --format json", DockerTimeoutSeconds-5)
}

// DockerComposeVersionCommand reads the Compose version.
func DockerComposeVersionCommand() string {
	return remoteCommandWithTimeout("docker compose version --short", DockerTimeoutSeconds-5)
}

var dockerVersionPattern = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)

// ParseDockerEngineVersion normalizes a version to major.minor.patch, as
// parseDockerEngineVersion does.
func ParseDockerEngineVersion(raw string) *string {
	match := dockerVersionPattern.FindString(raw)
	if match == "" {
		return nil
	}
	parts := strings.Split(match, ".")
	major := atoi(parts[0])
	minor := 0
	patch := 0
	if len(parts) > 1 {
		minor = atoi(parts[1])
	}
	if len(parts) > 2 {
		patch = atoi(parts[2])
	}
	version := itoa(major) + "." + itoa(minor) + "." + itoa(patch)

	return &version
}

// DockerEngineVersionFromJSON reads Server.Version from the output of
// `docker version --format json`.
func DockerEngineVersionFromJSON(raw string) *string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		return nil
	}
	server, _ := decoded["Server"].(map[string]any)
	version, ok := server["Version"].(string)
	if !ok {
		return nil
	}

	return ParseDockerEngineVersion(version)
}

// ConnectionOptions are the stored state a connection check starts from.
type ConnectionOptions struct {
	ForceDisabled               bool
	HasPlaceholderIP            bool
	WasReachable                bool
	WasUsable                   bool
	UnreachableCount            int32
	UnreachableNotificationSent bool
	HostKeyMode                 HostKeyMode
	// LearnHostKey runs before the connection in enforce mode. The job passes
	// the SshMultiplexingHelper port; a check with a pinned key does nothing.
	LearnHostKey func(ctx context.Context, exec Executor) error
	// ReleasedToAnotherInstance reports whether another Coolify instance claimed
	// the server, read from the owner marker.
	ReleasedToAnotherInstance func(marker string) bool
	Sleep                     SleepFn
}

// ConnectionOutcome is what the check found and what the job must store.
type ConnectionOutcome struct {
	OwnerMarker      string
	ConnectionError  string
	HostKeyChanged   bool
	Reachable        bool
	Usable           bool
	DockerVersion    *string
	ComposeVersion   *string
	IncrementCount   bool
	ResetCount       bool
	SetReachability  bool
	Released         bool
	Skipped          bool
	Reason           string
	DispatchEvent    bool
	WasReachable     bool
	WasUsable        bool
	UnreachableCount int32
}

// CheckConnection runs ServerConnectionCheckJob against a server.
//
// A failed SSH probe is a result, not an error: the caller stores the flags.
// The returned error is only for a failure of the check itself, such as the
// enforce-mode key read.
func CheckConnection(ctx context.Context, exec Executor, options ConnectionOptions) (ConnectionOutcome, error) {
	outcome := ConnectionOutcome{
		WasReachable:     options.WasReachable,
		WasUsable:        options.WasUsable,
		UnreachableCount: options.UnreachableCount,
	}
	if options.HasPlaceholderIP {
		outcome.Skipped = true

		return outcome, nil
	}
	if options.ForceDisabled {
		outcome.SetReachability = true
		outcome.Reason = "force_disabled"

		return outcome, nil
	}
	if options.HostKeyMode == HostKeyEnforce && options.LearnHostKey != nil {
		if err := options.LearnHostKey(ctx, exec); err != nil {
			return outcome, err
		}
	}

	reachable, hostKeyChanged := probe(ctx, exec, options, &outcome)

	if !reachable && hostKeyChanged && options.HostKeyMode == HostKeyEnforce {
		outcome.SetReachability = true
		outcome.Reason = "ssh_host_key_changed"

		return outcome, nil
	}

	if !reachable {
		outcome.IncrementCount = true
		outcome.UnreachableCount = options.UnreachableCount + 1
		if outcome.UnreachableCount < UnreachableThreshold {
			return outcome, nil
		}
		outcome.SetReachability = true
		outcome.Reason = outcome.ConnectionError
		outcome.DispatchEvent = !options.UnreachableNotificationSent

		return outcome, nil
	}

	outcome.Reachable = true
	outcome.SetReachability = true
	if options.ReleasedToAnotherInstance != nil && options.ReleasedToAnotherInstance(outcome.OwnerMarker) {
		outcome.Released = true
		outcome.SetReachability = false

		return outcome, nil
	}

	if options.LearnHostKey != nil {
		if err := options.LearnHostKey(ctx, exec); err != nil {
			return outcome, err
		}
	}

	usable := dockerAvailable(ctx, exec, &outcome)
	outcome.Usable = usable
	if !usable {
		outcome.Reason = "docker_not_available"
	}
	if options.UnreachableCount > 0 {
		outcome.ResetCount = true
		outcome.UnreachableCount = 0
	}
	if !outcome.WasReachable || options.UnreachableNotificationSent {
		outcome.DispatchEvent = true
	}

	return outcome, nil
}

// probe makes the SSH attempts of one check and returns whether the server
// answered and whether ssh reported a changed host key.
func probe(ctx context.Context, exec Executor, options ConnectionOptions, outcome *ConnectionOutcome) (bool, bool) {
	for attempt := 1; attempt <= SSHAttempts; attempt++ {
		if attempt > 1 && options.Sleep != nil {
			options.Sleep(SSHRetryDelay)
		}
		output, err := exec.Execute(ctx, []string{ProbeCommand()}, ExecOptions{DisableMultiplexing: true})
		errorText := ""
		if err != nil {
			errorText = err.Error()
		}
		hostKeyChanged := ssh.IsHostKeyMismatch(errorText)
		outcome.HostKeyChanged = hostKeyChanged
		if err == nil {
			outcome.OwnerMarker = strings.TrimSpace(output)
			outcome.ConnectionError = ""

			return true, false
		}
		outcome.ConnectionError = truncate(errorText, 300)
		if hostKeyChanged {
			return false, true
		}
	}

	return false, outcome.HostKeyChanged
}

// dockerAvailable runs the Docker and Compose version commands and records the
// versions it read.
func dockerAvailable(ctx context.Context, exec Executor, outcome *ConnectionOutcome) bool {
	output, err := exec.Execute(ctx, []string{DockerVersionCommand()}, ExecOptions{})
	if err != nil {
		return false
	}
	output = strings.TrimSpace(output)
	if output == "" {
		return false
	}
	if version := DockerEngineVersionFromJSON(output); version != nil {
		outcome.DockerVersion = version
	}
	composeOutput, composeErr := exec.Execute(ctx, []string{DockerComposeVersionCommand()}, ExecOptions{})
	if composeErr == nil {
		outcome.ComposeVersion = ParseDockerEngineVersion(composeOutput)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(output), &decoded); err != nil {
		return false
	}
	server, _ := decoded["Server"].(map[string]any)

	return server["Version"] != nil
}

func atoi(value string) int {
	result := 0
	for _, char := range value {
		if char < '0' || char > '9' {
			continue
		}
		result = result*10 + int(char-'0')
	}

	return result
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}

	return value[:limit]
}
