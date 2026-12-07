package models

import (
	"context"
	"time"

	"go.laravel.com/crypt"
	"go.laravel.com/model"
)

// CloudInitScript is a cloud-init template that a user picks when Coolify
// creates a cloud server. Only the ciphertext of the script is stored.
type CloudInitScript struct {
	ID        int64                   `json:"id"`
	TeamID    int64                   `json:"team_id"`
	Name      string                  `json:"name"`
	Script    crypt.Encrypted[string] `json:"-"`
	CreatedAt *time.Time              `json:"created_at"`
	UpdatedAt *time.Time              `json:"updated_at"`
	UUID      string                  `json:"uuid"`

	Team *Team `json:"team,omitzero" model:"belongs_to"`
}

// Creating gives the script its public id. The column is nullable because the
// migration added it later, but every row the PHP app writes carries one.
func (s *CloudInitScript) Creating(_ context.Context) error {
	s.UUID = ensurePublicID(s.UUID)

	return nil
}

// CloudInitScriptsOwnedByTeam keeps the scripts of a team.
func CloudInitScriptsOwnedByTeam(teamID int64) func(*model.Builder[CloudInitScript]) *model.Builder[CloudInitScript] {
	return func(q *model.Builder[CloudInitScript]) *model.Builder[CloudInitScript] {
		return q.WhereEq("team_id", teamID)
	}
}
