package teamadmin

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

type u18Membership struct {
	UserID int64       `db:"user_id"`
	Role   models.Role `db:"role"`
}

// U18DeleteUser is the delete of App\Models\User with its deleting hook: the
// user's tokens go, a team they own alone is deleted when it holds nothing,
// ownership of a shared team passes on, and their audit events are
// anonymized. The root user is never deleted.
//
// PHP also force-deletes the servers, projects, and resources of a team the
// user is alone in. Go refuses instead, because a resource delete has remote
// cleanup behind it (the admin:delete-user command does that part).
func U18DeleteUser(ctx context.Context, user *models.User) error {
	if user.ID == models.RootTeamID {
		return U18UserError("The root user cannot be deleted.")
	}

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := U18RevokeUserTokens(ctx, user.ID, "user_deleted"); err != nil {
			return err
		}

		teamIDs, err := db.Table("team_user").WhereEq("user_id", user.ID).Pluck[int64](ctx, "team_id")
		if err != nil {
			return fmt.Errorf("list the teams of user %d: %w", user.ID, err)
		}
		for _, teamID := range teamIDs {
			if err := u18LeaveTeam(ctx, user, teamID); err != nil {
				return err
			}
		}

		if _, err := db.Table("sessions").WhereEq("user_id", user.ID).Delete(ctx); err != nil {
			return fmt.Errorf("sign out user %d: %w", user.ID, err)
		}
		if err := model.Delete(ctx, user); err != nil {
			return fmt.Errorf("delete user %d: %w", user.ID, err)
		}

		return nil
	})
	if err != nil {
		return err
	}

	return models.AnonymizeUserEvents(ctx, user)
}

func u18LeaveTeam(ctx context.Context, user *models.User, teamID int64) error {
	members, err := db.Table("team_user").WhereEq("team_id", teamID).Get[u18Membership](ctx)
	if err != nil {
		return fmt.Errorf("list the members of team %d: %w", teamID, err)
	}

	var role models.Role
	var others []u18Membership
	for _, member := range members {
		if member.UserID == user.ID {
			role = member.Role

			continue
		}
		others = append(others, member)
	}

	if len(others) == 0 {
		if teamID == models.RootTeamID {
			return U18UserError("User is alone in the root team, cannot delete")
		}
		blockers, err := U18TeamBlockers(ctx, teamID)
		if err != nil {
			return err
		}
		if !blockers.Empty() {
			return U18UserError("The user is alone in a team that still owns servers, projects, or Git sources. Delete them first.")
		}
		if err := u18DeleteOwnedRecords(ctx, teamID); err != nil {
			return err
		}
		if _, err := db.Table("team_user").WhereEq("team_id", teamID).Delete(ctx); err != nil {
			return fmt.Errorf("remove the members of team %d: %w", teamID, err)
		}
		if _, err := db.Table("teams").WhereEq("id", teamID).Delete(ctx); err != nil {
			return fmt.Errorf("delete team %d: %w", teamID, err)
		}
		if _, err := db.Table("team_invitations").WhereEq("email", user.Email).Delete(ctx); err != nil {
			return fmt.Errorf("delete the invitations of %s: %w", user.Email, err)
		}

		return nil
	}

	if role.IsOwner() {
		// DeleteUserTeams: another owner keeps the team; otherwise the first
		// admin becomes owner. Plain members are never promoted, and a team
		// with no admin to take over blocks the deletion.
		hasOtherOwner := false
		var firstAdmin *u18Membership
		for index := range others {
			switch others[index].Role {
			case models.RoleOwner:
				hasOtherOwner = true
			case models.RoleAdmin:
				if firstAdmin == nil {
					firstAdmin = &others[index]
				}
			}
		}
		if !hasOtherOwner {
			if firstAdmin == nil {
				return U18UserError("No suitable owner replacement found. Team has only regular members without admin privileges.")
			}
			if _, err := db.Table("team_user").
				WhereEq("team_id", teamID).
				WhereEq("user_id", firstAdmin.UserID).
				Update(ctx, db.Values{"role": string(models.RoleOwner)}); err != nil {
				return fmt.Errorf("make user %d the owner of team %d: %w", firstAdmin.UserID, teamID, err)
			}
		}
	}

	if _, err := db.Table("team_user").WhereEq("team_id", teamID).WhereEq("user_id", user.ID).Delete(ctx); err != nil {
		return fmt.Errorf("remove user %d from team %d: %w", user.ID, teamID, err)
	}

	return nil
}
