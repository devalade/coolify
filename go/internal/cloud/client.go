// Package cloud ports the Coolify cloud provider services: the Hetzner,
// DigitalOcean, Vultr and Hostinger REST calls, their pagination, their retry
// rules, and the errors they report.
package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// HetznerBaseURL is the Hetzner Cloud API.
	HetznerBaseURL = "https://api.hetzner.cloud/v1"
	// DigitalOceanBaseURL is the DigitalOcean API.
	DigitalOceanBaseURL = "https://api.digitalocean.com/v2"
	// VultrBaseURL is the Vultr API.
	VultrBaseURL = "https://api.vultr.com/v2"
	// HostingerBaseURL is the Hostinger API.
	HostingerBaseURL = "https://developers.hostinger.com"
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

// JSON decodes the body. It returns nil when the body is not JSON.
func (r *Response) JSON() any {
	var value any
	if err := json.Unmarshal(r.Body, &value); err != nil {
		return nil
	}

	return value
}

func (r *Response) header(name string) string {
	if r == nil {
		return ""
	}

	return r.Header.Get(name)
}

// Client is the HTTP client the provider services share. PHP builds it from
// Laravel's Http facade with a 10 second connect timeout and a 30 second limit
// on the whole answer.
type Client struct {
	HTTP *http.Client
	// Now is the clock the rate limit delays read, where PHP calls time().
	Now func() time.Time
	// Sleep waits before a retry. Tests replace it so a recorded retry answers
	// at once.
	Sleep func(context.Context, time.Duration) error
}

// NewClient builds a client with the PHP timeouts.
func NewClient() *Client {
	transport := &http.Transport{
		DialContext: (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
	}

	return &Client{
		HTTP:  &http.Client{Timeout: 30 * time.Second, Transport: transport},
		Now:   time.Now,
		Sleep: sleepContext,
	}
}

func (c *Client) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}

	return c.Now()
}

func (c *Client) sleep(ctx context.Context, duration time.Duration) error {
	if duration <= 0 {
		return ctx.Err()
	}
	if c.Sleep == nil {
		return sleepContext(ctx, duration)
	}

	return c.Sleep(ctx, duration)
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) send(ctx context.Context, method, url string, headers http.Header, payload []byte) (*Response, error) {
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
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

	body, err := io.ReadAll(answer.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", method, url, err)
	}

	return &Response{StatusCode: answer.StatusCode, Header: answer.Header, Body: body}, nil
}

// doHetzner sends a Hetzner request with the PHP retry rules: a 429 and a
// read that failed with a 5xx or a timeout are sent again, while a failed POST
// is not, because it can still have created the server.
func (c *Client) doHetzner(ctx context.Context, method, url string, headers http.Header, payload []byte) (*Response, error) {
	const attempts = 3

	for attempt := 1; ; attempt++ {
		response, err := c.send(ctx, method, url, headers, payload)
		if err == nil && response.Successful() {
			return response, nil
		}

		if attempt == attempts || !hetznerRetryable(method, response, err) {
			return response, err
		}
		if err := c.sleep(ctx, hetznerDelay(c.now(), attempt, response)); err != nil {
			return nil, err
		}
	}
}

func hetznerRetryable(method string, response *Response, err error) bool {
	if response != nil && response.StatusCode == http.StatusTooManyRequests {
		return true
	}

	read := strings.EqualFold(method, http.MethodGet) || strings.EqualFold(method, http.MethodDelete)
	if err != nil {
		return read
	}

	return response.StatusCode >= 500 && read
}

func hetznerDelay(now time.Time, attempt int, response *Response) time.Duration {
	if response != nil && response.StatusCode == http.StatusTooManyRequests {
		if reset, ok := resetWait(now, response.header("RateLimit-Reset")); ok {
			return reset
		}
	}

	return time.Duration(attempt) * 100 * time.Millisecond
}

// doRequest is the DigitalOcean and Vultr retry rule: Laravel's retry()
// without a predicate sends any failed request again, a POST included.
func (c *Client) doRequest(ctx context.Context, method, url string, headers http.Header, payload []byte) (*Response, error) {
	const attempts = 3

	for attempt := 1; ; attempt++ {
		response, err := c.send(ctx, method, url, headers, payload)
		if err != nil {
			if attempt == attempts {
				return nil, err
			}
			if err := c.sleep(ctx, time.Duration(attempt)*100*time.Millisecond); err != nil {
				return nil, err
			}

			continue
		}
		if response.Successful() {
			return response, nil
		}
		if attempt == attempts {
			return response, nil
		}

		wait := time.Duration(attempt) * 100 * time.Millisecond
		if response.StatusCode == http.StatusTooManyRequests {
			if reset, ok := resetWait(c.now(), response.header("RateLimit-Reset")); ok {
				wait = reset
			}
		}
		if err := c.sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

// doHostinger retries a read that failed and any 5xx, and never resends a
// write that the API rejected, because Hostinger can charge for a VPS twice.
func (c *Client) doHostinger(ctx context.Context, method, url string, headers http.Header, payload []byte) (*Response, error) {
	attempts := 1
	if strings.EqualFold(method, http.MethodGet) {
		attempts = 3
	}

	for attempt := 1; ; attempt++ {
		response, err := c.send(ctx, method, url, headers, payload)
		if err == nil && response.Successful() {
			return response, nil
		}

		retryable := err != nil || response.StatusCode >= 500
		if attempt == attempts || !retryable {
			return response, err
		}
		if err := c.sleep(ctx, time.Duration(attempt)*100*time.Millisecond); err != nil {
			return nil, err
		}
	}
}

// resetWait returns the wait until a RateLimit-Reset instant, capped at 60
// seconds like PHP.
func resetWait(now time.Time, header string) (time.Duration, bool) {
	if header == "" {
		return 0, false
	}

	reset, err := strconv.ParseInt(header, 10, 64)
	if err != nil {
		return 0, false
	}

	seconds := reset - now.Unix()
	if seconds < 0 {
		seconds = 0
	}
	if seconds > 60 {
		seconds = 60
	}

	return time.Duration(seconds) * time.Second, true
}

// rateLimitError builds the PHP RateLimitException: the Retry-After header,
// else the time until RateLimit-Reset, else no wait.
func rateLimitError(response *Response, now time.Time) *RateLimitError {
	if retryAfter := response.header("Retry-After"); retryAfter != "" {
		seconds, _ := strconv.Atoi(retryAfter)

		return &RateLimitError{RetryAfter: &seconds}
	}
	if reset := response.header("RateLimit-Reset"); reset != "" {
		if seconds, ok := resetWait(now, reset); ok {
			value := int(seconds / time.Second)

			return &RateLimitError{RetryAfter: &value}
		}
	}

	return &RateLimitError{}
}

func encodeJSON(value any) ([]byte, error) {
	return json.Marshal(value)
}

func jsonField(value any, keys ...string) any {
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

func jsonMap(value any) map[string]any {
	object, _ := value.(map[string]any)

	return object
}

func jsonList(value any) []any {
	list, ok := value.([]any)
	if !ok {
		return []any{}
	}

	return list
}

func jsonString(value any) (string, bool) {
	text, ok := value.(string)

	return text, ok
}

// trueUnlessMissing ports ($value ?? true) === true: a missing or null value
// counts as true, and any other non-true value as false.
func trueUnlessMissing(value any) bool {
	if value == nil {
		return true
	}
	boolean, ok := value.(bool)

	return ok && boolean
}

// filled ports Laravel's filled(): false for nil, an empty string, an empty
// list, and an empty map.
func filled(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	default:
		return true
	}
}
