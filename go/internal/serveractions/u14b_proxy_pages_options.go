package serveractions

import (
	"context"
	"fmt"

	"go.laravel.com/db"

	"app/models"
)

// NewProxyPagesOptions reads the instance settings that the dashboard routes
// use and wires the maintenance lookup of the server.
func NewProxyPagesOptions(ctx context.Context, server *models.Server, baseConfigPath string, isCloud bool) ProxyPagesOptions {
	options := ProxyPagesOptions{
		BaseConfigPath: baseConfigPath,
		IsCloud:        isCloud,
		HasMaintenanceResources: func(ctx context.Context) (bool, error) {
			return HasMaintenanceResources(ctx, server)
		},
	}
	if settings, err := models.InstanceSettingsFor(ctx); err == nil && settings != nil {
		if settings.FQDN != nil {
			options.InstanceFQDN = *settings.FQDN
		}
		options.ForceHTTPS = settings.IsDashboardForceHTTPSEnabled
	}

	return options
}

// HasMaintenanceResources is Server::maintenanceResources()->isNotEmpty():
// applications and services of the server that are in maintenance mode, on a
// standalone Traefik or Caddy proxy.
func HasMaintenanceResources(ctx context.Context, server *models.Server) (bool, error) {
	if server.IsSwarm() || (server.ProxyType() != models.ProxyTraefik && server.ProxyType() != models.ProxyCaddy) {
		return false, nil
	}
	serviceCount, err := db.Table("services").
		WhereEq("server_id", server.ID).
		WhereEq("is_maintenance_enabled", true).
		Count(ctx)
	if err != nil {
		return false, fmt.Errorf("count the services of server %d in maintenance mode: %w", server.ID, err)
	}
	if serviceCount > 0 {
		return true, nil
	}
	for _, destination := range []struct{ table, morph string }{
		{"standalone_dockers", models.StandaloneDockerMorphName},
		{"swarm_dockers", `App\Models\SwarmDocker`},
	} {
		ids, err := db.Table(destination.table).WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
		if err != nil {
			return false, fmt.Errorf("list the %s of server %d: %w", destination.table, server.ID, err)
		}
		if len(ids) == 0 {
			continue
		}
		applications, err := db.Table("applications").
			WhereEq("destination_type", destination.morph).
			WhereIn("destination_id", ids).
			WhereEq("is_maintenance_enabled", true).
			Count(ctx)
		if err != nil {
			return false, fmt.Errorf("count the applications of server %d in maintenance mode: %w", server.ID, err)
		}
		if applications > 0 {
			return true, nil
		}
	}

	return false, nil
}
