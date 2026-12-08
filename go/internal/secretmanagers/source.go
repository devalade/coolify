package secretmanagers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"app/models"
)

// ErrTokenTeamMismatch reports a link whose token belongs to another team than
// its resource.
var ErrTokenTeamMismatch = errors.New("The secret manager token does not belong to the team of this resource.")

// Source is the secret manager source of a resource: the provider and token of
// the linked integration token, the token metadata, and the settings stored on
// the link. Secret values are returned to the caller and never stored.
type Source struct {
	Provider       string
	Token          string
	Metadata       map[string]any
	Settings       map[string]any
	TeamID         int64
	ResourceTeamID *int64

	// HTTP overrides the transport of the service this source builds. A nil
	// client uses the PHP timeouts.
	HTTP *http.Client
	// CheckBaseURL overrides the external URL check of a self-hosted provider.
	// A nil check reads the instance allowlist and the system resolver.
	CheckBaseURL func(ctx context.Context, baseURL string) error
}

// SourceFor builds a source from a link's token and settings. The token must
// have been loaded with its metadata.
func SourceFor(token *models.IntegrationToken, settings map[string]any, resourceTeamID *int64) Source {
	source := Source{
		Settings:       settings,
		ResourceTeamID: resourceTeamID,
	}
	if token == nil {
		return source
	}

	source.Provider = token.Provider
	source.Token = token.Token.Value
	source.TeamID = token.TeamID
	if token.Metadata != nil {
		if metadata, ok := token.Metadata.V.(map[string]any); ok {
			source.Metadata = metadata
		}
	}

	return source
}

// KeyNames returns the sorted key names of the remote secrets. The values are
// discarded, so the UI can offer the names without storing a secret.
func (s Source) KeyNames(ctx context.Context) ([]string, error) {
	secrets, err := s.FetchSecrets(ctx)
	if err != nil {
		return nil, err
	}

	keys := make([]string, 0, len(secrets))
	for key := range secrets {
		keys = append(keys, key)
	}
	slices.Sort(keys)

	return keys, nil
}

// FetchSecrets reads every secret of the source.
func (s Source) FetchSecrets(ctx context.Context) (map[string]string, error) {
	if s.ResourceTeamID == nil || s.TeamID != *s.ResourceTeamID {
		return nil, ErrTokenTeamMismatch
	}

	switch s.Provider {
	case models.IntegrationProviderDoppler:
		doppler := NewDoppler(s.Token)
		if s.HTTP != nil {
			doppler.HTTP = s.HTTP
		}

		return doppler.FetchSecrets(ctx, settingString(s.Settings, "project", ""), settingString(s.Settings, "config", ""))
	case models.IntegrationProviderInfisical:
		baseURL := settingString(s.Metadata, "base_url", InfisicalDefaultBaseURL)
		pin, err := s.baseURLPin(ctx, baseURL)
		if err != nil {
			return nil, err
		}

		service := newInfisical(baseURL, settingString(s.Metadata, "client_id", ""), s.Token, models.RequestTimeout(s.Metadata), s.HTTP, pin)

		return service.FetchSecrets(
			ctx,
			settingString(s.Settings, "project_id", ""),
			settingString(s.Settings, "environment", ""),
			settingString(s.Settings, "secret_path", "/"),
		)
	case models.IntegrationProviderVault:
		baseURL := settingString(s.Metadata, "base_url", "")
		pin, err := s.baseURLPin(ctx, baseURL)
		if err != nil {
			return nil, err
		}

		service := newVault(baseURL, s.Token, optionalSetting(s.Metadata, "namespace"), models.RequestTimeout(s.Metadata), s.HTTP, pin)

		return service.FetchSecrets(
			ctx,
			settingString(s.Settings, "mount", "secret"),
			settingString(s.Settings, "path", ""),
		)
	default:
		return nil, fmt.Errorf("Unsupported secret manager provider [%s].", s.Provider)
	}
}

// baseURLPin validates a self-hosted base URL and returns the address to pin.
// A caller that brings its own check skips the pin.
func (s Source) baseURLPin(ctx context.Context, baseURL string) (*Pin, error) {
	if s.CheckBaseURL != nil {
		return nil, s.CheckBaseURL(ctx, baseURL)
	}

	pin, err := ResolveExternalURL(ctx, baseURL, InstanceURLPolicy(ctx), SystemResolver)
	if err != nil {
		return nil, err
	}

	return &pin, nil
}
