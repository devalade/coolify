package git

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// U22PostForm posts a form to a provider, as the OAuth token exchange of the
// GitLab and Gitea sources does. It sends the request once: a code is single
// use, so a retry could only fail.
func U22PostForm(ctx context.Context, client *Client, requestURL string, form url.Values) (*Response, error) {
	if client == nil {
		client = NewClient()
	}

	headers := http.Header{}
	headers.Set("Content-Type", "application/x-www-form-urlencoded")
	headers.Set("Accept", "application/json")

	response, err := client.do(ctx, callSpec{policy: retryNone}, http.MethodPost, requestURL, headers, []byte(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("post to %s: %w", requestURL, err)
	}

	return response, nil
}

// U22ManifestConversion exchanges the code GitHub sent back after the manifest
// flow for the credentials of the new App: POST /app-manifests/{code}/conversions.
// The code is single use, so the call is sent once.
func U22ManifestConversion(ctx context.Context, client *Client, apiURL, code string) (*Response, error) {
	if client == nil {
		client = NewClient()
	}

	headers := http.Header{}
	headers.Set("Accept", "application/vnd.github+json")

	requestURL := strings.TrimRight(apiURL, "/") + "/app-manifests/" + url.PathEscape(code) + "/conversions"
	response, err := client.do(ctx, callSpec{policy: retryNone, timeout: 10 * time.Second}, http.MethodPost, requestURL, headers, nil)
	if err != nil {
		return nil, fmt.Errorf("convert the GitHub App manifest: %w", err)
	}

	return response, nil
}

// U22Kebab is Str::kebab for the names GitHub knows an App by.
func U22Kebab(value string) string {
	return kebab(value)
}
