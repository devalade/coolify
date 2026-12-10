package servers

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/serverops"
	"app/internal/ssh"
	"app/models"
)

// U13PrivateKeyPageProps are the props of the private key screen.
type U13PrivateKeyPageProps struct {
	Server       U13ServerSummary      `json:"server"`
	PrivateKeys  []U13PrivateKeyOption `json:"privateKeys"`
	CanManage    bool                  `json:"canManage"`
	CanCreateKey bool                  `json:"canCreateKey"`
}

// U13PrivateKeyShow answers GET /server/{server_uuid}/private-key, the screen of
// App\Livewire\Server\PrivateKey\Show.
func U13PrivateKeyShow(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}

	// A key created on this screen only becomes the key of the server through
	// "Use this key", so the screen keeps showing the current key as active.
	_, _ = r.Session().Pull[int64](u13SelectedKeySessionKey)
	keys, err := u13PrivateKeyOptions(r, server.TeamID, server.PrivateKeyID)
	if err != nil {
		return web.Fail(err)
	}
	canManage, err := u13CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Server/PrivateKey", inertia.Props{
		"server":       u13Summary(server),
		"privateKeys":  keys,
		"canManage":    canManage,
		"canCreateKey": canManage,
	})
}

// U13UsePrivateKeyRequest is the "Use this key" form.
type U13UsePrivateKeyRequest struct {
	PrivateKeyID *int64 `json:"private_key_id"`
}

func (f *U13UsePrivateKeyRequest) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.PrivateKeyID, rule.Required),
	)
}

// U13PrivateKeyUpdate answers POST /server/{server_uuid}/private-key: switch the
// key of the server and check that the new key connects.
func U13PrivateKeyUpdate(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := u13RequireManage(r, server); response != nil {
		return response
	}
	if server.IsTransferredAway() {
		u13FlashToast(r, "error", "The private key of a transferred server cannot be changed.")

		return web.Back()
	}

	form, err := r.Validate[U13UsePrivateKeyRequest]()
	if err != nil {
		return web.Fail(err)
	}
	key, err := u13FindPrivateKey(r.Context(), server.TeamID, *form.PrivateKeyID)
	if err != nil {
		return web.Fail(err)
	}
	if key == nil {
		u13FlashToast(r, "error", "You are not allowed to use this private key.")

		return web.Back()
	}

	previous := server.PrivateKeyID
	if err := models.F14Update(r.Context(), server, db.Values{"private_key_id": key.ID}); err != nil {
		return web.Fail(fmt.Errorf("set private key %d on server %d: %w", key.ID, server.ID, err))
	}
	server.PrivateKey = key
	server.PrivateKeyID = key.ID

	if server.Settings != nil && server.Settings.IsReachable {
		if err := u13CheckConnection(r.Context(), server); err != nil {
			if revertErr := models.F14Update(r.Context(), server, db.Values{"private_key_id": previous}); revertErr != nil {
				return web.Fail(fmt.Errorf("restore private key %d on server %d: %w", previous, server.ID, revertErr))
			}
			u13FlashToast(r, "error", u13UnreachableMessage(err))

			return web.Back()
		}
	}
	u13FlashToast(r, "success", "Private key updated successfully.")

	return web.Back()
}

// U13PrivateKeyCheck answers POST /server/{server_uuid}/private-key/check.
func U13PrivateKeyCheck(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if response := u13RequireManage(r, server); response != nil {
		return response
	}

	if err := u13CheckConnection(r.Context(), server); err != nil {
		u13FlashToast(r, "error", u13UnreachableMessage(err))

		return web.Back()
	}
	u13FlashToast(r, "success", "Server is reachable.")

	return web.Back()
}

// u13UnreachableMessage is the plain text of the PHP unreachableMessage.
func u13UnreachableMessage(err error) string {
	return serverops.PlainMessage(serverops.ReachabilityMessage(err, "underline"))
}

// u13CheckConnection opens one SSH session on the server, as
// Server::validateConnection does.
func u13CheckConnection(ctx context.Context, server *models.Server) error {
	target, runner, err := u13SSHTarget(ctx, server)
	if err != nil {
		return err
	}
	_, err = runner.Run(ctx, target, []string{"ls /"}, ssh.RunOptions{
		DisableMultiplexing: true,
		MaxAttempts:         1,
	})

	return err
}

// u13RunCommands runs one batch of commands on the server.
func u13RunCommands(ctx context.Context, server *models.Server, commands []string) error {
	target, runner, err := u13SSHTarget(ctx, server)
	if err != nil {
		return err
	}
	_, err = runner.Run(ctx, target, commands, ssh.RunOptions{MaxAttempts: 1})

	return err
}

// u13SSHTarget builds the connection of a server from its row, and writes its
// key where the runner reads it when the file is missing.
func u13SSHTarget(ctx context.Context, server *models.Server) (ssh.Target, *ssh.Runner, error) {
	if server.PrivateKey == nil || server.PrivateKey.PrivateKey == nil || server.PrivateKey.PrivateKey.Value == "" {
		return ssh.Target{}, nil, fmt.Errorf("server %d has no private key", server.ID)
	}
	directory := u13KeysDir(ctx)
	path := filepath.Join(directory, "ssh_key@"+server.PrivateKey.UUID)
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return ssh.Target{}, nil, fmt.Errorf("create the SSH key directory: %w", err)
		}
		if err := os.WriteFile(path, []byte(server.PrivateKey.PrivateKey.Value), 0o600); err != nil {
			return ssh.Target{}, nil, fmt.Errorf("write the key of server %d: %w", server.ID, err)
		}
	}

	target := ssh.Target{
		UUID:    server.UUID,
		Host:    server.IP,
		Port:    int(server.Port),
		User:    server.User,
		KeyPath: path,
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

	return target, ssh.NewRunner(ssh.DefaultOptions()), nil
}
