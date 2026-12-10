package teamadmin

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// U18InvitationExpirationDays is constants.invitation.link.expiration_days.
const U18InvitationExpirationDays = 3

// U18NeedsInitialInvitationLogin is User::needsInitialInvitationLogin(): the
// address never verified, the owner never set a password, and the account is in
// no team beyond its own personal one.
func U18NeedsInitialInvitationLogin(ctx context.Context, user *models.User) (bool, error) {
	if user.EmailVerifiedAt != nil || !user.ForcePasswordReset {
		return false, nil
	}

	shared, err := db.Select[int](ctx, `select count(*) from teams
		join team_user on team_user.team_id = teams.id
		where team_user.user_id = ?
		and (teams.personal_team = false
			or exists (select 1 from team_user others where others.team_id = teams.id and others.user_id != ?))`, user.ID, user.ID)
	if err != nil {
		return false, fmt.Errorf("list the teams of user %d: %w", user.ID, err)
	}

	return len(shared) == 0 || shared[0] == 0, nil
}

// U18CanReceiveInvitationLoginFrom is User::canReceiveInvitationLoginFrom():
// a new invitation of the team may carry a magic login link for the account
// only when no live invitation of another team already holds the only login.
func U18CanReceiveInvitationLoginFrom(ctx context.Context, user *models.User, teamID int64) (bool, error) {
	initial, err := U18NeedsInitialInvitationLogin(ctx, user)
	if err != nil || !initial {
		return false, err
	}

	others, err := model.Query[models.TeamInvitation]().
		WhereEq("email", user.Email).
		Where("team_id", "!=", teamID).
		Get(ctx)
	if err != nil {
		return false, fmt.Errorf("list the invitations of %s: %w", user.Email, err)
	}
	now := date.Now(ctx)
	for index := range others {
		if !others[index].HasExpired(now, U18InvitationExpirationDays) {
			return false, nil
		}
	}

	return true, nil
}

// U18DeleteUnusedInvitedUser is User::deleteIfNotVerifiedAndForcePasswordReset():
// an account an invitation created is deleted when nobody uses it and no
// invitation is pending for it.
func U18DeleteUnusedInvitedUser(ctx context.Context, user *models.User) error {
	initial, err := U18NeedsInitialInvitationLogin(ctx, user)
	if err != nil || !initial {
		return err
	}
	pending, err := db.Table("team_invitations").WhereEq("email", user.Email).Exists(ctx)
	if err != nil {
		return fmt.Errorf("check the invitations of user %d: %w", user.ID, err)
	}
	if pending {
		return nil
	}

	return U18DeleteUser(ctx, user)
}

// U18CreateInvitedUser creates the account an invitation of a new address
// carries, with its personal team. The password is set by the caller and the
// account must reset it at the first login.
func U18CreateInvitedUser(ctx context.Context, email, hashedPassword string) (*models.User, error) {
	name, _, _ := strings.Cut(email, "@")
	user := models.User{
		Name:                name,
		Email:               email,
		Password:            &hashedPassword,
		ForcePasswordReset:  true,
		CreatedByInvitation: true,
	}
	if err := model.Create(ctx, &user); err != nil {
		return nil, fmt.Errorf("create the invited account %q: %w", email, err)
	}

	team := models.NewPersonalTeam(user.Name)
	if err := model.Create(ctx, &team); err != nil {
		return nil, fmt.Errorf("create the personal team of %q: %w", email, err)
	}
	now := date.Now(ctx)
	if err := db.Table("team_user").Insert(ctx, db.Values{
		"team_id":    team.ID,
		"user_id":    user.ID,
		"role":       string(models.RoleOwner),
		"created_at": now,
		"updated_at": now,
	}); err != nil {
		return nil, fmt.Errorf("add user %d to team %d: %w", user.ID, team.ID, err)
	}

	return &user, nil
}
