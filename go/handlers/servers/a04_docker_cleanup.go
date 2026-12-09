package servers

import (
	"time"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

// a04DockerCleanupFields are the settings a PATCH /servers/{uuid}/docker-cleanup
// accepts.
var a04DockerCleanupFields = []string{
	"docker_cleanup_frequency",
	"docker_cleanup_threshold",
	"force_docker_cleanup",
	"delete_unused_volumes",
	"delete_unused_networks",
	"disable_application_image_retention",
}

// a04DockerCleanupPayload is ServerDockerCleanupController::transform().
func a04DockerCleanupPayload(settings *models.ServerSetting) map[string]any {
	return map[string]any{
		"docker_cleanup_frequency":            settings.DockerCleanupFrequency,
		"docker_cleanup_threshold":            settings.DockerCleanupThreshold,
		"force_docker_cleanup":                settings.ForceDockerCleanup,
		"delete_unused_volumes":               settings.DeleteUnusedVolumes,
		"delete_unused_networks":              settings.DeleteUnusedNetworks,
		"disable_application_image_retention": settings.DisableApplicationImageRetention,
	}
}

// ShowDockerCleanup answers GET /api/v1/servers/{uuid}/docker-cleanup.
func ShowDockerCleanup(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}
	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a04DockerCleanupPayload(settings))
}

// UpdateDockerCleanup answers PATCH /api/v1/servers/{uuid}/docker-cleanup.
func UpdateDockerCleanup(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	input, failure := a03JSONBody(r)
	if failure != nil {
		return failure
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	errors := a03Errors{}
	a04ValidateDockerCleanup(errors, input)
	a03RejectUnknownFields(errors, input, a04DockerCleanupFields)
	if errors.any() {
		return errors.response()
	}

	if a04Has(input, "docker_cleanup_frequency") {
		frequency, isString, _ := a04StringValue(input, "docker_cleanup_frequency")
		if !isString || !a03ValidCron(frequency) {
			return a03Errors{"docker_cleanup_frequency": {"Invalid Cron / Human expression for Docker Cleanup Frequency."}}.response()
		}
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	deletingVolumes := a04TruthyInput(input, "delete_unused_volumes") && !settings.DeleteUnusedVolumes
	if deletingVolumes {
		if response := a04RequireDeploy(r, "Deleting unused volumes removes data on the server, so it needs a token with the deploy permission."); response != nil {
			return response
		}
	}

	values := db.Values{}
	if a04Has(input, "docker_cleanup_frequency") {
		if frequency, ok := input["docker_cleanup_frequency"].(string); ok {
			values["docker_cleanup_frequency"] = frequency
		}
	}
	if a04Has(input, "docker_cleanup_threshold") {
		if threshold, isInt, _ := a03Int(input, "docker_cleanup_threshold"); isInt {
			values["docker_cleanup_threshold"] = int32(threshold)
		}
	}
	for _, field := range []string{"force_docker_cleanup", "delete_unused_volumes", "delete_unused_networks", "disable_application_image_retention"} {
		if a04Has(input, field) {
			values[field] = a04TruthyInput(input, field)
		}
	}
	if err := a04ApplySettings(r.Context(), settings, values); err != nil {
		return web.Fail(err)
	}

	changed := make([]string, 0, len(input))
	for _, field := range a04DockerCleanupFields {
		if a04Has(input, field) {
			changed = append(changed, field)
		}
	}
	audit.LogRequest(r, "api.server.docker_cleanup.updated", map[string]any{
		"team_id":        teamID,
		"server_uuid":    server.UUID,
		"server_name":    server.Name,
		"changed_fields": changed,
	}, "")

	fresh, err := a04Reload(r.Context(), teamID, server.UUID)
	if err != nil {
		return web.Fail(err)
	}
	settings, err = a04Settings(r.Context(), fresh)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(a04DockerCleanupPayload(settings))
}

// RunDockerCleanup answers POST /api/v1/servers/{uuid}/docker-cleanup/run.
func RunDockerCleanup(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	input, _ := a03ObjectBody(r)
	errors := a03Errors{}
	a03ValidateBooleanField(errors, input, "delete_unused_volumes")
	a03ValidateBooleanField(errors, input, "delete_unused_networks")
	a03RejectUnknownFields(errors, input, []string{"delete_unused_volumes", "delete_unused_networks"})
	if errors.any() {
		return errors.response()
	}

	settings, err := a04Settings(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	deleteUnusedVolumes := settings.DeleteUnusedVolumes
	if a04Has(input, "delete_unused_volumes") {
		deleteUnusedVolumes = a04TruthyInput(input, "delete_unused_volumes")
	}
	deleteUnusedNetworks := settings.DeleteUnusedNetworks
	if a04Has(input, "delete_unused_networks") {
		deleteUnusedNetworks = a04TruthyInput(input, "delete_unused_networks")
	}

	// DockerCleanupJob records the run and removes the images on the queue;
	// task E-17 ports it.
	audit.LogRequest(r, "api.server.docker_cleanup.run", map[string]any{
		"team_id":                teamID,
		"server_uuid":            server.UUID,
		"server_name":            server.Name,
		"delete_unused_volumes":  deleteUnusedVolumes,
		"delete_unused_networks": deleteUnusedNetworks,
	}, "")

	return web.JSON(map[string]any{
		"message": "Manual cleanup job started. Depending on the amount of data, this might take a while.",
	})
}

// a04DockerCleanupExecutionRow is one row of docker_cleanup_executions.
type a04DockerCleanupExecutionRow struct {
	UUID       string     `db:"uuid"`
	Status     string     `db:"status"`
	Message    *string    `db:"message"`
	FinishedAt *time.Time `db:"finished_at"`
	CreatedAt  *time.Time `db:"created_at"`
	UpdatedAt  *time.Time `db:"updated_at"`
}

// DockerCleanupExecutions answers GET /api/v1/servers/{uuid}/docker-cleanup/executions.
func DockerCleanupExecutions(r *web.Request) *web.Response {
	teamID, ok := a03TeamID(r)
	if !ok {
		return a03InvalidToken()
	}

	server, err := a03ServerByUUID(r.Context(), teamID, r.PathValue("uuid"))
	if err != nil {
		return web.Fail(err)
	}
	if server == nil {
		return a03ServerNotFound()
	}
	if response := a03Authorize(r, server.TeamID, false); response != nil {
		return response
	}

	rows, err := db.Table("docker_cleanup_executions").
		WhereEq("server_id", server.ID).
		OrderByDesc("created_at").
		Limit(20).
		Get[a04DockerCleanupExecutionRow](r.Context())
	if err != nil {
		return web.Fail(err)
	}

	executions := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		executions = append(executions, map[string]any{
			"uuid":        row.UUID,
			"status":      row.Status,
			"message":     row.Message,
			"finished_at": row.FinishedAt,
			"created_at":  row.CreatedAt,
			"updated_at":  row.UpdatedAt,
		})
	}

	return web.JSON(executions)
}

// a04ValidateDockerCleanup applies the validator rules of the update endpoint.
func a04ValidateDockerCleanup(errors a03Errors, input map[string]any) {
	if raw, present := input["docker_cleanup_frequency"]; present && raw != nil {
		if _, ok := raw.(string); !ok {
			errors.add("docker_cleanup_frequency", "The docker cleanup frequency field must be a string.")
		}
	}
	one := int64(1)
	ninetyNine := int64(99)
	a03ValidateInteger(errors, input, "docker_cleanup_threshold", &one, &ninetyNine)
	a03ValidateBooleanField(errors, input, "force_docker_cleanup")
	a03ValidateBooleanField(errors, input, "delete_unused_volumes")
	a03ValidateBooleanField(errors, input, "delete_unused_networks")
	a03ValidateBooleanField(errors, input, "disable_application_image_retention")
}
