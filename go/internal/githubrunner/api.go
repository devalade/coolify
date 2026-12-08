package githubrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/internal/git"
	"app/models"
)

// apiTimeout bounds one GitHub call of the runner API, as the PHP client's
// 30 second timeout does.
const apiTimeout = 30 * time.Second

// RunnerGroup is the organization runner group of an App.
type RunnerGroup struct {
	ID        int64
	IsDefault bool
}

// JITConfig is the registration of one runner on GitHub.
type JITConfig struct {
	RunnerID         int64
	EncodedJITConfig string
}

// runnerGroupRequest is the body that creates the runner group. The field
// order is the one the PHP client sends.
type runnerGroupRequest struct {
	Name                     string `json:"name"`
	Visibility               string `json:"visibility"`
	AllowsPublicRepositories bool   `json:"allows_public_repositories"`
}

// jitConfigRequest is the body that registers one runner.
type jitConfigRequest struct {
	Name          string   `json:"name"`
	RunnerGroupID int64    `json:"runner_group_id"`
	Labels        []string `json:"labels"`
	WorkFolder    string   `json:"work_folder"`
}

// API makes the organization-level GitHub Actions runner calls with the App
// installation token.
type API struct {
	// Client mints the installation token.
	Client *git.Client
	// HTTP sends the runner calls. It defaults to Client.HTTP, so one recorder
	// sees the token request and the runner request.
	HTTP *http.Client
	App  *models.GithubApp
	Key  *models.PrivateKey
	Now  time.Time

	// token caches the installation token, as the PHP model does: GitHub
	// tokens live an hour and are renewed well before that.
	token            string
	tokenCredentials string
	tokenExpiresAt   time.Time
}

// apiResponse is one GitHub answer, read whole.
type apiResponse struct {
	StatusCode int
	Body       []byte
}

func (r *apiResponse) Successful() bool {
	return r.StatusCode >= 200 && r.StatusCode < 300
}

func (r *apiResponse) JSON() any {
	var value any
	if len(r.Body) == 0 || json.Unmarshal(r.Body, &value) != nil {
		return nil
	}

	return value
}

func (r *apiResponse) JSONString(field string) string {
	value, _ := r.JSON().(map[string]any)[field].(string)

	return value
}

// EnsureRunnerGroup finds or creates the runner group of the App. A new group
// lets every repository of the organization, public ones too, use it; runners
// refuse pull request jobs unless the runner config allows them. An existing
// group is left as it is, so restrictions an organization admin set on GitHub
// stay. A failed creation is an error: Coolify never falls back to the Default
// group, because that group can give the runners access to more repositories.
func (a *API) EnsureRunnerGroup(ctx context.Context) (RunnerGroup, error) {
	organization, err := a.organization()
	if err != nil {
		return RunnerGroup{}, err
	}

	if a.App.RunnerGroupID != nil && *a.App.RunnerGroupID != 0 {
		response, err := a.call(ctx, http.MethodGet, "/orgs/"+organization+"/actions/runner-groups/"+strconv.FormatInt(*a.App.RunnerGroupID, 10), nil, apiTimeout)
		if err != nil {
			return RunnerGroup{}, err
		}
		if response.Successful() {
			isDefault, _ := response.JSON().(map[string]any)["default"].(bool)

			return RunnerGroup{ID: *a.App.RunnerGroupID, IsDefault: isDefault}, nil
		}
		if response.StatusCode != http.StatusNotFound {
			return RunnerGroup{}, fmt.Errorf("Could not read the runner group: %s", errorMessage(response))
		}
	}

	body := runnerGroupRequest{
		Name:                     "Coolify " + a.App.UUID,
		Visibility:               "all",
		AllowsPublicRepositories: true,
	}
	response, err := a.call(ctx, http.MethodPost, "/orgs/"+organization+"/actions/runner-groups", body, apiTimeout)
	if err != nil {
		return RunnerGroup{}, err
	}
	id, _ := jsonInt(response.JSON(), "id")
	if !response.Successful() || id == 0 {
		return RunnerGroup{}, fmt.Errorf("Could not create a runner group: %s", errorMessage(response))
	}

	return RunnerGroup{ID: id}, nil
}

// GenerateJITConfig registers one runner and returns its just-in-time config.
func (a *API) GenerateJITConfig(ctx context.Context, runnerName string, labels []string, runnerGroupID int64) (JITConfig, error) {
	organization, err := a.organization()
	if err != nil {
		return JITConfig{}, err
	}

	body := jitConfigRequest{
		Name:          runnerName,
		RunnerGroupID: runnerGroupID,
		Labels:        labels,
		WorkFolder:    "_work",
	}
	response, err := a.call(ctx, http.MethodPost, "/orgs/"+organization+"/actions/runners/generate-jitconfig", body, apiTimeout)
	if err != nil {
		return JITConfig{}, err
	}

	encoded, _ := jsonPath(response.JSON(), "encoded_jit_config").(string)
	if !response.Successful() || strings.TrimSpace(encoded) == "" {
		return JITConfig{}, fmt.Errorf("Could not register the runner on GitHub: %s", errorMessage(response))
	}
	runnerID, _ := jsonInt(response.JSON(), "runner", "id")

	return JITConfig{RunnerID: runnerID, EncodedJITConfig: encoded}, nil
}

// WorkflowRunEvent is the event that started a workflow run, for example "push"
// or "pull_request". A workflow_job webhook does not contain it, so the answer
// must stay fast: a short timeout.
func (a *API) WorkflowRunEvent(ctx context.Context, repositoryFullName string, runID int64) (string, error) {
	path := "/repos/" + encodeRepository(repositoryFullName) + "/actions/runs/" + strconv.FormatInt(runID, 10)
	response, err := a.call(ctx, http.MethodGet, path, nil, 5*time.Second)
	if err != nil {
		return "", err
	}

	event, known := response.JSON().(map[string]any)["event"].(string)
	if !response.Successful() || !known {
		return "", fmt.Errorf("Could not read the workflow run: %s", errorMessage(response))
	}

	return event, nil
}

// CancelUnfinishedWorkflowRun cancels the workflow run of a job that has not
// completed, so GitHub does not keep it in progress on a runner that is gone.
// GitHub has no API to cancel one job. A normal cancel still runs the always()
// steps of the other jobs. It reports whether Coolify asked GitHub to cancel.
func (a *API) CancelUnfinishedWorkflowRun(ctx context.Context, repositoryFullName string, workflowJobID int64) (bool, error) {
	repository := encodeRepository(repositoryFullName)
	job, err := a.call(ctx, http.MethodGet, "/repos/"+repository+"/actions/jobs/"+strconv.FormatInt(workflowJobID, 10), nil, apiTimeout)
	if err != nil {
		return false, err
	}
	if job.StatusCode == http.StatusNotFound || jsonPath(job.JSON(), "status") == "completed" {
		return false, nil
	}
	runID, hasRun := jsonInt(job.JSON(), "run_id")
	if !job.Successful() || !hasRun {
		return false, fmt.Errorf("Could not read the workflow job: %s", errorMessage(job))
	}

	response, err := a.call(ctx, http.MethodPost, "/repos/"+repository+"/actions/runs/"+strconv.FormatInt(runID, 10)+"/cancel", nil, apiTimeout)
	if err != nil {
		return false, err
	}
	switch response.StatusCode {
	case http.StatusConflict:
		return false, nil
	case http.StatusForbidden:
		return false, fmt.Errorf("Could not cancel the workflow run: the GitHub App needs the repository permission \"Actions\": write (%s).", errorMessage(response))
	}
	if !response.Successful() {
		return false, fmt.Errorf("Could not cancel the workflow run: %s", errorMessage(response))
	}

	return true, nil
}

// DeleteRunner removes a runner from GitHub. GitHub removes JIT runners itself
// after their job, so a 404 is not an error.
func (a *API) DeleteRunner(ctx context.Context, runnerID int64) error {
	organization, err := a.organization()
	if err != nil {
		return err
	}

	response, err := a.call(ctx, http.MethodDelete, "/orgs/"+organization+"/actions/runners/"+strconv.FormatInt(runnerID, 10), nil, apiTimeout)
	if err != nil {
		return err
	}
	if !response.Successful() && response.StatusCode != http.StatusNotFound {
		return fmt.Errorf("Could not remove the runner from GitHub: %s", errorMessage(response))
	}

	return nil
}

func (a *API) call(ctx context.Context, method, path string, body any, timeout time.Duration) (*apiResponse, error) {
	token, err := a.installationToken(ctx)
	if err != nil {
		return nil, err
	}

	var payload []byte
	switch {
	case body != nil:
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode the GitHub request body: %w", err)
		}
	case method == http.MethodPost:
		// The PHP client posts an empty JSON array when a call carries no body.
		payload = []byte("[]")
	}

	return a.request(ctx, method, strings.TrimRight(a.App.APIURL, "/")+path, token, payload, timeout)
}

// installationToken returns the cached token of this installation, or asks
// GitHub for a new one. The credentials are part of the cache key, so another
// App or installation never reuses the token.
func (a *API) installationToken(ctx context.Context) (string, error) {
	credentials := fmt.Sprintf("%s|%d|%d|%d", a.App.APIURL, int32Value(a.App.AppID), int32Value(a.App.InstallationID), int64Value(a.App.PrivateKeyID))
	if a.token != "" && a.tokenCredentials == credentials && a.tokenExpiresAt.After(a.Now) {
		return a.token, nil
	}

	token, err := git.GithubInstallationToken(ctx, a.Client, a.App, a.Key, a.Now, apiTimeout)
	if err != nil {
		return "", err
	}
	a.token = token
	a.tokenCredentials = credentials
	a.tokenExpiresAt = a.Now.Add(50 * time.Minute)

	return token, nil
}

func (a *API) request(ctx context.Context, method, target, token string, payload []byte, timeout time.Duration) (*apiResponse, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, fmt.Errorf("build %s %s: %w", method, target, err)
	}
	request.Header.Set("Accept", "application/vnd.github.v3+json")
	request.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	client := a.HTTP
	if client == nil && a.Client != nil {
		client = a.Client.HTTP
	}
	if client == nil {
		client = http.DefaultClient
	}

	answer, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, target, err)
	}
	defer answer.Body.Close()

	contents, err := io.ReadAll(answer.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", method, target, err)
	}

	return &apiResponse{StatusCode: answer.StatusCode, Body: contents}, nil
}

// organization is the encoded organization of the App. Runners exist only for
// an organization, never for a personal account.
func (a *API) organization() (string, error) {
	organization := strings.TrimSpace(deref(a.App.Organization))
	if organization == "" {
		return "", errors.New("GitHub Actions runners need a GitHub App that belongs to an organization.")
	}

	return url.PathEscape(organization), nil
}

func encodeRepository(fullName string) string {
	owner, repository, found := strings.Cut(fullName, "/")
	if !found {
		return url.PathEscape(fullName)
	}

	return url.PathEscape(owner) + "/" + url.PathEscape(repository)
}

func errorMessage(response *apiResponse) string {
	if message := response.JSONString("message"); message != "" {
		return message
	}

	return "HTTP " + strconv.Itoa(response.StatusCode)
}

func jsonInt(value any, keys ...string) (int64, bool) {
	number, ok := jsonPath(value, keys...).(float64)
	if !ok || number != float64(int64(number)) {
		return 0, false
	}

	return int64(number), true
}

func jsonPath(value any, keys ...string) any {
	current := value
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[key]
	}

	return current
}

func int32Value(value *int32) int32 {
	if value == nil {
		return 0
	}

	return *value
}

func int64Value(value *int64) int64 {
	if value == nil {
		return 0
	}

	return *value
}

func deref(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
