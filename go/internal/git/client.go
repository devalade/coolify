// Package git ports the PHP git provider helpers: the GitHub App JWT and
// installation tokens, the GitHub, GitLab and Gitea REST calls, and the URL
// rules for GitHub Enterprise hosts.
package git

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"app/internal/netpolicy"
)

// Response is one provider answer, read whole so a retry can resend the body.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// Successful reports a 2xx answer.
func (r *Response) Successful() bool {
	return r.StatusCode >= 200 && r.StatusCode < 300
}

// HeaderValue returns the first value of a header, or "" when it is absent.
func (r *Response) HeaderValue(name string) string {
	return r.Header.Get(name)
}

// JSON decodes the body. It returns nil when the body is not JSON.
func (r *Response) JSON() any {
	var value any
	if err := json.Unmarshal(r.Body, &value); err != nil {
		return nil
	}

	return value
}

// JSONString returns a string field of a JSON object body, or "" when the body
// is not JSON or the field is missing.
func (r *Response) JSONString(field string) string {
	value, _ := r.JSONStringMember(field)

	return value
}

// JSONStringMember returns a string field and whether the answer holds it. A
// field that is present but null reports true with an empty string, as
// data_get() does.
func (r *Response) JSONStringMember(field string) (string, bool) {
	object, ok := r.JSON().(map[string]any)
	if !ok {
		return "", false
	}
	value, present := object[field]
	if !present {
		return "", false
	}
	text, _ := value.(string)

	return text, true
}

// Client is the HTTP client the provider helpers share. PHP builds it from
// Laravel's Http facade with a 10 second connect timeout and a 30 second
// limit on the whole answer.
type Client struct {
	HTTP *http.Client
	// Tries is the number of attempts of a retried request, 3 like PHP.
	Tries int
	// Delay is the wait before a retry. PHP waits attempt*1000ms for GitHub
	// and a flat 200ms for GitLab and Gitea, which linear selects.
	Delay func(attempt int, linear bool) time.Duration
	// Now is the clock the helpers read where PHP calls now().
	Now func() time.Time
}

// maxRedirects is the number of redirects a request follows, like PHP.
const maxRedirects = 5

// NewClient builds a client with the PHP timeouts and retry waits. As
// Http::GitSource does, it checks the address of every connection against the
// instance policy (netpolicy) and dials only a checked address, and it follows
// redirects only inside the origin of the request: the check covers one host.
func NewClient() *Client {
	return newClient(nil)
}

func newClient(lookup netpolicy.Lookup) *Client {
	transport := &http.Transport{
		DialContext: netpolicy.DialContext(&net.Dialer{Timeout: 10 * time.Second}, lookup),
	}

	return &Client{
		HTTP: &http.Client{
			Timeout:       30 * time.Second,
			Transport:     transport,
			CheckRedirect: sameOriginRedirect,
		},
		Tries: 3,
		Delay: func(attempt int, linear bool) time.Duration {
			if linear {
				return time.Duration(attempt) * time.Second
			}

			return 200 * time.Millisecond
		},
		Now: time.Now,
	}
}

// sameOriginRedirect refuses a redirect to another scheme, host, or port, and
// stops after five redirects. A token or client secret in the request must
// never follow a redirect to a host the policy did not check.
func sameOriginRedirect(request *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	first := via[0].URL
	if origin(first.Scheme, first.Host) != origin(request.URL.Scheme, request.URL.Host) {
		return fmt.Errorf("refused a redirect to another host (%s://%s)", request.URL.Scheme, request.URL.Host)
	}

	return nil
}

func origin(scheme, host string) string {
	scheme = strings.ToLower(scheme)
	host = strings.ToLower(host)
	if !strings.Contains(host[strings.LastIndex(host, "]")+1:], ":") {
		switch scheme {
		case "https":
			host += ":443"
		case "http":
			host += ":80"
		}
	}

	return scheme + "://" + host
}

func (c *Client) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}

	return c.Now()
}

type retryPolicy int

const (
	// retryNone sends one request. PHP retries only reads and token requests,
	// because a repeated POST could create a second pull request comment.
	retryNone retryPolicy = iota
	// retryTransient repeats a connection failure or a 5xx answer, which is
	// isTransientGithubFailure().
	retryTransient
	// retryAllFailures repeats any failed answer, which is what the GitLab and
	// Gitea calls pass to retry().
	retryAllFailures
)

type callSpec struct {
	policy  retryPolicy
	linear  bool
	timeout time.Duration
}

func (c *Client) do(ctx context.Context, spec callSpec, method, url string, headers http.Header, body []byte) (*Response, error) {
	attempts := 1
	if spec.policy != retryNone {
		attempts = c.Tries
		if attempts <= 0 {
			attempts = 3
		}
	}

	for attempt := 1; attempt <= attempts; attempt++ {
		response, err := c.once(ctx, spec, method, url, headers, body)
		if err != nil {
			if attempt == attempts {
				return nil, err
			}
			if err := c.sleep(ctx, c.delay(attempt, spec.linear)); err != nil {
				return nil, err
			}

			continue
		}

		if response.Successful() {
			return response, nil
		}

		retryable := response.StatusCode >= 500
		if spec.policy == retryAllFailures {
			retryable = true
		}
		if !retryable || attempt == attempts {
			return response, nil
		}
		if err := c.sleep(ctx, c.delay(attempt, spec.linear)); err != nil {
			return nil, err
		}
	}

	return nil, fmt.Errorf("%s %s: no attempt was made", method, url)
}

func (c *Client) once(ctx context.Context, spec callSpec, method, url string, headers http.Header, body []byte) (*Response, error) {
	if spec.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.timeout)
		defer cancel()
	}

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}

	request, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, fmt.Errorf("build %s %s: %w", method, url, err)
	}
	for name, values := range headers {
		request.Header[name] = values
	}

	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}

	answer, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, url, err)
	}
	defer answer.Body.Close()

	payload, err := io.ReadAll(answer.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", method, url, err)
	}

	return &Response{StatusCode: answer.StatusCode, Header: answer.Header, Body: payload}, nil
}

func (c *Client) delay(attempt int, linear bool) time.Duration {
	if c.Delay == nil {
		if linear {
			return time.Duration(attempt) * time.Second
		}

		return 200 * time.Millisecond
	}

	return c.Delay(attempt, linear)
}

func (c *Client) sleep(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}

	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// jsonPath walks a decoded JSON value by object keys.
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

func decodeJSON(body []byte, target any) error {
	if len(body) == 0 {
		return nil
	}

	return json.Unmarshal(body, target)
}

// branchOf ports data_get($project, 'default_branch', 'main'): a missing key
// gives "main", while an explicit null stays null.
func branchOf(raw json.RawMessage) *string {
	if len(raw) == 0 {
		fallback := "main"

		return &fallback
	}
	if string(raw) == "null" {
		return nil
	}

	var branch string
	if err := json.Unmarshal(raw, &branch); err != nil {
		return nil
	}

	return &branch
}
