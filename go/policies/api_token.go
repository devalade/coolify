package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyAPIToken reports whether the user may list API tokens.
func ViewAnyAPIToken() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewAPIToken reports whether the user may see the token: it must belong to
// them and to the current team.
func ViewAPIToken(teamID int64, token *models.PersonalAccessToken) auth.Ability[models.User] {
	return apITokenBelongsToCurrentTeam(teamID, token)
}

// CreateAPIToken reports whether the user may create an API token. Every
// signed-in user may.
func CreateAPIToken() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// UpdateAPIToken reports whether the user may change the token.
func UpdateAPIToken(teamID int64, token *models.PersonalAccessToken) auth.Ability[models.User] {
	return apITokenBelongsToCurrentTeam(teamID, token)
}

// DeleteAPIToken reports whether the user may delete the token.
func DeleteAPIToken(teamID int64, token *models.PersonalAccessToken) auth.Ability[models.User] {
	return apITokenBelongsToCurrentTeam(teamID, token)
}

// ManageAPIToken reports whether the user may manage their own API tokens.
func ManageAPIToken() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// UseRootPermissions reports whether the user may hand out the root ability
// of an API token.
func UseRootPermissions(teamID int64) auth.Ability[models.User] {
	return useLevelPermissions(teamID, LevelRoot)
}

// UseWritePermissions reports whether the user may hand out the write ability
// of an API token.
func UseWritePermissions(teamID int64) auth.Ability[models.User] {
	return useLevelPermissions(teamID, LevelWrite)
}

// UseDeployPermissions reports whether the user may hand out the deploy
// ability of an API token.
func UseDeployPermissions(teamID int64) auth.Ability[models.User] {
	return useLevelPermissions(teamID, LevelDeploy)
}

// UseSensitivePermissions reports whether the user may hand out the
// read:sensitive ability of an API token.
func UseSensitivePermissions(teamID int64) auth.Ability[models.User] {
	return useLevelPermissions(teamID, LevelReadSensitive)
}

// UseDeletePermissions reports whether the user may hand out the delete
// ability of an API token.
func UseDeletePermissions(teamID int64) auth.Ability[models.User] {
	return useLevelPermissions(teamID, LevelDelete)
}

func apITokenBelongsToCurrentTeam(teamID int64, token *models.PersonalAccessToken) auth.Ability[models.User] {
	return func(_ context.Context, user *models.User) error {
		if user.ID != token.TokenableID || token.TokenableType != models.UserMorphName {
			return auth.Allow(false)
		}

		tokenTeamID, ok := m17ParseTeamID(token.TeamID)
		if !ok {
			return auth.Allow(false)
		}

		return auth.Allow(tokenTeamID == teamID)
	}
}

// useLevelPermissions reports whether the user may hand out level: they are a
// team admin or owner, or a grant of theirs gives the level somewhere.
func useLevelPermissions(teamID int64, level AccessLevel) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		admin, err := user.IsAdminOfTeam(ctx, teamID)
		if err != nil || admin {
			return err
		}

		allowed, err := holdsSomewhere(ctx, user, teamID, level)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// holdsSomewhere reports whether a grant of the member in the team gives the
// level somewhere. Creating the token still checks that the member holds it on
// every chosen scope.
func holdsSomewhere(ctx context.Context, user *models.User, teamID int64, level AccessLevel) (bool, error) {
	grants, unrestricted, _, err := NewResolver(ctx).MemberGrants(ctx, user, teamID)
	if err != nil {
		return false, err
	}
	if unrestricted {
		return true, nil
	}

	for _, grant := range grants {
		for _, granted := range grant.Levels {
			for _, included := range granted.Includes() {
				if included == level {
					return true, nil
				}
			}
		}
	}

	return false, nil
}
