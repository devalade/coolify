package models

import (
	"time"

	"go.laravel.com/db"
)

// OauthIdentity is the account of an external identity provider that a user
// signs in with.
type OauthIdentity struct {
	ID             int64         `json:"id"`
	UserID         int64         `json:"user_id"`
	Provider       string        `json:"provider"`
	Issuer         string        `json:"issuer"`
	ProviderUserID string        `json:"provider_user_id"`
	Email          *string       `json:"email"`
	RawClaims      *db.JSON[any] `json:"raw_claims"`
	LastLoginAt    *time.Time    `json:"last_login_at"`
	CreatedAt      *time.Time    `json:"created_at"`
	UpdatedAt      *time.Time    `json:"updated_at"`

	User *User `json:"user,omitzero" model:"belongs_to"`
}
