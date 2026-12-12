package serveractions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// NewApplicationMaintenanceResource reads the maintenance values of an
// application: maintenanceDomains() and maintenanceProxyLabels(). The
// application needs its settings loaded.
func NewApplicationMaintenanceResource(application *models.Application) MaintenanceResource {
	resource := MaintenanceResource{UUID: application.UUID}
	if application.MaintenancePage != nil {
		resource.Page = *application.MaintenancePage
	}
	forceHTTPS := application.Settings != nil && application.Settings.IsForceHTTPSEnabled

	var urls []string
	if application.BuildPack == models.BuildPackDockerCompose {
		urls = dockerComposeDomains(application.DockerComposeDomains)
	} else if application.FQDN != nil {
		urls = strings.Split(*application.FQDN, ",")
	}
	for _, url := range urls {
		url = strings.Trim(url, " \t\n\r\x00\x0B")
		if url != "" && url != "0" {
			resource.Domains = append(resource.Domains, MaintenanceDomain{URL: url, ForceHTTPS: forceHTTPS})
		}
	}

	// Docker Compose applications take their labels from the compose file, and
	// a missing settings row counts as read-only labels, as in PHP.
	if application.BuildPack != models.BuildPackDockerCompose && application.Settings != nil &&
		!application.Settings.IsContainerLabelReadonlyEnabled &&
		application.CustomLabels != nil && strings.TrimSpace(*application.CustomLabels) != "" {
		resource.HasLabels = true
		resource.Labels = MaintenanceLabels(*application.CustomLabels)
	}

	return resource
}

// dockerComposeDomains lists the domains of every service in the
// docker_compose_domains column, in the order of the JSON object.
func dockerComposeDomains(raw *string) []string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(*raw))
	token, err := decoder.Token()
	if err != nil {
		return nil
	}
	urls := []string{}
	collect := func(service any) {
		if values, ok := service.(map[string]any); ok {
			urls = append(urls, strings.Split(phpString(values["domain"]), ",")...)
		} else {
			urls = append(urls, "")
		}
	}
	switch token {
	case json.Delim('{'):
		for decoder.More() {
			if _, err := decoder.Token(); err != nil {
				return urls
			}
			var service any
			if err := decoder.Decode(&service); err != nil {
				return urls
			}
			collect(service)
		}
	case json.Delim('['):
		for decoder.More() {
			var service any
			if err := decoder.Decode(&service); err != nil {
				return urls
			}
			collect(service)
		}
	}

	return urls
}

// phpString is the (string) cast of a decoded JSON value.
func phpString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "1"
		}

		return ""
	case float64:
		return fmt.Sprint(typed)
	}

	return ""
}

// NewServiceMaintenanceResource reads the maintenance values of a service:
// the domains of every application of its stack. The service needs its
// applications loaded.
func NewServiceMaintenanceResource(service *models.Service) MaintenanceResource {
	resource := MaintenanceResource{UUID: service.UUID}
	if service.MaintenancePage != nil {
		resource.Page = *service.MaintenancePage
	}
	for _, application := range service.Applications {
		if application.DeletedAt != nil || application.FQDN == nil {
			continue
		}
		for _, url := range strings.Split(*application.FQDN, ",") {
			url = strings.Trim(url, " \t\n\r\x00\x0B")
			if url != "" && url != "0" {
				resource.Domains = append(resource.Domains, MaintenanceDomain{URL: url, ForceHTTPS: application.IsForceHTTPSEnabled})
			}
		}
	}

	return resource
}

// LoadMaintenanceResources is Server::maintenanceResources(): the applications
// (primary and additional destination) and the services of the server that are
// in maintenance mode. A swarm server or a proxy other than Traefik and Caddy
// has none.
func LoadMaintenanceResources(ctx context.Context, server *models.Server) ([]MaintenanceResource, error) {
	if !supportsMaintenance(server) {
		return nil, nil
	}

	applicationIDs, err := maintenanceApplicationIDs(ctx, server)
	if err != nil {
		return nil, err
	}
	resources := []MaintenanceResource{}
	if len(applicationIDs) > 0 {
		applications, err := model.Query[models.Application]().With("settings").WhereIn("id", applicationIDs).OrderBy("id").Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the applications of server %d in maintenance mode: %w", server.ID, err)
		}
		for index := range applications {
			resources = append(resources, NewApplicationMaintenanceResource(&applications[index]))
		}
	}

	services, err := model.Query[models.Service]().
		With("applications").
		WhereEq("server_id", server.ID).
		WhereEq("is_maintenance_enabled", true).
		WhereNull("deleted_at").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the services of server %d in maintenance mode: %w", server.ID, err)
	}
	for index := range services {
		resources = append(resources, NewServiceMaintenanceResource(&services[index]))
	}

	return resources, nil
}

// maintenanceApplicationIDs lists the applications in maintenance mode whose
// primary destination is on the server, then those that use it as an
// additional destination.
func maintenanceApplicationIDs(ctx context.Context, server *models.Server) ([]int64, error) {
	ids := []int64{}
	seen := map[int64]bool{}
	add := func(found []int64) {
		for _, id := range found {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}

	for _, destination := range []struct{ table, morph string }{
		{"standalone_dockers", models.StandaloneDockerMorphName},
		{"swarm_dockers", `App\Models\SwarmDocker`},
	} {
		destinationIDs, err := db.Table(destination.table).WhereEq("server_id", server.ID).Pluck[int64](ctx, "id")
		if err != nil {
			return nil, fmt.Errorf("list the %s of server %d: %w", destination.table, server.ID, err)
		}
		if len(destinationIDs) == 0 {
			continue
		}
		found, err := db.Table("applications").
			WhereEq("destination_type", destination.morph).
			WhereIn("destination_id", destinationIDs).
			WhereEq("is_maintenance_enabled", true).
			WhereNull("deleted_at").
			OrderBy("id").
			Pluck[int64](ctx, "id")
		if err != nil {
			return nil, fmt.Errorf("list the applications of server %d in maintenance mode: %w", server.ID, err)
		}
		add(found)
	}

	additionalIDs, err := db.Table("additional_destinations").WhereEq("server_id", server.ID).Pluck[int64](ctx, "application_id")
	if err != nil {
		return nil, fmt.Errorf("list the additional applications of server %d: %w", server.ID, err)
	}
	if len(additionalIDs) > 0 {
		found, err := db.Table("applications").
			WhereIn("id", additionalIDs).
			WhereEq("is_maintenance_enabled", true).
			WhereNull("deleted_at").
			OrderBy("id").
			Pluck[int64](ctx, "id")
		if err != nil {
			return nil, fmt.Errorf("list the additional applications of server %d in maintenance mode: %w", server.ID, err)
		}
		add(found)
	}

	return ids, nil
}

// StartCaddyfile is Server::caddyBaseCaddyfile() as StartProxy writes it: the
// base Caddyfile with the maintenance blocks of the resources in maintenance
// mode. StartProxy writes it for every proxy, as PHP does.
func StartCaddyfile(ctx context.Context, server *models.Server) (string, error) {
	resources, err := LoadMaintenanceResources(ctx, server)
	if err != nil {
		return "", err
	}

	return CaddyBaseCaddyfile(resources), nil
}
