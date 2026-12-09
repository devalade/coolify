package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyGitApp reports whether the user may list git sources.
func ViewAnyGitApp() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// CreateGitApp reports whether the user may add a git source to the current
// team, which needs a team admin or owner.
func CreateGitApp(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// MakeGitAppSystemWide reports whether the user may make a git source
// available to every team on the instance.
func MakeGitAppSystemWide() auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := user.CanAccessSystemResources(ctx)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// gitAppView reports whether the user may read a git source: a system-wide
// source is visible to everyone, another source to its team.
func gitAppView(ctx context.Context, user *models.User, teamID int64, systemWide bool) error {
	if systemWide {
		return auth.Allow(true)
	}

	member, err := memberOfTeam(ctx, user, teamID)
	if err != nil {
		return err
	}

	return auth.Allow(member)
}

// gitAppAdministration reports whether the user may change or delete a git
// source: a system-wide source needs a root team admin or owner, another one
// its team admins and owners.
func gitAppAdministration(ctx context.Context, user *models.User, teamID int64, systemWide bool) error {
	if systemWide {
		allowed, err := user.CanAccessSystemResources(ctx)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}

	allowed, err := user.IsAdminOfTeam(ctx, teamID)
	if err != nil {
		return err
	}

	return auth.Allow(allowed)
}

// ViewGithubApp reports whether the user may read a GitHub source.
func ViewGithubApp(app *models.GithubApp) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		return gitAppView(ctx, user, app.TeamID, app.IsSystemWide)
	}
}

// UpdateGithubApp reports whether the user may change a GitHub source.
func UpdateGithubApp(app *models.GithubApp) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		return gitAppAdministration(ctx, user, app.TeamID, app.IsSystemWide)
	}
}

// DeleteGithubApp reports whether the user may delete a GitHub source.
func DeleteGithubApp(app *models.GithubApp) auth.Ability[models.User] {
	return UpdateGithubApp(app)
}

// RestoreGithubApp reports whether the user may restore a deleted GitHub
// source. Sources are never restored.
func RestoreGithubApp(_ *models.GithubApp) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteGithubApp reports whether the user may delete a GitHub source
// permanently. Sources are never force-deleted.
func ForceDeleteGithubApp(_ *models.GithubApp) auth.Ability[models.User] {
	return denyEverything()
}
