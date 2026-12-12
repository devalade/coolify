package jobs

// A-12b: the start, restart, and stop jobs behind the service API actions. The
// engines live in internal/serviceops (E-13); this job loads the rows an engine
// needs, runs it, and stores the resulting status.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/compose"
	"app/internal/deploy"
	"app/internal/imagescan"
	"app/internal/serviceops"
	"app/internal/ssh"
	"app/internal/status"
	"app/models"
)

// A12bServiceLifecycle runs one lifecycle action of a service stack.
type A12bServiceLifecycle struct {
	// ServiceID is the row of the service.
	ServiceID int64
	// Action is start, restart, or stop.
	Action string
	// PullLatest pulls the images before the containers start.
	PullLatest bool
	// DockerCleanup asks the stop to clean the disk of the server.
	DockerCleanup bool
	// Restore puts the old images back when the restart of an image update
	// does not start, as the inline restart of PHP does. Nil for every other
	// action.
	Restore *imagescan.ImageRestore `json:",omitempty"`
	// Exec is the remote transport. A worker leaves it nil and gets SSH.
	Exec serviceops.Transport `json:"-"`
}

// JobOptions matches StartService: one try and ten minutes.
func (A12bServiceLifecycle) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 1, Timeout: 10 * time.Minute}
}

// Handle runs the action. When the restart of an image update fails before the
// containers are running, the old images are put back.
func (j A12bServiceLifecycle) Handle(ctx context.Context) error {
	err := j.handle(ctx)
	if err != nil && !isStartedError(err) {
		j.Restore.Apply(ctx)
	}

	return err
}

func (j A12bServiceLifecycle) handle(ctx context.Context) error {
	service, err := model.Query[models.Service]().
		With("applications", "databases", "environment.project").
		Find(ctx, j.ServiceID)
	if err != nil {
		return fmt.Errorf("load service %d: %w", j.ServiceID, err)
	}
	server, err := e26ServiceServer(ctx, &service)
	if err != nil {
		return err
	}

	transport := j.Exec
	if transport == nil {
		transport, err = a12bSSHTransport(server)
		if err != nil {
			return err
		}
	}

	view, err := a12bServiceView(ctx, &service, server)
	if err != nil {
		return err
	}
	parts := a12bLifecycleParts{service: &service}

	switch j.Action {
	case "stop":
		return j.stop(ctx, transport, view, parts)
	case "start", "restart":
		return j.start(ctx, transport, view, parts, j.Action == "restart")
	}

	return fmt.Errorf("service action %q of %d is unknown", j.Action, j.ServiceID)
}

// start runs the start (or restart) and stores the status of every part.
func (j A12bServiceLifecycle) start(ctx context.Context, transport serviceops.Transport, view *serviceops.Service, parts a12bLifecycleParts, restart bool) error {
	if parts.service.IsMaintenanceEnabled {
		// Domains can change with the compose file, so the maintenance routes follow them.
		if err := SyncServiceMaintenancePage(ctx, parts.service); err != nil {
			slog.WarnContext(ctx, "maintenance page update failed while starting service", "service_uuid", view.UUID, "error", err)
		}
	}
	result, err := serviceops.Start(ctx, transport, view, serviceops.StartOptions{
		PullLatestImages: j.PullLatest,
		StopBeforeStart:  restart,
	})
	if err != nil {
		return fmt.Errorf("start service %s: %w", view.UUID, err)
	}
	if err := parts.storeInspected(ctx, view, result.Containers); err != nil {
		return startedError{err}
	}

	return nil
}

// stop stops the containers and stores the exited status of every part.
func (j A12bServiceLifecycle) stop(ctx context.Context, transport serviceops.Transport, view *serviceops.Service, parts a12bLifecycleParts) error {
	if err := serviceops.Stop(ctx, transport, view, serviceops.StopOptions{}); err != nil {
		return err
	}
	for _, application := range parts.service.Applications {
		if err := a12bStorePartStatus(ctx, application.ID, "exited", false); err != nil {
			return err
		}
	}
	for _, databasePart := range parts.service.Databases {
		if err := a12bStorePartStatus(ctx, databasePart.ID, "exited", true); err != nil {
			return err
		}
	}

	return nil
}

// a12bLifecycleParts maps the uuid of a part back to its row, which the engine
// view does not carry.
type a12bLifecycleParts struct {
	service *models.Service
}

// storeInspected aggregates the inspected containers per part and stores the
// status, as the ServiceStartFinished listener does.
func (parts a12bLifecycleParts) storeInspected(ctx context.Context, view *serviceops.Service, inspected string) error {
	if inspected == "" {
		return nil
	}
	service := status.Service{UUID: view.UUID, DockerCompose: &view.ComposeRaw}
	for _, application := range parts.service.Applications {
		service.Applications = append(service.Applications, status.ServicePart{
			ID:   application.ID,
			UUID: application.UUID,
			Name: application.Name,
		})
	}
	for _, databasePart := range parts.service.Databases {
		service.Databases = append(service.Databases, status.ServicePart{
			ID:       databasePart.ID,
			UUID:     databasePart.UUID,
			Name:     databasePart.Name,
			Database: true,
		})
	}

	for _, result := range status.AggregateServiceParts(status.ParseInspectOutput(inspected), service) {
		if err := a12bStorePartStatus(ctx, result.Part.ID, result.Status, result.Part.Database); err != nil {
			return err
		}
	}

	return nil
}

// a12bStorePartStatus writes the status of one part, with the online time that
// the model stores when its status changes.
func a12bStorePartStatus(ctx context.Context, partID int64, storedStatus string, databasePart bool) error {
	if partID == 0 {
		return nil
	}
	table := "service_applications"
	if databasePart {
		table = "service_databases"
	}
	values := db.Values{"status": storedStatus, "last_online_at": time.Now().UTC()}
	if _, err := db.Table(table).WhereEq("id", partID).Update(ctx, values); err != nil {
		return fmt.Errorf("store the status %q of %s %d: %w", storedStatus, table, partID, err)
	}

	return nil
}

// a12bServiceView builds the E-13 view of a service with the environment
// variables that its .env file needs.
func a12bServiceView(ctx context.Context, service *models.Service, server *models.Server) (*serviceops.Service, error) {
	view := e26ServiceFor(ctx, service, server)
	view.Server.Proxy = string(serverProxyType(server))
	view.Server.Settings = a12bServerSettings(server)

	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ServiceMorphName).
		WhereEq("resourceable_id", service.ID).
		OrderBy("id").Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the environment variables of service %s: %w", service.UUID, err)
	}
	for index := range variables {
		variable := &variables[index]
		value := variable.PlainValue()
		view.EnvironmentVariables = append(view.EnvironmentVariables, serviceops.Variable{
			Key:         variable.Key,
			Value:       &value,
			IsLiteral:   variable.IsLiteral,
			IsMultiline: variable.IsMultiline,
		})
	}

	return &view, nil
}

// serverProxyType is the proxy of a server, defaulting to Traefik.
func serverProxyType(server *models.Server) models.ProxyType {
	if server == nil || server.ProxyType() == "" {
		return models.ProxyTraefik
	}

	return server.ProxyType()
}

// a12bServerSettings is the parser view of the server settings.
func a12bServerSettings(server *models.Server) compose.ServerSettings {
	settings := compose.ServerSettings{}
	if server == nil || server.Settings == nil {
		return settings
	}
	stored := server.Settings
	if stored.WildcardDomain != nil {
		settings.WildcardDomain = *stored.WildcardDomain
	}
	settings.GenerateExactLabels = stored.GenerateExactLabels
	settings.IsTrafficAnalyticsEnabl = stored.IsTrafficAnalyticsEnabled
	if stored.TraefikCertificateResolver != nil {
		settings.TraefikCertificateResol = *stored.TraefikCertificateResolver
	}
	settings.IsLogdrainCloudwatch = stored.IsLogdrainCloudwatchEnabled
	settings.IsLogdrainNewrelic = stored.IsLogdrainNewrelicEnabled
	settings.IsLogdrainAxiom = stored.IsLogdrainAxiomEnabled
	settings.IsLogdrainCustom = stored.IsLogdrainCustomEnabled
	if stored.LogdrainCloudwatchRegion != nil {
		settings.LogdrainCloudwatchRegion = *stored.LogdrainCloudwatchRegion
	}
	if stored.LogdrainCloudwatchGroup != nil {
		settings.LogdrainCloudwatchGroup = *stored.LogdrainCloudwatchGroup
	}
	if stored.LogdrainCloudwatchStreamPrefix != nil {
		settings.LogdrainCloudwatchPrefix = *stored.LogdrainCloudwatchStreamPrefix
	}

	return settings
}

// a12bSSHTransport is the production transport of a service action.
func a12bSSHTransport(server *models.Server) (serviceops.Transport, error) {
	if server == nil {
		return nil, nil
	}
	keyPath, err := e15EnsureKeyFile(server)
	if err != nil {
		return nil, err
	}

	return deploy.SSHTransport{
		Runner: ssh.NewRunner(ssh.DefaultOptions()),
		Target: e15SSHTarget(server, keyPath),
	}, nil
}
