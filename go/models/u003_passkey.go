package models

import (
	"context"
	"fmt"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Passkey is one WebAuthn credential of a user. Credential is the serialized
// CredentialRecord of the PHP application, so a passkey registered on either
// stack verifies on the other.
type Passkey struct {
	ID           int64                   `json:"id"`
	UserID       int64                   `json:"user_id"`
	Name         string                  `json:"name"`
	CredentialID string                  `json:"credential_id"`
	Credential   db.JSON[map[string]any] `json:"credential"`
	LastUsedAt   *time.Time              `json:"last_used_at"`
	CreatedAt    *time.Time              `json:"created_at"`
	UpdatedAt    *time.Time              `json:"updated_at"`
}

// PasskeysOf returns the passkeys of a user, newest first, as the profile page
// lists them.
func PasskeysOf(ctx context.Context, userID int64) ([]Passkey, error) {
	passkeys, err := model.Query[Passkey]().
		WhereEq("user_id", userID).
		Latest("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the passkeys of user %d: %w", userID, err)
	}

	return passkeys, nil
}
