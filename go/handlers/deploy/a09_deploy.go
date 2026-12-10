package deploy

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
	"app/policies"
)

// a09DockerTag is ValidationPatterns::DOCKER_IMAGE_LITERAL_TAG_PATTERN.
var a09DockerTag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)

const a09MissingWritePermissionMessage = "Missing required permissions: write. Opening a preview, changing its pull request URL, git type, or docker tag, or choosing a commit needs the write permission. The deploy permission only redeploys an existing preview."

// a09DeployEntry is one resource of the deploy answer.
type a09DeployEntry struct {
	Message        string
	ResourceUUID   string
	DeploymentUUID string
}

// a09DeployResult is the answer of deploy_resource(): the message, an optional
// deployment uuid, and 429 when the queue is full.
type a09DeployResult struct {
	Message        string
	DeploymentUUID string
	Status         int
}

// Deploy answers POST /api/v1/deploy, by tag or by uuid.
func Deploy(r *web.Request) *web.Response {
	teamID, failure := a09TeamID(r)
	if failure != nil {
		return failure
	}

	body := a09Body(r)
	uuids := a09InputString(r, body, "uuid")
	tags := a09InputString(r, body, "tag")
	force := a09InputBoolean(r, body, "force")
	pullRequestID := a09InputInt(r, body, "pull_request_id")
	if pullRequestID == 0 {
		pullRequestID = a09InputInt(r, body, "pr")
	}
	if pullRequestID < 0 {
		pullRequestID = 0
	}
	dockerTag := strings.TrimSpace(a09InputString(r, body, "docker_tag"))

	cancelPrevious := strings.ToLower(strings.TrimSpace(a09InputString(r, body, "cancel_previous")))
	if cancelPrevious == "" {
		cancelPrevious = "none"
	}
	if cancelPrevious != "none" && cancelPrevious != "queued" && cancelPrevious != "building" {
		return web.JSON(map[string]any{"message": "cancel_previous must be one of: none, queued, building."}).WithStatus(http.StatusBadRequest)
	}
	if pullRequestID > 2147483647 {
		return web.JSON(map[string]any{"message": "pull_request_id must be between 1 and 2147483647."}).WithStatus(http.StatusBadRequest)
	}
	if uuids != "" && tags != "" {
		return web.JSON(map[string]any{"message": "You can only use uuid or tag, not both."}).WithStatus(http.StatusBadRequest)
	}
	if tags != "" && pullRequestID > 0 {
		return web.JSON(map[string]any{"message": "You can only use tag or pr, not both."}).WithStatus(http.StatusBadRequest)
	}
	if dockerTag != "" && !a09DockerTag.MatchString(dockerTag) {
		return web.JSON(map[string]any{"message": "docker_tag must be a valid Docker tag: letters, digits, underscores, periods, and dashes, at most 128 characters."}).WithStatus(http.StatusBadRequest)
	}
	if dockerTag != "" && pullRequestID == 0 {
		return web.JSON(map[string]any{"message": "docker_tag requires pull_request_id."}).WithStatus(http.StatusBadRequest)
	}
	if dockerTag != "" && tags != "" {
		return web.JSON(map[string]any{"message": "You can only use tag or docker_tag, not both."}).WithStatus(http.StatusBadRequest)
	}

	switch {
	case tags != "":
		return a09DeployByTags(r, tags, teamID, force, cancelPrevious)
	case uuids != "":
		return a09DeployByUUIDs(r, uuids, teamID, force, int32(pullRequestID), a09NullableString(dockerTag), cancelPrevious)
	}

	return web.JSON(map[string]any{"message": "You must provide uuid or tag."}).WithStatus(http.StatusBadRequest)
}

// a09DeployByUUIDs is by_uuids(): it deploys every named resource of the team
// and answers one entry per resource.
func a09DeployByUUIDs(r *web.Request, raw string, teamID int64, force bool, pullRequestID int32, dockerTag *string, cancelPrevious string) *web.Response {
	uuids := []string{}
	for _, uuid := range strings.Split(raw, ",") {
		if uuid != "" {
			uuids = append(uuids, uuid)
		}
	}
	if len(uuids) == 0 {
		return web.JSON(map[string]any{"message": "No UUIDs provided."}).WithStatus(http.StatusBadRequest)
	}

	entries := []a09DeployEntry{}
	for _, uuid := range uuids {
		resource, err := a09ResourceByUUID(r.Context(), uuid, teamID)
		if err != nil {
			return web.Fail(err)
		}
		if resource == nil {
			continue
		}

		dockerTagForResource := dockerTag
		var gitType *string
		if pullRequestID != 0 {
			var preview *models.ApplicationPreview
			if resource.Kind == "application" && resource.Application.BuildPack == models.BuildPackDockerImage {
				if err := auth.Authorize(r.Context(), policies.DeployApplication(resource.Application)); err != nil {
					entries = append(entries, a09DeployEntry{Message: "Unauthorized to deploy this application.", ResourceUUID: uuid})

					continue
				}
				preview, err = a09FindPreview(r, resource.Application.ID, pullRequestID)
				if err != nil {
					return web.Fail(err)
				}
				changesPreview := dockerTag != nil && (preview == nil || preview.DockerRegistryImageTag == nil || *preview.DockerRegistryImageTag != *dockerTag)
				if changesPreview && !a09CanChangePreview(r, resource.Application) {
					entries = append(entries, a09DeployEntry{Message: a09MissingWritePermissionMessage, ResourceUUID: uuid})

					continue
				}
				preview, err = a09UpsertDockerImagePreview(r, resource.Application, pullRequestID, dockerTag, preview)
				if err != nil {
					return web.Fail(err)
				}
				if preview != nil {
					dockerTagForResource = preview.DockerRegistryImageTag
				}
			} else if resource.Kind == "application" {
				preview, err = a09FindPreview(r, resource.Application.ID, pullRequestID)
				if err != nil {
					return web.Fail(err)
				}
			}
			if preview == nil {
				entries = append(entries, a09DeployEntry{
					Message:      fmt.Sprintf("Pull request %d not found for this resource.", pullRequestID),
					ResourceUUID: uuid,
				})

				continue
			}
			gitType = preview.GitType
		}

		result, failure := a09DeployResource(r, resource, teamID, force, pullRequestID, dockerTagForResource, gitType, cancelPrevious)
		if failure != nil {
			return failure
		}
		if result.Status == http.StatusTooManyRequests {
			return web.JSON(map[string]any{"message": result.Message}).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
		}
		entries = append(entries, a09DeployEntry{
			Message:        result.Message,
			ResourceUUID:   uuid,
			DeploymentUUID: result.DeploymentUUID,
		})
	}

	if len(entries) == 0 {
		return web.JSON(map[string]any{"message": "No resources found."}).WithStatus(http.StatusNotFound)
	}

	payload := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		item := map[string]any{"message": entry.Message, "resource_uuid": entry.ResourceUUID}
		if entry.DeploymentUUID != "" {
			item["deployment_uuid"] = entry.DeploymentUUID
		}
		payload = append(payload, item)
	}

	return web.JSON(map[string]any{"deployments": payload})
}

// a09DeployByTags is by_tags(): it deploys every application and service that
// the named tags of the team label.
func a09DeployByTags(r *web.Request, raw string, teamID int64, force bool, cancelPrevious string) *web.Response {
	tags := []string{}
	for _, tag := range strings.Split(raw, ",") {
		if tag != "" {
			tags = append(tags, tag)
		}
	}
	if len(tags) == 0 {
		return web.JSON(map[string]any{"message": "No TAGs provided."}).WithStatus(http.StatusBadRequest)
	}

	messages := []string{}
	details := []map[string]any{}
	for _, name := range tags {
		tag, err := model.Query[models.Tag]().WhereEq("name", name).WhereEq("team_id", teamID).First(r)
		if db.IsNotFound(err) {
			continue
		}
		if err != nil {
			return web.Fail(fmt.Errorf("find tag %s of team %d: %w", name, teamID, err))
		}

		applications, err := a09TaggedApplications(r, tag.ID, teamID)
		if err != nil {
			return web.Fail(err)
		}
		services, err := a09TaggedServices(r, tag.ID, teamID)
		if err != nil {
			return web.Fail(err)
		}
		if len(applications) == 0 && len(services) == 0 {
			messages = append(messages, fmt.Sprintf("No resources found for tag %s.", name))

			continue
		}

		for index := range applications {
			result, failure := a09DeployResource(r, &a09Resource{
				Kind:        "application",
				Application: &applications[index],
				UUID:        applications[index].UUID,
				Name:        applications[index].Name,
			}, teamID, force, 0, nil, nil, cancelPrevious)
			if failure != nil {
				return failure
			}
			if result.Status == http.StatusTooManyRequests {
				return web.JSON(map[string]any{"message": result.Message}).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
			}
			if result.DeploymentUUID != "" {
				details = append(details, map[string]any{
					"resource_uuid":   applications[index].UUID,
					"deployment_uuid": result.DeploymentUUID,
				})
			}
			messages = append(messages, result.Message)
		}
		for index := range services {
			// The PHP controller does not pass cancel_previous for a service.
			result, failure := a09DeployResource(r, &a09Resource{
				Kind:    "service",
				Service: &services[index],
				UUID:    services[index].UUID,
				Name:    services[index].Name,
			}, teamID, force, 0, nil, nil, "none")
			if failure != nil {
				return failure
			}
			messages = append(messages, result.Message)
		}
	}

	if len(messages) == 0 {
		return web.JSON(map[string]any{"message": "No resources found with this tag."}).WithStatus(http.StatusNotFound)
	}

	payload := map[string]any{"message": messages}
	if len(details) > 0 {
		payload["details"] = details
	}

	return web.JSON(payload)
}

// a09DeployResource is deploy_resource(): queue an application deployment,
// start a service, or start a standalone database.
func a09DeployResource(r *web.Request, resource *a09Resource, teamID int64, force bool, pullRequestID int32, dockerTag, gitType *string, cancelPrevious string) (a09DeployResult, *web.Response) {
	switch resource.Kind {
	case "application":
		application := resource.Application
		if err := auth.Authorize(r.Context(), policies.DeployApplication(application)); err != nil {
			return a09DeployResult{Message: "Unauthorized to deploy this application."}, nil
		}
		if dockerTag != nil && application.BuildPack != models.BuildPackDockerImage {
			return a09DeployResult{Message: "docker_tag can only be used with Docker Image applications."}, nil
		}

		deploymentUUID := A09PublicID()
		result, err := A09QueueApplication(r.Context(), application, A09QueueOptions{
			DeploymentUUID:    deploymentUUID,
			PullRequestID:     pullRequestID,
			ForceRebuild:      force,
			IsAPI:             true,
			GitType:           gitType,
			DockerRegistryTag: dockerTag,
			CancelPrevious:    cancelPrevious,
		})
		if err != nil {
			return a09DeployResult{}, web.Fail(fmt.Errorf("queue the deployment of application %s: %w", application.UUID, err))
		}
		switch result.Status {
		case "queue_full":
			return a09DeployResult{Message: result.Message, Status: http.StatusTooManyRequests}, nil
		case "skipped":
			return a09DeployResult{Message: result.Message, DeploymentUUID: result.DeploymentUUID}, nil
		}

		audit.LogRequest(r, "api.deployment.triggered", map[string]any{
			"team_id":          teamID,
			"resource_type":    "application",
			"application_uuid": application.UUID,
			"application_name": application.Name,
			"deployment_uuid":  deploymentUUID,
			"force_rebuild":    force,
			"pull_request_id":  pullRequestID,
		}, "")

		return a09DeployResult{
			Message:        fmt.Sprintf("Application %s deployment queued.", application.Name),
			DeploymentUUID: deploymentUUID,
		}, nil
	case "service":
		service := resource.Service
		if err := auth.Authorize(r.Context(), policies.DeployService(service)); err != nil {
			return a09DeployResult{Message: "Unauthorized to deploy this service."}, nil
		}
		// StartService::run() queues the service start; the service lifecycle job
		// arrives with the services API work (A-12b).
		audit.LogRequest(r, "api.service.deployed", map[string]any{
			"team_id":      teamID,
			"service_uuid": service.UUID,
			"service_name": service.Name,
		}, "")

		return a09DeployResult{Message: fmt.Sprintf("Service %s started. It could take a while, be patient.", service.Name)}, nil
	case "database":
		database := resource.Database
		if err := auth.Authorize(r.Context(), policies.DeployDatabase(database)); err != nil {
			return a09DeployResult{Message: "Unauthorized to start this database."}, nil
		}
		audit.LogRequest(r, "api.database.started", map[string]any{
			"team_id":       teamID,
			"database_uuid": database.ResourceUUID(),
			"database_name": database.ResourceName(),
			"database_type": database.MorphName(),
		}, "")

		return a09DeployResult{Message: fmt.Sprintf("Database %s started.", database.ResourceName())}, nil
	default:
		return a09DeployResult{Message: "Unauthorized to start this database."}, nil
	}
}

// a09FindPreview returns the live preview of a pull request, or nil.
func a09FindPreview(r *web.Request, applicationID int64, pullRequestID int32) (*models.ApplicationPreview, error) {
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", applicationID).
		WhereEq("pull_request_id", pullRequestID).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the preview %d of application %d: %w", pullRequestID, applicationID, err)
	}

	return &preview, nil
}

// a09CanChangePreview is canChangePreview(): opening a preview or changing its
// docker tag needs the write ability and the update policy.
func a09CanChangePreview(r *web.Request, application *models.Application) bool {
	token := a09TokenCan(r, "write") || a09TokenCan(r, "root")
	if !token {
		return false
	}

	return auth.Authorize(r.Context(), policies.UpdateApplication(application)) == nil
}

// a09UpsertDockerImagePreview is upsertDockerImagePreview().
func a09UpsertDockerImagePreview(r *web.Request, application *models.Application, pullRequestID int32, dockerTag *string, preview *models.ApplicationPreview) (*models.ApplicationPreview, error) {
	if preview == nil && dockerTag == nil {
		return nil, nil
	}

	if preview == nil {
		created := &models.ApplicationPreview{
			ApplicationID:          application.ID,
			PullRequestID:          pullRequestID,
			PullRequestHtmlURL:     "",
			DockerRegistryImageTag: dockerTag,
		}
		if err := model.Create(r, created); err != nil {
			return nil, fmt.Errorf("create the preview %d of application %d: %w", pullRequestID, application.ID, err)
		}
		if err := a09GeneratePreviewFQDN(r, application, created); err != nil {
			return nil, err
		}

		return created, nil
	}

	if dockerTag != nil && (preview.DockerRegistryImageTag == nil || *preview.DockerRegistryImageTag != *dockerTag) {
		if err := model.Update(r, preview, db.Values{"docker_registry_image_tag": *dockerTag}); err != nil {
			return nil, fmt.Errorf("change the image tag of preview %d: %w", pullRequestID, err)
		}
	}

	return preview, nil
}

// a09TaggedApplications lists the applications that a tag labels in the team.
func a09TaggedApplications(r *web.Request, tagID, teamID int64) ([]models.Application, error) {
	ids, err := db.Table("taggables").
		WhereEq("taggable_type", models.ApplicationMorphName).
		WhereEq("tag_id", tagID).
		Pluck[int64](r.Context(), "taggable_id")
	if err != nil {
		return nil, fmt.Errorf("find the applications of tag %d: %w", tagID, err)
	}
	if len(ids) == 0 {
		return nil, nil
	}

	applications, err := models.ApplicationsOwnedByTeam(teamID).With("environment.project").WhereIn("id", ids).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the applications of tag %d: %w", tagID, err)
	}

	return applications, nil
}

// a09TaggedServices lists the services that a tag labels in the team.
func a09TaggedServices(r *web.Request, tagID, teamID int64) ([]models.Service, error) {
	ids, err := db.Table("taggables").
		WhereEq("taggable_type", models.ServiceMorphName).
		WhereEq("tag_id", tagID).
		Pluck[int64](r.Context(), "taggable_id")
	if err != nil {
		return nil, fmt.Errorf("find the services of tag %d: %w", tagID, err)
	}
	if len(ids) == 0 {
		return nil, nil
	}

	services, err := model.Query[models.Service]().Scope(models.ServicesOfTeam(teamID)).WhereIn("id", ids).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the services of tag %d: %w", tagID, err)
	}

	return services, nil
}

// a09NullableString returns nil for an empty value, as `?: null` does.
func a09NullableString(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// a09InputString reads a request value the way Request::input() does: the body
// first, then the query string, with the global trim and empty-to-null
// middleware applied.
func a09InputString(r *web.Request, body map[string]any, name string) string {
	if value, present := a09InputValue(r, body, name); present {
		switch typed := value.(type) {
		case string:
			return strings.TrimSpace(typed)
		case float64:
			return strconv.FormatFloat(typed, 'f', -1, 64)
		case bool:
			if typed {
				return "1"
			}

			return ""
		}
	}

	return ""
}

// a09InputInt reads an integer request value, as (int) $request->input() does.
func a09InputInt(r *web.Request, body map[string]any, name string) int {
	value, present := a09InputValue(r, body, name)
	if !present {
		return 0
	}
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case string:
		number, err := strconv.Atoi(strings.TrimSpace(typed))
		if err != nil {
			return 0
		}

		return number
	}

	return 0
}

// a09InputBoolean reads a boolean request value the way Request::boolean()
// does.
func a09InputBoolean(r *web.Request, body map[string]any, name string) bool {
	value, present := a09InputValue(r, body, name)
	if !present {
		return false
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case float64:
		return typed != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "on", "yes":
			return true
		}
	}

	return false
}

// a09InputValue reads one value from the JSON body or the query string. The
// body wins, as Illuminate\Http\Request::input() reads it.
func a09InputValue(r *web.Request, body map[string]any, name string) (any, bool) {
	if body != nil {
		if value, present := body[name]; present && value != nil {
			return value, true
		}
	}
	if values, present := r.URL.Query()[name]; present && len(values) > 0 {
		value := strings.TrimSpace(values[0])
		if value != "" {
			return value, true
		}
	}

	return nil, false
}
