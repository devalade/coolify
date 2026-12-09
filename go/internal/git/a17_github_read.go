package git

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"app/models"
)

// A17GithubRead performs one authenticated GitHub read for the git source API
// endpoints, which answer with the provider's own status and message instead of
// turning a failed call into an error. It returns the raw answer so the handler
// can do that, with the same headers and retry policy as
// LoadGithubRepositoriesPage.
func A17GithubRead(ctx context.Context, client *Client, app *models.GithubApp, token, endpoint string) (*Response, error) {
	if app == nil {
		return nil, fmt.Errorf("call the GitHub API: no source")
	}

	headers := http.Header{}
	headers.Set("Accept", "application/vnd.github.v3+json")
	headers.Set("Authorization", "Bearer "+token)
	headers.Set("X-GitHub-Api-Version", "2022-11-28")

	url := strings.TrimRight(app.APIURL, "/") + endpoint
	response, err := client.do(ctx, callSpec{policy: retryTransient, linear: true}, http.MethodGet, url, headers, nil)
	if err != nil {
		return nil, fmt.Errorf("call the GitHub API of %s: %w", app.Name, err)
	}

	return response, nil
}
