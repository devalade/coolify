package stripe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is the Stripe API endpoint.
const DefaultBaseURL = "https://api.stripe.com"

// Client is a minimal Stripe REST client: form-encoded requests, an optional
// idempotency key, and typed decoding of the fields Coolify reads.
type Client struct {
	APIKey            string
	BaseURL           string
	HTTP              *http.Client
	MaxNetworkRetries int
}

// NewClient returns a client for the Stripe API.
func NewClient(apiKey string) *Client {
	return &Client{
		APIKey:            apiKey,
		BaseURL:           DefaultBaseURL,
		HTTP:              &http.Client{Timeout: 30 * time.Second},
		MaxNetworkRetries: 2,
	}
}

// APIError is the error body Stripe returns for a rejected request.
type APIError struct {
	Status  int
	Type    string
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("stripe returned status %d", e.Status)
	}

	return fmt.Sprintf("stripe returned status %d: %s", e.Status, e.Message)
}

// IsResourceMissing reports whether Stripe rejected the request because the
// object does not exist.
func IsResourceMissing(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}

	return apiErr.Code == "resource_missing" || apiErr.Status == http.StatusNotFound
}

// IsAPIError reports whether Stripe answered with an error body.
func IsAPIError(err error) bool {
	var apiErr *APIError

	return errors.As(err, &apiErr)
}

// Get performs a GET request on a path such as /v1/customers/cus_1.
func (c *Client) Get(ctx context.Context, path string, params url.Values, out any) error {
	return c.do(ctx, http.MethodGet, path, params, "", out)
}

// Post performs a POST request and decodes the response into out. An empty
// idempotencyKey sends no Idempotency-Key header.
func (c *Client) Post(ctx context.Context, path string, params url.Values, idempotencyKey string, out any) error {
	return c.do(ctx, http.MethodPost, path, params, idempotencyKey, out)
}

// Delete performs a DELETE request and decodes the response into out.
func (c *Client) Delete(ctx context.Context, path string, params url.Values, out any) error {
	return c.do(ctx, http.MethodDelete, path, params, "", out)
}

// GetAll lists every page of a path, following starting_after. id reads the
// object id a page ends on.
func GetAll[T any](ctx context.Context, c *Client, path string, params url.Values, id func(T) string) ([]T, error) {
	var all []T
	after := ""
	for {
		page := url.Values{}
		for key, values := range params {
			page[key] = append([]string(nil), values...)
		}
		if after != "" {
			page.Set("starting_after", after)
		}

		var response list[T]
		if err := c.Get(ctx, path, page, &response); err != nil {
			return nil, err
		}
		all = append(all, response.Data...)
		if !response.HasMore || len(response.Data) == 0 {
			return all, nil
		}
		after = id(response.Data[len(response.Data)-1])
	}
}

func (c *Client) do(ctx context.Context, method, path string, params url.Values, idempotencyKey string, out any) error {
	if strings.TrimSpace(c.APIKey) == "" {
		return errors.New("stripe: the API key is empty")
	}

	base := c.BaseURL
	if base == "" {
		base = DefaultBaseURL
	}
	endpoint := strings.TrimRight(base, "/") + path

	if method == http.MethodGet && len(params) > 0 {
		endpoint += "?" + params.Encode()
	}

	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}

	attempts := c.MaxNetworkRetries + 1
	if attempts < 1 {
		attempts = 1
	}

	var lastErr error
	for attempt := range attempts {
		request, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
		if err != nil {
			return fmt.Errorf("build stripe request %s %s: %w", method, path, err)
		}
		request.Header.Set("Authorization", "Bearer "+c.APIKey)
		request.Header.Set("Stripe-Version", "2024-06-20")
		if method != http.MethodGet {
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Body = io.NopCloser(strings.NewReader(params.Encode()))
		}
		if idempotencyKey != "" {
			request.Header.Set("Idempotency-Key", idempotencyKey)
		}

		response, err := client.Do(request)
		if err != nil {
			lastErr = fmt.Errorf("send stripe request %s %s: %w", method, path, err)
			if ctx.Err() != nil {
				return lastErr
			}
			if attempt+1 < attempts {
				if err := sleepBeforeRetry(ctx, attempt); err != nil {
					return lastErr
				}
				continue
			}

			return lastErr
		}

		payload, readErr := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if readErr != nil {
			return fmt.Errorf("read stripe response %s %s: %w", method, path, readErr)
		}

		if response.StatusCode >= 200 && response.StatusCode < 300 {
			if out == nil || len(payload) == 0 {
				return nil
			}
			if err := json.Unmarshal(payload, out); err != nil {
				return fmt.Errorf("decode stripe response %s %s: %w", method, path, err)
			}

			return nil
		}

		apiErr := decodeAPIError(response.StatusCode, payload)
		if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			lastErr = apiErr
			if attempt+1 < attempts {
				if err := sleepBeforeRetry(ctx, attempt); err != nil {
					return apiErr
				}
				continue
			}
		}

		return apiErr
	}

	return lastErr
}

func decodeAPIError(status int, payload []byte) *APIError {
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return &APIError{Status: status, Message: strings.TrimSpace(string(payload))}
	}

	return &APIError{
		Status:  status,
		Type:    body.Error.Type,
		Code:    body.Error.Code,
		Message: body.Error.Message,
	}
}

func sleepBeforeRetry(ctx context.Context, attempt int) error {
	delay := time.Duration(attempt+1) * 200 * time.Millisecond
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
