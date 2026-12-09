package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewGitlabApp reports whether the user may read a GitLab source.
func ViewGitlabApp(app *models.GitlabApp) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		return gitAppView(ctx, user, app.TeamID, app.IsSystemWide)
	}
}

// UpdateGitlabApp reports whether the user may change a GitLab source.
func UpdateGitlabApp(app *models.GitlabApp) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		return gitAppAdministration(ctx, user, app.TeamID, app.IsSystemWide)
	}
}

// DeleteGitlabApp reports whether the user may delete a GitLab source.
func DeleteGitlabApp(app *models.GitlabApp) auth.Ability[models.User] {
	return UpdateGitlabApp(app)
}

// RestoreGitlabApp reports whether the user may restore a deleted GitLab
// source. Sources are never restored.
func RestoreGitlabApp(_ *models.GitlabApp) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteGitlabApp reports whether the user may delete a GitLab source
// permanently. Sources are never force-deleted.
func ForceDeleteGitlabApp(_ *models.GitlabApp) auth.Ability[models.User] {
	return denyEverything()
}
