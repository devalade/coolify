package models

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/model"
)

// CloudProviderToken is the credential that Coolify uses to create servers at
// a cloud provider: Hetzner, DigitalOcean, Vultr, or Hostinger. Only the
// ciphertext of the token is stored.
type CloudProviderToken struct {
	ID          int64                   `json:"id"`
	TeamID      int64                   `json:"team_id"`
	Provider    string                  `json:"provider"`
	Token       crypt.Encrypted[string] `json:"-"`
	Name        *string                 `json:"name"`
	CreatedAt   *time.Time              `json:"created_at"`
	UpdatedAt   *time.Time              `json:"updated_at"`
	UUID        string                  `json:"uuid"`
	Description *string                 `json:"description"`

	Team    *Team    `json:"team,omitzero" model:"belongs_to"`
	Servers []Server `json:"servers,omitzero" model:"has_many"`
}

// Creating gives the token its public id, like the other BaseModel rows.
func (t *CloudProviderToken) Creating(_ context.Context) error {
	t.UUID = ensurePublicID(t.UUID)

	return nil
}

// ServerCount counts the servers that use the token, also the deleted servers
// whose cloud server delete still waits in the queue. Laravel Go has no
// soft-delete filter, so the query counts trashed rows too.
func (t *CloudProviderToken) ServerCount(ctx context.Context) (int, error) {
	count, err := model.Query[Server]().WhereEq("cloud_provider_token_id", t.ID).Count(ctx)
	if err != nil {
		return 0, fmt.Errorf("count the servers of cloud provider token %d: %w", t.ID, err)
	}

	return count, nil
}

// HasServers reports whether a server still uses the token, so that deleting it
// would strand that server.
func (t *CloudProviderToken) HasServers(ctx context.Context) (bool, error) {
	count, err := t.ServerCount(ctx)

	return count > 0, err
}

// CloudProviderTokensOwnedByTeam keeps the tokens of a team.
func CloudProviderTokensOwnedByTeam(teamID int64) func(*model.Builder[CloudProviderToken]) *model.Builder[CloudProviderToken] {
	return func(q *model.Builder[CloudProviderToken]) *model.Builder[CloudProviderToken] {
		return q.WhereEq("team_id", teamID)
	}
}

// CloudProviderTokensForProvider keeps the tokens of one cloud provider.
func CloudProviderTokensForProvider(provider string) func(*model.Builder[CloudProviderToken]) *model.Builder[CloudProviderToken] {
	return func(q *model.Builder[CloudProviderToken]) *model.Builder[CloudProviderToken] {
		return q.WhereEq("provider", provider)
	}
}
