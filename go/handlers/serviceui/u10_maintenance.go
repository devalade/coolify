package serviceui

// U-10: the maintenance screen of a service, ported from
// App\Livewire\Project\Shared\Maintenance. A service is supported when its
// server runs Traefik or Caddy outside a Docker Swarm.

import (
	"fmt"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/applications"
	"app/jobs"
	"app/models"
	"app/policies"
)

// U10ServiceMaintenance answers GET of the service maintenance screen.
func U10ServiceMaintenance(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewService(page.Service)); err != nil {
		return web.Fail(err)
	}
	serviceApplications, serviceDatabases, err := u08Parts(r, page.Service)
	if err != nil {
		return web.Fail(err)
	}
	service, err := u08ServiceView(r, page, serviceApplications, serviceDatabases)
	if err != nil {
		return web.Fail(err)
	}
	canUpdate, err := auth.Allows(r.Context(), page.User, policies.UpdateService(page.Service))
	if err != nil {
		return web.Fail(err)
	}
	supported, err := u10ServiceMaintenanceSupported(r, page.Service)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.Render("Service/Maintenance", inertia.Props{
		"project":     u08ProjectView(page.Project),
		"environment": u08EnvironmentView(page.Environment),
		"service":     service,
		"maintenance": applications.U10MaintenanceProps{
			IsSupported:     supported,
			IsEnabled:       page.Service.IsMaintenanceEnabled,
			Page:            u10ServiceString(page.Service.MaintenancePage),
			CanUpdate:       canUpdate,
			MaxBytes:        applications.U10MaintenancePageMaxBytes,
			UnsupportedHint: "Maintenance mode needs a Traefik or Caddy proxy on a server that is not part of a Docker Swarm.",
		},
	})
}

// U10ServiceMaintenanceToggle answers the enable and disable button.
func U10ServiceMaintenanceToggle(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(page.Service)); err != nil {
		return web.Fail(err)
	}
	enabled := !page.Service.IsMaintenanceEnabled
	if err := model.Update(r.Context(), page.Service, db.Values{"is_maintenance_enabled": enabled}); err != nil {
		return web.Fail(fmt.Errorf("toggle maintenance mode of service %q: %w", page.Service.UUID, err))
	}
	if !u10SyncServiceMaintenance(r, page.Service) {
		return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "maintenance"))
	}
	if enabled {
		u08FlashToast(r, "success", "Maintenance mode enabled.")
	} else {
		u08FlashToast(r, "success", "Maintenance mode disabled.")
	}

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "maintenance"))
}

// U10ServiceMaintenanceSave answers the custom page form.
func U10ServiceMaintenanceSave(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(page.Service)); err != nil {
		return web.Fail(err)
	}

	var form struct {
		Page string `json:"maintenance_page"`
	}
	if err := r.BindInto(&form); err != nil {
		return web.Fail(err)
	}
	if len(form.Page) > applications.U10MaintenancePageMaxBytes {
		return web.Invalid("maintenance_page", "The maintenance page must not be greater than 1024 KB.")
	}
	if err := model.Update(r.Context(), page.Service, db.Values{"maintenance_page": u10ServiceBlank(form.Page)}); err != nil {
		return web.Fail(fmt.Errorf("save the maintenance page of service %q: %w", page.Service.UUID, err))
	}
	if page.Service.IsMaintenanceEnabled && !u10SyncServiceMaintenance(r, page.Service) {
		return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "maintenance"))
	}

	u08FlashToast(r, "success", "Maintenance page saved.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "maintenance"))
}

// U10ServiceMaintenanceReset answers the reset button.
func U10ServiceMaintenanceReset(r *web.Request) *web.Response {
	page, failure := u08Load(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(page.Service)); err != nil {
		return web.Fail(err)
	}
	if err := model.Update(r.Context(), page.Service, db.Values{"maintenance_page": nil}); err != nil {
		return web.Fail(fmt.Errorf("reset the maintenance page of service %q: %w", page.Service.UUID, err))
	}
	if page.Service.IsMaintenanceEnabled && !u10SyncServiceMaintenance(r, page.Service) {
		return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "maintenance"))
	}

	u08FlashToast(r, "success", "Default maintenance page restored.")

	return web.Redirect(u08TabHref(page.Project.UUID, page.Environment.UUID, page.Service.UUID, "maintenance"))
}

// u10SyncServiceMaintenance writes the maintenance state to the server of the
// service. A failure shows as an error toast and the saved state stays.
func u10SyncServiceMaintenance(r *web.Request, service *models.Service) bool {
	if err := jobs.SyncServiceMaintenancePage(r.Context(), service); err != nil {
		u08FlashToast(r, "error", err.Error())

		return false
	}

	return true
}

// u10ServiceMaintenanceSupported reports whether the server of the service
// runs Traefik or Caddy outside a Swarm.
func u10ServiceMaintenanceSupported(r *web.Request, service *models.Service) (bool, error) {
	if service.ServerID == nil {
		return false, nil
	}
	server, err := model.Query[models.Server]().WhereEq("id", *service.ServerID).With("settings").First(r)
	if db.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load the server of service %s: %w", service.UUID, err)
	}
	if server.IsSwarm() {
		return false, nil
	}
	proxyType := server.ProxyType()

	return proxyType == "TRAEFIK" || proxyType == "CADDY", nil
}

func u10ServiceString(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

func u10ServiceBlank(value string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}

	return &trimmed
}
