package policies

import (
	"context"

	"go.laravel.com/auth"

	"app/models"
)

// ViewAnyTeam reports whether the user may list teams. Every signed-in user
// sees their own teams.
func ViewAnyTeam() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// ViewTeam reports whether the user belongs to the team.
func ViewTeam(team *models.Team) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		member, err := memberOfTeam(ctx, user, team.ID)
		if err != nil {
			return err
		}

		return auth.Allow(member)
	}
}

// ViewTeamSharedVariables reports whether the user may read the shared
// variables of the team, which needs team-wide read.
func ViewTeamSharedVariables(team *models.Team) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		allowed, err := NewResolver(ctx).AllowsTeamWide(ctx, user, LevelRead, team.ID)
		if err != nil {
			return err
		}

		return auth.Allow(allowed)
	}
}

// CreateTeam reports whether the user may create a team. Every signed-in user
// may.
func CreateTeam() auth.Ability[models.User] {
	return func(_ context.Context, _ *models.User) error {
		return auth.Allow(true)
	}
}

// UpdateTeam reports whether the user may change the team: only its admins
// and owners may.
func UpdateTeam(team *models.Team) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		member, err := memberOfTeam(ctx, user, team.ID)
		if err != nil {
			return err
		}
		if !member {
			return auth.Allow(false)
		}

		admin, err := teamAdminOrOwner(ctx, user, team.ID)
		if err != nil {
			return err
		}

		return auth.Allow(admin)
	}
}

// DeleteTeam reports whether the user may delete the team: only its owners
// may.
func DeleteTeam(team *models.Team) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		member, err := memberOfTeam(ctx, user, team.ID)
		if err != nil {
			return err
		}
		if !member {
			return auth.Allow(false)
		}

		owner, err := teamOwner(ctx, user, team.ID)
		if err != nil {
			return err
		}

		return auth.Allow(owner)
	}
}

// ManageTeamMembers reports whether the user may add, change, and remove the
// members of the team.
func ManageTeamMembers(team *models.Team) auth.Ability[models.User] {
	return teamAdministration(team)
}

// ViewTeamAdmin reports whether the user may open the admin panel of the team.
func ViewTeamAdmin(team *models.Team) auth.Ability[models.User] {
	return teamAdministration(team)
}

// ManageTeamInvitations reports whether the user may invite people to the
// team and revoke their invitations.
func ManageTeamInvitations(team *models.Team) auth.Ability[models.User] {
	return teamAdministration(team)
}

func teamAdministration(team *models.Team) auth.Ability[models.User] {
	return func(ctx context.Context, user *models.User) error {
		member, err := memberOfTeam(ctx, user, team.ID)
		if err != nil {
			return err
		}
		if !member {
			return auth.Allow(false)
		}

		admin, err := teamAdminOrOwner(ctx, user, team.ID)
		if err != nil {
			return err
		}

		return auth.Allow(admin)
	}
}

func memberOfTeam(ctx context.Context, user *models.User, teamID int64) (bool, error) {
	role, err := user.RoleInTeam(ctx, teamID)
	if err != nil {
		return false, err
	}

	return role != "", nil
}

func teamAdminOrOwner(ctx context.Context, user *models.User, teamID int64) (bool, error) {
	return user.IsAdminOfTeam(ctx, teamID)
}

func teamOwner(ctx context.Context, user *models.User, teamID int64) (bool, error) {
	role, err := user.RoleInTeam(ctx, teamID)
	if err != nil {
		return false, err
	}

	return role.IsOwner(), nil
}
