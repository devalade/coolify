package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyProject reports whether the user may list projects. The list query
// itself hides the projects the user cannot open.
func ViewAnyProject() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewProject reports whether the user may open the project, which also shows
// only the environments and resources they may see.
func ViewProject(project *models.Project) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).CanOpenProject(ctx, user, project)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// ViewProjectSharedVariables reports whether the user may read the shared
// variables of the project. Opening the project for navigation is not enough;
// this needs read access on the project.
func ViewProjectSharedVariables(project *models.Project) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsProject(ctx, user, LevelRead, project)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateProject reports whether the user may create a project in the team,
// which needs write access on the whole team.
func CreateProject(teamID int64) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsTeamWide(ctx, user, LevelWrite, teamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// UpdateProject reports whether the user may change the project.
func UpdateProject(project *models.Project) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsProject(ctx, user, LevelWrite, project)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// DeleteProject reports whether the user may delete the project.
func DeleteProject(project *models.Project) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsProject(ctx, user, LevelDelete, project)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// RestoreProject reports whether the user may restore a deleted project.
// Projects are never restored.
func RestoreProject(_ *models.Project) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteProject reports whether the user may delete a project
// permanently. Projects are never force-deleted.
func ForceDeleteProject(_ *models.Project) auth.Ability[models.User] {
	return denyEverything()
}

func denyEverything() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(false)
	}
}
