package applications

// U-10: the maintenance screen of an application, ported from
// App\Livewire\Project\Shared\Maintenance and the HasMaintenancePage trait. The
// screen turns maintenance mode on and off and stores the custom page HTML.
// Each change that the proxy shows is written to the servers of the application
// right away, as syncMaintenancePage() does.

import (
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/jobs"
	"app/models"
	"app/policies"
)

// U10MaintenancePageMaxBytes is Server::PROXY_ERROR_PAGE_MAX_BYTES.
const U10MaintenancePageMaxBytes = 1048576

// U10MaintenanceProps is the maintenance screen of an application or a service.
type U10MaintenanceProps struct {
	IsSupported     bool   `json:"isSupported"`
	IsEnabled       bool   `json:"isEnabled"`
	Page            string `json:"page"`
	CanUpdate       bool   `json:"canUpdate"`
	MaxBytes        int    `json:"maxBytes"`
	UnsupportedHint string `json:"unsupportedHint"`
}

// U10ApplicationMaintenance answers GET of the application maintenance screen.
func U10ApplicationMaintenance(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	allowed, err := auth.Allows(r.Context(), u04User(r), policies.ViewApplication(application))
	if err != nil {
		return web.Fail(err)
	}
	if !allowed {
		return web.Abort(404)
	}
	screen, err := u04Screen(r, project, environment, application)
	if err != nil {
		return web.Fail(err)
	}
	supported, err := u10ApplicationMaintenanceSupported(r, application)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Project/Application/Maintenance", inertia.Props{
		"screen": screen,
		"maintenance": U10MaintenanceProps{
			IsSupported:     supported,
			IsEnabled:       application.IsMaintenanceEnabled,
			Page:            u04String(application.MaintenancePage),
			CanUpdate:       screen.CanUpdate,
			MaxBytes:        U10MaintenancePageMaxBytes,
			UnsupportedHint: "Maintenance mode needs a Traefik or Caddy proxy on a server that is not part of a Docker Swarm.",
		},
	})
}

// U10ApplicationMaintenanceToggle answers the enable and disable button.
func U10ApplicationMaintenanceToggle(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	if failure := u04AuthorizeUpdate(r, application); failure != nil {
		return failure
	}
	enabled := !application.IsMaintenanceEnabled
	if err := model.Update(r, application, db.Values{"is_maintenance_enabled": enabled}); err != nil {
		return web.Fail(fmt.Errorf("toggle maintenance mode of application %q: %w", application.UUID, err))
	}
	if !u10SyncApplicationMaintenance(r, application) {
		return web.Redirect(u10ApplicationMaintenanceHref(project.UUID, environment.UUID, application.UUID))
	}
	if enabled {
		u10FlashToast(r, "success", "Maintenance mode enabled.")
	} else {
		u10FlashToast(r, "success", "Maintenance mode disabled.")
	}

	return web.Redirect(u10ApplicationMaintenanceHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationMaintenanceSave answers the custom page form.
func U10ApplicationMaintenanceSave(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	if failure := u04AuthorizeUpdate(r, application); failure != nil {
		return failure
	}

	var form struct {
		Page string `json:"maintenance_page"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if len(form.Page) > U10MaintenancePageMaxBytes {
		return web.Invalid("maintenance_page", "The maintenance page must not be greater than 1024 KB.")
	}
	if err := model.Update(r, application, db.Values{"maintenance_page": u10Blank(form.Page)}); err != nil {
		return web.Fail(fmt.Errorf("save the maintenance page of application %q: %w", application.UUID, err))
	}
	if application.IsMaintenanceEnabled && !u10SyncApplicationMaintenance(r, application) {
		return web.Redirect(u10ApplicationMaintenanceHref(project.UUID, environment.UUID, application.UUID))
	}

	u10FlashToast(r, "success", "Maintenance page saved.")

	return web.Redirect(u10ApplicationMaintenanceHref(project.UUID, environment.UUID, application.UUID))
}

// U10ApplicationMaintenanceReset answers the reset button.
func U10ApplicationMaintenanceReset(r *web.Request) *web.Response {
	project, environment, application, failure := u04Route(r)
	if failure != nil {
		return failure
	}
	if failure := u04AuthorizeUpdate(r, application); failure != nil {
		return failure
	}
	if err := model.Update(r, application, db.Values{"maintenance_page": nil}); err != nil {
		return web.Fail(fmt.Errorf("reset the maintenance page of application %q: %w", application.UUID, err))
	}
	if application.IsMaintenanceEnabled && !u10SyncApplicationMaintenance(r, application) {
		return web.Redirect(u10ApplicationMaintenanceHref(project.UUID, environment.UUID, application.UUID))
	}

	u10FlashToast(r, "success", "Default maintenance page restored.")

	return web.Redirect(u10ApplicationMaintenanceHref(project.UUID, environment.UUID, application.UUID))
}

// u10SyncApplicationMaintenance writes the maintenance state to the servers of
// the application. A failure shows as an error toast and the saved state stays,
// as handleError() does in the Livewire component.
func u10SyncApplicationMaintenance(r *web.Request, application *models.Application) bool {
	if err := jobs.SyncApplicationMaintenancePage(r.Context(), application); err != nil {
		u10FlashToast(r, "error", err.Error())

		return false
	}

	return true
}

// u10ApplicationMaintenanceSupported reports whether a server of the
// application runs Traefik or Caddy outside a Swarm.
func u10ApplicationMaintenanceSupported(r *web.Request, application *models.Application) (bool, error) {
	servers := []models.Server{}
	if server, _, err := u04Destination(r, application); err != nil {
		return false, err
	} else if server != nil {
		loaded, err := model.Query[models.Server]().WhereEq("id", server.ID).With("settings").First(r)
		if err != nil {
			return false, fmt.Errorf("load the settings of server %d: %w", server.ID, err)
		}
		servers = append(servers, loaded)
	}

	additionalIDs, err := db.Select[int64](r.Context(), "select server_id from additional_destinations where application_id = ?", application.ID)
	if err != nil {
		return false, fmt.Errorf("list the additional servers of application %s: %w", application.UUID, err)
	}
	for _, id := range additionalIDs {
		server, err := model.Find[models.Server](r.Context(), id)
		if err != nil {
			return false, fmt.Errorf("load server %d: %w", id, err)
		}
		servers = append(servers, server)
	}

	return u10AnyMaintenanceServer(servers), nil
}

// u10AnyMaintenanceServer reports whether one server can serve a maintenance
// page: Traefik or Caddy, and no Swarm.
func u10AnyMaintenanceServer(servers []models.Server) bool {
	for index := range servers {
		server := &servers[index]
		if server.IsSwarm() || server.Settings == nil {
			continue
		}
		proxyType := server.ProxyType()
		if proxyType == "TRAEFIK" || proxyType == "CADDY" {
			return true
		}
	}

	return false
}

func u10Blank(value string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}

func u10ApplicationMaintenanceHref(projectUUID, environmentUUID, applicationUUID string) string {
	return u04ApplicationHref(projectUUID, environmentUUID, applicationUUID) + "/maintenance"
}
