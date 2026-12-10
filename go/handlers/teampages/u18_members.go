package teampages

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/internal/audit"
	"app/internal/teamadmin"
	"app/models"
	"app/policies"
)

// U18MemberRow is one member of the members table with the actions the signed
// in user may run on it.
type U18MemberRow struct {
	ID            int64                    `json:"id"`
	Name          string                   `json:"name"`
	Email         string                   `json:"email"`
	Initial       string                   `json:"initial"`
	Role          string                   `json:"role"`
	RoleRank      int                      `json:"roleRank"`
	TwoFactor     *bool                    `json:"twoFactor"`
	IsSelf        bool                     `json:"isSelf"`
	AccessSummary *string                  `json:"accessSummary"`
	AccessRows    []teamadmin.U18AccessRow `json:"accessRows"`
	Actions       []string                 `json:"actions"`
}

type u18MemberRecord struct {
	ID                   int64      `db:"id"`
	Name                 string     `db:"name"`
	Email                string     `db:"email"`
	TwoFactorConfirmedAt *time.Time `db:"two_factor_confirmed_at"`
	Role                 string     `db:"role"`
	Access               *db.JSON[any]
}

// U18MemberRoleRequest is the new role of a member.
type U18MemberRoleRequest struct {
	Role string `json:"role"`
}

// U18AccessRequest is the access editor of a member with the member role.
type U18AccessRequest struct {
	Grants []teamadmin.U18AccessRow `json:"grants"`
}

// U18Members answers GET /team/members.
func U18Members(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}

	canManage, err := auth.Can(r, policies.ManageTeamMembers(page.team))
	if err != nil {
		return web.Fail(fmt.Errorf("read the member ability of team %d: %w", page.team.ID, err))
	}
	canInvite, err := auth.Can(r, policies.ManageTeamInvitations(page.team))
	if err != nil {
		return web.Fail(fmt.Errorf("read the invitation ability of team %d: %w", page.team.ID, err))
	}

	members, err := u18Members(r, page.team.ID)
	if err != nil {
		return web.Fail(err)
	}

	rows := make([]U18MemberRow, 0, len(members))
	withoutTwoFactor := 0
	for _, member := range members {
		row := U18MemberRow{
			ID:       member.ID,
			Name:     member.Name,
			Email:    member.Email,
			Initial:  u18Initial(member.Name, member.Email),
			Role:     member.Role,
			RoleRank: u18Rank(models.Role(member.Role)),
			IsSelf:   member.ID == page.user.ID,
		}
		if member.TwoFactorConfirmedAt == nil {
			withoutTwoFactor++
		}
		if canManage {
			enabled := member.TwoFactorConfirmedAt != nil
			row.TwoFactor = &enabled
			row.Actions = u18MemberActions(page, member)
			if member.Role == string(models.RoleMember) {
				summary := u18MemberAccessSummary(member)
				row.AccessSummary = &summary
				row.AccessRows = u18MemberAccessRows(member)
			}
		}
		rows = append(rows, row)
	}

	props := inertia.Props{
		"members":                    rows,
		"membersWithoutTwoFactor":    withoutTwoFactor,
		"canManage":                  canManage,
		"canInvite":                  canInvite,
		"currentRole":                string(page.role),
		"invitations":                []U18InvitationRow{},
		"access":                     nil,
		"transactionalEmailEnabled":  false,
		"transactionalEmailWarnable": false,
	}

	if canManage || canInvite {
		options, err := teamadmin.U18ScopeOptions(r, page.team.ID)
		if err != nil {
			return web.Fail(err)
		}
		levels := make([]map[string]any, 0, len(policies.Levels()))
		for _, level := range policies.Levels() {
			included := []string{}
			for _, other := range level.Includes() {
				included = append(included, string(other))
			}
			levels = append(levels, map[string]any{
				"name":        string(level),
				"label":       level.Label(),
				"description": level.Description(),
				"includes":    included,
			})
		}
		props["access"] = map[string]any{
			"scopeOptions": options,
			"levels":       levels,
			"defaultRows":  teamadmin.U18DefaultRows(),
		}
	}
	if canInvite {
		invitations, err := u18Invitations(r, page.team.ID)
		if err != nil {
			return web.Fail(err)
		}
		props["invitations"] = invitations
		if err := u18InviteProps(r, page, props); err != nil {
			return web.Fail(err)
		}
	}

	return page.render(r, "Team/Members", props)
}

func u18Initial(name, email string) string {
	value := strings.TrimSpace(name)
	if value == "" {
		value = strings.TrimSpace(email)
	}
	runes := []rune(value)
	if len(runes) == 0 {
		return "?"
	}

	return strings.ToUpper(string(runes[0]))
}

func u18Members(ctx context.Context, teamID int64) ([]u18MemberRecord, error) {
	members, err := db.Table("team_user").
		Join("users", "users.id", "=", "team_user.user_id").
		Select("users.id as id", "users.name as name", "users.email as email",
			"users.two_factor_confirmed_at as two_factor_confirmed_at",
			"team_user.role as role", "team_user.access as access").
		Where("team_user.team_id", "=", teamID).
		OrderBy("team_user.id").
		Get[u18MemberRecord](ctx)
	if err != nil {
		return nil, fmt.Errorf("list the members of team %d: %w", teamID, err)
	}
	slices.SortStableFunc(members, func(left, right u18MemberRecord) int {
		return cmp.Compare(strings.ToLower(left.Name), strings.ToLower(right.Name))
	})

	return members, nil
}

func u18MemberAccessRows(member u18MemberRecord) []teamadmin.U18AccessRow {
	if member.Access == nil {
		return teamadmin.U18DefaultRows()
	}
	grants, present := teamadmin.U18GrantsFromStored(member.Access.V)
	if !present {
		return teamadmin.U18DefaultRows()
	}

	return teamadmin.U18Rows(grants)
}

func u18MemberAccessSummary(member u18MemberRecord) string {
	if member.Access == nil {
		return teamadmin.U18AccessSummary(nil)
	}

	return teamadmin.U18AccessSummary(member.Access.V)
}

// u18IsRootInRoot is the root user in the root team, which must stay an owner
// there.
func u18IsRootInRoot(userID, teamID int64) bool {
	return userID == 0 && teamID == models.RootTeamID
}

// u18MemberActions lists what the signed-in user may do to a member, with the
// same rules the handlers apply: nobody acts on themselves or on the root
// user in the root team, and nobody changes a member above their own role.
func u18MemberActions(page *u18Page, member u18MemberRecord) []string {
	actions := []string{}
	target := models.Role(member.Role)
	if member.ID == page.user.ID || u18IsRootInRoot(member.ID, page.team.ID) {
		return actions
	}
	if u18Rank(target) > u18Rank(page.role) {
		return actions
	}

	if page.role.IsOwner() {
		if target != models.RoleOwner {
			actions = append(actions, "make-owner")
		}
		if target != models.RoleAdmin {
			actions = append(actions, "make-admin")
		}
		if target != models.RoleMember {
			actions = append(actions, "make-member")
		}
	} else if page.role == models.RoleAdmin {
		switch target {
		case models.RoleAdmin:
			actions = append(actions, "make-member")
		case models.RoleMember:
			actions = append(actions, "make-admin")
		case models.RoleOwner:
		}
	}
	if target == models.RoleMember {
		actions = append(actions, "edit-access")
	}

	return append(actions, "remove")
}

// u18Member loads the membership a member action works on. The first return
// is a response when the member is not in the team.
func u18Member(r *web.Request, page *u18Page) (*u18MemberRecord, *web.Response) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, web.Abort(404)
	}

	members, err := u18Members(r, page.team.ID)
	if err != nil {
		return nil, web.Fail(err)
	}
	for index := range members {
		if members[index].ID == id {
			return &members[index], nil
		}
	}

	return nil, web.Abort(404)
}

// u18AllowedOn applies the checks of Team\Member to one action: the actor needs
// at least minimum, and may not touch a member above their own role.
func u18AllowedOn(page *u18Page, target *u18MemberRecord, minimum models.Role) bool {
	return u18Rank(page.role) >= u18Rank(minimum) && u18Rank(models.Role(target.Role)) <= u18Rank(page.role)
}

// U18UpdateMemberRole answers POST /team/members/{id}/role.
func U18UpdateMemberRole(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	if failure := page.authorize(r, policies.ManageTeamMembers(page.team)); failure != nil {
		return failure
	}
	form, err := r.Validate[U18MemberRoleRequest]()
	if err != nil {
		return web.Fail(err)
	}
	target, failure := u18Member(r, page)
	if failure != nil {
		return failure
	}

	role := models.Role(form.Role)
	minimum := models.RoleAdmin
	switch role {
	case models.RoleOwner:
		minimum = models.RoleOwner
	case models.RoleAdmin, models.RoleMember:
	default:
		return web.Invalid("role", "The selected role is invalid.")
	}

	if target.ID == page.user.ID || !u18AllowedOn(page, target, minimum) {
		u18Toast(r, u18ToastError, "You are not authorized to perform this action.")

		return web.Back()
	}
	if role != models.RoleOwner && u18IsRootInRoot(target.ID, page.team.ID) {
		u18Toast(r, u18ToastError, "The root user must stay an owner of the root team.")

		return web.Back()
	}

	previous := models.Role(target.Role)
	err = db.Transaction(r, func(ctx context.Context) error {
		values := db.Values{"role": string(role), "updated_at": date.Now(ctx)}
		if role == models.RoleMember {
			values["access"] = nil
		}
		if _, err := db.Table("team_user").
			WhereEq("team_id", page.team.ID).
			WhereEq("user_id", target.ID).
			Update(ctx, values); err != nil {
			return fmt.Errorf("change the role of user %d in team %d: %w", target.ID, page.team.ID, err)
		}
		if u18Rank(role) < u18Rank(previous) {
			if _, err := teamadmin.U18RevokeUserTeamTokens(ctx, target.ID, page.team.ID, "role_lowered"); err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "ui.team_member.role_updated", map[string]any{
		"team_id":     page.team.ID,
		"member_id":   target.ID,
		"member_name": target.Name,
		"role":        string(role),
	}, "")
	u18Toast(r, u18ToastSuccess, "Role updated.")

	return web.Back()
}

// U18RemoveMember answers DELETE /team/members/{id}.
func U18RemoveMember(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	if failure := page.authorize(r, policies.ManageTeamMembers(page.team)); failure != nil {
		return failure
	}
	target, failure := u18Member(r, page)
	if failure != nil {
		return failure
	}

	if target.ID == page.user.ID || !u18AllowedOn(page, target, models.RoleAdmin) {
		u18Toast(r, u18ToastError, "You are not authorized to perform this action.")

		return web.Back()
	}
	if u18IsRootInRoot(target.ID, page.team.ID) {
		u18Toast(r, u18ToastError, "The root user cannot be removed from the root team.")

		return web.Back()
	}

	err := db.Transaction(r, func(ctx context.Context) error {
		if _, err := db.Table("team_user").
			WhereEq("team_id", page.team.ID).
			WhereEq("user_id", target.ID).
			Delete(ctx); err != nil {
			return fmt.Errorf("remove user %d from team %d: %w", target.ID, page.team.ID, err)
		}
		if _, err := teamadmin.U18RevokeUserTeamTokens(ctx, target.ID, page.team.ID, "removed_from_team"); err != nil {
			return err
		}

		return teamadmin.U18ClearStoredTeam(ctx, target.ID, page.team.ID)
	})
	if err != nil {
		return web.Fail(err)
	}

	audit.LogRequest(r, "ui.team_member.removed", map[string]any{
		"team_id":     page.team.ID,
		"member_id":   target.ID,
		"member_name": target.Name,
	}, "")
	u18Toast(r, u18ToastSuccess, "Member removed.")

	return web.Back()
}

// U18UpdateMemberAccess answers PUT /team/members/{id}/access.
func U18UpdateMemberAccess(r *web.Request) *web.Response {
	page, failure := u18Load(r)
	if failure != nil {
		return failure
	}
	if failure := page.authorize(r, policies.ManageTeamMembers(page.team)); failure != nil {
		return failure
	}
	target, failure := u18Member(r, page)
	if failure != nil {
		return failure
	}
	if target.Role != string(models.RoleMember) {
		return web.Abort(404)
	}
	form, err := r.Validate[U18AccessRequest]()
	if err != nil {
		return web.Fail(err)
	}

	grants, failure := u18Grants(r, page.team.ID, form.Grants)
	if failure != nil {
		return failure
	}
	stored := policies.GrantsToStored(grants)

	if _, err := db.Table("team_user").
		WhereEq("team_id", page.team.ID).
		WhereEq("user_id", target.ID).
		Update(r, db.Values{"access": db.NewJSON(stored), "updated_at": date.Now(r)}); err != nil {
		return web.Fail(fmt.Errorf("store the access of user %d in team %d: %w", target.ID, page.team.ID, err))
	}

	audit.LogRequest(r, "ui.team_member.access_updated", map[string]any{
		"team_id":     page.team.ID,
		"member_id":   target.ID,
		"member_name": target.Name,
		"access":      stored,
	}, "")
	u18Toast(r, u18ToastSuccess, "Access saved.")

	return web.Back()
}

// u18Grants checks the editor rows against the team and turns them into
// grants. A bad row answers 422 with an error for its field.
func u18Grants(r *web.Request, teamID int64, rows []teamadmin.U18AccessRow) ([]policies.Grant, *web.Response) {
	options, err := teamadmin.U18ScopeOptions(r, teamID)
	if err != nil {
		return nil, web.Fail(err)
	}
	grants, errs := teamadmin.U18GrantsFromRows(rows, teamadmin.U18ValidTargets(options))
	if len(errs) > 0 {
		fields := make([]string, 0, len(errs))
		for field := range errs {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		var invalid validation.Errors
		for _, field := range fields {
			invalid.Add(field, errs[field])
		}

		return nil, web.InvalidErrors(invalid)
	}

	return grants, nil
}
