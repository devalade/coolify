package webhook

import (
	"fmt"
	"net/http"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/deploy"
	"app/jobs"
	"app/models"
)

const (
	h01GithubAppType = `App\Models\GithubApp`

	h01NeutralManualFailure = "No matching application or invalid signature."
)

// H01GithubEvents receives a GitHub App delivery, verifies its signature, and
// queues the deployments it asks for, as Webhook\Github::normal does.
func H01GithubEvents(r *web.Request) *web.Response {
	delivery, err := h01ReadDelivery(r)
	if err != nil {
		return web.Fail(fmt.Errorf("read the GitHub webhook: %w", err))
	}
	if delivery.Event == "ping" {
		return web.Text("pong")
	}

	source, err := h01GithubApp(r, delivery)
	if err != nil {
		return web.Fail(fmt.Errorf("find the GitHub App of the webhook: %w", err))
	}
	if source == nil {
		return web.Text("Nothing to do. No GitHub App found.")
	}

	secret := ""
	if source.WebhookSecret != nil {
		secret = source.WebhookSecret.Value
	}
	if secret == "" {
		audit.LogWebhookFailure(r, "github", "webhook_secret_missing", map[string]any{
			"mode":                   "app",
			"github_app_id":          source.ID,
			"github_app_name":        source.Name,
			"installation_target_id": delivery.TargetID,
		})

		return web.Text("Invalid signature.")
	}
	if !h01SignatureValid(delivery.Raw, delivery.Signature, secret) {
		audit.LogWebhookFailure(r, "github", "invalid_signature", map[string]any{
			"mode":                   "app",
			"github_app_id":          source.ID,
			"github_app_name":        source.Name,
			"installation_target_id": delivery.TargetID,
		})

		return web.Text("Invalid signature.")
	}

	h02RecordWebhook(r, "github_app", source.UUID)

	switch delivery.Event {
	case "installation", "installation_repositories":
		// The installation is handled by the setup redirect; repositories are
		// queried on demand.
		if action, _ := h02Value(delivery.Payload, "action").(string); action == "new_permissions_accepted" {
			if _, err := queue.OnQueue(h01WebhooksQueue(r)).Dispatch(r, jobs.GithubAppPermission{GithubAppID: source.ID}); err != nil {
				return web.Fail(fmt.Errorf("queue the permission refresh of GitHub App %d: %w", source.ID, err))
			}
		}

		return web.Text("cool")
	case "workflow_job":
		return h01WorkflowJob(r, source, delivery.Payload)
	case "push", "pull_request":
		return h01NormalSourceEvent(r, source, delivery)
	}

	return web.Text(fmt.Sprintf("Nothing to do. Event '%s' is not supported.", delivery.Event))
}

// h01NormalSourceEvent handles the push and pull_request branches of the source
// webhook.
func h01NormalSourceEvent(r *web.Request, source *models.GithubApp, delivery h01Delivery) *web.Response {
	payload := delivery.Payload
	push := delivery.Event == "push"

	var (
		id           *int32
		pullRequest  h01PullRequest
		branch       *string
		fullName     *string
		commit       *string
		changedFiles []string
		skipDeploy   bool
		err          error
	)

	id, err = h02PayloadDatabaseID(payload, "repository.id", false)
	if err != nil {
		return h02InvalidPayloadResponse(err)
	}

	if push {
		branch = h02PushBranch(payload)
		commit, err = h02CommitSha(payload, "after")
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		changedFiles = h02PushChangedFiles(payload)
		skipDeploy = h02ShouldSkipDeploy(h02PushCommitMessages(payload, "commits"))
	} else {
		pullRequest, err = h01ReadPullRequest(payload)
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		branch = pullRequest.Branch
		fullName = h02ManualRepositoryFullName(h02StringValue(payload, "repository.full_name"))
		if fullName == nil {
			return web.Text("Nothing to do. Invalid repository.")
		}
	}

	action := ""
	if pullRequest.Action != nil {
		action = *pullRequest.Action
	}
	if id == nil || branch == nil || (!push && action != "closed" && pullRequest.BaseBranch == nil) {
		return web.Text("Nothing to do. No id or branch found.")
	}
	if push && h02IsBranchDeletionPush(payload) {
		return web.Text("Nothing to do. Branch deleted.")
	}

	query := model.Query[models.Application]().
		WhereEq("repository_project_id", *id).
		WhereEq("source_id", source.ID).
		WhereEq("source_type", h01GithubAppType).
		WhereNull("deleted_at").
		With("settings").
		With("environment.project")
	switch {
	case push:
		query = query.WhereEq("git_branch", *branch)
	case action != "closed":
		query = query.WhereEq("git_branch", *pullRequest.BaseBranch)
	}

	applications, err := query.Get(r)
	if err != nil {
		return web.Fail(fmt.Errorf("list the applications of repository %d: %w", *id, err))
	}
	if source.IsPublic {
		// The PHP query keeps only applications whose source is not public.
		applications = nil
	}
	if len(applications) == 0 {
		if push {
			return web.Text("Nothing to do. No applications found with branch '" + *branch + "'.")
		}

		return web.Text("Nothing to do. No applications found with branch '" + h01StringValue(pullRequest.BaseBranch) + "'.")
	}

	if push && h01AnyWatchPaths(applications) {
		if compared, known, err := h01PushComparedFiles(r, source, payload); err != nil {
			return h02InvalidPayloadResponse(err)
		} else if known {
			changedFiles = compared
		}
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
				"status":           "failed",
				"message":          "Server is not functional.",
				"application_uuid": application.UUID,
				"application_name": application.Name,
			})

			continue
		}

		if push {
			var full *web.Response
			output, full = h01NormalPush(r, application, server, commit, changedFiles, skipDeploy, source, output)
			if full != nil {
				return full
			}
		}

		if !push {
			if !application.IsPRDeployable() && action != "closed" {
				output = append(output, map[string]any{
					"application": application.Name,
					"status":      "failed",
					"message":     "Preview deployments disabled.",
				})

				continue
			}
			if err := h01DispatchPullRequest(r, application, &source.ID, pullRequest, action, *fullName); err != nil {
				return web.Fail(err)
			}
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "queued",
				"message":     "PR webhook received, processing queued.",
			})
		}
	}

	return web.JSON(output)
}

// h01AnyWatchPaths reports whether one of the applications filters on watch
// paths, so the push needs the net file list from the compare API.
func h01AnyWatchPaths(applications []models.Application) bool {
	for index := range applications {
		if applications[index].WatchPaths != nil && strings.TrimSpace(*applications[index].WatchPaths) != "" {
			return true
		}
	}

	return false
}

// h01NormalPush appends the answers of the push deliveries of one application.
// It returns the queue-full answer when the server cannot admit the deployment.
func h01NormalPush(r *web.Request, application *models.Application, server *models.Server, commit *string, changedFiles []string, skipDeploy bool, source *models.GithubApp, output []any) ([]any, *web.Response) {
	if !application.IsDeployable() {
		return append(output, map[string]any{
			"status":           "failed",
			"message":          "Deployments disabled.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}), nil
	}
	if !h02PushMatchesWatchPaths(application, changedFiles) {
		return append(output, map[string]any{
			"status":           "failed",
			"message":          "Changed files do not match watch paths. Ignoring deployment.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
			"details": map[string]any{
				"changed_files": changedFiles,
				"watch_paths":   h01WatchPathList(application),
			},
		}), nil
	}
	if skipDeploy {
		return append(output, map[string]any{
			"status":           "skipped",
			"message":          "All commits contain [skip cd] or [skip ci]. Skipping deployment.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}), nil
	}

	result, err := deploy.H01QueueDeployment(r, application, server, h02PublicID(), 0, h01CommitOrDefault(commit), nil)
	if err != nil {
		return append(output, map[string]any{"status": "failed", "message": err.Error()}), nil
	}
	if result.Started {
		if err := jobs.E01BQueueDeploymentJob(r.Context(), result.DeploymentQueueID); err != nil {
			return append(output, map[string]any{"status": "failed", "message": err.Error()}), nil
		}
	}
	if result.Status == "queue_full" {
		return output, h01QueueFullResponse(result.Message)
	}
	if result.Status != "skipped" && result.DeploymentUUID != "" {
		h01AuditQueued(r, "app", application, result.DeploymentUUID, commit, map[string]any{"github_app_id": source.ID})
	}

	entry := map[string]any{
		"status":           result.Status,
		"message":          result.Message,
		"application_uuid": application.UUID,
		"application_name": application.Name,
		"deployment_uuid":  nil,
	}
	if result.DeploymentUUID != "" {
		entry["deployment_uuid"] = result.DeploymentUUID
	}

	return append(output, entry), nil
}

// h01QueueFullResponse is the 429 answer of a full deployment queue.
func h01QueueFullResponse(message string) *web.Response {
	return web.Text(message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")
}

// h01WatchPathList is str(watch_paths)->explode("\n") as the payload shows it.
func h01WatchPathList(application *models.Application) []string {
	if application.WatchPaths == nil {
		return []string{""}
	}

	return strings.Split(*application.WatchPaths, "\n")
}

// h01CommitOrDefault is the PHP `$commit ?? 'HEAD'`.
func h01CommitOrDefault(commit *string) *string {
	if commit != nil {
		return commit
	}
	head := "HEAD"

	return &head
}

// h01StringValue returns the string or "".
func h01StringValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}

// h01DispatchPullRequest queues the job that turns a pull_request delivery into
// a preview deployment. A manual delivery has no App, so its id stays nil.
func h01DispatchPullRequest(r *web.Request, application *models.Application, sourceID *int64, pullRequest h01PullRequest, action, fullName string) error {
	job := jobs.ProcessGithubPullRequestWebhook{
		ApplicationID:      application.ID,
		GithubAppID:        sourceID,
		Action:             action,
		PullRequestID:      pullRequest.ID,
		PullRequestHTMLURL: h01StringValue(pullRequest.HTMLURL),
		PullRequestTitle:   pullRequest.Title,
		BeforeSHA:          pullRequest.BeforeSHA,
		AfterSHA:           pullRequest.AfterSHA,
		CommitSHA:          pullRequest.CommitSHA,
		FullName:           fullName,
		IsForkPullRequest:  pullRequest.IsFork,
	}
	if _, err := queue.OnQueue(h01WebhooksQueue(r)).Dispatch(r, job); err != nil {
		return fmt.Errorf("queue the pull request webhook of application %d: %w", application.ID, err)
	}

	return nil
}

// h01GithubApp finds the GitHub App of the delivery: the installation when the
// payload names one, otherwise the App that the installation target id points
// to.
func h01GithubApp(r *web.Request, delivery h01Delivery) (*models.GithubApp, error) {
	target, ok := h02Integer(delivery.TargetID)
	if !ok || target < 1 || target > h02MaxDatabaseInteger {
		return nil, nil
	}

	if installation, ok := h02Integer(h02Value(delivery.Payload, "installation.id")); ok && installation > 0 && installation <= h02MaxDatabaseInteger {
		source, err := model.Query[models.GithubApp]().
			WhereEq("app_id", target).
			WhereEq("installation_id", installation).
			First(r)
		if err == nil {
			return &source, nil
		}
		if !db.IsNotFound(err) {
			return nil, err
		}
	}

	source, err := model.Query[models.GithubApp]().WhereEq("app_id", target).First(r)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, err
	}

	return &source, nil
}

// H01GithubManualEvents receives a delivery that carries a per-application
// secret instead of an App signature, as Webhook\Github::manual does.
func H01GithubManualEvents(r *web.Request) *web.Response {
	delivery, err := h01ReadDelivery(r)
	if err != nil {
		return web.Fail(fmt.Errorf("read the GitHub webhook: %w", err))
	}
	if delivery.Event == "ping" {
		return web.Text("pong")
	}

	payload := delivery.Payload
	if r.Header.Get("Content-Type") != "application/json" {
		payload = h01FormPayload(delivery.Raw)
	}

	push := delivery.Event == "push"
	var (
		pullRequest  h01PullRequest
		branch       *string
		fullName     *string
		commit       *string
		changedFiles []string
		skipDeploy   bool
	)

	switch delivery.Event {
	case "push":
		branch = h02PushBranch(payload)
		fullName = h02StringValue(payload, "repository.full_name")
		if branch == nil {
			return web.Text("Nothing to do. No branch found in the request.")
		}
		if h02IsBranchDeletionPush(payload) {
			return web.Text("Nothing to do. Branch deleted.")
		}
		commit, err = h02CommitSha(payload, "after")
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		changedFiles = h02PushChangedFiles(payload)
		skipDeploy = h02ShouldSkipDeploy(h02PushCommitMessages(payload, "commits"))
	case "pull_request":
		pullRequest, err = h01ReadPullRequest(payload)
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		branch = pullRequest.Branch
		fullName = h02ManualRepositoryFullName(h02StringValue(payload, "repository.full_name"))
		if fullName == nil {
			return web.Text("Nothing to do. Invalid repository.")
		}
	default:
		return web.Text(fmt.Sprintf("Nothing to do. Event '%s' is not supported.", delivery.Event))
	}

	action := ""
	if pullRequest.Action != nil {
		action = *pullRequest.Action
	}
	if branch == nil || (!push && action != "closed" && pullRequest.BaseBranch == nil) {
		return web.Text("Nothing to do. No branch found in the request.")
	}

	fullName = h02ManualRepositoryFullName(fullName)
	if fullName == nil {
		return web.Text("Nothing to do. Invalid repository.")
	}

	query := model.Query[models.Application]().
		WhereNull("deleted_at").
		With("settings").
		With("environment.project")
	switch {
	case push:
		query = query.WhereEq("git_branch", *branch)
	case action != "closed":
		query = query.WhereEq("git_branch", *pullRequest.BaseBranch)
	}

	applications, err := h02ManualApplications(r, query, *fullName)
	if err != nil {
		return web.Fail(err)
	}
	if len(applications) == 0 {
		return web.JSON([]any{h01NeutralManualPayload()})
	}

	attempt := h01SignedPayloadAttempt(delivery.Raw, delivery.Signature)
	output := []any{}
	failureKeys := []string{}
	lockedKeys := []string{}
	sawFailure := false
	sawMissingSecret := false

	for index := range applications {
		application := &applications[index]
		secret := ""
		if application.ManualWebhookSecretGithub != nil {
			secret = application.ManualWebhookSecretGithub.Value
		}
		if secret == "" {
			h01AuditApplicationFailure(r, "webhook_secret_missing", application, fullName, "manual")
			sawMissingSecret = true

			continue
		}

		failureKey := ""
		if len([]rune(secret)) < h02ManualWebhookUnthrottledMin {
			failureKey = "manual-webhook-failures:github:" + h02ClientAddress(r) + ":" + application.UUID
			if _, locked := h02ManualFailureLocked(r, failureKey); locked {
				lockedKeys = append(lockedKeys, failureKey)

				continue
			}
		}

		if !h01SignatureValid(delivery.Raw, delivery.Signature, secret) {
			sawFailure = true
			h01AuditApplicationFailure(r, "invalid_signature", application, fullName, "manual")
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
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "Server is not functional.",
			})

			continue
		}

		if push {
			var full *web.Response
			output, full = h01ManualPush(r, application, server, commit, changedFiles, skipDeploy, output)
			if full != nil {
				return full
			}
		}

		if !push {
			if !application.IsPRDeployable() && action != "closed" {
				output = append(output, map[string]any{
					"application": application.Name,
					"status":      "failed",
					"message":     "Preview deployments disabled.",
				})

				continue
			}
			if err := h01DispatchPullRequest(r, application, nil, pullRequest, action, *fullName); err != nil {
				return web.Fail(err)
			}
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "queued",
				"message":     "PR webhook received, processing queued.",
			})
		}
	}

	if len(output) > 0 {
		return web.JSON(output)
	}
	if !sawFailure && len(lockedKeys) == 0 {
		if sawMissingSecret {
			return web.JSON([]any{h01NeutralManualPayload()})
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

	return web.JSON([]any{h01NeutralManualPayload()})
}

// h01ManualPush appends the answers of one authorized manual push delivery.
func h01ManualPush(r *web.Request, application *models.Application, server *models.Server, commit *string, changedFiles []string, skipDeploy bool, output []any) ([]any, *web.Response) {
	if !application.IsDeployable() {
		return append(output, map[string]any{
			"status":           "failed",
			"message":          "Deployments disabled.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}), nil
	}
	if !h02PushMatchesWatchPaths(application, changedFiles) {
		return append(output, map[string]any{
			"status":           "failed",
			"message":          "Changed files do not match watch paths. Ignoring deployment.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
			"details": map[string]any{
				"changed_files": changedFiles,
				"watch_paths":   h01WatchPathList(application),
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

	result, err := deploy.H01QueueDeployment(r, application, server, h02PublicID(), 0, h01CommitOrDefault(commit), nil)
	if err != nil {
		return append(output, map[string]any{"status": "failed", "message": err.Error()}), nil
	}
	if result.Started {
		if err := jobs.E01BQueueDeploymentJob(r.Context(), result.DeploymentQueueID); err != nil {
			return append(output, map[string]any{"status": "failed", "message": err.Error()}), nil
		}
	}
	if result.Status == "queue_full" {
		return output, h01QueueFullResponse(result.Message)
	}
	if result.Status == "skipped" {
		return append(output, map[string]any{
			"status":           "skipped",
			"message":          result.Message,
			"application_uuid": application.UUID,
			"application_name": application.Name,
		}), nil
	}

	h01AuditQueued(r, "manual", application, result.DeploymentUUID, commit, nil)

	return append(output, map[string]any{
		"application":      application.Name,
		"status":           "success",
		"message":          "Deployment queued.",
		"application_uuid": application.UUID,
		"application_name": application.Name,
	}), nil
}

// h01NeutralManualPayload is the failure element of a manual delivery that
// neither matched an application nor proved its secret.
func h01NeutralManualPayload() map[string]any {
	return map[string]any{"status": "failed", "message": h01NeutralManualFailure}
}
