package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyS3Storage reports whether the user may list S3 storages.
func ViewAnyS3Storage() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewS3Storage reports whether the user belongs to the team of the storage.
func ViewS3Storage(storage *models.S3Storage) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		member, err := memberOfTeam(ctx, user, storage.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(member)
	}
}

// CreateS3Storage reports whether the user may add a storage to the current
// team, which needs a team admin or owner.
func CreateS3Storage(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateS3Storage reports whether the user may change the storage.
func UpdateS3Storage(storage *models.S3Storage) auth.Ability[models.User] {
	return s3StorageAdministration(storage)
}

// DeleteS3Storage reports whether the user may delete the storage.
func DeleteS3Storage(storage *models.S3Storage) auth.Ability[models.User] {
	return s3StorageAdministration(storage)
}

// RestoreS3Storage reports whether the user may restore a deleted storage.
// Storages are never restored.
func RestoreS3Storage(_ *models.S3Storage) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteS3Storage reports whether the user may delete a storage
// permanently. Storages are never force-deleted.
func ForceDeleteS3Storage(_ *models.S3Storage) auth.Ability[models.User] {
	return denyEverything()
}

// ValidateS3StorageConnection reports whether the user may test the connection
// of the storage.
func ValidateS3StorageConnection(storage *models.S3Storage) auth.Ability[models.User] {
	return s3StorageAdministration(storage)
}

func s3StorageAdministration(storage *models.S3Storage) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		member, err := memberOfTeam(ctx, user, storage.TeamID)
		if err != nil {
			return err
		}
		if !member {
			return auth.Allow(false)
		}

		allowed, err := user.IsAdminOfTeam(ctx, storage.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
