// Package teamscope keeps the active team of a session: the team a request
// works in. It ports refreshSession(), User::resolveStoredTeam(), and
// User::recreate_personal_team() from the PHP application, so a session that
// either stack started keeps its team.
package teamscope

import (
	"context"
	"errors"
	"fmt"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/phpsession"
	"app/models"
)

// U006SessionTeamKey is the session key of the active team. PHP stores it under
// the same name.
const U006SessionTeamKey = "currentTeam"

// u006SessionTeam reads the whole currentTeam session value.
func u006SessionTeam(r *web.Request) any {
	return r.Session().Get(U006SessionTeamKey)
}

// U006SessionTeamID returns the id of the active team of the session, for a
// session that either stack wrote.
func U006SessionTeamID(r *web.Request) (int64, bool) {
	return phpsession.U006TeamID(u006SessionTeam(r))
}

// U006Team loads a team by id.
func U006Team(ctx context.Context, id int64) (*models.Team, error) {
	team, err := model.Query[models.Team]().WhereEq("id", id).First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load team %d: %w", id, err)
	}

	return &team, nil
}

// U006Remember makes team the active team of the session, as refreshSession()
// does: the session carries the team and the user row keeps current_team_id so
// the choice survives a new login. While an admin impersonates another account,
// the account's own stored choice is left alone.
func U006Remember(r *web.Request, user *models.User, team *models.Team) error {
	r.Session().Put(U006SessionTeamKey, map[string]any{"id": team.ID, "name": team.Name})

	if user == nil || r.Session().Has("impersonating") {
		return nil
	}
	if user.CurrentTeamID != nil && *user.CurrentTeamID == team.ID {
		return nil
	}
	if err := models.F14Update(r, user, db.Values{"current_team_id": team.ID}); err != nil {
		return fmt.Errorf("store the active team %d of user %d: %w", team.ID, user.ID, err)
	}

	return nil
}

// U006Forget clears the active team of the session and of the user row.
func U006Forget(r *web.Request, user *models.User) error {
	r.Session().Forget(U006SessionTeamKey)

	if user == nil || r.Session().Has("impersonating") || user.CurrentTeamID == nil {
		return nil
	}
	if err := models.F14Update(r, user, db.Values{"current_team_id": nil}); err != nil {
		return fmt.Errorf("clear the active team of user %d: %w", user.ID, err)
	}

	return nil
}

// U006ResolveStoredTeam returns the team to activate when the session has no
// valid one: the user's last active team when they still belong to it, or the
// only team of a single-team user. It returns nil when the choice is ambiguous,
// so the selection screen asks instead of defaulting silently.
func U006ResolveStoredTeam(ctx context.Context, user *models.User) (*models.Team, error) {
	loaded, err := model.Query[models.User]().With("teams").WhereEq("id", user.ID).First(ctx)
	if err != nil {
		return nil, fmt.Errorf("load the teams of user %d: %w", user.ID, err)
	}

	if loaded.CurrentTeamID != nil {
		for _, membership := range loaded.Teams {
			if membership.ID == *loaded.CurrentTeamID {
				team := membership.Team

				return &team, nil
			}
		}
	}

	if len(loaded.Teams) == 1 {
		team := loaded.Teams[0].Team

		return &team, nil
	}

	return nil, nil
}

// U006TeamCount returns how many teams the user belongs to.
func U006TeamCount(ctx context.Context, userID int64) (int, error) {
	count, err := db.Table("team_user").WhereEq("user_id", userID).Count(ctx)
	if err != nil {
		return 0, fmt.Errorf("count the teams of user %d: %w", userID, err)
	}

	return count, nil
}

// U006MissingTeamSchema reports whether err says the team tables are absent.
// A database without the Coolify schema, such as a narrow test fixture, has no
// team to resolve; a deployment always has the tables.
func U006MissingTeamSchema(err error) bool {
	var queryError *db.QueryError

	return errors.As(err, &queryError) && queryError.Code == "42P01"
}

// U006RecreatePersonalTeam gives a user who belongs to no team a team again, as
// User::recreate_personal_team does. The root user rejoins the root team
// instead of getting a second team with id 0.
func U006RecreatePersonalTeam(r *web.Request, user *models.User) (*models.Team, error) {
	if user.ID == models.RootTeamID {
		root, err := U006Team(r, models.RootTeamID)
		if err == nil {
			if err := u006Attach(r, user.ID, root.ID); err != nil {
				return nil, err
			}

			return root, nil
		}
		if !db.IsNotFound(err) {
			return nil, err
		}
	}

	team := models.NewPersonalTeam(user.Name)
	if user.ID == models.RootTeamID {
		team.ID = models.RootTeamID
		team.Name = "Root Team"
	}
	if err := model.Create(r, &team); err != nil {
		return nil, fmt.Errorf("create the personal team of user %d: %w", user.ID, err)
	}
	if err := u006Attach(r, user.ID, team.ID); err != nil {
		return nil, err
	}

	return &team, nil
}

// u006Attach adds the user to the team as its owner, or makes the existing
// membership an owner, so the root user rejoins the root team without a
// duplicate membership.
func u006Attach(r *web.Request, userID, teamID int64) error {
	role, err := db.Table("team_user").
		Where("user_id", "=", userID).
		Where("team_id", "=", teamID).
		Value[models.Role](r, "role")
	if err != nil && !db.IsNotFound(err) {
		return fmt.Errorf("read the membership of user %d in team %d: %w", userID, teamID, err)
	}

	if db.IsNotFound(err) {
		if err := db.Table("team_user").Insert(r, db.Values{
			"team_id":    teamID,
			"user_id":    userID,
			"role":       string(models.RoleOwner),
			"created_at": date.Now(r),
			"updated_at": date.Now(r),
		}); err != nil {
			return fmt.Errorf("add user %d to team %d: %w", userID, teamID, err)
		}

		return nil
	}

	if role == models.RoleOwner {
		return nil
	}
	if _, err := db.Table("team_user").
		Where("user_id", "=", userID).
		Where("team_id", "=", teamID).
		Update(r, db.Values{"role": string(models.RoleOwner)}); err != nil {
		return fmt.Errorf("make user %d an owner of team %d: %w", userID, teamID, err)
	}

	return nil
}

// U006Switch makes teamID the active team. It reports false, and changes
// nothing, for a team the user does not belong to or that does not exist.
func U006Switch(r *web.Request, user *models.User, teamID int64) (bool, error) {
	role, err := user.RoleInTeam(r, teamID)
	if err != nil {
		return false, err
	}
	if role == "" {
		return false, nil
	}

	team, err := U006Team(r, teamID)
	if db.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := U006Remember(r, user, team); err != nil {
		return false, err
	}

	return true, nil
}
