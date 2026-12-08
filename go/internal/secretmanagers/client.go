// Package secretmanagers ports Coolify's remote secret manager support: the
// Doppler, Infisical and Vault clients, the source that a linked resource
// reads, and the rules that guard a link and its {{vault.KEY}} variables.
//
// Secret values live only in memory. A caller offers key names to the UI and
// imports references; it never stores or returns a value.
package secretmanagers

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

// Response is one answer of a secret manager, read whole so the caller can
// report the provider message.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// Successful reports a 2xx answer.
func (r *Response) Successful() bool {
	return r.StatusCode >= 200 && r.StatusCode < 300
}

// JSON decodes the body. It returns nil when the body is empty or not JSON.
func (r *Response) JSON() any {
	if len(r.Body) == 0 {
		return nil
	}

	var value any
	if err := json.Unmarshal(r.Body, &value); err != nil {
		return nil
	}

	return value
}

// send performs one request. PHP's Http facade sends the same headers and
// reads the answer whole.
func send(ctx context.Context, client *http.Client, method, rawURL string, headers http.Header, payload []byte) (*Response, error) {
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}

	request, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return nil, fmt.Errorf("build %s %s: %w", method, rawURL, err)
	}
	for name, values := range headers {
		request.Header[name] = values
	}

	if client == nil {
		client = http.DefaultClient
	}

	answer, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, redactedURL(rawURL), err)
	}
	defer answer.Body.Close()

	body, err := io.ReadAll(answer.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s %s: %w", method, redactedURL(rawURL), err)
	}

	return &Response{StatusCode: answer.StatusCode, Header: answer.Header, Body: body}, nil
}

// newHTTPClient builds a client with the PHP connect and total timeouts.
func newHTTPClient(connect, total time.Duration) *http.Client {
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: connect}).DialContext,
		TLSHandshakeTimeout:   connect,
		ExpectContinueTimeout: time.Second,
	}

	return &http.Client{Timeout: total, Transport: transport}
}

// newPinnedHTTPClient builds the client of a self-hosted provider: redirects
// are refused, and the validated host connects only to the addresses the
// external URL check approved, as PHP's CURLOPT_RESOLVE pin does.
func newPinnedHTTPClient(connect, total time.Duration, pin *Pin) *http.Client {
	dialer := &net.Dialer{Timeout: connect}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil || pin == nil || len(pin.Addresses) == 0 || !strings.EqualFold(host, pin.Host) {
				return dialer.DialContext(ctx, network, addr)
			}

			var lastError error
			for _, address := range pin.Addresses {
				connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.String(), port))
				if err == nil {
					return connection, nil
				}
				lastError = err
			}

			return nil, lastError
		},
		TLSHandshakeTimeout:   connect,
		ExpectContinueTimeout: time.Second,
	}

	return &http.Client{
		Timeout:   total,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func timeoutOr(seconds *int, fallback int) time.Duration {
	value := fallback
	if seconds != nil {
		value = *seconds
	}

	return time.Duration(value) * time.Second
}

// encodeJSONBody is Laravel's JSON request body: no HTML escaping, and no
// trailing newline.
func encodeJSONBody(value any) ([]byte, error) {
	buffer := &bytes.Buffer{}
	encoder := json.NewEncoder(buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}

	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}

// jsonField reads data_get() on a decoded body, returning nil when a segment is
// missing.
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

// firstListString reads the first string of a list field, as data_get's
// "messages.0" does.
func firstListString(value any, field string) (string, bool) {
	list, ok := jsonField(value, field).([]any)
	if !ok || len(list) == 0 {
		return "", false
	}

	text, ok := list[0].(string)

	return text, ok
}

// stringField reads a string field, as data_get's "message" does.
func stringField(value any, field string) (string, bool) {
	text, ok := jsonField(value, field).(string)

	return text, ok
}

// providerMessage is PHP's `$response->json('messages.0') ?? 'HTTP '.$status`.
func providerMessage(response *Response, body any, field string) string {
	if message, ok := firstListString(body, field); ok {
		return message
	}

	return fmt.Sprintf("HTTP %d", response.StatusCode)
}

// phpJSONEncode is json_encode() for a non-string secret value: PHP escapes
// forward slashes and does not HTML-escape.
func phpJSONEncode(value any) string {
	encoded, err := encodeJSONBody(value)
	if err != nil {
		return "null"
	}

	return strings.ReplaceAll(string(encoded), "/", `\/`)
}

// phpString is PHP's (string) cast for a decoded JSON value. Infisical's
// secretValue is cast this way, while Doppler and Vault JSON-encode a
// non-string instead.
func phpString(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case bool:
		if value {
			return "1"
		}

		return ""
	case float64:
		return formatPHPFloat(value)
	case json.Number:
		return value.String()
	case []any, map[string]any:
		// PHP casts an array to the literal "Array".
		return "Array"
	default:
		return fmt.Sprint(value)
	}
}

func formatPHPFloat(value float64) string {
	return strconv.FormatFloat(value, 'G', 14, 64)
}

// settingString reads a settings entry as PHP does: a missing key takes the
// default, while a null value becomes the empty string.
func settingString(settings map[string]any, key, fallback string) string {
	if settings == nil {
		return fallback
	}

	value, ok := settings[key]
	if !ok {
		return fallback
	}

	return phpString(value)
}

// optionalSetting returns a pointer only for a non-empty string, like a
// nullable PHP argument that filled() then tests.
func optionalSetting(settings map[string]any, key string) *string {
	if settings == nil {
		return nil
	}

	value := phpString(settings[key])
	if strings.TrimSpace(value) == "" {
		return nil
	}

	return &value
}

// redactedURL names a request in an error without its query, which can hold a
// secret path or token.
func redactedURL(rawURL string) string {
	index := strings.IndexAny(rawURL, "?#")
	if index < 0 {
		return rawURL
	}

	return rawURL[:index]
}
