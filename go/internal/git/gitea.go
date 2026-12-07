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

// GiteaPageSize is the largest page Gitea serves, the default of its
// MAX_RESPONSE_ITEMS setting.
const GiteaPageSize = 50

// GiteaTokens is the token set a refresh returns for the caller to save.
type GiteaTokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    int64
}

// RefreshGiteaToken exchanges the refresh token when the access token is close
// to expiring, and returns nil when the current token is still good.
func RefreshGiteaToken(ctx context.Context, client *Client, app *models.GiteaApp, now time.Time) (*GiteaTokens, error) {
	if !giteaTokenExpiring(app, now) {
		return nil, nil
	}

	if app.RefreshToken == nil || app.RefreshToken.Value == "" {
		return nil, errors.New("Gitea / Forgejo source has no refresh token. Please reconnect the Gitea / Forgejo App.")
	}

	form := url.Values{}
	form.Set("client_id", derefString(app.ClientID))
	if app.ClientSecret != nil {
		form.Set("client_secret", app.ClientSecret.Value)
	}
	form.Set("refresh_token", app.RefreshToken.Value)
	form.Set("grant_type", "refresh_token")

	headers := http.Header{}
	headers.Set("Content-Type", "application/x-www-form-urlencoded")

	requestURL := strings.TrimRight(app.HTMLURL, "/") + "/login/oauth/access_token"
	response, err := client.do(ctx, callSpec{policy: retryNone}, http.MethodPost, requestURL, headers, []byte(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("refresh the Gitea token of %s: %w", app.Name, err)
	}

	if !response.Successful() {
		reason := response.JSONString("error_description")
		if reason == "" {
			reason = string(response.Body)
		}

		return nil, fmt.Errorf("Failed to refresh Gitea token: %s", reason)
	}

	var answer struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    *int64 `json:"expires_in"`
	}
	if err := decodeJSON(response.Body, &answer); err != nil {
		return nil, fmt.Errorf("decode the refreshed Gitea token of %s: %w", app.Name, err)
	}

	expiresIn := int64(3600)
	if answer.ExpiresIn != nil {
		expiresIn = *answer.ExpiresIn
	}

	refreshToken := answer.RefreshToken
	if refreshToken == "" {
		refreshToken = app.RefreshToken.Value
	}

	return &GiteaTokens{
		AccessToken:  answer.AccessToken,
		RefreshToken: refreshToken,
		ExpiresAt:    now.Unix() + expiresIn,
	}, nil
}

func giteaTokenExpiring(app *models.GiteaApp, now time.Time) bool {
	if app.ExpiresAt == nil {
		return true
	}

	return int64(*app.ExpiresAt) <= now.Unix()+60
}

// GiteaAccessToken returns the access token to use, refreshing it first when it
// is about to expire.
func GiteaAccessToken(ctx context.Context, client *Client, app *models.GiteaApp, now time.Time) (string, error) {
	tokens, err := RefreshGiteaToken(ctx, client, app, now)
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

// GiteaCloneToken is GiteaAccessToken, named for the clone it authenticates.
func GiteaCloneToken(ctx context.Context, client *Client, app *models.GiteaApp, now time.Time) (string, error) {
	return GiteaAccessToken(ctx, client, app, now)
}

// GiteaPrivateKey returns the source's private key only when it belongs to the
// source's team.
func GiteaPrivateKey(app *models.GiteaApp, key *models.PrivateKey) *models.PrivateKey {
	if key == nil || app == nil || key.TeamID != app.TeamID {
		return nil
	}

	return key
}

// GiteaResult is the decoded body and the X-Total-Count header of one call.
type GiteaResult struct {
	Data  any `json:"data"`
	Total int `json:"total"`
}

// GiteaAPI calls the Gitea REST API as the source's user.
func GiteaAPI(ctx context.Context, client *Client, app *models.GiteaApp, endpoint, method string, data map[string]any, now time.Time) (*GiteaResult, error) {
	token, err := GiteaAccessToken(ctx, client, app, now)
	if err != nil {
		return nil, err
	}

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	headers.Set("Authorization", "Bearer "+token)

	lowerMethod := strings.ToLower(method)
	body := []byte(nil)
	if lowerMethod == "post" || lowerMethod == "patch" || lowerMethod == "put" {
		payload := any([]any{})
		if len(data) > 0 {
			payload = data
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode the Gitea request body: %w", err)
		}
		body = encoded
		headers.Set("Content-Type", "application/json")
	}

	requestURL := strings.TrimRight(app.APIURLBase(), "/") + endpoint
	response, err := client.do(ctx, callSpec{policy: retryAllFailures}, strings.ToUpper(lowerMethod), requestURL, headers, body)
	if err != nil {
		return nil, fmt.Errorf("call the Gitea API: %w", err)
	}

	if !response.Successful() {
		reason, known := response.JSONStringMember("message")
		if !known {
			reason = string(response.Body)
		}

		return nil, fmt.Errorf("Gitea API call failed: %s", reason)
	}

	total, _ := strconv.Atoi(response.HeaderValue("X-Total-Count"))

	decoded := response.JSON()
	if decoded == nil {
		decoded = []any{}
	}

	return &GiteaResult{Data: decoded, Total: total}, nil
}

// GiteaRepositories is one page of the repositories the source can reach.
type GiteaRepositories struct {
	TotalCount   int               `json:"total_count"`
	HasMore      bool              `json:"has_more"`
	Repositories []GiteaRepository `json:"repositories"`
}

// GiteaRepository is one repository as the repository picker shows it.
type GiteaRepository struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	FullName      string  `json:"full_name"`
	DefaultBranch *string `json:"default_branch"`
	HTMLURL       string  `json:"html_url"`
	Owner         string  `json:"owner"`
}

type giteaRepository struct {
	ID            int64           `json:"id"`
	Name          string          `json:"name"`
	FullName      string          `json:"full_name"`
	DefaultBranch json.RawMessage `json:"default_branch"`
	HTMLURL       string          `json:"html_url"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

// LoadGiteaRepositories reads one page of repositories and keeps the owners the
// source is limited to.
func LoadGiteaRepositories(ctx context.Context, client *Client, app *models.GiteaApp, page int, now time.Time) (*GiteaRepositories, error) {
	token, err := GiteaAccessToken(ctx, client, app, now)
	if err != nil {
		return nil, err
	}

	query := url.Values{}
	query.Set("limit", strconv.Itoa(GiteaPageSize))
	query.Set("page", strconv.Itoa(page))

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	headers.Set("Authorization", "Bearer "+token)

	requestURL := strings.TrimRight(app.APIURLBase(), "/") + "/user/repos?" + query.Encode()
	response, err := client.do(ctx, callSpec{policy: retryAllFailures}, http.MethodGet, requestURL, headers, nil)
	if err != nil {
		return &GiteaRepositories{Repositories: []GiteaRepository{}}, nil
	}
	if !response.Successful() {
		return &GiteaRepositories{Repositories: []GiteaRepository{}}, nil
	}

	var repositories []giteaRepository
	if err := decodeJSON(response.Body, &repositories); err != nil {
		return &GiteaRepositories{Repositories: []GiteaRepository{}}, nil
	}

	hasMore := len(repositories) == GiteaPageSize
	kept := []GiteaRepository{}
	for _, repository := range repositories {
		owner := repository.Owner.Login
		if !app.AllowsRepositoryOwner(&owner) {
			continue
		}

		kept = append(kept, GiteaRepository{
			ID:            repository.ID,
			Name:          repository.Name,
			FullName:      repository.FullName,
			DefaultBranch: branchOf(repository.DefaultBranch),
			HTMLURL:       repository.HTMLURL,
			Owner:         owner,
		})
	}

	return &GiteaRepositories{TotalCount: len(kept), HasMore: hasMore, Repositories: kept}, nil
}

// LoadGiteaBranches reads one page of branches. A failed call gives no
// branches, which the picker shows as an empty list.
func LoadGiteaBranches(ctx context.Context, client *Client, app *models.GiteaApp, fullName string, page int, now time.Time) ([]map[string]any, error) {
	token, err := GiteaAccessToken(ctx, client, app, now)
	if err != nil {
		return []map[string]any{}, err
	}

	repositoryPath := strings.Join(giteaPathSegments(fullName), "/")
	query := url.Values{}
	query.Set("limit", strconv.Itoa(GiteaPageSize))
	query.Set("page", strconv.Itoa(page))

	headers := http.Header{}
	headers.Set("Accept", "application/json")
	headers.Set("Authorization", "Bearer "+token)

	requestURL := fmt.Sprintf("%s/repos/%s/branches?%s", strings.TrimRight(app.APIURLBase(), "/"), repositoryPath, query.Encode())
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

func giteaPathSegments(fullName string) []string {
	parts := strings.SplitN(fullName, "/", 2)
	for i, part := range parts {
		parts[i] = EncodeGithubPathSegment(part)
	}

	return parts
}
