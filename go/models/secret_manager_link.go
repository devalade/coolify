package models

import (
	"context"
	"strings"
	"time"

	"go.laravel.com/db"
)

// SecretManagerLink links a resource to a remote secret manager. Only the
// source coordinates are stored; secret values live in memory.
type SecretManagerLink struct {
	ID                 int64         `json:"id"`
	UUID               string        `json:"uuid"`
	ResourceableType   string        `json:"resourceable_type"`
	ResourceableID     int64         `json:"resourceable_id"`
	IntegrationTokenID int64         `json:"integration_token_id"`
	Settings           *db.JSON[any] `json:"settings"`
	CreatedAt          *time.Time    `json:"created_at"`
	UpdatedAt          *time.Time    `json:"updated_at"`

	IntegrationToken *IntegrationToken `json:"integration_token,omitzero" model:"belongs_to"`
}

// Creating gives the link its public id, like the other BaseModel rows.
func (l *SecretManagerLink) Creating(_ context.Context) error {
	l.UUID = ensurePublicID(l.UUID)

	return nil
}

// SourceSummary is the short human-readable description of the remote source
// that the UI shows.
func (l *SecretManagerLink) SourceSummary() string {
	settings := l.SettingsMap()
	provider := ""
	if l.IntegrationToken != nil {
		provider = l.IntegrationToken.Provider
	}

	switch provider {
	case IntegrationProviderDoppler:
		parts := make([]string, 0, 2)
		for _, value := range []string{m06SettingsString(settings, "project"), m06SettingsString(settings, "config")} {
			if value != "" {
				parts = append(parts, value)
			}
		}
		if summary := strings.Trim(strings.Join(parts, "/"), "/"); summary != "" {
			return summary
		}

		return "token scope"
	case IntegrationProviderInfisical:
		return m06SettingsString(settings, "project_id") + "/" + m06SettingsString(settings, "environment") + m06SettingsStringOrDefault(settings, "secret_path", "/")
	case IntegrationProviderVault:
		return m06SettingsStringOrDefault(settings, "mount", "secret") + "/" + m06SettingsString(settings, "path")
	}

	return ""
}

// SettingsMap is the settings column as a map, empty when the column is NULL
// or holds another shape.
func (l *SecretManagerLink) SettingsMap() map[string]any {
	if l.Settings == nil {
		return nil
	}
	settings, ok := l.Settings.V.(map[string]any)
	if !ok {
		return nil
	}

	return settings
}

// ServiceSummaryFor is SourceSummary for a provider and settings map, for a
// caller that holds the token without a link row.
func SecretManagerSourceSummary(provider string, settings map[string]any) string {
	link := SecretManagerLink{
		Settings:         m06JSONSettings(settings),
		IntegrationToken: &IntegrationToken{Provider: provider},
	}

	return link.SourceSummary()
}

func m06JSONSettings(settings map[string]any) *db.JSON[any] {
	column := db.NewJSON[any](settings)

	return &column
}

func m06SettingsString(settings map[string]any, key string) string {
	value, ok := settings[key]
	if !ok || value == nil {
		return ""
	}
	text, ok := value.(string)
	if !ok {
		return ""
	}

	return text
}

func m06SettingsStringOrDefault(settings map[string]any, key, fallback string) string {
	if value := m06SettingsString(settings, key); value != "" {
		return value
	}

	return fallback
}
