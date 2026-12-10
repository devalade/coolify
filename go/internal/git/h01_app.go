package git

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"app/models"
)

// H01AppGet calls the GitHub API as the App itself, for the endpoints that
// answer for the App rather than one installation: /app and
// /app/installations/{id}. It signs the request with the App JWT.
func H01AppGet(ctx context.Context, client *Client, app *models.GithubApp, key *models.PrivateKey, endpoint string, timeout time.Duration) (*Response, error) {
	if app == nil {
		return nil, fmt.Errorf("a GitHub App is required")
	}
	if client == nil {
		client = NewClient()
	}

	token, err := GithubToken(ctx, client, app, key, TokenJWT, client.now(), timeout)
	if err != nil {
		return nil, err
	}

	headers := http.Header{}
	headers.Set("Accept", "application/vnd.github.v3+json")
	headers.Set("Authorization", "Bearer "+token)
	headers.Set("X-GitHub-Api-Version", "2022-11-28")

	target := strings.TrimRight(app.APIURL, "/") + endpoint

	return client.do(ctx, callSpec{policy: retryTransient, linear: true, timeout: timeout}, http.MethodGet, target, headers, nil)
}
