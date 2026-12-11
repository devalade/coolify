package jobs

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"go.laravel.com/model"

	"app/internal/remotefs"
	"app/internal/ssh"
	"app/internal/volumeops"
	"app/models"
)

// e19SSHExecutor runs the command batches of the volume engine over SSH. It
// returns the stderr and exit code of a failed command, so the recovery can
// tell an unreachable server from a command that failed.
type e19SSHExecutor struct {
	runner  *ssh.Runner
	target  ssh.Target
	timeout time.Duration
}

func (e e19SSHExecutor) Run(ctx context.Context, lines []string) (string, error) {
	result, err := e.runner.Run(ctx, e.target, lines, ssh.RunOptions{Timeout: e.timeout, DisableMultiplexing: true})

	return e19Result(result, err)
}

func (e e19SSHExecutor) RunInput(ctx context.Context, command, input string) (string, error) {
	result, err := e.runner.RunCommand(ctx, e.target, command, input, ssh.RunOptions{Timeout: e.timeout, DisableMultiplexing: true})

	return e19Result(result, err)
}

func e19Result(result ssh.Result, err error) (string, error) {
	if err != nil {
		if result.ExitCode != 0 {
			return result.Stdout, &ssh.CommandError{ExitCode: result.ExitCode, Stderr: result.Stderr}
		}

		return result.Stdout, err
	}

	return result.Stdout, nil
}

// e19Server loads a server with the rows that its SSH connection needs.
func e19Server(ctx context.Context, id int64) (*models.Server, error) {
	server, err := model.Query[models.Server]().WhereEq("id", id).With("settings", "private_key").First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load server %d: %w", id, err)
	}
	if server.PrivateKey == nil || server.PrivateKey.PrivateKey == nil {
		return nil, fmt.Errorf("server %d has no private key", id)
	}

	return &server, nil
}

// e19ExecutorFor opens the remote transport of a server.
func e19ExecutorFor(server *models.Server, timeout time.Duration) (volumeops.Executor, error) {
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return e19SSHExecutor{
		runner:  ssh.NewRunner(ssh.DefaultOptions()),
		target:  e15SSHTarget(server, keyPath),
		timeout: timeout,
	}, nil
}

// e19RemoteFilesystem is the part of an SFTP storage that a clone uses.
type e19RemoteFilesystem interface {
	Download(ctx context.Context, path string, dst io.Writer, maxBytes int64) error
	WriteStream(ctx context.Context, path string, src io.Reader) error
	Close() error
}

// e19NewSFTP opens an SFTP connection to a managed server. The clone archive
// travels over SFTP instead of the scp call of the PHP job.
func e19NewSFTP(server *models.Server) (e19RemoteFilesystem, error) {
	options := remotefs.SFTPOptions{
		Host:       server.IP,
		Address:    server.IP,
		Port:       int(server.Port),
		Username:   server.User,
		PrivateKey: server.PrivateKey.PrivateKey.Value,
		Root:       "/",
	}
	if server.Settings != nil && server.Settings.SSHHostKey != nil {
		options.PinnedHostKey = *server.Settings.SSHHostKey
	}

	return remotefs.NewSFTP(options), nil
}

// e19SFTPTransfer moves the clone archive between a server and the Coolify
// host.
type e19SFTPTransfer struct {
	server *models.Server
}

func (t e19SFTPTransfer) Download(ctx context.Context, remotePath, localPath string) error {
	filesystem, err := e19NewSFTP(t.server)
	if err != nil {
		return err
	}
	defer filesystem.Close()

	file, err := os.Create(localPath)
	if err != nil {
		return fmt.Errorf("create the local clone archive: %w", err)
	}
	defer file.Close()

	if err := filesystem.Download(ctx, remotePath, file, 0); err != nil {
		return fmt.Errorf("download the clone archive: %w", err)
	}

	return nil
}

func (t e19SFTPTransfer) Upload(ctx context.Context, localPath, remotePath string) error {
	filesystem, err := e19NewSFTP(t.server)
	if err != nil {
		return err
	}
	defer filesystem.Close()

	file, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("open the local clone archive: %w", err)
	}
	defer file.Close()

	if err := filesystem.WriteStream(ctx, remotePath, file); err != nil {
		return fmt.Errorf("upload the clone archive: %w", err)
	}

	return nil
}
