package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyApplication reports whether the user may list applications.
func ViewAnyApplication() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewApplication reports whether the user may open the application.
func ViewApplication(application *models.Application) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelRead, application)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateApplicationInEnvironment reports whether the user may create an
// application in the environment.
func CreateApplicationInEnvironment(environment *models.Environment) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsEnvironment(ctx, user, LevelWrite, environment)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateApplication reports whether the user may create an application
// without an environment, which needs write access on the whole current team.
func CreateApplication(teamID int64) auth.Ability[models.User] {
	return CreateProject(teamID)
}

// UpdateApplication reports whether the user may change the application.
func UpdateApplication(application *models.Application) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelWrite, application)
		if err != nil {
			return err
		}
		if !allowed {
			return auth.Deny("You need at least admin or owner permissions to update this application.")
		}

		return nil
	}
}

// DeleteApplication reports whether the user may delete the application.
func DeleteApplication(application *models.Application) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelDelete, application)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// RestoreApplication reports whether the user may restore a deleted
// application. Applications are never restored.
func RestoreApplication(_ *models.Application) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteApplication reports whether the user may delete an application
// permanently. Applications are never force-deleted.
func ForceDeleteApplication(_ *models.Application) auth.Ability[models.User] {
	return denyEverything()
}

// UploadApplicationBackup reports whether the user may upload a backup archive
// for the application.
func UploadApplicationBackup(application *models.Application) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelWrite, application)
		if err != nil {
			return err
		}
		if !allowed {
			return auth.Deny("You need at least admin or owner permissions to upload backups for this application.")
		}

		return nil
	}
}

// DeployApplication reports whether the user may deploy, restart, or stop the
// application.
func DeployApplication(application *models.Application) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelDeploy, application)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ViewApplicationSensitive reports whether the user may read secret values,
// such as environment variable values.
func ViewApplicationSensitive(application *models.Application) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelReadSensitive, application)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ManageApplicationEnvironment reports whether the user may manage the
// environment variables of the application.
func ManageApplicationEnvironment(application *models.Application) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelWrite, application)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
