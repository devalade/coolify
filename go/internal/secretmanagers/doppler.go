package secretmanagers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DopplerBaseURL is the Doppler API root.
const DopplerBaseURL = "https://api.doppler.com"

// Doppler reads the secrets of a Doppler config with a service or service
// account token.
type Doppler struct {
	Token string
	HTTP  *http.Client
}

// NewDoppler builds a client with the PHP timeouts. The token decides its own
// scope, so the constructor validates nothing.
func NewDoppler(token string) *Doppler {
	return &Doppler{
		Token: token,
		HTTP:  newHTTPClient(10*time.Second, 30*time.Second),
	}
}

// Validate reports whether the token is accepted. Doppler's /v3/me answer
// carries the token's identity.
func (d *Doppler) Validate(ctx context.Context) bool {
	response, err := send(ctx, d.client(), http.MethodGet, DopplerBaseURL+"/v3/me", d.headers(), nil)

	return err == nil && response.Successful()
}

// FetchSecrets downloads every secret of a config. A service token is pinned to
// one config, so project and config stay empty for it. A non-string value is
// stored as its JSON text.
func (d *Doppler) FetchSecrets(ctx context.Context, project, config string) (map[string]string, error) {
	query := url.Values{"format": {"json"}}
	if filledString(project) {
		query.Set("project", project)
	}
	if filledString(config) {
		query.Set("config", config)
	}

	response, err := send(ctx, d.client(), http.MethodGet, DopplerBaseURL+"/v3/configs/config/secrets/download?"+query.Encode(), d.headers(), nil)
	if err != nil {
		return nil, err
	}

	body := response.JSON()
	if !response.Successful() {
		return nil, fmt.Errorf("Doppler API error: %s", providerMessage(response, body, "messages"))
	}

	return stringMap(body), nil
}

func (d *Doppler) client() *http.Client {
	if d.HTTP != nil {
		return d.HTTP
	}

	return http.DefaultClient
}

func (d *Doppler) headers() http.Header {
	return http.Header{
		"Accept":        {"application/json"},
		"Authorization": {"Bearer " + d.Token},
	}
}

// stringMap keeps a string value as it is and stores any other value as its
// JSON text, as the PHP clients do.
func stringMap(body any) map[string]string {
	object, ok := body.(map[string]any)
	if !ok {
		return map[string]string{}
	}

	secrets := make(map[string]string, len(object))
	for key, value := range object {
		if text, ok := value.(string); ok {
			secrets[key] = text

			continue
		}
		secrets[key] = phpJSONEncode(value)
	}

	return secrets
}

// filledString is Laravel's filled(): false for a nil, an empty, or a
// whitespace-only string. "0" is filled, unlike PHP's empty().
func filledString(value string) bool {
	return strings.TrimSpace(value) != ""
}

// phpTruthyString is PHP's `$value ?: fallback`: false for "" and "0".
func phpTruthyString(value string) bool {
	return value != "" && value != "0"
}

// trimSlash is PHP's trim($value, '/').
func trimSlash(value string) string {
	return strings.Trim(value, "/")
}
