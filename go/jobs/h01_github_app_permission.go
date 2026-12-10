package jobs

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"app/internal/git"
	"app/models"
)

// H-01: GithubAppPermissionJob refreshes the permissions and events that
// GitHub records for an App.

// GithubAppPermission is App\Jobs\GithubAppPermissionJob.
type GithubAppPermission struct {
	GithubAppID int64 `json:"github_app_id"`
}

// JobOptions matches the PHP job: four tries, three seconds apart.
func (GithubAppPermission) JobOptions() queue.Options {
	return queue.Options{Tries: 4, Backoff: []time.Duration{3 * time.Second}, Timeout: 60 * time.Second}
}

// Handle reads GET /app and the installation of the App, and stores what
// GitHub answers.
func (j GithubAppPermission) Handle(ctx context.Context) error {
	app, err := model.Find[models.GithubApp](ctx, j.GithubAppID)
	if err != nil {
		return fmt.Errorf("load GitHub App %d: %w", j.GithubAppID, err)
	}
	key := h01JobGithubKey(ctx, &app)
	client := git.NewClient()
	now := time.Now()

	response, err := git.H01AppGet(ctx, client, &app, key, "/app", 10*time.Second)
	if err != nil {
		return j.failed(ctx, fmt.Errorf("fetch the permissions of GitHub App %d: %w", app.ID, err))
	}
	if !response.Successful() {
		return j.failed(ctx, fmt.Errorf("Failed to fetch GitHub app permissions: %s", string(response.Body)))
	}

	permissions := h01MapPath(response.JSON(), "permissions")
	values := db.Values{
		"contents":                         h01OptionalString(permissions, "contents"),
		"metadata":                         h01OptionalString(permissions, "metadata"),
		"pull_requests":                    h01OptionalString(permissions, "pull_requests"),
		"administration":                   h01OptionalString(permissions, "administration"),
		"organization_self_hosted_runners": h01OptionalString(permissions, "organization_self_hosted_runners"),
		"actions":                          h01OptionalString(permissions, "actions"),
	}
	events := h01StringList(h01ValuePath(response.JSON(), "events"))
	column := db.NewJSON(events)
	values["webhook_events"] = column

	installation, err := h01Installation(ctx, client, &app, key, now)
	if err != nil {
		return j.failed(ctx, err)
	}
	if installation == nil {
		values["deployments"] = nil
	} else {
		installationPermissions := h01MapPath(installation, "permissions")
		values["deployments"] = h01OptionalString(installationPermissions, "deployments")
		if account := h01MapPath(installation, "account"); account != nil {
			if login, ok := account["login"].(string); ok {
				values["installation_account"] = login
			}
		}
	}

	if err := models.F14Update(ctx, &app, values); err != nil {
		return j.failed(ctx, fmt.Errorf("store the permissions of GitHub App %d: %w", app.ID, err))
	}

	return nil
}

// h01Installation reads the installation permissions, or nil when the App has
// no installation.
func h01Installation(ctx context.Context, client *git.Client, app *models.GithubApp, key *models.PrivateKey, now time.Time) (map[string]any, error) {
	if app.InstallationID == nil || *app.InstallationID == 0 {
		return nil, nil
	}

	response, err := git.H01AppGet(ctx, client, app, key, fmt.Sprintf("/app/installations/%d", *app.InstallationID), 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("fetch the installation permissions of GitHub App %d: %w", app.ID, err)
	}
	if !response.Successful() {
		return nil, fmt.Errorf("Failed to fetch GitHub app installation permissions: %s", string(response.Body))
	}

	installation, _ := response.JSON().(map[string]any)

	return installation, nil
}

// failed reports the failure to the instance and returns it, so the queue
// retries the job.
func (GithubAppPermission) failed(ctx context.Context, err error) error {
	x02InternalNotification(ctx, "GithubAppPermissionJob failed with: "+err.Error())

	return err
}

// h01ValuePath follows a key path in a decoded JSON object.
func h01ValuePath(value any, path ...string) any {
	current := value
	for _, part := range path {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current, ok = object[part]
		if !ok {
			return nil
		}
	}

	return current
}

// h01MapPath is h01ValuePath for an object.
func h01MapPath(value any, path ...string) map[string]any {
	object, _ := h01ValuePath(value, path...).(map[string]any)

	return object
}

// h01OptionalString reads a string field of an object, or nil for a missing or
// null value.
func h01OptionalString(object map[string]any, key string) *string {
	if object == nil {
		return nil
	}
	value, ok := object[key]
	if !ok {
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}

	return &text
}

// h01StringList reads the string items of a JSON list.
func h01StringList(value any) []string {
	entries, ok := value.([]any)
	if !ok {
		return []string{}
	}
	list := make([]string, 0, len(entries))
	for _, entry := range entries {
		if text, ok := entry.(string); ok {
			list = append(list, text)
		}
	}

	return list
}
