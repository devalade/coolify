package git

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"app/models"
)

// TokenKind is the token the GitHub App helpers can mint.
type TokenKind string

const (
	// TokenJWT is the signed App JWT GitHub accepts as a Bearer token.
	TokenJWT TokenKind = "jwt"
	// TokenInstallation is an access token for one App installation.
	TokenInstallation TokenKind = "installation"
)

// GithubPrivateKey returns the App's private key only when it belongs to the
// App's team. A key of another team must never sign this App's JWT.
func GithubPrivateKey(app *models.GithubApp, key *models.PrivateKey) *models.PrivateKey {
	if key == nil || app == nil || key.TeamID != app.TeamID {
		return nil
	}

	return key
}

type githubJWTHeader struct {
	Type      string `json:"typ"`
	Algorithm string `json:"alg"`
}

type githubJWTClaims struct {
	Issuer    string `json:"iss"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
}

// GithubJWT signs the App JWT: RS256 over {iss, iat: now-1m, exp: now+8m}.
// The timestamps drop the sub-second part, as the PHP helper does.
func GithubJWT(privateKeyPEM string, appID int64, now time.Time) (string, error) {
	signingKey, err := parseRSAPrivateKey(privateKeyPEM)
	if err != nil {
		return "", err
	}

	truncated := now.UTC().Truncate(time.Second)
	header, err := json.Marshal(githubJWTHeader{Type: "JWT", Algorithm: "RS256"})
	if err != nil {
		return "", fmt.Errorf("encode GitHub App JWT header: %w", err)
	}
	claims, err := json.Marshal(githubJWTClaims{
		Issuer:    strconv.FormatInt(appID, 10),
		IssuedAt:  truncated.Add(-time.Minute).Unix(),
		ExpiresAt: truncated.Add(8 * time.Minute).Unix(),
	})
	if err != nil {
		return "", fmt.Errorf("encode GitHub App JWT claims: %w", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	hash := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, signingKey, crypto.SHA256, hash[:])
	if err != nil {
		return "", fmt.Errorf("sign GitHub App JWT: %w", err)
	}

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func parseRSAPrivateKey(privateKeyPEM string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(privateKeyPEM))
	if block == nil {
		return nil, errors.New("the GitHub App private key is not a PEM block")
	}

	switch block.Type {
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse GitHub App private key: %w", err)
		}
		key, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("the GitHub App private key is not an RSA key")
		}

		return key, nil
	case "RSA PRIVATE KEY":
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse GitHub App private key: %w", err)
		}

		return key, nil
	default:
		return nil, fmt.Errorf("the GitHub App private key is a %q block, not an RSA key", block.Type)
	}
}

// GithubToken mints the App JWT, or exchanges it for an installation token.
func GithubToken(ctx context.Context, client *Client, app *models.GithubApp, key *models.PrivateKey, kind TokenKind, now time.Time, timeout time.Duration) (string, error) {
	privateKey := GithubPrivateKey(app, key)
	if privateKey == nil || privateKey.PrivateKey == nil || privateKey.PrivateKey.Value == "" {
		return "", errors.New("Private key not found for this GitHub App.")
	}
	if app.AppID == nil {
		return "", errors.New("GitHub App has no app id")
	}

	jwt, err := GithubJWT(privateKey.PrivateKey.Value, int64(*app.AppID), now)
	if err != nil {
		return "", err
	}

	switch kind {
	case TokenJWT:
		return jwt, nil
	case TokenInstallation:
		if app.InstallationID == nil {
			return "", errors.New("GitHub App has no installation id")
		}

		return githubInstallationToken(ctx, client, app, jwt, timeout)
	default:
		return "", fmt.Errorf("unsupported token type: %s", kind)
	}
}

// GithubInstallationToken is GithubToken for an installation access token.
func GithubInstallationToken(ctx context.Context, client *Client, app *models.GithubApp, key *models.PrivateKey, now time.Time, timeout time.Duration) (string, error) {
	return GithubToken(ctx, client, app, key, TokenInstallation, now, timeout)
}

func githubInstallationToken(ctx context.Context, client *Client, app *models.GithubApp, jwt string, timeout time.Duration) (string, error) {
	headers := http.Header{}
	headers.Set("Accept", "application/vnd.github.machine-man-preview+json")
	headers.Set("Authorization", "Bearer "+jwt)
	headers.Set("Content-Type", "application/json")

	url := fmt.Sprintf("%s/app/installations/%d/access_tokens", strings.TrimRight(app.APIURL, "/"), *app.InstallationID)
	response, err := client.do(ctx, callSpec{policy: retryTransient, linear: true, timeout: timeout}, http.MethodPost, url, headers, []byte("[]"))
	if err != nil {
		return "", fmt.Errorf("get the installation token of %s: %w", app.Name, err)
	}

	if !response.Successful() {
		if clockErr := GithubAssertClockInSync(response, client.now()); clockErr != nil {
			return "", clockErr
		}

		message, known := response.JSONStringMember("message")
		if !known {
			message = fmt.Sprintf("HTTP %d", response.StatusCode)
		}
		if message == "Not Found" {
			message = fmt.Sprintf("GitHub App installation %d was not found. Install the GitHub App again or update its installation ID.", *app.InstallationID)
		}

		return "", fmt.Errorf("Failed to get installation token for %s with error: %s", app.Name, message)
	}

	token := response.JSONString("token")
	if token == "" {
		return "", fmt.Errorf("get the installation token of %s: the answer carried no token", app.Name)
	}

	return token, nil
}

// GithubResult is the rate limit state and the decoded body of one API call.
type GithubResult struct {
	RateLimitRemaining string `json:"rate_limit_remaining"`
	RateLimitReset     string `json:"rate_limit_reset"`
	Data               any    `json:"data"`
}

// GithubAPI calls the GitHub REST API as the App, or without credentials for a
// public source. Reads retry a 5xx answer; a write never does.
func GithubAPI(ctx context.Context, client *Client, app *models.GithubApp, key *models.PrivateKey, endpoint, method string, data map[string]any, throwError bool, now time.Time, timeout time.Duration) (*GithubResult, error) {
	if app == nil {
		return nil, errors.New("Source is required for API calls")
	}

	lowerMethod := strings.ToLower(method)
	if lowerMethod == "" {
		lowerMethod = "get"
	}
	headers := http.Header{}
	headers.Set("Accept", "application/vnd.github.v3+json")
	if !app.IsPublic {
		token, err := GithubInstallationToken(ctx, client, app, key, now, timeout)
		if err != nil {
			return nil, err
		}
		headers.Set("Authorization", "Bearer "+token)
		headers.Set("X-GitHub-Api-Version", "2022-11-28")
	}

	var body []byte
	hasBody := lowerMethod == "post" || lowerMethod == "patch" || lowerMethod == "put"
	if hasBody {
		payload := any([]any{})
		if len(data) > 0 {
			payload = data
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode the GitHub request body: %w", err)
		}
		body = encoded
		headers.Set("Content-Type", "application/json")
	}

	spec := callSpec{policy: retryNone, timeout: timeout}
	if lowerMethod == "get" {
		spec.policy = retryTransient
		spec.linear = true
	}

	url := strings.TrimRight(app.APIURL, "/") + endpoint
	response, err := client.do(ctx, spec, strings.ToUpper(lowerMethod), url, headers, body)
	if err != nil {
		return nil, fmt.Errorf("call the GitHub API: %w", err)
	}

	if !response.Successful() && throwError {
		remaining := response.HeaderValue("X-RateLimit-Remaining")
		errorMessage, known := response.JSONStringMember("message")
		if !known {
			errorMessage = "no error message found"
		}

		return nil, fmt.Errorf(
			"GitHub API call failed:<br>Error: %s<br>Rate Limit Status:<br>- Remaining Calls: %s<br>- Reset Time: %s UTC",
			errorMessage, defaultString(remaining, "0"), formatUnixHeader(response.HeaderValue("X-RateLimit-Reset")),
		)
	}

	decoded := response.JSON()
	if decoded == nil {
		decoded = []any{}
	}

	return &GithubResult{
		RateLimitRemaining: response.HeaderValue("X-RateLimit-Remaining"),
		RateLimitReset:     response.HeaderValue("X-RateLimit-Reset"),
		Data:               decoded,
	}, nil
}

// GithubRateLimitMessage explains a rate-limited answer, or returns "" when the
// 403/429 is a missing permission instead.
func GithubRateLimitMessage(response *Response, now time.Time) string {
	if response.StatusCode != 403 && response.StatusCode != 429 {
		return ""
	}

	retryAfter := response.HeaderValue("Retry-After")
	reset := response.HeaderValue("X-RateLimit-Reset")
	errorMessage := response.JSONString("message")

	if response.HeaderValue("X-RateLimit-Remaining") != "0" &&
		!isNumeric(retryAfter) &&
		!strings.Contains(strings.ToLower(errorMessage), "rate limit") {
		return ""
	}

	var retryAt time.Time
	switch {
	case isNumeric(retryAfter):
		seconds, _ := strconv.ParseInt(retryAfter, 10, 64)
		retryAt = now.UTC().Add(time.Duration(seconds) * time.Second)
	case isNumeric(reset):
		seconds, _ := strconv.ParseInt(reset, 10, 64)
		retryAt = time.Unix(seconds, 0).UTC()
	default:
		retryAt = now.UTC().Add(time.Minute)
	}

	message := fmt.Sprintf(
		"GitHub API rate limit exceeded. Try again after %s UTC. See https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api.",
		retryAt.Format("2006-01-02 15:04:05"),
	)
	if requestID := response.HeaderValue("X-GitHub-Request-Id"); requestID != "" {
		message += " GitHub request ID: " + requestID + "."
	}

	return message
}

// GithubAssertClockInSync reports a clock difference GitHub rejects an App JWT
// for. The Date header of the failed answer shows it without another request.
func GithubAssertClockInSync(response *Response, now time.Time) error {
	date := response.HeaderValue("Date")
	if strings.TrimSpace(date) == "" {
		return nil
	}

	githubTime, err := http.ParseTime(date)
	if err != nil {
		return nil
	}

	serverTime := now.UTC()
	difference := math.Abs(serverTime.Sub(githubTime).Seconds())
	if difference <= 50 {
		return nil
	}

	return fmt.Errorf(
		"System time is out of sync with GitHub API time:<br>- System time: %s UTC<br>- GitHub time: %s UTC<br>- Difference: %d seconds<br>Please synchronize your system clock.",
		serverTime.Format("2006-01-02 15:04:05"),
		githubTime.UTC().Format("2006-01-02 15:04:05"),
		int(difference),
	)
}

// GithubAppSlug reads the App slug GitHub knows it by. It does not save the new
// name, which the caller does after it decides to keep it.
func GithubAppSlug(ctx context.Context, client *Client, app *models.GithubApp, key *models.PrivateKey, now time.Time) (string, error) {
	if app == nil || app.AppID == nil || *app.AppID == 0 || app.PrivateKeyID == nil || *app.PrivateKeyID == 0 {
		return "", nil
	}

	privateKey := GithubPrivateKey(app, key)
	if privateKey == nil || privateKey.PrivateKey == nil || privateKey.PrivateKey.Value == "" {
		return "", nil
	}

	jwt, err := GithubJWT(privateKey.PrivateKey.Value, int64(*app.AppID), now)
	if err != nil {
		return "", err
	}

	headers := http.Header{}
	headers.Set("Accept", "application/vnd.github+json")
	headers.Set("X-GitHub-Api-Version", "2022-11-28")
	headers.Set("Authorization", "Bearer "+jwt)

	url := strings.TrimRight(app.APIURL, "/") + "/app"
	response, err := client.do(ctx, callSpec{policy: retryNone}, http.MethodGet, url, headers, nil)
	if err != nil {
		return "", fmt.Errorf("read the GitHub App information: %w", err)
	}

	if !response.Successful() {
		if clockErr := GithubAssertClockInSync(response, now); clockErr != nil {
			return "", clockErr
		}

		message, known := response.JSONStringMember("message")
		if !known {
			message = "Failed to fetch GitHub App information."
		}

		return "", errors.New(message)
	}

	return response.JSONString("slug"), nil
}

// GithubInstallationPath builds the URL that installs the App. state is the
// random value the caller stores in its cache.
func GithubInstallationPath(app *models.GithubApp, state string) (string, error) {
	if app == nil {
		return "", errors.New("a GitHub App is required")
	}

	name := EncodeGithubPathSegment(kebab(app.Name))
	organization := NormalizeGithubOrganization(derefString(app.Organization))

	var path string
	switch {
	case IsGithubEnterpriseServerHost(app.HTMLURL):
		path = "github-apps/" + name
	case IsGheDotComHost(app.HTMLURL) && organization != "":
		path = "apps/" + EncodeGithubPathSegment(organization) + "/" + name
	default:
		path = "apps/" + name
	}

	return strings.TrimRight(app.HTMLURL, "/") + "/" + path + "/installations/new?state=" + url.QueryEscape(state), nil
}

// GithubPermissionsPath builds the URL of the App permission page.
func GithubPermissionsPath(app *models.GithubApp) string {
	if app == nil {
		return ""
	}

	name := EncodeGithubPathSegment(kebab(app.Name))
	organization := NormalizeGithubOrganization(derefString(app.Organization))

	if organization != "" {
		return strings.TrimRight(app.HTMLURL, "/") + "/organizations/" + EncodeGithubPathSegment(organization) + "/settings/apps/" + name + "/permissions"
	}

	return strings.TrimRight(app.HTMLURL, "/") + "/settings/apps/" + name + "/permissions"
}

// GithubRepositories is one page of the repositories an installation can reach.
type GithubRepositories struct {
	TotalCount   int   `json:"total_count"`
	Repositories []any `json:"repositories"`
}

// LoadGithubRepositoriesPage reads one page of the installation repositories.
func LoadGithubRepositoriesPage(ctx context.Context, client *Client, app *models.GithubApp, token string, page int) (*GithubRepositories, error) {
	headers := http.Header{}
	headers.Set("Accept", "application/vnd.github.v3+json")
	headers.Set("Authorization", "Bearer "+token)
	headers.Set("X-GitHub-Api-Version", "2022-11-28")

	url := fmt.Sprintf("%s/installation/repositories?per_page=100&page=%d", strings.TrimRight(app.APIURL, "/"), page)
	response, err := client.do(ctx, callSpec{policy: retryTransient}, http.MethodGet, url, headers, nil)
	if err != nil {
		return nil, fmt.Errorf("load the repositories of %s: %w", app.Name, err)
	}

	if response.StatusCode != http.StatusOK {
		reason := GithubRateLimitMessage(response, client.now())
		if reason == "" {
			message, known := response.JSONStringMember("message")
			if known {
				reason = message
			}
		}
		if reason == "" {
			reason = fmt.Sprintf("HTTP %d", response.StatusCode)
		}

		return nil, fmt.Errorf("Failed to load repositories for %s with error: %s", app.Name, reason)
	}

	var answer struct {
		TotalCount   int   `json:"total_count"`
		Repositories []any `json:"repositories"`
	}
	if err := decodeJSON(response.Body, &answer); err != nil {
		return nil, fmt.Errorf("decode the repositories of %s: %w", app.Name, err)
	}

	if answer.TotalCount == 0 || answer.Repositories == nil {
		answer.Repositories = []any{}
	}

	return &GithubRepositories{TotalCount: answer.TotalCount, Repositories: answer.Repositories}, nil
}

// GithubCommitRangeFiles lists the files a push changed. known is false when
// the compare API truncated the list, so the caller must not trust it.
func GithubCommitRangeFiles(ctx context.Context, client *Client, app *models.GithubApp, key *models.PrivateKey, owner, repo, before, after string, now time.Time) (files []string, known bool) {
	if app == nil {
		return []string{}, true
	}

	endpoint := fmt.Sprintf("/repos/%s/%s/compare/%s...%s", owner, repo, before, after)
	result, err := GithubAPI(ctx, client, app, key, endpoint, "get", nil, true, now, 0)
	if err != nil {
		return nil, false
	}

	entries, _ := jsonPath(result.Data, "files").([]any)
	if len(entries) >= 300 {
		return nil, false
	}

	seen := map[string]bool{}
	for _, entry := range entries {
		for _, field := range []string{"filename", "previous_filename"} {
			name, ok := jsonPath(entry, field).(string)
			if !ok || name == "" || seen[name] {
				continue
			}
			seen[name] = true
			files = append(files, name)
		}
	}

	if files == nil {
		files = []string{}
	}

	return files, true
}

// GithubCommitMessage reads the message of one commit. known is false when the
// commit or the API answer is missing.
func GithubCommitMessage(ctx context.Context, client *Client, app *models.GithubApp, key *models.PrivateKey, owner, repo, sha string, now time.Time) (string, bool) {
	if app == nil || owner == "" || repo == "" || sha == "" || sha == "HEAD" {
		return "", false
	}

	endpoint := fmt.Sprintf("/repos/%s/%s/commits/%s", owner, repo, sha)
	result, err := GithubAPI(ctx, client, app, key, endpoint, "get", nil, false, now, 0)
	if err != nil {
		return "", false
	}

	message, ok := jsonPath(result.Data, "commit", "message").(string)

	return message, ok
}

// GithubPullRequestFiles lists every file a pull request changed. known is
// false when the pull request has more pages than GitHub serves.
func GithubPullRequestFiles(ctx context.Context, client *Client, app *models.GithubApp, key *models.PrivateKey, owner, repo string, pullRequest int, now time.Time) (files []string, known bool) {
	const (
		perPage  = 100
		maxPages = 30
	)

	if app == nil {
		return []string{}, true
	}

	files = []string{}
	for page := 1; page <= maxPages; page++ {
		endpoint := fmt.Sprintf("/repos/%s/%s/pulls/%d/files?per_page=%d&page=%d", owner, repo, pullRequest, perPage, page)
		result, err := GithubAPI(ctx, client, app, key, endpoint, "get", nil, true, now, 0)
		if err != nil {
			return nil, false
		}

		entries, _ := result.Data.([]any)
		for _, entry := range entries {
			if name, ok := jsonPath(entry, "filename").(string); ok && name != "" {
				files = append(files, name)
			}
		}

		if len(entries) < perPage {
			return files, true
		}
	}

	return nil, false
}

func formatUnixHeader(value string) string {
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		seconds = 0
	}

	return time.Unix(seconds, 0).UTC().Format("2006-01-02 15:04:05")
}

func defaultString(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}

func isNumeric(value string) bool {
	if value == "" {
		return false
	}
	_, err := strconv.ParseFloat(value, 64)

	return err == nil
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
