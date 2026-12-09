package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/models"
)

const (
	h03EventKeyHubSignature = "X-Hub-Signature"
	h03EventKeyHeader       = "X-Event-Key"

	h03EventRepoPush = "repo:push"

	h03BitbucketGitType = "bitbucket"
)

// h03PushedBranch is one branch that a repo:push updates.
type h03PushedBranch struct {
	Branch     string
	Commit     *string
	SkipDeploy bool
}

// H03BitbucketManualEvents receives a Bitbucket delivery and queues the
// deployments it asks for, as Webhook\Bitbucket::manual does. The delivery is
// authenticated by the per-application manual webhook secret, which signs the
// raw body with HMAC-SHA256.
func H03BitbucketManualEvents(r *web.Request) *web.Response {
	payload, raw, err := h03DecodePayload(r)
	if err != nil {
		return web.Fail(err)
	}

	signature := r.Header.Get(h03EventKeyHubSignature)
	event := r.Header.Get(h03EventKeyHeader)

	switch event {
	case h03EventRepoPush, "pullrequest:updated", "pullrequest:created", "pullrequest:rejected", "pullrequest:fulfilled":
	default:
		return web.JSON(map[string]any{
			"status":  "failed",
			"message": "Nothing to do. Event not handled.",
		})
	}

	var branch *string
	var fullName *string
	var pullRequestID *int32
	var pullRequestHTMLURL *string
	var commit *string
	var pushedBranches []h03PushedBranch
	skipDeployPR := false

	if event == h03EventRepoPush {
		pushedBranches, err = h03PushedBranches(payload)
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		if len(pushedBranches) == 0 {
			return web.JSON(map[string]any{
				"status":  "failed",
				"message": "Nothing to do. No branch found in the request.",
			})
		}
		fullName = h02StringValue(payload, "repository.full_name")
	}

	if event != h03EventRepoPush {
		branch = h02StringValue(payload, "pullrequest.destination.branch.name")
		fullName = h02StringValue(payload, "repository.full_name")
		pullRequestID, err = h02PayloadDatabaseID(payload, "pullrequest.id", true)
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		pullRequestHTMLURL, err = h02PayloadURL(payload, "pullrequest.links.html.href", false)
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		title, _ := h02PayloadString(payload, "pullrequest.title", false)
		skipDeployPR = h02ShouldSkipDeployAny([]*string{title})
		commit, err = h02CommitSha(payload, "pullrequest.source.commit.hash")
		if err != nil {
			return h02InvalidPayloadResponse(err)
		}
		if branch == nil {
			return web.JSON(map[string]any{
				"status":  "failed",
				"message": "Nothing to do. No branch found in the request.",
			})
		}
	}

	repository := h02ManualRepositoryFullName(fullName)
	if repository == nil {
		return web.JSON(map[string]any{
			"status":  "failed",
			"message": "Nothing to do. Invalid repository.",
		})
	}

	attempt := "hmac:" + h03BodyDigest(raw) + ":" + signature

	query := model.Query[models.Application]().
		WhereNull("deleted_at").
		With("settings").
		With("environment.project")
	switch {
	case event == h03EventRepoPush:
		names := make([]string, 0, len(pushedBranches))
		for _, pushed := range pushedBranches {
			names = append(names, pushed.Branch)
		}
		query = query.WhereIn("git_branch", names)
	case event != "pullrequest:rejected" && event != "pullrequest:fulfilled":
		query = query.WhereEq("git_branch", *branch)
	}

	applications, err := h02ManualApplications(r, query, *repository)
	if err != nil {
		return web.Fail(err)
	}
	if len(applications) == 0 {
		return web.JSON([]any{h02NeutralManualPayload()})
	}

	output := []any{}
	failedKeys := []string{}
	lockedKeys := []string{}
	sawPayload := false

	for index := range applications {
		application := &applications[index]
		secret := ""
		if application.ManualWebhookSecretBitbucket != nil {
			secret = application.ManualWebhookSecretBitbucket.Value
		}
		if secret == "" {
			attributes := map[string]any{
				"application_uuid": application.UUID,
				"application_name": application.Name,
				"repository":       *repository,
				"event":            event,
			}
			h02AddApplicationTeam(attributes, application)
			audit.LogWebhookFailure(r, h03BitbucketGitType, "webhook_secret_missing", attributes)

			sawPayload = true

			continue
		}

		failureKey := ""
		if len([]rune(secret)) < h02ManualWebhookUnthrottledMin {
			failureKey = "manual-webhook-failures:" + h03BitbucketGitType + ":" + h02ClientAddress(r) + ":" + application.UUID
			if _, locked := h02ManualFailureLocked(r, failureKey); locked {
				lockedKeys = append(lockedKeys, failureKey)
				sawPayload = true

				continue
			}
		}

		parts := strings.SplitN(signature, "=", 2)
		if len(parts) != 2 || parts[0] != "sha256" {
			attributes := map[string]any{
				"application_uuid": application.UUID,
				"application_name": application.Name,
				"repository":       *repository,
				"event":            event,
			}
			h02AddApplicationTeam(attributes, application)
			audit.LogWebhookFailure(r, h03BitbucketGitType, "malformed_signature", attributes)

			sawPayload = true

			continue
		}

		expected := h03Signature(raw, secret)
		if !hmac.Equal([]byte(parts[1]), []byte(expected)) {
			attributes := map[string]any{
				"application_uuid": application.UUID,
				"application_name": application.Name,
				"repository":       *repository,
				"event":            event,
			}
			h02AddApplicationTeam(attributes, application)
			audit.LogWebhookFailure(r, h03BitbucketGitType, "invalid_signature", attributes)

			sawPayload = true
			if failureKey != "" {
				failedKeys = append(failedKeys, failureKey)
			}

			continue
		}

		h02RecordWebhook(r, "application", application.UUID)

		server, err := application.DestinationServer(r)
		if err != nil {
			return web.Fail(fmt.Errorf("load the destination server of application %d: %w", application.ID, err))
		}
		if server == nil || !server.IsFunctional() {
			sawPayload = true
			output = append(output, map[string]any{
				"application": application.Name,
				"status":      "failed",
				"message":     "Server is not functional.",
			})

			continue
		}

		before := len(output)

		switch event {
		case h03EventRepoPush:
			pushed, ok := h03FindPushedBranch(pushedBranches, application.GitBranch)
			if !ok {
				continue
			}
			payloads := h03DeployPush(r, application, server, pushed, output, repository)
			if payloads.failure != nil {
				return payloads.failure
			}
			output = payloads.payloads

		case "pullrequest:created", "pullrequest:updated":
			payloads := h03DeployPreview(r, application, server, h03PreviewDelivery{
				payload:     payload,
				pullRequest: *pullRequestID,
				htmlURL:     pullRequestHTMLURL,
				commit:      commit,
				skipDeploy:  skipDeployPR,
			}, output)
			if payloads.failure != nil {
				return payloads.failure
			}
			output = payloads.payloads

		case "pullrequest:rejected", "pullrequest:fulfilled":
			preview, err := h02FindPreview(r, application.ID, *pullRequestID)
			if err != nil {
				return web.Fail(err)
			}
			if preview == nil {
				output = append(output, map[string]any{
					"application": application.Name,
					"status":      "failed",
					"message":     "No preview deployment found.",
				})
			} else {
				if err := h02CleanupPreview(r, application, *pullRequestID); err != nil {
					return web.Fail(err)
				}
				output = append(output, map[string]any{
					"application": application.Name,
					"status":      "success",
					"message":     "Preview deployment closed.",
				})
			}
		}

		if len(output) > before {
			sawPayload = true
		}
	}

	if len(output) > 0 {
		return web.JSON(output)
	}
	if !sawPayload {
		return web.JSON(output)
	}

	for _, key := range failedKeys {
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

// h03PreviewDelivery carries the pull request fields that a preview delivery
// deploys.
type h03PreviewDelivery struct {
	payload     map[string]any
	pullRequest int32
	htmlURL     *string
	commit      *string
	skipDeploy  bool
}

// h03Payloads is the answer list after one application of a delivery.
type h03Payloads struct {
	payloads []any
	failure  *web.Response
}

// h03DeployPush queues the deployment of one authorized repo:push.
func h03DeployPush(r *web.Request, application *models.Application, server *models.Server, pushed h03PushedBranch, output []any, repository *string) h03Payloads {
	if !application.IsDeployable() {
		return h03Payloads{payloads: append(output, map[string]any{
			"application": application.Name,
			"status":      "failed",
			"message":     "Auto deployment disabled.",
		})}
	}
	if pushed.SkipDeploy {
		return h03Payloads{payloads: append(output, map[string]any{
			"application":      application.Name,
			"status":           "skipped",
			"message":          "All commits contain [skip cd] or [skip ci]. Skipping deployment.",
			"application_uuid": application.UUID,
			"application_name": application.Name,
		})}
	}

	deploymentUUID := h02PublicID()
	result, err := h02QueueDeployment(r, application, server, deploymentUUID, 0, pushed.Commit, nil)
	if err != nil {
		return h03Payloads{payloads: output, failure: web.Fail(fmt.Errorf("queue the deployment of application %d: %w", application.ID, err))}
	}
	if result.Status == "queue_full" {
		return h03Payloads{payloads: output, failure: web.Text(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")}
	}
	if result.Status == "skipped" {
		return h03Payloads{payloads: append(output, map[string]any{
			"application": application.Name,
			"status":      "skipped",
			"message":     result.Message,
		})}
	}

	h03AuditQueued(r, application, deploymentUUID, pushed.Commit, repository)

	return h03Payloads{payloads: append(output, map[string]any{
		"application": application.Name,
		"status":      "success",
		"message":     "Deployment queued.",
	})}
}

// h03DeployPreview queues the preview deployment of one authorized pull
// request delivery.
func h03DeployPreview(r *web.Request, application *models.Application, server *models.Server, delivery h03PreviewDelivery, output []any) h03Payloads {
	if !application.IsPRDeployable() {
		return h03Payloads{payloads: append(output, map[string]any{
			"application": application.Name,
			"status":      "failed",
			"message":     "Preview deployments disabled.",
		})}
	}

	sourceRepository := h02Value(delivery.payload, "pullrequest.source.repository.uuid")
	targetRepository := h02Value(delivery.payload, "pullrequest.destination.repository.uuid")
	webhookRepository := h02Value(delivery.payload, "repository.uuid")
	publicPreviews := application.Settings != nil && application.Settings.IsPrDeploymentsPublicEnabled
	if !h02PreviewRepositoryTrusted(sourceRepository, targetRepository, webhookRepository, publicPreviews) {
		return h03Payloads{payloads: output}
	}
	if delivery.skipDeploy {
		return h03Payloads{payloads: append(output, map[string]any{
			"application": application.Name,
			"status":      "skipped",
			"message":     "PR title contains [skip cd] or [skip ci]. Skipping preview deployment.",
		})}
	}

	sameRepository := h02PreviewFromSameRepository(sourceRepository, targetRepository)
	if _, err := h03FindOrCreatePreview(r, application, delivery.pullRequest, delivery.htmlURL, sameRepository); err != nil {
		return h03Payloads{payloads: output, failure: web.Fail(err)}
	}

	gitType := h03BitbucketGitType
	result, err := h02QueueDeployment(r, application, server, h02PublicID(), delivery.pullRequest, delivery.commit, &gitType)
	if err != nil {
		return h03Payloads{payloads: output, failure: web.Fail(fmt.Errorf("queue the preview deployment of application %d: %w", application.ID, err))}
	}
	if result.Status == "queue_full" {
		return h03Payloads{payloads: output, failure: web.Text(result.Message).WithStatus(http.StatusTooManyRequests).WithHeader("Retry-After", "60")}
	}
	if result.Status == "skipped" {
		return h03Payloads{payloads: append(output, map[string]any{
			"application": application.Name,
			"status":      "skipped",
			"message":     result.Message,
		})}
	}

	return h03Payloads{payloads: append(output, map[string]any{
		"application": application.Name,
		"status":      "success",
		"message":     "Preview deployment queued.",
	})}
}

// h03FindOrCreatePreview returns the preview of the pull request, creating it
// with its generated domain when it does not exist yet.
func h03FindOrCreatePreview(ctx context.Context, application *models.Application, pullRequestID int32, htmlURL *string, sameRepository bool) (*models.ApplicationPreview, error) {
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

	gitType := h03BitbucketGitType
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

// h03PushedBranches lists the branches a repo:push updates, keyed by branch
// name. A deleted branch has no new state and is ignored.
func h03PushedBranches(payload map[string]any) ([]h03PushedBranch, error) {
	changes, _ := h02Value(payload, "push.changes").([]any)
	branches := []h03PushedBranch{}
	seen := map[string]bool{}
	for _, entry := range changes {
		change, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		branch := h02StringValue(change, "new.name")
		if branch == nil || seen[*branch] {
			continue
		}
		commit, err := h02CommitSha(change, "new.target.hash")
		if err != nil {
			return nil, err
		}
		seen[*branch] = true
		branches = append(branches, h03PushedBranch{
			Branch:     *branch,
			Commit:     commit,
			SkipDeploy: h02ShouldSkipDeploy(h02PushCommitMessages(change, "commits")),
		})
	}

	return branches, nil
}

// h03FindPushedBranch returns the pushed branch of the application.
func h03FindPushedBranch(branches []h03PushedBranch, name string) (h03PushedBranch, bool) {
	for _, branch := range branches {
		if branch.Branch == name {
			return branch, true
		}
	}

	return h03PushedBranch{}, false
}

// h03DecodePayload reads the body once, so the signature check sees the same
// bytes that the payload was decoded from. Invalid JSON gives an empty payload,
// as the PHP request input does.
func h03DecodePayload(r *web.Request) (map[string]any, []byte, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("read the webhook body: %w", err)
	}
	payload := map[string]any{}
	if len(bytes.TrimSpace(body)) == 0 {
		return payload, body, nil
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil {
		payload = map[string]any{}
	}

	return payload, body, nil
}

// h03Signature is the X-Hub-Signature value of a body: sha256=<hex>.
func h03Signature(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)

	return hex.EncodeToString(mac.Sum(nil))
}

// h03BodyDigest identifies a signed payload, so a redelivery of the same body
// and signature is one attempt.
func h03BodyDigest(body []byte) string {
	sum := sha256.Sum256(body)

	return hex.EncodeToString(sum[:])
}

// h03AuditQueued records a deployment that the Bitbucket webhook queued.
func h03AuditQueued(r *web.Request, application *models.Application, deploymentUUID string, commit *string, repository *string) {
	attrs := map[string]any{
		"provider":         h03BitbucketGitType,
		"mode":             "manual",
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
