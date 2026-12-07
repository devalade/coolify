package git

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// GitlabUser reads the connected user from /api/v4/user. GitLab removed the
// v3 endpoint in 11.0, which Socialite's default provider still calls.
func GitlabUser(ctx context.Context, client *Client, host, token string) (map[string]any, error) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+token)

	url := strings.TrimRight(host, "/") + "/api/v4/user"
	response, err := client.do(ctx, callSpec{policy: retryNone}, http.MethodGet, url, headers, nil)
	if err != nil {
		return nil, fmt.Errorf("read the GitLab user: %w", err)
	}

	if !response.Successful() {
		return nil, fmt.Errorf("read the GitLab user: HTTP %d", response.StatusCode)
	}

	var user map[string]any
	if err := json.Unmarshal(response.Body, &user); err != nil {
		return nil, fmt.Errorf("decode the GitLab user: %w", err)
	}
	if user == nil {
		return nil, errors.New("decode the GitLab user: the answer was not an object")
	}

	return user, nil
}
