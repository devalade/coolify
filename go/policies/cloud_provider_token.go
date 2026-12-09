package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyCloudProviderToken reports whether the user may list cloud provider
// tokens. Listing and creating happen on the security pages of the current
// team, which need a team admin or owner.
func ViewAnyCloudProviderToken(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// ViewCloudProviderToken reports whether the user may read the token. A loaded
// token is checked against its own team: the current team can differ.
func ViewCloudProviderToken(token *models.CloudProviderToken) auth.Ability[models.User] {
	return cloudProviderTokenAdministration(token)
}

// CreateCloudProviderToken reports whether the user may create a token in the
// current team, which needs a team admin or owner.
func CreateCloudProviderToken(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateCloudProviderToken reports whether the user may change the token.
func UpdateCloudProviderToken(token *models.CloudProviderToken) auth.Ability[models.User] {
	return cloudProviderTokenAdministration(token)
}

// DeleteCloudProviderToken reports whether the user may delete the token.
func DeleteCloudProviderToken(token *models.CloudProviderToken) auth.Ability[models.User] {
	return cloudProviderTokenAdministration(token)
}

// RestoreCloudProviderToken reports whether the user may restore a deleted
// token. Tokens are never restored.
func RestoreCloudProviderToken(token *models.CloudProviderToken) auth.Ability[models.User] {
	return cloudProviderTokenAdministration(token)
}

// ForceDeleteCloudProviderToken reports whether the user may delete a token
// permanently.
func ForceDeleteCloudProviderToken(token *models.CloudProviderToken) auth.Ability[models.User] {
	return cloudProviderTokenAdministration(token)
}

func cloudProviderTokenAdministration(token *models.CloudProviderToken) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := user.IsAdminOfTeam(ctx, token.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
