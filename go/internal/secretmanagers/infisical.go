package secretmanagers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// InfisicalDefaultBaseURL is the hosted Infisical API root.
const InfisicalDefaultBaseURL = "https://app.infisical.com"

// Infisical reads the secrets of one project environment with a universal auth
// machine identity.
type Infisical struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	HTTP         *http.Client
}

// NewInfisical builds a client for a self-hosted or hosted Infisical. It
// validates the base URL before any call, like the PHP constructor.
func NewInfisical(ctx context.Context, baseURL, clientID, clientSecret string, timeout *int) (*Infisical, error) {
	pin, err := ResolveExternalURL(ctx, baseURL, InstanceURLPolicy(ctx), SystemResolver)
	if err != nil {
		return nil, fmt.Errorf("validate the Infisical base URL: %w", err)
	}

	return newInfisical(baseURL, clientID, clientSecret, timeout, nil, &pin), nil
}

func newInfisical(baseURL, clientID, clientSecret string, timeout *int, client *http.Client, pin *Pin) *Infisical {
	if client == nil {
		client = newPinnedHTTPClient(timeoutOr(timeout, 5), timeoutOr(timeout, 10), pin)
	}

	return &Infisical{
		BaseURL:      strings.TrimRight(baseURL, "/"),
		ClientID:     clientID,
		ClientSecret: clientSecret,
		HTTP:         client,
	}
}

// Validate reports whether the machine identity can log in.
func (s *Infisical) Validate(ctx context.Context) bool {
	_, err := s.login(ctx)

	return err == nil
}

// FetchSecrets reads the secrets of a project environment, folding in the
// imported folders the way `infisical export` does: a later import overrides an
// earlier one, and the folder's own secrets override all imports. An empty
// secret path reads the root.
func (s *Infisical) FetchSecrets(ctx context.Context, projectID, environment, secretPath string) (map[string]string, error) {
	token, err := s.login(ctx)
	if err != nil {
		return nil, err
	}
	if !phpTruthyString(secretPath) {
		secretPath = "/"
	}

	query := url.Values{
		"projectId":              {projectID},
		"environment":            {environment},
		"secretPath":             {secretPath},
		"includeImports":         {"true"},
		"expandSecretReferences": {"true"},
		"viewSecretValue":        {"true"},
	}
	response, err := send(ctx, s.client(), http.MethodGet, s.BaseURL+"/api/v4/secrets?"+query.Encode(), s.headers(token), nil)
	if err != nil {
		return nil, err
	}

	// Older self-hosted instances only expose the v3 endpoint.
	if response.StatusCode == http.StatusNotFound {
		legacyQuery := url.Values{
			"workspaceId":            {projectID},
			"environment":            {environment},
			"secretPath":             {secretPath},
			"include_imports":        {"true"},
			"expandSecretReferences": {"true"},
			"viewSecretValue":        {"true"},
		}
		response, err = send(ctx, s.client(), http.MethodGet, s.BaseURL+"/api/v3/secrets/raw?"+legacyQuery.Encode(), s.headers(token), nil)
		if err != nil {
			return nil, err
		}
	}

	body := response.JSON()
	if !response.Successful() {
		message, ok := stringField(body, "message")
		if !ok {
			message = fmt.Sprintf("HTTP %d", response.StatusCode)
		}

		return nil, fmt.Errorf("Infisical API error: %s", message)
	}

	return mergeInfisicalSecrets(body), nil
}

func (s *Infisical) login(ctx context.Context) (string, error) {
	payload, err := encodeJSONBody(map[string]string{
		"clientId":     s.ClientID,
		"clientSecret": s.ClientSecret,
	})
	if err != nil {
		return "", fmt.Errorf("encode the Infisical login: %w", err)
	}

	response, err := send(ctx, s.client(), http.MethodPost, s.BaseURL+"/api/v1/auth/universal-auth/login", http.Header{"Accept": {"application/json"}, "Content-Type": {"application/json"}}, payload)
	if err != nil {
		return "", err
	}

	body := response.JSON()
	accessToken, _ := stringField(body, "accessToken")
	if !response.Successful() || strings.TrimSpace(accessToken) == "" {
		message, ok := stringField(body, "message")
		if !ok {
			message = fmt.Sprintf("HTTP %d", response.StatusCode)
		}

		return "", fmt.Errorf("Infisical login failed: %s", message)
	}

	return accessToken, nil
}

func (s *Infisical) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}

	return http.DefaultClient
}

func (s *Infisical) headers(token string) http.Header {
	return http.Header{
		"Accept":        {"application/json"},
		"Authorization": {"Bearer " + token},
	}
}

// mergeInfisicalSecrets applies each imported folder, then the folder itself.
func mergeInfisicalSecrets(body any) map[string]string {
	merged := map[string]string{}

	imports, _ := jsonField(body, "imports").([]any)
	for _, item := range imports {
		for key, value := range infisicalKeyValues(jsonField(item, "secrets")) {
			merged[key] = value
		}
	}
	for key, value := range infisicalKeyValues(jsonField(body, "secrets")) {
		merged[key] = value
	}

	return merged
}

func infisicalKeyValues(secrets any) map[string]string {
	list, ok := secrets.([]any)
	if !ok {
		return map[string]string{}
	}

	values := make(map[string]string, len(list))
	for _, item := range list {
		key := phpString(jsonField(item, "secretKey"))
		values[key] = phpString(jsonField(item, "secretValue"))
	}

	return values
}
