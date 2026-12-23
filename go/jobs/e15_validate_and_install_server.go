package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/events"
	"app/internal/serverops"
	"app/internal/ssh"
	"app/models"
)

// ValidateAndInstallServer validates a server and installs the prerequisites
// and Docker Engine when they are missing. It is the Go port of
// ValidateAndInstallServerJob: a failed install queues itself once more, up to
// three attempts.
type ValidateAndInstallServer struct {
	Server   models.Server `queue:"model"`
	Attempts int
	// ActivityID is the activity_log row that shows the progress, when a page
	// follows the validation. Zero writes no log.
	ActivityID int64
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serverops.Executor `json:"-"`
}

// JobOptions route the job to the high queue, as the PHP job does.
func (ValidateAndInstallServer) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 3, Timeout: 10 * time.Minute}
}

func (j ValidateAndInstallServer) Handle(ctx context.Context) error {
	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "private_key", "ssl_certificates", "standalone_dockers"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}
	if server.Settings == nil {
		return fmt.Errorf("server %d has no settings row", server.ID)
	}

	if !server.CanBeValidated() {
		return j.e15Fail(ctx, server, serverops.TransferredServerMessage)
	}

	if err := models.F14Update(ctx, server, db.Values{"is_validating": true}); err != nil {
		return fmt.Errorf("mark server %d as validating: %w", server.ID, err)
	}
	progress := serverops.ProgressStore{ServerID: server.ID}
	if j.Attempts == 0 {
		if _, err := progress.Start(ctx); err != nil {
			slog.WarnContext(ctx, "could not start the validation list", "server_id", server.ID, "error", err)
		}
	}

	exec := j.Exec
	activity := j.openActivity(ctx)
	if exec == nil {
		keyPath, err := e15EnsureKeyFile(server)
		if err != nil {
			return j.e15Fail(ctx, server, serverops.UnexpectedMessage(err))
		}
		exec = e15SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: e15SSHTarget(server, keyPath)}
	}
	if activity != nil {
		exec = e15LoggedExecutor{inner: exec, activity: activity}
	}

	outcome, err := serverops.Install(ctx, exec, serverops.InstallServer{
		User:                server.User,
		Attempts:            j.Attempts,
		MaxAttempts:         serverops.MaximumAttempts,
		CanBeValidated:      server.CanBeValidated(),
		Swarm:               server.IsSwarm(),
		CACertificateExists: e15HasCACertificate(server),
		EnsureCACertificate: func(ctx context.Context) error {
			return e15EnsureCACertificate(ctx, server, exec)
		},
		OnSuccess: func(ctx context.Context) error {
			return e15ServerValidated(ctx, server, exec)
		},
		Progress: func(step int, status string) {
			// The last step ends after the flags of the server are written, so a page that sees the list
			// done reads the validated server and not the one before the job stored its result.
			if step == serverops.StepVersion && status == serverops.CheckpointSuccess {
				return
			}
			if err := progress.Set(ctx, step, status); err != nil {
				slog.WarnContext(ctx, "could not store the validation step", "server_id", server.ID, "step", step, "error", err)
			}
		},
	})

	if err != nil {
		slog.ErrorContext(ctx, "server validation failed", "server_id", server.ID, "error", err)
		if failure := progress.Fail(ctx); failure != nil {
			slog.WarnContext(ctx, "could not store the failed validation step", "server_id", server.ID, "error", failure)
		}

		return j.e15Fail(ctx, server, serverops.UnexpectedMessage(err))
	}

	if err := e15ApplyProgress(ctx, server, outcome); err != nil {
		return err
	}
	if outcome.Succeeded {
		if err := progress.Set(ctx, serverops.StepVersion, serverops.CheckpointSuccess); err != nil {
			slog.WarnContext(ctx, "could not store the last validation step", "server_id", server.ID, "error", err)
		}
	}

	switch {
	case outcome.Message != "":
		return j.e15Fail(ctx, server, outcome.Message)
	case outcome.Succeeded:
		activity.append(ctx, "stdout", "Server validated.")
		activity.finish(ctx, 0)

		return nil
	case outcome.Retry:
		activity.append(ctx, "stdout", "Installed. Checking again in 30 seconds.")
		_, err := queue.Delay(30*time.Second).Dispatch(ctx, ValidateAndInstallServer{Server: *server, Attempts: j.Attempts + 1, ActivityID: j.ActivityID})
		if err != nil {
			return fmt.Errorf("queue the retry of server %d: %w", server.ID, err)
		}

		return nil
	default:
		return nil
	}
}

// e15Fail stores the message the user sees and clears the validating flag.
func (j ValidateAndInstallServer) e15Fail(ctx context.Context, server *models.Server, message string) error {
	if j.ActivityID != 0 {
		activity := j.openActivity(ctx)
		activity.append(ctx, "stderr", serverops.PlainMessage(message))
		activity.finish(ctx, 1)
	}
	if err := models.F14Update(ctx, server, db.Values{"validation_logs": message, "is_validating": false}); err != nil {
		return fmt.Errorf("store the validation log of server %d: %w", server.ID, err)
	}

	return nil
}

// openActivity opens the log of the page that follows this validation, or
// returns nil when the job has none.
func (j ValidateAndInstallServer) openActivity(ctx context.Context) *e15Activity {
	if j.ActivityID == 0 {
		return nil
	}

	return e15OpenActivity(ctx, j.ActivityID)
}

// e15ApplyProgress writes the flags and versions that the checks changed.
func e15ApplyProgress(ctx context.Context, server *models.Server, outcome serverops.InstallOutcome) error {
	if server.Settings == nil {
		return nil
	}
	if !outcome.Connected && server.Settings.IsReachable {
		if err := models.F14Update(ctx, server.Settings, db.Values{"is_reachable": false}); err != nil {
			return fmt.Errorf("mark server %d as unreachable: %w", server.ID, err)
		}
		server.Settings.IsReachable = false
		e15DispatchEvent(ctx, events.ServerReachabilityChanged{Server: server})
	}
	if outcome.Connected && !server.Settings.IsReachable {
		if err := models.F14Update(ctx, server.Settings, db.Values{"is_reachable": true}); err != nil {
			return fmt.Errorf("mark server %d as reachable: %w", server.ID, err)
		}
		server.Settings.IsReachable = true
		e15DispatchEvent(ctx, events.ServerReachabilityChanged{Server: server})
	}
	if outcome.DockerUsable != nil && server.Settings != nil && server.Settings.IsUsable != *outcome.DockerUsable {
		if err := models.F14Update(ctx, server.Settings, db.Values{"is_usable": *outcome.DockerUsable}); err != nil {
			return fmt.Errorf("set is_usable of server %d: %w", server.ID, err)
		}
	}
	if server.Settings != nil && outcome.VersionChecked {
		var dockerVersion any
		if outcome.DockerVersion != nil {
			dockerVersion = *outcome.DockerVersion
		}
		var composeVersion any
		if outcome.ComposeVersion != nil {
			composeVersion = *outcome.ComposeVersion
		}
		if err := models.F14Update(ctx, server.Settings, db.Values{
			"docker_version":             dockerVersion,
			"docker_version_checked_at":  time.Now(),
			"compose_version":            composeVersion,
			"compose_version_checked_at": time.Now(),
		}); err != nil {
			return fmt.Errorf("store the Docker version of server %d: %w", server.ID, err)
		}
	}

	return nil
}

// e15ServerValidated finishes a successful validation: it collects the server
// details and tells the UI. The proxy start belongs to E-14.
func e15ServerValidated(ctx context.Context, server *models.Server, exec serverops.Executor) error {
	if err := models.F14Update(ctx, server, db.Values{"is_validating": false}); err != nil {
		return fmt.Errorf("clear the validating flag of server %d: %w", server.ID, err)
	}
	// Every check passed, so the server works. The metadata is collected only from a working server, and the job
	// stores these flags only after this step.
	if err := e15MarkFunctional(ctx, server); err != nil {
		return err
	}
	if err := e15GatherServerMetadata(ctx, server, exec); err != nil {
		slog.WarnContext(ctx, "server metadata was not collected", "server_id", server.ID, "error", err)
	}

	e15DispatchEvent(ctx, events.ServerValidated{TeamID: &server.TeamID, ServerUUID: &server.UUID})
	e15DispatchEvent(ctx, events.ServerReachabilityChanged{Server: server})
	if server.IsSentinelEnabled() {
		if _, err := queue.Dispatch(ctx, CheckAndStartSentinel{Server: *server}); err != nil {
			slog.WarnContext(ctx, "could not queue the Sentinel check", "server_id", server.ID, "error", err)
		}
	}

	return nil
}

// e15MarkFunctional stores that the server is reachable and usable, when the checks that just passed say so.
func e15MarkFunctional(ctx context.Context, server *models.Server) error {
	values := e15FunctionalValues(server.Settings)
	if len(values) == 0 {
		return nil
	}
	if err := models.F14Update(ctx, server.Settings, values); err != nil {
		return fmt.Errorf("mark server %d as reachable and usable: %w", server.ID, err)
	}
	server.Settings.IsReachable = true
	server.Settings.IsUsable = true

	return nil
}

// e15FunctionalValues are the flags that still say a validated server does not work.
func e15FunctionalValues(settings *models.ServerSetting) db.Values {
	values := db.Values{}
	if settings == nil {
		return values
	}
	if !settings.IsReachable {
		values["is_reachable"] = true
	}
	if !settings.IsUsable {
		values["is_usable"] = true
	}

	return values
}

// e15DispatchEvent sends a domain event. A broadcast that fails does not fail
// the job.
func e15DispatchEvent(ctx context.Context, domainEvent any) {
	if err := event.Dispatch(ctx, domainEvent); err != nil {
		slog.WarnContext(ctx, "event dispatch failed", "error", err)
	}
}

// e15SSHExecutor is the serverops.Executor of a real server.
type e15SSHExecutor struct {
	runner *ssh.Runner
	target ssh.Target
}

func (e e15SSHExecutor) Execute(ctx context.Context, commands []string, options serverops.ExecOptions) (string, error) {
	result, err := e.runner.Run(ctx, e.target, commands, ssh.RunOptions{
		NoSudo:              options.NoSudo,
		DisableMultiplexing: options.DisableMultiplexing,
		MaxAttempts:         options.MaxAttempts,
	})

	return result.Stdout, err
}

// e15SSHTarget maps a server row to the connection that the SSH runner needs.
func e15SSHTarget(server *models.Server, keyPath string) ssh.Target {
	target := ssh.Target{
		UUID:    server.UUID,
		Host:    server.IP,
		Port:    int(server.Port),
		User:    server.User,
		KeyPath: keyPath,
	}
	if server.Settings != nil {
		if server.Settings.SSHHostKey != nil {
			target.HostKey = *server.Settings.SSHHostKey
		}
		target.CloudflareTunnel = server.Settings.IsCloudflareTunnel
		target.HostKeyCheckDisabled = server.Settings.IsSSHHostKeyCheckDisabled
		target.HostKeyCheckEnforced = server.Settings.IsSSHHostKeyCheckEnforced
		target.ForceDisabled = server.Settings.ForceDisabled
	}

	return target
}

// e15EnsureKeyFile writes the private key of the server to the key directory
// when it is not there yet, as refresh_server_connection() does in PHP, and
// returns its path.
func e15EnsureKeyFile(server *models.Server) (string, error) {
	path := filepath.Join(ssh.DefaultKeysDir, strconv.FormatInt(server.PrivateKeyID, 10))
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path, nil
	}
	if server.PrivateKey == nil || server.PrivateKey.PrivateKey == nil || server.PrivateKey.PrivateKey.Value == "" {
		return "", fmt.Errorf("server %d has no private key", server.ID)
	}
	if err := os.MkdirAll(ssh.DefaultKeysDir, 0o700); err != nil {
		return "", fmt.Errorf("create the key directory: %w", err)
	}
	if err := os.WriteFile(path, []byte(server.PrivateKey.PrivateKey.Value), 0o600); err != nil {
		return "", fmt.Errorf("write the key of server %d: %w", server.ID, err)
	}

	return path, nil
}

// e15HasCACertificate reports whether the server has its CA certificate row.
func e15HasCACertificate(server *models.Server) bool {
	for _, certificate := range server.SSLCertificates {
		if certificate.IsCaCertificate {
			return true
		}
	}

	return false
}

// e15EnsureCACertificate creates the CA certificate, stores it, and writes it
// to the server so its databases can sign their certificates.
func e15EnsureCACertificate(ctx context.Context, server *models.Server, exec serverops.Executor) error {
	if e15HasCACertificate(server) {
		return nil
	}

	certificatePEM, privateKeyPEM, err := e15GenerateCACertificate()
	if err != nil {
		return fmt.Errorf("generate the CA certificate of server %d: %w", server.ID, err)
	}

	certificate := models.SslCertificate{
		ServerID:        server.ID,
		CommonName:      "Coolify CA Certificate",
		ValidUntil:      time.Now().AddDate(0, 0, 10*365),
		IsCaCertificate: true,
		SSLCertificate:  &crypt.Encrypted[string]{Value: certificatePEM},
		SSLPrivateKey:   &crypt.Encrypted[string]{Value: privateKeyPEM},
	}
	if err := model.Create(ctx, &certificate); err != nil {
		return fmt.Errorf("store the CA certificate of server %d: %w", server.ID, err)
	}
	server.SSLCertificates = append(server.SSLCertificates, certificate)

	_, err = exec.Execute(ctx, e15CACertificateFileCommands(certificatePEM), serverops.ExecOptions{})
	if err != nil {
		return fmt.Errorf("write the CA certificate of server %d: %w", server.ID, err)
	}

	return nil
}
