// Package invitations serves the two ways to accept a team invitation: the
// signed-in page /invitations/{uuid} and the magic login link /auth/link. It
// ports the invitation actions of App\Http\Controllers\Controller.
package invitations

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/teamadmin"
	"app/internal/teamscope"
	"app/models"
)

const (
	u18bNotAllowedMessage    = "You are not allowed to accept this invitation."
	u18bSetPasswordMessage   = "Set your password before you accept another invitation."
	u18bInvitationExpiredMsg = "Invitation expired."
)

// u18bTitle is ucfirst() of the role the page shows.
func u18bTitle(role string) string {
	if role == "" {
		return role
	}

	return strings.ToUpper(role[:1]) + role[1:]
}

// u18bIsMember reports whether the user already belongs to the team.
func u18bIsMember(ctx context.Context, userID, teamID int64) (bool, error) {
	member, err := db.Table("team_user").WhereEq("user_id", userID).WhereEq("team_id", teamID).Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("look for user %d in team %d: %w", userID, teamID, err)
	}

	return member, nil
}

// u18bAttach adds the user to the team with the role and grants of the
// invitation. It writes the pivot with the query builder: model.Attach refuses
// the root team at id 0.
func u18bAttach(ctx context.Context, userID int64, invitation *models.TeamInvitation) error {
	now := date.Now(ctx)
	values := invitation.Membership()
	values["team_id"] = invitation.TeamID
	values["user_id"] = userID
	values["created_at"] = now
	values["updated_at"] = now
	if err := db.Table("team_user").Insert(ctx, values); err != nil {
		return fmt.Errorf("add user %d to team %d: %w", userID, invitation.TeamID, err)
	}

	return nil
}

// u18bAudit is auditInvitationAccepted().
func u18bAudit(r *web.Request, user *models.User, invitation *models.TeamInvitation, alreadyMember bool) {
	audit.LogRequest(r, "ui.team_invitation.accepted", map[string]any{
		"team_id":          invitation.TeamID,
		"invitation_uuid":  invitation.UUID,
		"invitation_email": invitation.Email,
		"role":             invitation.Role,
		"via":              invitation.Via,
		"already_member":   alreadyMember,
		"member_id":        user.ID,
		"member_name":      user.Name,
		"actor_id":         user.ID,
		"actor_name":       user.Name,
		"actor_email":      user.Email,
	}, models.AuditLevelInfo)
}

// u18bSubject is what both /invitations/{uuid} actions work on once the
// request passed every check.
type u18bSubject struct {
	user       *models.User
	invitation models.TeamInvitation
	team       *models.Team
}

// u18bLoad runs the checks shared by the page and its form: the invitation and
// its invited account exist, the signed-in user is that account, the account
// has no password to set first, and the invitation has not expired. An expired
// invitation is deleted, as isValid() does.
func u18bLoad(r *web.Request) (*u18bSubject, *web.Response) {
	invitation, err := model.Query[models.TeamInvitation]().WhereEq("uuid", r.PathValue("uuid")).First(r)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load the invitation: %w", err))
	}
	invited, err := models.UserByEmail(r, invitation.Email)
	if db.IsNotFound(err) {
		return nil, web.Abort(404)
	}
	if err != nil {
		return nil, web.Fail(fmt.Errorf("load the invited user %s: %w", invitation.Email, err))
	}

	current := models.CurrentUser(r.Context())
	if current == nil || current.ID != invited.ID {
		return nil, web.Abortf(400, "%s", u18bNotAllowedMessage)
	}
	if invited.ForcePasswordReset {
		return nil, web.Abortf(400, "%s", u18bSetPasswordMessage)
	}

	if invitation.HasExpired(date.Now(r), teamadmin.U18InvitationExpirationDays) {
		if err := u18bDiscard(r, &invitation, invited); err != nil {
			return nil, web.Fail(err)
		}

		return nil, web.Abortf(400, "%s", u18bInvitationExpiredMsg)
	}

	team, err := teamscope.U006Team(r, invitation.TeamID)
	if err != nil {
		return nil, web.Fail(err)
	}

	return &u18bSubject{user: invited, invitation: invitation, team: team}, nil
}

// u18bDiscard deletes an expired invitation and the account it created when
// nothing else holds that account.
func u18bDiscard(ctx context.Context, invitation *models.TeamInvitation, user *models.User) error {
	if err := model.Delete(ctx, invitation); err != nil {
		return fmt.Errorf("delete the expired invitation %d: %w", invitation.ID, err)
	}

	return teamadmin.U18DeleteUnusedInvitedUser(ctx, user)
}

// U18BShow answers GET /invitations/{uuid}.
func U18BShow(r *web.Request) *web.Response {
	subject, failure := u18bLoad(r)
	if failure != nil {
		return failure
	}

	member, err := u18bIsMember(r, subject.user.ID, subject.team.ID)
	if err != nil {
		return web.Fail(err)
	}

	return u18bRender(subject, member, "/invitations/"+subject.invitation.UUID, "")
}

// errU18bInvitationGone means another request used the invitation while this
// one waited for its lock.
var errU18bInvitationGone = errors.New("the invitation was already used")

// U18BAccept answers POST /invitations/{uuid}: the user joins the team with
// the invited role and the invitation is deleted. A user who is already a
// member only dismisses it. The invitation is reloaded under a row lock, so
// two requests at once cannot both add the user.
func U18BAccept(r *web.Request) *web.Response {
	subject, failure := u18bLoad(r)
	if failure != nil {
		return failure
	}

	alreadyMember := false
	err := db.Transaction(r, func(ctx context.Context) error {
		locked, err := model.Query[models.TeamInvitation]().WhereEq("id", subject.invitation.ID).LockForUpdate().First(ctx)
		if db.IsNotFound(err) {
			return errU18bInvitationGone
		}
		if err != nil {
			return fmt.Errorf("lock invitation %d: %w", subject.invitation.ID, err)
		}

		alreadyMember, err = u18bIsMember(ctx, subject.user.ID, subject.team.ID)
		if err != nil {
			return err
		}
		if !alreadyMember {
			if err := u18bAttach(ctx, subject.user.ID, &locked); err != nil {
				return err
			}
		}
		if err := model.Delete(ctx, &locked); err != nil {
			return fmt.Errorf("delete invitation %d: %w", locked.ID, err)
		}

		return nil
	})
	if errors.Is(err, errU18bInvitationGone) {
		return web.Abort(404)
	}
	if err != nil {
		return web.Fail(err)
	}
	u18bAudit(r, subject.user, &subject.invitation, alreadyMember)
	if !alreadyMember {
		if err := teamscope.U006Remember(r, subject.user, subject.team); err != nil {
			return web.Fail(err)
		}
	}

	return web.RedirectRoute("team.index")
}

// u18bRender is the invitation.accept view.
func u18bRender(subject *u18bSubject, alreadyMember bool, formAction, token string) *web.Response {
	props := inertia.Props{
		"teamName":      subject.team.Name,
		"role":          u18bTitle(subject.invitation.Role),
		"alreadyMember": alreadyMember,
		"formAction":    formAction,
	}
	if token != "" {
		props["token"] = token
	}

	return inertia.Render("Invitation/Accept", props)
}
