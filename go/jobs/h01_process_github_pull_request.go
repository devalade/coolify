package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/str"

	"app/internal/deploy"
	"app/internal/domains"
	"app/internal/git"
	"app/models"
)

// H-01: the pull request webhook job of a GitHub App.

// ProcessGithubPullRequestWebhook is
// App\Jobs\ProcessGithubPullRequestWebhook: it turns a pull_request delivery
// into a preview deployment, or cleans the preview up when the pull request
// closes.
type ProcessGithubPullRequestWebhook struct {
	ApplicationID      int64       `json:"application_id"`
	GithubAppID        *int64      `json:"github_app_id"`
	Action             string      `json:"action"`
	PullRequestID      int32       `json:"pull_request_id"`
	PullRequestHTMLURL string      `json:"pull_request_html_url"`
	PullRequestTitle   *string     `json:"pull_request_title"`
	BeforeSHA          *string     `json:"before_sha"`
	AfterSHA           *string     `json:"after_sha"`
	CommitSHA          string      `json:"commit_sha"`
	FullName           string      `json:"full_name"`
	IsForkPullRequest  bool        `json:"is_fork_pull_request"`
	Client             *git.Client `json:"-"`
}

// JobOptions matches the PHP job: three tries with growing waits.
func (ProcessGithubPullRequestWebhook) JobOptions() queue.Options {
	return queue.Options{
		Queue:   "go-high",
		Tries:   3,
		Timeout: 60 * time.Second,
		Backoff: []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second},
	}
}

// Handle runs the delivery. A missing application ends the job quietly, as the
// PHP job returns without work.
func (j ProcessGithubPullRequestWebhook) Handle(ctx context.Context) error {
	application, err := model.Query[models.Application]().
		With("settings").
		With("environment.project").
		Find(ctx, j.ApplicationID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load application %d of the pull request webhook: %w", j.ApplicationID, err)
	}

	var source *models.GithubApp
	if j.GithubAppID != nil {
		found, err := model.Find[models.GithubApp](ctx, *j.GithubAppID)
		if err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("load GitHub App %d of the pull request webhook: %w", *j.GithubAppID, err)
		}
		if err == nil {
			source = &found
		}
	}

	switch j.Action {
	case "closed", "close":
		return j.handleClosed(ctx, &application)
	case "opened", "synchronize", "reopened":
		return j.handleOpen(ctx, &application, source)
	}

	return nil
}

// handleClosed cleans up the preview of a closed pull request.
func (j ProcessGithubPullRequestWebhook) handleClosed(ctx context.Context, application *models.Application) error {
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereEq("pull_request_id", j.PullRequestID).
		First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load the preview of application %d: %w", application.ID, err)
	}

	// The comment update is best effort: the preview is cleaned up either way.
	if err := queue.DispatchSync(ctx, ApplicationPullRequestUpdate{
		ApplicationID: application.ID,
		PreviewID:     preview.ID,
		Status:        "closed",
	}); err != nil {
		slog.WarnContext(ctx, "could not update the preview comment of a closed pull request", "preview_id", preview.ID, "error", err)
	}

	return j.cleanupPreview(ctx, application, &preview)
}

// cleanupPreview ports CleanupPreviewDeployment: the GitHub Deployments of the
// pull request are deactivated, its active deployments are cancelled, and the
// preview is deleted.
func (j ProcessGithubPullRequestWebhook) cleanupPreview(ctx context.Context, application *models.Application, preview *models.ApplicationPreview) error {
	if err := H01DeactivatePullRequestDeployments(ctx, application, j.PullRequestID); err != nil {
		slog.WarnContext(ctx, "could not deactivate the GitHub deployments of a closed pull request", "application_id", application.ID, "error", err)
	}

	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(application.ID)).
		WhereEq("pull_request_id", j.PullRequestID).
		WhereIn("status", []string{string(models.DeploymentQueued), string(models.DeploymentInProgress)}).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the deployments of preview %d: %w", j.PullRequestID, err)
	}
	for index := range deployments {
		if err := deployments[index].SetStatus(ctx, models.DeploymentCancelledByUser); err != nil {
			return fmt.Errorf("cancel deployment %s: %w", deployments[index].DeploymentUUID, err)
		}
	}

	if _, err := queue.Dispatch(ctx, DeleteResource{Kind: "application-preview", ID: preview.ID}); err != nil {
		return fmt.Errorf("queue the deletion of preview %d: %w", preview.ID, err)
	}

	return nil
}

// handleOpen queues the preview deployment of an open pull request.
func (j ProcessGithubPullRequestWebhook) handleOpen(ctx context.Context, application *models.Application, source *models.GithubApp) error {
	if !application.IsPRDeployable() {
		return nil
	}

	owner, repository, _ := strings.Cut(j.FullName, "/")
	client := j.githubClient()
	key := h01JobGithubKey(ctx, source)

	var headMessage *string
	if message, known := git.GithubCommitMessage(ctx, client, source, key, owner, repository, j.CommitSHA, date.Now(ctx)); known {
		headMessage = &message
	}

	if h01JobShouldSkipDeployAny([]*string{j.PullRequestTitle, headMessage}) {
		return j.recordSkippedDeployment(ctx, application, "Skipped the preview deployment: the pull request title or the head commit message contains a skip marker ([skip ci] or [skip cd]).")
	}

	// Fork PRs carry untrusted code, so they deploy only when public previews
	// are on.
	if j.IsForkPullRequest && !(application.Settings != nil && application.Settings.IsPrDeploymentsPublicEnabled) {
		return j.recordSkippedDeployment(ctx, application, "Skipped the preview deployment: the pull request comes from a fork and public PR deployments are disabled.")
	}

	var changedFiles []string
	known := true
	switch {
	case j.Action == "synchronize" && j.BeforeSHA != nil && j.AfterSHA != nil:
		changedFiles, known = git.GithubCommitRangeFiles(ctx, client, source, key, owner, repository, *j.BeforeSHA, *j.AfterSHA, date.Now(ctx))
	case j.Action == "opened" || j.Action == "reopened":
		changedFiles, known = git.GithubPullRequestFiles(ctx, client, source, key, owner, repository, int(j.PullRequestID), date.Now(ctx))
	}

	if application.WatchPaths != nil && strings.TrimSpace(*application.WatchPaths) != "" {
		if !known {
			slog.WarnContext(ctx, "could not get the full list of changed files from GitHub; deploying the pull request preview without the watch paths check", "application_uuid", application.UUID, "pull_request_id", j.PullRequestID)
		} else if !application.IsWatchPathsTriggered(changedFiles) {
			return j.recordSkippedDeployment(ctx, application, "Skipped the preview deployment: no changed file matches the watch paths.",
				"Watch paths: "+h01JobWatchPaths(application),
				fmt.Sprintf("Changed files (%d): %s", len(changedFiles), h01JobChangedFiles(changedFiles)))
		}
	}

	preview, err := h01JobFindOrCreatePreview(ctx, application, j)
	if err != nil {
		return err
	}
	if err := preview.RecordSameRepository(ctx, !j.IsForkPullRequest); err != nil {
		return err
	}

	server, err := application.DestinationServer(ctx)
	if err != nil {
		return fmt.Errorf("load the destination server of application %d: %w", application.ID, err)
	}
	if server == nil {
		return fmt.Errorf("application %d has no destination server", application.ID)
	}

	gitType := "github"
	result, err := deploy.H01QueueDeployment(ctx, application, server, h01JobPublicID(), j.PullRequestID, &j.CommitSHA, &gitType)
	if err != nil {
		return fmt.Errorf("queue the preview deployment of application %d: %w", application.ID, err)
	}
	if result.Status == "queue_full" {
		slog.WarnContext(ctx, "the deployment queue is full; the preview deployment stays unqueued", "application_id", application.ID, "server_id", server.ID)
	}
	if result.Started {
		if err := E01BQueueDeploymentJob(ctx, result.DeploymentQueueID); err != nil {
			return err
		}
	}

	return nil
}

// githubClient is the provider client; nil makes a real one.
func (j ProcessGithubPullRequestWebhook) githubClient() *git.Client {
	if j.Client != nil {
		return j.Client
	}

	return git.NewClient()
}

// recordSkippedDeployment stores the reason in a skipped deployment row, so the
// deployment list shows why nothing was deployed.
func (j ProcessGithubPullRequestWebhook) recordSkippedDeployment(ctx context.Context, application *models.Application, reason string, details ...string) error {
	server, err := application.DestinationServer(ctx)
	if err != nil {
		return fmt.Errorf("load the destination server of application %d: %w", application.ID, err)
	}

	deploymentUUID := h01JobPublicID()
	gitType := "github"
	row := models.ApplicationDeploymentQueue{
		ApplicationID:   fmt.Sprint(application.ID),
		ApplicationName: &application.Name,
		DeploymentUUID:  deploymentUUID,
		PullRequestID:   j.PullRequestID,
		Commit:          j.CommitSHA,
		CommitMessage:   &reason,
		Status:          models.DeploymentSkipped,
		IsWebhook:       true,
		GitType:         &gitType,
	}
	if server != nil {
		serverID := int32(server.ID)
		row.ServerID = &serverID
		row.ServerName = &server.Name
	}
	if application.DestinationID != nil {
		destinationID := fmt.Sprint(*application.DestinationID)
		row.DestinationID = &destinationID
	}
	if application.Environment != nil && application.Environment.Project != nil {
		path := "/project/" + application.Environment.Project.UUID +
			"/environment/" + application.Environment.UUID +
			"/application/" + application.UUID +
			"/deployment/" + deploymentUUID
		row.DeploymentURL = &path
	}
	logs := []map[string]any{}
	for _, line := range append([]string{reason}, details...) {
		logs = append(logs, map[string]any{
			"command":   nil,
			"output":    strings.TrimSpace(line),
			"type":      "stdout",
			"timestamp": date.Now(ctx).UTC().Format(time.RFC3339),
			"hidden":    false,
			"batch":     1,
		})
	}
	if encoded, err := json.Marshal(logs); err == nil {
		text := string(encoded)
		row.Logs = &text
	}

	if err := model.Create(ctx, &row); err != nil {
		return fmt.Errorf("record the skipped preview deployment of application %d: %w", application.ID, err)
	}

	return nil
}

// h01JobFindOrCreatePreview returns the preview of the delivery, creating it
// with its generated domain when it does not exist yet.
func h01JobFindOrCreatePreview(ctx context.Context, application *models.Application, j ProcessGithubPullRequestWebhook) (*models.ApplicationPreview, error) {
	preview, err := model.Query[models.ApplicationPreview]().
		WhereEq("application_id", application.ID).
		WhereEq("pull_request_id", j.PullRequestID).
		First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("load the preview of application %d: %w", application.ID, err)
	}
	if err == nil {
		return &preview, nil
	}

	gitType := "github"
	created := &models.ApplicationPreview{
		ApplicationID:         application.ID,
		PullRequestID:         j.PullRequestID,
		PullRequestHtmlURL:    j.PullRequestHTMLURL,
		GitType:               &gitType,
		KeepsProductionValues: false,
	}
	if application.BuildPack == models.BuildPackDockerCompose {
		created.DockerComposeDomains = application.DockerComposeDomains
	} else {
		h01JobGeneratePreviewFQDN(application, created)
	}
	if err := model.Create(ctx, created); err != nil {
		return nil, fmt.Errorf("create the preview of application %d: %w", application.ID, err)
	}

	return created, nil
}

// h01JobGeneratePreviewFQDN fills the preview domain from the application
// domain and the preview URL template.
func h01JobGeneratePreviewFQDN(application *models.Application, preview *models.ApplicationPreview) {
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
	generated = strings.ReplaceAll(generated, "{{random}}", h01JobPublicID())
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

// h01JobGithubKey loads the private key of the App.
func h01JobGithubKey(ctx context.Context, source *models.GithubApp) *models.PrivateKey {
	if source == nil || source.PrivateKeyID == nil {
		return nil
	}
	key, err := model.Find[models.PrivateKey](ctx, *source.PrivateKeyID)
	if err != nil {
		return nil
	}

	return &key
}

// h01JobShouldSkipDeployAny reports whether any message names a skip marker.
func h01JobShouldSkipDeployAny(messages []*string) bool {
	for _, message := range messages {
		if message == nil || strings.TrimSpace(*message) == "" {
			continue
		}
		lower := strings.ToLower(*message)
		if strings.Contains(lower, "[skip cd]") || strings.Contains(lower, "[skip ci]") {
			return true
		}
	}

	return false
}

// h01JobWatchPaths is the watch path list as the skip details show it.
func h01JobWatchPaths(application *models.Application) string {
	if application.WatchPaths == nil {
		return ""
	}
	paths := []string{}
	for _, path := range strings.Split(*application.WatchPaths, "\n") {
		if trimmed := strings.TrimSpace(path); trimmed != "" {
			paths = append(paths, trimmed)
		}
	}

	return strings.Join(paths, ", ")
}

// h01JobChangedFiles lists at most fifty changed files for the skip details.
func h01JobChangedFiles(files []string) string {
	const limit = 50
	if len(files) <= limit {
		return strings.Join(files, ", ")
	}

	return strings.Join(files[:limit], ", ") + ", ..."
}

// h01JobPublicID is the 24-character lowercase id that a uuid column holds.
func h01JobPublicID() string {
	return strings.ToLower(str.Random(24))
}
