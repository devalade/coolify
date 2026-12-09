package applications

import (
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/policies"
)

// Stop answers POST /api/v1/applications/{uuid}/stop. The PHP action queues
// StopApplication; this handler answers the queued message and leaves the
// remote stop to the resource operations (E-26), which the action task wires in.
func Stop(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeployApplication(application)); err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.application.stopped", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"docker_cleanup":   a08QueryBoolean(r, "docker_cleanup", true),
	}, "")

	return web.JSON(map[string]any{"message": "Application stopping request queued."})
}

// Restart answers POST /api/v1/applications/{uuid}/restart. The PHP action
// queues a restart-only deployment and answers its uuid; the deployment queue
// admission arrives with the deploy controller (A-09).
func Restart(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeployApplication(application)); err != nil {
		return web.Fail(err)
	}

	deploymentUUID := a07PublicID()
	audit.LogRequest(r, "api.application.restarted", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"deployment_uuid":  deploymentUUID,
	}, "")

	return web.JSON(map[string]any{
		"message":         "Restart request queued.",
		"deployment_uuid": deploymentUUID,
	}).WithStatus(http.StatusOK)
}

// a08QueryBoolean reads a boolean query parameter, as $request->boolean() does.
func a08QueryBoolean(r *web.Request, name string, fallback bool) bool {
	value := r.URL.Query().Get(name)
	if value == "" {
		return fallback
	}

	switch value {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}
