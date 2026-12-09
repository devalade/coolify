package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyApplicationSetting reports whether the user may list application
// settings.
func ViewAnyApplicationSetting() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewApplicationSetting reports whether the user may read the settings.
func ViewApplicationSetting(setting *models.ApplicationSetting) auth.Ability[models.User] {
	return allowsOnApplication(setting.Application, setting.ApplicationID, LevelRead)
}

// CreateApplicationSetting reports whether the user may create settings in the
// current team, which needs a team admin or owner.
func CreateApplicationSetting(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateApplicationSetting reports whether the user may change the settings.
func UpdateApplicationSetting(setting *models.ApplicationSetting) auth.Ability[models.User] {
	return allowsOnApplication(setting.Application, setting.ApplicationID, LevelWrite)
}

// DeleteApplicationSetting reports whether the user may delete the settings.
func DeleteApplicationSetting(setting *models.ApplicationSetting) auth.Ability[models.User] {
	return allowsOnApplication(setting.Application, setting.ApplicationID, LevelDelete)
}

// RestoreApplicationSetting reports whether the user may restore deleted
// settings. Settings are never restored.
func RestoreApplicationSetting(_ *models.ApplicationSetting) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeleteApplicationSetting reports whether the user may delete settings
// permanently. Settings are never force-deleted.
func ForceDeleteApplicationSetting(_ *models.ApplicationSetting) auth.Ability[models.User] {
	return denyEverything()
}
