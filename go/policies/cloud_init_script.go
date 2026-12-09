package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyCloudInitScript reports whether the user may list cloud-init scripts.
// Listing and creating happen on the security pages of the current team, which
// need a team admin or owner.
func ViewAnyCloudInitScript(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// ViewCloudInitScript reports whether the user may read the script. A loaded
// script is checked against its own team: the current team can differ.
func ViewCloudInitScript(script *models.CloudInitScript) auth.Ability[models.User] {
	return cloudInitScriptAdministration(script)
}

// CreateCloudInitScript reports whether the user may create a script in the
// current team, which needs a team admin or owner.
func CreateCloudInitScript(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateCloudInitScript reports whether the user may change the script.
func UpdateCloudInitScript(script *models.CloudInitScript) auth.Ability[models.User] {
	return cloudInitScriptAdministration(script)
}

// DeleteCloudInitScript reports whether the user may delete the script.
func DeleteCloudInitScript(script *models.CloudInitScript) auth.Ability[models.User] {
	return cloudInitScriptAdministration(script)
}

// RestoreCloudInitScript reports whether the user may restore a deleted
// script.
func RestoreCloudInitScript(script *models.CloudInitScript) auth.Ability[models.User] {
	return cloudInitScriptAdministration(script)
}

// ForceDeleteCloudInitScript reports whether the user may delete a script
// permanently.
func ForceDeleteCloudInitScript(script *models.CloudInitScript) auth.Ability[models.User] {
	return cloudInitScriptAdministration(script)
}

func cloudInitScriptAdministration(script *models.CloudInitScript) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := user.IsAdminOfTeam(ctx, script.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
