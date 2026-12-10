package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyPrivateKey reports whether the user may list private keys.
func ViewAnyPrivateKey() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewPrivateKey reports whether the user may read the key. A system key
// (team_id 0) needs a root team admin or owner; a regular key needs team
// membership.
func ViewPrivateKey(key *models.PrivateKey) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		if key.TeamID == models.RootTeamID {
			allowed, err := user.CanAccessSystemResources(ctx)
			if err != nil {
				return err
			}

			return auth.Allow(allowed)
		}

		member, err := memberOfTeam(ctx, user, key.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(member)
	}
}

// CreatePrivateKey reports whether the user may create a key in the current
// team. Only admins and owners may: members must not create SSH keys that
// could be used for deployments.
func CreatePrivateKey(teamID int64) auth.Ability[models.User] {
	return CreateApplicationPreview(teamID)
}

// UpdatePrivateKey reports whether the user may change the key.
func UpdatePrivateKey(key *models.PrivateKey) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		if key.TeamID == models.RootTeamID {
			allowed, err := user.CanAccessSystemResources(ctx)
			if err != nil {
				return err
			}

			return auth.Allow(allowed)
		}

		member, err := memberOfTeam(ctx, user, key.TeamID)
		if err != nil {
			return err
		}
		if !member {
			return auth.Allow(false)
		}

		allowed, err := user.IsAdminOfTeam(ctx, key.TeamID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// DeletePrivateKey reports whether the user may delete the key.
func DeletePrivateKey(key *models.PrivateKey) auth.Ability[models.User] {
	return UpdatePrivateKey(key)
}

// RestorePrivateKey reports whether the user may restore a deleted key. Keys
// are never restored.
func RestorePrivateKey(_ *models.PrivateKey) auth.Ability[models.User] {
	return denyEverything()
}

// ForceDeletePrivateKey reports whether the user may delete a key permanently.
// Keys are never force-deleted.
func ForceDeletePrivateKey(_ *models.PrivateKey) auth.Ability[models.User] {
	return denyEverything()
}
