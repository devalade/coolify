package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewGiteaApp reports whether the user may read a Gitea source.
func ViewGiteaApp(app *models.GiteaApp) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		return gitAppView(ctx, user, app.TeamID, app.IsSystemWide)
	}
}

// UpdateGiteaApp reports whether the user may change a Gitea source.
func UpdateGiteaApp(app *models.GiteaApp) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		return gitAppAdministration(ctx, user, app.TeamID, app.IsSystemWide)
	}
}

// DeleteGiteaApp reports whether the user may delete a Gitea source.
func DeleteGiteaApp(app *models.GiteaApp) auth.Ability[models.User] {
	return UpdateGiteaApp(app)
}

// RestoreGiteaApp reports whether the user may restore a deleted Gitea source.
// Sources are never restored.
func RestoreGiteaApp(_ *models.GiteaApp) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteGiteaApp reports whether the user may delete a Gitea source
// permanently. Sources are never force-deleted.
func ForceDeleteGiteaApp(_ *models.GiteaApp) auth.Ability[models.User] {
	return denyEverything()
}
