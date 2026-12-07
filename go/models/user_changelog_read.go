package models

import (
	"context"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// UserChangelogRead records that a user has seen the changelog of a release.
type UserChangelogRead struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"user_id"`
	ReleaseTag string     `json:"release_tag"`
	ReadAt     time.Time  `json:"read_at"`
	CreatedAt  *time.Time `json:"created_at"`
	UpdatedAt  *time.Time `json:"updated_at"`

	User *User `json:"user,omitzero" model:"belongs_to"`
}

// MarkChangelogRead records that userID has seen the changelog of identifier.
// Marking a release twice keeps the first read time, like firstOrCreate.
func MarkChangelogRead(ctx context.Context, userID int64, identifier string) error {
	_, _, err := model.FirstOrCreate[UserChangelogRead](ctx,
		db.Values{"user_id": userID, "release_tag": identifier},
		db.Values{"read_at": date.Now(ctx)},
	)

	return err
}

// IsChangelogRead reports whether userID has seen the changelog of identifier.
func IsChangelogRead(ctx context.Context, userID int64, identifier string) (bool, error) {
	return model.Query[UserChangelogRead]().
		WhereEq("user_id", userID).
		WhereEq("release_tag", identifier).
		Exists(ctx)
}

// ChangelogReadIdentifiers returns the releases whose changelog userID has
// seen.
func ChangelogReadIdentifiers(ctx context.Context, userID int64) ([]string, error) {
	return model.Query[UserChangelogRead]().
		WhereEq("user_id", userID).
		Pluck[string](ctx, "release_tag")
}
