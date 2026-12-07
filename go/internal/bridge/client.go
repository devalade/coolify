package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// Client sends jobs to the other application. It is the Go side of a PHP job
// that Go owns the work for, and of a Go job that PHP must still run.
type Client struct {
	URL  string
	Key  *Key
	HTTP *http.Client
	// Tries is the number of sends of one envelope; every send keeps the id,
	// so a retry that reaches the receiver twice runs once.
	Tries int
	// Delay returns the wait before a retry. Tests set it to zero.
	Delay func(attempt int) time.Duration
	// Now defaults to time.Now.
	Now func() time.Time
}

// NewClient builds a client with a 30 second timeout and three tries.
func NewClient(url string, key *Key) *Client {
	return &Client{
		URL:   url,
		Key:   key,
		HTTP:  &http.Client{Timeout: 30 * time.Second},
		Tries: 3,
	}
}

// StatusError is a refusal that a retry does not change, such as a bad
// signature or an unknown job.
type StatusError struct {
	Job    string
	Status int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("bridge: %s was refused with HTTP %d: %s", e.Job, e.Status, e.Body)
}

// Dispatch sends an envelope and waits for the other application to take it.
func (c *Client) Dispatch(ctx context.Context, envelope Envelope) error {
	if c.Key == nil || c.URL == "" {
		return errors.New("bridge: the client has no key or URL")
	}

	body, err := envelope.Body()
	if err != nil {
		return err
	}

	tries := c.Tries
	if tries <= 0 {
		tries = 1
	}

	var lastErr error
	for attempt := 1; attempt <= tries; attempt++ {
		status, reply, err := c.send(ctx, body)
		if err != nil {
			lastErr = err
		} else {
			switch {
			case status < http.StatusMultipleChoices, status == http.StatusConflict:
				return nil
			case status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
				lastErr = &StatusError{Job: envelope.Job, Status: status, Body: reply}
			default:
				return &StatusError{Job: envelope.Job, Status: status, Body: reply}
			}
		}

		if attempt == tries {
			break
		}
		if err := wait(ctx, c.delay()(attempt)); err != nil {
			return err
		}
	}

	return fmt.Errorf("bridge: %s was not accepted after %d tries: %w", envelope.Job, tries, lastErr)
}

// DispatchJob builds an envelope and sends it. It returns the id a retry must
// reuse, and that the job sees as its idempotency key.
func (c *Client) DispatchJob(ctx context.Context, job string, payload any) (string, error) {
	envelope, err := NewEnvelope(job, payload, c.now())
	if err != nil {
		return "", err
	}
	if err := c.Dispatch(ctx, envelope); err != nil {
		return envelope.ID, err
	}

	return envelope.ID, nil
}

func (c *Client) send(ctx context.Context, body []byte) (int, string, error) {
	timestamp := c.now().Unix()

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(body))
	if err != nil {
		return 0, "", fmt.Errorf("build bridge request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(TimestampHeader, strconv.FormatInt(timestamp, 10))
	request.Header.Set(SignatureHeader, c.Key.Sign(timestamp, body))

	response, err := c.client().Do(request)
	if err != nil {
		return 0, "", fmt.Errorf("post bridge job: %w", err)
	}
	defer response.Body.Close()

	reply, err := io.ReadAll(io.LimitReader(response.Body, 4<<10))
	if err != nil {
		return 0, "", fmt.Errorf("read bridge reply: %w", err)
	}

	return response.StatusCode, string(reply), nil
}

func (c *Client) client() *http.Client {
	if c.HTTP == nil {
		return http.DefaultClient
	}

	return c.HTTP
}

func (c *Client) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}

	return c.Now()
}

func (c *Client) delay() func(int) time.Duration {
	if c.Delay != nil {
		return c.Delay
	}

	return func(attempt int) time.Duration {
		wait := 250 * time.Millisecond << (attempt - 1)
		if wait > 2*time.Second {
			wait = 2 * time.Second
		}

		return wait
	}
}

func wait(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
