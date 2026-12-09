package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyIntegrationToken reports whether the user may list integration tokens.
// Listing and creating happen on the security pages of the current team, which
// need a team admin or owner.
func ViewAnyIntegrationToken(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// ViewIntegrationToken reports whether the user may read the token. A loaded
// token is checked against its own team: the current team can differ.
func ViewIntegrationToken(token *models.IntegrationToken) auth.Ability[models.User] {
	return integrationTokenAdministration(token)
}

// CreateIntegrationToken reports whether the user may create a token in the
// current team, which needs a team admin or owner.
func CreateIntegrationToken(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdateIntegrationToken reports whether the user may change the token.
func UpdateIntegrationToken(token *models.IntegrationToken) auth.Ability[models.User] {
	return integrationTokenAdministration(token)
}

// DeleteIntegrationToken reports whether the user may delete the token.
func DeleteIntegrationToken(token *models.IntegrationToken) auth.Ability[models.User] {
	return integrationTokenAdministration(token)
}

func integrationTokenAdministration(token *models.IntegrationToken) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := user.IsAdminOfTeam(ctx, token.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}
