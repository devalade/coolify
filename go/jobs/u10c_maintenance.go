package jobs

// U-10c: HasMaintenancePage::syncMaintenancePage(). Maintenance mode, a start
// of the service, a deployment and the deletion of a resource call it, so the
// proxy of every server of the resource shows the maintenance page (or stops
// showing it).

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/serveractions"
	"app/models"
	"app/services"
)

// MaintenanceExecutorOverride replaces the SSH transport of the maintenance
// sync. A test sets it to record the files and commands that PHP sends.
var MaintenanceExecutorOverride func(ctx context.Context, server *models.Server) (serveractions.Executor, error)

func maintenanceExecutorFor(ctx context.Context, server *models.Server) (serveractions.Executor, error) {
	if MaintenanceExecutorOverride != nil {
		return MaintenanceExecutorOverride(ctx, server)
	}

	return e17ExecutorFor(server)
}

// SyncMaintenanceServers applies the maintenance state on each functional
// server, as syncMaintenancePage() does. The first failure stops the sync.
func SyncMaintenanceServers(ctx context.Context, servers []models.Server) error {
	for index := range servers {
		server := &servers[index]
		if err := model.LoadMissing(ctx, server, "settings", "private_key"); err != nil {
			return fmt.Errorf("load server %d: %w", server.ID, err)
		}
		if !server.IsFunctional() {
			continue
		}
		if err := setupMaintenancePages(ctx, server); err != nil {
			return err
		}
	}

	return nil
}

// setupMaintenancePages is Server::setupMaintenancePages().
func setupMaintenancePages(ctx context.Context, server *models.Server) error {
	exec, err := maintenanceExecutorFor(ctx, server)
	if err != nil {
		return err
	}

	return SetupServerMaintenancePages(ctx, exec, server)
}

// SetupServerMaintenancePages writes the maintenance pages of a server over a
// given transport.
func SetupServerMaintenancePages(ctx context.Context, exec serveractions.Executor, server *models.Server) error {
	resources, err := serveractions.LoadMaintenanceResources(ctx, server)
	if err != nil {
		return err
	}
	options := serveractions.NewProxyPagesOptions(ctx, server, u14JobBaseConfigPath(), services.From(ctx).Billing.IsCloud())
	if err := serveractions.SetupMaintenancePages(ctx, exec, server, resources, options); err != nil {
		return fmt.Errorf("write the maintenance pages of server %d: %w", server.ID, err)
	}

	return nil
}

// SyncApplicationMaintenancePage is syncMaintenancePage() of an application:
// its server and its additional servers.
func SyncApplicationMaintenancePage(ctx context.Context, application *models.Application) error {
	servers, err := application.MaintenanceServers(ctx)
	if err != nil {
		return err
	}

	return SyncMaintenanceServers(ctx, servers)
}

// SyncServiceMaintenancePage is syncMaintenancePage() of a service: its server.
func SyncServiceMaintenancePage(ctx context.Context, service *models.Service) error {
	servers, err := ServiceMaintenanceServers(ctx, service)
	if err != nil {
		return err
	}

	return SyncMaintenanceServers(ctx, servers)
}

// ServiceMaintenanceServers is Service::maintenanceServers().
func ServiceMaintenanceServers(ctx context.Context, service *models.Service) ([]models.Server, error) {
	if service.ServerID == nil {
		return nil, nil
	}
	server, err := model.Query[models.Server]().With("settings").Find(ctx, *service.ServerID)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the server of service %s: %w", service.UUID, err)
	}

	return []models.Server{server}, nil
}
