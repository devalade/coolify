package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyServiceDatabase reports whether the user may list the databases of a
// service.
func ViewAnyServiceDatabase() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewServiceDatabase reports whether the user may read the database, which
// needs view on its service.
func ViewServiceDatabase(database *models.ServiceDatabase) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, database.Service, database.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return ViewService(service)(ctx, user)
	}
}

// CreateServiceDatabase reports whether the user may create a database in a
// service of the current team, which needs a team admin or owner.
func CreateServiceDatabase(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateServiceDatabase reports whether the user may change the database,
// which needs update on its service.
func UpdateServiceDatabase(database *models.ServiceDatabase) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, database.Service, database.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return UpdateService(service)(ctx, user)
	}
}

// DeployServiceDatabase reports whether the user may deploy, start, stop, or
// restart the parent service stack.
func DeployServiceDatabase(database *models.ServiceDatabase) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, database.Service, database.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return DeployService(service)(ctx, user)
	}
}

// DeleteServiceDatabase reports whether the user may delete the database,
// which needs delete on its service.
func DeleteServiceDatabase(database *models.ServiceDatabase) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, database.Service, database.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return DeleteService(service)(ctx, user)
	}
}

// RestoreServiceDatabase reports whether the user may restore a deleted
// service database. They are never restored.
func RestoreServiceDatabase(_ *models.ServiceDatabase) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteServiceDatabase reports whether the user may delete a service
// database permanently. They are never force-deleted.
func ForceDeleteServiceDatabase(_ *models.ServiceDatabase) auth.Ability[models.User] {
	return denyEverything()
}

// ManageServiceDatabaseBackups reports whether the user may manage the backups
// of the database, which needs update on its service.
func ManageServiceDatabaseBackups(database *models.ServiceDatabase) auth.Ability[models.User] {
	return UpdateServiceDatabase(database)
}

// UploadServiceDatabaseBackup reports whether the user may upload a backup
// archive for the database.
func UploadServiceDatabaseBackup(database *models.ServiceDatabase) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		service, err := loadService(ctx, database.Service, database.ServiceID)
		if err != nil {
			return err
		}
		if service == nil {
			return auth.Allow(false)
		}

		return UploadServiceBackup(service)(ctx, user)
	}
}
