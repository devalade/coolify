package models

import "time"

// Star is a resource a user pinned to the top of their dashboard.
//
// StarrableType holds the resource's PHP morph name (for example
// App\Models\Application). The morph_to relationship arrives with the morph
// map in M-16, together with the models it can point at.
type Star struct {
	ID            int64      `json:"id"`
	UserID        int64      `json:"user_id"`
	StarrableType string     `json:"starrable_type"`
	StarrableID   int64      `json:"starrable_id"`
	Position      int32      `json:"position" db:",default"`
	CreatedAt     *time.Time `json:"created_at"`
	UpdatedAt     *time.Time `json:"updated_at"`

	User *User `json:"user,omitzero" model:"belongs_to"`
}
