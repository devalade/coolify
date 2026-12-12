package serveractions

import (
	"context"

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
// standalone Traefik or Caddy proxy. The error page container stays while one
// exists.
func HasMaintenanceResources(ctx context.Context, server *models.Server) (bool, error) {
	resources, err := LoadMaintenanceResources(ctx, server)

	return len(resources) > 0, err
}
