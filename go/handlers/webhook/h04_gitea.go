package webhook

import (
	"context"
	"crypto/hmac"
	"fmt"
	"net/http"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

const (
	h04EventPing        = "ping"
	h04EventPush        = "push"
	h04EventPullRequest = "pull_request"

	h04GiteaGitType = "gitea"

	h04EventNotAllowed = "Event not allowed. Only push and pull_request events are allowed."
)

// H04GiteaEvents receives a Gitea or Forgejo delivery that the source's webhook
// secret signed, as Webhook\Gitea::normal does.
func H04GiteaEvents(r *web.Request) *web.Response {
	payload, raw, err := h04DecodePayload(r)
	if err != nil {
		return web.Fail(err)
	}

	event := h04EventName(r)
	if event == h04EventPing {
		return web.HTML("pong")
	}
	if event != h04EventPush && event != h04EventPullRequest {
		return web.JSON(map[string]any{"status": "failed", "message": h04EventNotAllowed})
	}

	signature := h04Signature(r)
	if signature == "" {
		audit.LogWebhookFailure(r, h04GiteaGitType, "webhook_signature_missing", map[string]any{"event": event})

		return web.JSON(map[string]any{"status": "failed", "message": "Missing webhook signature."}).
			WithStatus(http.StatusUnauthorized)
	}

	source, err := models.FindGiteaAppBySignature(r, string(raw), signature)
	if err != nil {
		if db.IsNotFound(err) {
			audit.LogWebhookFailure(r, h04GiteaGitType, "invalid_signature", map[string]any{"event": event})

			return web.JSON(map[string]any{"status": "failed", "message": "Invalid webhook signature."}).
				WithStatus(http.StatusUnauthorized)
		}

		return web.Fail(fmt.Errorf("find the Gitea source of the webhook: %w", err))
	}

	repositoryID, err := h02PayloadDatabaseID(payload, "repository.id", true)
	if err != nil {
		return h02InvalidPayloadResponse(err)
	}

	query := model.Query[models.Application]().
		WhereEq("source_id", source.ID).
		WhereEq("source_type", models.GiteaAppMorphName).
		WhereEq("repository_project_id", *repositoryID).
		WhereNull("deleted_at").
		With("settings").
		With("environment.project")

	if event == h04EventPush {
		return h04NormalPush(r, payload, query)
	}

	return h04NormalPullRequest(r, payload, query)
}

// h04NormalPush answers the push branch of the source webhook.
func h04NormalPush(r *web.Request, payload map[string]any, query *model.Builder[models.Application]) *web.Response {
	branch := h04PushBranch(payload)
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
	reference := h04CommitOrHead(commit)
	changedFiles := h02PushChangedFiles(payload)
	skipDeploy := h02ShouldSkipDeploy(h02PushCommitMessages(payload, "commits"))

	applications, err := query.WhereEq("git_branch", *branch).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the applications of a Gitea push: %w", err))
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
		result, err := h02QueueDeployment(r, application, server, deploymentUUID, 0, reference, nil)
		if err != nil {
			return web.Fail(fmt.Errorf("queue the deployment of application %d: %w", application.ID, err))
		}
		if result.Status == "queue_full" {
			return web.HTML(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
		}

		h04AuditQueued(r, "app", application, deploymentUUID, commit, nil)
		output = append(output, map[string]any{
			"application": application.Name,
			"status":      result.Status,
			"message":     result.Message,
		})
	}

	return web.JSON(output)
}

// h04NormalPullRequest answers the pull request branch of the source webhook.
func h04NormalPullRequest(r *web.Request, payload map[string]any, query *model.Builder[models.Application]) *web.Response {
	baseBranch := h02StringValue(payload, "pull_request.base.ref")
	if h02StringValue(payload, "pull_request.head.ref") == nil || baseBranch == nil {
		return web.JSON(map[string]any{"status": "failed", "message": "No branch found in the request."})
	}

	pullRequest, err := h04ReadPullRequest(payload)
	if err != nil {
		return h02InvalidPayloadResponse(err)
	}

	applications, err := query.WhereEq("git_branch", *baseBranch).Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the applications of a Gitea pull request: %w", err))
	}

	sourceRepository := h02Value(payload, "pull_request.head.repo.id")
	targetRepository := h02Value(payload, "pull_request.base.repo.id")
	webhookRepository := h02Value(payload, "repository.id")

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

		if h04OpensPreview(pullRequest.Action) {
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
			if pullRequest.SkipDeploy {
				output = append(output, map[string]any{
					"application": application.Name,
					"status":      "skipped",
					"message":     "PR title contains [skip cd] or [skip ci].",
				})

				continue
			}

			if _, err := h04FindOrCreatePreview(r, application, pullRequest.ID, pullRequest.HTMLURL, h02PreviewFromSameRepository(sourceRepository, targetRepository)); err != nil {
				return web.Fail(err)
			}

			gitType := h04GiteaGitType
			result, err := h02QueueDeployment(r, application, server, h02PublicID(), pullRequest.ID, h04CommitOrHead(pullRequest.Commit), &gitType)
			if err != nil {
				return web.Fail(fmt.Errorf("queue the preview deployment of application %d: %w", application.ID, err))
			}
			if result.Status == "queue_full" {
				return web.HTML(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
			}

			output = append(output, map[string]any{
				"application": application.Name,
				"status":      result.Status,
				"message":     result.Message,
			})

			continue
		}

		if h04ClosesPreview(pullRequest.Action) {
			preview, err := h02FindPreview(r, application.ID, pullRequest.ID)
			if err != nil {
				return web.Fail(err)
			}
			if preview == nil {
				continue
			}
			if err := h02CleanupPreview(r, application, pullRequest.ID); err != nil {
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

// H04GiteaManualEvents receives a Gitea or Forgejo delivery that a per-application
// manual webhook secret signed, as Webhook\Gitea::manual does.
func H04GiteaManualEvents(r *web.Request) *web.Response {
	payload, raw, err := h04DecodeManualPayload(r)
	if err != nil {
		return web.Fail(err)
	}

	event := h04EventName(r)
	if event == h04EventPing {
		return web.HTML("pong")
	}
	if event != h04EventPush && event != h04EventPullRequest {
		return web.HTML("Nothing to do. Event '" + event + "' is not supported.")
	}

	signature := h04HubSignature(r)

	var branch *string
	var baseBranch *string
	var fullName *string
	var commit *string
	var changedFiles []string
	skipDeploy := false
	var pullRequest h04PullRequest

	if event == h04EventPush {
		branch = h04PushBranch(payload)
		fullName = h02StringValue(payload, "repository.full_name")
		commit, err = h02CommitSha(payload, "after")
		if err != nil {
			return web.HTML(err.Error())
		}
		changedFiles = h02PushChangedFiles(payload)
		skipDeploy = h02ShouldSkipDeploy(h02PushCommitMessages(payload, "commits"))
	}

	if event == h04EventPullRequest {
		fullName = h02StringValue(payload, "repository.full_name")
		branch = h02StringValue(payload, "pull_request.head.ref")
		baseBranch = h02StringValue(payload, "pull_request.base.ref")
		pullRequest, err = h04ReadPullRequest(payload)
		if err != nil {
			return web.HTML(err.Error())
		}
	}

	if branch == nil || (event == h04EventPullRequest && baseBranch == nil) {
		return web.HTML("Nothing to do. No branch found in the request.")
	}
	if event == h04EventPush && h02IsBranchDeletionPush(payload) {
		return web.HTML("Nothing to do. Branch deleted.")
	}
	repository := h02ManualRepositoryFullName(fullName)
	if repository == nil {
		return web.HTML("Nothing to do. Invalid repository.")
	}

	attempt := "hmac:" + h03BodyDigest(raw) + ":" + signature

	query := model.Query[models.Application]().
		WhereNull("deleted_at").
		With("settings").
		With("environment.project")
	if event == h04EventPush {
		query = query.WhereEq("git_branch", *branch)
	} else if !h04ClosesPreview(pullRequest.Action) {
		query = query.WhereEq("git_branch", *baseBranch)
	}

	applications, err := h02ManualApplications(r, query, *repository)
	if err != nil {
		return web.Fail(err)
	}
	if len(applications) == 0 {
		return web.JSON([]any{h02NeutralManualPayload()})
	}

	answers := []any{}
	failureKeys := []string{}
	lockedKeys := []string{}
	refused := 0

	for index := range applications {
		application := &applications[index]
		secret := ""
		if application.ManualWebhookSecretGitea != nil {
			secret = application.ManualWebhookSecretGitea.Value
		}
		if secret == "" {
			attributes := h04FailureAttributes(application, *repository, event)
			audit.LogWebhookFailure(r, h04GiteaGitType, "webhook_secret_missing", attributes)

			refused++

			continue
		}

		failureKey := ""
		if len([]rune(secret)) < h02ManualWebhookUnthrottledMin {
			failureKey = "manual-webhook-failures:" + h04GiteaGitType + ":" + h02ClientAddress(r) + ":" + application.UUID
			if _, locked := h02ManualFailureLocked(r, failureKey); locked {
				lockedKeys = append(lockedKeys, failureKey)
				refused++

				continue
			}
		}

		expected := h03Signature(raw, secret)
		if !hmac.Equal([]byte(signature), []byte(expected)) {
			attributes := h04FailureAttributes(application, *repository, event)
			audit.LogWebhookFailure(r, h04GiteaGitType, "invalid_signature", attributes)
			refused++
			if failureKey != "" {
				failureKeys = append(failureKeys, failureKey)
			}

			continue
		}

		h02RecordWebhook(r, "application", application.UUID)

		server, err := application.DestinationServer(r)
		if err != nil {
			return web.Fail(fmt.Errorf("load the destination server of application %d: %w", application.ID, err))
		}
		if server == nil || !server.IsFunctional() {
			answers = append(answers, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "Server is not functional.",
			})

			continue
		}

		if event == h04EventPush {
			payloads, failure := h04ManualPush(r, application, server, commit, changedFiles, skipDeploy, repository)
			if failure != nil {
				return failure
			}
			answers = append(answers, payloads...)
		}

		if event == h04EventPullRequest {
			payloads, failure := h04ManualPreview(r, application, server, payload, pullRequest)
			if failure != nil {
				return failure
			}
			answers = append(answers, payloads...)
		}
	}

	if len(answers) > 0 {
		return web.JSON(answers)
	}
	if refused == 0 {
		return web.JSON(answers)
	}

	for _, key := range h04UniqueKeys(failureKeys) {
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

// h04ManualPush is the answer of one authorized manual push delivery.
func h04ManualPush(r *web.Request, application *models.Application, server *models.Server, commit *string, changedFiles []string, skipDeploy bool, repository *string) ([]any, *web.Response) {
	if !application.IsDeployable() {
		return []any{map[string]any{
			"status":           "failed",
			"message":          "Deployments disabled.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}}, nil
	}
	if !h02PushMatchesWatchPaths(application, changedFiles) {
		return []any{map[string]any{
			"status":           "failed",
			"message":          "Changed files do not match watch paths. Ignoring deployment.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
			"details": map[string]any{
				"changed_files": changedFiles,
				"watch_paths":   h04WatchPaths(application),
			},
		}}, nil
	}
	if skipDeploy {
		return []any{map[string]any{
			"application":      application.Name,
			"status":           "skipped",
			"message":          "All commits contain [skip cd] or [skip ci]. Skipping deployment.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}}, nil
	}

	reference := h04CommitOrHead(commit)

	deploymentUUID := h02PublicID()
	result, err := h02QueueDeployment(r, application, server, deploymentUUID, 0, reference, nil)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("queue the deployment of application %d: %w", application.ID, err))
	}
	if result.Status == "queue_full" {
		return nil, web.HTML(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
	}
	if result.Status == "skipped" {
		return []any{map[string]any{
			"status":           "skipped",
			"message":          result.Message,
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}}, nil
	}

	h04AuditQueued(r, "manual", application, deploymentUUID, commit, repository)

	return []any{map[string]any{
		"status":           "success",
		"message":          "Deployment queued.",
		"application_uuid": application.UUID,
		"application_name": application.Name,
	}}, nil
}

// h04ManualPreview is the answer of one authorized manual pull request
// delivery.
func h04ManualPreview(r *web.Request, application *models.Application, server *models.Server, payload map[string]any, pullRequest h04PullRequest) ([]any, *web.Response) {
	if h04ClosesPreview(pullRequest.Action) {
		preview, err := h02FindPreview(r, application.ID, pullRequest.ID)
		if err != nil {
			return nil, web.Fail(err)
		}
		if preview == nil {
			return []any{map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "No preview deployment found.",
			}}, nil
		}
		if err := h02CleanupPreview(r, application, pullRequest.ID); err != nil {
			return nil, web.Fail(err)
		}

		return []any{map[string]any{
			"application": application.Name,
			"status":      "success",
			"message":     "Preview deployment closed.",
		}}, nil
	}

	if !h04OpensPreview(pullRequest.Action) {
		return nil, nil
	}
	if !application.IsPRDeployable() {
		return []any{map[string]any{
			"application": application.Name,
			"status":      "failed",
			"message":     "Preview deployments disabled.",
		}}, nil
	}

	sourceRepository := h02Value(payload, "pull_request.head.repo.id")
	targetRepository := h02Value(payload, "pull_request.base.repo.id")
	webhookRepository := h02Value(payload, "repository.id")
	publicPreviews := application.Settings != nil && application.Settings.IsPrDeploymentsPublicEnabled
	if !h02PreviewRepositoryTrusted(sourceRepository, targetRepository, webhookRepository, publicPreviews) {
		return nil, nil
	}
	if pullRequest.SkipDeploy {
		return []any{map[string]any{
			"application": application.Name,
			"status":      "skipped",
			"message":     "PR title contains [skip cd] or [skip ci]. Skipping preview deployment.",
		}}, nil
	}

	if _, err := h04FindOrCreatePreview(r, application, pullRequest.ID, pullRequest.HTMLURL, h02PreviewFromSameRepository(sourceRepository, targetRepository)); err != nil {
		return nil, web.Fail(err)
	}

	gitType := h04GiteaGitType
	result, err := h02QueueDeployment(r, application, server, h02PublicID(), pullRequest.ID, h04CommitOrHead(pullRequest.Commit), &gitType)
	if err != nil {
		return nil, web.Fail(fmt.Errorf("queue the preview deployment of application %d: %w", application.ID, err))
	}
	if result.Status == "queue_full" {
		return nil, web.HTML(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
	}
	if result.Status == "skipped" {
		return []any{map[string]any{
			"application": application.Name,
			"status":      "skipped",
			"message":     result.Message,
		}}, nil
	}

	return []any{map[string]any{
		"application": application.Name,
		"status":      "success",
		"message":     "Preview deployment queued.",
	}}, nil
}

// h04FindOrCreatePreview returns the preview of the pull request, creating it
// with its generated domain when it does not exist yet.
func h04FindOrCreatePreview(ctx context.Context, application *models.Application, pullRequestID int32, htmlURL *string, sameRepository bool) (*models.ApplicationPreview, error) {
	preview, err := h02FindPreview(ctx, application.ID, pullRequestID)
	if err != nil {
		return nil, err
	}
	if preview != nil {
		if err := preview.RecordSameRepository(ctx, sameRepository); err != nil {
			return nil, err
		}

		return preview, nil
	}

	gitType := h04GiteaGitType
	preview = &models.ApplicationPreview{
		ApplicationID:    application.ID,
		PullRequestID:    pullRequestID,
		GitType:          &gitType,
		IsSameRepository: sameRepository,
	}
	if htmlURL != nil {
		preview.PullRequestHtmlURL = *htmlURL
	}
	if application.BuildPack == models.BuildPackDockerCompose {
		preview.DockerComposeDomains = application.DockerComposeDomains
	} else {
		h02GeneratePreviewFQDN(application, preview)
	}

	if err := model.Create(ctx, preview); err != nil {
		return nil, fmt.Errorf("create the preview of application %d: %w", application.ID, err)
	}

	return preview, nil
}

// h04OpensPreview reports the pull request actions that deploy a preview.
func h04OpensPreview(action *string) bool {
	if action == nil {
		return false
	}
	switch *action {
	case "opened", "synchronized", "reopened":
		return true
	}

	return false
}

// h04ClosesPreview reports the pull request actions that close a preview.
func h04ClosesPreview(action *string) bool {
	return action != nil && *action == "closed"
}

// h04CommitOrHead is the commit a delivery deploys: the payload commit, or
// HEAD, as every PHP queue_application_deployment call of the Gitea webhook
// does.
func h04CommitOrHead(commit *string) *string {
	if commit == nil {
		return h02StringPointer("HEAD")
	}

	return commit
}

// h04FailureAttributes describes a refused manual delivery for the audit log.
func h04FailureAttributes(application *models.Application, repository, event string) map[string]any {
	attributes := map[string]any{
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"repository":       repository,
		"event":            event,
	}
	h02AddApplicationTeam(attributes, application)

	return attributes
}

// h04AuditQueued records a deployment that the Gitea webhook queued.
func h04AuditQueued(r *web.Request, mode string, application *models.Application, deploymentUUID string, commit *string, repository *string) {
	attrs := map[string]any{
		"provider":         h04GiteaGitType,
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
	if repository != nil {
		attrs["repository"] = *repository
	}

	audit.LogRequest(r, "webhook.deployment.queued", attrs, models.AuditLevelInfo)
}
