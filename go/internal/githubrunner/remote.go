package githubrunner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"go.laravel.com/model"

	"app/internal/git"
	"app/internal/ssh"
	"app/models"
)

// NewAPI builds the GitHub client of an App from its installation key. The key
// must belong to the team of the App, as githubAppPrivateKey() checks.
func NewAPI(ctx context.Context, app *models.GithubApp, now time.Time) (*API, error) {
	if app.PrivateKeyID == nil || *app.PrivateKeyID == 0 {
		return nil, errors.New("Private key not found for this GitHub App.")
	}
	key, err := model.Find[models.PrivateKey](ctx, *app.PrivateKeyID)
	if err != nil {
		if isNotFound(err) {
			return nil, errors.New("Private key not found for this GitHub App.")
		}

		return nil, fmt.Errorf("load the private key of %s: %w", app.Name, err)
	}
	if key.TeamID != app.TeamID {
		return nil, errors.New("Private key not found for this GitHub App.")
	}

	client := git.NewClient()

	return &API{Client: client, HTTP: client.HTTP, App: app, Key: &key, Now: now}, nil
}

// SSHRunner is the Remote of the jobs: it connects to the server with its
// private key and runs one batch.
type SSHRunner struct {
	Runner *ssh.Runner
}

// NewSSHRunner builds the SSH transport with the configured timeouts.
func NewSSHRunner() *SSHRunner {
	return &SSHRunner{Runner: ssh.NewRunner(ssh.DefaultOptions())}
}

// Run loads the key of the server, writes it to a temporary file only the
// current user reads, and runs the batch like instant_remote_process().
func (r *SSHRunner) Run(ctx context.Context, server *models.Server, commands []string) (ssh.Result, error) {
	if len(commands) == 0 {
		return ssh.Result{}, nil
	}

	key, err := model.Find[models.PrivateKey](ctx, server.PrivateKeyID)
	if err != nil {
		return ssh.Result{}, fmt.Errorf("load the private key of server %d: %w", server.ID, err)
	}
	if key.PrivateKey == nil || key.PrivateKey.Value == "" {
		return ssh.Result{}, fmt.Errorf("server %d has no private key", server.ID)
	}

	file, err := os.CreateTemp("", "coolify-ssh-key-*")
	if err != nil {
		return ssh.Result{}, fmt.Errorf("create the key file of server %d: %w", server.ID, err)
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(0o600); err != nil {
		file.Close()

		return ssh.Result{}, fmt.Errorf("protect the key file of server %d: %w", server.ID, err)
	}
	if _, err := file.WriteString(models.FormatPrivateKey(key.PrivateKey.Value)); err != nil {
		file.Close()

		return ssh.Result{}, fmt.Errorf("write the key file of server %d: %w", server.ID, err)
	}
	if err := file.Close(); err != nil {
		return ssh.Result{}, fmt.Errorf("close the key file of server %d: %w", server.ID, err)
	}

	target, err := ServerTarget(ctx, server, file.Name())
	if err != nil {
		return ssh.Result{}, err
	}

	return r.Runner.Run(ctx, target, commands, ssh.RunOptions{})
}

// ServerTarget is the SSH connection of a server with its pinned host key.
func ServerTarget(ctx context.Context, server *models.Server, keyPath string) (ssh.Target, error) {
	target := ssh.Target{
		UUID:    server.UUID,
		Host:    server.IP,
		Port:    int(server.Port),
		User:    server.User,
		KeyPath: keyPath,
	}

	settings := server.Settings
	if settings == nil {
		loaded, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
		if err == nil {
			settings = &loaded
		} else if !isNotFound(err) {
			return ssh.Target{}, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
		}
	}
	if settings != nil {
		target.HostKey = deref(settings.SSHHostKey)
		target.CloudflareTunnel = settings.IsCloudflareTunnel
		target.HostKeyCheckDisabled = settings.IsSSHHostKeyCheckDisabled
		target.HostKeyCheckEnforced = settings.IsSSHHostKeyCheckEnforced
	}
	if server.IsTransferredAway() {
		target.ForceDisabled = true
	}

	return target, nil
}
