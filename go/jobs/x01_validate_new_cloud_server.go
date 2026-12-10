package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/serverops"
	"app/internal/ssh"
	"app/models"
)

const (
	// x01MaxAttempts is MAX_ATTEMPTS of the PHP job.
	x01MaxAttempts = 40
	// x01RetryDelay is RETRY_DELAY_SECONDS of the PHP job.
	x01RetryDelay = 30 * time.Second
)

// x01StartTimeoutMessage is the log the job stores after the last attempt. The
// PHP job derives the minutes from its attempt limit and retry delay.
var x01StartTimeoutMessage = fmt.Sprintf(
	"The server did not start or accept SSH connections within %d minutes after it was created. Validate it manually.",
	int(x01MaxAttempts*x01RetryDelay/time.Minute),
)

// x01CloudServerState reads the state of a cloud server from its provider. A
// test replaces it to answer without HTTP.
var x01CloudServerState = func(ctx context.Context, server *models.Server) (*string, error) {
	return server.RefreshCloudProviderState(ctx)
}

// ValidateNewCloudServer waits until a server that Coolify created at a cloud
// provider is running and accepts SSH, then validates it and installs Docker.
// It is the Go port of ValidateNewCloudServerJob: each attempt re-reads the
// provider state and queues itself again after 30 seconds.
type ValidateNewCloudServer struct {
	Server  models.Server `queue:"model"`
	Attempt int
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serverops.Executor `json:"-"`
}

// JobOptions route the job to the high queue, as the PHP job does. The job
// makes one attempt and queues the next one itself, so it is not retried.
func (ValidateNewCloudServer) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 60 * time.Second}
}

func (j ValidateNewCloudServer) Handle(ctx context.Context) error {
	attempt := j.Attempt
	if attempt < 1 {
		attempt = 1
	}

	server := &j.Server
	if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
		return fmt.Errorf("load server %d: %w", server.ID, err)
	}

	// A server that is already validating, functional, or the archive of a
	// transferred server needs no wait.
	if !server.CanBeValidated() || server.IsValidating || server.IsFunctional() {
		return nil
	}

	if j.x01Ready(ctx, server) {
		if _, err := queue.Dispatch(ctx, ValidateAndInstallServer{Server: *server}); err != nil {
			return fmt.Errorf("queue the validation of server %d: %w", server.ID, err)
		}

		return nil
	}

	if attempt >= x01MaxAttempts {
		if err := models.F14Update(ctx, server, db.Values{"validation_logs": x01StartTimeoutMessage}); err != nil {
			return fmt.Errorf("store the start timeout of server %d: %w", server.ID, err)
		}

		return nil
	}

	if _, err := queue.Delay(x01RetryDelay).Dispatch(ctx, ValidateNewCloudServer{
		Server:  *server,
		Attempt: attempt + 1,
	}); err != nil {
		return fmt.Errorf("queue the retry of server %d: %w", server.ID, err)
	}

	return nil
}

// x01Ready reports whether the cloud server started and answers SSH. A provider
// or connection error means it is not ready yet; the next attempt checks again.
func (j ValidateNewCloudServer) x01Ready(ctx context.Context, server *models.Server) bool {
	status, err := x01CloudServerState(ctx, server)
	if err != nil {
		slog.DebugContext(ctx, "cloud server state is unavailable",
			"server_id", server.ID,
			"error", err)

		return false
	}
	if status == nil || (*status != "running" && *status != "active") {
		return false
	}
	if server.HasPlaceholderIP() {
		return false
	}

	exec := j.Exec
	if exec == nil {
		sshExec, err := x01SSHExecutor(server)
		if err != nil {
			slog.DebugContext(ctx, "the SSH connection of the new cloud server cannot be opened",
				"server_id", server.ID,
				"error", err)

			return false
		}
		exec = sshExec
	}

	return serverops.ValidateConnection(ctx, exec) == nil
}

// x01SSHExecutor builds the transport of a server whose row is already loaded
// with its settings and private key.
func x01SSHExecutor(server *models.Server) (serverops.Executor, error) {
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return e15SSHExecutor{runner: ssh.NewRunner(ssh.DefaultOptions()), target: e15SSHTarget(server, keyPath)}, nil
}
