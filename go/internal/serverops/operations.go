package serverops

import (
	"context"
	"errors"
	"strings"

	"app/internal/docker"
	"app/internal/proxy"
)

// requiredCommands are the prerequisites of every server.
var requiredCommands = []string{"git", "curl", "jq"}

// MessageError is a validation failure whose message is shown to the user.
type MessageError struct {
	Message string
}

func (e *MessageError) Error() string {
	return e.Message
}

// ValidateConnection checks that Coolify can open a session on the server.
// It makes one attempt only: retries would repeat failed logins on a host that
// may not belong to the user.
func ValidateConnection(ctx context.Context, exec Executor) error {
	_, err := exec.Execute(ctx, []string{"ls /"}, ExecOptions{DisableMultiplexing: true, MaxAttempts: 1})

	return err
}

// ValidateOS reads /etc/os-release and returns the supported OS group.
func ValidateOS(ctx context.Context, exec Executor) (string, bool, error) {
	osRelease, err := exec.Execute(ctx, []string{"cat /etc/os-release"}, ExecOptions{})
	if err != nil {
		return "", false, err
	}
	group, ok := SupportedOSFromOSRelease(osRelease)

	return group, ok, nil
}

// ValidatePrerequisites checks that git, curl and jq are commands on the
// server.
func ValidatePrerequisites(ctx context.Context, exec Executor) (PrerequisiteCheck, error) {
	result := PrerequisiteCheck{Missing: []string{}, Found: []string{}}

	for _, command := range requiredCommands {
		output, err := exec.Execute(ctx, []string{"command -v " + command}, ExecOptions{})
		if err != nil || strings.TrimSpace(output) == "" {
			result.Missing = append(result.Missing, command)

			continue
		}
		result.Found = append(result.Found, command)
	}
	result.Success = len(result.Missing) == 0

	return result, nil
}

// InstallPrerequisites installs the prerequisites with the package manager of
// the server OS. It validates the OS again, as the PHP action does.
func InstallPrerequisites(ctx context.Context, exec Executor) error {
	group, ok, err := ValidateOS(ctx, exec)
	if err != nil {
		return err
	}
	if !ok {
		return ErrUnsupportedOS
	}
	family, ok := Family(group)
	if !ok {
		return ErrUnsupportedOS
	}
	commands, err := PrerequisitesInstallCommands(family)
	if err != nil {
		return err
	}
	_, err = exec.Execute(ctx, commands, ExecOptions{})

	return err
}

// ValidateDockerEngine checks that the Docker CLI exists, that the daemon
// answers, and that the proxy network exists. A missing CLI returns false; a
// daemon that does not answer returns an error, as instant_remote_process().
func ValidateDockerEngine(ctx context.Context, exec Executor) (bool, error) {
	if _, err := exec.Execute(ctx, []string{"command -v docker"}, ExecOptions{NoSudo: true}); err != nil {
		return false, nil
	}
	if _, err := exec.Execute(ctx, []string{"docker version"}, ExecOptions{}); err != nil {
		return false, err
	}
	// A failed network check does not fail the validation.
	_, _ = exec.Execute(ctx, []string{proxy.DockerProxyNetworkEnsureCommand("coolify")}, ExecOptions{})

	return true, nil
}

// ValidateDockerCompose checks that the Compose plugin is installed.
func ValidateDockerCompose(ctx context.Context, exec Executor) (bool, error) {
	if _, err := exec.Execute(ctx, []string{"docker compose version"}, ExecOptions{}); err != nil {
		return false, nil
	}

	return true, nil
}

// ValidateDockerEngineVersion reads the engine and Compose versions and
// checks the minimum engine version. It returns the normalized versions when
// the commands answer, nil when they do not.
func ValidateDockerEngineVersion(ctx context.Context, exec Executor) (bool, *string, *string, error) {
	rawVersion, _ := exec.Execute(ctx, []string{"docker version --format json"}, ExecOptions{})
	engineVersion := docker.EngineVersionFromJSON(stringPointerOrNil(rawVersion))

	rawCompose, _ := exec.Execute(ctx, []string{"docker compose version --short"}, ExecOptions{})
	composeVersion := docker.ParseEngineVersion(stringPointerOrNil(rawCompose))

	if engineVersion == nil || docker.CheckMinimumEngineVersion(*engineVersion, docker.MinimumEngineVersion) == nil {
		return false, engineVersion, composeVersion, nil
	}

	return true, engineVersion, composeVersion, nil
}

// DockerEngineVersionError explains a failed version check: the version could
// not be read, or it is too old.
func DockerEngineVersionError(version *string, user string, linkClass string) string {
	requiredMajor := strings.Split(docker.MinimumEngineVersion, ".")[0]
	documentation := `<a target="_blank" class="` + linkClass + `" href="https://docs.docker.com/engine/install/#server">documentation</a>`

	if version == nil {
		command := "docker version --format json"
		if user != "" && user != "root" {
			command = "sudo " + command
		}

		return "Coolify could not read the Docker Engine version. Run \"" + command + "\" on the server as the " + user + " user. It must exit without an error and print only JSON. Text from shell startup files (for example ~/.bashrc) breaks the output."
	}

	return "Docker Engine " + *version + " is installed, but Coolify needs version " + requiredMajor + " or newer. Please upgrade Docker: " + documentation + "."
}

// ValidateServer is the validate action: the connection, the OS, the
// prerequisites and Docker, without changing the server. The error of a failed
// check is a *MessageError with the message the user sees.
func ValidateServer(ctx context.Context, exec Executor, user string) error {
	if err := ValidateConnection(ctx, exec); err != nil {
		return &MessageError{Message: ReachabilityMessage(err, ValidationLinkClass)}
	}

	_, supported, err := ValidateOS(ctx, exec)
	if err != nil {
		return err
	}
	if !supported {
		return &MessageError{Message: UnsupportedOSMessage}
	}

	prerequisites, err := ValidatePrerequisites(ctx, exec)
	if err != nil {
		return err
	}
	if !prerequisites.Success {
		return &MessageError{Message: PrerequisitesNotInstalledMessage(prerequisites.Missing)}
	}

	engineInstalled, err := ValidateDockerEngine(ctx, exec)
	if err != nil {
		return err
	}
	composeInstalled, err := ValidateDockerCompose(ctx, exec)
	if err != nil {
		return err
	}
	if !engineInstalled || !composeInstalled {
		return &MessageError{Message: DockerNotInstalledMessage(ValidationLinkClass)}
	}

	valid, version, _, err := ValidateDockerEngineVersion(ctx, exec)
	if err != nil {
		return err
	}
	if !valid {
		return &MessageError{Message: DockerEngineVersionError(version, user, ValidationLinkClass)}
	}

	return nil
}

// DockerInstallHooks are the side effects of InstallDocker that need the
// database and the certificate helper.
type DockerInstallHooks struct {
	// Swarm installs the overlay network instead of the bridge network.
	Swarm bool
	// Development writes the echo commands for the local development host.
	Development bool
	// CACertificateExists skips the certificate generation when the server
	// already has its CA.
	CACertificateExists bool
	// EnsureCACertificate creates the CA certificate and writes it to the
	// server. Required when the server has none.
	EnsureCACertificate func(ctx context.Context) error
}

// InstallDocker installs Docker Engine and Compose, merges the daemon
// configuration and creates the Coolify network.
func InstallDocker(ctx context.Context, exec Executor, hooks DockerInstallHooks) error {
	group, supported, err := ValidateOS(ctx, exec)
	if err != nil {
		return err
	}
	if !supported {
		return errors.New(`Server OS type is not supported for automated installation. Please install Docker manually before continuing: <a target="_blank" class="underline" href="https://coolify.io/docs/installation#manually">documentation</a>.`)
	}
	family, ok := Family(group)
	if !ok {
		return ErrUnsupportedOS
	}

	if !hooks.CACertificateExists && hooks.EnsureCACertificate != nil {
		if err := hooks.EnsureCACertificate(ctx); err != nil {
			return err
		}
	}

	commands, err := DockerInstallCommands(family, DockerInstallOptions{Swarm: hooks.Swarm, Development: hooks.Development})
	if err != nil {
		return err
	}
	_, err = exec.Execute(ctx, commands, ExecOptions{})

	return err
}

// InstallServer is what Install needs to know about the server and the job.
type InstallServer struct {
	User string
	// Attempts is the number of install attempts already made.
	Attempts int
	// MaxAttempts is the limit of install attempts (3 in PHP).
	MaxAttempts int
	// CanBeValidated is false for the archive of a transferred server.
	CanBeValidated bool
	Swarm          bool
	// CACertificateExists skips the CA certificate step.
	CACertificateExists bool
	// EnsureCACertificate writes a missing CA certificate to the server.
	EnsureCACertificate func(ctx context.Context) error
	// OnSuccess runs when every check passed: proxy, metadata, events.
	OnSuccess func(ctx context.Context) error
	// Progress is told when a step of the validation list starts and how it
	// ends. A nil Progress ignores it.
	Progress func(step int, status string)
}

// InstallOutcome is the result of Install.
type InstallOutcome struct {
	// Message is the user-facing message, empty when the attempt made progress.
	Message string
	// Retry is true when an install ran and the job must try again.
	Retry bool
	// Succeeded is true when the server passed every check.
	Succeeded bool
	// Connected is true when the connection check passed.
	Connected bool
	// DockerUsable is nil when the attempt did not change the flag.
	DockerUsable *bool
	// DockerVersion and ComposeVersion are set when the check read them.
	DockerVersion  *string
	ComposeVersion *string
	// VersionChecked is true when the version check ran, so the caller
	// stores the versions also when they could not be read (nil).
	VersionChecked bool
}

func boolPointer(value bool) *bool {
	return &value
}

// Install is ValidateAndInstallServerJob::handle() without the database and
// the queue. The caller stores the message, queues the retry, or finishes the
// server setup. An error is an unexpected failure that the caller reports as
// "An error occurred during validation".
func Install(ctx context.Context, exec Executor, server InstallServer) (InstallOutcome, error) {
	if !server.CanBeValidated {
		return InstallOutcome{Message: TransferredServerMessage}, nil
	}
	if server.MaxAttempts <= 0 {
		server.MaxAttempts = MaximumAttempts
	}

	progress := func(step int, status string) {
		if server.Progress != nil {
			server.Progress(step, status)
		}
	}

	progress(StepReachable, CheckpointRunning)
	if err := ValidateConnection(ctx, exec); err != nil {
		progress(StepReachable, CheckpointError)

		return InstallOutcome{Message: ReachabilityMessage(err, JobLinkClass)}, nil
	}
	progress(StepReachable, CheckpointSuccess)

	progress(StepOS, CheckpointRunning)
	if _, supported, err := ValidateOS(ctx, exec); err != nil {
		return InstallOutcome{Connected: true}, err
	} else if !supported {
		progress(StepOS, CheckpointError)

		return InstallOutcome{Message: UnsupportedOSMessage, Connected: true}, nil
	}
	progress(StepOS, CheckpointSuccess)

	progress(StepPrerequisites, CheckpointRunning)
	prerequisites, err := ValidatePrerequisites(ctx, exec)
	if err != nil {
		return InstallOutcome{Connected: true}, err
	}
	if !prerequisites.Success {
		if server.Attempts >= server.MaxAttempts {
			progress(StepPrerequisites, CheckpointError)

			return InstallOutcome{Message: PrerequisitesInstallFailedMessage(prerequisites.Missing, server.MaxAttempts), Connected: true}, nil
		}
		if err := InstallPrerequisites(ctx, exec); err != nil {
			return InstallOutcome{Connected: true}, err
		}

		return InstallOutcome{Retry: true, Connected: true}, nil
	}
	progress(StepPrerequisites, CheckpointSuccess)

	progress(StepDocker, CheckpointRunning)
	progress(StepCompose, CheckpointRunning)
	engineInstalled, err := ValidateDockerEngine(ctx, exec)
	if err != nil {
		return InstallOutcome{DockerUsable: boolPointer(false), Connected: true}, err
	}
	composeInstalled, err := ValidateDockerCompose(ctx, exec)
	if err != nil {
		return InstallOutcome{DockerUsable: boolPointer(false), Connected: true}, err
	}
	if !engineInstalled || !composeInstalled {
		if server.Attempts >= server.MaxAttempts {
			if engineInstalled {
				progress(StepDocker, CheckpointSuccess)
				progress(StepCompose, CheckpointError)
			} else {
				progress(StepDocker, CheckpointError)
			}

			return InstallOutcome{Message: DockerInstallFailedMessage(server.MaxAttempts), DockerUsable: boolPointer(false), Connected: true}, nil
		}
		if err := InstallDocker(ctx, exec, DockerInstallHooks{
			Swarm:               server.Swarm,
			CACertificateExists: server.CACertificateExists,
			EnsureCACertificate: server.EnsureCACertificate,
		}); err != nil {
			return InstallOutcome{DockerUsable: boolPointer(false), Connected: true}, err
		}

		return InstallOutcome{Retry: true, DockerUsable: boolPointer(false), Connected: true}, nil
	}
	progress(StepDocker, CheckpointSuccess)
	progress(StepCompose, CheckpointSuccess)

	progress(StepVersion, CheckpointRunning)
	valid, version, composeVersion, err := ValidateDockerEngineVersion(ctx, exec)
	if err != nil {
		return InstallOutcome{DockerUsable: boolPointer(false), Connected: true}, err
	}
	outcome := InstallOutcome{
		Connected:      true,
		DockerVersion:  version,
		ComposeVersion: composeVersion,
		DockerUsable:   boolPointer(valid),
		VersionChecked: true,
	}
	if !valid {
		progress(StepVersion, CheckpointError)
		outcome.Message = DockerEngineVersionError(version, server.User, JobLinkClass)

		return outcome, nil
	}
	progress(StepVersion, CheckpointSuccess)

	if server.OnSuccess != nil {
		if err := server.OnSuccess(ctx); err != nil {
			return outcome, err
		}
	}
	outcome.Succeeded = true

	return outcome, nil
}

func stringPointerOrNil(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}

	return &value
}
