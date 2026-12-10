package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/git"
	"app/models"
)

// H-01: SyncGithubDeploymentJob mirrors the status of a Coolify deployment to a
// GitHub Deployment, so GitHub shows the branch or pull request as deployed.

// SyncGithubDeployment is App\Jobs\SyncGithubDeploymentJob.
type SyncGithubDeployment struct {
	DeploymentQueueID int64 `json:"deployment_queue_id"`
	Deactivate        bool  `json:"deactivate"`
}

// H01GithubDeploymentTimeout bounds one request to GitHub, so a slow GitHub
// does not hold a queue worker.
const H01GithubDeploymentTimeout = 10 * time.Second

// JobOptions matches the PHP job: three API errors, a ten second wait before
// each retry, and a per-deployment lock window.
func (SyncGithubDeployment) JobOptions() queue.Options {
	return queue.Options{
		Queue:     "go-default",
		MaxErrors: 3,
		Backoff:   []time.Duration{10 * time.Second},
		Timeout:   100 * time.Second,
		RetryFor:  180 * time.Second,
	}
}

// Handle sends the current state of the deployment to GitHub.
func (j SyncGithubDeployment) Handle(ctx context.Context) error {
	deployment, err := model.Find[models.ApplicationDeploymentQueue](ctx, j.DeploymentQueueID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load deployment %d: %w", j.DeploymentQueueID, err)
	}

	applicationID, err := strconv.ParseInt(deployment.ApplicationID, 10, 64)
	if err != nil {
		return fmt.Errorf("read the application id of deployment %d: %w", deployment.ID, err)
	}
	application, err := model.Find[models.Application](ctx, applicationID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load application %d: %w", applicationID, err)
	}
	if !application.IsGithubAppSource() {
		return nil
	}
	source, err := model.Find[models.GithubApp](ctx, *application.SourceID)
	if err != nil {
		if db.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("load the GitHub App of application %d: %w", application.ID, err)
	}
	if !source.CanSyncDeployments() {
		return nil
	}

	// Inactive is the end state: a closed pull request must not show as
	// deployed again.
	if deployment.GithubDeploymentState != nil && *deployment.GithubDeploymentState == "inactive" {
		return nil
	}

	state := ""
	if j.Deactivate {
		state = "inactive"
	} else {
		state = h01GithubState(deployment.Status)
	}
	if state == "" || (deployment.GithubDeploymentState != nil && *deployment.GithubDeploymentState == state) {
		return nil
	}

	repository := e07RepositorySlug(application.GitRepository)
	if repository == "" {
		return nil
	}
	client := git.NewClient()
	key := h01JobGithubKey(ctx, &source)
	now := time.Now()

	githubDeploymentID := int64(0)
	if deployment.GithubDeploymentID != nil {
		githubDeploymentID = *deployment.GithubDeploymentID
	} else {
		if state == "inactive" {
			// Keep the marker, so a late sync does not create a GitHub
			// Deployment.
			return h01StoreGithubDeployment(ctx, deployment.ID, map[string]any{"github_deployment_state": "inactive"}, nil)
		}
		// The deployment ended before GitHub knew about it.
		if state == "error" || (state == "failure" && deployment.HorizonJobWorker == nil) {
			return nil
		}
		id, err := h01CreateGithubDeployment(ctx, client, &deployment, &application, &source, key, repository, now)
		if err != nil {
			return err
		}
		if err := h01StoreGithubDeployment(ctx, deployment.ID, nil, &id); err != nil {
			return err
		}
		githubDeploymentID = id
	}

	data := map[string]any{
		"state":       state,
		"description": h01GithubDescription(state),
		"log_url":     h01GithubLogURL(ctx, &deployment, &application),
	}
	if state == "success" {
		if environmentURL := h01GithubEnvironmentURL(ctx, &deployment, &application); environmentURL != nil {
			data["environment_url"] = *environmentURL
		}
	}
	endpoint := fmt.Sprintf("/repos/%s/deployments/%d/statuses", repository, githubDeploymentID)
	if _, err := git.GithubAPI(ctx, client, &source, key, endpoint, "post", data, true, now, H01GithubDeploymentTimeout); err != nil {
		return fmt.Errorf("send the state %q of deployment %s to GitHub: %w", state, deployment.DeploymentUUID, err)
	}

	return h01StoreGithubDeployment(ctx, deployment.ID, map[string]any{"github_deployment_state": state}, nil)
}

// h01StoreGithubDeployment writes the GitHub columns of a deployment row.
func h01StoreGithubDeployment(ctx context.Context, deploymentID int64, values map[string]any, githubDeploymentID *int64) error {
	// The row always has a real id: deployments are never seeded at id 0.
	write := db.Values{}
	for key, value := range values {
		write[key] = value
	}
	if githubDeploymentID != nil {
		write["github_deployment_id"] = *githubDeploymentID
	}
	if len(write) == 0 {
		return nil
	}
	if _, err := model.Query[models.ApplicationDeploymentQueue]().WhereEq("id", deploymentID).Update(ctx, write); err != nil {
		return fmt.Errorf("store the GitHub state of deployment %d: %w", deploymentID, err)
	}

	return nil
}

// h01CreateGithubDeployment creates the GitHub Deployment of a deployment row.
func h01CreateGithubDeployment(ctx context.Context, client *git.Client, deployment *models.ApplicationDeploymentQueue, application *models.Application, source *models.GithubApp, key *models.PrivateKey, repository string, now time.Time) (int64, error) {
	isPreview := deployment.PullRequestID != 0
	environment := application.Name
	description := "Coolify deployment"
	if isPreview {
		environment = fmt.Sprintf("%s (preview)", application.Name)
		description = fmt.Sprintf("Coolify preview for PR #%d", deployment.PullRequestID)
	}

	reference, err := h01GithubRef(ctx, client, deployment, application, source, key, repository, now)
	if err != nil {
		return 0, err
	}

	data := map[string]any{
		"ref":                    reference,
		"environment":            h01LimitText(environment, 255),
		"description":            h01LimitText(description, 140),
		"auto_merge":             false,
		"required_contexts":      []any{},
		"transient_environment":  isPreview,
		"production_environment": !isPreview,
	}
	result, err := git.GithubAPI(ctx, client, source, key, fmt.Sprintf("/repos/%s/deployments", repository), "post", data, true, now, H01GithubDeploymentTimeout)
	if err != nil {
		return 0, fmt.Errorf("create the GitHub deployment of %s: %w", deployment.DeploymentUUID, err)
	}
	id, ok := h01GithubInt(h01ValuePath(result.Data, "id"))
	if !ok {
		return 0, fmt.Errorf("GitHub returned no deployment id for %s", deployment.DeploymentUUID)
	}

	return id, nil
}

// h01GithubRef picks the ref of a GitHub Deployment. GitHub links a deployment
// to a pull request only when its ref is the head branch, so a fork preview
// uses the head commit, and a branch is used only while it points at the
// deployed commit.
func h01GithubRef(ctx context.Context, client *git.Client, deployment *models.ApplicationDeploymentQueue, application *models.Application, source *models.GithubApp, key *models.PrivateKey, repository string, now time.Time) (string, error) {
	commit := ""
	if deployment.Commit != "" && deployment.Commit != "HEAD" {
		commit = deployment.Commit
	}

	if deployment.PullRequestID == 0 {
		if commit != "" {
			return commit, nil
		}

		return application.GitBranch, nil
	}

	result, err := git.GithubAPI(ctx, client, source, key, fmt.Sprintf("/repos/%s/pulls/%d", repository, deployment.PullRequestID), "get", nil, true, now, H01GithubDeploymentTimeout)
	if err != nil {
		return "", fmt.Errorf("read pull request %d of %s: %w", deployment.PullRequestID, repository, err)
	}

	headRepository := h01GithubString(result.Data, "head", "repo", "full_name")
	baseRepository := h01GithubString(result.Data, "base", "repo", "full_name")
	if baseRepository == "" {
		baseRepository = repository
	}
	headBranch := h01GithubString(result.Data, "head", "ref")
	headCommit := h01GithubString(result.Data, "head", "sha")
	isDeployedCommit := commit == "" || strings.EqualFold(commit, headCommit)
	if headBranch != "" && strings.EqualFold(headRepository, baseRepository) && isDeployedCommit {
		return headBranch, nil
	}
	if commit != "" {
		return commit, nil
	}

	return headCommit, nil
}

// h01GithubState maps a Coolify status onto the GitHub Deployment states.
func h01GithubState(status models.ApplicationDeploymentStatus) string {
	switch status {
	case models.DeploymentInProgress:
		return "in_progress"
	case models.DeploymentFinished:
		return "success"
	case models.DeploymentFailed:
		return "failure"
	case models.DeploymentCancelledByUser:
		return "error"
	}

	return ""
}

// h01GithubDescription is the text GitHub shows beside the state.
func h01GithubDescription(state string) string {
	switch state {
	case "in_progress":
		return "Deploying with Coolify."
	case "success":
		return "Deployed with Coolify."
	case "failure":
		return "The Coolify deployment failed."
	case "error":
		return "The Coolify deployment was cancelled."
	}

	return "The pull request was closed."
}

// h01GithubLogURL is the Coolify deployment page.
func h01GithubLogURL(ctx context.Context, deployment *models.ApplicationDeploymentQueue, application *models.Application) string {
	base := strings.TrimRight(config.From(ctx).App.URL, "/")
	projectUUID := ""
	environmentUUID := ""
	if application.Environment != nil {
		environmentUUID = application.Environment.UUID
		if application.Environment.Project != nil {
			projectUUID = application.Environment.Project.UUID
		}
	}

	return base + "/project/" + projectUUID + "/environment/" + environmentUUID +
		"/application/" + application.UUID + "/deployment/" + deployment.DeploymentUUID
}

// h01GithubEnvironmentURL is the public URL of a successful deployment.
func h01GithubEnvironmentURL(ctx context.Context, deployment *models.ApplicationDeploymentQueue, application *models.Application) *string {
	var domains string
	if deployment.PullRequestID != 0 {
		preview, err := model.Query[models.ApplicationPreview]().
			WhereEq("application_id", application.ID).
			WhereEq("pull_request_id", deployment.PullRequestID).
			First(ctx)
		if err != nil {
			return nil
		}
		if application.BuildPack == models.BuildPackDockerCompose {
			domains = h01FirstComposeDomain(preview.DockerComposeDomains)
		} else if preview.FQDN != nil {
			domains = *preview.FQDN
		}
	} else if application.BuildPack == models.BuildPackDockerCompose {
		domains = h01FirstComposeDomain(application.DockerComposeDomains)
	} else {
		domains = strings.Join(h01PublicURLs(application), ",")
	}

	first := strings.TrimSpace(strings.Split(domains, ",")[0])
	if strings.HasPrefix(first, "http://") || strings.HasPrefix(first, "https://") {
		return &first
	}

	return nil
}

// h01FirstComposeDomain is the first `domain` of the compose domains JSON.
func h01FirstComposeDomain(domains *string) string {
	if domains == nil || *domains == "" {
		return ""
	}
	var entries map[string]struct {
		Domain string `json:"domain"`
	}
	if err := json.Unmarshal([]byte(*domains), &entries); err != nil {
		return ""
	}
	for _, entry := range entries {
		if domain := strings.TrimSpace(entry.Domain); domain != "" {
			return domain
		}
	}

	return ""
}

// h01PublicURLs is the PHP publicUrls(): the stored domains without the empty
// ones.
func h01PublicURLs(application *models.Application) []string {
	if application.FQDN == nil {
		return nil
	}
	var urls []string
	for _, domain := range strings.Split(*application.FQDN, ",") {
		if domain = strings.TrimSpace(domain); domain != "" {
			urls = append(urls, domain)
		}
	}

	return urls
}

// h01LimitText cuts text to limit characters.
func h01LimitText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}

	return string(runes[:limit])
}

// h01GithubString reads a string at a key path of a decoded JSON value.
func h01GithubString(value any, path ...string) string {
	text, _ := h01ValuePath(value, path...).(string)

	return text
}

// h01GithubInt reads an integer at a decoded JSON value, also when it arrives
// as a float.
func h01GithubInt(value any) (int64, bool) {
	switch number := value.(type) {
	case float64:
		return int64(number), float64(int64(number)) == number
	case int64:
		return number, true
	case json.Number:
		parsed, err := number.Int64()

		return parsed, err == nil
	}

	return 0, false
}

// H01DispatchGithubDeploymentSync queues the status sync of a deployment when
// it belongs to a GitHub App that can write deployments.
func H01DispatchGithubDeploymentSync(ctx context.Context, deployment *models.ApplicationDeploymentQueue) error {
	if deployment.ParentDeploymentUUID != nil && *deployment.ParentDeploymentUUID != "" {
		// Deployments to additional servers are part of the main deployment.
		return nil
	}
	applicationID, err := strconv.ParseInt(deployment.ApplicationID, 10, 64)
	if err != nil {
		return nil
	}
	application, err := model.Find[models.Application](ctx, applicationID)
	if err != nil || !application.IsGithubAppSource() {
		return nil
	}
	source, err := model.Find[models.GithubApp](ctx, *application.SourceID)
	if err != nil || !source.CanSyncDeployments() {
		return nil
	}
	if _, err := queue.Dispatch(ctx, SyncGithubDeployment{DeploymentQueueID: deployment.ID}); err != nil {
		return fmt.Errorf("queue the GitHub sync of deployment %d: %w", deployment.ID, err)
	}

	return nil
}

// H01DeactivatePullRequestDeployments marks the GitHub Deployments of a closed
// pull request as inactive, also the ones GitHub does not know yet, so a late
// sync cannot create one.
func H01DeactivatePullRequestDeployments(ctx context.Context, application *models.Application, pullRequestID int32) error {
	deployments, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("application_id", fmt.Sprint(application.ID)).
		WhereEq("pull_request_id", pullRequestID).
		WhereGroup(func(query *model.Builder[models.ApplicationDeploymentQueue]) *model.Builder[models.ApplicationDeploymentQueue] {
			return query.WhereNull("github_deployment_state").OrWhere("github_deployment_state", "!=", "inactive")
		}).
		Get(ctx)
	if err != nil {
		return fmt.Errorf("list the deployments of pull request %d: %w", pullRequestID, err)
	}
	for index := range deployments {
		if _, err := queue.Dispatch(ctx, SyncGithubDeployment{DeploymentQueueID: deployments[index].ID, Deactivate: true}); err != nil {
			return fmt.Errorf("queue the deactivation of deployment %d: %w", deployments[index].ID, err)
		}
	}

	return nil
}
