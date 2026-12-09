package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyApplicationPreview reports whether the user may list previews.
func ViewAnyApplicationPreview() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewApplicationPreview reports whether the user may open the preview.
func ViewApplicationPreview(preview *models.ApplicationPreview) auth.Ability[models.User] {
	return allowsOnApplication(preview.Application, preview.ApplicationID, LevelRead)
}

// CreateApplicationPreview reports whether the user may create a preview in
// the current team, which needs a team admin or owner.
func CreateApplicationPreview(teamID int64) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := user.IsAdminOfTeam(ctx, teamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// UpdateApplicationPreview reports whether the user may change the preview.
func UpdateApplicationPreview(preview *models.ApplicationPreview) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		application, err := loadApplication(ctx, preview.Application, preview.ApplicationID)
		if err != nil {
			return err
		}
		if application == nil {
			return auth.Allow(false)
		}

		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, LevelWrite, application)
		if err != nil {
			return err
		}
		if !allowed {
			return auth.Deny("You need at least admin or owner permissions to update this preview.")
		}

		return nil
	}
}

// DeleteApplicationPreview reports whether the user may delete the preview.
func DeleteApplicationPreview(preview *models.ApplicationPreview) auth.Ability[models.User] {
	return allowsOnApplication(preview.Application, preview.ApplicationID, LevelDelete)
}

// RestoreApplicationPreview reports whether the user may restore a deleted
// preview. Previews are never restored.
func RestoreApplicationPreview(_ *models.ApplicationPreview) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteApplicationPreview reports whether the user may delete a preview
// permanently. Previews are never force-deleted.
func ForceDeleteApplicationPreview(_ *models.ApplicationPreview) auth.Ability[models.User] {
	return denyEverything()
}

// DeployApplicationPreview reports whether the user may deploy the preview.
func DeployApplicationPreview(preview *models.ApplicationPreview) auth.Ability[models.User] {
	return allowsOnApplication(preview.Application, preview.ApplicationID, LevelDeploy)
}

// allowsOnApplication checks a level on the application a preview or a setting
// belongs to.
func allowsOnApplication(application *models.Application, applicationID int64, level AccessLevel) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		parent, err := loadApplication(ctx, application, applicationID)
		if err != nil {
			return err
		}
		if parent == nil {
			return auth.Allow(false)
		}

		allowed, err := NewResolver(ctx).AllowsResource(ctx, user, level, parent)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
