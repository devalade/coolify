package secretmanagers

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

// Vault reads a KV v2 secret from HashiCorp Vault.
type Vault struct {
	BaseURL   string
	Token     string
	Namespace *string
	HTTP      *http.Client
}

// NewVault builds a client for a Vault instance. It validates the base URL
// before any call, like the PHP constructor.
func NewVault(ctx context.Context, baseURL, token string, namespace *string, timeout *int) (*Vault, error) {
	pin, err := ResolveExternalURL(ctx, baseURL, InstanceURLPolicy(ctx), SystemResolver)
	if err != nil {
		return nil, fmt.Errorf("validate the Vault base URL: %w", err)
	}

	return newVault(baseURL, token, namespace, timeout, nil, &pin), nil
}

func newVault(baseURL, token string, namespace *string, timeout *int, client *http.Client, pin *Pin) *Vault {
	if client == nil {
		client = newPinnedHTTPClient(timeoutOr(timeout, 5), timeoutOr(timeout, 10), pin)
	}

	return &Vault{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		Token:     token,
		Namespace: namespace,
		HTTP:      client,
	}
}

// Validate reports whether the token is valid, by looking up the token itself.
func (v *Vault) Validate(ctx context.Context) bool {
	response, err := send(ctx, v.client(), http.MethodGet, v.BaseURL+"/v1/auth/token/lookup-self", v.headers(), nil)

	return err == nil && response.Successful()
}

// FetchSecrets reads a KV v2 secret. A non-string value is stored as its JSON
// text.
func (v *Vault) FetchSecrets(ctx context.Context, mount, path string) (map[string]string, error) {
	mount = trimSlash(mount)
	path = trimSlash(path)

	response, err := send(ctx, v.client(), http.MethodGet, v.BaseURL+"/v1/"+mount+"/data/"+path, v.headers(), nil)
	if err != nil {
		return nil, err
	}

	body := response.JSON()
	if !response.Successful() {
		return nil, fmt.Errorf("Vault API error: %s", providerMessage(response, body, "errors"))
	}

	return stringMap(jsonField(body, "data", "data")), nil
}

func (v *Vault) client() *http.Client {
	if v.HTTP != nil {
		return v.HTTP
	}

	return http.DefaultClient
}

func (v *Vault) headers() http.Header {
	headers := http.Header{
		"Accept":        {"application/json"},
		"X-Vault-Token": {v.Token},
	}
	if v.Namespace != nil && filledString(*v.Namespace) {
		headers.Set("X-Vault-Namespace", *v.Namespace)
	}

	return headers
}
