package jobs

// E-01d: the production side of the deployment engine. It wires the image scan
// gate (E-21c) and the container status refresh onto the engine, and refreshes
// the containers of the deployment server right after a successful start.

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/deploy"
	"app/internal/docker"
	"app/internal/imagescan"
	"app/internal/status"
	"app/models"
)

// e01dWireHooks attaches the hooks that a production deployment needs. A test
// that runs the engine directly leaves them off.
func e01dWireHooks(ctx context.Context, engine *deploy.Engine, application *models.Application, row *models.ApplicationDeploymentQueue, server *models.Server, teamID int64) {
	mainServer := e01dMainServer(ctx, application)
	engine.Hooks.ImageScan = e01dNewImageScanHook(ctx, engine, application, row, server, mainServer)
	engine.Hooks.ContainersStatus = func(ctx context.Context) error {
		return e01dRefreshContainersStatus(ctx, server, application)
	}
	engine.Hooks.MaintenancePage = e01dMaintenancePage(application)
	engine.Hooks.RequiresBuild = func(ctx context.Context) (bool, error) {
		return e01dRequiresBuild(ctx, application)
	}
}

// e01dMaintenancePage updates the maintenance routes of an application that is
// in maintenance mode, because a deployment can change its domains.
func e01dMaintenancePage(application *models.Application) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if !application.IsMaintenanceEnabled {
			return nil
		}

		return SyncApplicationMaintenancePage(ctx, application)
	}
}

// e01dMainServer is the server of the application destination, which is the
// main server of a multi-server deployment.
func e01dMainServer(ctx context.Context, application *models.Application) *models.Server {
	server, err := application.DestinationServer(ctx)
	if err != nil || server == nil {
		return nil
	}

	return server
}

// e01dImageScanHook is the deploy.ImageScan of one deployment; it maps the
// engine's state onto the E-21c deployment steps.
type e01dImageScanHook struct {
	scan       *imagescan.DeploymentImageScan
	engine     *deploy.Engine
	deps       imagescan.Deps
	saved      map[string]string
	server     *models.Server
	properties func() map[string]any
}

func e01dNewImageScanHook(ctx context.Context, engine *deploy.Engine, application *models.Application, row *models.ApplicationDeploymentQueue, server *models.Server, mainServer *models.Server) *e01dImageScanHook {
	hook := &e01dImageScanHook{
		engine: engine,
		deps:   e21cJobDeps(),
		saved:  map[string]string{},
		server: server,
	}

	hook.scan = imagescan.E21cNewDeploymentImageScan(application, row, hook.deps)
	hook.scan.Read = hook.read
	hook.scan.Write = hook.write
	hook.scan.Run = hook.run
	hook.scan.SavedOutput = func(name string) string { return hook.saved[name] }
	hook.scan.AddLog = hook.engine.E01DScanLog
	hook.scan.CheckForCancellation = func(ctx context.Context) error { return hook.engine.E01DCheckForCancellation() }
	hook.scan.DispatchScan = hook.dispatchScan
	hook.scanDeps(mainServer)

	return hook
}

// scanDeps wires the properties that the engine does not carry.
func (h *e01dImageScanHook) scanDeps(mainServer *models.Server) {
	h.properties = func() map[string]any {
		values := h.engine.E01DImageScanProperties()
		values["server"] = h.server
		values["mainServer"] = mainServer
		values["build_server"] = nil
		values["timeout"] = e01bDeployTimeout(h.server).Seconds()
		values["saved_outputs"] = h.saved

		return values
	}
}

// properties is built above; declared here so the struct reads in one place.
func (h *e01dImageScanHook) read(name string) any {
	return h.properties()[name]
}

func (h *e01dImageScanHook) write(name string, value string) {
	if name == "generated_docker_compose" {
		h.engine.E01DSetGeneratedCompose(value)
	}
}

// run runs the scan commands in order and keeps their saved output.
func (h *e01dImageScanHook) run(ctx context.Context, commands ...imagescan.DeploymentCommand) error {
	for _, command := range commands {
		if command.Input != nil {
			path, ok := deploy.E01DImageScanPath(command.Command)
			if !ok {
				return fmt.Errorf("scan command with stdin has no tee path: %s", command.Command)
			}
			if err := h.engine.E01DWriteImageScanFile(ctx, path, *command.Input); err != nil {
				if command.IgnoreErrors {
					continue
				}

				return err
			}

			continue
		}
		output, err := h.engine.E01DRunImageScanCommand(ctx, command.Command)
		if command.Save != "" {
			if command.Append {
				h.saved[command.Save] += output
			} else {
				h.saved[command.Save] = output
			}
		}
		if err != nil {
			if command.IgnoreErrors {
				continue
			}

			return err
		}
	}

	return nil
}

func (h *e01dImageScanHook) dispatchScan(ctx context.Context, application *models.Application, deploymentID int64, images []string, retryWhenImageMissing bool, pullWhenMissing bool, baseImageRef *string) error {
	id := deploymentID
	_, err := queue.Dispatch(ctx, ScanResourceImages{
		ResourceType:          models.ApplicationMorphName,
		ResourceID:            application.ID,
		DeploymentQueueID:     &id,
		ImageRefs:             images,
		RetryWhenImageMissing: retryWhenImageMissing,
		PullWhenMissing:       pullWhenMissing,
		BaseImageRef:          baseImageRef,
	})

	return err
}

func (h *e01dImageScanHook) ApplyStartPin(ctx context.Context) error {
	return h.scan.ApplyStartPin(ctx)
}

func (h *e01dImageScanHook) CheckGate(ctx context.Context, image string) error {
	return h.scan.CheckGate(ctx, image)
}

func (h *e01dImageScanHook) LinkReusedScans(ctx context.Context) {
	h.scan.LinkReusedScans(ctx)
}

func (h *e01dImageScanHook) RememberDockerfileBaseImage(ctx context.Context, dockerfile string) error {
	h.saved["dockerfile_from_repo"] = dockerfile
	h.scan.RememberDockerfileBaseImage(ctx)

	return nil
}

func (h *e01dImageScanHook) ForgetStaleComposeImageOverrides(ctx context.Context) {
	h.scan.ForgetStaleComposeImageOverrides(ctx)
}

func (h *e01dImageScanHook) PinnedImage() *string { return h.scan.PinnedImage() }

func (h *e01dImageScanHook) StartPinned() bool { return h.scan.StartPinned() }

func (h *e01dImageScanHook) DispatchScanAfterStart(ctx context.Context) error {
	return h.scan.DispatchScanAfterStart(ctx)
}

func (h *e01dImageScanHook) RefreshSecurity(ctx context.Context) {
	h.scan.RefreshSecurity(ctx)
}

// e01dRefreshContainersStatus is GetContainersStatus for the resource that just
// deployed: it inspects the containers of the application and stores the
// aggregated status, so the UI does not wait for the next server push.
func e01dRefreshContainersStatus(ctx context.Context, server *models.Server, application *models.Application) error {
	if server == nil || !server.IsFunctional() || server.IsSwarm() {
		return nil
	}
	transport, err := E01BTransportFactory(server)
	if err != nil {
		return err
	}
	script := docker.ContainerIDsByOwnerScript("application", application.UUID, nil, true, nil) +
		"; [ -z \"$container_ids\" ] || docker container inspect $container_ids --format '{{json .}}'"
	output, err := transport.Run(ctx, []string{"sh -c " + docker.EscapeShellValue(script)})
	if err != nil {
		return fmt.Errorf("inspect the containers of application %s: %w", application.UUID, err)
	}
	containers := status.ParseInspectOutput(output)
	if len(containers) == 0 {
		return nil
	}
	statuses := make([]string, 0, len(containers))
	anyRunning := false
	for _, container := range containers {
		containerStatus := status.ContainerStatus(container)
		statuses = append(statuses, containerStatus)
		if container.State.Status == "running" {
			anyRunning = true
		}
	}
	aggregated := status.AggregateFromStrings(statuses, int(application.MaxRestartCount), false)
	values := db.Values{
		"status":         aggregated,
		"updated_at":     time.Now().UTC(),
		"last_online_at": time.Now().UTC(),
	}
	if aggregated != application.Status {
		values["container_present"] = anyRunning
	}
	if _, err := db.Table("applications").WhereEq("id", application.ID).Update(ctx, values); err != nil {
		return fmt.Errorf("store the status of application %d: %w", application.ID, err)
	}

	return nil
}

// e01dRequiresBuild is pendingDeploymentConfigurationDiff()->requiresBuild():
// the image that a server already has is reused unless a build input changed.
func e01dRequiresBuild(ctx context.Context, application *models.Application) (bool, error) {
	previous, err := e01dLastConfigurationSnapshot(ctx, application.ID, 0)
	if err != nil {
		return false, err
	}
	if previous == nil {
		return true, nil
	}
	current, err := deploy.E01DConfigurationSnapshot(ctx, application, e01dAppKey(ctx))
	if err != nil {
		return false, err
	}

	return deploy.E01DDiffSnapshots(deploy.E01DWithoutPreviewVolumes(previous, application.UUID), current).RequiresBuild(), nil
}

// e01dAppKey is APP_KEY, the HMAC key of a sensitive snapshot value.
func e01dAppKey(ctx context.Context) string {
	return config.From(ctx).App.Key
}

// e01dLastConfigurationSnapshot loads the snapshot of the last finished
// deployment of the application, of the same pull request.
func e01dLastConfigurationSnapshot(ctx context.Context, applicationID int64, pullRequestID int32) (map[string]any, error) {
	rows, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(applicationID)).
		WhereEq("status", string(models.DeploymentFinished)).
		WhereEq("pull_request_id", pullRequestID).
		WhereNotNull("configuration_snapshot").
		OrderByDesc("created_at").
		OrderByDesc("id").
		Limit(1).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the last configuration snapshot of application %d: %w", applicationID, err)
	}
	if len(rows) == 0 || rows[0].ConfigurationSnapshot == nil {
		return nil, nil
	}
	snapshot, ok := rows[0].ConfigurationSnapshot.Value.(map[string]any)
	if !ok {
		slog.WarnContext(ctx, "the stored configuration snapshot is not an object", "application_id", applicationID)

		return nil, nil
	}

	return snapshot, nil
}
