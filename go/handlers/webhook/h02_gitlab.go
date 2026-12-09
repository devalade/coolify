package webhook

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
	"app/services"
)

var h02RepositoryNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)+$`)

var h02ScpStylePattern = regexp.MustCompile(`^(?P<user>[A-Za-z0-9._-]+)@(?P<host>\[[0-9A-Fa-f:.]+\]|[^:\[\]]+):(?:(?P<port>\d+)/)?(?P<path>.+)$`)

const (
	h02EventNotAllowed = "Event not allowed. Only push and merge_request events are allowed."

	h02NeutralManualFailure = "No matching application or invalid signature."
)

// H02GitlabEvents receives a GitLab project or system hook and queues the
// deployments it asks for, as Webhook\Gitlab::normal does.
func H02GitlabEvents(r *web.Request) *web.Response {
	payload, err := h02DecodePayload(r)
	if err != nil {
		return web.Fail(err)
	}
	if r.Header.Get("X-Gitlab-Event") == "System Hook" {
		payload = h02NormalizeSystemHookPayload(payload)
	}

	objectKind := h02StringValue(payload, "object_kind")
	kind := ""
	if objectKind != nil {
		kind = *objectKind
	}
	if kind != "push" && kind != "merge_request" {
		return web.JSON(map[string]any{"status": "failed", "message": h02EventNotAllowed})
	}

	token := r.Header.Get("X-Gitlab-Token")
	if token == "" {
		audit.LogWebhookFailure(r, "gitlab", "webhook_token_missing", map[string]any{"event": kind})

		return web.JSON(map[string]any{"status": "failed", "message": "Missing X-Gitlab-Token header."}).
			WithStatus(http.StatusUnauthorized)
	}

	source, err := models.FindGitlabAppByWebhookToken(r, token)
	if err != nil {
		if db.IsNotFound(err) {
			audit.LogWebhookFailure(r, "gitlab", "invalid_token", map[string]any{"event": kind})

			return web.JSON(map[string]any{"status": "failed", "message": "Invalid webhook token."}).
				WithStatus(http.StatusUnauthorized)
		}

		return web.Fail(fmt.Errorf("find the GitLab source of the webhook: %w", err))
	}

	h02RecordWebhook(r, "gitlab_app", source.UUID)

	projectID, err := h02PayloadDatabaseID(payload, "project.id", true)
	if err != nil {
		return h02InvalidPayloadResponse(err)
	}

	query := model.Query[models.Application]().
		WhereEq("source_id", source.ID).
		WhereEq("source_type", h02GitlabAppType).
		WhereEq("repository_project_id", *projectID).
		WhereNull("deleted_at").
		With("settings").
		With("environment.project")

	if kind == "push" {
		return h02GitlabPushNormal(r, source, payload, query)
	}

	return h02GitlabMergeRequestNormal(r, payload, query)
}

// H02GitlabManualEvents receives a GitLab delivery that carries a per-
// application secret instead of a source token, as Webhook\Gitlab::manual does.
func H02GitlabManualEvents(r *web.Request) *web.Response {
	payload, err := h02DecodePayload(r)
	if err != nil {
		return web.Fail(err)
	}

	token := r.Header.Get("X-Gitlab-Token")
	kind := ""
	if objectKind := h02StringValue(payload, "object_kind"); objectKind != nil {
		kind = *objectKind
	}
	if kind != "push" && kind != "merge_request" {
		return web.JSON([]any{map[string]any{"status": "failed", "message": h02EventNotAllowed}})
	}

	if token == "" {
		audit.LogWebhookFailure(r, "gitlab", "webhook_token_missing", map[string]any{"event": kind})

		return web.JSON([]any{h02NeutralManualPayload()})
	}

	var branch *string
	var baseBranch *string
	var mergeRequest h02GitlabMergeRequest
	var fullName *string
	var changedFiles []string
	skipDeploy := false

	if kind == "push" {
		branch = h02PushBranch(payload)
		fullName = h02StringValue(payload, "project.path_with_namespace")
		if branch == nil {
			return web.JSON([]any{map[string]any{"status": "failed", "message": "Nothing to do. No branch found in the request."}})
		}
		if h02IsBranchDeletionPush(payload) {
			return web.JSON([]any{map[string]any{"status": "skipped", "message": "Nothing to do. Branch deleted."}})
		}
		commit, err := h02CommitSha(payload, "after")
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		changedFiles = h02PushChangedFiles(payload)
		skipDeploy = h02ShouldSkipDeploy(h02PushCommitMessages(payload, "commits"))
		mergeRequest.Commit = commit
	}

	if kind == "merge_request" {
		branch = h02StringValue(payload, "object_attributes.source_branch")
		baseBranch = h02StringValue(payload, "object_attributes.target_branch")
		fullName = h02StringValue(payload, "project.path_with_namespace")
		if branch == nil || baseBranch == nil {
			return web.JSON([]any{map[string]any{"status": "failed", "message": "Nothing to do. No branch found in the request."}})
		}
		mergeRequest, err = h02ReadMergeRequest(payload)
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
	}

	repository := h02ManualRepositoryFullName(fullName)
	if repository == nil {
		return web.JSON([]any{map[string]any{"status": "failed", "message": "Nothing to do. Invalid repository."}})
	}

	attempt := "token:" + token
	query := model.Query[models.Application]().
		WhereNull("deleted_at").
		With("settings").
		With("environment.project")
	if kind == "push" {
		query = query.WhereEq("git_branch", *branch)
	} else if !h02IsClosedMergeRequest(mergeRequest.Action) {
		query = query.WhereEq("git_branch", *baseBranch)
	}

	applications, err := h02ManualApplications(r, query, *repository)
	if err != nil {
		return web.Fail(err)
	}
	if len(applications) == 0 {
		return web.JSON([]any{h02NeutralManualPayload()})
	}

	output := []any{}
	failureKeys := []string{}
	lockedKeys := []string{}
	sawFailure := false
	sawMissingSecret := false

	for index := range applications {
		application := &applications[index]
		secret := ""
		if application.ManualWebhookSecretGitlab != nil {
			secret = application.ManualWebhookSecretGitlab.Value
		}
		if secret == "" {
			attributes := map[string]any{
				"application_uuid": application.UUID,
				"application_name": application.Name,
				"repository":       *repository,
				"event":            kind,
			}
			h02AddApplicationTeam(attributes, application)
			audit.LogWebhookFailure(r, "gitlab", "webhook_secret_missing", attributes)

			sawMissingSecret = true

			continue
		}

		failureKey := ""
		if len([]rune(secret)) < h02ManualWebhookUnthrottledMin {
			failureKey = "manual-webhook-failures:gitlab:" + h02ClientAddress(r) + ":" + application.UUID
			if _, locked := h02ManualFailureLocked(r, failureKey); locked {
				lockedKeys = append(lockedKeys, failureKey)

				continue
			}
		}

		if !h02ManualSecretEqual(secret, token) {
			sawFailure = true
			attributes := map[string]any{
				"application_uuid": application.UUID,
				"application_name": application.Name,
				"repository":       *repository,
				"event":            kind,
			}
			h02AddApplicationTeam(attributes, application)
			audit.LogWebhookFailure(r, "gitlab", "invalid_signature", attributes)
			if failureKey != "" {
				failureKeys = append(failureKeys, failureKey)
			}

			continue
		}

		h02RecordWebhook(r, "application", application.UUID)

		if kind == "push" {
			payloads, failure := h02ManualPush(r, application, mergeRequest.Commit, changedFiles, skipDeploy, output)
			if failure != nil {
				return failure
			}
			output = payloads
		}

		if kind == "merge_request" {
			payloads, failure := h02ManualMergeRequest(r, application, payload, mergeRequest, output)
			if failure != nil {
				return failure
			}
			output = payloads
		}
	}

	if len(output) > 0 {
		return web.JSON(output)
	}
	if !sawFailure && len(lockedKeys) == 0 {
		if sawMissingSecret {
			return web.JSON([]any{h02NeutralManualPayload()})
		}

		return web.JSON(output)
	}

	for _, key := range failureKeys {
		h02RecordManualFailure(r, key, attempt)
	}
	if len(lockedKeys) > 0 {
		wait, _ := h02ManualFailureLocked(r, lockedKeys[0])
		seconds := int64((wait + 999_999_999) / 1_000_000_000)
		if seconds < 1 {
			seconds = 1
		}

		return web.JSON(map[string]any{
			"status":  "failed",
			"message": "Too many failed webhook authentication attempts. Try again later.",
		}).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", fmt.Sprint(seconds))
	}

	return web.JSON([]any{h02NeutralManualPayload()})
}

// h02GitlabPushNormal handles the push branch of the source webhook.
func h02GitlabPushNormal(r *web.Request, source *models.GitlabApp, payload map[string]any, query *model.Builder[models.Application]) *web.Response {
	branch := h02PushBranch(payload)
	if branch == nil {
		return web.JSON(map[string]any{"status": "failed", "message": "No branch found in the request."})
	}
	if h02IsBranchDeletionPush(payload) {
		return web.JSON(map[string]any{"status": "skipped", "message": "Nothing to do. Branch deleted."})
	}

	commit, err := h02CommitSha(payload, "after")
	if err != nil {
		return h02InvalidPayloadResponse(err)
	}
	changedFiles := h02PushChangedFiles(payload)
	skipDeploy := h02ShouldSkipDeploy(h02PushCommitMessages(payload, "commits"))

	applications, err := query.WhereEq("git_branch", *branch).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the applications of GitLab source %s: %w", source.UUID, err))
	}

	output := []any{}
	for index := range applications {
		application := &applications[index]
		server, err := application.DestinationServer(r)
		if err != nil {
			return web.Fail(fmt.Errorf("load the destination server of application %d: %w", application.ID, err))
		}
		if server == nil || !server.IsFunctional() {
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "Server is not functional",
			})

			continue
		}
		if !application.IsDeployable() {
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "Deployments disabled",
			})

			continue
		}
		if !h02PushMatchesWatchPaths(application, changedFiles) {
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "Changed files do not match watch paths.",
			})

			continue
		}
		if skipDeploy {
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "skipped",
				"message":     "All commits contain [skip cd] or [skip ci].",
			})

			continue
		}

		deploymentUUID := h02PublicID()
		result, err := h02QueueDeployment(r, application, server, deploymentUUID, 0, commit, nil)
		if err != nil {
			return web.Fail(fmt.Errorf("queue the deployment of application %d: %w", application.ID, err))
		}
		if result.Status == "queue_full" {
			return web.Text(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
		}

		h02AuditQueued(r, "app", application, deploymentUUID, commit)
		output = append(output, map[string]any{
			"application": application.Name,
			"status":      result.Status,
			"message":     result.Message,
		})
	}

	return web.JSON(output)
}

// h02GitlabMergeRequestNormal handles the merge request branch of the source
// webhook.
func h02GitlabMergeRequestNormal(r *web.Request, payload map[string]any, query *model.Builder[models.Application]) *web.Response {
	baseBranch := h02StringValue(payload, "object_attributes.target_branch")
	if h02StringValue(payload, "object_attributes.source_branch") == nil || baseBranch == nil {
		return web.JSON(map[string]any{"status": "failed", "message": "No branch found in the request."})
	}

	mergeRequest, err := h02ReadMergeRequest(payload)
	if err != nil {
		return h02InvalidPayloadResponse(err)
	}

	if !h02IsClosedMergeRequest(mergeRequest.Action) {
		query = query.WhereEq("git_branch", *baseBranch)
	}
	applications, err := query.Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the applications of the GitLab merge request: %w", err))
	}

	sourceRepository := h02Value(payload, "object_attributes.source_project_id")
	targetRepository := h02Value(payload, "object_attributes.target_project_id")
	webhookRepository := h02Value(payload, "project.id")

	output := []any{}
	for index := range applications {
		application := &applications[index]
		server, err := application.DestinationServer(r)
		if err != nil {
			return web.Fail(fmt.Errorf("load the destination server of application %d: %w", application.ID, err))
		}
		if server == nil || !server.IsFunctional() {
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "Server is not functional",
			})

			continue
		}

		if h02IsOpenMergeRequest(mergeRequest.Action) {
			if !application.IsPRDeployable() {
				output = append(output, map[string]any{
					"application": application.Name,
					"status":      "failed",
					"message":     "Preview deployments disabled",
				})

				continue
			}
			publicPreviews := application.Settings != nil && application.Settings.IsPrDeploymentsPublicEnabled
			if !h02PreviewRepositoryTrusted(sourceRepository, targetRepository, webhookRepository, publicPreviews) {
				continue
			}
			if mergeRequest.SkipDeploy {
				output = append(output, map[string]any{
					"application": application.Name,
					"status":      "skipped",
					"message":     "PR title or latest commit contains [skip cd] or [skip ci].",
				})

				continue
			}

			if _, err := h02FindOrCreatePreview(r, application, mergeRequest.ID, mergeRequest.HTMLURL, h02PreviewFromSameRepository(sourceRepository, targetRepository)); err != nil {
				return web.Fail(err)
			}

			gitType := "gitlab"
			result, err := h02QueueDeployment(r, application, server, h02PublicID(), mergeRequest.ID, mergeRequest.Commit, &gitType)
			if err != nil {
				return web.Fail(fmt.Errorf("queue the preview deployment of application %d: %w", application.ID, err))
			}
			if result.Status == "queue_full" {
				return web.Text(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
			}

			output = append(output, map[string]any{
				"application": application.Name,
				"status":      result.Status,
				"message":     result.Message,
			})

			continue
		}

		if h02IsClosedMergeRequest(mergeRequest.Action) {
			preview, err := h02FindPreview(r, application.ID, mergeRequest.ID)
			if err != nil {
				return web.Fail(err)
			}
			if preview == nil {
				continue
			}
			if err := h02CleanupPreview(r, application, mergeRequest.ID); err != nil {
				return web.Fail(err)
			}
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "success",
				"message":     "Preview deployment closed.",
			})
		}
	}

	return web.JSON(output)
}

// h02ManualPush appends the answers of one authorized manual push delivery.
func h02ManualPush(r *web.Request, application *models.Application, commit *string, changedFiles []string, skipDeploy bool, output []any) ([]any, *web.Response) {
	server, err := application.DestinationServer(r)
	if err != nil {
		return output, web.Fail(fmt.Errorf("load the destination server of application %d: %w", application.ID, err))
	}
	if server == nil || !server.IsFunctional() {
		return append(output, map[string]any{
			"application": application.Name,
			"status":      "failed",
			"message":     "Server is not functional",
		}), nil
	}
	if !application.IsDeployable() {
		return append(output, map[string]any{
			"status":           "failed",
			"message":          "Deployments disabled",
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}), nil
	}
	if !h02PushMatchesWatchPaths(application, changedFiles) {
		paths := []string{}
		if application.WatchPaths != nil {
			paths = strings.Split(*application.WatchPaths, "\n")
		}

		return append(output, map[string]any{
			"status":           "failed",
			"message":          "Changed files do not match watch paths. Ignoring deployment.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
			"details": map[string]any{
				"changed_files": changedFiles,
				"watch_paths":   paths,
			},
		}), nil
	}
	if skipDeploy {
		return append(output, map[string]any{
			"application":      application.Name,
			"status":           "skipped",
			"message":          "All commits contain [skip cd] or [skip ci]. Skipping deployment.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}), nil
	}

	deploymentUUID := h02PublicID()
	result, err := h02QueueDeployment(r, application, server, deploymentUUID, 0, commit, nil)
	if err != nil {
		return output, web.Fail(fmt.Errorf("queue the deployment of application %d: %w", application.ID, err))
	}
	if result.Status == "queue_full" {
		return output, web.Text(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
	}
	if result.Status == "skipped" {
		return append(output, map[string]any{
			"status":           "skipped",
			"message":          result.Message,
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}), nil
	}

	h02AuditQueued(r, "manual", application, deploymentUUID, commit)

	return append(output, map[string]any{
		"status":           "success",
		"message":          "Deployment queued.",
		"application_uuid": application.UUID,
		"application_name": application.Name,
	}), nil
}

// h02ManualMergeRequest appends the answers of one authorized manual merge
// request delivery.
func h02ManualMergeRequest(r *web.Request, application *models.Application, payload map[string]any, mergeRequest h02GitlabMergeRequest, output []any) ([]any, *web.Response) {
	server, err := application.DestinationServer(r)
	if err != nil {
		return output, web.Fail(fmt.Errorf("load the destination server of application %d: %w", application.ID, err))
	}
	if server == nil || !server.IsFunctional() {
		return append(output, map[string]any{
			"application": application.Name,
			"status":      "failed",
			"message":     "Server is not functional",
		}), nil
	}

	if h02IsOpenMergeRequest(mergeRequest.Action) {
		if !application.IsPRDeployable() {
			return append(output, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "Preview deployments disabled",
			}), nil
		}

		sourceRepository := h02Value(payload, "object_attributes.source_project_id")
		targetRepository := h02Value(payload, "object_attributes.target_project_id")
		webhookRepository := h02Value(payload, "project.id")
		publicPreviews := application.Settings != nil && application.Settings.IsPrDeploymentsPublicEnabled
		if !h02PreviewRepositoryTrusted(sourceRepository, targetRepository, webhookRepository, publicPreviews) {
			return output, nil
		}
		if mergeRequest.SkipDeploy {
			return append(output, map[string]any{
				"application": application.Name,
				"status":      "skipped",
				"message":     "PR title or latest commit contains [skip cd] or [skip ci]. Skipping preview deployment.",
			}), nil
		}

		if _, err := h02FindOrCreatePreview(r, application, mergeRequest.ID, mergeRequest.HTMLURL, h02PreviewFromSameRepository(sourceRepository, targetRepository)); err != nil {
			return output, web.Fail(err)
		}

		gitType := "gitlab"
		result, err := h02QueueDeployment(r, application, server, h02PublicID(), mergeRequest.ID, mergeRequest.Commit, &gitType)
		if err != nil {
			return output, web.Fail(fmt.Errorf("queue the preview deployment of application %d: %w", application.ID, err))
		}
		if result.Status == "queue_full" {
			return output, web.Text(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
		}
		if result.Status == "skipped" {
			return append(output, map[string]any{
				"application": application.Name,
				"status":      "skipped",
				"message":     result.Message,
			}), nil
		}

		return append(output, map[string]any{
			"application": application.Name,
			"status":      "success",
			"message":     "Preview Deployment queued",
		}), nil
	}

	if h02IsClosedMergeRequest(mergeRequest.Action) {
		preview, err := h02FindPreview(r, application.ID, mergeRequest.ID)
		if err != nil {
			return output, web.Fail(err)
		}
		if preview == nil {
			return append(output, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "No preview deployment found.",
			}), nil
		}
		if err := h02CleanupPreview(r, application, mergeRequest.ID); err != nil {
			return output, web.Fail(err)
		}

		return append(output, map[string]any{
			"application": application.Name,
			"status":      "success",
			"message":     "Preview deployment closed.",
		}), nil
	}

	return append(output, map[string]any{
		"application": application.Name,
		"status":      "failed",
		"message":     "No action found. Contact us for debugging.",
	}), nil
}

// h02ManualApplications keeps the applications whose canonical repository path
// matches the delivery, after the database narrowed the branch.
func h02ManualApplications(r *web.Request, query *model.Builder[models.Application], fullName string) ([]models.Application, error) {
	pattern := "%" + strings.ReplaceAll(strings.ToLower(fullName), "_", `\_`) + "%"
	applications, err := query.WhereRaw("LOWER(git_repository) LIKE ? ESCAPE '\\'", pattern).Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the applications of repository %s: %w", fullName, err)
	}

	matched := make([]models.Application, 0, len(applications))
	for _, application := range applications {
		if h02RepositoryMatches(application.GitRepository, fullName) {
			matched = append(matched, application)
		}
	}

	return matched, nil
}

// h02ManualRepositoryFullName validates the repository name of a delivery and
// returns its canonical path.
func h02ManualRepositoryFullName(fullName *string) *string {
	if fullName == nil {
		return nil
	}

	trimmed := strings.Trim(*fullName, " \t\n\r\x00\x0B/")
	if trimmed == "" || !h02RepositoryNamePattern.MatchString(trimmed) {
		return nil
	}

	normalized := h02NormalizeRepositoryPath(trimmed)

	return &normalized
}

// h02RepositoryMatches compares the canonical repository paths
// case-insensitively, also when a self-hosted host serves a sub-path.
func h02RepositoryMatches(gitRepository, fullName string) bool {
	canonical := h02CanonicalRepository(gitRepository)
	if canonical == nil {
		return false
	}

	path := strings.ToLower(*canonical)
	name := strings.ToLower(fullName)

	return path == name || strings.HasSuffix(path, "/"+name)
}

// h02CanonicalRepository returns owner/repo from an https, ssh, scp-style, or
// bare repository value.
func h02CanonicalRepository(gitRepository string) *string {
	trimmed := strings.TrimSpace(gitRepository)
	if trimmed == "" {
		return nil
	}

	path := ""
	if parsed, err := url.Parse(trimmed); err == nil && parsed.Scheme != "" {
		path = parsed.Path
	} else if match := h02ScpStylePattern.FindStringSubmatch(trimmed); match != nil {
		path = match[h02ScpStylePattern.SubexpIndex("path")]
	} else {
		path = trimmed
	}

	if path == "" {
		return nil
	}

	normalized := h02NormalizeRepositoryPath(path)

	return &normalized
}

// h02NormalizeRepositoryPath strips a query, fragment, slashes and the .git
// suffix from a repository path.
func h02NormalizeRepositoryPath(path string) string {
	if index := strings.IndexAny(path, "?#"); index >= 0 {
		path = path[:index]
	}
	path = strings.TrimSpace(path)
	path = strings.Trim(path, "/")
	if len(path) >= 4 && strings.EqualFold(path[len(path)-4:], ".git") {
		path = path[:len(path)-4]
	}

	return path
}

// h02InvalidPayloadResponse answers a malformed signed payload without a 500.
func h02InvalidPayloadResponse(err error) *web.Response {
	var invalid *h02InvalidPayloadError
	if errors.As(err, &invalid) {
		return web.JSON(map[string]any{"status": "failed", "message": invalid.Error()})
	}

	return web.Fail(err)
}

// h02NeutralManualPayload is the failure element of a manual delivery that
// neither matched an application nor proved its secret.
func h02NeutralManualPayload() map[string]any {
	return map[string]any{"status": "failed", "message": h02NeutralManualFailure}
}

// h02ClientAddress is the address that the manual webhook failure bucket keys on.
func h02ClientAddress(r *web.Request) string {
	if services.From(r).Billing.IsCloud() {
		if forwarded := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); forwarded != "" {
			if net.ParseIP(forwarded) != nil {
				return forwarded
			}
		}
	}

	return r.IP()
}

// h02AuditQueued records a deployment that a webhook queued.
func h02AuditQueued(r *web.Request, mode string, application *models.Application, deploymentUUID string, commit *string) {
	attrs := map[string]any{
		"provider":         "gitlab",
		"mode":             mode,
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"deployment_uuid":  deploymentUUID,
	}
	if application.Environment != nil && application.Environment.Project != nil {
		attrs["team_id"] = application.Environment.Project.TeamID
	}
	if commit != nil {
		attrs["commit"] = *commit
	}

	audit.LogRequest(r, "webhook.deployment.queued", attrs, models.AuditLevelInfo)
}

// h02AddApplicationTeam records the team of an application, so the audit
// package does not look it up through a team_id column that applications does
// not have.
func h02AddApplicationTeam(attrs map[string]any, application *models.Application) {
	if application.Environment != nil && application.Environment.Project != nil {
		attrs["team_id"] = application.Environment.Project.TeamID
	}
}
