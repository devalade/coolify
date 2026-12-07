package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultResendBaseURL is the Resend API endpoint.
const DefaultResendBaseURL = "https://api.resend.com"

// ResendConfig is the Resend API client. BaseURL and Client are optional; the
// defaults are the public API and a client with a 30 second timeout.
type ResendConfig struct {
	APIKey  string
	BaseURL string
	Client  *http.Client
}

// ResendTransport sends mail through the Resend API.
type ResendTransport struct {
	Config ResendConfig
}

// ResendError is the error body Resend returns for a rejected email.
type ResendError struct {
	StatusCode int    `json:"status_code"`
	Name       string `json:"name"`
	Message    string `json:"message"`
}

func (e *ResendError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("resend rejected the email with status %d", e.StatusCode)
	}

	return fmt.Sprintf("resend rejected the email with status %d: %s", e.StatusCode, e.Message)
}

// NewResendTransport validates the API key and returns the transport.
func NewResendTransport(cfg ResendConfig) (*ResendTransport, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("mail: resend api key is empty")
	}

	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultResendBaseURL
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 30 * time.Second}
	}

	return &ResendTransport{Config: cfg}, nil
}

// Send posts the message to the Resend emails endpoint.
func (t *ResendTransport) Send(ctx context.Context, msg Message) error {
	if err := msg.validate(); err != nil {
		return err
	}

	body, err := json.Marshal(resendRequest{
		From:    msg.From.String(),
		To:      addressEmails(msg.To),
		Cc:      addressEmails(msg.Cc),
		Bcc:     addressEmails(msg.Bcc),
		ReplyTo: replyTo(msg),
		Subject: msg.Subject,
		HTML:    msg.HTML,
		Text:    msg.Text,
	})
	if err != nil {
		return fmt.Errorf("encode resend request: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(t.Config.BaseURL, "/")+"/emails", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build resend request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+t.Config.APIKey)
	request.Header.Set("Content-Type", "application/json")

	response, err := t.Config.Client.Do(request)
	if err != nil {
		return fmt.Errorf("send resend request: %w", err)
	}
	defer response.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read resend response: %w", err)
	}

	if response.StatusCode < 200 || response.StatusCode > 299 {
		apiError := &ResendError{StatusCode: response.StatusCode}
		if err := json.Unmarshal(payload, apiError); err != nil || apiError.Message == "" {
			apiError.Message = strings.TrimSpace(string(payload))
		}

		return apiError
	}

	var accepted struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(payload, &accepted); err != nil {
		return fmt.Errorf("decode resend response: %w", err)
	}
	if accepted.ID == "" {
		return errors.New("mail: resend did not return an email id")
	}

	return nil
}

type resendRequest struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Cc      []string `json:"cc,omitempty"`
	Bcc     []string `json:"bcc,omitempty"`
	ReplyTo string   `json:"reply_to,omitempty"`
	Subject string   `json:"subject"`
	HTML    string   `json:"html,omitempty"`
	Text    string   `json:"text,omitempty"`
}

func addressEmails(addresses []Address) []string {
	emails := make([]string, 0, len(addresses))
	for _, address := range addresses {
		if address.Email != "" {
			emails = append(emails, address.Email)
		}
	}

	return emails
}

func replyTo(msg Message) string {
	if msg.ReplyTo == nil || msg.ReplyTo.Email == "" {
		return ""
	}

	return msg.ReplyTo.Email
}
