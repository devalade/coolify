package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyDatabase reports whether the user may list the standalone databases.
func ViewAnyDatabase() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewDatabase reports whether the user may open the database. The instance
// database belongs to the root team.
func ViewDatabase(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		if isInstanceDatabase(database) {
			member, err := memberOfTeam(ctx, user, models.RootTeamID)
			if err != nil {
				return err
			}

			return auth.Allow(member)
		}

		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelRead, database)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateDatabaseInEnvironment reports whether the user may create a database
// in the environment.
func CreateDatabaseInEnvironment(environment *models.Environment) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsEnvironment(ctx, user, LevelWrite, environment)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateDatabase reports whether the user may create a database without an
// environment, which needs write access on the whole current team.
func CreateDatabase(teamID int64) auth.Ability[models.User] {
	return CreateProject(teamID)
}

// UpdateDatabase reports whether the user may change the database.
func UpdateDatabase(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := databaseAllows(ctx, user, LevelWrite, database)
		if err != nil {
			return err
		}
		if !allowed {
			return auth.Deny("You need at least admin or owner permissions to update this database.")
		}

		return nil
	}
}

// DeleteDatabase reports whether the user may delete the database.
func DeleteDatabase(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := databaseAllows(ctx, user, LevelDelete, database)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// RestoreDatabase reports whether the user may restore a deleted database.
// Databases are never restored.
func RestoreDatabase(_ models.Resource) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteDatabase reports whether the user may delete a database
// permanently. Databases are never force-deleted.
func ForceDeleteDatabase(_ models.Resource) auth.Ability[models.User] {
	return denyEverything()
}

// DeployDatabase reports whether the user may start, stop, and restart the
// database.
func DeployDatabase(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := databaseAllows(ctx, user, LevelDeploy, database)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ManageDatabase reports whether the user may flush the database. Flushing
// deletes its data, so it needs write access.
func ManageDatabase(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := databaseAllows(ctx, user, LevelWrite, database)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// UploadDatabaseBackup reports whether the user may upload a backup archive
// for the database.
func UploadDatabaseBackup(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := databaseAllows(ctx, user, LevelWrite, database)
		if err != nil {
			return err
		}
		if !allowed {
			return auth.Deny("You need at least admin or owner permissions to upload backups for this database.")
		}

		return nil
	}
}

// ManageDatabaseBackups reports whether the user may manage the backups of the
// database.
func ManageDatabaseBackups(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := databaseAllows(ctx, user, LevelWrite, database)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ViewDatabaseSensitive reports whether the user may read secret values, such
// as environment variable values.
func ViewDatabaseSensitive(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := databaseAllows(ctx, user, LevelReadSensitive, database)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ManageDatabaseEnvironment reports whether the user may manage the
// environment variables of the database.
func ManageDatabaseEnvironment(database models.Resource) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := databaseAllows(ctx, user, LevelWrite, database)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// databaseAllows checks a level on a database. The instance database has no
// environment, so its check uses the root team grants and the API token
// limits, and needs a root team admin.
func databaseAllows(ctx context.Context, user *models.User, level AccessLevel, database models.Resource) (bool, error) {
	if isInstanceDatabase(database) {
		admin, err := user.IsAdminOfTeam(ctx, models.RootTeamID)
		if err != nil || !admin {
			return false, err
		}

		return NewResolver(ctx).AllowsTeamWide(ctx, user, level, models.RootTeamID)
	}

	return NewResolver(ctx).AllowsResource(ctx, user, level, database)
}

func isInstanceDatabase(database models.Resource) bool {
	return database.ResourceKey() == 0
}
