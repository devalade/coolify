package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/str"

	"app/internal/domains"
	"app/models"
)

const (
	h02GitlabAppType = `App\Models\GitlabApp`

	h02ManualWebhookMaxFailures    = 30
	h02ManualWebhookFailureWindow  = time.Minute
	h02ManualWebhookUnthrottledMin = 32

	h02DefaultDeploymentQueueLimit = 25
)

// h02GitlabMergeRequest holds the merge request fields that the handlers use.
type h02GitlabMergeRequest struct {
	Action     *string
	ID         int32
	HTMLURL    *string
	Commit     *string
	SkipDeploy bool
}

// h02DeploymentResult is the admission answer of queue_application_deployment.
type h02DeploymentResult struct {
	Status         string
	Message        string
	DeploymentUUID string
}

// h02QueueDeployment admits one webhook deployment. The PHP helper also marks
// the row in progress and dispatches ApplicationDeploymentJob; the Go
// deployment job does not exist yet, so the row stays queued for it.
func h02QueueDeployment(ctx context.Context, application *models.Application, server *models.Server, deploymentUUID string, pullRequestID int32, commit *string, gitType *string) (h02DeploymentResult, error) {
	reference := ""
	if commit != nil {
		reference = strings.TrimSpace(*commit)
	}
	if reference == "" {
		reference = strings.TrimSpace(application.GitCommitSha)
	}
	if reference == "" {
		reference = "HEAD"
	}
	if err := h02ValidateGitRef(reference); err != nil {
		return h02DeploymentResult{}, err
	}

	applicationID := fmt.Sprint(application.ID)
	deploymentPath := ""
	if application.Environment != nil && application.Environment.Project != nil {
		deploymentPath = "/project/" + application.Environment.Project.UUID +
			"/environment/" + application.Environment.UUID +
			"/application/" + application.UUID +
			"/deployment/" + deploymentUUID
	}

	result := h02DeploymentResult{}
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := model.Query[models.Application]().WhereEq("id", application.ID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock application %d: %w", application.ID, err)
		}
		if _, err := model.Query[models.Server]().WhereEq("id", server.ID).LockForUpdate().First(ctx); err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock server %d: %w", server.ID, err)
		}

		limit := h02DefaultDeploymentQueueLimit
		if server.Settings != nil {
			limit = int(server.Settings.DeploymentQueueLimit)
		}
		queued, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("server_id", server.ID).
			WhereEq("status", string(models.DeploymentQueued)).
			Count(ctx)
		if err != nil {
			return fmt.Errorf("count the queued deployments of server %d: %w", server.ID, err)
		}
		if queued >= limit {
			result = h02DeploymentResult{
				Status:  "queue_full",
				Message: "Deployment queue is full. Please wait for existing deployments to complete.",
			}

			return nil
		}

		existing, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("application_id", applicationID).
			WhereEq("commit", reference).
			WhereEq("pull_request_id", pullRequestID).
			WhereNull("docker_registry_image_tag").
			WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)}).
			First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("look for a queued deployment of application %d: %w", application.ID, err)
		}
		if err == nil {
			result = h02DeploymentResult{
				Status:         "skipped",
				Message:        "Deployment already queued for this commit.",
				DeploymentUUID: existing.DeploymentUUID,
			}

			return nil
		}

		serverID := int32(server.ID)
		destinationID := ""
		if application.DestinationID != nil {
			destinationID = fmt.Sprint(*application.DestinationID)
		}
		row := models.ApplicationDeploymentQueue{
			ApplicationID:   applicationID,
			DeploymentUUID:  deploymentUUID,
			PullRequestID:   pullRequestID,
			Commit:          reference,
			Status:          models.DeploymentQueued,
			IsWebhook:       true,
			ServerID:        &serverID,
			ApplicationName: h02StringPointer(application.Name),
			ServerName:      h02StringPointer(server.Name),
			GitType:         gitType,
			OnlyThisServer:  false,
		}
		if deploymentPath != "" {
			row.DeploymentURL = &deploymentPath
		}
		if destinationID != "" {
			row.DestinationID = &destinationID
		}
		if err := model.Create(ctx, &row); err != nil {
			return fmt.Errorf("queue the deployment of application %d: %w", application.ID, err)
		}

		if err := h02CancelSuperseded(ctx, &row, application); err != nil {
			return err
		}

		result = h02DeploymentResult{
			Status:         "queued",
			Message:        "Deployment queued.",
			DeploymentUUID: deploymentUUID,
		}

		return nil
	})
	if err != nil {
		return h02DeploymentResult{}, err
	}

	return result, nil
}

// h02CancelSuperseded cancels older webhook deployments of the same
// application, pull request, and server, as the PHP admission does when the
// application settings allow it.
func h02CancelSuperseded(ctx context.Context, current *models.ApplicationDeploymentQueue, application *models.Application) error {
	if application.Settings == nil {
		return nil
	}

	cancelBuilding := false
	switch {
	case application.Settings.IsAutoCancelBuildingDeploymentsEnabled:
		cancelBuilding = true
	case application.Settings.IsAutoCancelQueuedDeploymentsEnabled:
	default:
		return nil
	}

	serverID := int32(0)
	if current.ServerID != nil {
		serverID = *current.ServerID
	}

	query := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", current.ApplicationID).
		WhereEq("pull_request_id", current.PullRequestID).
		WhereEq("server_id", serverID).
		WhereEq("is_webhook", true).
		WhereEq("rollback", false).
		WhereEq("restart_only", false).
		WhereNe("id", current.ID).
		WhereNull("deploy_started_at")
	if cancelBuilding {
		query = query.WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)})
	} else {
		query = query.WhereEq("status", string(models.DeploymentQueued))
	}

	candidates, err := query.Get(ctx)
	if err != nil {
		return fmt.Errorf("list the superseded deployments of application %s: %w", current.ApplicationID, err)
	}

	now := time.Now().UTC()
	for _, candidate := range candidates {
		if _, err := model.Query[models.ApplicationDeploymentQueue]().
			WhereEq("id", candidate.ID).
			WhereEq("status", string(candidate.Status)).
			WhereNull("deploy_started_at").
			Update(ctx, db.Values{"status": models.DeploymentCancelledByUser, "finished_at": now}); err != nil {
			return fmt.Errorf("cancel superseded deployment %d: %w", candidate.ID, err)
		}
	}

	return nil
}

// h02FindPreview returns the live preview of one pull request.
func h02FindPreview(ctx context.Context, applicationID int64, pullRequestID int32) (*models.ApplicationPreview, error) {
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", applicationID).
		WhereEq("pull_request_id", pullRequestID).
		WhereNull("deleted_at").
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the preview of application %d: %w", applicationID, err)
	}

	return &preview, nil
}

// h02FindOrCreatePreview returns the preview of the merge request, creating it
// with its generated domain when it does not exist yet.
func h02FindOrCreatePreview(ctx context.Context, application *models.Application, pullRequestID int32, htmlURL *string, sameRepository bool) (*models.ApplicationPreview, error) {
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

	gitType := "gitlab"
	preview = &models.ApplicationPreview{
		ApplicationID:         application.ID,
		PullRequestID:         pullRequestID,
		GitType:               &gitType,
		IsSameRepository:      sameRepository,
		KeepsProductionValues: false,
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

// h02GeneratePreviewFQDN fills the preview domain from the application domain
// and the preview URL template, as generatedPreviewDomain does.
func h02GeneratePreviewFQDN(application *models.Application, preview *models.ApplicationPreview) {
	if application.FQDN == nil || strings.TrimSpace(*application.FQDN) == "" {
		return
	}

	source := strings.Split(*application.FQDN, ",")[0]
	parsed, err := url.Parse(strings.TrimSpace(source))
	if err != nil || parsed.Hostname() == "" {
		return
	}
	scheme := parsed.Scheme
	path := parsed.Path
	if path == "/" {
		path = ""
	}

	host := parsed.Hostname()
	generated := application.PreviewURLTemplate
	generated = strings.ReplaceAll(generated, "{{random}}", h02PublicID())
	generated = strings.ReplaceAll(generated, "{{domain}}", host)
	generated = strings.ReplaceAll(generated, "{{pr_id}}", strconv.Itoa(int(preview.PullRequestID)))
	if index := strings.Index(generated, "://"); index > 0 {
		lower := strings.ToLower(generated[:index])
		if lower == "http" || lower == "https" {
			scheme = lower
			generated = generated[index+3:]
		}
	}

	fqdn := scheme + "://" + generated + path
	preview.FQDN = &fqdn

	port := parsed.Port()
	if port == "" && application.DomainPortOverrides != nil {
		if value, ok := application.DomainPortOverrides.V[domains.WithoutPort(source)]; ok {
			port = strconv.Itoa(value)
		}
	}
	if port != "" {
		if number, err := strconv.Atoi(port); err == nil {
			overrides := map[string]int{domains.WithoutPort(fqdn): number}
			column := db.NewJSON(overrides)
			preview.DomainPortOverrides = &column
		}
	}
}

// h02CleanupPreview cancels the active deployments of a closed preview. The
// PHP action also kills the preview containers and dispatches DeleteResourceJob;
// neither job exists in Go yet.
func h02CleanupPreview(ctx context.Context, application *models.Application, pullRequestID int32) error {
	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(application.ID)).
		WhereEq("pull_request_id", pullRequestID).
		WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)}).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the deployments of preview %d: %w", pullRequestID, err)
	}

	for i := range deployments {
		if err := deployments[i].SetStatus(ctx, models.DeploymentCancelledByUser); err != nil {
			return fmt.Errorf("cancel deployment %s: %w", deployments[i].DeploymentUUID, err)
		}
	}

	return nil
}

// h02RecordWebhook marks a source or application as having delivered a webhook,
// for the server transfer finish checklist.
func h02RecordWebhook(ctx context.Context, kind, uuid string) {
	if uuid == "" {
		return
	}
	timestamp := time.Now().UTC().Format(time.RFC3339)
	if err := cache.Put(ctx, "transfer-finish:webhook:"+kind+":"+uuid, timestamp, 60*24*time.Hour); err != nil {
		return
	}
}

// h02RecordManualFailure counts one distinct failed manual webhook attempt.
func h02RecordManualFailure(ctx context.Context, failureKey, attempt string) {
	seenKey := failureKey + ":seen"
	seen, _, err := cache.Get[[]string](ctx, seenKey)
	if err != nil {
		seen = nil
	}

	mac := hmac.New(sha256.New, []byte(config.From(ctx).App.Key))
	mac.Write([]byte("manual-webhook-failure:" + attempt))
	marker := hex.EncodeToString(mac.Sum(nil))

	for _, existing := range seen {
		if existing == marker {
			return
		}
	}

	limit := rate.PerMinute(h02ManualWebhookMaxFailures)
	if err := rate.Hit(ctx, failureKey, limit); err != nil {
		return
	}
	if len(seen) < h02ManualWebhookMaxFailures {
		seen = append(seen, marker)
		if err := cache.Put(ctx, seenKey, seen, h02ManualWebhookFailureWindow); err != nil {
			return
		}
	}
}

// h02ManualFailureLocked reports whether an application has too many failed
// guesses in the current window.
func h02ManualFailureLocked(ctx context.Context, failureKey string) (time.Duration, bool) {
	_, err := rate.Check(ctx, failureKey, rate.PerMinute(h02ManualWebhookMaxFailures))
	if err == nil {
		return 0, false
	}
	var tooMany *rate.TooManyAttemptsError
	if errors.As(err, &tooMany) {
		return tooMany.RetryAfter, true
	}

	return 0, false
}

// h02ManualSecretEqual compares a stored secret and a delivered token in
// constant time.
func h02ManualSecretEqual(secret, token string) bool {
	return subtle.ConstantTimeCompare([]byte(secret), []byte(token)) == 1
}

// h02ValidateGitRef rejects a reference that git could read as a flag.
func h02ValidateGitRef(reference string) error {
	if reference == "" || reference == "HEAD" {
		return nil
	}
	if strings.HasPrefix(reference, "-") {
		return fmt.Errorf("invalid deployment commit: must not start with a hyphen")
	}
	for index, character := range reference {
		allowed := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '.' || character == '_' ||
			character == '-' || character == '/'
		first := (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9')
		if index == 0 && !first {
			return fmt.Errorf("invalid deployment commit: contains disallowed characters")
		}
		if !allowed {
			return fmt.Errorf("invalid deployment commit: contains disallowed characters")
		}
	}

	return nil
}

// h02StringPointer returns a pointer to value.
func h02StringPointer(value string) *string {
	return &value
}

// h02PublicID is the 24-character lowercase id that a uuid column holds.
func h02PublicID() string {
	return strings.ToLower(str.Random(24))
}
