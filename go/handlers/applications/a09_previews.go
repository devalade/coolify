package applications

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/deploy"
	"app/internal/audit"
	"app/models"
	"app/policies"
)

// a09GitTypes are the pull request hosts a preview may deploy from.
var a09GitTypes = map[string]bool{"github": true, "gitlab": true, "gitea": true, "bitbucket": true}

var (
	a09CommitPattern    = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)
	a09DockerTagPattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

const (
	a09MissingWriteMessage = "Missing required permissions: write. Opening a preview, changing its pull request URL, git type, or docker tag, or choosing a commit needs the write permission. The deploy permission only redeploys an existing preview."
	a09PullRequestMax      = 2147483647
)

// A09Index answers GET /api/v1/applications/{uuid}/previews.
func A09Index(r *web.Request) *web.Response {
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

	previews, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereNull("deleted_at").
		OrderByDesc("pull_request_id").
		Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the previews of application %s: %w", application.UUID, err))
	}

	payload := make([]map[string]any, 0, len(previews))
	for index := range previews {
		payload = append(payload, a09PreviewPayload(&previews[index]))
	}

	return web.JSON(payload)
}

// A09Show answers GET /api/v1/applications/{uuid}/previews/{pull_request_id}.
func A09Show(r *web.Request) *web.Response {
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
		return web.JSON(map[string]any{"message": "Invalid pull_request_id."}).WithStatus(http.StatusUnprocessableEntity)
	}

	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereEq("pull_request_id", pullRequestID).
		WhereNull("deleted_at").
		First(r)
	if db.IsNotFound(err) {
		return web.JSON(map[string]any{"message": "Preview not found."}).WithStatus(http.StatusNotFound)
	}
	if err != nil {
		return web.Fail(fmt.Errorf("find preview %d of application %s: %w", pullRequestID, application.UUID, err))
	}

	return web.JSON(a09PreviewPayload(&preview))
}

// A09Store answers POST /api/v1/applications/{uuid}/previews.
func A09Store(r *web.Request) *web.Response {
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

	isDockerImage := application.BuildPack == models.BuildPackDockerImage
	if !isDockerImage && !application.GitBased() {
		return web.JSON(map[string]any{"message": "Preview deployments need a Git based or Docker Image application."}).WithStatus(http.StatusBadRequest)
	}

	body := a09PreviewBody(r)
	errors := a09PreviewValidation(body, isDockerImage)
	if len(errors) > 0 {
		return a09ValidationFailed(errors)
	}

	pullRequestID := int32(a09IntInput(body, "pull_request_id"))
	dockerTag := a09TrimmedInput(body, "docker_tag")

	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereEq("pull_request_id", pullRequestID).
		WhereNull("deleted_at").
		First(r)
	if err != nil && !db.IsNotFound(err) {
		return web.Fail(fmt.Errorf("load the preview %d of application %s: %w", pullRequestID, application.UUID, err))
	}
	hasPreview := err == nil
	var existing *models.ApplicationPreview
	if hasPreview {
		existing = &preview
	}

	gitType := a09TrimmedInput(body, "git_type")
	switch {
	case gitType != "":
	case existing != nil && existing.GitType != nil:
		gitType = *existing.GitType
	default:
		gitType = a09SourceGitType(r, application)
	}

	if !isDockerImage && gitType == "" {
		return a09ValidationFailed([]a09FieldErrors{{
			Field:    "git_type",
			Messages: []string{"The git type field is required for applications without a GitHub, GitLab, or Gitea App source."},
		}})
	}
	if isDockerImage && dockerTag == "" && (existing == nil || existing.DockerRegistryImageTag == nil || *existing.DockerRegistryImageTag == "") {
		return a09ValidationFailed([]a09FieldErrors{{
			Field:    "docker_tag",
			Messages: []string{"The docker tag field is required for a new Docker Image preview."},
		}})
	}

	htmlURL := a09TrimmedInput(body, "pull_request_html_url")
	requestedGitType := a09TrimmedInput(body, "git_type")
	changesPreview := existing == nil ||
		(htmlURL != "" && htmlURL != existing.PullRequestHtmlURL) ||
		(requestedGitType != "" && (existing.GitType == nil || requestedGitType != *existing.GitType)) ||
		(dockerTag != "" && (existing.DockerRegistryImageTag == nil || dockerTag != *existing.DockerRegistryImageTag)) ||
		a09InputPresent(body, "commit")
	if changesPreview {
		if !a09TokenCan(r, "write") && !a09TokenCan(r, "root") {
			return web.JSON(map[string]any{"message": a09MissingWriteMessage}).WithStatus(http.StatusForbidden)
		}
		if err := auth.Authorize(r.Context(), policies.UpdateApplication(application)); err != nil {
			return web.Fail(err)
		}
	}

	created := existing == nil
	if created {
		preview := &models.ApplicationPreview{
			ApplicationID:             application.ID,
			PullRequestID:             pullRequestID,
			PullRequestHtmlURL:        htmlURL,
			Status:                    "exited",
			PullRequestIssueCommentID: nil,
		}
		if !isDockerImage && gitType != "" {
			gitTypeValue := gitType
			preview.GitType = &gitTypeValue
		}
		if dockerTag != "" {
			dockerTagValue := dockerTag
			preview.DockerRegistryImageTag = &dockerTagValue
		}
		if application.BuildPack == models.BuildPackDockerCompose {
			preview.DockerComposeDomains = application.DockerComposeDomains
		}
		if err := model.Create(r, preview); err != nil {
			return web.Fail(fmt.Errorf("create the preview %d of application %s: %w", pullRequestID, application.UUID, err))
		}
		if application.BuildPack == models.BuildPackDockerCompose {
			if err := a09GenerateComposePreviewDomains(r, application, preview); err != nil {
				return web.Fail(err)
			}
		} else if err := a09GeneratePreviewFQDN(r, application, preview); err != nil {
			return web.Fail(err)
		}
		existing = preview
	} else {
		values := db.Values{}
		if htmlURL != "" {
			values["pull_request_html_url"] = htmlURL
		}
		if !isDockerImage && gitType != "" {
			values["git_type"] = gitType
		}
		if dockerTag != "" {
			values["docker_registry_image_tag"] = dockerTag
		}
		if len(values) > 0 {
			if err := model.Update(r, existing, values); err != nil {
				return web.Fail(fmt.Errorf("update the preview %d of application %s: %w", pullRequestID, application.UUID, err))
			}
		}
	}

	if created {
		audit.LogRequest(r, "api.application.preview_created", map[string]any{
			"team_id":          teamID,
			"application_uuid": application.UUID,
			"pull_request_id":  pullRequestID,
		}, "")
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	if !a09BoolInputDefault(body, "instant_deploy", true) {
		message := "Preview updated."
		if created {
			message = "Preview created."
		}

		return a09PreviewDeploymentResponse(r, status, message, nil, existing)
	}

	deploymentUUID := deploy.A09PublicID()
	result, err := deploy.A09QueueApplication(r.Context(), application, deploy.A09QueueOptions{
		DeploymentUUID:    deploymentUUID,
		PullRequestID:     pullRequestID,
		Commit:            a09TrimmedInput(body, "commit"),
		ForceRebuild:      a09BoolInputDefault(body, "force", false),
		IsAPI:             true,
		GitType:           existing.GitType,
		DockerRegistryTag: existing.DockerRegistryImageTag,
	})
	if err != nil {
		return web.Fail(fmt.Errorf("queue the preview deployment of application %s: %w", application.UUID, err))
	}
	if result.Status == "queue_full" {
		return web.JSON(map[string]any{"message": result.Message}).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
	}

	queued := result.Status != "skipped"
	if queued {
		audit.LogRequest(r, "api.deployment.triggered", map[string]any{
			"team_id":          teamID,
			"resource_type":    "application",
			"application_uuid": application.UUID,
			"application_name": application.Name,
			"deployment_uuid":  deploymentUUID,
			"force_rebuild":    a09BoolInputDefault(body, "force", false),
			"pull_request_id":  pullRequestID,
		}, "")
	}

	message := result.Message
	deployment := (*string)(nil)
	if queued {
		message = "Preview deployment queued."
		deployment = &deploymentUUID
	}

	return a09PreviewDeploymentResponse(r, status, message, deployment, existing)
}

// a09PreviewDeploymentResponse is the body of a preview create or redeploy: the
// message, the deployment uuid, and the preview as it was stored.
func a09PreviewDeploymentResponse(r *web.Request, status int, message string, deploymentUUID *string, preview *models.ApplicationPreview) *web.Response {
	refreshed, err := model.Query[models.ApplicationPreview]().WhereEq("id", preview.ID).First(r)
	if err != nil {
		return web.Fail(fmt.Errorf("reload preview %d: %w", preview.ID, err))
	}

	return web.JSON(map[string]any{
		"message":         message,
		"deployment_uuid": deploymentUUID,
		"preview":         a09PreviewPayload(&refreshed),
	}).WithStatus(status)
}

// a09PreviewPayload is formatPreview(): the fields the API shows of a preview.
func a09PreviewPayload(preview *models.ApplicationPreview) map[string]any {
	return map[string]any{
		"uuid":                      preview.UUID,
		"pull_request_id":           preview.PullRequestID,
		"pull_request_html_url":     a09NotEmpty(preview.PullRequestHtmlURL),
		"git_type":                  preview.GitType,
		"status":                    preview.Status,
		"domains":                   preview.FQDN,
		"docker_compose_domains":    a09ComposeDomainsPayload(preview.DockerComposeDomains),
		"domain_port_overrides":     a09PortOverrides(preview.DomainPortOverrides),
		"docker_registry_image_tag": preview.DockerRegistryImageTag,
		"last_online_at":            preview.LastOnlineAt.Format("2006-01-02 15:04:05"),
		"created_at":                a09PreviewTime(preview.CreatedAt),
		"updated_at":                a09PreviewTime(preview.UpdatedAt),
	}
}

// a09ComposeDomainsPayload is the docker_compose_domains list of a preview: one
// entry per service, in the order the stored object holds them, or nil when the
// column holds nothing.
func a09ComposeDomainsPayload(raw *string) any {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(*raw))
	token, err := decoder.Token()
	if err != nil {
		return nil
	}
	if token == json.Delim('[') {
		return []map[string]any{}
	}
	if token != json.Delim('{') {
		return nil
	}

	entries := []map[string]any{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil
		}
		name, ok := token.(string)
		if !ok {
			return nil
		}
		var entry any
		if err := decoder.Decode(&entry); err != nil {
			return nil
		}
		entries = append(entries, map[string]any{
			"name":     name,
			"domain":   a09NotEmpty(a09ComposeDomainString(entry)),
			"redirect": a09ComposeDomainRedirect(entry),
		})
	}
	if len(entries) == 0 {
		return nil
	}

	return entries
}

func a09ComposeDomainString(entry any) string {
	switch typed := entry.(type) {
	case string:
		return typed
	case map[string]any:
		value, _ := typed["domain"].(string)

		return value
	}

	return ""
}

func a09ComposeDomainRedirect(entry any) any {
	if typed, ok := entry.(map[string]any); ok {
		return typed["redirect"]
	}

	return nil
}

// a09PortOverrides is the domain_port_overrides column as JSON, or nil.
func a09PortOverrides(value *db.JSON[map[string]int]) any {
	if value == nil || len(value.V) == 0 {
		return nil
	}

	return value.V
}

// a09Time formats a nullable timestamp as PHP serializes a datetime column.
func a09PreviewTime(value *time.Time) any {
	if value == nil {
		return nil
	}

	return value.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// a09NotEmpty turns an empty string into nil, as `?: null` does.
func a09NotEmpty(value string) any {
	if value == "" {
		return nil
	}

	return value
}

// a09PullRequestPath reads the pull request id of a path, which must be a
// positive integer of at most 2147483647.
func a09PullRequestPath(raw string) (int32, bool) {
	if raw == "" {
		return 0, false
	}
	for _, character := range raw {
		if character < '0' || character > '9' {
			return 0, false
		}
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 || value > a09PullRequestMax {
		return 0, false
	}

	return int32(value), true
}

// a09SourceGitType is sourceGitType(): the git host of the application's App
// source, or nil.
func a09SourceGitType(_ *web.Request, application *models.Application) string {
	if application.SourceType == nil {
		return ""
	}
	switch *application.SourceType {
	case models.GithubAppMorphName:
		return "github"
	case models.GitlabAppMorphName:
		return "gitlab"
	case models.GiteaAppMorphName:
		return "gitea"
	}

	return ""
}
