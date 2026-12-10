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

	"app/internal/deploy"
	"app/internal/domains"
	"app/jobs"
	"app/models"
)

const (
	h02GitlabAppType = `App\Models\GitlabApp`

	h02ManualWebhookMaxFailures    = 30
	h02ManualWebhookFailureWindow  = time.Minute
	h02ManualWebhookUnthrottledMin = 32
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

// h02QueueDeployment admits one webhook deployment through the shared helper of
// H-01, so the GitHub, GitLab, Bitbucket, and Gitea webhooks use one admission.
func h02QueueDeployment(ctx context.Context, application *models.Application, server *models.Server, deploymentUUID string, pullRequestID int32, commit *string, gitType *string) (h02DeploymentResult, error) {
	result, err := deploy.H01QueueDeployment(ctx, application, server, deploymentUUID, pullRequestID, commit, gitType)
	if err != nil {
		return h02DeploymentResult{}, err
	}
	if result.Started {
		if err := jobs.E01BQueueDeploymentJob(ctx, result.DeploymentQueueID); err != nil {
			return h02DeploymentResult{}, err
		}
	}

	return h02DeploymentResult{
		Status:         result.Status,
		Message:        result.Message,
		DeploymentUUID: result.DeploymentUUID,
	}, nil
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

// h02StringPointer returns a pointer to value.
func h02StringPointer(value string) *string {
	return &value
}

// h02PublicID is the 24-character lowercase id that a uuid column holds.
func h02PublicID() string {
	return strings.ToLower(str.Random(24))
}
