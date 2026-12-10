package services

// A-12b: PATCH /api/v1/services/{uuid}. The compose file of the body is parsed
// again, so the containers, the environment variables and the volumes follow
// the file the user saved, as update_by_uuid() does.

import (
	"fmt"
	"log/slog"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/jobs"
	"app/middleware"
	"app/models"
	"app/policies"
)

// a12bUpdateFields are the body keys that PATCH /services/{uuid} accepts.
var a12bUpdateFields = []string{
	"name", "description", "instant_deploy", "docker_compose_raw",
	"connect_to_docker_network", "urls", "force_domain_override",
	"is_container_label_escape_enabled", "redact_all_env_values_in_logs",
	"include_coolify_default_variables",
}

// A12bUpdate answers PATCH /api/v1/services/{uuid}.
func A12bUpdate(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}
	body, failure := a12bDecodeCreate(r)
	if failure != nil {
		return failure
	}

	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateService(service)); err != nil {
		return web.Fail(err)
	}

	token := middleware.CurrentAPIToken(r.Context())
	instantDeploy := a12bBool(body["instant_deploy"])
	if instantDeploy {
		if token == nil || (!token.Can("deploy") && !token.Can("root")) {
			return web.JSON(map[string]any{"message": "Missing required permissions: deploy"}).WithStatus(http.StatusForbidden)
		}
		if err := auth.Authorize(r.Context(), policies.DeployService(service)); err != nil {
			return web.Fail(err)
		}
	}

	if errors := a12bUpdateErrors(body); len(errors) > 0 {
		return a12bValidation(errors)
	}

	values := db.Values{}
	var storedCompose *string
	if name, present := body["name"]; present {
		values["name"] = a12bString(name)
	}
	if description, present := body["description"]; present {
		values["description"] = a12bStringOrNil(description)
	}
	if connect, present := body["connect_to_docker_network"]; present {
		values["connect_to_docker_network"] = a12bBool(connect)
	}
	if escape, present := body["is_container_label_escape_enabled"]; present {
		values["is_container_label_escape_enabled"] = a12bBool(escape)
	}
	if redact, present := body["redact_all_env_values_in_logs"]; present {
		values["redact_all_env_values_in_logs"] = a12bBool(redact)
	}
	if defaults, present := body["include_coolify_default_variables"]; present {
		values["include_coolify_default_variables"] = a12bBool(defaults)
	}
	if raw, present := body["docker_compose_raw"]; present {
		encoded := a12bString(raw)
		decoded, ok := a12DecodeBase64Compose(&encoded)
		if !ok {
			return a12bValidation(map[string][]string{
				"docker_compose_raw": {"The docker_compose_raw should be base64 encoded."},
			})
		}
		if decoded != nil {
			if failure := a12bValidateCompose(r.Context(), *decoded); failure != nil {
				return failure
			}
			values["docker_compose_raw"] = *decoded
			storedCompose = decoded
		}
	}

	if len(values) > 0 {
		if err := model.Update(r.Context(), service, values); err != nil {
			return web.Fail(fmt.Errorf("update service %s: %w", service.UUID, err))
		}
		if name, present := values["name"]; present {
			service.Name = name.(string)
		}
	}
	if storedCompose != nil {
		// model.Update writes only the columns that differ from the struct, so
		// the new compose is copied after the write.
		service.DockerComposeRaw = *storedCompose
	}

	if failure := a12bParseOrFail(r, service); failure != nil {
		return failure
	}

	if failure := a12bApplyNewServiceURLs(r, teamID, service, body); failure != nil {
		return failure
	}

	if instantDeploy {
		a12bDispatchLifecycle(r, service, "start", false, false)
	}

	audit.LogRequest(r, "api.service.updated", map[string]any{
		"team_id":        teamID,
		"service_uuid":   service.UUID,
		"service_name":   service.Name,
		"changed_fields": a12bChangedFields(body),
	}, "info")

	domains, err := a12ServiceDomains(r.Context(), service.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"uuid": service.UUID, "domains": domains})
}

// a12bUpdateErrors is the validator of update_by_uuid().
func a12bUpdateErrors(body map[string]any) map[string][]string {
	errors := map[string][]string{}
	for field := range body {
		if !a12bFieldAllowed(field, a12bUpdateFields) {
			errors[field] = []string{"This field is not allowed."}
		}
	}
	a12bValidateName(body, errors)
	a12bValidateDescription(body, errors)
	a12bValidateURLs(body, errors)

	return errors
}

// a12bChangedFields lists the accepted fields the request carried, in the order
// the controller names them.
func a12bChangedFields(body map[string]any) []string {
	fields := make([]string, 0, len(body))
	for _, field := range a12bUpdateFields {
		if _, present := body[field]; present {
			fields = append(fields, field)
		}
	}

	return fields
}

// a12bDispatchLifecycle queues one lifecycle job of a service and keeps the
// request answered when the fixture queue is synchronous and the job fails.
func a12bDispatchLifecycle(r *web.Request, service *models.Service, action string, pullLatest, dockerCleanup bool) {
	job := jobs.A12bServiceLifecycle{
		ServiceID:     service.ID,
		Action:        action,
		PullLatest:    pullLatest,
		DockerCleanup: dockerCleanup,
	}
	if _, err := queue.Dispatch(r, job); err != nil {
		// A sync queue returns the job's error, while PHP has already answered
		// the request at that point.
		slog.WarnContext(r.Context(), "service action job failed on the sync queue",
			"service", service.UUID, "action", action, "error", err)
	}
}
