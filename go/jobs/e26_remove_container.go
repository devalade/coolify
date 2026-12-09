package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/resourceops"
	"app/internal/ssh"
	"app/models"
)

// RemoveContainer is App\Jobs\RemoveContainerJob: it removes one container after
// a stop or a rolling update left it behind. The removal tolerates a container
// that is already gone, and it is bounded by the host timeout tool.
type RemoveContainer struct {
	ServerID      int64
	ContainerName string
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec resourceops.Transport `json:"-"`
}

// JobOptions matches the PHP job: three tries, 90 seconds, and the 5 and 15
// minute backoff.
func (RemoveContainer) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "go-high",
		Tries:   3,
		Timeout: 90 * time.Second,
		Backoff: []time.Duration{300 * time.Second, 900 * time.Second},
	}
}

// Handle removes the container, or records a warning when the removal fails
// after its last try.
func (j RemoveContainer) Handle(ctx context.Context) error {
	server, err := model.Query[models.Server]().With("settings", "private_key").Find(ctx, j.ServerID)
	if err != nil {
		return fmt.Errorf("load server %d: %w", j.ServerID, err)
	}

	transport := j.Exec
	if transport == nil {
		transport, err = e26SSHTransportFor(&server)
		if err != nil {
			return err
		}
	}

	remoteServer := e26RemoteServer(&server)
	if err := resourceops.RemoveContainer(ctx, transport, remoteServer, j.ContainerName, 60, 10); err != nil {
		slog.WarnContext(ctx, "deferred container removal failed",
			"server_id", j.ServerID, "container", j.ContainerName, "error", err)

		return err
	}

	return nil
}

// e26SSHTransport runs a resource batch over SSH, which also applies the sudo
// prefix of a non-root server.
type e26SSHTransport struct {
	runner *ssh.Runner
	target ssh.Target
}

// Run runs the lines as one batch.
func (t e26SSHTransport) Run(ctx context.Context, lines []string) (string, error) {
	if len(lines) == 0 {
		return "", nil
	}
	result, err := t.runner.Run(ctx, t.target, lines, ssh.RunOptions{})

	return result.Stdout, err
}

// WriteFile writes a file through the batch transport. A delete does not write
// files; the method exists so the service target can reuse this value.
func (t e26SSHTransport) WriteFile(_ context.Context, _, _ string) error {
	return nil
}

func e26SSHTransportFor(server *models.Server) (resourceops.Transport, error) {
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return e26SSHTransport{
		runner: ssh.NewRunner(ssh.DefaultOptions()),
		target: e15SSHTarget(server, keyPath),
	}, nil
}

// e26RemoteServer is the transport view of a server.
func e26RemoteServer(server *models.Server) resourceops.Server {
	if server == nil {
		return resourceops.Server{IsFunctional: false}
	}
	dockerVersion := (*string)(nil)
	settings := server.Settings
	if settings == nil {
		settings = &models.ServerSetting{}
	}
	dockerVersion = settings.DockerVersion

	return resourceops.Server{
		ID:            server.ID,
		UUID:          server.UUID,
		Name:          server.Name,
		IP:            server.IP,
		User:          server.User,
		DockerVersion: dockerVersion,
		IsFunctional:  server.IsFunctional(),
		IsSwarm:       server.IsSwarm(),
	}
}
