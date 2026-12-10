package commands

// J-06: CleanupUnreachableServers is the Go port of
// cleanup:unreachable-servers. A server that stayed unreachable for a week is
// taken out of service: on Cloud its address is replaced, elsewhere Coolify
// stops scheduling it.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/ssh"
	"app/models"
)

// j06UnreachableNotification is the notification class whose throttle marks a
// server as reported unreachable.
const j06UnreachableNotification = `App\Notifications\Server\Unreachable`

// CleanupUnreachableServers disables the servers that stayed unreachable.
type CleanupUnreachableServers struct{}

func (*CleanupUnreachableServers) Name() string { return "cleanup:unreachable-servers" }

func (*CleanupUnreachableServers) Description() string {
	return "Cleanup Unreachable Servers (7 days)"
}

func (c *CleanupUnreachableServers) Run(ctx context.Context, con *console.Console) error {
	con.Line("Running unreachable server cleanup...")

	cutoff := time.Now().AddDate(0, 0, -7)

	// The localhost server is the Coolify host itself, so the cleanup never
	// touches it.
	servers, err := model.Query[models.Server]().
		With("settings").
		WhereNe("id", 0).
		WhereGe("unreachable_count", 3).
		WhereLt("updated_at", cutoff).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the unreachable servers: %w", err)
	}
	if len(servers) == 0 {
		return nil
	}

	ids := make([]int64, 0, len(servers))
	for index := range servers {
		ids = append(ids, servers[index].ID)
	}
	reported, err := model.Query[models.NotificationThrottle]().
		WhereEq("notifiable_type", models.ServerMorphName).
		WhereEq("notification", j06UnreachableNotification).
		WhereIn("notifiable_id", ids).
		Pluck[int64](ctx, "notifiable_id")
	if err != nil {
		return fmt.Errorf("list the unreachable notifications: %w", err)
	}
	wasReported := make(map[int64]bool, len(reported))
	for _, id := range reported {
		wasReported[id] = true
	}

	cloud := j06IsCloud(ctx)
	for index := range servers {
		server := &servers[index]
		if !wasReported[server.ID] {
			continue
		}

		con.Linef("Cleanup unreachable server (%d) with name %s", server.ID, server.Name)

		if cloud {
			if _, err := model.Query[models.Server]().WhereEq("id", server.ID).Update(ctx, db.Values{"ip": "1.2.3.4"}); err != nil {
				return fmt.Errorf("replace the address of server %d: %w", server.ID, err)
			}

			continue
		}

		if err := j06ForceDisableServer(ctx, server); err != nil {
			return err
		}
	}

	return nil
}

// j06ForceDisableServer is Server::forceDisableServer(): stop scheduling the
// server and drop its cached connection key.
func j06ForceDisableServer(ctx context.Context, server *models.Server) error {
	if server.Settings == nil {
		loaded, err := model.Query[models.ServerSetting]().WhereEq("server_id", server.ID).First(ctx)
		if err != nil {
			return fmt.Errorf("load the settings of server %d: %w", server.ID, err)
		}
		server.Settings = &loaded
	}

	if err := models.F14Update(ctx, server.Settings, db.Values{"force_disabled": true}); err != nil {
		return fmt.Errorf("disable server %d: %w", server.ID, err)
	}

	// The key file of the SSH connection, as Storage::disk('ssh-keys') holds
	// it. A missing file is fine.
	keyFile := filepath.Join(ssh.DefaultKeysDir, "id.root@"+server.UUID)
	if err := os.Remove(keyFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove the connection key of server %d: %w", server.ID, err)
	}

	return nil
}
