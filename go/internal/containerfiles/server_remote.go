package containerfiles

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/ssh"
	"app/models"
)

// TargetForServer is the SSH target of a server, with its private key file and
// host key settings.
func TargetForServer(ctx context.Context, server *models.Server) (ssh.Target, error) {
	key, err := model.Find[models.PrivateKey](ctx, server.PrivateKeyID)
	if err != nil {
		return ssh.Target{}, fmt.Errorf("load the private key of server %d: %w", server.ID, err)
	}
	settings, err := serverSettings(ctx, server)
	if err != nil {
		return ssh.Target{}, err
	}

	user := strings.TrimSpace(server.User)
	if user == "" {
		user = "root"
	}
	target := ssh.Target{
		UUID:    server.UUID,
		Host:    server.IP,
		Port:    int(server.Port),
		User:    user,
		KeyPath: filepath.Join(ssh.DefaultKeysDir, "ssh_key@"+key.UUID),
	}
	if settings != nil {
		if settings.SSHHostKey != nil {
			target.HostKey = strings.TrimSpace(*settings.SSHHostKey)
		}
		target.CloudflareTunnel = settings.IsCloudflareTunnel
		target.HostKeyCheckDisabled = settings.IsSSHHostKeyCheckDisabled
		target.HostKeyCheckEnforced = settings.IsSSHHostKeyCheckEnforced
		target.ForceDisabled = settings.ForceDisabled
	}

	return target, nil
}

func serverSettings(ctx context.Context, server *models.Server) (*models.ServerSetting, error) {
	if server.Settings != nil {
		return server.Settings, nil
	}
	settings, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
	}
	server.Settings = &settings

	return &settings, nil
}

// RemoteForServer opens the SSH transport of a server with the default limits.
func RemoteForServer(ctx context.Context, server *models.Server) (Remote, error) {
	target, err := TargetForServer(ctx, server)
	if err != nil {
		return nil, err
	}

	return SSHRunner{Runner: ssh.NewRunner(ssh.DefaultOptions()), Target: target}, nil
}
