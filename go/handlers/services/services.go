// Package services serves the services REST API of task A-12: the service
// stack endpoints of ServicesController, and the containers of
// ServiceApplicationsController and ServiceDatabasesController.
//
// The endpoints that change remote state (start, restart, stop, delete) answer
// with the queued message of the PHP controller. The jobs that carry the work
// out belong to the queue tasks (J-01) and the service engine (E-13).
package services

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/apiresponse"
	"app/internal/audit"
	"app/middleware"
	"app/models"
)

// Index answers GET /api/v1/services with every service of the token team,
// grouped by project and ordered by the environment of each project.
func Index(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}

	projects, err := model.Query[models.Project]().WhereEq("team_id", teamID).OrderBy("id").Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the projects of team %d: %w", teamID, err))
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	bodies := make([]map[string]any, 0)
	for _, project := range projects {
		services, err := a12ProjectServices(r.Context(), project.ID)
		if err != nil {
			return web.Fail(err)
		}
		for index := range services {
			body, err := a12ServicePayload(r.Context(), &services[index], flags)
			if err != nil {
				return web.Fail(err)
			}
			body["laravel_through_key"] = project.ID
			bodies = append(bodies, body)
		}
	}

	return web.JSON(bodies)
}

// Show answers GET /api/v1/services/{uuid} with one service of the token team.
func Show(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}

	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}

	flags, _ := middleware.SensitiveFlagsFrom(r.Context())
	body, err := a12ServicePayload(r.Context(), service, flags)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(body)
}

// Update answers PATCH /api/v1/services/{uuid}. A compose file in the body is
// stored after the same injection check, but the reparse of its containers and
// the applied URLs are the service engine's work (E-13); this endpoint stores
// the scalar settings and answers with the domains of the containers.
func Update(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}

	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
	}

	input, invalid := apiresponse.A16Validate[a12ServiceUpdate](r, a12ServiceUpdateFields)
	if invalid != nil {
		return invalid
	}

	if instant, present := input.InstantDeploy.Get(); present && instant && !a12TokenHasAbility(r, "deploy") {
		return web.JSON(map[string]any{"message": "Missing required permissions: deploy"}).WithStatus(http.StatusForbidden)
	}

	values := db.Values{}
	if name, present := input.Name.Get(); present {
		values["name"] = name
	}
	if description, present := input.Description.Get(); present {
		values["description"] = description
	}
	if connect, present := input.ConnectToDockerNetwork.Get(); present {
		values["connect_to_docker_network"] = connect
	}
	if escape, present := input.IsContainerLabelEscapeEnabled.Get(); present {
		values["is_container_label_escape_enabled"] = escape
	}
	if redact, present := input.RedactAllEnvValuesInLogs.Get(); present {
		values["redact_all_env_values_in_logs"] = redact
	}
	if defaults, present := input.IncludeCoolifyDefaultVariables.Get(); present {
		values["include_coolify_default_variables"] = defaults
	}
	if raw, present := input.DockerComposeRaw.Get(); present {
		compose, ok := a12DecodeBase64Compose(raw)
		if !ok {
			return a12ValidationFailed("docker_compose_raw", "The docker_compose_raw should be base64 encoded.")
		}
		if compose != nil {
			values["docker_compose_raw"] = *compose
		}
	}

	if len(values) > 0 {
		if err := model.Update(r.Context(), service, values); err != nil {
			return web.Fail(fmt.Errorf("update service %s: %w", service.UUID, err))
		}
	}

	a12Audit(r, "api.service.updated", map[string]any{
		"team_id":        teamID,
		"service_uuid":   service.UUID,
		"service_name":   service.Name,
		"changed_fields": a12Keys(values),
	})

	domains, err := a12ServiceDomains(r.Context(), service.ID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"uuid": service.UUID, "domains": domains})
}

// Destroy answers DELETE /api/v1/services/{uuid}. It soft-deletes the service
// and answers the queued message of the PHP controller; the remote cleanup is
// the delete job's work (E-13, J-01).
func Destroy(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}

	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
	}

	if a12QueryBoolean(r, "delete_from_coolify_only") {
		return web.JSON(map[string]any{
			"message": "The delete_from_coolify_only parameter is no longer supported. Nothing was deleted. Send the request without it: Coolify removes the service also when the server is not reachable.",
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	if err := model.Update(r.Context(), service, db.Values{"deleted_at": time.Now().UTC()}); err != nil {
		return web.Fail(fmt.Errorf("soft-delete service %s: %w", service.UUID, err))
	}

	a12Audit(r, "api.service.deleted", map[string]any{
		"team_id":      teamID,
		"service_uuid": service.UUID,
		"service_name": service.Name,
	})

	return web.JSON(map[string]any{"message": "Service deletion request queued."})
}

// Deploy answers POST /api/v1/services/{uuid}/start.
func Deploy(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}

	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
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
		return web.JSON(map[string]any{"message": "Service is already running."}).WithStatus(http.StatusBadRequest)
	}

	a12Audit(r, "api.service.deployed", map[string]any{
		"team_id":      teamID,
		"service_uuid": service.UUID,
		"service_name": service.Name,
	})

	return web.JSON(map[string]any{"message": "Service starting request queued."})
}

// Stop answers POST /api/v1/services/{uuid}/stop.
func Stop(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}

	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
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
		return web.JSON(map[string]any{"message": "Service is already stopped."}).WithStatus(http.StatusBadRequest)
	}

	a12Audit(r, "api.service.stopped", map[string]any{
		"team_id":        teamID,
		"service_uuid":   service.UUID,
		"service_name":   service.Name,
		"docker_cleanup": a12QueryBooleanDefault(r, "docker_cleanup", true),
	})

	return web.JSON(map[string]any{"message": "Service stopping request queued."})
}

// Restart answers POST /api/v1/services/{uuid}/restart.
func Restart(r *web.Request) *web.Response {
	teamID, failure := a12TeamID(r)
	if failure != nil {
		return failure
	}

	service, failure := a12FindService(r, teamID, r.PathValue("uuid"))
	if failure != nil {
		return failure
	}
	if !a12CanWrite(r, teamID) {
		return a12Unauthorized()
	}

	a12Audit(r, "api.service.restarted", map[string]any{
		"team_id":      teamID,
		"service_uuid": service.UUID,
		"service_name": service.Name,
		"pull_latest":  a12QueryBoolean(r, "latest"),
	})

	return web.JSON(map[string]any{"message": "Service restarting request queued."})
}

// a12ServiceUpdate is the body of PATCH /services/{uuid}. Every field is
// optional, so an absent field keeps its value.
type a12ServiceUpdate struct {
	Name                           validation.Sometimes[string]  `json:"name"`
	Description                    validation.Sometimes[*string] `json:"description"`
	InstantDeploy                  validation.Sometimes[bool]    `json:"instant_deploy"`
	ConnectToDockerNetwork         validation.Sometimes[bool]    `json:"connect_to_docker_network"`
	DockerComposeRaw               validation.Sometimes[*string] `json:"docker_compose_raw"`
	ForceDomainOverride            validation.Sometimes[bool]    `json:"force_domain_override"`
	IsContainerLabelEscapeEnabled  validation.Sometimes[bool]    `json:"is_container_label_escape_enabled"`
	RedactAllEnvValuesInLogs       validation.Sometimes[bool]    `json:"redact_all_env_values_in_logs"`
	IncludeCoolifyDefaultVariables validation.Sometimes[bool]    `json:"include_coolify_default_variables"`
}

func (f *a12ServiceUpdate) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Min(3), rule.Max(255), a12NamePattern),
		rule.Field(&f.Description, rule.Max(255), a12DescriptionPattern),
	)
}

// a12ServiceUpdateFields are the body keys that PATCH /services/{uuid} accepts.
var a12ServiceUpdateFields = []string{
	"name",
	"description",
	"instant_deploy",
	"docker_compose_raw",
	"connect_to_docker_network",
	"urls",
	"force_domain_override",
	"is_container_label_escape_enabled",
	"redact_all_env_values_in_logs",
	"include_coolify_default_variables",
}

// a12FindService loads one service of the team, or answers 404.
func a12FindService(r *web.Request, teamID int64, uuid string) (*models.Service, *web.Response) {
	if uuid == "" {
		return nil, web.JSON(map[string]any{"message": "UUID is required."}).WithStatus(http.StatusNotFound)
	}

	service, err := model.Query[models.Service]().
		WhereRelationEq("environment.project.team", "id", teamID).
		WhereEq("uuid", uuid).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return nil, web.JSON(map[string]any{"message": "Service not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("find service %s: %w", uuid, err))
	}

	return &service, nil
}

// a12ProjectServices lists the services of one project by their environment,
// as Project::services() does.
func a12ProjectServices(ctx context.Context, projectID int64) ([]models.Service, error) {
	environmentIDs, err := model.Query[models.Environment]().
		WhereEq("project_id", projectID).
		OrderBy("id").
		Pluck[int64](ctx, "id")
	if err != nil {
		return nil, fmt.Errorf("list the environments of project %d: %w", projectID, err)
	}
	if len(environmentIDs) == 0 {
		return nil, nil
	}

	services, err := model.Query[models.Service]().
		WhereIn("environment_id", environmentIDs).
		WhereNull("deleted_at").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the services of project %d: %w", projectID, err)
	}

	return services, nil
}

// a12ServiceDomains returns the domains of the applications of a service,
// sorted, as the update answer of the PHP controller lists them.
func a12ServiceDomains(ctx context.Context, serviceID int64) ([]string, error) {
	domains, err := model.Query[models.ServiceApplication]().
		WhereEq("service_id", serviceID).
		WhereNull("deleted_at").
		Pluck[*string](ctx, "fqdn")
	if err != nil {
		return nil, fmt.Errorf("list the domains of service %d: %w", serviceID, err)
	}

	result := make([]string, 0, len(domains))
	for _, domain := range domains {
		if domain != nil && strings.TrimSpace(*domain) != "" {
			result = append(result, *domain)
		}
	}
	sort.Strings(result)

	return result, nil
}

// a12TeamID returns the team of the request token, or the invalid token
// response of getTeamIdFromToken().
func a12TeamID(r *web.Request) (int64, *web.Response) {
	token := middleware.CurrentAPIToken(r.Context())
	if token == nil {
		return 0, a12InvalidToken()
	}
	teamID, err := strconv.ParseInt(strings.TrimSpace(token.TeamID), 10, 64)
	if err != nil {
		return 0, a12InvalidToken()
	}

	return teamID, nil
}

func a12InvalidToken() *web.Response {
	return web.JSON(map[string]any{
		"message": "Invalid token.",
		"docs":    "https://coolify.io/docs/api-reference/authorization",
	}).WithStatus(http.StatusBadRequest)
}

// a12CanWrite reports whether the token owner works on the whole team, the
// check that the PHP policies make before a write. The access-grant policies of
// M-17 narrow this further.
func a12CanWrite(r *web.Request, teamID int64) bool {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return false
	}
	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return false
	}

	return role.IsAdmin()
}

func a12Unauthorized() *web.Response {
	return web.JSON(map[string]any{"message": "This action is unauthorized."}).WithStatus(http.StatusForbidden)
}

func a12ValidationFailed(field, message string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  map[string][]string{field: {message}},
	}).WithStatus(http.StatusUnprocessableEntity)
}

// a12Audit records an API write, as auditLog() does in the PHP controllers.
func a12Audit(r *web.Request, event string, attrs map[string]any) {
	audit.LogRequest(r, event, attrs, "")
}

// a12Keys returns the keys of the columns a request wrote, sorted.
func a12Keys(values db.Values) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}
