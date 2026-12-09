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

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/git"
	"app/models"
)

// E-07: the preview status comment on a pull request.

// e07GithubCaller calls the GitHub REST API. It is a field of the job so a
// test can answer without a real App installation; nil uses the provider
// helpers of P-13.
type e07GithubCaller func(ctx context.Context, app *models.GithubApp, key *models.PrivateKey, endpoint, method string, data map[string]any, throwError bool) (*git.GithubResult, error)

// ApplicationPullRequestUpdate is App\Jobs\ApplicationPullRequestUpdateJob: it
// keeps one status comment on the pull request of a preview deployment.
type ApplicationPullRequestUpdate struct {
	ApplicationID  int64
	PreviewID      int64
	Status         string
	DeploymentUUID string
	Caller         e07GithubCaller `json:"-"`
}

// JobOptions matches the PHP job: the high queue.
func (ApplicationPullRequestUpdate) JobOptions() queue.Options {
	return queue.Options{Queue: "go-high", Tries: 3, Timeout: 60 * time.Second}
}

func (j ApplicationPullRequestUpdate) caller() e07GithubCaller {
	if j.Caller != nil {
		return j.Caller
	}

	return func(ctx context.Context, app *models.GithubApp, key *models.PrivateKey, endpoint, method string, data map[string]any, throwError bool) (*git.GithubResult, error) {
		client := git.NewClient()

		return git.GithubAPI(ctx, client, app, key, endpoint, method, data, throwError, time.Now(), 30*time.Second)
	}
}

// Handle writes, updates, or deletes the comment. Like the PHP job, a provider
// failure only logs: the deployment itself already has its status.
func (j ApplicationPullRequestUpdate) Handle(ctx context.Context) error {
	application, err := model.Query[models.Application]().With("environment.project").Find(ctx, j.ApplicationID)
	if err != nil {
		return fmt.Errorf("load application %d for its preview comment: %w", j.ApplicationID, err)
	}
	public, err := application.IsPublicRepository(ctx)
	if err != nil {
		return err
	}
	if public || !application.IsGithubAppSource() {
		return nil
	}
	app, key, err := e07GithubSource(ctx, &application)
	if err != nil {
		return err
	}
	preview, err := model.Find[models.ApplicationPreview](ctx, j.PreviewID)
	if err != nil {
		return fmt.Errorf("load preview %d for its comment: %w", j.PreviewID, err)
	}
	slug := e07RepositorySlug(application.GitRepository)
	if slug == "" {
		return nil
	}
	call := j.caller()

	commentID := ""
	if preview.PullRequestIssueCommentID != nil {
		commentID = *preview.PullRequestIssueCommentID
	}
	if j.Status == "closed" {
		if commentID == "" {
			return nil
		}
		endpoint := fmt.Sprintf("/repos/%s/issues/comments/%s", slug, commentID)
		if _, err := call(ctx, app, key, endpoint, "delete", nil, false); err != nil {
			slog.WarnContext(ctx, "could not delete the preview comment", "preview_id", preview.ID, "error", err)
		}

		return nil
	}

	buildLogsURL, applicationLogsURL := e07CommentURLs(ctx, &application, j.DeploymentUUID)
	body := e07CommentBody(e07Comment{
		Status:             j.Status,
		ServiceName:        application.Name,
		BuildLogsURL:       buildLogsURL,
		ApplicationLogsURL: applicationLogsURL,
		PreviewLinks:       e07PreviewLinks(&application, &preview),
		ImageScanLine:      e07ImageScanLine(ctx, application.ID, j.DeploymentUUID, buildLogsURL),
		Now:                date.Now(ctx),
	})

	if commentID != "" {
		endpoint := fmt.Sprintf("/repos/%s/issues/comments/%s", slug, commentID)
		result, err := call(ctx, app, key, endpoint, "patch", map[string]any{"body": body}, false)
		if err != nil {
			slog.WarnContext(ctx, "could not update the preview comment", "preview_id", preview.ID, "error", err)

			return nil
		}
		if message := e07ResultMessage(result); message == "Not Found" {
			return j.createComment(ctx, call, app, key, slug, &preview, body)
		}

		return nil
	}

	return j.createComment(ctx, call, app, key, slug, &preview, body)
}

func (j ApplicationPullRequestUpdate) createComment(ctx context.Context, call e07GithubCaller, app *models.GithubApp, key *models.PrivateKey, slug string, preview *models.ApplicationPreview, body string) error {
	endpoint := fmt.Sprintf("/repos/%s/issues/%d/comments", slug, preview.PullRequestID)
	result, err := call(ctx, app, key, endpoint, "post", map[string]any{"body": body}, true)
	if err != nil {
		slog.WarnContext(ctx, "could not create the preview comment", "preview_id", preview.ID, "error", err)

		return nil
	}
	id, ok := e07ResultID(result)
	if !ok {
		return nil
	}
	if _, err := db.Table("application_previews").WhereEq("id", preview.ID).Update(ctx, db.Values{"pull_request_issue_comment_id": id}); err != nil {
		return fmt.Errorf("store the comment id of preview %d: %w", preview.ID, err)
	}

	return nil
}

// e07GithubSource loads the GitHub App and its private key of an application.
func e07GithubSource(ctx context.Context, application *models.Application) (*models.GithubApp, *models.PrivateKey, error) {
	if application.SourceID == nil {
		return nil, nil, fmt.Errorf("application %d has no GitHub source", application.ID)
	}
	app, err := model.Find[models.GithubApp](ctx, *application.SourceID)
	if err != nil {
		return nil, nil, fmt.Errorf("load the GitHub App %d: %w", *application.SourceID, err)
	}
	if app.PrivateKeyID == nil {
		return &app, nil, nil
	}
	key, err := model.Find[models.PrivateKey](ctx, *app.PrivateKeyID)
	if err != nil {
		return &app, nil, nil
	}

	return &app, &key, nil
}

// e07Comment is the data of one preview status comment.
type e07Comment struct {
	Status             string
	ServiceName        string
	BuildLogsURL       string
	ApplicationLogsURL string
	PreviewLinks       string
	ImageScanLine      string
	Now                time.Time
}

// e07CommentBody is commentBody().
func e07CommentBody(c e07Comment) string {
	var body string
	switch c.Status {
	case "queued":
		body = fmt.Sprintf("The preview deployment for **%s** is queued. ⏳\n\n", c.ServiceName)
	case "in_progress":
		body = fmt.Sprintf("The preview deployment for **%s** is in progress. 🟡\n\n", c.ServiceName)
	case "finished":
		body = fmt.Sprintf("The preview deployment for **%s** is ready. 🟢\n\n", c.ServiceName) + c.PreviewLinks
	case "error":
		body = fmt.Sprintf("The preview deployment for **%s** failed. 🔴\n\n", c.ServiceName)
	case "killed":
		body = fmt.Sprintf("The preview deployment for **%s** was killed. ⚫\n\n", c.ServiceName)
	case "cancelled":
		body = fmt.Sprintf("The preview deployment for **%s** was cancelled. 🚫\n\n", c.ServiceName)
	}
	body += c.ImageScanLine
	body += fmt.Sprintf("[Open Build Logs](%s) | [Open Application Logs](%s)\n\n\n", c.BuildLogsURL, c.ApplicationLogsURL)
	body += "Last updated at: " + c.Now.Format("2006-01-02 15:04:05") + " CET"

	return body
}

// e07CommentURLs are base_url() with the deployment and logs screens of the
// application.
func e07CommentURLs(ctx context.Context, application *models.Application, deploymentUUID string) (string, string) {
	base := strings.TrimRight(config.From(ctx).App.URL, "/")
	projectUUID := ""
	environmentUUID := ""
	if application.Environment != nil {
		environmentUUID = application.Environment.UUID
		if application.Environment.Project != nil {
			projectUUID = application.Environment.Project.UUID
		}
	}
	prefix := base + "/project/" + projectUUID + "/environment/" + environmentUUID + "/application/" + application.UUID
	build := prefix + "/deployment/" + deploymentUUID

	return build, prefix + "/logs"
}

// e07PreviewLinks is getPreviewLinks().
func e07PreviewLinks(application *models.Application, preview *models.ApplicationPreview) string {
	if application.BuildPack == models.BuildPackDockerCompose {
		links := []string{}
		if preview.DockerComposeDomains != nil && *preview.DockerComposeDomains != "" {
			decoder := json.NewDecoder(strings.NewReader(*preview.DockerComposeDomains))
			if token, err := decoder.Token(); err == nil && token == json.Delim('{') {
				for decoder.More() {
					key, err := decoder.Token()
					if err != nil {
						break
					}
					var config struct {
						Domain string `json:"domain"`
					}
					if err := decoder.Decode(&config); err != nil {
						break
					}
					serviceName, _ := key.(string)
					first := strings.TrimSpace(strings.Split(config.Domain, ",")[0])
					if first != "" {
						links = append(links, "["+"Open "+serviceName+"]("+first+")")
					}
				}
			}
		}
		if len(links) > 0 {
			return strings.Join(links, " | ") + " | "
		}

		return ""
	}
	if preview.FQDN != nil && *preview.FQDN != "" {
		return "[Open Preview](" + *preview.FQDN + ") | "
	}

	return ""
}

// e07ImageScanLine is imageScanLine(): PR comments can be public, so it never
// shows counts or vulnerability ids.
func e07ImageScanLine(ctx context.Context, applicationID int64, deploymentUUID, buildLogsURL string) string {
	if deploymentUUID == "" {
		return ""
	}
	deployment, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereEq("deployment_uuid", deploymentUUID).
		WhereEq("application_id", fmt.Sprint(applicationID)).
		First(ctx)
	if err != nil || deployment.ScanGateResult == nil {
		return ""
	}
	if deployment.IsImageScanBlocked() {
		return "Image scan: blocked. [Open in Coolify](" + buildLogsURL + ")\n\n"
	}
	if ran, _ := deployment.ScanGateResult.V["scan_ran"].(bool); ran {
		return "Image scan: passed. [Open in Coolify](" + buildLogsURL + ")\n\n"
	}

	return ""
}

// e07ResultMessage reads the message field of a GitHub answer.
func e07ResultMessage(result *git.GithubResult) string {
	if result == nil {
		return ""
	}
	object, ok := result.Data.(map[string]any)
	if !ok {
		return ""
	}
	message, _ := object["message"].(string)

	return message
}

// e07ResultID reads the numeric id of a created comment.
func e07ResultID(result *git.GithubResult) (string, bool) {
	if result == nil {
		return "", false
	}
	object, ok := result.Data.(map[string]any)
	if !ok {
		return "", false
	}
	switch id := object["id"].(type) {
	case float64:
		return strconv.FormatInt(int64(id), 10), true
	case string:
		return id, id != ""
	case json.Number:
		return id.String(), true
	}

	return "", false
}

// e07RepositorySlug is gitRepositorySlug(): owner/repo for a GitHub URL, with
// an SSH or HTTPS prefix and a trailing .git removed.
func e07RepositorySlug(repository string) string {
	value := strings.TrimSpace(repository)
	if value == "" {
		return ""
	}
	if !strings.Contains(value, "://") {
		if at := strings.Index(value, "@"); at >= 0 {
			if colon := strings.Index(value[at:], ":"); colon >= 0 {
				value = value[at+colon+1:]
			}
		}
	} else if parsed, err := url.Parse(value); err == nil && parsed.Path != "" {
		value = parsed.Path
	}
	value = strings.TrimPrefix(value, "https://")
	value = strings.TrimPrefix(value, "http://")
	value = strings.TrimPrefix(value, "github.com/")
	value = strings.Trim(value, "/")
	value = strings.TrimSuffix(value, ".git")

	return value
}
