package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyEnvironment reports whether the user may list environments.
func ViewAnyEnvironment() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewEnvironment reports whether the user may open the environment.
func ViewEnvironment(environment *models.Environment) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).CanOpenEnvironment(ctx, user, environment)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ViewEnvironmentSharedVariables reports whether the user may read the shared
// variables of the environment. Opening it for navigation is not enough; this
// needs read access on the environment.
func ViewEnvironmentSharedVariables(environment *models.Environment) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsEnvironment(ctx, user, LevelRead, environment)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateEnvironmentInProject reports whether the user may create an
// environment in the project.
func CreateEnvironmentInProject(project *models.Project) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsProject(ctx, user, LevelWrite, project)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateEnvironment reports whether the user may create an environment
// without a project, which needs write access on the whole current team.
func CreateEnvironment(teamID int64) auth.Ability[models.User] {
	return CreateProject(teamID)
}

// UpdateEnvironment reports whether the user may change the environment.
func UpdateEnvironment(environment *models.Environment) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsEnvironment(ctx, user, LevelWrite, environment)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// DeleteEnvironment reports whether the user may delete the environment.
func DeleteEnvironment(environment *models.Environment) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsEnvironment(ctx, user, LevelDelete, environment)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// RestoreEnvironment reports whether the user may restore a deleted
// environment. Environments are never restored.
func RestoreEnvironment(_ *models.Environment) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteEnvironment reports whether the user may delete an environment
// permanently. Environments are never force-deleted.
func ForceDeleteEnvironment(_ *models.Environment) auth.Ability[models.User] {
	return denyEverything()
}
