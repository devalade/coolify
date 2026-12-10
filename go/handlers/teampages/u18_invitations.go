package teampages

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/str"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/teamadmin"
	"app/mails"
	"app/models"
	"app/notifications"
	"app/policies"
)

// U18SendTransactionalEmail sends one rendered email through the instance
// email settings. A test replaces it to read the invitation without reaching a
// mail provider.
var U18SendTransactionalEmail = notifications.SendTransactionalEmail

// U18InvitationRow is one pending invitation of the team.
type U18InvitationRow struct {
	ID            int64   `json:"id"`
	Email         string  `json:"email"`
	Via           string  `json:"via"`
	Role          string  `json:"role"`
	AccessSummary *string `json:"accessSummary"`
	Link          string  `json:"link"`
}

// U18InvitationRequest is the invite form. Grants apply to the member role;
// leaving them out gives the default team-wide read.
type U18InvitationRequest struct {
	Email  string                    `json:"email"`
	Role   string                    `json:"role"`
	Via    string                    `json:"via"`
	Grants *[]teamadmin.U18AccessRow `json:"grants"`
}

func u18Invitations(r *web.Request, teamID int64) ([]U18InvitationRow, error) {
	invitations, err := model.Query[models.TeamInvitation]().WhereEq("team_id", teamID).OrderBy("id").Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the invitations of team %d: %w", teamID, err)
	}

	rows := make([]U18InvitationRow, 0, len(invitations))
	for index := range invitations {
		invitation := &invitations[index]
		row := U18InvitationRow{
			ID:    invitation.ID,
			Email: invitation.Email,
			Via:   invitation.Via,
			Role:  invitation.Role,
			Link:  invitation.PlainLink(),
		}
		if invitation.Role == string(models.RoleMember) {
			var stored any
			if invitation.Access != nil {
				stored = invitation.Access.V
			}
			summary := teamadmin.U18AccessSummary(stored)
			row.AccessSummary = &summary
		}
		rows = append(rows, row)
	}

	return rows, nil
}

// u18InviteProps adds what the invite form needs: the roles the user may
// hand out and whether email can be sent.
func u18InviteProps(r *web.Request, page *u18Page, props inertia.Props) error {
	enabled, err := notifications.IsTransactionalEmailsEnabled(r)
	if err != nil {
		return err
	}
	instanceAdmin, err := page.user.IsInstanceAdmin(r)
	if err != nil {
		return fmt.Errorf("read the instance role of user %d: %w", page.user.ID, err)
	}

	roles := []string{}
	if page.role.IsOwner() {
		roles = append(roles, string(models.RoleOwner))
	}
	roles = append(roles, string(models.RoleAdmin), string(models.RoleMember))

	props["inviteRoles"] = roles
	props["transactionalEmailEnabled"] = enabled
	props["transactionalEmailWarnable"] = !enabled && instanceAdmin

	return nil
}

// U18StoreInvitation answers POST /team/invitations.
func U18StoreInvitation(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	if failure := page.authorize(r, policies.ManageTeamInvitations(page.team)); failure != nil {
		return failure
	}

	form, err := r.Validate[U18InvitationRequest]()
	if err != nil {
		return web.Fail(err)
	}
	email := strings.ToLower(strings.TrimSpace(form.Email))
	role := models.Role(form.Role)
	sendEmail := form.Via == "email"

	var invalid validation.Errors
	if _, err := mail.ParseAddress(email); email == "" || err != nil || strings.ContainsAny(email, " <>") {
		invalid.Add("email", "The email field must be a valid email address.")
	}
	switch role {
	case models.RoleOwner, models.RoleAdmin, models.RoleMember:
	default:
		invalid.Add("role", "The selected role is invalid.")
	}
	if len(invalid) > 0 {
		return web.InvalidErrors(invalid)
	}

	// Nobody invites someone with more privileges than their own.
	if u18Rank(role) > u18Rank(page.role) {
		message := "Members cannot invite admins or owners."
		if page.role == models.RoleAdmin {
			message = "Admins cannot invite owners."
		}
		u18Toast(r, u18ToastError, message)

		return web.Back()
	}

	var access *db.JSON[any]
	if role == models.RoleMember {
		grants := policies.DefaultMemberGrants()
		if form.Grants != nil {
			var failure *web.Response
			grants, failure = u18Grants(r, page.team.ID, *form.Grants)
			if failure != nil {
				return failure
			}
		}
		stored := db.NewJSON[any](policies.GrantsToStored(grants))
		access = &stored
	}

	if sendEmail {
		enabled, err := notifications.IsTransactionalEmailsEnabled(r)
		if err != nil {
			return web.Fail(err)
		}
		if !enabled {
			u18Toast(r, u18ToastError, "Email delivery is not configured. Generate a link instead.")

			return web.Back()
		}
	}

	var invitation *models.TeamInvitation
	var link string
	err = db.Transaction(r, func(ctx context.Context) error {
		refusal, err := u18CheckInvitee(ctx, page, email)
		if err != nil || refusal != "" {
			if refusal != "" {
				return teamadmin.U18UserError(refusal)
			}

			return err
		}

		created, createdLink, err := u18CreateInvitation(ctx, page, email, role, access, sendEmail)
		invitation, link = created, createdLink

		return err
	})
	if err != nil {
		var refusal teamadmin.U18UserError
		if errors.As(err, &refusal) {
			u18Toast(r, u18ToastError, string(refusal))

			return web.Back()
		}

		return web.Fail(err)
	}

	var storedAccess any
	if invitation.Access != nil {
		storedAccess = invitation.Access.V
	}
	audit.LogRequest(r, "ui.team_invitation.created", map[string]any{
		"team_id":          page.team.ID,
		"invitation_uuid":  invitation.UUID,
		"invitation_email": invitation.Email,
		"role":             invitation.Role,
		"via":              invitation.Via,
		"access":           storedAccess,
	}, "")

	if !sendEmail {
		u18Toast(r, u18ToastSuccess, "Invitation link generated.")

		return web.Back()
	}

	message, err := notifications.RenderEmail(r, mails.InvitationLink{Team: page.team.Name, Email: email, Link: link})
	if err != nil {
		return web.Fail(fmt.Errorf("render the invitation email: %w", err))
	}
	if err := U18SendTransactionalEmail(r, email, message); err != nil {
		u18Toast(r, u18ToastError, "The invitation was created, but the email could not be sent: "+err.Error())

		return web.Back()
	}
	u18Toast(r, u18ToastSuccess, "Invitation sent via email.")

	return web.Back()
}

// u18CheckInvitee refuses an address that already belongs to the team or holds
// a live invitation, and clears an expired invitation of it. The string is the
// message to show.
func u18CheckInvitee(ctx context.Context, page *u18Page, email string) (string, error) {
	member, err := db.Table("team_user").
		Join("users", "users.id", "=", "team_user.user_id").
		Where("team_user.team_id", "=", page.team.ID).
		WhereEq("users.email", email).
		Exists(ctx)
	if err != nil {
		return "", fmt.Errorf("look for %s in team %d: %w", email, page.team.ID, err)
	}
	if member {
		return email + " is already a member of " + page.team.Name + ".", nil
	}

	existing, err := model.Query[models.TeamInvitation]().
		WhereEq("team_id", page.team.ID).
		WhereEq("email", email).
		First(ctx)
	if db.IsNotFound(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("look for an invitation of %s: %w", email, err)
	}

	if !existing.HasExpired(date.Now(ctx), teamadmin.U18InvitationExpirationDays) {
		return "Pending invitation already exists for " + email + ".", nil
	}
	if err := model.Delete(ctx, &existing); err != nil {
		return "", fmt.Errorf("delete the expired invitation %d: %w", existing.ID, err)
	}
	if err := u18DeleteUnusedInvitee(ctx, email); err != nil {
		return "", err
	}

	return "", nil
}

func u18DeleteUnusedInvitee(ctx context.Context, email string) error {
	user, err := models.UserByEmail(ctx, email)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the invited user %s: %w", email, err)
	}

	return teamadmin.U18DeleteUnusedInvitedUser(ctx, user)
}

// u18CreateInvitation stores the invitation and, for an account that never set
// a password, gives it a magic login link with a new temporary password.
func u18CreateInvitation(ctx context.Context, page *u18Page, email string, role models.Role, access *db.JSON[any], sendEmail bool) (*models.TeamInvitation, string, error) {
	uuid := strings.ToLower(str.Random(32))
	base, err := u18BaseURL(ctx)
	if err != nil {
		return nil, "", err
	}
	link := base + "/invitations/" + uuid

	user, err := models.UserByEmail(ctx, email)
	if err != nil && !db.IsNotFound(err) {
		return nil, "", fmt.Errorf("load the invited user %s: %w", email, err)
	}
	if db.IsNotFound(err) {
		user = nil
	}

	magic := user == nil
	if user != nil {
		magic, err = teamadmin.U18CanReceiveInvitationLoginFrom(ctx, user, page.team.ID)
		if err != nil {
			return nil, "", err
		}
	}
	if magic {
		password := str.Random(32)
		hashed, err := hash.Make(ctx, password)
		if err != nil {
			return nil, "", fmt.Errorf("hash the temporary password of %s: %w", email, err)
		}
		if user == nil {
			user, err = teamadmin.U18CreateInvitedUser(ctx, email, hashed)
			if err != nil {
				return nil, "", err
			}
		} else if err := models.F14Update(ctx, user, db.Values{"password": hashed}); err != nil {
			return nil, "", fmt.Errorf("set the temporary password of user %d: %w", user.ID, err)
		}

		token, err := crypt.EncryptString(ctx, user.Email+"@@@"+uuid+"@@@"+password)
		if err != nil {
			return nil, "", fmt.Errorf("encrypt the invitation token of %s: %w", email, err)
		}
		link = base + "/auth/link?token=" + url.QueryEscape(token)
	}

	via := "link"
	if sendEmail {
		via = "email"
	}
	invitation := models.TeamInvitation{
		UUID:   uuid,
		TeamID: page.team.ID,
		Email:  email,
		Role:   string(role),
		Link:   crypt.Encrypted[string]{Value: link},
		Via:    via,
		Access: access,
	}
	if err := model.Create(ctx, &invitation); err != nil {
		return nil, "", fmt.Errorf("create the invitation of %s: %w", email, err)
	}

	return &invitation, link, nil
}

// U18DestroyInvitation answers DELETE /team/invitations/{id}.
func U18DestroyInvitation(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	if failure := page.authorize(r, policies.ManageTeamInvitations(page.team)); failure != nil {
		return failure
	}

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		u18Toast(r, u18ToastError, "Invitation not found.")

		return web.Back()
	}
	invitation, err := model.Query[models.TeamInvitation]().
		WhereEq("team_id", page.team.ID).
		WhereEq("id", id).
		First(r)
	if db.IsNotFound(err) {
		u18Toast(r, u18ToastError, "Invitation not found.")

		return web.Back()
	}
	if err != nil {
		return web.Fail(fmt.Errorf("load invitation %d: %w", id, err))
	}

	err = db.Transaction(r, func(ctx context.Context) error {
		if err := model.Delete(ctx, &invitation); err != nil {
			return fmt.Errorf("delete invitation %d: %w", invitation.ID, err)
		}

		return u18DeleteUnusedInvitee(ctx, invitation.Email)
	})
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "ui.team_invitation.revoked", map[string]any{
		"team_id":          page.team.ID,
		"invitation_uuid":  invitation.UUID,
		"invitation_email": invitation.Email,
	}, "")
	u18Toast(r, u18ToastSuccess, "Invitation revoked.")

	return web.Back()
}

// u18BaseURL is base_url(): the instance FQDN, then its public address with
// the application port, then APP_URL. The invitation link never takes the
// request host, which a client can set.
func u18BaseURL(ctx context.Context) (string, error) {
	settings, err := models.InstanceSettingsFor(ctx)
	if err != nil && !db.IsNotFound(err) {
		return "", fmt.Errorf("load the instance settings: %w", err)
	}
	app := config.From(ctx).App
	if settings != nil {
		if settings.FQDN != nil && *settings.FQDN != "" {
			return strings.TrimRight(*settings.FQDN, "/"), nil
		}
		port := strings.TrimSpace(os.Getenv("APP_PORT"))
		if port == "" {
			port = "8000"
		}
		if settings.PublicIpv4 != nil && *settings.PublicIpv4 != "" {
			if string(app.Env) == "local" {
				return "http://localhost:" + port, nil
			}

			return "http://" + *settings.PublicIpv4 + ":" + port, nil
		}
		if settings.PublicIpv6 != nil && *settings.PublicIpv6 != "" {
			return "http://[" + *settings.PublicIpv6 + "]:" + port, nil
		}
	}

	return strings.TrimRight(app.URL, "/"), nil
}
