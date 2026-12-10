package teamadmin

import (
	"context"
	"fmt"
	"os"
	"strings"

	"go.laravel.com/db"

	"app/internal/avatar"
	"app/models"
)

type u19Membership struct {
	TeamID int64       `db:"team_id"`
	Role   models.Role `db:"role"`
}

// U19AccountBlockers is DeleteUserAccount::blockers(): what the user must fix
// before the account can be deleted. The list is empty when deletion may go on.
func U19AccountBlockers(ctx context.Context, user *models.User) ([]string, error) {
	if user.ID == models.RootTeamID {
		return []string{"The root user cannot be deleted."}, nil
	}

	memberships, err := db.Table("team_user").WhereEq("user_id", user.ID).OrderBy("team_id").Get[u19Membership](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the teams of user %d: %w", user.ID, err)
	}

	blockers := []string{}
	for _, membership := range memberships {
		members, err := db.Table("team_user").WhereEq("team_id", membership.TeamID).Count(ctx)
		if err != nil {
			return nil, fmt.Errorf("count the members of team %d: %w", membership.TeamID, err)
		}
		alone := members == 1

		if membership.TeamID == models.RootTeamID {
			if alone {
				blockers = append(blockers, "You are the only member of the root team.")
			}

			continue
		}
		if !membership.Role.IsOwner() {
			continue
		}

		name, err := db.Table("teams").WhereEq("id", membership.TeamID).Value[string](ctx, "name")
		if err != nil {
			return nil, fmt.Errorf("read the name of team %d: %w", membership.TeamID, err)
		}

		if alone {
			// Coolify Cloud removes the data of a team without a paying subscription
			// instead; the self-hosted rule is that the team must already be empty.
			teamBlockers, err := U18TeamBlockers(ctx, membership.TeamID)
			if err != nil {
				return nil, err
			}
			if !teamBlockers.Empty() {
				blockers = append(blockers, fmt.Sprintf("Delete all projects, servers, and Git sources of the team \"%s\".", name))
			}

			continue
		}

		replacement, err := db.Table("team_user").
			WhereEq("team_id", membership.TeamID).
			Where("user_id", "!=", user.ID).
			WhereIn("role", []string{string(models.RoleOwner), string(models.RoleAdmin)}).
			Exists(ctx)
		if err != nil {
			return nil, fmt.Errorf("look for another manager of team %d: %w", membership.TeamID, err)
		}
		if !replacement {
			blockers = append(blockers, fmt.Sprintf("Make another member of the team \"%s\" an admin or owner.", name))
		}
	}

	if u19Cloud() {
		blockers = append(blockers, "Account deletion on Coolify Cloud also cancels subscriptions, which this version cannot do yet.")
	}

	return blockers, nil
}

// U19AccountActions is DeleteUserAccount::confirmationActions() for a
// self-hosted instance: what the confirmation dialog lists.
func U19AccountActions() []string {
	return []string{"Your account will be permanently deleted from Coolify."}
}

// U19DeleteAccount is DeleteUserAccount::handle(): the blockers are checked
// again, then the user's picture, sign-in identities, changelog marks, and
// password reset tokens go with the user row, the memberships, the tokens, and
// the sessions.
func U19DeleteAccount(ctx context.Context, user *models.User) error {
	blockers, err := U19AccountBlockers(ctx, user)
	if err != nil {
		return err
	}
	if len(blockers) > 0 {
		return U18UserError(strings.Join(blockers, " "))
	}

	picture := avatar.ForUser(user)

	err = db.Transaction(ctx, func(ctx context.Context) error {
		for table, column := range map[string]string{
			"oauth_identities":     "user_id",
			"user_changelog_reads": "user_id",
		} {
			if _, err := db.Table(table).WhereEq(column, user.ID).Delete(ctx); err != nil {
				return fmt.Errorf("delete the rows of %s for user %d: %w", table, user.ID, err)
			}
		}
		if _, err := db.Table("password_reset_tokens").WhereEq("email", user.Email).Delete(ctx); err != nil {
			return fmt.Errorf("delete the password reset tokens of user %d: %w", user.ID, err)
		}

		return U18DeleteUser(ctx, user)
	})
	if err != nil {
		return err
	}

	// The file goes after the row, and a failed delete only leaves a stray file,
	// as DeleteTeamlessUser reports it and goes on.
	avatar.RemoveFile(ctx, picture)

	return nil
}

// u19Cloud is isCloud(): an instance image sets SELF_HOSTED=false.
func u19Cloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}
