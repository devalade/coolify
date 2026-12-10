package services

// A-12b: the lifecycle actions and the delete of a service. Each action queues
// the job that runs the service engine; the delete queues DeleteResourceJob,
// which removes the remote resources and then the rows.

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/jobs"
	"app/models"
	"app/policies"
)

// A12bDeploy answers POST /api/v1/services/{uuid}/start.
func A12bDeploy(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeployService(service)); err != nil {
		return web.Fail(err)
	}

	applications, databases, err := a12LoadServiceParts(r, service)
	if err != nil {
		return web.Fail(err)
	}
	status, err := a12ServiceStatus(r.Context(), service, applications, databases)
	if err != nil {
		return web.Fail(err)
	}
	if strings.Contains(status, "running") {
		return a12bMessage(http.StatusBadRequest, "Service is already running.")
	}

	a12bDispatchLifecycle(r, service, "start", true, false)
	audit.LogRequest(r, "api.service.deployed", map[string]any{
		"team_id":      teamID,
		"service_uuid": service.UUID,
		"service_name": service.Name,
	}, "info")

	return web.JSON(map[string]any{"message": "Service starting request queued."})
}

// A12bStop answers POST /api/v1/services/{uuid}/stop.
func A12bStop(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.StopService(service)); err != nil {
		return web.Fail(err)
	}

	applications, databases, err := a12LoadServiceParts(r, service)
	if err != nil {
		return web.Fail(err)
	}
	status, err := a12ServiceStatus(r.Context(), service, applications, databases)
	if err != nil {
		return web.Fail(err)
	}
	if strings.Contains(status, "stopped") || strings.Contains(status, "exited") {
		return a12bMessage(http.StatusBadRequest, "Service is already stopped.")
	}

	dockerCleanup := a12QueryBooleanDefault(r, "docker_cleanup", true)
	a12bDispatchLifecycle(r, service, "stop", false, dockerCleanup)
	audit.LogRequest(r, "api.service.stopped", map[string]any{
		"team_id":        teamID,
		"service_uuid":   service.UUID,
		"service_name":   service.Name,
		"docker_cleanup": dockerCleanup,
	}, "info")

	return web.JSON(map[string]any{"message": "Service stopping request queued."})
}

// A12bRestart answers POST /api/v1/services/{uuid}/restart.
func A12bRestart(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeployService(service)); err != nil {
		return web.Fail(err)
	}

	pullLatest := a12QueryBoolean(r, "latest")
	a12bDispatchLifecycle(r, service, "restart", pullLatest, false)
	audit.LogRequest(r, "api.service.restarted", map[string]any{
		"team_id":      teamID,
		"service_uuid": service.UUID,
		"service_name": service.Name,
		"pull_latest":  pullLatest,
	}, "info")

	return web.JSON(map[string]any{"message": "Service restarting request queued."})
}

// A12bDestroy answers DELETE /api/v1/services/{uuid}.
func A12bDestroy(r *web.Request) *web.Response {
	teamID, service, failure := a12bLifecycleService(r)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeleteService(service)); err != nil {
		return web.Fail(err)
	}

	if a12QueryBoolean(r, "delete_from_coolify_only") {
		return a12bMessage(http.StatusUnprocessableEntity, "The delete_from_coolify_only parameter is no longer supported. "+
			"Nothing was deleted. Send the request without it: Coolify removes the service also when the server is not reachable.")
	}

	if err := model.Update(r.Context(), service, db.Values{"deleted_at": time.Now().UTC()}); err != nil {
		return web.Fail(fmt.Errorf("soft-delete service %s: %w", service.UUID, err))
	}

	// PHP runs the remote cleanup and catches its failure, so the rows go even
	// when the server does not answer. A server that cannot be reached has no
	// remote work to do here: skip it instead of failing on the SSH key.
	server, err := a12bServiceServer(r.Context(), service)
	if err != nil {
		return web.Fail(err)
	}
	job := jobs.DeleteResource{
		Kind: "service",
		ID:   service.ID,
		Options: &jobs.DeleteResourceOptions{
			DeleteVolumes:           a12QueryBooleanDefault(r, "delete_volumes", true),
			DeleteConnectedNetworks: a12QueryBooleanDefault(r, "delete_connected_networks", true),
			DeleteConfigurations:    a12QueryBooleanDefault(r, "delete_configurations", true),
			DeleteBackups:           a12QueryBooleanDefault(r, "delete_backups", false),
			DeleteFromCoolifyOnly:   server == nil || !server.IsFunctional(),
		},
	}
	if _, err := queue.Dispatch(r, job); err != nil {
		// A sync queue returns the job's error; the rows are gone from Coolify
		// either way, as PHP answers after the remote attempt.
		slog.WarnContext(r.Context(), "service delete job failed on the sync queue",
			"service", service.UUID, "error", err)
	}

	audit.LogRequest(r, "api.service.deleted", map[string]any{
		"team_id":      teamID,
		"service_uuid": service.UUID,
		"service_name": service.Name,
	}, "info")

	return web.JSON(map[string]any{"message": "Service deletion request queued."})
}

// a12bLifecycleService loads the service of a lifecycle action, and answers the
// invalid token body of the PHP controller.
func a12bLifecycleService(r *web.Request) (int64, *models.Service, *web.Response) {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return 0, nil, failure
	}
	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return 0, nil, failure
	}

	return teamID, service, nil
}
