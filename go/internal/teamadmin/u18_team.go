package teamadmin

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/internal/teamscope"
	"app/models"
)

// U18UserError is a refusal the person at the screen can read, as the
// exceptions the PHP actions throw for the toast.
type U18UserError string

func (e U18UserError) Error() string { return string(e) }

// U18Blockers counts what keeps a team from being deleted.
type U18Blockers struct {
	Projects int `json:"projects"`
	Servers  int `json:"servers"`
	Sources  int `json:"sources"`
}

// Empty reports whether the team owns nothing that blocks its deletion.
func (b U18Blockers) Empty() bool {
	return b.Projects == 0 && b.Servers == 0 && b.Sources == 0
}

// U18TeamBlockers is Team::deletionBlockers(): its projects, servers, and Git
// sources that are not shared instance-wide.
func U18TeamBlockers(ctx context.Context, teamID int64) (U18Blockers, error) {
	var blockers U18Blockers
	var err error

	if blockers.Projects, err = db.Table("projects").WhereEq("team_id", teamID).Count(ctx); err != nil {
		return blockers, fmt.Errorf("count the projects of team %d: %w", teamID, err)
	}
	if blockers.Servers, err = db.Table("servers").WhereEq("team_id", teamID).Count(ctx); err != nil {
		return blockers, fmt.Errorf("count the servers of team %d: %w", teamID, err)
	}
	for _, table := range []string{"github_apps", "gitlab_apps", "gitea_apps"} {
		count, err := db.Table(table).WhereEq("team_id", teamID).WhereEq("is_system_wide", false).Count(ctx)
		if err != nil {
			return blockers, fmt.Errorf("count the %s of team %d: %w", table, teamID, err)
		}
		blockers.Sources += count
	}

	return blockers, nil
}

// U18HasSubscription reports whether the team has a subscription row, which
// blocks its deletion until it is cancelled.
func U18HasSubscription(ctx context.Context, teamID int64) (bool, error) {
	exists, err := db.Table("subscriptions").WhereEq("team_id", teamID).Exists(ctx)
	if err != nil {
		if teamscope.U006MissingTeamSchema(err) {
			return false, nil
		}

		return false, fmt.Errorf("read the subscription of team %d: %w", teamID, err)
	}

	return exists, nil
}

// U18DeleteTeam is App\Actions\Team\DeleteTeam: the owner deletes the team
// when it owns no running application, server, project, or source. Members
// lose the team and their sessions, and the next active team of the owner is
// returned (nil when the owner must choose).
func U18DeleteTeam(ctx context.Context, team *models.Team, user *models.User) (*models.Team, error) {
	if team.ID == models.RootTeamID {
		return nil, U18UserError("The default team cannot be deleted.")
	}

	err := db.Transaction(ctx, func(ctx context.Context) error {
		role, err := user.RoleInTeam(ctx, team.ID)
		if err != nil {
			return err
		}
		if !role.IsOwner() {
			return U18UserError("Only team owners can delete a team.")
		}

		count, err := db.Table("team_user").WhereEq("user_id", user.ID).Count(ctx)
		if err != nil {
			return fmt.Errorf("count the teams of user %d: %w", user.ID, err)
		}
		if count < 2 || team.PersonalTeam {
			return U18UserError("Your last or personal team cannot be deleted.")
		}
		subscribed, err := U18HasSubscription(ctx, team.ID)
		if err != nil {
			return err
		}
		if subscribed {
			return U18UserError("Cancel the subscription before deleting this team.")
		}

		applications, err := model.Query[models.Application]().
			WhereRelationEq("environment.project.team", "id", team.ID).
			Get(ctx)
		if err != nil {
			return fmt.Errorf("list the applications of team %d: %w", team.ID, err)
		}
		for index := range applications {
			if applications[index].IsRunning() {
				return U18UserError("Stop all running applications before deleting this team.")
			}
		}

		blockers, err := U18TeamBlockers(ctx, team.ID)
		if err != nil {
			return err
		}
		if blockers.Servers > 0 {
			return U18UserError("Delete all team servers before deleting this team.")
		}
		if !blockers.Empty() {
			return U18UserError("Delete all team resources before deleting this team.")
		}

		memberIDs, err := db.Table("team_user").WhereEq("team_id", team.ID).Pluck[int64](ctx, "user_id")
		if err != nil {
			return fmt.Errorf("list the members of team %d: %w", team.ID, err)
		}
		for _, memberID := range memberIDs {
			if err := U18ClearStoredTeam(ctx, memberID, team.ID); err != nil {
				return err
			}
			if memberID == user.ID {
				continue
			}
			if _, err := db.Table("sessions").WhereEq("user_id", memberID).Delete(ctx); err != nil {
				return fmt.Errorf("sign out user %d: %w", memberID, err)
			}
		}
		if _, err := db.Table("team_user").WhereEq("team_id", team.ID).Delete(ctx); err != nil {
			return fmt.Errorf("remove the members of team %d: %w", team.ID, err)
		}

		if err := u18DeleteOwnedRecords(ctx, team.ID); err != nil {
			return err
		}
		if _, err := db.Table("teams").WhereEq("id", team.ID).Delete(ctx); err != nil {
			return fmt.Errorf("delete team %d: %w", team.ID, err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	fresh, err := model.Find[models.User](ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("reload user %d: %w", user.ID, err)
	}

	return teamscope.U006ResolveStoredTeam(ctx, &fresh)
}

// U18ClearStoredTeam is User::clearStoredTeamIfMatches: the stored active team
// is cleared only while it still points at teamID, so a newer choice stays.
func U18ClearStoredTeam(ctx context.Context, userID, teamID int64) error {
	if _, err := db.Table("users").
		WhereEq("id", userID).
		WhereEq("current_team_id", teamID).
		Update(ctx, db.Values{"current_team_id": nil}); err != nil {
		return fmt.Errorf("clear the stored team of user %d: %w", userID, err)
	}

	return nil
}

// u18DeleteOwnedRecords is Team::deleteOwnedRecords(): the tokens, keys,
// storages, and tags of the team go; sources shared instance-wide move to the
// root team.
func u18DeleteOwnedRecords(ctx context.Context, teamID int64) error {
	if _, err := U18RevokeTeamTokens(ctx, teamID, "team_deleted"); err != nil {
		return err
	}

	keys, err := model.Query[models.PrivateKey]().WhereEq("team_id", teamID).Get(ctx)
	if err != nil {
		return fmt.Errorf("list the private keys of team %d: %w", teamID, err)
	}
	for index := range keys {
		if err := model.Delete(ctx, &keys[index]); err != nil {
			return fmt.Errorf("delete private key %d: %w", keys[index].ID, err)
		}
	}

	for _, table := range []string{"github_apps", "gitlab_apps", "gitea_apps"} {
		if _, err := db.Table(table).
			WhereEq("team_id", teamID).
			WhereEq("is_system_wide", true).
			Update(ctx, db.Values{"team_id": models.RootTeamID}); err != nil {
			return fmt.Errorf("move the shared %s of team %d to the root team: %w", table, teamID, err)
		}
	}

	tags, err := model.Query[models.Tag]().WhereEq("team_id", teamID).Get(ctx)
	if err != nil {
		return fmt.Errorf("list the tags of team %d: %w", teamID, err)
	}
	for index := range tags {
		if err := model.Delete(ctx, &tags[index]); err != nil {
			return fmt.Errorf("delete tag %d: %w", tags[index].ID, err)
		}
	}

	storages, err := model.Query[models.S3Storage]().WhereEq("team_id", teamID).Get(ctx)
	if err != nil {
		return fmt.Errorf("list the S3 storages of team %d: %w", teamID, err)
	}
	for index := range storages {
		if err := model.Delete(ctx, &storages[index]); err != nil {
			return fmt.Errorf("delete S3 storage %d: %w", storages[index].ID, err)
		}
	}

	for _, table := range []string{"shared_environment_variables", "image_scan_ignores"} {
		if _, err := db.Table(table).WhereEq("team_id", teamID).Delete(ctx); err != nil {
			return fmt.Errorf("delete the %s of team %d: %w", table, teamID, err)
		}
	}
	if _, err := db.Table("image_scan_policies").
		WhereEq("scope_type", `App\Models\Team`).
		WhereEq("scope_id", teamID).
		Delete(ctx); err != nil {
		return fmt.Errorf("delete the image scan policies of team %d: %w", teamID, err)
	}

	return nil
}
