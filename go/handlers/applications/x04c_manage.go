package applications

// X-04c: the application actions that the MCP tool table calls but that the
// rest of the API wave had left: delete, clone, move, the additional
// destinations, the rollback actions, and the pull request previews.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/handlers/deploy"
	"app/internal/audit"
	"app/internal/compose"
	"app/internal/containerfiles"
	"app/internal/docker"
	"app/internal/domains"
	"app/internal/scheduledjobs"
	"app/internal/ssh"
	"app/jobs"
	"app/models"
	"app/policies"
)

// X04cDelete answers DELETE /api/v1/applications/{uuid}.
func X04cDelete(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeleteApplication(application)); err != nil {
		return web.Fail(err)
	}

	if _, err := db.Table("applications").WhereEq("id", application.ID).Update(r.Context(), db.Values{
		"deleted_at": date.Now(r.Context()),
	}); err != nil {
		return web.Fail(fmt.Errorf("soft-delete application %s: %w", application.UUID, err))
	}

	if _, err := queue.Dispatch(r, jobs.DeleteResource{
		Kind: "application",
		ID:   application.ID,
		Options: &jobs.DeleteResourceOptions{
			DeleteVolumes:           a08QueryBoolean(r, "delete_volumes", true),
			DeleteConnectedNetworks: a08QueryBoolean(r, "delete_connected_networks", true),
			DeleteConfigurations:    a08QueryBoolean(r, "delete_configurations", true),
			DeleteBackups:           a08QueryBoolean(r, "delete_backups", false),
		},
	}); err != nil {
		return web.Fail(fmt.Errorf("queue the delete of application %s: %w", application.UUID, err))
	}

	audit.LogRequest(r, "api.application.deleted", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"application_name": application.Name,
	}, "info")

	return web.JSON(map[string]any{"message": "Application deletion request queued."})
}

// X04cMove answers POST /api/v1/applications/{uuid}/move.
func X04cMove(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}

	return x04cMoveResource(r, teamID, "Application", application.UUID, application.EnvironmentID, func(environmentID int64) error {
		if err := model.Update(r, application, db.Values{"environment_id": environmentID}); err != nil {
			return fmt.Errorf("move application %s: %w", application.UUID, err)
		}

		return nil
	})
}

// x04cMoveResource is moveResourceToEnvironment(): the move that an
// application and a service share.
func x04cMoveResource(r *web.Request, teamID int64, resourceType, resourceUUID string, currentEnvironmentID int64, move func(environmentID int64) error) *web.Response {
	input, failure := x04cObject(r)
	if failure != nil {
		return failure
	}
	if failure := x04cOnlyFields(input, []string{"environment_uuid"}); failure != nil {
		return failure
	}
	environmentUUID, _ := input["environment_uuid"].(string)
	if strings.TrimSpace(environmentUUID) == "" {
		return x04cValidation(map[string][]string{"environment_uuid": {"The environment uuid field is required."}})
	}

	environment, err := model.Query[models.Environment]().
		With("project").
		WhereRelationEq("project.team", "id", teamID).
		WhereEq("uuid", environmentUUID).
		First(r)
	if db.IsNotFound(err) || environment.Project == nil {
		return x04cMessage(http.StatusNotFound, "Target environment not found or not owned by your team.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load environment %s: %w", environmentUUID, err))
	}
	if err := auth.Authorize(r.Context(), policies.UpdateEnvironment(&environment)); err != nil {
		return web.Fail(err)
	}
	if currentEnvironmentID == environment.ID {
		return x04cMessage(http.StatusBadRequest, resourceType+" is already in this environment.")
	}

	oldEnvironment, err := model.Query[models.Environment]().With("project").Find(r.Context(), currentEnvironmentID)
	oldProjectUUID := ""
	oldEnvironmentUUID := ""
	if err == nil {
		oldEnvironmentUUID = oldEnvironment.UUID
		if oldEnvironment.Project != nil {
			oldProjectUUID = oldEnvironment.Project.UUID
		}
	} else if !db.IsNotFound(err) {
		return web.Fail(fmt.Errorf("load environment %d: %w", currentEnvironmentID, err))
	}

	if err := move(environment.ID); err != nil {
		return web.Fail(err)
	}

	lowerType := strings.ToLower(resourceType)
	audit.LogRequest(r, "api."+lowerType+".moved", map[string]any{
		"team_id":               teamID,
		"resource_uuid":         resourceUUID,
		"resource_type":         lowerType,
		"from_project_uuid":     x04cNilIfEmpty(oldProjectUUID),
		"from_environment_uuid": x04cNilIfEmpty(oldEnvironmentUUID),
		"to_project_uuid":       environment.Project.UUID,
		"to_environment_uuid":   environment.UUID,
	}, "info")

	return web.JSON(map[string]any{
		"message":          resourceType + " moved successfully.",
		"uuid":             resourceUUID,
		"project_uuid":     environment.Project.UUID,
		"environment_uuid": environment.UUID,
	})
}

// X04cClone answers POST /api/v1/applications/{uuid}/clone.
func X04cClone(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}

	input, failure := x04cObject(r)
	if failure != nil {
		return failure
	}
	if failure := x04cOnlyFields(input, []string{"destination_uuid", "name", "clone_volumes"}); failure != nil {
		return failure
	}
	destinationUUID, _ := input["destination_uuid"].(string)
	if strings.TrimSpace(destinationUUID) == "" {
		return x04cValidation(map[string][]string{"destination_uuid": {"The destination uuid field is required."}})
	}
	if name, present := input["name"]; present {
		text, ok := name.(string)
		if !ok || utf8.RuneCountInString(text) < 3 || utf8.RuneCountInString(text) > 255 || !a07NamePattern.MatchString(text) {
			return x04cValidation(map[string][]string{"name": {"The name format is invalid."}})
		}
	}
	cloneVolumes, _ := input["clone_volumes"].(bool)
	if cloneVolumes && !a08TokenCan(r, "deploy") {
		return web.JSON(map[string]any{
			"message": "Missing required permissions: deploy",
		}).WithStatus(http.StatusForbidden)
	}

	destination, server, failure := x04cDestination(r, teamID, destinationUUID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.PlaceResource(server)); err != nil {
		return web.Fail(err)
	}

	overrides := x04cCloneOverrides{UUID: x04cNewPublicID()}
	if name, ok := input["name"].(string); ok && name != "" {
		overrides.Name = name
	}

	clone, err := x04cCloneApplication(r.Context(), application, destination, server, overrides, cloneVolumes)
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "api.application.cloned", map[string]any{
		"team_id":          teamID,
		"source_uuid":      application.UUID,
		"application_uuid": clone.UUID,
		"application_name": clone.Name,
		"destination_uuid": destination.UUID,
		"clone_volumes":    cloneVolumes,
	}, "info")

	return web.JSON(map[string]any{
		"uuid":    clone.UUID,
		"message": "Application cloned.",
	}).WithStatus(http.StatusCreated)
}

// X04cDestinations answers GET /api/v1/applications/{uuid}/destinations.
func X04cDestinations(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewApplication(application)); err != nil {
		return web.Fail(err)
	}

	rows := []map[string]any{}
	primary, err := x04cApplicationDestination(r.Context(), application)
	if err != nil {
		return web.Fail(err)
	}
	if primary != nil {
		rows = append(rows, map[string]any{
			"uuid":        primary.UUID,
			"name":        primary.Name,
			"network":     primary.Network,
			"server_uuid": x04cServerUUID(primary.Server),
			"server_id":   primary.ServerID,
			"is_primary":  true,
		})
	}

	additional, err := model.Related[models.ApplicationAdditionalNetwork](application, "additional_networks").With("server").Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the additional destinations of application %s: %w", application.UUID, err))
	}
	for index := range additional {
		network := &additional[index]
		serverID := network.Join.ServerID
		if serverID == 0 {
			serverID = network.ServerID
		}
		rows = append(rows, map[string]any{
			"uuid":        network.UUID,
			"name":        network.Name,
			"network":     network.Network,
			"server_uuid": x04cServerUUID(network.Server),
			"server_id":   serverID,
			"is_primary":  false,
		})
	}

	return web.JSON(rows)
}

// X04cDestinationAdd answers POST /api/v1/applications/{uuid}/destinations.
func X04cDestinationAdd(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}

	input, failure := x04cObject(r)
	if failure != nil {
		return failure
	}
	if failure := x04cOnlyFields(input, []string{"destination_uuid"}); failure != nil {
		return failure
	}
	destinationUUID, _ := input["destination_uuid"].(string)
	if strings.TrimSpace(destinationUUID) == "" {
		return x04cValidation(map[string][]string{"destination_uuid": {"The destination uuid field is required."}})
	}

	destination, server, failure := x04cDestination(r, teamID, destinationUUID)
	if failure != nil {
		return failure
	}
	if destination == nil {
		return x04cMessage(http.StatusNotFound, "Destination not found.")
	}
	if err := auth.Authorize(r.Context(), policies.PlaceResource(server)); err != nil {
		return web.Fail(err)
	}

	if application.DestinationID != nil && *application.DestinationID == destination.ID &&
		application.DestinationType != nil && *application.DestinationType == models.StandaloneDockerMorphName {
		return x04cMessage(http.StatusUnprocessableEntity, "Destination is already the primary destination.")
	}

	attached, err := db.Table("additional_destinations").
		WhereEq("application_id", application.ID).
		WhereEq("standalone_docker_id", destination.ID).
		Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check the destinations of application %s: %w", application.UUID, err))
	}
	if attached {
		return x04cMessage(http.StatusUnprocessableEntity, "Destination is already attached.")
	}

	primary, err := x04cApplicationDestination(r.Context(), application)
	if err != nil {
		return web.Fail(err)
	}
	if primary != nil && primary.ServerID == destination.ServerID {
		return x04cMessage(http.StatusUnprocessableEntity, "Cannot attach a destination on the same server as the primary destination.")
	}
	serverAttached, err := db.Table("additional_destinations").
		WhereEq("application_id", application.ID).
		WhereEq("server_id", destination.ServerID).
		Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check the servers of application %s: %w", application.UUID, err))
	}
	if serverAttached {
		return x04cMessage(http.StatusUnprocessableEntity, "A destination on this server is already attached.")
	}

	if err := db.Table("additional_destinations").Insert(r.Context(), db.Values{
		"application_id":       application.ID,
		"standalone_docker_id": destination.ID,
		"server_id":            destination.ServerID,
	}); err != nil {
		return web.Fail(fmt.Errorf("attach destination %s to application %s: %w", destination.UUID, application.UUID, err))
	}

	audit.LogRequest(r, "api.application.destination_added", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"destination_uuid": destination.UUID,
	}, "info")

	return web.JSON(map[string]any{
		"message": "Destination attached.",
		"uuid":    destination.UUID,
	}).WithStatus(http.StatusCreated)
}

// X04cDestinationRemove answers DELETE
// /api/v1/applications/{uuid}/destinations/{destination_uuid}.
func X04cDestinationRemove(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}

	destination, _, failure := x04cDestination(r, teamID, r.PathValue("destination_uuid"))
	if failure != nil {
		return failure
	}
	if destination == nil {
		return x04cMessage(http.StatusNotFound, "Destination not found.")
	}
	if application.DestinationID != nil && *application.DestinationID == destination.ID &&
		application.DestinationType != nil && *application.DestinationType == models.StandaloneDockerMorphName {
		return x04cMessage(http.StatusUnprocessableEntity, "Cannot remove the primary destination.")
	}

	attached, err := db.Table("additional_destinations").
		WhereEq("application_id", application.ID).
		WhereEq("standalone_docker_id", destination.ID).
		First[struct {
		ServerID int64 `db:"server_id"`
	}](r.Context())
	if db.IsNotFound(err) {
		return x04cMessage(http.StatusNotFound, "Destination not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load the destination %s of application %s: %w", destination.UUID, application.UUID, err))
	}

	if _, err := db.Table("additional_destinations").
		WhereEq("application_id", application.ID).
		WhereEq("standalone_docker_id", destination.ID).
		WhereEq("server_id", attached.ServerID).
		Delete(r.Context()); err != nil {
		return web.Fail(fmt.Errorf("detach destination %s from application %s: %w", destination.UUID, application.UUID, err))
	}

	audit.LogRequest(r, "api.application.destination_removed", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"destination_uuid": destination.UUID,
	}, "info")

	return web.JSON(map[string]any{"message": "Destination detached."})
}

// X04cRollbackImages answers GET /api/v1/applications/{uuid}/rollback-images.
func X04cRollbackImages(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewApplication(application)); err != nil {
		return web.Fail(err)
	}

	images, err := x04cRollbackImages(r, application)
	if err != nil {
		return web.JSON(map[string]any{"current": nil, "images": []any{}})
	}

	return web.JSON(images)
}

// X04cRollback answers POST /api/v1/applications/{uuid}/rollback.
func X04cRollback(r *web.Request) *web.Response {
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

	input, failure := x04cObject(r)
	if failure != nil {
		return failure
	}
	if failure := x04cOnlyFields(input, []string{"commit"}); failure != nil {
		return failure
	}
	commit, _ := input["commit"].(string)
	if strings.TrimSpace(commit) == "" {
		return x04cValidation(map[string][]string{"commit": {"The commit field is required."}})
	}
	commit = strings.TrimSpace(commit)
	if !x04cGitRef.MatchString(commit) {
		return x04cValidation(map[string][]string{"commit": {"The rollback commit format is invalid."}})
	}

	allowed, err := x04cAllowsRollbackTo(r, application, commit)
	if err != nil {
		return web.JSON(map[string]any{
			"message": "Validation failed.",
			"errors":  map[string][]string{"commit": {"The commit is not a rollback image or a successful deployment of this application."}},
		}).WithStatus(http.StatusUnprocessableEntity)
	}
	if !allowed {
		return web.JSON(map[string]any{
			"message": "Validation failed.",
			"errors":  map[string][]string{"commit": {"The commit is not a rollback image or a successful deployment of this application."}},
		}).WithStatus(http.StatusUnprocessableEntity)
	}

	deploymentUUID := x04cNewPublicID()
	result, err := deploy.A09QueueApplication(r.Context(), application, deploy.A09QueueOptions{
		DeploymentUUID: deploymentUUID,
		Commit:         commit,
		IsAPI:          true,
	})
	if err != nil {
		return web.Fail(fmt.Errorf("queue the rollback of application %s: %w", application.UUID, err))
	}
	if result.Status == "queue_full" {
		return x04cMessage(http.StatusBadRequest, "Deployment queue is full. Please wait for existing deployments to complete.")
	}
	if result.Status == "skipped" {
		return web.JSON(map[string]any{"message": result.Message})
	}

	if _, err := db.Table("application_deployment_queues").
		WhereEq("deployment_uuid", deploymentUUID).
		Update(r.Context(), db.Values{"rollback": true}); err != nil {
		return web.Fail(fmt.Errorf("mark deployment %s as a rollback: %w", deploymentUUID, err))
	}

	audit.LogRequest(r, "api.application.rollback_queued", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"deployment_uuid":  deploymentUUID,
		"commit":           commit,
	}, "info")

	return web.JSON(map[string]any{
		"message":         "Rollback deployment queued.",
		"deployment_uuid": deploymentUUID,
	})
}

// X04cPreviewLogs answers GET
// /api/v1/applications/{uuid}/previews/{pull_request_id}/logs.
func X04cPreviewLogs(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewApplication(application)); err != nil {
		return web.Fail(err)
	}

	pullRequestID, ok := a09PullRequestPath(r.PathValue("pull_request_id"))
	if !ok {
		return x04cMessage(http.StatusUnprocessableEntity, "Invalid pull_request_id.")
	}
	exists, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereEq("pull_request_id", pullRequestID).
		Exists(r.Context())
	if err != nil {
		return web.Fail(fmt.Errorf("check preview %d of application %s: %w", pullRequestID, application.UUID, err))
	}
	if !exists {
		return x04cMessage(http.StatusNotFound, "Preview not found.")
	}

	return x04cApplicationLogs(r, application, int(pullRequestID))
}

// Logs answers GET /api/v1/applications/{uuid}/logs: the logs of the running
// container of an application.
func Logs(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.ViewApplication(application)); err != nil {
		return web.Fail(err)
	}

	return x04cApplicationLogs(r, application, 0)
}

// x04cApplicationLogs reads the logs of the container of an application, or of
// one of its previews (pullRequestID above 0), as ApplicationsController::
// logs_by_uuid does once it has found the application and the preview.
func x04cApplicationLogs(r *web.Request, application *models.Application, pullRequestID int) *web.Response {
	server, err := application.DestinationServer(r.Context())
	if err != nil {
		return web.Fail(err)
	}
	// PHP lists no containers of a swarm server, so there is nothing to read.
	if server == nil || server.IsSwarm() {
		return x04cMessage(http.StatusBadRequest, "Application is not running.")
	}
	target, err := containerfiles.TargetForServer(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	runner := ssh.NewRunner(ssh.DefaultOptions())

	containers, err := x04cPreviewContainers(r.Context(), runner, target, application.UUID, pullRequestID)
	if err != nil {
		return web.Fail(fmt.Errorf("list the containers of application %s: %w", application.UUID, err))
	}
	if len(containers) == 0 {
		return x04cMessage(http.StatusBadRequest, "Application is not running.")
	}

	container := containers[0]
	if serviceName := strings.TrimSpace(r.URL.Query().Get("service_name")); serviceName != "" {
		found := false
		for _, candidate := range containers {
			if candidate.Service == serviceName {
				container = candidate
				found = true
				break
			}
		}
		if !found {
			return x04cMessage(http.StatusNotFound, "No container found for service_name '"+serviceName+"'.")
		}
	} else {
		for _, candidate := range containers {
			if candidate.State == "running" {
				container = candidate
				break
			}
		}
	}

	lines := docker.NormalizeLogLines(r.URL.Query().Get("lines"), 100, 10000)
	showTimestamps := docker.ParseLogTimestampFlag(r.URL.Query().Get("show_timestamps"))
	result, err := runner.Run(r.Context(), target, []string{
		docker.ContainerLogsCommand(false, container.ID, lines, showTimestamps),
	}, ssh.RunOptions{})
	if err != nil {
		return web.Fail(fmt.Errorf("read the logs of application %s: %w", application.UUID, err))
	}

	secrets, err := x04cPreviewLogSecrets(r.Context(), application)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"logs": secrets.Redact(docker.RemoveAnsiColors(result.Stdout))})
}

// X04cPreviewUpdate answers PATCH
// /api/v1/applications/{uuid}/previews/{pull_request_id}.
func X04cPreviewUpdate(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
		return web.Fail(err)
	}

	pullRequestID, ok := a09PullRequestPath(r.PathValue("pull_request_id"))
	if !ok {
		return x04cMessage(http.StatusUnprocessableEntity, "Invalid pull_request_id.")
	}
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereEq("pull_request_id", pullRequestID).
		First(r)
	if db.IsNotFound(err) {
		return x04cMessage(http.StatusNotFound, "Preview not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load preview %d of application %s: %w", pullRequestID, application.UUID, err))
	}

	input, failure := x04cObject(r)
	if failure != nil {
		return failure
	}
	isCompose := application.BuildPack == models.BuildPackDockerCompose
	allowed := []string{"force_domain_override"}
	if isCompose {
		allowed = append(allowed, "docker_compose_domains")
	} else {
		allowed = append(allowed, "domains")
	}
	if failure := x04cOnlyFields(input, allowed); failure != nil {
		return failure
	}

	force, _ := input["force_domain_override"].(bool)
	var fqdn *string
	var composePayload any
	if isCompose {
		payload, failure := x04cPreviewComposeDomains(r, application, &preview, input)
		if failure != nil {
			return failure
		}
		fqdn = payload.fqdn
		composePayload = payload.response
		preview.DockerComposeDomains = payload.raw
	} else {
		raw, present := input["domains"]
		if !present {
			return x04cValidation(map[string][]string{"domains": {"The domains field is required."}})
		}
		text, ok := raw.(string)
		if !ok {
			return x04cValidation(map[string][]string{"domains": {"The domains field must be a string."}})
		}
		if errors := x04cDomainErrors(text); len(errors) > 0 {
			return x04cValidation(map[string][]string{"domains": errors})
		}
		fqdn = domains.NormalizeApplicationDomains(text)
	}

	urls := x04cDomainURLs(fqdn)
	if x04cDuplicateURLs(urls) {
		return x04cValidation(map[string][]string{x04cDomainField(isCompose): {"The same domain cannot be configured more than once."}})
	}
	if conflict := x04cPreviewDomainConflict(r, teamID, &preview, urls, force); conflict != nil {
		return conflict
	}

	fqdnText := x04cDerefString(fqdn)
	overrides := x04cNormalizeOverrides(fqdnText, preview.DomainPortOverrides)
	preview.FQDN = fqdn
	preview.DomainPortOverrides = overrides
	values := db.Values{
		"fqdn":                  fqdnText,
		"domain_port_overrides": overrides,
	}
	if isCompose {
		values["docker_compose_domains"] = x04cDerefString(preview.DockerComposeDomains)
	}
	if err := model.Update(r, &preview, values); err != nil {
		return web.Fail(fmt.Errorf("update preview %d of application %s: %w", pullRequestID, application.UUID, err))
	}
	refreshed, err := model.Query[models.ApplicationPreview]().WhereEq("id", preview.ID).First(r)
	if err == nil {
		preview = refreshed
	}

	audit.LogRequest(r, "api.application.preview_updated", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"pull_request_id":  preview.PullRequestID,
		"changed_fields":   []string{x04cDomainField(isCompose)},
	}, "info")

	body := map[string]any{
		"uuid":                   preview.UUID,
		"pull_request_id":        preview.PullRequestID,
		"domains":                preview.FQDN,
		"docker_compose_domains": composePayload,
		"domain_port_overrides":  a09PortOverrides(preview.DomainPortOverrides),
	}

	return web.JSON(body)
}

// X04cPreviewDelete answers DELETE
// /api/v1/applications/{uuid}/previews/{pull_request_id}.
func X04cPreviewDelete(r *web.Request) *web.Response {
	teamID, failure := a07TeamID(r)
	if failure != nil {
		return failure
	}

	application, failure := a08FindApplication(r, teamID)
	if failure != nil {
		return failure
	}
	if err := auth.Authorize(r.Context(), policies.DeleteApplication(application)); err != nil {
		return web.Fail(err)
	}

	pullRequestID, ok := a09PullRequestPath(r.PathValue("pull_request_id"))
	if !ok {
		return x04cMessage(http.StatusUnprocessableEntity, "Invalid pull_request_id.")
	}
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereEq("pull_request_id", pullRequestID).
		First(r)
	if db.IsNotFound(err) {
		return x04cMessage(http.StatusNotFound, "Preview not found.")
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load preview %d of application %s: %w", pullRequestID, application.UUID, err))
	}

	if _, err := queue.Dispatch(r, jobs.DeleteResource{Kind: "application-preview", ID: preview.ID}); err != nil {
		return web.Fail(fmt.Errorf("queue the delete of preview %d: %w", pullRequestID, err))
	}

	audit.LogRequest(r, "api.application.preview_deleted", map[string]any{
		"team_id":          teamID,
		"application_uuid": application.UUID,
		"pull_request_id":  pullRequestID,
	}, "info")

	return web.JSON(map[string]any{"message": "Preview deletion request queued."})
}

// x04cCloneOverrides are the fields a clone replaces.
type x04cCloneOverrides struct {
	UUID string
	Name string
}

// x04cCloneApplication is clone_application(): it copies the application, its
// settings, tags, scheduled tasks, storages, and environment variables.
func x04cCloneApplication(ctx context.Context, source *models.Application, destination *models.StandaloneDocker, server *models.Server, overrides x04cCloneOverrides, cloneVolumes bool) (*models.Application, error) {
	loaded, err := model.Query[models.Application]().
		With("settings").
		WhereEq("id", source.ID).
		First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load application %s: %w", source.UUID, err)
	}

	name := overrides.Name
	if name == "" {
		name = "clone-of-" + x04cLimitRunes(loaded.Name, 20) + "-" + overrides.UUID
	}
	fqdn := loaded.FQDN
	if server.ProxyType() != models.ProxyNone && loaded.Settings != nil && loaded.Settings.IsContainerLabelReadonlyEnabled {
		generated := a07GenerateURL(nil, server, overrides.UUID)
		fqdn = &generated
	}

	clone := loaded
	clone.ID = 0
	clone.UUID = overrides.UUID
	clone.Name = name
	clone.FQDN = fqdn
	clone.Status = "exited"
	clone.DestinationID = &destination.ID
	morph := models.StandaloneDockerMorphName
	clone.DestinationType = &morph
	clone.DeletedAt = nil
	clone.CreatedAt = nil
	clone.UpdatedAt = nil
	clone.Settings = nil
	clone.Environment = nil
	clone.PrivateKey = nil
	clone.Previews = nil
	clone.AdditionalServers = nil
	clone.AdditionalNetworks = nil
	if err := model.Create(ctx, &clone); err != nil {
		return nil, fmt.Errorf("create the clone of application %s: %w", source.UUID, err)
	}

	if loaded.Settings != nil {
		settings := *loaded.Settings
		settings.ID = 0
		settings.ApplicationID = clone.ID
		settings.CreatedAt = nil
		settings.UpdatedAt = nil
		if err := model.Create(ctx, &settings); err != nil {
			return nil, fmt.Errorf("copy the settings of application %s: %w", source.UUID, err)
		}
	}

	tagIDs, err := db.Table("taggables").
		WhereEq("taggable_type", models.ApplicationMorphName).
		WhereEq("taggable_id", source.ID).
		Pluck[int64](ctx, "tag_id")
	if err != nil {
		return nil, fmt.Errorf("list the tags of application %s: %w", source.UUID, err)
	}
	for _, tagID := range tagIDs {
		if err := db.Table("taggables").Insert(ctx, db.Values{
			"tag_id":        tagID,
			"taggable_type": models.ApplicationMorphName,
			"taggable_id":   clone.ID,
		}); err != nil {
			return nil, fmt.Errorf("copy tag %d of application %s: %w", tagID, source.UUID, err)
		}
	}

	tasks, err := model.Query[models.ScheduledTask]().WhereEq("application_id", source.ID).Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the scheduled tasks of application %s: %w", source.UUID, err)
	}
	for index := range tasks {
		task := tasks[index]
		task.ID = 0
		task.UUID = ""
		task.ApplicationID = &clone.ID
		task.ServiceID = nil
		task.TeamID = server.TeamID
		task.CreatedAt = nil
		task.UpdatedAt = nil
		if err := model.Create(ctx, &task); err != nil {
			return nil, fmt.Errorf("copy scheduled task %s of application %s: %w", tasks[index].UUID, source.UUID, err)
		}
	}

	sourceServer, err := source.DestinationServer(ctx)
	if err != nil {
		return nil, err
	}
	volumes, err := model.Query[models.LocalPersistentVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", source.ID).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the volumes of application %s: %w", source.UUID, err)
	}
	for index := range volumes {
		volume := volumes[index]
		sourceName := volume.Name
		name := ""
		switch {
		case volume.StandaloneSqliteID != nil:
			name = clone.UUID + "-" + volume.Name
		case strings.HasPrefix(volume.Name, source.UUID):
			name = strings.Replace(volume.Name, source.UUID, clone.UUID, 1)
		default:
			suffix := volume.Name
			if last := strings.LastIndex(volume.Name, "-"); last >= 0 {
				suffix = volume.Name[last+1:]
			}
			name = clone.UUID + "-" + suffix
		}
		volume.ID = 0
		volume.UUID = ""
		volume.Name = name
		volume.ResourceID = &clone.ID
		resourceType := models.ApplicationMorphName
		volume.ResourceType = &resourceType
		volume.StandaloneSqliteID = nil
		volume.CreatedAt = nil
		volume.UpdatedAt = nil
		if err := model.Create(ctx, &volume); err != nil {
			return nil, fmt.Errorf("copy volume %s of application %s: %w", sourceName, source.UUID, err)
		}
		if cloneVolumes && sourceServer != nil {
			if _, err := queue.Dispatch(ctx, jobs.VolumeClone{
				SourceVolume:       sourceName,
				TargetVolume:       volume.Name,
				SourceServerID:     sourceServer.ID,
				TargetServerID:     &server.ID,
				PersistentVolumeID: volume.ID,
			}); err != nil {
				return nil, fmt.Errorf("queue the copy of volume %s: %w", sourceName, err)
			}
		}
	}

	files, err := model.Query[models.LocalFileVolume]().
		WhereEq("resource_type", models.ApplicationMorphName).
		WhereEq("resource_id", source.ID).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the file storages of application %s: %w", source.UUID, err)
	}
	for index := range files {
		file := files[index]
		file.ID = 0
		file.UUID = ""
		file.ResourceID = &clone.ID
		resourceType := models.ApplicationMorphName
		file.ResourceType = &resourceType
		file.CreatedAt = nil
		file.UpdatedAt = nil
		if err := model.Create(ctx, &file); err != nil {
			return nil, fmt.Errorf("copy file storage %s of application %s: %w", files[index].UUID, source.UUID, err)
		}
	}

	links, err := model.Query[models.SecretManagerLink]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", source.ID).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the secret manager links of application %s: %w", source.UUID, err)
	}
	for index := range links {
		link := links[index]
		link.ID = 0
		link.UUID = ""
		link.ResourceableID = clone.ID
		link.CreatedAt = nil
		link.UpdatedAt = nil
		if err := model.Create(ctx, &link); err != nil {
			return nil, fmt.Errorf("copy secret manager link %s of application %s: %w", links[index].UUID, source.UUID, err)
		}
	}

	if err := x04cCopyEnvironmentVariables(ctx, source.ID, clone.ID); err != nil {
		return nil, err
	}

	return &clone, nil
}

// x04cCopyEnvironmentVariables copies the variables of one application to
// another, production and preview values included.
func x04cCopyEnvironmentVariables(ctx context.Context, sourceID, targetID int64) error {
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", sourceID).
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the environment variables of application %d: %w", sourceID, err)
	}
	previewKeys := map[string]bool{}
	for index := range variables {
		if variables[index].IsPreview {
			previewKeys[variables[index].Key] = true
		}
	}
	for index := range variables {
		variable := variables[index]
		// The creating hook of a production variable writes its preview copy,
		// so a preview source row replaces that copy instead of doubling it.
		if variable.IsPreview {
			if _, err := db.Table("environment_variables").
				WhereEq("resourceable_type", models.ApplicationMorphName).
				WhereEq("resourceable_id", targetID).
				WhereEq("is_preview", true).
				WhereEq("key", variable.Key).
				Delete(ctx); err != nil {
				return fmt.Errorf("replace the preview copy of %s: %w", variable.Key, err)
			}
		}
		variable.ID = 0
		variable.UUID = ""
		variable.ResourceableID = &targetID
		resourceType := models.ApplicationMorphName
		variable.ResourceableType = &resourceType
		variable.CreatedAt = nil
		variable.UpdatedAt = nil
		if err := model.Create(ctx, &variable); err != nil {
			return fmt.Errorf("copy environment variable %s: %w", variable.Key, err)
		}
	}

	// The creating hook writes a preview copy of each production variable. The
	// source preview set is authoritative, so drop the copies it does not have.
	copies, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", targetID).
		WhereEq("is_preview", true).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the preview copies of application %d: %w", targetID, err)
	}
	for index := range copies {
		if previewKeys[copies[index].Key] {
			continue
		}
		if _, err := db.Table("environment_variables").WhereEq("id", copies[index].ID).Delete(ctx); err != nil {
			return fmt.Errorf("drop the preview copy of %s: %w", copies[index].Key, err)
		}
	}

	return nil
}

// x04cApplicationDestination loads the primary destination of an application.
func x04cApplicationDestination(ctx context.Context, application *models.Application) (*models.StandaloneDocker, error) {
	if application.DestinationID == nil || application.DestinationType == nil {
		return nil, nil
	}
	if *application.DestinationType != models.StandaloneDockerMorphName {
		return nil, nil
	}

	destination, err := model.Query[models.StandaloneDocker]().With("server").Find(ctx, *application.DestinationID)
	if err != nil {
		return nil, err
	}

	return &destination, nil
}

// x04cDestination resolves a standalone or swarm destination of the team and
// its server, or answers the 404 of the controller.
func x04cDestination(r *web.Request, teamID int64, uuid string) (*models.StandaloneDocker, *models.Server, *web.Response) {
	destination, err := model.Query[models.StandaloneDocker]().
		WhereEq("uuid", uuid).
		WhereHas("server", func(server *model.Builder[models.Server]) *model.Builder[models.Server] {
			return server.WhereEq("team_id", teamID)
		}).
		First(r)
	if err != nil && !db.IsNotFound(err) {
		return nil, nil, web.Fail(fmt.Errorf("load destination %s: %w", uuid, err))
	}
	if db.IsNotFound(err) {
		return nil, nil, x04cMessage(http.StatusNotFound, "Destination not found.")
	}

	server, err := model.Query[models.Server]().With("settings").Find(r.Context(), destination.ServerID)
	if err != nil {
		return nil, nil, web.Fail(fmt.Errorf("load server %d: %w", destination.ServerID, err))
	}
	if !server.CanHostResources() {
		return nil, nil, x04cMessage(http.StatusNotFound, "Destination not found.")
	}

	return &destination, &server, nil
}

// x04cPreviewContainer is one container of a preview.
type x04cPreviewContainer struct {
	ID      string
	State   string
	Image   string
	Service string
}

// x04cPreviewContainers lists the containers of one preview.
func x04cPreviewContainers(ctx context.Context, runner *ssh.Runner, target ssh.Target, applicationUUID string, pullRequestID int) ([]x04cPreviewContainer, error) {
	result, err := runner.Run(ctx, target, docker.DockerPsByOwnerCommands("application", applicationUUID, nil, "{{json .}}", true, nil), ssh.RunOptions{})
	if err != nil {
		return nil, err
	}
	containers := []x04cPreviewContainer{}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(result.Stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row struct {
			ID     string `json:"ID"`
			State  string `json:"State"`
			Image  string `json:"Image"`
			Labels string `json:"Labels"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		if row.ID == "" || seen[row.ID] {
			continue
		}
		labels := x04cLabels(row.Labels)
		value := labels["coolify.pullRequestId"]
		id, _ := strconv.Atoi(value)
		if id != pullRequestID {
			continue
		}
		seen[row.ID] = true
		containers = append(containers, x04cPreviewContainer{
			ID:      row.ID,
			State:   row.State,
			Image:   row.Image,
			Service: labels["com.docker.compose.service"],
		})
	}

	return containers, nil
}

func x04cLabels(raw string) map[string]string {
	labels := map[string]string{}
	for _, entry := range strings.Split(raw, ",") {
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) == 2 {
			labels[parts[0]] = parts[1]
		}
	}

	return labels
}

// x04cPreviewLogSecrets are the values that the logs of a preview hide.
func x04cPreviewLogSecrets(ctx context.Context, application *models.Application) (scheduledjobs.Secrets, error) {
	secrets := scheduledjobs.Secrets{}
	variables, err := model.Query[models.EnvironmentVariable]().
		WhereEq("resourceable_type", models.ApplicationMorphName).
		WhereEq("resourceable_id", application.ID).
		Get(ctx)
	if err != nil {
		return secrets, fmt.Errorf("list the variables of application %s: %w", application.UUID, err)
	}
	redactAll := application.RedactsAllEnvValuesInLogs()
	for index := range variables {
		value := variables[index].PlainValue()
		if value == "" {
			continue
		}
		if variables[index].IsShownOnce || redactAll {
			secrets.Known = append(secrets.Known, value)
		}
	}
	for _, value := range x04cPreviewColumns(application) {
		if value != "" {
			secrets.Locked = append(secrets.Locked, value)
		}
	}

	return secrets, nil
}

func x04cPreviewColumns(application *models.Application) []string {
	values := []string{}
	if application.HTTPBasicAuthPassword != nil {
		values = append(values, application.HTTPBasicAuthPassword.Value)
	}

	return values
}

// x04cRollbackImages is GetRollbackImages::handle().
func x04cRollbackImages(r *web.Request, application *models.Application) (map[string]any, error) {
	var current *string
	images := []map[string]any{}
	seen := map[string]bool{}

	server, err := application.DestinationServer(r.Context())
	if err != nil {
		return nil, err
	}
	repositories := x04cRollbackRepositories(application)
	if server != nil && server.IsFunctional() {
		target, err := containerfiles.TargetForServer(r.Context(), server)
		if err != nil {
			return nil, err
		}
		runner := ssh.NewRunner(ssh.DefaultOptions())
		output, err := runner.Run(r.Context(), target, []string{
			"docker images --format '{{.Repository}}#{{.Tag}}#{{.CreatedAt}}'",
		}, ssh.RunOptions{})
		if err != nil {
			return nil, err
		}
		current, _ = x04cCurrentTag(r, runner, target, application, repositories)
		for _, line := range strings.Split(strings.TrimSpace(output.Stdout), "\n") {
			parts := strings.Split(line, "#")
			if len(parts) < 2 || !x04cContains(repositories, parts[0]) || parts[1] == "" {
				continue
			}
			if seen[parts[1]] {
				continue
			}
			seen[parts[1]] = true
			image := map[string]any{
				"tag":        parts[1],
				"created_at": nil,
				"is_current": current != nil && parts[1] == *current,
				"source":     "local",
			}
			if len(parts) > 2 && parts[2] != "" {
				image["created_at"] = parts[2]
			}
			images = append(images, image)
		}
	}

	registry, err := x04cRegistryImages(r.Context(), application, current)
	if err != nil {
		return nil, err
	}
	for _, image := range registry {
		tag, _ := image["tag"].(string)
		if seen[tag] {
			continue
		}
		seen[tag] = true
		images = append(images, image)
	}

	payload := map[string]any{"current": nil, "images": images}
	if current != nil {
		payload["current"] = *current
	}

	return payload, nil
}

// x04cRollbackRepositories is GetRollbackImages::imageRepositories().
func x04cRollbackRepositories(application *models.Application) []string {
	if application.BuildPack == models.BuildPackDockerCompose && application.DockerComposeRaw != nil {
		document, err := compose.ParseComposeDocument(*application.DockerComposeRaw)
		if err != nil {
			return nil
		}
		services, _ := document.Root["services"].(map[string]any)
		repositories := make([]string, 0, len(document.ServiceKeys))
		for _, service := range document.ServiceKeys {
			repositories = append(repositories, application.UUID+"_"+service)
		}
		_ = services

		return repositories
	}
	if application.DockerRegistryImageName != nil && *application.DockerRegistryImageName != "" {
		return []string{*application.DockerRegistryImageName}
	}

	return []string{application.UUID}
}

// x04cCurrentTag is GetRollbackImages::currentTag().
func x04cCurrentTag(r *web.Request, runner *ssh.Runner, target ssh.Target, application *models.Application, repositories []string) (*string, error) {
	result, err := runner.Run(r.Context(), target, docker.DockerPsByOwnerCommands("application", application.UUID, nil, "{{json .}}", true, nil), ssh.RunOptions{})
	if err != nil {
		return nil, err
	}
	tags := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(result.Stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row struct {
			State  string `json:"State"`
			Image  string `json:"Image"`
			Labels string `json:"Labels"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil || row.State != "running" {
			continue
		}
		labels := x04cLabels(row.Labels)
		if value, present := labels["coolify.pullRequestId"]; present && value != "0" {
			continue
		}
		for _, repository := range repositories {
			if strings.HasPrefix(row.Image, repository+":") {
				tag := strings.TrimPrefix(row.Image, repository+":")
				if tag != "" && !x04cContains(tags, tag) {
					tags = append(tags, tag)
				}
				break
			}
		}
	}
	if len(tags) != 1 {
		return nil, nil
	}

	return &tags[0], nil
}

// x04cRegistryImages is GetRollbackImages::registryImages().
func x04cRegistryImages(ctx context.Context, application *models.Application, current *string) ([]map[string]any, error) {
	if application.DockerRegistryImageName == nil || *application.DockerRegistryImageName == "" ||
		application.BuildPack == models.BuildPackDockerImage ||
		application.BuildPack == models.BuildPackDockerCompose ||
		(application.Dockerfile != nil && *application.Dockerfile != "") {
		return nil, nil
	}

	rows, err := db.Select[struct {
		Commit     string  `db:"commit"`
		DeployedAt *string `db:"deployed_at"`
	}](ctx, `select commit, max(updated_at)::text as deployed_at from application_deployment_queues
		where application_id = ? and status = ? and pull_request_id = 0
		and commit is not null and commit <> 'HEAD'
		group by commit order by deployed_at desc limit 10`, application.ID, string(models.DeploymentFinished))
	if err != nil {
		return nil, fmt.Errorf("list the deployments of application %s: %w", application.UUID, err)
	}

	images := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		tag := row.Commit
		if len(tag) > 128 {
			tag = tag[:128]
		}
		image := map[string]any{
			"tag":        tag,
			"created_at": nil,
			"is_current": current != nil && tag == *current,
			"source":     "registry",
		}
		if row.DeployedAt != nil {
			image["created_at"] = *row.DeployedAt
		}
		images = append(images, image)
	}

	return images, nil
}

// x04cAllowsRollbackTo is GetRollbackImages::allowsRollbackTo().
func x04cAllowsRollbackTo(r *web.Request, application *models.Application, tag string) (bool, error) {
	exists, err := db.Table("application_deployment_queues").
		WhereEq("application_id", application.ID).
		WhereEq("status", string(models.DeploymentFinished)).
		WhereEq("pull_request_id", 0).
		WhereEq("rollback", false).
		WhereEq("commit", tag).
		Exists(r.Context())
	if err != nil {
		return false, fmt.Errorf("check the deployments of application %s: %w", application.UUID, err)
	}
	if exists {
		return true, nil
	}

	images, err := x04cRollbackImages(r, application)
	if err != nil {
		return false, err
	}
	for _, image := range images["images"].([]map[string]any) {
		if image["tag"] == tag {
			return true, nil
		}
	}

	return false, nil
}

// x04cPreviewComposePayload is the compose branch of a preview domain update.
type x04cPreviewComposePayload struct {
	fqdn     *string
	raw      *string
	response any
}

// x04cPreviewComposeDomains rebuilds the compose domains of a preview.
func x04cPreviewComposeDomains(_ *web.Request, application *models.Application, preview *models.ApplicationPreview, input map[string]any) (x04cPreviewComposePayload, *web.Response) {
	raw, present := input["docker_compose_domains"]
	if !present {
		return x04cPreviewComposePayload{}, x04cValidation(map[string][]string{"docker_compose_domains": {"The docker compose domains field is required."}})
	}
	items, ok := raw.([]any)
	if !ok {
		return x04cPreviewComposePayload{}, x04cValidation(map[string][]string{"docker_compose_domains": {"The docker compose domains field must be an array."}})
	}
	if application.DockerComposeRaw == nil {
		return x04cPreviewComposePayload{}, x04cComposeDomainError("The Docker Compose configuration could not be parsed.")
	}
	document, err := compose.ParseComposeDocument(*application.DockerComposeRaw)
	if err != nil {
		return x04cPreviewComposePayload{}, x04cComposeDomainError("The Docker Compose configuration could not be parsed.")
	}
	services, _ := document.Root["services"].(map[string]any)
	if len(services) == 0 {
		return x04cPreviewComposePayload{}, x04cComposeDomainError("The Docker Compose configuration must define at least one service.")
	}

	composeServices := []string{}
	for _, name := range document.ServiceKeys {
		serviceMap, _ := services[name].(map[string]any)
		image, _ := serviceMap["image"].(string)
		if docker.IsDatabaseImage(&image, serviceMap) {
			continue
		}
		composeServices = append(composeServices, name)
	}

	existing := map[string]map[string]any{}
	if preview.DockerComposeDomains != nil {
		_ = json.Unmarshal([]byte(*preview.DockerComposeDomains), &existing)
	}
	result := map[string]map[string]any{}
	for _, name := range composeServices {
		entry := map[string]any{"domain": ""}
		if redirect, ok := existing[name]["redirect"]; ok {
			entry["redirect"] = redirect
		}
		result[name] = entry
	}
	for _, item := range items {
		entry, _ := item.(map[string]any)
		name, _ := entry["name"].(string)
		if !x04cContains(composeServices, name) {
			return x04cPreviewComposePayload{}, x04cComposeDomainError("One or more Docker Compose services are invalid.")
		}
		domain := ""
		if text, ok := entry["domain"].(string); ok {
			if errs := x04cDomainErrors(text); len(errs) > 0 {
				return x04cPreviewComposePayload{}, x04cValidation(map[string][]string{"docker_compose_domains": errs})
			}
			domain = x04cDerefString(domains.NormalizeApplicationDomains(text))
		}
		value := map[string]any{"domain": domain}
		if redirect, present := entry["redirect"]; present {
			if redirect != nil {
				text, _ := redirect.(string)
				if text != "www" && text != "non-www" && text != "both" {
					return x04cPreviewComposePayload{}, x04cValidation(map[string][]string{"docker_compose_domains": {"The selected docker_compose_domains.redirect is invalid."}})
				}
				value["redirect"] = text
			}
		} else if redirect, ok := existing[name]["redirect"]; ok {
			value["redirect"] = redirect
		}
		result[name] = value
	}

	for name, entry := range result {
		text, _ := entry["domain"].(string)
		portless := []string{}
		for _, domain := range domains.ApplicationDomainList(text) {
			portless = append(portless, domains.WithoutPort(domain))
		}
		entry["domain"] = strings.Join(portless, ",")
		result[name] = entry
	}

	normalized := domains.NormalizeApplicationDomains(x04cComposeDomainString(result, composeServices))
	response := make([]map[string]any, 0, len(composeServices))
	for _, name := range composeServices {
		entry := result[name]
		row := map[string]any{
			"name":   name,
			"domain": entry["domain"],
		}
		if redirect, ok := entry["redirect"]; ok {
			row["redirect"] = redirect
		}
		response = append(response, row)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return x04cPreviewComposePayload{}, web.Fail(err)
	}
	text := string(encoded)

	return x04cPreviewComposePayload{fqdn: normalized, raw: &text, response: response}, nil
}

// x04cComposeDomainString joins the domains of the compose services in order.
func x04cComposeDomainString(entries map[string]map[string]any, order []string) string {
	parts := []string{}
	for _, name := range order {
		if text, ok := entries[name]["domain"].(string); ok && text != "" {
			parts = append(parts, text)
		}
	}

	return strings.Join(parts, ",")
}

// x04cComposeDomainError answers the compose validation error of the update.
func x04cComposeDomainError(message string) *web.Response {
	return web.JSON(map[string]any{
		"message": "Validation failed.",
		"errors":  map[string][]string{"docker_compose_domains": {message}},
	}).WithStatus(http.StatusUnprocessableEntity)
}

// x04cPreviewDomainConflict answers the 409 of a preview that uses a domain of
// another preview of the team.
func x04cPreviewDomainConflict(r *web.Request, teamID int64, preview *models.ApplicationPreview, urls []string, force bool) *web.Response {
	if force || len(urls) == 0 {
		return nil
	}
	applicationIDs, err := model.Query[models.Application]().
		WhereRelationEq("environment.project.team", "id", teamID).
		Pluck[int64](r.Context(), "id")
	if err != nil || len(applicationIDs) == 0 {
		return nil
	}
	previews, err := model.Query[models.ApplicationPreview]().
		WhereIn("application_id", applicationIDs).
		WhereNe("id", preview.ID).
		WhereNotNull("fqdn").
		Get(r)
	if err != nil {
		return nil
	}
	for index := range previews {
		other := &previews[index]
		otherURLs := x04cDomainURLs(other.FQDN)
		for _, candidate := range otherURLs {
			if x04cContains(urls, candidate) {
				return web.JSON(map[string]any{
					"message": "Domain conflicts detected. Use force_domain_override=true to proceed.",
					"conflicts": []map[string]any{{
						"domain":        candidate,
						"resource_name": "Preview deployment #" + strconv.Itoa(int(other.PullRequestID)),
						"resource_uuid": other.UUID,
						"resource_type": "application",
						"message":       "Domain is already in use by another preview deployment.",
					}},
					"warning": "Using the same domain for multiple resources can cause routing conflicts and unpredictable behavior.",
				}).WithStatus(http.StatusConflict)
			}
		}
	}

	return nil
}

// x04cNormalizeOverrides is DomainPortOverrides::normalize().
func x04cNormalizeOverrides(fqdn string, existing *db.JSON[map[string]int]) *db.JSON[map[string]int] {
	var current map[string]int
	if existing != nil {
		current = existing.V
	}
	normalized := domains.NormalizePortOverrides(fqdn, current)
	if normalized.Overrides == nil {
		return nil
	}

	return &db.JSON[map[string]int]{V: normalized.Overrides}
}

// x04cDomainURLs is the portless URL list of a domain field.
func x04cDomainURLs(value *string) []string {
	if value == nil {
		return nil
	}
	urls := []string{}
	for _, entry := range domains.ApplicationDomainList(*value) {
		urls = append(urls, domains.WithoutPort(entry))
	}

	return urls
}

func x04cDuplicateURLs(urls []string) bool {
	seen := map[string]bool{}
	for _, url := range urls {
		if seen[url] {
			return true
		}
		seen[url] = true
	}

	return false
}

func x04cDomainErrors(value string) []string {
	if value == "" {
		return nil
	}

	return domains.ValidateApplicationDomains(value)
}

func x04cDomainField(isCompose bool) string {
	if isCompose {
		return "docker_compose_domains"
	}

	return "domains"
}

// x04cObject reads a JSON object body, with the errors of validateIncomingRequest.
func x04cObject(r *web.Request) (map[string]any, *web.Response) {
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.Contains(contentType, "/json") {
		return nil, x04cMessage(http.StatusUnprocessableEntity, "Content-Type must be application/json.")
	}
	raw, err := r.PeekBody(1 << 20)
	if err != nil || !utf8.Valid(raw) {
		return nil, x04cMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, x04cMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	var body map[string]any
	if err := json.Unmarshal(trimmed, &body); err != nil {
		return nil, x04cMessage(http.StatusUnprocessableEntity, "Invalid JSON.")
	}
	if len(body) == 0 {
		return nil, x04cMessage(http.StatusUnprocessableEntity, "Empty JSON.")
	}

	return body, nil
}

// x04cOnlyFields answers the 422 of an unknown field.
func x04cOnlyFields(input map[string]any, allowed []string) *web.Response {
	errors := map[string][]string{}
	for field := range input {
		if !x04cContains(allowed, field) {
			errors[field] = []string{"This field is not allowed."}
		}
	}
	if len(errors) > 0 {
		return x04cValidation(errors)
	}

	return nil
}

func x04cValidation(errors map[string][]string) *web.Response {
	return web.JSON(map[string]any{"message": "Validation failed.", "errors": errors}).WithStatus(http.StatusUnprocessableEntity)
}

func x04cMessage(status int, message string) *web.Response {
	return web.JSON(map[string]any{"message": message}).WithStatus(status)
}

// x04cGitRef is validateGitRef(): a tag or commit a rollback may name.
var x04cGitRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

func x04cContains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}

	return false
}

func x04cNewPublicID() string {
	return strings.ToLower(str.Random(24))
}

// x04cDerefString reads a nullable string.
func x04cDerefString(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// x04cNilIfEmpty keeps an audit field null when the value is unknown.
func x04cNilIfEmpty(value string) any {
	if value == "" {
		return nil
	}

	return value
}

// x04cServerUUID reads the UUID of a loaded server relation.
func x04cServerUUID(server *models.Server) any {
	if server == nil {
		return nil
	}

	return server.UUID
}

// x04cLimitRunes is str()->limit().
func x04cLimitRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}

	return string(runes[:limit])
}
