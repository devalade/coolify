package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/models"
)

// GitlabTokens is the token set a refresh returns for the caller to save.
type GitlabTokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    int64
}

// RefreshGitlabToken exchanges the refresh token when the access token is close
// to expiring, and returns nil when the current token is still good.
func RefreshGitlabToken(ctx context.Context, client *Client, app *models.GitlabApp, now time.Time) (*GitlabTokens, error) {
	if !gitlabTokenExpiring(app, now) {
		return nil, nil
	}

	if app.RefreshToken == nil || app.RefreshToken.Value == "" {
		return nil, errors.New("GitLab source has no refresh token. Please reconnect the GitLab app.")
	}

	form := url.Values{}
	form.Set("client_id", derefString(app.ClientID))
	if app.ClientSecret != nil {
		form.Set("client_secret", app.ClientSecret.Value)
	}
	form.Set("refresh_token", app.RefreshToken.Value)
	form.Set("grant_type", "refresh_token")
	form.Set("redirect_uri", derefString(app.RedirectURI))

	headers := http.Header{}
	headers.Set("Content-Type", "application/x-www-form-urlencoded")

	requestURL := strings.TrimRight(app.HTMLURL, "/") + "/oauth/token"
	response, err := client.do(ctx, callSpec{policy: retryNone}, http.MethodPost, requestURL, headers, []byte(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("refresh the GitLab token of %s: %w", app.Name, err)
	}

	if !response.Successful() {
		reason := response.JSONString("error_description")
		if reason == "" {
			reason = string(response.Body)
		}

		return nil, fmt.Errorf("Failed to refresh GitLab token: %s", reason)
	}

	var answer struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    *int64 `json:"expires_in"`
	}
	if err := decodeJSON(response.Body, &answer); err != nil {
		return nil, fmt.Errorf("decode the refreshed GitLab token of %s: %w", app.Name, err)
	}

	expiresIn := int64(7200)
	if answer.ExpiresIn != nil {
		expiresIn = *answer.ExpiresIn
	}

	return &GitlabTokens{
		AccessToken:  answer.AccessToken,
		RefreshToken: answer.RefreshToken,
		ExpiresAt:    now.Unix() + expiresIn,
	}, nil
}

func gitlabTokenExpiring(app *models.GitlabApp, now time.Time) bool {
	if app.ExpiresAt == nil {
		return true
	}

	return int64(*app.ExpiresAt) <= now.Unix()+60
}

// GitlabAccessToken returns the access token to use, refreshing it first when
// it is about to expire.
func GitlabAccessToken(ctx context.Context, client *Client, app *models.GitlabApp, now time.Time) (string, error) {
	tokens, err := RefreshGitlabToken(ctx, client, app, now)
	if err != nil {
		return "", err
	}
	if tokens != nil {
		return tokens.AccessToken, nil
	}
	if app.AccessToken == nil {
		return "", nil
	}

	return app.AccessToken.Value, nil
}

// GitlabCloneToken is GitlabAccessToken, named for the clone it authenticates.
func GitlabCloneToken(ctx context.Context, client *Client, app *models.GitlabApp, now time.Time) (string, error) {
	return GitlabAccessToken(ctx, client, app, now)
}

// GitlabPrivateKey returns the source's private key only when it belongs to the
// source's team.
func GitlabPrivateKey(app *models.GitlabApp, key *models.PrivateKey) *models.PrivateKey {
	if key == nil || app == nil || key.TeamID != app.TeamID {
		return nil
	}

	return key
}

// GitlabResult is the decoded body and the X-Total header of one API call.
type GitlabResult struct {
	Data  any `json:"data"`
	Total int `json:"total"`
}

// GitlabAPI calls the GitLab REST API as the source's user.
func GitlabAPI(ctx context.Context, client *Client, app *models.GitlabApp, endpoint, method string, data map[string]any, now time.Time) (*GitlabResult, error) {
	token, err := GitlabAccessToken(ctx, client, app, now)
	if err != nil {
		return nil, err
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	headers.Set("Authorization", "Bearer "+token)

	lowerMethod := strings.ToLower(method)
	var body []byte
	if lowerMethod == "post" || lowerMethod == "patch" || lowerMethod == "put" {
		payload := any([]any{})
		if len(data) > 0 {
			payload = data
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode the GitLab request body: %w", err)
		}
		body = encoded
		headers.Set("Content-Type", "application/json")
	}

	requestURL := strings.TrimRight(app.APIURLBase(), "/") + endpoint
	response, err := client.do(ctx, callSpec{policy: retryAllFailures}, strings.ToUpper(lowerMethod), requestURL, headers, body)
	if err != nil {
		return nil, fmt.Errorf("call the GitLab API: %w", err)
	}

	if !response.Successful() {
		reason, known := response.JSONStringMember("message")
		if !known {
			reason = string(response.Body)
		}

		return nil, fmt.Errorf("GitLab API call failed: %s", reason)
	}

	total, _ := strconv.Atoi(response.HeaderValue("X-Total"))

	decoded := response.JSON()
	if decoded == nil {
		decoded = []any{}
	}

	return &GitlabResult{Data: decoded, Total: total}, nil
}

// GitlabRepositories is one page of the projects the source can reach.
type GitlabRepositories struct {
	TotalCount   int                `json:"total_count"`
	HasMore      bool               `json:"has_more"`
	Repositories []GitlabRepository `json:"repositories"`
}

// GitlabRepository is one project as the repository picker shows it.
type GitlabRepository struct {
	ID                int64           `json:"id"`
	Name              string          `json:"name"`
	PathWithNamespace string          `json:"path_with_namespace"`
	DefaultBranch     *string         `json:"default_branch"`
	WebURL            string          `json:"web_url"`
	Namespace         GitlabNamespace `json:"namespace"`
}

// GitlabNamespace is the group or user a project belongs to.
type GitlabNamespace struct {
	FullPath string `json:"full_path"`
	Kind     string `json:"kind"`
}

type gitlabProject struct {
	ID                int64           `json:"id"`
	Name              string          `json:"name"`
	PathWithNamespace string          `json:"path_with_namespace"`
	DefaultBranch     json.RawMessage `json:"default_branch"`
	WebURL            string          `json:"web_url"`
	Namespace         struct {
		FullPath string `json:"full_path"`
		Kind     string `json:"kind"`
	} `json:"namespace"`
}

// LoadGitlabRepositories reads one page of projects and keeps the groups the
// source is limited to.
func LoadGitlabRepositories(ctx context.Context, client *Client, app *models.GitlabApp, page int, now time.Time) (*GitlabRepositories, error) {
	token, err := GitlabAccessToken(ctx, client, app, now)
	if err != nil {
		return nil, err
	}

	query := url.Values{}
	query.Set("membership", "true")
	query.Set("per_page", "100")
	query.Set("page", strconv.Itoa(page))
	query.Set("order_by", "name")
	query.Set("sort", "asc")

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	headers.Set("Authorization", "Bearer "+token)

	requestURL := strings.TrimRight(app.APIURLBase(), "/") + "/projects?" + query.Encode()
	response, err := client.do(ctx, callSpec{policy: retryAllFailures}, http.MethodGet, requestURL, headers, nil)
	if err != nil {
		return &GitlabRepositories{Repositories: []GitlabRepository{}}, nil
	}

	if !response.Successful() {
		return &GitlabRepositories{Repositories: []GitlabRepository{}}, nil
	}

	var projects []gitlabProject
	if err := decodeJSON(response.Body, &projects); err != nil {
		return &GitlabRepositories{Repositories: []GitlabRepository{}}, nil
	}

	hasMore := len(projects) == 100
	groups := gitlabGroups(derefString(app.GroupName))

	repositories := []GitlabRepository{}
	for _, project := range projects {
		if len(groups) > 0 && !inGitlabGroup(project.Namespace.FullPath, groups) {
			continue
		}

		repositories = append(repositories, GitlabRepository{
			ID:                project.ID,
			Name:              project.Name,
			PathWithNamespace: project.PathWithNamespace,
			DefaultBranch:     branchOf(project.DefaultBranch),
			WebURL:            project.WebURL,
			Namespace:         GitlabNamespace{FullPath: project.Namespace.FullPath, Kind: project.Namespace.Kind},
		})
	}

	return &GitlabRepositories{TotalCount: len(repositories), HasMore: hasMore, Repositories: repositories}, nil
}

func gitlabGroups(groupName string) []string {
	var groups []string
	for _, group := range strings.Split(groupName, ",") {
		if trimmed := strings.ToLower(strings.TrimSpace(group)); trimmed != "" {
			groups = append(groups, trimmed)
		}
	}

	return groups
}

func inGitlabGroup(namespacePath string, groups []string) bool {
	namespace := strings.ToLower(namespacePath)
	for _, group := range groups {
		if namespace == group || strings.HasPrefix(namespace, group+"/") {
			return true
		}
	}

	return false
}

// LoadGitlabBranches reads one page of branches. A failed call gives no
// branches, which the picker shows as an empty list.
func LoadGitlabBranches(ctx context.Context, client *Client, app *models.GitlabApp, projectID, page int, now time.Time) ([]map[string]any, error) {
	token, err := GitlabAccessToken(ctx, client, app, now)
	if err != nil {
		return []map[string]any{}, err
	}

	query := url.Values{}
	query.Set("per_page", "100")
	query.Set("page", strconv.Itoa(page))

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	headers.Set("Authorization", "Bearer "+token)

	requestURL := fmt.Sprintf("%s/projects/%d/repository/branches?%s", strings.TrimRight(app.APIURLBase(), "/"), projectID, query.Encode())
	response, err := client.do(ctx, callSpec{policy: retryAllFailures}, http.MethodGet, requestURL, headers, nil)
	if err != nil {
		return []map[string]any{}, nil
	}
	if !response.Successful() {
		return []map[string]any{}, nil
	}

	var branches []map[string]any
	if err := decodeJSON(response.Body, &branches); err != nil {
		return []map[string]any{}, nil
	}
	if branches == nil {
		branches = []map[string]any{}
	}

	return branches, nil
}
