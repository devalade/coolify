package invitations

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/str"
	"go.laravel.com/web"

	"app/internal/teamadmin"
	"app/internal/teamscope"
	"app/models"
)

const u18bLinkInvalidMessage = "Invitation has expired or been revoked."

// u18bLinkForm is the token of a magic login link, read from the query string
// of the page and from the body of its form.
type u18bLinkForm struct {
	Token string `json:"token"`
}

// u18bLinkExpired sends a dead link to the login page with the message.
func u18bLinkExpired() *web.Response {
	return web.RedirectRoute("login").With("error", u18bLinkInvalidMessage)
}

// U18BLink answers GET /auth/link: the page that shows the invitation of a
// magic login link. The link acts for the invited account, so the state of a
// signed-in user does not matter.
func U18BLink(r *web.Request) *web.Response {
	query, err := r.Query[u18bLinkForm]()
	if err != nil {
		return u18bLinkExpired()
	}

	user, invitation, err := u18bCredentials(r, query.Token, false)
	if err != nil {
		return web.Fail(err)
	}
	if user == nil {
		return u18bLinkExpired()
	}

	team, err := teamscope.U006Team(r, invitation.TeamID)
	if err != nil {
		return web.Fail(err)
	}
	member, err := u18bIsMember(r, user.ID, team.ID)
	if err != nil {
		return web.Fail(err)
	}

	return u18bRender(&u18bSubject{user: user, invitation: *invitation, team: team}, member, "/auth/link", query.Token)
}

// U18BAcceptLink answers POST /auth/link: the invited account joins the team,
// its temporary password is replaced by a random one, the invitation is
// deleted, and the browser is signed in as that account.
func U18BAcceptLink(r *web.Request) *web.Response {
	// PHP's throttle runs before the controller, so a malformed body counts
	// against the limit too: hash an empty token when it does not bind.
	form, err := r.Bind[u18bLinkForm]()
	token := ""
	if err == nil {
		token = form.Token
	}
	sum := sha256.Sum256([]byte(token + "|" + r.IP()))
	if _, limited := rate.Attempt(r, "magic-link:"+hex.EncodeToString(sum[:]), rate.PerMinute(5)); limited != nil {
		return web.Fail(limited)
	}
	if err != nil {
		return u18bLinkExpired()
	}

	var (
		accepted      bool
		user          *models.User
		invitation    *models.TeamInvitation
		team          *models.Team
		alreadyMember bool
	)
	err = db.Transaction(r, func(ctx context.Context) error {
		found, foundInvitation, err := u18bCredentials(ctx, form.Token, true)
		if err != nil || found == nil {
			return err
		}
		user, invitation = found, foundInvitation

		if team, err = teamscope.U006Team(ctx, invitation.TeamID); err != nil {
			return err
		}
		if alreadyMember, err = u18bIsMember(ctx, user.ID, team.ID); err != nil {
			return err
		}
		if !alreadyMember {
			if err := u18bAttach(ctx, user.ID, invitation); err != nil {
				return err
			}
		}

		password, err := hash.Make(ctx, str.Random(64))
		if err != nil {
			return fmt.Errorf("hash the new password of user %d: %w", user.ID, err)
		}
		values := db.Values{"password": password}
		// Only an emailed token proves the address. A copied link can be used
		// by the inviting admin.
		if invitation.Via == "email" && user.EmailVerifiedAt == nil {
			values["email_verified_at"] = date.Now(ctx)
		}
		if err := models.F14Update(ctx, user, values); err != nil {
			return fmt.Errorf("store the new password of user %d: %w", user.ID, err)
		}
		if err := model.Delete(ctx, invitation); err != nil {
			return fmt.Errorf("delete invitation %d: %w", invitation.ID, err)
		}
		accepted = true

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}
	if !accepted {
		return u18bLinkExpired()
	}

	// Start a new session: the browser can hold the session of another user.
	if auth.Check(r) {
		if err := auth.Logout(r); err != nil {
			return web.Fail(fmt.Errorf("log out the previous user: %w", err))
		}
	} else {
		r.Session().Invalidate()
	}
	if err := auth.Login(r, user, false); err != nil {
		return web.Fail(fmt.Errorf("log in user %d: %w", user.ID, err))
	}
	r.Session().Put(teamscope.U006SessionTeamKey, map[string]any{"id": team.ID, "name": team.Name})
	u18bAudit(r, user, invitation, alreadyMember)

	return web.RedirectRoute("dashboard")
}

// u18bCredentials is magicLinkCredentials(): the token holds the invited
// email, optionally the invitation uuid, and the temporary password. It returns
// nil when the token does not decrypt, names no live invitation, differs from
// the link stored on the invitation, or carries the wrong password.
func u18bCredentials(ctx context.Context, token string, lock bool) (*models.User, *models.TeamInvitation, error) {
	if token == "" {
		return nil, nil, nil
	}
	decrypted, err := crypt.DecryptString(ctx, token)
	if err != nil {
		return nil, nil, nil
	}

	var email, uuid, password string
	switch payload := strings.SplitN(decrypted, "@@@", 3); len(payload) {
	case 3:
		email, uuid, password = payload[0], payload[1], payload[2]
	case 2:
		email, password = payload[0], payload[1]
	default:
		return nil, nil, nil
	}
	email = strings.ToLower(email)

	user, err := models.UserByEmail(ctx, email)
	if db.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load the invited user %s: %w", email, err)
	}

	query := model.Query[models.TeamInvitation]().WhereEq("email", email)
	if lock {
		query = query.LockForUpdate()
	}
	var invitation *models.TeamInvitation
	if uuid != "" {
		found, err := query.WhereEq("uuid", uuid).First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return nil, nil, fmt.Errorf("load invitation %s: %w", uuid, err)
		}
		if err == nil {
			invitation = &found
		}
	} else {
		all, err := query.Get(ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("list the invitations of %s: %w", email, err)
		}
		for index := range all {
			if u18bLinkMatchesToken(&all[index], token) {
				invitation = &all[index]

				break
			}
		}
	}

	if invitation == nil || invitation.HasExpired(date.Now(ctx), teamadmin.U18InvitationExpirationDays) || !u18bLinkMatchesToken(invitation, token) {
		return nil, nil, nil
	}
	if user.Password == nil || !hash.Check(password, *user.Password) {
		return nil, nil, nil
	}

	return user, invitation, nil
}

// u18bLinkMatchesToken compares the token of the request with the one in the
// link stored on the invitation.
func u18bLinkMatchesToken(invitation *models.TeamInvitation, token string) bool {
	parsed, err := url.Parse(invitation.PlainLink())
	if err != nil || parsed.RawQuery == "" {
		return false
	}
	stored := parsed.Query().Get("token")

	return stored != "" && subtle.ConstantTimeCompare([]byte(stored), []byte(token)) == 1
}
